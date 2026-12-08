//go:build ext_upload_reload_lifecycle_sql

// Package reloadretentionverify runs the exact v1 fence and lifecycle SQL
// against independent connections. Business tables are synthetic stand-ins;
// the test is not a Cloudreve inventory, filesystem, or process witness.
package reloadretentionverify

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"errors"
	"fmt"
	"net/url"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/cloudreve/Cloudreve/v4/internal/reloadfence"
	"github.com/cloudreve/Cloudreve/v4/internal/reloadretention"
	_ "github.com/cloudreve/Cloudreve/v4/internal/sqlitecompat"
)

type sqlFixture struct {
	ctx          context.Context
	writer, peer *sql.DB
	store        *uploadfence.Store
	cutoff       int64
}

func TestUploadReloadLifecycleSQLite(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 40*time.Second)
	t.Cleanup(cancel)
	u := url.URL{Scheme: "file", Path: filepath.Join(t.TempDir(), "lifecycle.db")}
	u.RawQuery = url.Values{"_pragma": {"busy_timeout(5000)", "synchronous(FULL)"}}.Encode()
	writer := sqlPool(t, ctx, "ext_sqlite", u.String())
	var mode string
	requireOK(t, writer.QueryRowContext(ctx, "PRAGMA journal_mode=WAL").Scan(&mode))
	if mode != "wal" {
		t.Fatal("SQLite writer must use WAL to observe uncommitted state from an independent peer")
	}
	peer := sqlPool(t, ctx, "ext_sqlite", u.String())
	verifySQLLifecycle(t, ctx, writer, peer, uploadfence.SchemaSQLite, reloadretention.SQLite)
}

func sqlPool(t *testing.T, ctx context.Context, driver, name string) *sql.DB {
	t.Helper()
	db, err := sql.Open(driver, name)
	if err != nil {
		t.Fatal("could not initialize private SQL driver")
	}
	db.SetMaxOpenConns(1)
	db.SetMaxIdleConns(1)
	t.Cleanup(func() { _ = db.Close() })
	if err = db.PingContext(ctx); err != nil {
		t.Fatal("private SQL fixture unavailable")
	}
	return db
}

