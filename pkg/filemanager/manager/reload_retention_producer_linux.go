//go:build linux && go1.24

package manager

import (
	"context"
	"time"

	"github.com/wzf2000/pagenest-drive/internal/reloadobject"
	"github.com/wzf2000/pagenest-drive/internal/reloadretention"
	"github.com/wzf2000/pagenest-drive/inventory"
)

// EnqueueCommittedCandidate proves one independently observed, unreferenced
// committed entity, and persists its exact full physical witness on a fresh
// transaction under the same locator lease. It never renames, unlinks, or
// changes the physical entity. An error returns no actionable handoff, even
// if the commit response was ambiguous or independent verification failed;
// the future consumer must rediscover and reread the durable outbox row.
func (w *ReloadRetentionWorker) EnqueueCommittedCandidate(ctx context.Context, registration reloadretention.Registration) (reloadretention.CommittedOrphan, error) {
	if err := w.allowed(ctx); err != nil {
		return reloadretention.CommittedOrphan{}, err
	}
	loc, err := reloadobject.ForSessionKey(registration.SessionKey)
	if err != nil || registration.Validate() != nil || loc.KeySHA256 != registration.LocatorKey || w.db == nil {
		return reloadretention.CommittedOrphan{}, ErrReloadCleanupWorker
	}
	var confirmed reloadretention.CommittedOrphan
	err = w.withCleanupLease(ctx, loc, func(held context.Context, proveLease reloadobject.WriterProof) error {
		proveCandidate := func(checkCtx context.Context, observed reloadobject.Locator) error {
			if err := w.allowed(checkCtx); err != nil {
				return err
			}
			if err := proveLease(checkCtx, observed); err != nil {
				return err
			}
			obj, err := inventory.ReadReloadCommittedOrphanEntity(checkCtx, w.db, w.storagePath, registration)
			if err != nil {
				return err
			}
			if obj == nil {
				return ErrReloadCleanupWorker
			}
			return proveLease(checkCtx, observed)
		}
		physical, err := w.observeCommittedCandidate(held, loc, registration.TotalBytes, proveCandidate)
		if err != nil {
			return err
		}
		if err := proveCandidate(held, loc); err != nil {
			return err
		}
		var tentative reloadretention.CommittedOrphan
		if err := w.finalize(held, func(txCtx context.Context, tx *inventory.Tx) error {
			if err := proveLease(txCtx, loc); err != nil {
				return err
			}
			var err error
			tentative, err = inventory.EnqueueReloadCommittedOrphanOn(txCtx, tx, w.storagePath, registration, time.Now().Unix(), physical)
			if err != nil {
				return err
			}
			if tentative.Registration != registration || tentative.Physical != physical || tentative.Validate() != nil {
				return ErrReloadCleanupWorker
			}
			return proveLease(txCtx, loc)
		}); err != nil {
			return err
		}
		if err := proveLease(held, loc); err != nil {
			return err
		}
		observed, err := reloadretention.ReadCommittedOrphanExact(held, w.db, tentative)
		if err != nil {
			return err
		}
		if observed != tentative {
			return ErrReloadCleanupWorker
		}
		if err := proveLease(held, loc); err != nil {
			return err
		}
		confirmed = observed
		return nil
	})
	if err != nil {
		return reloadretention.CommittedOrphan{}, err
	}
	return confirmed, nil
}

func (w *ReloadRetentionWorker) observeCommittedCandidate(ctx context.Context, loc reloadobject.Locator, exactBytes int64,
	proveCandidate reloadobject.WriterProof) (reloadretention.PhysicalDisposition, error) {
	if exactBytes <= 0 {
		return reloadretention.PhysicalDisposition{}, ErrReloadCleanupWorker
	}
	found, err := w.storage.Observe(ctx, loc, exactBytes, proveCandidate)
	if err != nil {
		return reloadretention.PhysicalDisposition{}, err
	}
	if !found.Present || found.Identity.Size != exactBytes {
		return reloadretention.PhysicalDisposition{}, ErrReloadCleanupWorker
	}
	id := found.Identity
	digest, err := reloadretention.PhysicalIdentityKey(loc.KeySHA256, id.Device, id.Inode, id.Size)
	if err != nil {
		return reloadretention.PhysicalDisposition{}, err
	}
	return reloadretention.PhysicalDisposition{Present: true, IdentityKey: digest, ExpectedBytes: id.Size}, nil
}
