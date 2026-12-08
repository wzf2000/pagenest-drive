//go:build linux && go1.24

package manager

import (
	"context"
	"errors"
	"sync/atomic"
	"time"

	"github.com/cloudreve/Cloudreve/v4/ent"
	"github.com/cloudreve/Cloudreve/v4/internal/reloadobject"
	"github.com/cloudreve/Cloudreve/v4/internal/reloadretention"
	"github.com/cloudreve/Cloudreve/v4/inventory"
	"github.com/cloudreve/Cloudreve/v4/pkg/filemanager/driver/local"
)

var ErrReloadCleanupWorker = errors.New("retained upload cleanup authority is not established")

// ReloadRetentionCleanupLease is supplied by the trusted runtime composition.
// It holds exclusive writer/detachment/reattachment ownership of this exact
// locator for the entire synchronous invocation of run (exactly once), and
// supplies a proof which checks that same lease is still held. A request
// context, unrelated mutex, or simply calling run is not authority.
// The proof checks the lease itself, not SQL: the final transaction invokes
// it with an inventory Tx in its context and must not query a root SQL pool.
type ReloadRetentionCleanupLease func(ctx context.Context, loc reloadobject.Locator,
	run func(held context.Context, prove reloadobject.WriterProof) error) error

// ReloadRetentionWorker is a bounded, explicitly composed worker step. It
// cannot discover unbounded work, start a goroutine, or run ordinary recycle
// APIs. Composing it alone does not schedule it or enable retention.
type ReloadRetentionWorker struct {
	db          *ent.Client
	files       inventory.FileClient
	storage     *reloadobject.StorageRoot
	storagePath string
	identity    reloadobject.StorageIdentity
	lease       ReloadRetentionCleanupLease
	active      func() bool
	closed      atomic.Bool
}

// NewReloadRetentionWorker pins the existing physical root and the
// independently committed Ent pool. The inventory client must use that same
// pool, not a client inherited from an upload or caller's transaction.
func NewReloadRetentionWorker(db *ent.Client, files inventory.FileClient, storagePath string,
	expected reloadobject.StorageIdentity, lease ReloadRetentionCleanupLease) (*ReloadRetentionWorker, error) {
	if db == nil || files == nil || files.GetClient() != db || lease == nil || expected.Device == 0 ||
		expected.RootInode == 0 || expected.NamespaceInode == 0 || expected.RootInode == expected.NamespaceInode {
		return nil, ErrReloadCleanupWorker
	}
	if err := proveReloadCleanupRootPool(db); err != nil {
		return nil, err
	}
	storage, err := reloadobject.OpenStorageRoot(storagePath, expected)
	if err != nil {
		return nil, err
	}
	return &ReloadRetentionWorker{db: db, files: files, storage: storage, storagePath: storagePath,
		identity: expected, lease: lease, active: func() bool {
			return local.ReloadLocalIsolationConfirmsIdentity(storagePath, expected)
		}}, nil
}

// Ent's ordinary Tx method may accept a Debug-wrapped txDriver through
// its internal no-op nested transaction adapter. BeginTx requires the
// actual database dialect's independent transaction capability. Verify that
// capability with a statement-free rollback before any filesystem work.
func proveReloadCleanupRootPool(db *ent.Client) (err error) {
	if db == nil {
		return ErrReloadCleanupWorker
	}
	// Generated Ent BeginTx uses an unchecked capability assertion. An
	// unsupported driver is refusal, never fallback to an unproven reader.
	defer func() {
		if recover() != nil {
			err = ErrReloadCleanupWorker
		}
	}()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	transaction, err := db.BeginTx(ctx, nil)
	if err != nil || transaction == nil {
		return errors.Join(ErrReloadCleanupWorker, err)
	}
	if err := transaction.Rollback(); err != nil {
		return errors.Join(ErrReloadCleanupWorker, err)
	}
	return ctx.Err()
}

func (w *ReloadRetentionWorker) Close() error {
	if w == nil || w.storage == nil {
		return ErrReloadCleanupWorker
	}
	w.closed.Store(true)
	return w.storage.Close()
}

func (w *ReloadRetentionWorker) activeContext(ctx context.Context) error {
	if ctx == nil || w == nil || w.storage == nil || w.active == nil || w.lease == nil ||
		w.closed.Load() || !w.active() {
		return ErrReloadCleanupWorker
	}
	return ctx.Err()
}

func (w *ReloadRetentionWorker) allowed(ctx context.Context) error {
	if err := w.activeContext(ctx); err != nil {
		return err
	}
	if ctx.Value(inventory.TxCtx{}) != nil {
		return ErrReloadCleanupWorker
	}
	return nil
}