func requireOK(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func requireNo(t *testing.T, err error) {
	t.Helper()
	if err == nil {
		t.Fatal("unexpectedly accepted a stale, mismatched, or non-quiescent authority")
	}
}

func execSQL(t *testing.T, ctx context.Context, db reloadretention.Executor, query string, args ...any) {
	t.Helper()
	_, err := db.ExecContext(ctx, query, args...)
	requireOK(t, err)
}

type outerTx struct{ tx *sql.Tx }

func (t outerTx) UploadFenceExecutor() (uploadfence.Executor, error) { return t.tx, nil }

// Notify only when the second connection reaches the real SQL operation,
// rather than when the goroutine merely starts.
type observedTx struct {
	*sql.Tx
	once    sync.Once
	entered chan struct{}
}

func (t *observedTx) ExecContext(ctx context.Context, q string, args ...any) (sql.Result, error) {
	t.once.Do(func() { close(t.entered) })
	return t.Tx.ExecContext(ctx, q, args...)
}

func begin(t *testing.T, ctx context.Context, db *sql.DB) *sql.Tx {
	t.Helper()
	tx, err := db.BeginTx(ctx, nil)
	requireOK(t, err)
	t.Cleanup(func() { _ = tx.Rollback() })
	return tx
}

func ident(value string) string { return fmt.Sprintf("%x", sha256.Sum256([]byte(value))) }

type reservation struct {
	binding uploadfence.Binding
	meta    reloadretention.Registration
}

func item(t *testing.T, i int64, expiry int64) reservation {
	t.Helper()
	label := fmt.Sprintf("synthetic-upload-%d", i)
	b := uploadfence.Binding{SessionID: fmt.Sprintf("00000000-0000-8000-8000-%012x", i), TargetHash: ident(label + "-target"), PolicyHash: ident("local-policy"),
		OwnerID: 1, FileID: 100 + i, EntityID: 200 + i, PolicyID: 2, TotalBytes: 11, ChunkBytes: 4, ExpiresUnix: expiry}
	bindingKey, err := b.IdentityHash()
	requireOK(t, err)
	return reservation{b, reloadretention.Registration{SessionKey: ident(b.SessionID), BindingKey: bindingKey, LocatorKey: ident(label + "-locator"),
		OwnerID: b.OwnerID, FileID: b.FileID, EntityID: b.EntityID, PolicyID: b.PolicyID, TotalBytes: b.TotalBytes, ChunkBytes: b.ChunkBytes, ExpiresUnix: b.ExpiresUnix}}
}

func (f sqlFixture) reserve(t *testing.T, tx *sql.Tx, r reservation) string {
	t.Helper()
	execSQL(t, f.ctx, tx, "INSERT INTO fixture_reload_pending (file_id,entity_id,owner_id) VALUES (?,?,?)", r.meta.FileID, r.meta.EntityID, r.meta.OwnerID)
	execSQL(t, f.ctx, tx, "INSERT INTO fixture_reload_quota (file_id,reserved) VALUES (?,?)", r.meta.FileID, r.meta.TotalBytes)
	epoch, err := f.store.RegisterOn(f.ctx, r.binding, outerTx{tx})
	requireOK(t, err)
	return epoch
}

func (f sqlFixture) add(t *testing.T, r reservation, registered bool) string {
	t.Helper()
	tx := begin(t, f.ctx, f.writer)
	epoch := f.reserve(t, tx, r)
	if registered {
		requireOK(t, reloadretention.InsertRegistrationOn(f.ctx, tx, r.meta))
	}
	requireOK(t, tx.Commit())
	return epoch
}

type view struct {
	placeholder, quota, registrations, fence, outbox int
	state, binding, epoch, operation                 string
	next                                             int64
	done                                             sql.NullInt64
	meta                                             reloadretention.Registration
}

type queryRow interface {
	QueryRowContext(context.Context, string, ...any) *sql.Row
}

func (f sqlFixture) view(t *testing.T, q queryRow, r reservation) view {
	t.Helper()
	return f.readView(q, r, func(err error) { requireOK(t, err) })
}

func (f sqlFixture) readView(q queryRow, r reservation, checked func(error)) view {
	var v view
	for _, query := range []struct {
		sql  string
		arg  any
		into *int
	}{
		{"SELECT COUNT(*) FROM fixture_reload_pending WHERE file_id=?", r.meta.FileID, &v.placeholder},
		{"SELECT COUNT(*) FROM fixture_reload_quota WHERE file_id=?", r.meta.FileID, &v.quota},
		{"SELECT COUNT(*) FROM upload_reload_retention_v1 WHERE session_key=?", r.meta.SessionKey, &v.registrations},
		{"SELECT COUNT(*) FROM upload_reload_fence_v1 WHERE session_key=?", r.meta.SessionKey, &v.fence},
		{"SELECT COUNT(*) FROM upload_reload_cleanup_v1 WHERE session_key=?", r.meta.SessionKey, &v.outbox},
	} {
		checked(q.QueryRowContext(f.ctx, query.sql, query.arg).Scan(query.into))
	}
	if v.fence == 1 {
		checked(q.QueryRowContext(f.ctx, "SELECT fence_state,binding_key,epoch_key,operation_key,next_index FROM upload_reload_fence_v1 WHERE session_key=?", r.meta.SessionKey).
			Scan(&v.state, &v.binding, &v.epoch, &v.operation, &v.next))
	}
	if v.registrations == 1 {
		meta := &v.meta
		checked(q.QueryRowContext(f.ctx, "SELECT session_key,binding_key,locator_key,owner_id,file_id,entity_id,policy_id,expires_unix,total_bytes,chunk_bytes FROM upload_reload_retention_v1 WHERE session_key=?", r.meta.SessionKey).
			Scan(&meta.SessionKey, &meta.BindingKey, &meta.LocatorKey, &meta.OwnerID, &meta.FileID, &meta.EntityID, &meta.PolicyID, &meta.ExpiresUnix, &meta.TotalBytes, &meta.ChunkBytes))
	}
	if v.outbox == 1 {
		checked(q.QueryRowContext(f.ctx, "SELECT done_unix FROM upload_reload_cleanup_v1 WHERE session_key=?", r.meta.SessionKey).Scan(&v.done))
	}
	return v
}

func same(t *testing.T, got, want any) {
	t.Helper()
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("synthetic DB state mismatch:\ngot  %#v\nwant %#v", got, want)
	}
}

