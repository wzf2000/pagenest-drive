package inventory

import (
	"context"
	"fmt"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"entgo.io/ent/dialect"
	"entgo.io/ent/dialect/sql"
	"github.com/wzf2000/pagenest-drive/ent"
	"github.com/wzf2000/pagenest-drive/ent/user"
	"github.com/wzf2000/pagenest-drive/pkg/conf"
)

type storageLockStatement struct {
	query string
	args  []any
}

type storageLockTraceDriver struct {
	dialect.Driver
	mu          sync.Mutex
	statements  []storageLockStatement
	zeroChanged bool
}

func (d *storageLockTraceDriver) record(query string, args any) {
	d.mu.Lock()
	defer d.mu.Unlock()
	values, _ := args.([]any)
	d.statements = append(d.statements, storageLockStatement{query: query, args: append([]any(nil), values...)})
}

type storageLockUnchangedResult struct{ sql.Result }

func (storageLockUnchangedResult) RowsAffected() (int64, error) { return 0, nil }

func (d *storageLockTraceDriver) forceUnchanged(query string, value any) {
	if d.zeroChanged && strings.HasPrefix(query, "UPDATE `users`") {
		if result, ok := value.(*sql.Result); ok {
			*result = storageLockUnchangedResult{*result}
		}
	}
}

func (d *storageLockTraceDriver) Exec(ctx context.Context, query string, args, value any) error {
	d.record(query, args)
	if err := d.Driver.Exec(ctx, query, args, value); err != nil {
		return err
	}
	d.forceUnchanged(query, value)
	return nil
}

func (d *storageLockTraceDriver) Query(ctx context.Context, query string, args, value any) error {
	d.record(query, args)
	return d.Driver.Query(ctx, query, args, value)
}

func (d *storageLockTraceDriver) Tx(ctx context.Context) (dialect.Tx, error) {
	tx, err := d.Driver.Tx(ctx)
	if err != nil {
		return nil, err
	}
	return &storageLockTraceTx{Tx: tx, driver: d}, nil
}

type storageLockTraceTx struct {
	dialect.Tx
	driver *storageLockTraceDriver
}

func (tx *storageLockTraceTx) Exec(ctx context.Context, query string, args, value any) error {
	tx.driver.record(query, args)
	if err := tx.Tx.Exec(ctx, query, args, value); err != nil {
		return err
	}
	tx.driver.forceUnchanged(query, value)
	return nil
}

func (tx *storageLockTraceTx) Query(ctx context.Context, query string, args, value any) error {
	tx.driver.record(query, args)
	return tx.Tx.Query(ctx, query, args, value)
}

func TestStorageQuotaEarlyLockExecutesZeroDeltaUpdateBeforeForeignKeys(t *testing.T) {
	f := newStorageQuotaFixture(t, 12)
	d := &storageLockTraceDriver{Driver: f.driver}
	c := ent.NewClient(ent.Driver(d)) // Fixture owns and closes the underlying pool.
	if err := f.reserve(c, "early-lock", 8); err != nil {
		t.Fatal(err)
	}
	lock, fileInsert, entityInsert, charge := -1, -1, -1, -1
	for index, statement := range d.statements {
		switch {
		case strings.HasPrefix(statement.query, "UPDATE `users`"):
			if len(statement.args) >= 2 && statement.args[1] == int64(0) {
				lock = index
				if !strings.Contains(statement.query, "COALESCE(`users`.`storage`, 0) + ?") {
					t.Fatalf("zero delta was optimized away: %s", statement.query)
				}
			} else {
				charge = index
			}
		case strings.HasPrefix(statement.query, "INSERT INTO `files`"):
			fileInsert = index
		case strings.HasPrefix(statement.query, "INSERT INTO `entities`"):
			entityInsert = index
		}
		if strings.Contains(statement.query, "FOR UPDATE") {
			t.Fatal("SQLite must never receive FOR UPDATE")
		}
	}
	if lock < 0 || fileInsert <= lock || entityInsert <= lock || charge <= fileInsert || charge <= entityInsert {
		t.Fatalf("expected actual user lock UPDATE before FK inserts before quota guard: lock=%d file=%d entity=%d charge=%d", lock, fileInsert, entityInsert, charge)
	}
	if f.used(t) != 8 {
		t.Fatal("zero-delta lock changed the final reservation charge")
	}
}

func TestStorageQuotaEarlyLocksSortDeduplicateAndRejectLateDescendingOwner(t *testing.T) {
	f := newStorageQuotaFixture(t, 12)
	ctx := context.Background()
	other, err := f.client.User.Create().SetEmail("lock-other@example.test").SetNick("other").SetGroup(f.group).Save(ctx)
	if err != nil {
		t.Fatal(err)
	}
	d := &storageLockTraceDriver{Driver: f.driver}
	c := ent.NewClient(ent.Driver(d))
	uc, tx, txCtx, err := WithTx(ctx, NewUserClient(c))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = Rollback(tx) }()
	if err := LockStorageUsers(txCtx, tx, other.ID, f.owner.ID, other.ID); err != nil {
		t.Fatal(err)
	}
	_, inherited, innerCtx, err := WithTx(txCtx, uc)
	if err != nil {
		t.Fatal(err)
	}
	if err := LockStorageUsers(innerCtx, inherited, other.ID, f.owner.ID); err != nil {
		t.Fatal("nested reuse of already held owners must be idempotent", err)
	}
	var order []int
	for _, statement := range d.statements {
		if strings.HasPrefix(statement.query, "UPDATE `users`") {
			order = append(order, statement.args[len(statement.args)-1].(int))
		}
	}
	if !reflect.DeepEqual(order, []int{f.owner.ID, other.ID}) {
		t.Fatalf("user locks not acquired once each in numeric order: %v", order)
	}
	if err := Rollback(tx); err != nil {
		t.Fatal(err)
	}
	_, tx, txCtx, err = WithTx(ctx, NewUserClient(c))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = Rollback(tx) }()
	if err := LockStorageUsers(txCtx, tx, other.ID); err != nil {
		t.Fatal(err)
	}
	if err := LockStorageUsers(txCtx, tx, f.owner.ID); err == nil || quotaRefusal(err) {
		t.Fatalf("late descending lock must be a lock-order error, not quota denial: %v", err)
	}
}

