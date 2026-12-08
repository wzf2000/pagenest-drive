//go:build ext_upload_reload_lifecycle_sql

package reloadretention

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"errors"
	"net/url"
	"path/filepath"
	"testing"
	"time"

	"github.com/cloudreve/Cloudreve/v4/internal/reloadfence"
	_ "github.com/cloudreve/Cloudreve/v4/internal/sqlitecompat"
)

// This fixture proves the SQL handoff on separate SQLite connections. Its
// application rows and physical observation stand in for the trusted caller;
// no Cloudreve, real storage locator, or filesystem unlink is involved.
type committedSQLiteAppTx struct {
	tx *sql.Tx
	r  Registration
}

func (app committedSQLiteAppTx) UploadFenceExecutor() (uploadfence.Executor, error) {
	return app.tx, nil
}

func (app committedSQLiteAppTx) ProveCommittedOrphanOn(ctx context.Context, r Registration, physical PhysicalDisposition) (Database, error) {
	if r != app.r {
		return nil, ErrCommittedOrphanProof
	}
	var locator string
	var owner, policy, size, refs int64
	err := app.tx.QueryRowContext(ctx, `SELECT e.owner_id,e.policy_id,e.locator_key,e.byte_size,
		(SELECT COUNT(*) FROM fixture_ref AS ref WHERE ref.entity_id=e.id)
		FROM fixture_entity AS e WHERE e.id=?`, r.EntityID).Scan(&owner, &policy, &locator, &size, &refs)
	if err != nil {
		return nil, err
	}
	if owner != r.OwnerID || policy != r.PolicyID || locator != r.LocatorKey || size != r.TotalBytes || refs != 0 {
		return nil, ErrCommittedOrphanProof
	}
	identity, err := PhysicalIdentityKey(locator, 2, 3, size)
	if err != nil {
		return nil, err
	}
	if physical != (PhysicalDisposition{Present: true, IdentityKey: identity, ExpectedBytes: size}) {
		return nil, ErrCommittedOrphanProof
	}
	return app.tx, nil
}