// withCleanupLease binds both lanes, during independent reads and during an
// explicitly opened final transaction, to the very same synchronous lease.
// Its proof makes no SQL queries and cannot accidentally borrow the root pool.
func (w *ReloadRetentionWorker) withCleanupLease(ctx context.Context, loc reloadobject.Locator,
	run func(context.Context, reloadobject.WriterProof) error) error {
	if err := w.allowed(ctx); err != nil {
		return err
	}
	var entered, completed, violated, accepting atomic.Bool
	var result error // published by completed.Store
	accepting.Store(true)
	leaseErr := w.lease(ctx, loc, func(held context.Context, writerProof reloadobject.WriterProof) (workErr error) {
		if !accepting.Load() || !entered.CompareAndSwap(false, true) {
			violated.Store(true)
			return ErrReloadCleanupWorker
		}
		defer func() {
			result = workErr
			completed.Store(true)
		}()
		if err := w.allowed(held); err != nil || writerProof == nil {
			return errors.Join(ErrReloadCleanupWorker, err)
		}
		proveLease := func(checkCtx context.Context, observed reloadobject.Locator) error {
			if !accepting.Load() || violated.Load() || observed != loc {
				return ErrReloadCleanupWorker
			}
			if err := w.activeContext(checkCtx); err != nil {
				return err
			}
			if err := ctx.Err(); err != nil {
				return err
			}
			return writerProof(checkCtx, loc)
		}
		if err := proveLease(held, loc); err != nil {
			return err
		}
		return run(held, proveLease)
	})
	accepting.Store(false)
	if !completed.Load() || violated.Load() {
		return errors.Join(ErrReloadCleanupWorker, leaseErr)
	}
	return errors.Join(result, leaseErr)
}

type reloadCleanupWork struct {
	registration reloadretention.Registration
	physical     reloadretention.PhysicalDisposition
	detachedUnix int64
	recheck      func(context.Context, reloadobject.WriterProof) error
	finalize     func(context.Context, reloadretention.CleanupProof, reloadobject.WriterProof) error
}

// RunCanceled processes only this exact pending tuple after observing its
// committed canceled fence and detached entity. Manual cancellation may
// precede expiry. No stock cancel/GC path, cache, or raw session ID is used.
func (w *ReloadRetentionWorker) RunCanceled(ctx context.Context, pending reloadretention.PendingCleanup) error {
	if err := w.allowed(ctx); err != nil {
		return err
	}
	owner := int(pending.OwnerID)
	want, err := reloadobject.ForSessionKey(pending.SessionKey)
	if err != nil || want.KeySHA256 != pending.LocatorKey || owner <= 0 || int64(owner) != pending.OwnerID {
		return ErrReloadCleanupWorker
	}
	return w.replay(ctx, reloadCleanupWork{
		registration: pending.Registration, physical: pending.Physical, detachedUnix: pending.RetiredUnix,
		recheck: func(held context.Context, proof reloadobject.WriterProof) error {
			loc, err := inventory.ReadCanceledRetainedOrphan(held, w.db, w.storagePath, pending, proof)
			if err == nil && loc != want {
				return ErrReloadCleanupWorker
			}
			return err
		},
		finalize: func(held context.Context, proof reloadretention.CleanupProof, lease reloadobject.WriterProof) error {
			return w.finalize(held, func(txCtx context.Context, tx *inventory.Tx) error {
				if err := inventory.LockStorageUsers(txCtx, tx, owner); err != nil {
					return err
				}
				return inventory.FinalizeCanceledRetainedOrphanOn(txCtx, tx, w.storagePath, pending, proof, lease)
			})
		},
	})
}

// RunCommittedOrphan processes one fully committed, now unreferenced entity,
// distinct from canceled uploads. Its durable handoff and proof cover the
// entire object, not any prefix or expiry cutoff.
func (w *ReloadRetentionWorker) RunCommittedOrphan(ctx context.Context, pending reloadretention.CommittedOrphan) error {
	if err := w.allowed(ctx); err != nil {
		return err
	}
	if err := pending.Validate(); err != nil {
		return err
	}
	loc, err := reloadobject.ForSessionKey(pending.SessionKey)
	if err != nil || loc.KeySHA256 != pending.LocatorKey {
		return ErrReloadCleanupWorker
	}
	return w.replay(ctx, reloadCleanupWork{
		registration: pending.Registration, physical: pending.Physical, detachedUnix: pending.OrphanedUnix,
		recheck: func(held context.Context, _ reloadobject.WriterProof) error {
			if _, err := reloadretention.ReadCommittedOrphanExact(held, w.db, pending); err != nil {
				return err
			}
			entity, err := inventory.ReadReloadCommittedOrphanEntity(held, w.db, w.storagePath, pending.Registration)
			if err == nil && entity == nil {
				return ErrReloadCleanupWorker
			}
			return err
		},
		finalize: func(held context.Context, proof reloadretention.CleanupProof, lease reloadobject.WriterProof) error {
			return w.finalize(held, func(txCtx context.Context, tx *inventory.Tx) error {
				if err := lease(txCtx, loc); err != nil {
					return err
				}
				if err := inventory.FinalizeReloadCommittedOrphanOn(txCtx, tx, w.storagePath, pending, proof); err != nil {
					return err
				}
				return lease(txCtx, loc)
			})
		},
	})
}

