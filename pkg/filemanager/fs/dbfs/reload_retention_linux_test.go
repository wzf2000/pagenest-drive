//go:build linux && go1.24 && ext_upload_fence_sqlite

package dbfs

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/cloudreve/Cloudreve/v4/ent"
	"github.com/cloudreve/Cloudreve/v4/internal/reloadfence"
	"github.com/cloudreve/Cloudreve/v4/internal/reloadflow"
	"github.com/cloudreve/Cloudreve/v4/internal/reloadobject"
	"github.com/cloudreve/Cloudreve/v4/internal/reloadretention"
	"github.com/cloudreve/Cloudreve/v4/inventory"
	"github.com/cloudreve/Cloudreve/v4/pkg/filemanager/fs"
)

type expiredAppFixture struct {
	session *fs.UploadSession
	bound   uploadfence.Binding
	epoch   string
	loc     reloadobject.Locator
}

func seedRetainedApp(t *testing.T, f *reloadLifecycle, name string, expiry time.Time, bindRoot string) (expiredAppFixture, error) {
	t.Helper()
	var out expiredAppFixture
	id, err := uploadfence.NewSessionID()
	if err != nil {
		t.Fatal(err)
	}
	out.loc, err = reloadobject.ForSession(id)
	if err != nil {
		t.Fatal(err)
	}
	out.session, err = f.fs.PrepareUpload(WithReloadRegistration(f.ctx, func(ctx context.Context, s *fs.UploadSession, tx *inventory.Tx) error {
		a, err := f.fs.ResolveReloadUploadAuthorityInTx(ctx, s)
		if err != nil {
			return err
		}
		out.bound = a.Binding
		out.epoch, err = f.gate.RegisterOn(ctx, a.Binding, tx)
		if err != nil {
			return err
		}
		return f.fs.registerRetainedReloadOn(ctx, a, tx, bindRoot)
	}), &fs.UploadRequest{Props: &fs.UploadProps{Uri: davURI(t, "/"+name), Size: 11, PreferredStoragePolicy: f.fixture.policy.ID,
		SavePath: filepath.Join(f.directory, out.loc.RelativeKey), UploadSessionID: id, ExpireAt: expiry}})
	return out, err
}

func differentRetentionTestDigest(s string) string {
	if s[0] == 'a' {
		return "b" + s[1:]
	}
	return "a" + s[1:]
}

func commitRetainedApp(t *testing.T, f *reloadLifecycle, done expiredAppFixture) {
	t.Helper()
	for index, prefix := range []string{"abcd", "efgh", "ijk"} {
		claim, err := f.gate.StartChunk(f.ctx, done.bound, done.epoch, int64(index))
		if err != nil {
			t.Fatal(err)
		}
		object, err := os.OpenFile(done.session.Props.SavePath, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0600)
		if err != nil {
			t.Fatal(err)
		}
		written, writeErr := object.WriteString(prefix)
		syncErr, closeErr := object.Sync(), object.Close()
		if written != len(prefix) || writeErr != nil || syncErr != nil || closeErr != nil {
			t.Fatal("could not durably write committed fixture")
		}
		if index < 2 {
			err = f.gate.Finish(f.ctx, claim)
		} else {
			finalize := f.fs.ReloadUploadCommit(done.session, uploadflow.Session{Owner: f.resolved.Owner, Binding: done.bound})
			err = finalize(f.ctx, func(ctx context.Context, tx uploadfence.ApplicationTx) error {
				return f.gate.FinishTerminalOn(ctx, claim, tx)
			})
		}
		if err != nil {
			t.Fatal(err)
		}
	}
}

