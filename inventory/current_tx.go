package inventory

import "context"

// WithCurrentTx binds a read to an already active transaction but never starts
// one. In particular, reusing a context after Commit/Rollback must not silently
// open and leak a replacement transaction. The existing transaction owner is
// still responsible for synchronization and lifetime, as for WithTx itself.
func WithCurrentTx[T TxOperator](ctx context.Context, client T) T {
	tx, _ := ctx.Value(TxCtx{}).(*Tx)
	if tx == nil {
		return client
	}
	root := tx
	for root.inherited && root.parent != nil {
		root = root.parent
	}
	if root.finished || root.tx == nil {
		return client
	}
	return client.SetClient(root.tx.Client()).(T)
}
