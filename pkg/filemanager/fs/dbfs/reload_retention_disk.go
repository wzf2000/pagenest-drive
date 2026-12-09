//go:build linux && go1.24

package dbfs

import (
	"context"
	"time"

	"github.com/wzf2000/pagenest-drive/internal/reloadfence"
	"github.com/wzf2000/pagenest-drive/internal/reloadobject"
	"github.com/wzf2000/pagenest-drive/internal/reloadretention"
	"github.com/wzf2000/pagenest-drive/pkg/filemanager/driver/local"
)

// RetireReadyReload is the private maintenance composition's logical due
// step. The caller holds the same locator lease as live upload and reads.
// This call cannot remove bytes or receive a raw client path. Only a fresh
// committed outbox read can drive the physically destructive step.
func (f *DBFS) RetireReadyReload(ctx context.Context, r reloadretention.Ready, cutoffUnix int64, storageRoot string,
	storage *reloadobject.StorageRoot, prove reloadobject.WriterProof) error {
	if ctx == nil || storage == nil || prove == nil || r.Validate() != nil ||
		!local.ReloadLocalIsolationConfirmsIdentity(storageRoot, storage.Identity()) || !storage.BindsCanonicalRoot(storageRoot) {
		return uploadfence.ErrRefused
	}
	loc, err := reloadobject.ForSessionKey(r.SessionKey)
	if err != nil || loc.KeySHA256 != r.LocatorKey {
		return uploadfence.ErrRefused
	}
	if err := prove(ctx, loc); err != nil {
		return err
	}
	return f.expireRetainedReload(ctx, r, cutoffUnix, storageRoot, retainedDiskObserver(storage, prove))
}

// retainedDiskObserver never mutates the filesystem. The caller holds the
// appropriate writer exclusion for the supplied locator, and the proof
// must not query the root DB pool from within the application transaction.
func retainedDiskObserver(root *reloadobject.StorageRoot, proof reloadobject.WriterProof) reloadRetirementObserve {
	return func(ctx context.Context, loc reloadobject.Locator, bytes int64) (reloadretention.PhysicalDisposition, error) {
		seen, err := root.Observe(ctx, loc, bytes, proof)
		if err != nil || !seen.Present {
			return reloadretention.PhysicalDisposition{}, err
		}
		id := seen.Identity
		digest, err := reloadretention.PhysicalIdentityKey(loc.KeySHA256, id.Device, id.Inode, id.Size)
		if err != nil {
			return reloadretention.PhysicalDisposition{}, err
		}
		return reloadretention.PhysicalDisposition{Present: true, IdentityKey: digest, ExpectedBytes: id.Size}, nil
	}
}

// replayCommittedRetainedDisk translates a previously read durable outbox
// record into anchored I/O and an independently verified absence proof. The
// caller must hold exclusive namespace ownership, and proof must recheck the
// exact committed detachment/namespace lease. It is not enough to receive a
// PendingCleanup from RetireReadyOn or remember a transaction's return value.
// This bridge cannot be called by a stock upload, GC, or admin route; the new
// worker remains disabled until those routes exclude the protected namespace.
func replayCommittedRetainedDisk(ctx context.Context, root *reloadobject.StorageRoot,
	pending reloadretention.PendingCleanup, proof reloadobject.WriterProof) (reloadretention.CleanupProof, error) {
	reg, physical := pending.Registration, pending.Physical
	loc, err := reloadobject.ForSessionKey(reg.SessionKey)
	if ctx == nil || root == nil || proof == nil || err != nil || reg.Validate() != nil || loc.KeySHA256 != reg.LocatorKey ||
		pending.NextIndex < 0 || pending.NextIndex > (reg.TotalBytes-1)/reg.ChunkBytes ||
		physical.ExpectedBytes != pending.NextIndex*reg.ChunkBytes || physical.Present != (physical.ExpectedBytes > 0) ||
		physical.Present != (physical.IdentityKey != "") || pending.RetiredUnix <= 0 || pending.RetiredUnix > time.Now().Unix() {
		return reloadretention.CleanupProof{}, reloadretention.ErrCleanupProof
	}
	var matches reloadobject.CommittedIdentityProof
	if physical.Present {
		matches = func(_ context.Context, observed reloadobject.Locator, id reloadobject.FileIdentity) error {
			if observed != loc || id.Size != physical.ExpectedBytes {
				return reloadobject.ErrObjectIdentity
			}
			digest, err := reloadretention.PhysicalIdentityKey(loc.KeySHA256, id.Device, id.Inode, id.Size)
			if err != nil || digest != physical.IdentityKey {
				return reloadobject.ErrObjectIdentity
			}
			return nil
		}
	}
	if err := root.ReplayAfterCommit(ctx, loc, physical.Present, matches, proof); err != nil {
		return reloadretention.CleanupProof{}, err
	}
	if err := root.VerifyAbsent(ctx, loc, proof); err != nil {
		return reloadretention.CleanupProof{}, err
	}
	return reloadretention.CleanupProof{LocatorKey: loc.KeySHA256, IdentityKey: physical.IdentityKey,
		ConfirmedAbsent: true, ObservedUnix: time.Now().Unix()}, nil
}
