package dbfs

import (
	"context"

	"github.com/cloudreve/Cloudreve/v4/inventory"
	"github.com/cloudreve/Cloudreve/v4/pkg/serializer"
)

// lockStorageUsers is called only after application path locks are acquired,
// at the transaction boundary before the first file/entity mutation. Lock all
// owners plus actor FKs together; nested DBFS helpers only reuse these locks.
func (f *DBFS) lockStorageUsers(ctx context.Context, tx *inventory.Tx, owners ...int) error {
	ids := append([]int(nil), owners...)
	if f.user != nil && !inventory.IsAnonymousUser(f.user) {
		ids = append(ids, f.user.ID)
	}
	if actor := inventory.UserFromContext(ctx); actor != nil && !inventory.IsAnonymousUser(actor) {
		ids = append(ids, actor.ID)
	}
	if err := inventory.LockStorageUsers(ctx, tx, ids...); err != nil {
		return serializer.NewError(serializer.CodeDBError, "Failed to lock storage owners", err)
	}
	return nil
}