func TestStorageQuotaEarlyLockZeroChangedRowsStillConfirmsOwner(t *testing.T) {
	f := newStorageQuotaFixture(t, 12)
	d := &storageLockTraceDriver{Driver: f.driver, zeroChanged: true}
	c := ent.NewClient(ent.Driver(d))
	_, tx, txCtx, err := WithTx(context.Background(), NewUserClient(c))
	if err != nil {
		t.Fatal(err)
	}
	if err := LockStorageUsers(txCtx, tx, f.owner.ID); err != nil {
		_ = Rollback(tx)
		t.Fatal("unchanged existing row is not missing", err)
	}
	if err := Commit(tx); err != nil {
		t.Fatal(err)
	}
	updates, selects := 0, 0
	for _, statement := range d.statements {
		if strings.HasPrefix(statement.query, "UPDATE `users`") {
			updates++
		}
		if strings.HasPrefix(statement.query, "SELECT") && strings.Contains(statement.query, "FROM `users`") {
			selects++
		}
	}
	if updates != 1 || selects != 1 || f.used(t) != 0 {
		t.Fatalf("expected actual UPDATE then explicit unchanged-row diagnosis: updates=%d selects=%d", updates, selects)
	}
}

func TestStorageQuotaEarlyLockInvalidOwnersAreDatabaseErrors(t *testing.T) {
	for _, mode := range []string{"missing", "deleted"} {
		t.Run(mode, func(t *testing.T) {
			f := newStorageQuotaFixture(t, 12)
			id := f.owner.ID + 100
			if mode == "deleted" {
				id = f.owner.ID
				if err := f.client.User.UpdateOneID(id).SetDeletedAt(time.Now()).Exec(context.Background()); err != nil {
					t.Fatal(err)
				}
			}
			_, tx, txCtx, err := WithTx(context.Background(), NewUserClient(f.client))
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = Rollback(tx) }()
			if err := LockStorageUsers(txCtx, tx, id); err == nil || quotaRefusal(err) {
				t.Fatalf("invalid lock owner must not become quota refusal: %v", err)
			}
		})
	}
}

func TestStorageQuotaEarlyLockZeroDeltaAndCurrentReadDialectSQL(t *testing.T) {
	for _, db := range []string{dialect.SQLite, dialect.MySQL, dialect.Postgres} {
		t.Run(db, func(t *testing.T) {
			b := sql.Dialect(db)
			query, args := b.Update(user.Table).Add(user.FieldStorage, int64(0)).Where(sql.EQ(user.FieldID, 7)).Query()
			if !strings.Contains(query, "UPDATE") || !strings.Contains(query, "COALESCE") || !reflect.DeepEqual(args, []any{int64(0), 7}) {
				t.Fatalf("zero UPDATE missing for %s: %s %v", db, query, args)
			}
			s := b.Select(user.FieldID).From(b.Table(user.Table)).Where(sql.EQ(user.FieldID, 7))
			storageQuotaCurrentRead(s)
			read, _ := s.Query()
			if got := strings.Contains(read, "FOR UPDATE"); got != (db != dialect.SQLite) {
				t.Fatal(fmt.Sprintf("wrong current-read clause for %s: %s", db, read))
			}
		})
	}
}

func TestStorageQuotaNewShareTakesOwnerLockBeforeBothForeignKeys(t *testing.T) {
	f := newStorageQuotaFixture(t, 12)
	d := &storageLockTraceDriver{Driver: f.driver}
	c := ent.NewClient(ent.Driver(d))
	shares := NewShareClient(c, conf.SQLiteDB, f.hasher)
	created, err := shares.Upsert(context.Background(), &CreateShareParams{OwnerID: f.owner.ID, FileID: f.root.ID, Password: "synthetic-test-only"})
	if err != nil {
		t.Fatal(err)
	}
	lock, insert := -1, -1
	for index, statement := range d.statements {
		if strings.HasPrefix(statement.query, "UPDATE `users`") {
			lock = index
		}
		if strings.HasPrefix(statement.query, "INSERT INTO `shares`") {
			insert = index
		}
	}
	if lock < 0 || insert <= lock || f.used(t) != 0 {
		t.Fatalf("share must acquire owner first without charging storage: lock=%d share=%d used=%d", lock, insert, f.used(t))
	}
	if _, err := created.QueryUser().Only(context.Background()); err != nil {
		t.Fatal("returned new share must be unwrapped after its root transaction commits", err)
	}
	before := len(d.statements)
	if _, err := shares.Upsert(context.Background(), &CreateShareParams{Existed: created, RemainDownloads: 2}); err != nil {
		t.Fatal(err)
	}
	for _, statement := range d.statements[before:] {
		if strings.HasPrefix(statement.query, "UPDATE `users`") {
			t.Fatal("existing share edits must not expand to user lock/update")
		}
	}
}
