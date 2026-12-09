package inventory

import (
	"context"
	"fmt"
	"sort"

	"github.com/wzf2000/pagenest-drive/ent"
	"github.com/wzf2000/pagenest-drive/ent/user"
	"github.com/wzf2000/pagenest-drive/pkg/logging"
)

type TxOperator interface {
	SetClient(newClient *ent.Client) TxOperator
	GetClient() *ent.Client
}

type (
	Tx struct {
		tx              *ent.Tx
		parent          *Tx
		inherited       bool
		finished        bool
		storageDiff     StorageDiff
		storageLocks    map[int]struct{}
		lastStorageLock int
	}

	// TxCtx is the context key for inherited transaction
	TxCtx struct{}
)

// LockStorageUsers takes user write locks before file/entity foreign-key writes.
// Without this ordering InnoDB can give two insert transactions a shared FK
// lock on their owner, then deadlock when both upgrade it to update Storage.
// The caller must acquire all application path locks first and pass the union
// of affected owners/actors at the outermost transaction boundary.
func LockStorageUsers(ctx context.Context, tx *Tx, ids ...int) error {
	root := tx
	for root.inherited {
		root = root.parent
	}
	if root.finished {
		return fmt.Errorf("cannot lock storage owners in a finished transaction")
	}
	ids = append([]int(nil), ids...)
	sort.Ints(ids)
	for _, id := range ids {
		if id <= 0 {
			return fmt.Errorf("invalid storage owner ID %d", id)
		}
		if _, locked := root.storageLocks[id]; !locked && id < root.lastStorageLock {
			return fmt.Errorf("storage owner lock order would descend from %d to %d; declare all owners before file writes", root.lastStorageLock, id)
		}
	}
	for _, id := range ids {
		if _, locked := root.storageLocks[id]; locked {
			continue
		}
		// A real UPDATE with a zero delta acquires an exclusive/current row
		// lock on every supported SQL dialect. SQLite gets its writer lock
		// before any SELECT, avoiding a deferred read-snapshot upgrade. The
		// normal user updated_at audit field is refreshed in this transaction.
		affected, err := root.tx.Client().User.Update().Where(user.ID(id), user.DeletedAtIsNil()).AddStorage(0).Save(ctx)
		if err != nil {
			return fmt.Errorf("failed to lock storage owner %d: %w", id, err)
		}
		if affected == 0 {
			// MySQL may report zero changed rows when both storage and the
			// second-precision updated_at stay unchanged. Confirm existence via
			// a current locking read, not an earlier repeatable-read snapshot.
			_, err := root.tx.Client().User.Query().Where(user.ID(id), user.DeletedAtIsNil(), storageQuotaCurrentRead).
				Unique(false).Select(user.FieldID).Only(ctx)
			if err != nil {
				return fmt.Errorf("failed to resolve unchanged storage owner lock %d: %w", id, err)
			}
		} else if affected != 1 {
			return fmt.Errorf("locking storage owner %d affected %d rows", id, affected)
		}
		if root.storageLocks == nil {
			root.storageLocks = make(map[int]struct{})
		}
		root.storageLocks[id] = struct{}{}
		root.lastStorageLock = id
	}
	return nil
}

// AppendStorageDiff appends the given storage diff to the transaction.
func (t *Tx) AppendStorageDiff(diff StorageDiff) {
	root := t
	for root.inherited {
		root = root.parent
	}

	if root.storageDiff == nil {
		root.storageDiff = diff
	} else {
		root.storageDiff.Merge(diff)
	}
}

// WithTx wraps the given inventory client with a transaction.
func WithTx[T TxOperator](ctx context.Context, c T) (T, *Tx, context.Context, error) {
	var txClient *ent.Client
	var txWrapper *Tx

	if txInherited, ok := ctx.Value(TxCtx{}).(*Tx); ok && !txInherited.finished {
		txWrapper = &Tx{inherited: true, tx: txInherited.tx, parent: txInherited}
	} else {
		tx, err := c.GetClient().Tx(ctx)
		if err != nil {
			return c, nil, ctx, fmt.Errorf("failed to create transaction: %w", err)
		}

		txWrapper = &Tx{inherited: false, tx: tx}
		ctx = context.WithValue(ctx, TxCtx{}, txWrapper)
	}

	txClient = txWrapper.tx.Client()
	return c.SetClient(txClient).(T), txWrapper, ctx, nil
}

func Rollback(tx *Tx) error {
	if !tx.inherited {
		tx.finished = true
		return tx.tx.Rollback()
	}

	return nil
}

func commit(tx *Tx) (bool, error) {
	if !tx.inherited {
		tx.finished = true
		return true, tx.tx.Commit()
	}
	return false, nil
}

func Commit(tx *Tx) error {
	_, err := commit(tx)
	return err
}

// CommitWithStorageDiff commits file mutations and their net storage changes
// atomically. An inherited transaction leaves both to the outermost owner.
func CommitWithStorageDiff(ctx context.Context, tx *Tx, _ logging.Logger, uc UserClient) error {
	if tx.inherited {
		return nil
	}

	// Never apply the counter on the root client after committing the files:
	// concurrent requests could both reserve the same remaining capacity, and a
	// failed counter write would leave an uncharged, committed placeholder.
	txUsers := uc.SetClient(tx.tx.Client()).(UserClient)
	if err := txUsers.ApplyStorageDiff(ctx, tx.storageDiff); err != nil {
		if rollbackErr := Rollback(tx); rollbackErr != nil {
			// A failed rollback is a database failure, not a clean quota denial.
			return fmt.Errorf("failed to apply storage diff (%v); rollback failed: %w", err, rollbackErr)
		}
		return fmt.Errorf("failed to apply storage diff: %w", err)
	}

	return Commit(tx)
}