func TestReloadRetentionSQLiteAtomicApplicationSettlement(t *testing.T) {
	f := newReloadLifecycle(t)
	if err := reloadretention.ProvisionSchema(f.ctx, f.fixture.client, reloadretention.SQLite); err != nil {
		t.Fatal(err)
	}
	if err := reloadretention.ProvisionOutboxSchema(f.ctx, f.fixture.client, reloadretention.SQLite); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(f.directory, 0700); err != nil {
		t.Fatal(err)
	}
	storage, err := reloadobject.ProvisionStorageRoot(f.directory)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = storage.Close() })
	rejected, err := seedRetainedApp(t, f, "reject.bin", time.Now().Add(time.Minute), filepath.Join(f.directory, "elsewhere"))
	if !errors.Is(err, uploadfence.ErrRefused) || rejected.session != nil {
		t.Fatalf("invalid locator was admitted: %v", err)
	}
	if rejected.epoch == "" {
		t.Fatal("fixture did not first write a journal row inside the failed transaction")
	}
	if _, err := f.gate.Read(f.ctx, rejected.bound, rejected.epoch); !errors.Is(err, uploadfence.ErrRefused) {
		t.Fatalf("journal survived failed retention admission: %v", err)
	}
	// The same name proves the refused path did not leave a placeholder, and
	// the first transaction never published its v1 row or charged anything.
	f.checkQuota(t, 11)
	expiry := time.Now().Truncate(time.Second).Add(5 * time.Second)
	ready, err := seedRetainedApp(t, f, "reject.bin", expiry, f.directory)
	if err != nil {
		t.Fatal(err)
	}
	busy, err := seedRetainedApp(t, f, "unknown.bin", expiry, f.directory)
	if err != nil {
		t.Fatal(err)
	}
	done, err := seedRetainedApp(t, f, "committed.bin", expiry, f.directory)
	if err != nil {
		t.Fatal(err)
	}
	commitRetainedApp(t, f, done)
	f.checkQuota(t, 44)
	claim, err := f.gate.StartChunk(f.ctx, ready.bound, ready.epoch, 0)
	if err != nil {
		t.Fatal(err)
	}
	filename := filepath.Join(f.directory, ready.loc.RelativeKey)
	if err := os.WriteFile(filename, []byte("abcd"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := f.gate.Finish(f.ctx, claim); err != nil {
		t.Fatal(err)
	}
	if _, err := f.gate.StartChunk(f.ctx, busy.bound, busy.epoch, 0); err != nil {
		t.Fatal(err)
	}
	var calls int
	anchored := retainedDiskObserver(storage, func(_ context.Context, loc reloadobject.Locator) error {
		// This TempDir has no external writers; expireRetainedReload holds
		// the real app path lock. Production must also prove that its stock
		// writers honor the reserved namespace for the lifetime of the lease.
		if loc != ready.loc {
			return reloadobject.ErrWriterExclusion
		}
		return nil
	})
	observe := func(ctx context.Context, loc reloadobject.Locator, size int64) (reloadretention.PhysicalDisposition, error) {
		calls++
		if loc != ready.loc || size != 4 {
			t.Fatalf("observer was given a different upload or prefix geometry")
		}
		return anchored(ctx, loc, size)
	}
	if rows, err := reloadretention.FindDueReady(f.ctx, f.fixture.client, expiry.Unix()-1, reloadretention.Cursor{}, 8); err != nil || len(rows) != 0 {
		t.Fatalf("future item was due: %d %v", len(rows), err)
	}
	select {
	case <-time.After(time.Until(expiry.Add(20 * time.Millisecond))):
	case <-f.ctx.Done():
		t.Fatal(f.ctx.Err())
	}
	if _, err := f.fs.ResolveReloadUploadAuthority(f.ctx, ready.session); !errors.Is(err, uploadfence.ErrRefused) {
		t.Fatalf("ordinary uploader admitted expired reservation: %v", err)
	}
	due, err := reloadretention.FindDueReady(f.ctx, f.fixture.client, expiry.Unix(), reloadretention.Cursor{}, 8)
	if err != nil || len(due) != 1 || due[0].SessionKey != ready.loc.SessionKey || due[0].NextIndex != 1 {
		t.Fatalf("expiry selected wrong app records: %+v %v", due, err)
	}
	wrong := due[0]
	wrong.BindingKey = differentRetentionTestDigest(wrong.BindingKey)
	if err := f.fs.expireRetainedReload(f.ctx, wrong, expiry.Unix(), f.directory, observe); !errors.Is(err, uploadfence.ErrRefused) || calls != 0 {
		t.Fatalf("binding drift authorized physical read: %v calls=%d", err, calls)
	}
	refuse := errors.New("simulated filesystem observation uncertainty")
	if err := f.fs.expireRetainedReload(f.ctx, due[0], expiry.Unix(), f.directory,
		func(context.Context, reloadobject.Locator, int64) (reloadretention.PhysicalDisposition, error) {
			return reloadretention.PhysicalDisposition{}, refuse
		}); !errors.Is(err, refuse) {
		t.Fatalf("partial observation was acted upon: %v", err)
	}
	f.checkQuota(t, 44)
	if err := f.fs.expireRetainedReload(f.ctx, due[0], expiry.Unix(), f.directory, observe); err != nil || calls != 1 {
		t.Fatalf("expire exact reservation: %v calls=%d", err, calls)
	}
	f.checkQuota(t, 33)
	if _, err := f.fixture.client.File.Get(f.ctx, ready.session.FileID); !ent.IsNotFound(err) {
		t.Fatalf("retired placeholder was not detached: %v", err)
	}
	object, err := f.fixture.client.Entity.Get(f.ctx, ready.session.EntityID)
	if err != nil || object.ReferenceCount != 0 || object.RecycleOptions == nil || !object.RecycleOptions.UnlinkOnly {
		t.Fatalf("collector was not barred from deleting the physical prefix: %v", err)
	}
	if raw, err := os.ReadFile(filename); err != nil || string(raw) != "abcd" {
		t.Fatalf("logical transaction touched physical data: %v", err)
	}
	pending, err := reloadretention.FindPendingCleanup(f.ctx, f.fixture.client, reloadretention.CleanupCursor{}, 8)
	if err != nil || len(pending) != 1 || pending[0].Ready != due[0] || !pending[0].Physical.Present || pending[0].Physical.ExpectedBytes != 4 {
		t.Fatalf("app detach did not commit exact physical handoff: %v", err)
	}
	if err := f.fs.expireRetainedReload(f.ctx, due[0], expiry.Unix(), f.directory, observe); err == nil || calls != 1 {
		t.Fatalf("expiry replay modified an already detached placeholder: %v calls=%d", err, calls)
	}
	// Reopen the anchored descriptors and discard the original raw inode
	// observation. Only an independently read committed outbox supplies the
	// locator/identity digest; no in-transaction return authorizes file work.
	identity := storage.Identity()
	if err := storage.Close(); err != nil {
		t.Fatal(err)
	}
	reopened, err := reloadobject.OpenStorageRoot(f.directory, identity)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = reopened.Close() })
	postCommit := func(ctx context.Context, loc reloadobject.Locator) error {
		if loc != ready.loc {
			return reloadobject.ErrWriterExclusion
		}
		now, err := reloadretention.FindPendingCleanup(ctx, f.fixture.client, reloadretention.CleanupCursor{}, 8)
		if err != nil || len(now) != 1 || now[0] != pending[0] {
			return reloadobject.ErrWriterExclusion
		}
		return nil
	}
	proof, err := replayCommittedRetainedDisk(f.ctx, reopened, pending[0], postCommit)
	if err != nil || !proof.ConfirmedAbsent {
		t.Fatalf("durable disk replay failed: %v", err)
	}
	if _, err := os.Lstat(filename); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("retired prefix still present: %v", err)
	}
	// Emulate a lost acknowledgment after the exact unlink, before a new
	// transaction records completion. A second file-stage replay converges.
	proof, err = replayCommittedRetainedDisk(f.ctx, reopened, pending[0], postCommit)
	if err != nil || !proof.ConfirmedAbsent {
		t.Fatalf("already absent replay failed: %v", err)
	}
	_, tx, txCtx, err := inventory.WithTx(f.ctx, f.fs.fileClient)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = inventory.Rollback(tx) }()
	bound, err := tx.UploadFenceExecutor()
	if err != nil {
		t.Fatal(err)
	}
	if err := reloadretention.AcknowledgeCleanupOn(txCtx, bound, pending[0], proof); err != nil {
		t.Fatal(err)
	}
	if err := inventory.Commit(tx); err != nil {
		t.Fatal(err)
	}
	if p, err := reloadretention.FindPendingCleanup(f.ctx, f.fixture.client, reloadretention.CleanupCursor{}, 8); err != nil || len(p) != 0 {
		t.Fatalf("cleanup acknowledgment was not durable: %d %v", len(p), err)
	}
	if _, err := f.fixture.client.File.Get(f.ctx, busy.session.FileID); err != nil {
		t.Fatalf("writing-state placeholder disappeared: %v", err)
	}
	completed, err := f.fixture.client.File.Get(f.ctx, done.session.FileID)
	if err != nil || completed.PrimaryEntity != done.session.EntityID || completed.Size != 11 {
		t.Fatalf("already committed file was changed after expiry: %v", err)
	}
	if raw, err := os.ReadFile(done.session.Props.SavePath); err != nil || string(raw) != "abcdefghijk" {
		t.Fatalf("already committed data was changed after expiry: %v", err)
	}
	// Sufficient to detect a terminal SQL downgrade masked by the old TTL:
	// SELECT the original durable fence, not the expired public store method.
	rows, err := f.fixture.client.QueryContext(f.ctx, "SELECT fence_state,operation_key FROM upload_reload_fence_v1 WHERE session_key=?", busy.loc.SessionKey)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var state, operation string
	if !rows.Next() || rows.Scan(&state, &operation) != nil || state != string(uploadfence.Writing) || strings.TrimSpace(operation) == "" {
		t.Fatal("unknown write was reopened or retired")
	}
}