func TestCommittedOrphanSQLiteHandoffAndAckAreAtomic(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	t.Cleanup(cancel)
	ok := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	u := url.URL{Scheme: "file", Path: filepath.Join(t.TempDir(), "committed-orphan.db")}
	u.RawQuery = url.Values{"_pragma": {"busy_timeout(3000)", "synchronous(FULL)"}}.Encode()
	pool := func() *sql.DB {
		db, err := sql.Open("ext_sqlite", u.String())
		ok(err)
		db.SetMaxOpenConns(1)
		t.Cleanup(func() { _ = db.Close() })
		return db
	}
	writer := pool()
	var mode string
	ok(writer.QueryRowContext(ctx, "PRAGMA journal_mode=WAL").Scan(&mode))
	if mode != "wal" {
		t.Fatalf("wanted WAL to read while the independent writer is open, got %s", mode)
	}
	peer := pool()
	begin := func() *sql.Tx {
		tx, err := writer.BeginTx(ctx, nil)
		ok(err)
		t.Cleanup(func() { _ = tx.Rollback() })
		return tx
	}
	write := func(db Executor, statement string, args ...any) {
		t.Helper()
		result, err := db.ExecContext(ctx, statement, args...)
		ok(err)
		n, err := result.RowsAffected()
		ok(err)
		if n != 1 {
			t.Fatalf("synthetic fixture write changed %d rows", n)
		}
	}
	count := func(statement string, args ...any) int {
		t.Helper()
		var n int
		ok(peer.QueryRowContext(ctx, statement, args...).Scan(&n))
		return n
	}
	hash := func(s string) string {
		h := sha256.Sum256([]byte(s))
		return hex.EncodeToString(h[:])
	}
	ok(uploadfence.ProvisionSchema(ctx, writer, uploadfence.SchemaSQLite))
	ok(ProvisionSchema(ctx, writer, SQLite))
	ok(ProvisionOutboxSchema(ctx, writer, SQLite))
	ok(ProvisionCommittedOrphanSchema(ctx, writer, SQLite))
	ok(VerifyCommittedOrphanSchema(ctx, peer, SQLite))
	_, err := writer.ExecContext(ctx, `CREATE TABLE fixture_entity (id BIGINT PRIMARY KEY,
		owner_id BIGINT NOT NULL,policy_id BIGINT NOT NULL,locator_key VARCHAR(64) NOT NULL,byte_size BIGINT NOT NULL)`)
	ok(err)
	_, err = writer.ExecContext(ctx, "CREATE TABLE fixture_ref (kind VARCHAR(12) PRIMARY KEY, entity_id BIGINT NOT NULL)")
	ok(err)
	now := time.Now().Unix()
	b := uploadfence.Binding{SessionID: "deadbeef-0000-8000-8000-0000000000aa", TargetHash: hash("synthetic destination"),
		PolicyHash: hash("synthetic policy"), OwnerID: 1, FileID: 2, EntityID: 3, PolicyID: 4,
		TotalBytes: 11, ChunkBytes: 4, ExpiresUnix: now + 3600}
	binding, err := b.IdentityHash()
	ok(err)
	r := Registration{SessionKey: hash(b.SessionID), BindingKey: binding, LocatorKey: hash("synthetic private locator"),
		OwnerID: b.OwnerID, FileID: b.FileID, EntityID: b.EntityID, PolicyID: b.PolicyID,
		TotalBytes: b.TotalBytes, ChunkBytes: b.ChunkBytes, ExpiresUnix: b.ExpiresUnix}
	identity, err := PhysicalIdentityKey(r.LocatorKey, 2, 3, r.TotalBytes)
	ok(err)
	physical := PhysicalDisposition{Present: true, IdentityKey: identity, ExpectedBytes: r.TotalBytes}
	tx := begin()
	write(tx, "INSERT INTO fixture_entity VALUES (?,?,?,?,0)", r.EntityID, r.OwnerID, r.PolicyID, r.LocatorKey)
	write(tx, "INSERT INTO fixture_ref VALUES ('primary',?)", r.EntityID)
	write(tx, "INSERT INTO fixture_ref VALUES ('version',?)", r.EntityID)
	store := uploadfence.New(writer)
	epoch, err := store.RegisterOn(ctx, b, committedSQLiteAppTx{tx, r})
	ok(err)
	ok(InsertRegistrationOn(ctx, tx, r))
	ok(tx.Commit())
	for i := int64(0); i < 2; i++ {
		claim, err := store.StartChunk(ctx, b, epoch, i)
		ok(err)
		ok(store.Finish(ctx, claim))
	}
	claim, err := store.StartChunk(ctx, b, epoch, 2)
	ok(err)
	tx = begin()
	write(tx, "UPDATE fixture_entity SET byte_size=? WHERE id=?", r.TotalBytes, r.EntityID)
	ok(store.FinishTerminalOn(ctx, claim, committedSQLiteAppTx{tx, r}))
	ok(tx.Commit())

	expected := CommittedOrphan{Registration: r, EpochKey: hash(epoch), NextIndex: 3, OrphanedUnix: now, Physical: physical}
	checkPending := func(want bool, wantRefs, wantEntities int) {
		t.Helper()
		point, err := ReadCommittedOrphanExact(ctx, peer, expected)
		if want && (err != nil || point != expected) || !want && (!errors.Is(err, ErrCommittedOrphanStale) || point != (CommittedOrphan{})) {
			t.Fatalf("independent point: wanted pending=%t, got %v", want, err)
		}
		page, err := FindCommittedOrphans(ctx, peer, CommittedOrphanCursor{}, 1)
		ok(err)
		if want && (len(page) != 1 || page[0] != expected) || !want && len(page) != 0 {
			t.Fatalf("unexpected independent page: %d rows (wanted pending=%t)", len(page), want)
		}
		if count("SELECT COUNT(*) FROM fixture_ref WHERE entity_id=?", r.EntityID) != wantRefs ||
			count("SELECT COUNT(*) FROM fixture_entity WHERE id=?", r.EntityID) != wantEntities {
			t.Fatal("independent application view diverged from handoff")
		}
	}
	tx = begin()
	write(tx, "DELETE FROM fixture_ref WHERE kind='primary' AND entity_id=?", r.EntityID)
	if _, err := EnqueueCommittedOrphanOn(ctx, committedSQLiteAppTx{tx, r}, r, now, physical); !errors.Is(err, ErrCommittedOrphanProof) {
		t.Fatalf("remaining version reference was not protected: %v", err)
	}
	ok(tx.Rollback())
	checkPending(false, 2, 1)
	tx = begin()
	write(tx, "DELETE FROM fixture_ref WHERE kind='version' AND entity_id=?", r.EntityID)
	ok(tx.Commit())
	checkPending(false, 1, 1)
	for _, commit := range []bool{false, true} {
		tx = begin()
		write(tx, "DELETE FROM fixture_ref WHERE kind='primary' AND entity_id=?", r.EntityID)
		prefix := physical
		prefix.ExpectedBytes = 8
		if _, err := EnqueueCommittedOrphanOn(ctx, committedSQLiteAppTx{tx, r}, r, now, prefix); !errors.Is(err, ErrCommittedOrphanProof) {
			t.Fatalf("accepted a two-chunk prefix as the final extent: %v", err)
		}
		pending, err := EnqueueCommittedOrphanOn(ctx, committedSQLiteAppTx{tx, r}, r, now, physical)
		ok(err)
		if pending != expected || pending.Physical.ExpectedBytes != 11 || pending.NextIndex != 3 {
			t.Fatal("handoff lost the complete object's geometry")
		}
		checkPending(false, 1, 1)
		if commit {
			ok(tx.Commit())
			checkPending(true, 0, 1)
		} else {
			ok(tx.Rollback())
			checkPending(false, 1, 1)
		}
	}
	tx = begin()
	if got, err := EnqueueCommittedOrphanOn(ctx, committedSQLiteAppTx{tx, r}, r, now+1, physical); err == nil || got != (CommittedOrphan{}) {
		t.Fatal("duplicate handoff returned new authority")
	}
	ok(tx.Rollback())
	checkPending(true, 0, 1)
	if rest, err := FindCommittedOrphans(ctx, peer, expected.Cursor(), 1); err != nil || len(rest) != 0 {
		t.Fatalf("keyset cursor repeated prior work: rows=%d err=%v", len(rest), err)
	}
	if _, err := FindCommittedOrphans(ctx, peer, CommittedOrphanCursor{}, MaxCommittedOrphanPage+1); !errors.Is(err, ErrCommittedOrphanPage) {
		t.Fatalf("oversized page was not refused: %v", err)
	}

	proof := CleanupProof{LocatorKey: r.LocatorKey, IdentityKey: identity, ConfirmedAbsent: true, ObservedUnix: now + 1}
	for _, commit := range []bool{false, true} {
		tx = begin()
		stale := expected
		stale.OrphanedUnix--
		if err := AcknowledgeCommittedOrphanOn(ctx, tx, stale, proof); !errors.Is(err, ErrCommittedOrphanStale) {
			t.Fatalf("changed handoff was not refused: %v", err)
		}
		write(tx, "DELETE FROM fixture_entity WHERE id=? AND NOT EXISTS (SELECT 1 FROM fixture_ref WHERE entity_id=?)", r.EntityID, r.EntityID)
		ok(AcknowledgeCommittedOrphanOn(ctx, tx, expected, proof))
		checkPending(true, 0, 1)
		if commit {
			ok(tx.Commit())
			checkPending(false, 0, 0)
		} else {
			ok(tx.Rollback())
			checkPending(true, 0, 1)
		}
	}
	tx = begin()
	if err := AcknowledgeCommittedOrphanOn(ctx, tx, expected, proof); !errors.Is(err, ErrCommittedOrphanStale) {
		t.Fatalf("already-acknowledged handoff was not refused: %v", err)
	}
	ok(tx.Rollback())
	var done int64
	ok(peer.QueryRowContext(ctx, "SELECT done_unix FROM "+committedOrphanTable+" WHERE session_key=?", r.SessionKey).Scan(&done))
	if done != proof.ObservedUnix || count("SELECT COUNT(*) FROM "+cleanupTable) != 0 {
		t.Fatal("completed tombstone missing or canceled outbox changed")
	}
	var state, operation, actualEpoch, actualBinding string
	var next int64
	ok(peer.QueryRowContext(ctx, "SELECT fence_state,operation_key,epoch_key,binding_key,next_index FROM "+fenceTable+" WHERE session_key=?", r.SessionKey).
		Scan(&state, &operation, &actualEpoch, &actualBinding, &next))
	if state != "committed" || operation != "" || actualEpoch != hash(epoch) || actualBinding != r.BindingKey || next != 3 {
		t.Fatal("v1 committed fence changed")
	}
	registered, err := LookupRegistrationByEntity(ctx, peer, r.EntityID)
	ok(err)
	if registered != r {
		t.Fatal("immutable registration changed")
	}
}
