//go:build linux && go1.24

package manager

import (
	"context"
	"errors"

	"github.com/wzf2000/pagenest-drive/application/dependency"
	"github.com/wzf2000/pagenest-drive/ent"
	entuser "github.com/wzf2000/pagenest-drive/ent/user"
	"github.com/wzf2000/pagenest-drive/internal/reloadobject"
	"github.com/wzf2000/pagenest-drive/internal/reloadretention"
	"github.com/wzf2000/pagenest-drive/inventory"
	"github.com/wzf2000/pagenest-drive/pkg/filemanager/fs/dbfs"
)

// OpenRetentionSchedule composes the four maintenance lanes over this exact
// retained runtime's SQL pool and lease domain. It opens no listener and
// starts no goroutines. The dedicated launcher owns cadence and must drain
// Tick and close the schedule before closing this runtime. Stock startup
// deliberately has no call site.
func (r *ReloadRuntime) OpenRetentionSchedule(dep dependency.Dep) (*ReloadRetentionSchedule, error) {
	if r == nil || r.retained == nil || r.retained.closed.Load() || dep == nil || dep.DBClient() != r.db {
		return nil, ErrReloadCleanupWorker
	}
	state := r.retained
	if !state.scheduleOpened.CompareAndSwap(false, true) {
		return nil, ErrReloadCleanupWorker
	}
	ok := false
	defer func() {
		if !ok {
			state.scheduleOpened.Store(false)
		}
	}()
	users, hasher, locks := dep.UserClient(), dep.HashIDEncoder(), dep.LockSystem()
	if users == nil || users.GetClient() != r.db || hasher == nil || locks == nil {
		return nil, ErrReloadCleanupWorker
	}
	worker, err := r.OpenRetentionWorker(dep)
	if err != nil {
		return nil, err
	}
	schedule, err := NewReloadRetentionSchedule(worker, func(ctx context.Context, due reloadretention.Ready, cutoff int64) error {
		if ctx == nil || state.closed.Load() || due.Validate() != nil || inventory.UserFromContext(ctx) != nil ||
			ctx.Value(inventory.UserIDCtx{}) != nil {
			return ErrReloadCleanupWorker
		}
		loc, err := reloadobject.ForSessionKey(due.SessionKey)
		ownerID := int(due.OwnerID)
		if err != nil || loc.KeySHA256 != due.LocatorKey || ownerID <= 0 || int64(ownerID) != due.OwnerID {
			return ErrReloadCleanupWorker
		}
		return worker.withCleanupLease(ctx, loc, func(held context.Context, prove reloadobject.WriterProof) error {
			owner, err := r.db.User.Query().Where(entuser.IDEQ(ownerID), entuser.DeletedAtIsNil(),
				entuser.StatusEQ(entuser.StatusActive)).Select(entuser.FieldID).Only(held)
			if ent.IsNotFound(err) {
				return reloadretention.ErrCleanupStale
			}
			if err != nil {
				return err
			}
			// This is an internal quota/lock scope, not an authenticated
			// request. The DBFS transaction rechecks the current owner,
			// group, file, exact locator and lease before publishing work.
			// None of the ordinary FS adapters or cache is called here.
			files := dbfs.NewDatabaseFS(owner, worker.files, nil, nil, locks, nil, nil, hasher, users, nil, nil, nil)
			maintenance, ok := files.(*dbfs.DBFS)
			if !ok {
				return ErrReloadCleanupWorker
			}
			defer maintenance.Recycle()
			return maintenance.RetireReadyReload(held, due, cutoff, state.path, state.storage, prove)
		})
	})
	if err != nil {
		return nil, errors.Join(err, worker.Close())
	}
	active := schedule.active
	schedule.active = func(ctx context.Context) error {
		if ctx == nil || inventory.UserFromContext(ctx) != nil || ctx.Value(inventory.UserIDCtx{}) != nil {
			return ErrReloadCleanupWorker
		}
		return active(ctx)
	}
	ok = true
	return schedule, nil
}
