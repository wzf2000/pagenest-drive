//go:build linux && go1.24

package dbfs

import (
	"context"
	"time"

	"github.com/wzf2000/pagenest-drive/ent"
	"github.com/wzf2000/pagenest-drive/internal/reloadfence"
	"github.com/wzf2000/pagenest-drive/internal/reloadflow"
	"github.com/wzf2000/pagenest-drive/internal/reloadobject"
	"github.com/wzf2000/pagenest-drive/internal/reloadretention"
	"github.com/wzf2000/pagenest-drive/inventory"
	"github.com/wzf2000/pagenest-drive/inventory/types"
	"github.com/wzf2000/pagenest-drive/pkg/filemanager/fs"
)

// retainedReloadIndexes compare two independently unique durable names on the
// current application transaction. The physical side also relies on the
// installed driver gate refusing aliases into the reserved namespace.
func retainedReloadIndexes(ctx context.Context, db *ent.Client, reg reloadretention.Registration) error {
	entity, err := reloadretention.LookupRegistrationByEntity(ctx, db, reg.EntityID)
	if err != nil || entity != reg {
		return uploadfence.ErrRefused
	}
	locator, err := reloadretention.LookupRegistrationByLocator(ctx, db, reg.LocatorKey)
	if err != nil || locator != reg {
		return uploadfence.ErrRefused
	}
	return nil
}

func detachRetainedReloadOn(ctx context.Context, fc inventory.FileClient, tx *inventory.Tx, current ReloadUploadAuthority,
	reg reloadretention.Registration) error {
	detachCtx, err := inventory.WithExactRetainedDetach(ctx, tx, reg)
	if err != nil {
		return err
	}
	// No event returned to the general recycler can authorize an unlink.
	// The exclusive physical action will replay only the committed outbox.
	stale, diff, err := fc.Delete(detachCtx, []*ent.File{current.fileModel}, &types.EntityRecycleOption{UnlinkOnly: true})
	if err != nil {
		return err
	}
	if len(stale) != 1 || stale[0] == nil || stale[0].ID != current.entityModel.ID || stale[0].ReferenceCount != 0 ||
		stale[0].Source != current.Source || stale[0].RecycleOptions == nil || !stale[0].RecycleOptions.UnlinkOnly ||
		len(diff) != 1 || diff[current.fileModel.OwnerID] != -reg.TotalBytes {
		return uploadfence.ErrRefused
	}
	tx.AppendStorageDiff(diff)
	return nil
}

// ReloadRetainedUploadCancel is only called as the terminal callback of the
// authenticated Flow.Cancel for a privately registered session. The supplied
// observer is checked while the exact upload path and owner transaction are
// held. No unlink, cache eviction or stock recycler is done on this path.
func (f *DBFS) ReloadRetainedUploadCancel(session *fs.UploadSession, expected uploadflow.Session, generation string,
	next int64, storageRoot string, storage *reloadobject.StorageRoot, writerProof reloadobject.WriterProof) uploadflow.TerminalTransaction {
	return f.reloadUploadTerminalIn(session, expected, nil,
		func(ctx context.Context, fc inventory.FileClient, tx *inventory.Tx, current ReloadUploadAuthority, settle reloadUploadSettlement) ([]int, error) {
			reg, loc, err := retainedReloadRegistration(current, storageRoot)
			if err != nil || storage == nil || !storage.BindsCanonicalRoot(storageRoot) || writerProof == nil ||
				next < 0 || next > (reg.TotalBytes-1)/reg.ChunkBytes {
				return nil, uploadfence.ErrRefused
			}
			if err := retainedReloadIndexes(ctx, fc.GetClient(), reg); err != nil {
				return nil, err
			}
			inspect, cancel := context.WithTimeout(ctx, reloadRetirementObserveLimit)
			physical, err := retainedDiskObserver(storage, writerProof)(inspect, loc, next*reg.ChunkBytes)
			if err == nil {
				err = inspect.Err()
			}
			cancel()
			if err != nil {
				return nil, err
			}
			if _, err := reloadretention.CancelClaimedOn(ctx, tx, reg, generation, next, time.Now().Unix(), physical, settle); err != nil {
				return nil, err
			}
			return nil, detachRetainedReloadOn(ctx, fc, tx, current, reg)
		})
}
