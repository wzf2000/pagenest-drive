//go:build linux && go1.24

package manager

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/wzf2000/pagenest-drive/internal/reloadobject"
	"github.com/wzf2000/pagenest-drive/internal/reloadretention"
	"github.com/wzf2000/pagenest-drive/inventory"
)

type cleanupLeaseKey struct{}

func setupCleanupWorker(t *testing.T, contents string) (*ReloadRetentionWorker, reloadCleanupWork, string) {
	t.Helper()
	root := t.TempDir()
	if err := os.Chmod(root, 0700); err != nil {
		t.Fatal(err)
	}
	store, err := reloadobject.ProvisionStorageRoot(root)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	loc, err := reloadobject.ForSession("53d8a742-ccb3-8f99-9bb7-6e5a984df34f")
	if err != nil {
		t.Fatal(err)
	}
	work := reloadCleanupWork{
		registration: reloadretention.Registration{SessionKey: loc.SessionKey, LocatorKey: loc.KeySHA256, BindingKey: strings.Repeat("7", 64),
			OwnerID: 1, FileID: 2, EntityID: 3, PolicyID: 4, ExpiresUnix: time.Now().Unix() + 60, TotalBytes: 11, ChunkBytes: 7},
		detachedUnix: time.Now().Unix() - 1,
	}
	live := filepath.Join(root, filepath.FromSlash(loc.RelativeKey))
	if contents != "" {
		if err := os.WriteFile(live, []byte(contents), 0600); err != nil {
			t.Fatal(err)
		}
		got, err := store.Observe(context.Background(), loc, int64(len(contents)), func(context.Context, reloadobject.Locator) error { return nil })
		if err != nil || !got.Present {
			t.Fatalf("fixture source observation: %v", err)
		}
		key, err := reloadretention.PhysicalIdentityKey(loc.KeySHA256, got.Identity.Device, got.Identity.Inode, got.Identity.Size)
		if err != nil {
			t.Fatal(err)
		}
		work.physical = reloadretention.PhysicalDisposition{Present: true, IdentityKey: key, ExpectedBytes: got.Identity.Size}
	}
	w := &ReloadRetentionWorker{storage: store, storagePath: root, identity: store.Identity(), active: func() bool { return true },
		lease: func(ctx context.Context, selected reloadobject.Locator, run func(context.Context, reloadobject.WriterProof) error) error {
			if selected != loc {
				return ErrReloadCleanupWorker
			}
			held := context.WithValue(ctx, cleanupLeaseKey{}, loc)
			return run(held, func(verifyCtx context.Context, requested reloadobject.Locator) error {
				if verifyCtx.Value(cleanupLeaseKey{}) != loc || requested != loc {
					return ErrReloadCleanupWorker
				}
				return nil
			})
		}}
	return w, work, live
}

func workerRawFile(t *testing.T, path, want string) {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil || string(data) != want {
		t.Fatalf("file %s not preserved: %v", path, err)
	}
}

func TestReloadRetentionCleanupWorkerExactWitnessAndUnknownAckReplay(t *testing.T) {
	w, work, live := setupCleanupWorker(t, "witness")
	ctx := context.Background()
	verifyCount, finalized := 0, 0
	inconclusive := errors.New("unknown final transaction outcome")
	work.recheck = func(ctx context.Context, proof reloadobject.WriterProof) error {
		verifyCount++
		loc, _ := reloadobject.ForSessionKey(work.registration.SessionKey)
		return proof(ctx, loc)
	}
	work.finalize = func(ctx context.Context, checked reloadretention.CleanupProof, proof reloadobject.WriterProof) error {
		finalized++
		loc, _ := reloadobject.ForSessionKey(work.registration.SessionKey)
		if checked != (reloadretention.CleanupProof{LocatorKey: loc.KeySHA256, IdentityKey: work.physical.IdentityKey,
			ConfirmedAbsent: true, ObservedUnix: checked.ObservedUnix}) || checked.ObservedUnix < work.detachedUnix {
			t.Fatalf("manager produced a wrong acknowledgement: %#v", checked)
		}
		if err := proof(ctx, loc); err != nil {
			t.Fatal(err)
		}
		if _, err := os.Lstat(live); !os.IsNotExist(err) {
			t.Fatalf("final SQL invoked without verified absence: %v", err)
		}
		if finalized == 1 {
			return inconclusive
		}
		return nil
	}
	if err := w.replay(ctx, work); !errors.Is(err, inconclusive) {
		t.Fatalf("first ambiguous commit was reported successful: %v", err)
	}
	if err := w.replay(ctx, work); err != nil {
		t.Fatalf("owned absent retry could not converge: %v", err)
	}
	if finalized != 2 || verifyCount < 8 {
		t.Fatalf("expected independent rereads on both attempts, checks=%d acknowledgements=%d", verifyCount, finalized)
	}
}

func TestReloadRetentionCleanupWorkerRefusesStaleWitnessOrUnfencedFilesystem(t *testing.T) {
	w, work, live := setupCleanupWorker(t, "witness")
	ctx := context.Background()
	finalized := false
	stale := reloadretention.ErrCleanupStale
	work.recheck = func(context.Context, reloadobject.WriterProof) error { return stale }
	work.finalize = func(context.Context, reloadretention.CleanupProof, reloadobject.WriterProof) error {
		finalized = true
		return nil
	}
	if err := w.replay(ctx, work); !errors.Is(err, stale) || finalized {
		t.Fatalf("stale outbox did not prevent I/O and finalization: %v", err)
	}
	workerRawFile(t, live, "witness")
	work.recheck = func(context.Context, reloadobject.WriterProof) error { return nil }
	if err := os.Rename(live, live+"-old"); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(live, []byte("foreign"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := w.replay(ctx, work); !errors.Is(err, reloadobject.ErrObjectIdentity) || finalized {
		t.Fatalf("same-size wrong inode did not resist retirement: %v", err)
	}
	workerRawFile(t, live, "foreign")
	workerRawFile(t, live+"-old", "witness")
	w.active = func() bool { return false }
	if err := w.replay(ctx, work); !errors.Is(err, ErrReloadCleanupWorker) || finalized {
		t.Fatalf("closed ordinary isolation did not block all cleanup: %v", err)
	}
}

func TestReloadRetentionCleanupWorkerRequiresSynchronousLeaseAndRejectsInheritedTx(t *testing.T) {
	w, work, live := setupCleanupWorker(t, "witness")
	ctx := context.Background()
	work.recheck = func(context.Context, reloadobject.WriterProof) error { return nil }
	work.finalize = func(context.Context, reloadretention.CleanupProof, reloadobject.WriterProof) error {
		t.Fatal("invalid application lease reached final SQL")
		return nil
	}
	if err := w.replay(context.WithValue(ctx, inventory.TxCtx{}, true), work); !errors.Is(err, ErrReloadCleanupWorker) {
		t.Fatalf("inherited transaction was admitted: %v", err)
	}
	w.lease = func(context.Context, reloadobject.Locator, func(context.Context, reloadobject.WriterProof) error) error {
		return nil
	}
	if err := w.replay(ctx, work); !errors.Is(err, ErrReloadCleanupWorker) {
		t.Fatalf("return without synchronous lease was accepted: %v", err)
	}
	workerRawFile(t, live, "witness")
}
