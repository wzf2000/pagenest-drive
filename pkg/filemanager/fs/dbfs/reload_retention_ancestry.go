package dbfs

import (
	"context"
	"errors"

	"github.com/wzf2000/pagenest-drive/inventory"
	"github.com/wzf2000/pagenest-drive/pkg/filemanager/fs"
	"github.com/wzf2000/pagenest-drive/pkg/serializer"
)

const maxRetainedRouteWalk = 100000

// Run after the app path lock and on the same SQL transaction as the route.
// Most mutators already have their storage owner's write lock. Rename, trash
// and ordinary move take it only when the lifecycle companion is present. A
// public-share copy retains its destination-only user lock.
func (f *DBFS) checkRetainedRoute(ctx context.Context, fc inventory.FileClient, tx *inventory.Tx, guard inventory.RetainedAncestryGuard,
	writerOwner int, extraOwners []int, roots ...inventory.RetainedAncestryRoot) error {
	if !guard.Enabled() {
		return nil
	}
	if len(extraOwners) > 0 {
		if err := f.lockStorageUsers(ctx, tx, extraOwners...); err != nil {
			return err
		}
	}
	err := guard.Check(ctx, fc, tx, writerOwner, maxRetainedRouteWalk, roots...)
	switch {
	case err == nil:
		return nil
	case errors.Is(err, inventory.ErrReloadRetainedEntity):
		return fs.ErrLockConflict.WithError(err)
	case errors.Is(err, inventory.ErrRetainedAncestryBoundary):
		return fs.ErrModified.WithError(err)
	default:
		return serializer.NewError(serializer.CodeDBError, "Failed to check upload state", err)
	}
}

func retainedRouteRoots(files []*File) []inventory.RetainedAncestryRoot {
	roots := make([]inventory.RetainedAncestryRoot, 0, len(files))
	for _, fi := range files {
		roots = append(roots, inventory.RetainedAncestryRoot{File: fi.Model})
	}
	return roots
}
