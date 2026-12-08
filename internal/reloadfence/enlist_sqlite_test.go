//go:build ext_upload_fence_sqlite

package uploadfence

import (
	"context"
	"database/sql"
	"testing"
)

// Like the Ent root, it exposes direct SQL execution but not BeginTx.
type withoutPool struct{ Database }

type inventoryTransactionFixture struct{ tx *sql.Tx }

func (t inventoryTransactionFixture) UploadFenceExecutor() (Executor, error) {
	if t.tx == nil {
		return nil, ErrRefused
	}
	return t.tx, nil
}

func TestSQLiteEnlistmentUsesExistingTransactionWithOneConnection(t *testing.T) {
	f := newFenceSQLiteFixture(t, true)
	fenceApplicationTable(t, f)
	root := New(withoutPool{f.writer})
	root.now = f.left.now
	begin := func() *sql.Tx {
		t.Helper()
		tx, err := f.writer.BeginTx(f.ctx, nil)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = tx.Rollback() })
		return tx
	}
	for _, action := range []string{"rollback", "commit"} {
		tx := begin()
		epoch, err := root.RegisterOn(f.ctx, f.binding, inventoryTransactionFixture{tx})
		if err != nil {
			t.Fatal(err)
		}
		if err := fenceRecordOperation(f.ctx, tx, "reservation"); err != nil {
			t.Fatal(err)
		}
		_, err = f.right.Read(f.ctx, f.binding, epoch)
		fenceExpectRefused(t, "reserve still uncommitted", err)
		fenceOperationCount(t, f, "reservation", 0)
		if action == "rollback" {
			if err := tx.Rollback(); err != nil {
				t.Fatal(err)
			}
			_, err = f.right.Read(f.ctx, f.binding, epoch)
			fenceExpectRefused(t, "reserved generation rolled back", err)
			fenceOperationCount(t, f, "reservation", 0)
			continue
		}
		if err := tx.Commit(); err != nil {
			t.Fatal(err)
		}
		fenceOperationCount(t, f, "reservation", 1)
		for i := int64(0); i < 2; i++ {
			claim, err := root.StartChunk(f.ctx, f.binding, epoch, i)
			if err != nil {
				t.Fatal(err)
			}
			fenceFinish(t, f.ctx, root, claim)
		}
		final, err := root.StartChunk(f.ctx, f.binding, epoch, 2)
		if err != nil {
			t.Fatal(err)
		}
		fenceExpectRefused(t, "no separate app pool begin", root.FinishTerminal(f.ctx, final, func(context.Context, *sql.Tx) error {
			t.Fatal("Ent-like pool cannot instantiate independent SQL transaction")
			return nil
		}))
		for _, commit := range []bool{false, true} {
			tx := begin()
			if err := root.FinishTerminalOn(f.ctx, final, inventoryTransactionFixture{tx}); err != nil {
				t.Fatal(err)
			}
			if err := fenceRecordOperation(f.ctx, tx, "final"); err != nil {
				t.Fatal(err)
			}
			fenceCheckProgress(t, f.ctx, f.right, f.binding, epoch, Progress{Writing, 2, 8})
			fenceOperationCount(t, f, "final", 0)
			if !commit {
				if err := tx.Rollback(); err != nil {
					t.Fatal(err)
				}
				fenceCheckProgress(t, f.ctx, f.right, f.binding, epoch, Progress{Writing, 2, 8})
				fenceOperationCount(t, f, "final", 0)
				continue
			}
			if err := tx.Commit(); err != nil {
				t.Fatal(err)
			}
			fenceCheckProgress(t, f.ctx, f.right, f.binding, epoch, Progress{Committed, 3, 11})
			fenceOperationCount(t, f, "final", 1)
		}
	}
}
