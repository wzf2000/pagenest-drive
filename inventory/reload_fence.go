package inventory

import (
	"context"

	"github.com/wzf2000/pagenest-drive/internal/reloadfence"
)

var _ uploadfence.ApplicationTx = (*Tx)(nil)

// UploadFenceExecutor enlists the journal in the caller's current Ent
// transaction. It must never return a root pool or start a new transaction:
// SQLite may have one connection, and a separate commit would split journal,
// entity and quota state on every dialect.
func (t *Tx) UploadFenceExecutor() (uploadfence.Executor, error) {
	if t == nil || t.tx == nil || t.inherited || t.finished {
		return nil, uploadfence.ErrRefused
	}
	return t.tx.Client(), nil
}

// RequireUploadReloadTx returns the existing client without taking another SQL
// connection. The outer caller keeps ownership of rollback and commit.
func RequireUploadReloadTx[T TxOperator](ctx context.Context, client T) (T, *Tx, error) {
	root, _ := ctx.Value(TxCtx{}).(*Tx)
	if root == nil || root.tx == nil || root.inherited || root.finished {
		return client, nil, uploadfence.ErrRefused
	}
	bound, ok := client.SetClient(root.tx.Client()).(T)
	if !ok {
		return client, nil, uploadfence.ErrRefused
	}
	return bound, root, nil
}

// UploadOwnerLocked avoids treating ordinary read snapshots as write-current
// entity authority on SQLite, and preserves lock order on MariaDB.
func (t *Tx) UploadOwnerLocked(owner int) bool {
	if t == nil || t.inherited || t.finished || owner <= 0 {
		return false
	}
	_, found := t.storageLocks[owner]
	return found
}
