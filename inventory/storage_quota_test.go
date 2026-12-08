package inventory

import (
	"context"
	"errors"
	"fmt"
	"math"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"entgo.io/ent/dialect"
	"entgo.io/ent/dialect/sql"
	"github.com/cloudreve/Cloudreve/v4/ent"
	"github.com/cloudreve/Cloudreve/v4/ent/file"
	"github.com/cloudreve/Cloudreve/v4/ent/user"
	"github.com/cloudreve/Cloudreve/v4/inventory/types"
	"github.com/cloudreve/Cloudreve/v4/pkg/boolset"
	"github.com/cloudreve/Cloudreve/v4/pkg/conf"
	"github.com/cloudreve/Cloudreve/v4/pkg/hashid"
	"github.com/cloudreve/Cloudreve/v4/pkg/serializer"
)

type storageQuotaFixture struct {
	client, independent *ent.Client
	driver              *sql.Driver
	policy              *ent.StoragePolicy
	group               *ent.Group
	owner               *ent.User
	root                *ent.File
	hasher              hashid.Encoder
}

func newStorageQuotaFixture(t *testing.T, quota int64) *storageQuotaFixture {
	t.Helper()
	path := filepath.Join(t.TempDir(), "quota.db")
	open := func() (*ent.Client, *sql.Driver) {
		d, err := sql.Open("sqlite3", path+"?_pragma=busy_timeout(10000)&_pragma=journal_mode(WAL)")
		if err != nil {
			t.Fatal(err)
		}
		d.DB().SetMaxOpenConns(1)
		c := ent.NewClient(ent.Driver(d))
		t.Cleanup(func() { _ = c.Close() })
		return c, d
	}
	c, d := open()
	ctx := context.Background()
	if err := c.Schema.Create(ctx); err != nil {
		t.Fatal(err)
	}
	p, err := c.StoragePolicy.Create().SetName("quota-synthetic").SetType("local").Save(ctx)
	if err != nil {
		t.Fatal(err)
	}
	g, err := c.Group.Create().SetName("quota-synthetic").SetMaxStorage(quota).
		SetPermissions(&boolset.BooleanSet{}).SetStoragePolicyID(p.ID).Save(ctx)
	if err != nil {
		t.Fatal(err)
	}
	u, err := c.User.Create().SetEmail("quota@example.test").SetNick("quota-synthetic").SetGroup(g).Save(ctx)
	if err != nil {
		t.Fatal(err)
	}
	r, err := c.File.Create().SetName("").SetType(int(types.FileTypeFolder)).SetOwner(u).Save(ctx)
	if err != nil {
		t.Fatal(err)
	}
	h, err := hashid.New("quota-synthetic-tests")
	if err != nil {
		t.Fatal(err)
	}
	other, _ := open() // Independent database/sql pool: no shared application lock.
	return &storageQuotaFixture{client: c, independent: other, driver: d, policy: p, group: g, owner: u, root: r, hasher: h}
}

func (f *storageQuotaFixture) files(c *ent.Client) FileClient {
	return NewFileClient(c, conf.SQLiteDB, f.hasher)
}

func (f *storageQuotaFixture) reserve(c *ent.Client, name string, size int64) error {
	ctx := context.Background()
	fc, tx, ctx, err := WithTx(ctx, f.files(c))
	if err != nil {
		return err
	}
	if err := LockStorageUsers(ctx, tx, f.owner.ID); err != nil {
		_ = Rollback(tx)
		return err
	}
	_, _, diff, err := fc.CreateFile(ctx, f.root, &CreateFileParameters{
		Name: name, FileType: types.FileTypeFile, StoragePolicyID: f.policy.ID,
		EntityParameters: &EntityParameters{EntityType: types.EntityTypeVersion, Source: "synthetic/" + name, Size: size},
	})
	if err != nil {
		_ = Rollback(tx)
		return err
	}
	tx.AppendStorageDiff(diff)
	return CommitWithStorageDiff(ctx, tx, nil, NewUserClient(c))
}