func (w *ReloadRetentionWorker) finalize(ctx context.Context, finalize func(context.Context, *inventory.Tx) error) error {
	if err := w.allowed(ctx); err != nil {
		return err
	}
	if w.db == nil || w.files == nil || w.files.GetClient() != w.db || finalize == nil {
		return ErrReloadCleanupWorker
	}
	files, tx, txCtx, err := inventory.WithTx(ctx, w.files)
	if err != nil {
		return err
	}
	unsubmitted := true
	defer func() {
		if unsubmitted {
			_ = inventory.Rollback(tx)
		}
	}()
	if files.GetClient() == nil || files.GetClient() == w.db || txCtx.Value(inventory.TxCtx{}) != tx {
		return ErrReloadCleanupWorker
	}
	if err := finalize(txCtx, tx); err != nil {
		return err
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	// On submission error commit is potentially unknown. Never recreate the
	// file or re-run against this old transaction; the next scheduler step
	// must start from a newly observed pending handoff.
	unsubmitted = false
	return inventory.Commit(tx)
}

func (w *ReloadRetentionWorker) replay(ctx context.Context, work reloadCleanupWork) error {
	if err := w.allowed(ctx); err != nil {
		return err
	}
	loc, err := reloadobject.ForSessionKey(work.registration.SessionKey)
	physical := work.physical
	if err != nil || work.registration.Validate() != nil || loc.KeySHA256 != work.registration.LocatorKey ||
		work.detachedUnix <= 0 || work.detachedUnix > time.Now().Unix() ||
		work.recheck == nil || work.finalize == nil || physical.Present != (physical.IdentityKey != "") ||
		physical.ExpectedBytes < 0 || physical.ExpectedBytes > work.registration.TotalBytes ||
		physical.Present != (physical.ExpectedBytes > 0) {
		return ErrReloadCleanupWorker
	}
	var match reloadobject.CommittedIdentityProof
	if physical.Present {
		match = func(_ context.Context, observed reloadobject.Locator, id reloadobject.FileIdentity) error {
			if loc != observed || id.Size != physical.ExpectedBytes {
				return reloadobject.ErrObjectIdentity
			}
			digest, err := reloadretention.PhysicalIdentityKey(loc.KeySHA256, id.Device, id.Inode, id.Size)
			if err != nil || digest != physical.IdentityKey {
				return reloadobject.ErrObjectIdentity
			}
			return nil
		}
	}
	return w.withCleanupLease(ctx, loc, func(held context.Context, proveLease reloadobject.WriterProof) error {
		prove := func(checkCtx context.Context, observed reloadobject.Locator) error {
			if err := w.allowed(checkCtx); err != nil {
				return err
			}
			if err := proveLease(checkCtx, observed); err != nil {
				return err
			}
			// This is a fresh committed, indexed outbox row and independent
			// association proof, not a remembered transaction return.
			if err := work.recheck(checkCtx, proveLease); err != nil {
				return err
			}
			return proveLease(checkCtx, observed)
		}
		if err := w.storage.ReplayAfterCommit(held, loc, physical.Present, match, prove); err != nil {
			return err
		}
		// A separate, freshly anchored descriptor verifies both original and
		// quarantine names, under the same live application writer exclusion.
		peer, err := reloadobject.OpenStorageRoot(w.storagePath, w.identity)
		if err != nil {
			return err
		}
		defer peer.Close()
		if err := peer.VerifyAbsent(held, loc, prove); err != nil {
			return err
		}
		observed := time.Now().Unix()
		if observed < work.detachedUnix {
			return ErrReloadCleanupWorker
		}
		if err := prove(held, loc); err != nil {
			return err
		}
		return work.finalize(held, reloadretention.CleanupProof{
			LocatorKey: loc.KeySHA256, IdentityKey: physical.IdentityKey, ConfirmedAbsent: true, ObservedUnix: observed,
		}, proveLease)
	})
}