func (f sqlFixture) deleteBusinessRows(t *testing.T, tx *sql.Tx, r reservation) {
	t.Helper()
	execSQL(t, f.ctx, tx, "DELETE FROM fixture_reload_pending WHERE file_id=? AND entity_id=? AND owner_id=?", r.meta.FileID, r.meta.EntityID, r.meta.OwnerID)
	execSQL(t, f.ctx, tx, "DELETE FROM fixture_reload_quota WHERE file_id=? AND reserved=?", r.meta.FileID, r.meta.TotalBytes)
}

func verifySQLLifecycle(t *testing.T, ctx context.Context, writer, peer *sql.DB, fenceDialect uploadfence.SchemaDialect, dialect reloadretention.Dialect) {
	t.Helper()
	f := sqlFixture{ctx: ctx, writer: writer, peer: peer, store: uploadfence.New(writer), cutoff: time.Now().Unix() + 600}
	requireOK(t, uploadfence.ProvisionSchema(ctx, writer, fenceDialect))
	requireOK(t, reloadretention.ProvisionSchema(ctx, writer, dialect))
	requireOK(t, reloadretention.ProvisionOutboxSchema(ctx, writer, dialect))
	requireOK(t, uploadfence.VerifySchema(ctx, peer, fenceDialect))
	requireOK(t, reloadretention.VerifySchema(ctx, peer, dialect))
	requireOK(t, reloadretention.VerifyOutboxSchema(ctx, peer, dialect))
	engine := ""
	if dialect == reloadretention.MariaDB {
		engine = " ENGINE=InnoDB"
	}
	execSQL(t, ctx, writer, "CREATE TABLE fixture_reload_pending (file_id BIGINT NOT NULL PRIMARY KEY,entity_id BIGINT NOT NULL UNIQUE,owner_id BIGINT NOT NULL)"+engine)
	execSQL(t, ctx, writer, "CREATE TABLE fixture_reload_quota (file_id BIGINT NOT NULL PRIMARY KEY,reserved BIGINT NOT NULL)"+engine)

	t.Run("atomic-start-commit-rollback-and-duplicate", func(t *testing.T) {
		for i := int64(1); i <= 2; i++ {
			r := item(t, i, f.cutoff+60)
			tx := begin(t, ctx, writer)
			f.reserve(t, tx, r)
			requireOK(t, reloadretention.InsertRegistrationOn(ctx, tx, r.meta))
			local := f.view(t, tx, r)
			if local.placeholder != 1 || local.quota != 1 || local.registrations != 1 || local.fence != 1 || local.state != "ready" || local.next != 0 || local.outbox != 0 {
				t.Fatal("reservation participants did not share the transaction")
			}
			same(t, f.view(t, peer, r), view{})
			if i == 1 {
				requireOK(t, tx.Rollback())
				same(t, f.view(t, peer, r), view{})
			} else {
				requireOK(t, tx.Commit())
				same(t, f.view(t, peer, r), local)
			}
		}
		r := item(t, 3, f.cutoff+60)
		original := item(t, 2, f.cutoff+60)
		prior := f.view(t, peer, original)
		tx := begin(t, ctx, writer)
		f.reserve(t, tx, r)
		duplicate := r.meta
		duplicate.LocatorKey = original.meta.LocatorKey
		requireNo(t, reloadretention.InsertRegistrationOn(ctx, tx, duplicate))
		requireOK(t, tx.Rollback())
		same(t, f.view(t, peer, r), view{})
		same(t, f.view(t, peer, original), prior)
	})

	due := item(t, 20, f.cutoff)
	epoch := f.add(t, due, true)
	first, err := f.store.StartChunk(ctx, due.binding, epoch, 0)
	requireOK(t, err)
	requireOK(t, f.store.Finish(ctx, first))
	legacy := item(t, 21, f.cutoff-1)
	f.add(t, legacy, false)
	unknown := item(t, 22, f.cutoff-1)
	f.add(t, unknown, true)
	execSQL(t, ctx, writer, "UPDATE upload_reload_fence_v1 SET fence_state=? WHERE session_key=?", "unknown", unknown.meta.SessionKey)
	busy := item(t, 23, f.cutoff-1)
	busyEpoch := f.add(t, busy, true)
	_, err = f.store.StartChunk(ctx, busy.binding, busyEpoch, 0)
	requireOK(t, err)
	foreign := item(t, 24, f.cutoff-1)
	f.add(t, foreign, true)
	execSQL(t, ctx, writer, "UPDATE upload_reload_fence_v1 SET binding_key=? WHERE session_key=?", ident("mismatched-authority"), foreign.meta.SessionKey)
	future := item(t, 25, f.cutoff+1)
	f.add(t, future, true)
	protected := []reservation{legacy, unknown, busy, foreign, future}
	prior := make([]view, len(protected))
	for i, r := range protected {
		prior[i] = f.view(t, peer, r)
	}
	rows, err := reloadretention.FindDueReady(ctx, peer, f.cutoff-1, reloadretention.Cursor{}, 1)
	requireOK(t, err)
	if len(rows) != 0 {
		t.Fatal("unregistered, unknown, busy, foreign, or not-yet-due row admitted")
	}
	rows, err = reloadretention.FindDueReady(ctx, peer, f.cutoff, reloadretention.Cursor{}, 1)
	requireOK(t, err)
	want := reloadretention.Ready{Registration: due.meta, EpochKey: ident(epoch), NextIndex: 1}
	same(t, rows, []reloadretention.Ready{want})
	after, err := reloadretention.FindDueReady(ctx, peer, f.cutoff, want.Cursor(), 1)
	requireOK(t, err)
	if len(after) != 0 {
		t.Fatal("foreign or not-yet-due row admitted by cursor")
	}
	phys := reloadretention.PhysicalDisposition{Present: true, IdentityKey: ident("only-the-exact-owned-object"), ExpectedBytes: 4}
	retiredAt := f.cutoff + 30
	before := f.view(t, peer, due)
	t.Run("expiry-exact-cas-and-outer-rollback", func(t *testing.T) {
		for i := 0; i < 6; i++ {
			claim, cutoff, disposition := want, f.cutoff, phys
			switch i {
			case 0:
				cutoff--
			case 1:
				claim.EpochKey = ident("stale-epoch")
			case 2:
				claim.NextIndex = 2
				disposition.ExpectedBytes = claim.NextIndex * claim.ChunkBytes
			case 3:
				claim.OwnerID++
			case 4:
				claim.LocatorKey = ident("wrong-locator")
			case 5:
				claim.EntityID++
			}
			tx := begin(t, ctx, writer)
			_, err := reloadretention.RetireReadyOn(ctx, tx, claim, cutoff, retiredAt, disposition)
			requireNo(t, err)
			if i > 0 && !errors.Is(err, reloadretention.ErrCleanupStale) {
				t.Fatalf("mismatched authority should fail the real CAS: %v", err)
			}
			requireOK(t, tx.Rollback())
			same(t, f.view(t, peer, due), before)
		}
		tx := begin(t, ctx, writer)
		pending, err := reloadretention.RetireReadyOn(ctx, tx, want, f.cutoff, retiredAt, phys)
		requireOK(t, err)
		same(t, pending, reloadretention.PendingCleanup{Ready: want, Physical: phys, RetiredUnix: retiredAt})
		f.deleteBusinessRows(t, tx, due)
		visible := f.view(t, tx, due)
		if visible.state != "canceled" || visible.outbox != 1 || visible.done.Valid || visible.placeholder != 0 || visible.quota != 0 {
			t.Fatal("retire, cleanup intent and synthetic business writes did not share the outer transaction")
		}
		same(t, f.view(t, peer, due), before)
		requireOK(t, tx.Rollback())
		same(t, f.view(t, peer, due), before)
	})

	t.Run("real-outbox-insert-failure-is-rolled-back", func(t *testing.T) {
		trigger := "CREATE TRIGGER fixture_block_cleanup BEFORE INSERT ON upload_reload_cleanup_v1 BEGIN SELECT RAISE(ABORT,'synthetic-block-cleanup'); END"
		if dialect == reloadretention.MariaDB {
			trigger = "CREATE TRIGGER fixture_block_cleanup BEFORE INSERT ON upload_reload_cleanup_v1 FOR EACH ROW SIGNAL SQLSTATE '45000' SET MESSAGE_TEXT = 'synthetic-block-cleanup'"
		}
		execSQL(t, ctx, writer, trigger)
		tx := begin(t, ctx, writer)
		f.deleteBusinessRows(t, tx, due)
		_, err := reloadretention.RetireReadyOn(ctx, tx, want, f.cutoff, retiredAt, phys)
		requireNo(t, err)
		if !strings.Contains(err.Error(), "synthetic-block-cleanup") {
			t.Fatalf("retire failed before reaching real outbox INSERT: %v", err)
		}
		partway := f.view(t, tx, due)
		if partway.outbox != 0 || partway.state != "canceled" || partway.placeholder != 0 || partway.quota != 0 {
			t.Fatal("expected fence and business updates inside the transaction, but no outbox row")
		}
		same(t, f.view(t, peer, due), before)
		requireOK(t, tx.Rollback())
		same(t, f.view(t, peer, due), before)
		execSQL(t, ctx, writer, "DROP TRIGGER fixture_block_cleanup")
		requireOK(t, reloadretention.VerifyOutboxSchema(ctx, peer, dialect))
	})

	var pending reloadretention.PendingCleanup
	t.Run("two-connections-only-one-retirement-may-commit", func(t *testing.T) {
		a := begin(t, ctx, writer)
		b := begin(t, ctx, peer)
		other := &observedTx{Tx: b, entered: make(chan struct{})}
		done := make(chan error, 1)
		pending, err = reloadretention.RetireReadyOn(ctx, a, want, f.cutoff, retiredAt, phys)
		requireOK(t, err)
		f.deleteBusinessRows(t, a, due)
		go func() {
			_, e := reloadretention.RetireReadyOn(ctx, other, want, f.cutoff, retiredAt, phys)
			done <- e
		}()
		select {
		case <-other.entered:
		case early := <-done:
			t.Fatalf("peer did not reach real SQL CAS: %v", early)
		case <-ctx.Done():
			t.Fatal("peer did not attempt the CAS")
		}
		requireOK(t, a.Commit())
		select {
		case e := <-done:
			if !errors.Is(e, reloadretention.ErrCleanupStale) {
				t.Fatalf("peer CAS must observe the committed winner without adding a second outbox row: %v", e)
			}
		case <-ctx.Done():
			t.Fatal("peer retirement never settled")
		}
		requireOK(t, b.Rollback())
		wantCommitted := before
		wantCommitted.state, wantCommitted.outbox, wantCommitted.placeholder, wantCommitted.quota = "canceled", 1, 0, 0
		same(t, f.view(t, peer, due), wantCommitted)
		page, e := reloadretention.FindPendingCleanup(ctx, peer, reloadretention.CleanupCursor{}, 8)
		requireOK(t, e)
		same(t, page, []reloadretention.PendingCleanup{pending})
	})

	t.Run("exact-cleanup-proof-cas-rollback-and-replay", func(t *testing.T) {
		proof := reloadretention.CleanupProof{LocatorKey: pending.Ready.Registration.LocatorKey, IdentityKey: phys.IdentityKey, ConfirmedAbsent: true, ObservedUnix: retiredAt + 1}
		for i := 0; i < 4; i++ {
			wrong := proof
			switch i {
			case 0:
				wrong.LocatorKey = ident("wrong-locator")
			case 1:
				wrong.IdentityKey = ident("wrong-inode")
			case 2:
				wrong.ConfirmedAbsent = false
			case 3:
				wrong.ObservedUnix = retiredAt - 1
			}
			tx := begin(t, ctx, writer)
			requireNo(t, reloadretention.AcknowledgeCleanupOn(ctx, tx, pending, wrong))
			requireOK(t, tx.Rollback())
			if f.view(t, peer, due).done.Valid {
				t.Fatal("inexact proof acknowledged cleanup")
			}
		}
		for _, commit := range []bool{false, true} {
			tx := begin(t, ctx, writer)
			requireOK(t, reloadretention.AcknowledgeCleanupOn(ctx, tx, pending, proof))
			same(t, f.view(t, tx, due).done, sql.NullInt64{Int64: proof.ObservedUnix, Valid: true})
			if f.view(t, peer, due).done.Valid {
				t.Fatal("uncommitted cleanup acknowledgment was visible")
			}
			if commit {
				requireOK(t, tx.Commit())
			} else {
				requireOK(t, tx.Rollback())
			}
		}
		tx := begin(t, ctx, writer)
		requireNo(t, reloadretention.AcknowledgeCleanupOn(ctx, tx, pending, proof))
		requireOK(t, tx.Rollback())
		page, err := reloadretention.FindPendingCleanup(ctx, peer, reloadretention.CleanupCursor{}, 8)
		requireOK(t, err)
		if len(page) != 0 {
			t.Fatal("acknowledged cleanup reappeared")
		}
		final := f.view(t, peer, due)
		if final.outbox != 1 || final.registrations != 1 || final.fence != 1 || !final.done.Valid || final.done.Int64 != proof.ObservedUnix {
			t.Fatal("ack did not preserve durable finished tombstones")
		}
	})
	t.Run("authenticated-manual-cancel-before-expiry-shares-atomic-handoff", func(t *testing.T) {
		r := item(t, 40, f.cutoff+60)
		epoch := f.add(t, r, true)
		claim, err := f.store.StartCancel(ctx, r.binding, epoch, 0)
		requireOK(t, err)
		prior := f.view(t, peer, r)
		if prior.state != "canceling" || prior.operation == "" || prior.outbox != 0 || prior.quota != 1 {
			t.Fatal("legacy cancel claim was not exact")
		}
		settle := func(ctx context.Context, tx uploadfence.ApplicationTx) error {
			return f.store.FinishTerminalOn(ctx, claim, tx)
		}
		at := time.Now().Unix()
		if at >= r.meta.ExpiresUnix {
			t.Fatal("manual time did not precede automatic expiry")
		}
		wrong := begin(t, ctx, writer)
		_, err = reloadretention.CancelClaimedOn(ctx, outerTx{wrong}, r.meta, ident("different-generation"), 0, at,
			reloadretention.PhysicalDisposition{}, settle)
		requireNo(t, err)
		requireOK(t, wrong.Rollback())
		same(t, f.view(t, peer, r), prior)
		for _, commit := range []bool{false, true} {
			tx := begin(t, ctx, writer)
			pending, err := reloadretention.CancelClaimedOn(ctx, outerTx{tx}, r.meta, epoch, 0, at,
				reloadretention.PhysicalDisposition{}, settle)
			requireOK(t, err)
			f.deleteBusinessRows(t, tx, r)
			if pending.RetiredUnix != at || pending.Physical.Present || pending.NextIndex != 0 {
				t.Fatal("manual handoff did not keep its true time and absence disposition")
			}
			local := f.view(t, tx, r)
			if local.state != "canceled" || local.operation != "" || local.outbox != 1 || local.quota != 0 || local.placeholder != 0 {
				t.Fatal("manual cancellation was not atomic with business changes")
			}
			same(t, f.view(t, peer, r), prior)
			if !commit {
				requireOK(t, tx.Rollback())
				same(t, f.view(t, peer, r), prior)
				continue
			}
			requireOK(t, tx.Commit())
			same(t, f.view(t, peer, r), local)
			durable, err := reloadretention.ReadPendingCleanupExact(ctx, peer, pending)
			requireOK(t, err)
			same(t, durable, pending)
		}
	})
	for i, r := range protected {
		same(t, f.view(t, peer, r), prior[i])
	}
}