func (f *storageQuotaFixture) used(t *testing.T) int64 {
	t.Helper()
	u, err := f.client.User.Get(context.Background(), f.owner.ID)
	if err != nil {
		t.Fatal(err)
	}
	return u.Storage
}

func quotaRefusal(err error) bool {
	var app serializer.AppError
	return errors.As(err, &app) && app.ErrCode() == serializer.CodeInsufficientCapacity
}

func (f *storageQuotaFixture) counts(t *testing.T, files, entities int) {
	t.Helper()
	ctx := context.Background()
	gotFiles, err := f.client.File.Query().Where(file.Type(int(types.FileTypeFile))).Count(ctx)
	if err != nil {
		t.Fatal(err)
	}
	gotEntities, err := f.client.Entity.Query().Count(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if gotFiles != files || gotEntities != entities {
		t.Fatalf("committed files/entities = %d/%d, want %d/%d", gotFiles, gotEntities, files, entities)
	}
}

func TestStorageQuotaConcurrentReservationsAreAtomicAcrossClients(t *testing.T) {
	f := newStorageQuotaFixture(t, 12*1024)
	start, results := make(chan struct{}), make(chan error, 2)
	for i, c := range []*ent.Client{f.client, f.independent} {
		go func(i int, c *ent.Client) {
			<-start // Never wait for the other transaction while holding a write lock.
			results <- f.reserve(c, fmt.Sprintf("concurrent-%d.bin", i), 8*1024)
		}(i, c)
	}
	close(start)
	accepted, refused := 0, 0
	for range 2 {
		select {
		case err := <-results:
			switch {
			case err == nil:
				accepted++
			case quotaRefusal(err):
				refused++
				// Match PrepareUpload's CodeDBError wrapper, manager's %w and
				// controllers.CreateUploadSession's serializer.Err rendering.
				wrapped := serializer.NewError(serializer.CodeDBError, "Failed to commit file upload preparation", err)
				if response := serializer.Err(context.Background(), fmt.Errorf("failed to prepare upload: %w", wrapped)); response.Code != serializer.CodeInsufficientCapacity {
					t.Fatalf("API wrapping hid exact quota code: %d", response.Code)
				}
			default:
				t.Fatalf("unexpected database/locking error is not a quota refusal: %v", err)
			}
		case <-time.After(20 * time.Second):
			t.Fatal("concurrent reservation did not finish")
		}
	}
	if accepted != 1 || refused != 1 || f.used(t) != 8*1024 {
		t.Fatalf("accepted=%d refused=%d used=%d; want 1/1/8192", accepted, refused, f.used(t))
	}
	f.counts(t, 1, 1) // The losing placeholder and entity must roll back too.
}

func TestStorageQuotaMultiOwnerFailureRollsBackFilesAndEarlierCounter(t *testing.T) {
	f := newStorageQuotaFixture(t, 12)
	ctx := context.Background()
	other, err := f.client.User.Create().SetEmail("other-quota@example.test").SetNick("other").SetGroup(f.group).SetStorage(12).Save(ctx)
	if err != nil {
		t.Fatal(err)
	}
	fc, tx, ctx, err := WithTx(ctx, f.files(f.client))
	if err != nil {
		t.Fatal(err)
	}
	if err := LockStorageUsers(ctx, tx, f.owner.ID, other.ID); err != nil {
		_ = Rollback(tx)
		t.Fatal(err)
	}
	_, _, diff, err := fc.CreateFile(ctx, f.root, &CreateFileParameters{Name: "rolled-back", FileType: types.FileTypeFile, StoragePolicyID: f.policy.ID,
		EntityParameters: &EntityParameters{EntityType: types.EntityTypeVersion, Size: 8, Source: "synthetic"}})
	if err != nil {
		_ = Rollback(tx)
		t.Fatal(err)
	}
	tx.AppendStorageDiff(diff)
	tx.AppendStorageDiff(StorageDiff{other.ID: 1})
	if err := CommitWithStorageDiff(ctx, tx, nil, NewUserClient(f.client)); !quotaRefusal(err) {
		t.Fatalf("expected exact quota refusal, got %v", err)
	}
	if got := f.used(t); got != 0 {
		t.Fatalf("earlier owner's counter escaped transaction rollback: %d", got)
	}
	other, err = f.client.User.Get(context.Background(), other.ID)
	if err != nil || other.Storage != 12 {
		t.Fatalf("rejected owner's storage changed: %v %v", other, err)
	}
	f.counts(t, 0, 0)
}

func TestStorageQuotaInheritedTransactionsApplyOnlyMergedNetDiff(t *testing.T) {
	f := newStorageQuotaFixture(t, 12)
	ctx := context.Background()
	if err := f.client.User.UpdateOne(f.owner).SetStorage(10).Exec(ctx); err != nil {
		t.Fatal(err)
	}
	outerUsers, outer, txCtx, err := WithTx(ctx, NewUserClient(f.client))
	if err != nil {
		t.Fatal(err)
	}
	if err := LockStorageUsers(txCtx, outer, f.owner.ID); err != nil {
		_ = Rollback(outer)
		t.Fatal(err)
	}
	_, inner, innerCtx, err := WithTx(txCtx, outerUsers)
	if err != nil {
		_ = Rollback(outer)
		t.Fatal(err)
	}
	inner.AppendStorageDiff(StorageDiff{f.owner.ID: 8})
	outer.AppendStorageDiff(StorageDiff{f.owner.ID: -7}) // Replacement/retention credit.
	if err := CommitWithStorageDiff(innerCtx, inner, nil, NewUserClient(f.client)); err != nil {
		_ = Rollback(outer)
		t.Fatal(err)
	}
	before, err := outerUsers.GetByID(txCtx, f.owner.ID)
	if err != nil || before.Storage != 10 {
		_ = Rollback(outer)
		t.Fatalf("inherited commit applied counters early: %v %v", before, err)
	}
	if err := CommitWithStorageDiff(txCtx, outer, nil, NewUserClient(f.client)); err != nil {
		t.Fatal(err)
	}
	if got := f.used(t); got != 11 {
		t.Fatalf("net storage=%d, want 11", got)
	}
	if err := f.client.Group.UpdateOne(f.group).SetMaxStorage(1).Exec(ctx); err != nil {
		t.Fatal(err)
	}
	if err := NewUserClient(f.client).ApplyStorageDiff(ctx, StorageDiff{f.owner.ID: -11}); err != nil || f.used(t) != 0 {
		t.Fatalf("an over-quota user must still be able to release storage: %v", err)
	}
}

func TestStorageQuotaConcurrentMultiOwnerPositiveAndNegativeDiffs(t *testing.T) {
	f := newStorageQuotaFixture(t, 20)
	ctx := context.Background()
	if err := f.client.User.UpdateOne(f.owner).SetStorage(10).Exec(ctx); err != nil {
		t.Fatal(err)
	}
	other, err := f.client.User.Create().SetEmail("transfer-quota@example.test").SetNick("transfer").SetGroup(f.group).SetStorage(10).Save(ctx)
	if err != nil {
		t.Fatal(err)
	}
	start, results := make(chan struct{}), make(chan error, 2)
	for i, c := range []*ent.Client{f.client, f.independent} {
		go func(i int, c *ent.Client) {
			<-start
			uc, tx, txCtx, err := WithTx(ctx, NewUserClient(c))
			if err != nil {
				results <- err
				return
			}
			if err := LockStorageUsers(txCtx, tx, f.owner.ID, other.ID); err != nil {
				_ = Rollback(tx)
				results <- err
				return
			}
			diff := int64(1 - 2*i)
			tx.AppendStorageDiff(StorageDiff{f.owner.ID: diff, other.ID: -diff})
			results <- CommitWithStorageDiff(txCtx, tx, nil, uc)
		}(i, c)
	}
	close(start)
	for range 2 {
		select {
		case err := <-results:
			if err != nil {
				t.Fatalf("mixed-owner lock/write failure: %v", err)
			}
		case <-time.After(20 * time.Second):
			t.Fatal("multi-owner transactions did not finish")
		}
	}
	other, err = f.client.User.Get(ctx, other.ID)
	if err != nil || f.used(t) != 10 || other.Storage != 10 {
		t.Fatalf("interleaved transfer counters differ: owner=%d other=%v error=%v", f.used(t), other, err)
	}
}

func TestStorageQuotaVersionAndCopyShareTheSameAtomicLimit(t *testing.T) {
	f := newStorageQuotaFixture(t, 20)
	ctx := context.Background()
	if err := f.reserve(f.client, "source", 8); err != nil {
		t.Fatal(err)
	}
	src, err := f.client.File.Query().Where(file.Name("source")).WithEntities().WithMetadata().Only(ctx)
	if err != nil {
		t.Fatal(err)
	}
	fc, tx, txCtx, err := WithTx(ctx, f.files(f.client))
	if err != nil {
		t.Fatal(err)
	}
	_, diff, err := fc.CreateEntity(txCtx, src, &EntityParameters{EntityType: types.EntityTypeVersion, StoragePolicyID: f.policy.ID, Size: 8, Source: "version"})
	if err != nil {
		_ = Rollback(tx)
		t.Fatal(err)
	}
	tx.AppendStorageDiff(diff)
	if err := CommitWithStorageDiff(txCtx, tx, nil, NewUserClient(f.client)); err != nil {
		t.Fatal(err)
	}
	src, err = f.client.File.Query().Where(file.ID(src.ID)).WithEntities().WithMetadata().Only(ctx)
	if err != nil {
		t.Fatal(err)
	}
	dst, err := f.client.File.Create().SetName("copy-destination").SetType(int(types.FileTypeFolder)).SetOwner(f.owner).SetParent(f.root).Save(ctx)
	if err != nil {
		t.Fatal(err)
	}
	fc, tx, txCtx, err = WithTx(ctx, f.files(f.client))
	if err != nil {
		t.Fatal(err)
	}
	_, diff, err = fc.Copy(txCtx, []*ent.File{src}, map[int][]*ent.File{src.FileChildren: {dst}})
	if err != nil {
		_ = Rollback(tx)
		t.Fatal(err)
	}
	tx.AppendStorageDiff(diff)
	if err := CommitWithStorageDiff(txCtx, tx, nil, NewUserClient(f.client)); !quotaRefusal(err) {
		t.Fatalf("copy of versioned file must be charged and rejected: %v", err)
	}
	if got := f.used(t); got != 16 {
		t.Fatalf("rejected copy changed version storage: %d", got)
	}
	f.counts(t, 1, 2)
}

func TestStorageQuotaDatabaseErrorsNeverCommitOrBecomeQuotaDenial(t *testing.T) {
	f := newStorageQuotaFixture(t, 12)
	if _, err := f.driver.DB().Exec("CREATE TRIGGER reject_storage BEFORE UPDATE OF storage ON users BEGIN SELECT RAISE(ABORT, 'synthetic-storage-write-fault'); END"); err != nil {
		t.Fatal(err)
	}
	err := f.reserve(f.client, "write-fault", 8)
	if err == nil || quotaRefusal(err) || !strings.Contains(err.Error(), "synthetic-storage-write-fault") {
		t.Fatalf("database failure was hidden or mislabeled: %v", err)
	}
	wrapped := serializer.NewError(serializer.CodeDBError, "Failed to commit file upload preparation", err)
	if response := serializer.Err(context.Background(), wrapped); response.Code != serializer.CodeDBError {
		t.Fatalf("database failure must remain API50001, got %d", response.Code)
	}
	if f.used(t) != 0 {
		t.Fatal("counter changed after rejected database write")
	}
	f.counts(t, 0, 0)
}

func TestStorageQuotaMissingAndSoftDeletedOwnersAreNotQuotaDenials(t *testing.T) {
	for _, mode := range []string{"missing", "soft-deleted"} {
		t.Run(mode, func(t *testing.T) {
			f := newStorageQuotaFixture(t, 12)
			id := f.owner.ID + 1000
			if mode == "soft-deleted" {
				id = f.owner.ID
				if err := f.client.User.UpdateOneID(id).SetDeletedAt(time.Now()).Exec(context.Background()); err != nil {
					t.Fatal(err)
				}
			}
			err := NewUserClient(f.client).ApplyStorageDiff(context.Background(), StorageDiff{id: 1})
			if err == nil || quotaRefusal(err) {
				t.Fatalf("invalid owner is not an exhausted quota: %v", err)
			}
		})
	}
}

func TestStorageQuotaMaxInt64AndZeroCapacityPreserveSemantics(t *testing.T) {
	f := newStorageQuotaFixture(t, math.MaxInt64)
	ctx := context.Background()
	if err := f.client.User.UpdateOne(f.owner).SetStorage(math.MaxInt64 - 1).Exec(ctx); err != nil {
		t.Fatal(err)
	}
	uc := NewUserClient(f.client)
	if err := uc.ApplyStorageDiff(ctx, StorageDiff{f.owner.ID: 1}); err != nil || f.used(t) != math.MaxInt64 {
		t.Fatalf("large quota's last byte rejected: %v", err)
	}
	if err := uc.ApplyStorageDiff(ctx, StorageDiff{f.owner.ID: 1}); !quotaRefusal(err) || f.used(t) != math.MaxInt64 {
		t.Fatalf("overflowing counter was accepted: %v", err)
	}
	if err := f.client.User.UpdateOne(f.owner).SetStorage(0).Exec(ctx); err != nil {
		t.Fatal(err)
	}
	if err := f.client.Group.UpdateOne(f.group).SetMaxStorage(0).Exec(ctx); err != nil {
		t.Fatal(err)
	}
	if err := uc.ApplyStorageDiff(ctx, StorageDiff{f.owner.ID: 1}); !quotaRefusal(err) {
		t.Fatalf("zero quota is not an unlimited-capacity sentinel: %v", err)
	}
	_, tx, txCtx, err := WithTx(ctx, uc)
	if err != nil {
		t.Fatal(err)
	}
	tx.AppendStorageDiff(StorageDiff{f.owner.ID: 0})
	if err := CommitWithStorageDiff(txCtx, tx, nil, uc); err != nil {
		t.Fatal("zero net changes must remain committable", err)
	}
}

func TestStorageQuotaConditionStaysInSingleUpdateForEveryDialect(t *testing.T) {
	for _, db := range []string{dialect.SQLite, dialect.MySQL, dialect.Postgres} {
		t.Run(db, func(t *testing.T) {
			builder := sql.Dialect(db)
			selector := builder.Select(user.FieldID).From(builder.Table(user.Table)).Where(sql.EQ(user.FieldID, 7))
			storageIncreaseFits(8192)(selector)
			query, args := builder.Update(user.Table).Add(user.FieldStorage, int64(8192)).FromSelect(selector).Query()
			normal := strings.NewReplacer("`", "", "\"", "").Replace(query)
			for _, part := range []string{"UPDATE users SET storage", "WHERE", "EXISTS (SELECT", "FROM groups AS storage_quota_group", "users.storage <= COALESCE(storage_quota_group.max_storage, 0) -", "storage_quota_group.id = users.group_users", "storage_quota_group.deleted_at IS NULL"} {
				if !strings.Contains(normal, part) {
					t.Fatalf("missing atomic clause %q in %s", part, query)
				}
			}
			if strings.Contains(normal, "FROM users") || !reflect.DeepEqual(args, []any{int64(8192), 7, int64(8192)}) {
				t.Fatalf("target-table subselect or missing bound quota args: %s %v", query, args)
			}
		})
	}
}
