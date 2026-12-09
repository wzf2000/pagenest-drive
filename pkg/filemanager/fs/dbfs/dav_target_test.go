package dbfs

import (
	"context"
	"encoding/json"
	"errors"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"entgo.io/ent/dialect/sql"
	"github.com/wzf2000/pagenest-drive/ent"
	"github.com/wzf2000/pagenest-drive/ent/entity"
	"github.com/wzf2000/pagenest-drive/ent/file"
	"github.com/wzf2000/pagenest-drive/ent/task"
	"github.com/wzf2000/pagenest-drive/ent/user"
	"github.com/wzf2000/pagenest-drive/inventory"
	"github.com/wzf2000/pagenest-drive/inventory/types"
	"github.com/wzf2000/pagenest-drive/pkg/boolset"
	"github.com/wzf2000/pagenest-drive/pkg/cache"
	"github.com/wzf2000/pagenest-drive/pkg/conf"
	"github.com/wzf2000/pagenest-drive/pkg/filemanager/fs"
	"github.com/wzf2000/pagenest-drive/pkg/filemanager/lock"
	"github.com/wzf2000/pagenest-drive/pkg/hashid"
	"github.com/wzf2000/pagenest-drive/pkg/logging"
	"github.com/wzf2000/pagenest-drive/pkg/queue"
	"github.com/wzf2000/pagenest-drive/pkg/serializer"
	"github.com/wzf2000/pagenest-drive/pkg/setting"
	"github.com/gofrs/uuid"
	"golang.org/x/tools/container/intsets"
)

type davTestSettings struct{ setting.Provider }

func (davTestSettings) DBFS(context.Context) *setting.DBFS { return &setting.DBFS{MaxPageSize: 1000} }

type davBeforeLockFileClient struct {
	inventory.FileClient
	once   sync.Once
	before func()
}

func (c *davBeforeLockFileClient) GetByIDs(ctx context.Context, ids []int, page int) ([]*ent.File, int, error) {
	c.once.Do(c.before)
	return c.FileClient.GetByIDs(ctx, ids, page)
}

type davDatabaseFixture struct {
	t      *testing.T
	client *ent.Client
	user   *ent.User
	policy *ent.StoragePolicy
	root   *ent.File
	hasher hashid.Encoder
	locks  lock.LockSystem
	logger logging.Logger
}

func newDAVDatabaseFixture(t *testing.T) *davDatabaseFixture {
	t.Helper()
	ctx := context.Background()
	driver, err := sql.Open("sqlite3", filepath.Join(t.TempDir(), "dav.db"))
	if err != nil {
		t.Fatal(err)
	}
	driver.DB().SetMaxOpenConns(1)
	client := ent.NewClient(ent.Driver(driver))
	t.Cleanup(func() { _ = client.Close() })
	if err = client.Schema.Create(ctx); err != nil {
		t.Fatal(err)
	}
	policy, err := client.StoragePolicy.Create().SetName("synthetic").SetType("local").Save(ctx)
	if err != nil {
		t.Fatal(err)
	}
	group, err := client.Group.Create().SetName("synthetic").SetPermissions(&boolset.BooleanSet{}).SetMaxStorage(1000000).SetSettings(&types.GroupSetting{MaxWalkedFiles: 1000}).SetStoragePolicyID(policy.ID).Save(ctx)
	if err != nil {
		t.Fatal(err)
	}
	u, err := client.User.Create().SetEmail("dav-unit@example.test").SetNick("synthetic").SetGroup(group).SetStatus(user.StatusActive).Save(ctx)
	if err != nil {
		t.Fatal(err)
	}
	u.Edges.Group = group
	root, err := client.File.Create().SetName("").SetType(int(types.FileTypeFolder)).SetOwner(u).Save(ctx)
	if err != nil {
		t.Fatal(err)
	}
	hasher, err := hashid.New("ext-synthetic-dav-test")
	if err != nil {
		t.Fatal(err)
	}
	l := logging.NewConsoleLogger(logging.LevelError)
	return &davDatabaseFixture{t: t, client: client, user: u, policy: policy, root: root, hasher: hasher, logger: l, locks: lock.NewMemLS(hasher, l)}
}

func (f *davDatabaseFixture) folder(parent *ent.File, name string) *ent.File {
	f.t.Helper()
	p, e := f.client.File.Create().SetName(name).SetType(int(types.FileTypeFolder)).SetOwner(f.user).SetParent(parent).Save(context.Background())
	if e != nil {
		f.t.Fatal(e)
	}
	return p
}
func (f *davDatabaseFixture) document(parent *ent.File, name string, size int64) *ent.File {
	f.t.Helper()
	ctx := context.Background()
	p, e := f.client.File.Create().SetName(name).SetType(int(types.FileTypeFile)).SetSize(size).SetOwner(f.user).SetParent(parent).Save(ctx)
	if e != nil {
		f.t.Fatal(e)
	}
	obj, e := f.client.Entity.Create().SetType(int(types.EntityTypeVersion)).SetSource("synthetic-not-a-real-object").SetSize(size).SetStoragePolicy(f.policy).SetUser(f.user).AddFile(p).Save(ctx)
	if e != nil {
		f.t.Fatal(e)
	}
	if e = f.client.File.UpdateOne(p).SetPrimaryEntity(obj.ID).Exec(ctx); e != nil {
		f.t.Fatal(e)
	}
	if e = f.client.User.UpdateOne(f.user).AddStorage(size).Exec(ctx); e != nil {
		f.t.Fatal(e)
	}
	return p
}
func (f *davDatabaseFixture) databaseFS() *DBFS {
	f.t.Helper()
	u, e := f.client.User.Get(context.Background(), f.user.ID)
	if e != nil {
		f.t.Fatal(e)
	}
	u.Edges.Group = f.user.Edges.Group
	// Policy reads must exercise the same SQL client as production: a stubbed
	// GetByGroup would hide queries escaping an already held single-connection
	// transaction during DAV COPY/MOVE admission.
	return NewDatabaseFS(u, inventory.NewFileClient(f.client, conf.SQLiteDB, f.hasher), nil, f.logger, f.locks, davTestSettings{}, inventory.NewStoragePolicyClient(f.client, nil), f.hasher, inventory.NewUserClient(f.client), cache.NewMemoStore("", f.logger), cache.NewMemoStore("", f.logger), nil).(*DBFS)
}

func TestDAVLegacyPolicyReadsUseActiveSingleConnectionTransaction(t *testing.T) {
	f := newDAVDatabaseFixture(t) // SQLite MaxOpenConns(1).
	source := f.document(f.root, "before.txt", 13)
	db := f.databaseFS()
	defer db.Recycle()
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	fc, tx, txCtx, err := inventory.WithTx(ctx, db.fileClient)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = inventory.Rollback(tx) }()
	parent := &File{Model: f.root, OwnerModel: f.user}
	policy, err := db.getPreferredPolicy(txCtx, parent)
	if err != nil || policy.ID != f.policy.ID {
		t.Fatal("legacy policy query escaped the active transaction", err)
	}
	if err := db.validateCopyDestination(txCtx, parent, "after.txt", 13); err != nil {
		t.Fatal("legacy COPY admission escaped the active transaction", err)
	}
	if _, err := db.renameStoragePolicy(txCtx, &File{Model: source, OwnerModel: f.user}); err != nil {
		t.Fatal("legacy MOVE admission escaped the active transaction", err)
	}
	if _, err := fc.Rename(txCtx, source, "after.txt"); err != nil {
		t.Fatal(err)
	}
	if err := inventory.Commit(tx); err != nil {
		t.Fatal(err)
	}
	if renamed := f.child(f.root, "after.txt"); renamed.ID != source.ID {
		t.Fatal("admitted transaction did not commit its metadata change")
	}
}

func TestDAVLegacySingleConnectionRealPolicyCopyMoveCompletes(t *testing.T) {
	for _, operation := range []string{"copy", "move", "copy-overwrite", "move-overwrite"} {
		t.Run(operation, func(t *testing.T) {
			f := newDAVDatabaseFixture(t) // SQLite MaxOpenConns(1), no policy mock.
			source := f.document(f.root, "source.txt", 13)
			destination := f.folder(f.root, "destination")
			isCopy := operation == "copy" || operation == "copy-overwrite"
			overwrite := operation == "copy-overwrite" || operation == "move-overwrite"
			var old *ent.File
			if overwrite {
				old = f.document(destination, "target.txt", 11)
			}
			db := f.databaseFS()
			defer db.Recycle()
			ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
			defer cancel()
			options := &DAVCopyMoveOptions{DestinationName: "target.txt", Depth: intsets.MaxInt, Overwrite: overwrite}
			if err := db.MoveOrCopy(WithDAVCopyMove(ctx, options), []*fs.URI{davURI(t, "/source.txt")}, davURI(t, "/destination"), isCopy); err != nil {
				t.Fatal("real SQL policy admission blocked its own active transaction", err)
			}
			actual := f.child(destination, "target.txt")
			if actual.Size != 13 || actual.PrimaryEntity == 0 || options.Replaced != overwrite {
				t.Fatal("DAV metadata or overwrite result is incorrect")
			}
			if overwrite && (actual.ID == old.ID || len(options.StaleEntities) != 1 || options.RecycleTask == nil) {
				t.Fatal("overwrite did not atomically replace the target with durable cleanup intent")
			}
			if isCopy && f.child(f.root, "source.txt").ID != source.ID {
				t.Fatal("COPY removed or replaced its source")
			}
			if !isCopy && actual.ID != source.ID {
				t.Fatal("MOVE did not preserve source identity")
			}
			wantStorage, wantRefs := int64(13), 1
			if isCopy {
				wantStorage, wantRefs = 26, 2
			}
			owner, err := f.client.User.Get(context.Background(), f.user.ID)
			if err != nil || owner.Storage != wantStorage {
				t.Fatal("DAV quota was not committed atomically", err)
			}
			primary, err := f.client.Entity.Get(context.Background(), actual.PrimaryEntity)
			if err != nil || primary.ReferenceCount != wantRefs {
				t.Fatal("DAV entity reference count is incorrect", err)
			}
		})
	}
}
func davURI(t *testing.T, p string) *fs.URI {
	t.Helper()
	u, e := fs.NewUriFromString("cloudreve://my" + p)
	if e != nil {
		t.Fatal(e)
	}
	return u
}
func (f *davDatabaseFixture) operation(src, parent, name string, copy, overwrite bool, depth int) (*DAVCopyMoveOptions, error) {
	db := f.databaseFS()
	defer db.Recycle()
	opts := &DAVCopyMoveOptions{DestinationName: name, Depth: depth, Overwrite: overwrite}
	e := db.MoveOrCopy(WithDAVCopyMove(context.Background(), opts), []*fs.URI{davURI(f.t, src)}, davURI(f.t, parent), copy)
	return opts, e
}
func (f *davDatabaseFixture) child(parent *ent.File, name string) *ent.File {
	f.t.Helper()
	p, e := f.client.File.Query().Where(file.FileChildren(parent.ID), file.Name(name)).Only(context.Background())
	if e != nil {
		f.t.Fatal(e)
	}
	return p
}

func TestOrdinaryCopyClassifiesDeletedSourceAndRollsBackBatch(t *testing.T) {
	f := newDAVDatabaseFixture(t)
	ctx := context.Background()
	healthy := f.document(f.root, "healthy.txt", 11)
	stale := f.document(f.root, "stale.txt", 13)
	destination := f.folder(f.root, "destination")
	staleURI := davURI(t, "/stale.txt")
	destinationURI := davURI(t, "/destination")
	db := f.databaseFS()
	defer db.Recycle()
	deleter := f.databaseFS()
	defer deleter.Recycle()

	// Copy has loaded both sources when it validates its destination lock.
	// Commit the competing delete before the copy opens its transaction.
	deleted := false
	db.fileClient = &davBeforeLockFileClient{FileClient: db.fileClient, before: func() {
		recycled, err := deleter.Delete(ctx, []*fs.URI{staleURI})
		if err != nil || len(recycled) != 1 {
			t.Fatalf("hard delete did not retire the source: entities=%d, %v", len(recycled), err)
		}
		deleted = true
	}}
	err := db.MoveOrCopy(ctx, []*fs.URI{davURI(t, "/healthy.txt"), staleURI}, destinationURI, true)
	var conflict serializer.AppError
	if !deleted || !errors.Is(err, inventory.ErrStaleEntityReference) ||
		!errors.As(err, &conflict) || conflict.ErrCode() != serializer.CodeConflict {
		t.Fatalf("copy did not report the stale entity as a conflict: %v", err)
	}
	if n, err := f.client.File.Query().Where(file.FileChildren(destination.ID)).Count(ctx); err != nil || n != 0 {
		t.Fatalf("failed batch left destination entries: %d, %v", n, err)
	}
	if obj, err := f.client.Entity.Query().Where(entity.HasFileWith(file.ID(healthy.ID))).Only(ctx); err != nil || obj.ReferenceCount != 1 {
		t.Fatalf("failed batch changed the healthy source reference: %v, %v", obj, err)
	}
	if after, err := f.client.User.Get(ctx, f.user.ID); err != nil || after.Storage != 11 {
		t.Fatalf("failed batch changed quota beyond the committed delete: %v, %v", after, err)
	}
	if exists, err := f.client.File.Query().Where(file.ID(stale.ID)).Exist(ctx); err != nil || exists {
		t.Fatalf("failed copy did not preserve the committed delete: exists=%t, %v", exists, err)
	}

	fresh := f.databaseFS()
	defer fresh.Recycle()
	err = fresh.MoveOrCopy(ctx, []*fs.URI{staleURI}, destinationURI, true)
	if !errors.As(err, &conflict) || conflict.ErrCode() != serializer.CodeBatchOperationNotFullyCompleted {
		t.Fatalf("absent source did not retain its existing batch error: %v", err)
	}
}

func TestDAVTargetCopySameFolderAndDifferentNamePreservesSource(t *testing.T) {
	f := newDAVDatabaseFixture(t)
	source := f.document(f.root, "source.txt", 13)
	opts, e := f.operation("/source.txt", "", "renamed.txt", true, false, intsets.MaxInt)
	if e != nil {
		t.Fatal(e)
	}
	if opts.Replaced || len(opts.StaleEntities) != 0 {
		t.Fatal("fresh copy reported replacement")
	}
	if f.child(f.root, "source.txt").ID != source.ID {
		t.Fatal("source moved or renamed")
	}
	copied := f.child(f.root, "renamed.txt")
	if copied.ID == source.ID || copied.Size != 13 {
		t.Fatal("copy metadata wrong")
	}
	obj, e := f.client.Entity.Query().Where(entity.HasFileWith(file.ID(source.ID))).Only(context.Background())
	if e != nil {
		t.Fatal(e)
	}
	if obj.ReferenceCount != 2 {
		t.Fatalf("reference count %d", obj.ReferenceCount)
	}
	u, e := f.client.User.Get(context.Background(), f.user.ID)
	if e != nil || u.Storage != 26 {
		t.Fatalf("quota %v %v", u, e)
	}
}

func TestDAVTargetOverwriteIsAtomicAndNetsQuota(t *testing.T) {
	for _, copy := range []bool{true, false} {
		t.Run(map[bool]string{true: "copy", false: "move"}[copy], func(t *testing.T) {
			f := newDAVDatabaseFixture(t)
			source := f.document(f.root, "source.txt", 13)
			target := f.document(f.root, "target.txt", 11)
			f.user.Edges.Group.MaxStorage = 26 // Replacement must credit the old 11 bytes.
			if err := f.client.Group.UpdateOne(f.user.Edges.Group).SetMaxStorage(26).Exec(context.Background()); err != nil {
				t.Fatal(err)
			}
			_, e := f.operation("/source.txt", "", "target.txt", copy, false, intsets.MaxInt)
			if !errors.Is(e, ErrDAVDestinationExists) {
				t.Fatalf("expected overwrite precondition: %v", e)
			}
			if f.child(f.root, "target.txt").ID != target.ID {
				t.Fatal("F overwrote target")
			}
			opts, e := f.operation("/source.txt", "", "target.txt", copy, true, intsets.MaxInt)
			if e != nil {
				t.Fatal(e)
			}
			if !opts.Replaced || len(opts.StaleEntities) != 1 {
				t.Fatalf("replacement result %#v", opts)
			}
			actual := f.child(f.root, "target.txt")
			if actual.Size != 13 || actual.ID == target.ID {
				t.Fatal("destination not replaced")
			}
			if copy && f.child(f.root, "source.txt").ID != source.ID {
				t.Fatal("COPY removed source")
			}
			if !copy {
				if _, e := f.client.File.Get(context.Background(), source.ID); e != nil {
					t.Fatal(e)
				}
			}
			u, e := f.client.User.Get(context.Background(), f.user.ID)
			want := int64(13)
			if copy {
				want = 26
			}
			if e != nil || u.Storage != want {
				t.Fatalf("quota got %d want %d (%v)", u.Storage, want, e)
			}
		})
	}
}

func TestDAVTargetCopyFailureRollsBackOldTargetAndReferences(t *testing.T) {
	f := newDAVDatabaseFixture(t)
	source := f.document(f.root, "source.txt", 13)
	target := f.document(f.root, "target.txt", 11)
	f.user.Edges.Group.MaxStorage = 20 // Net replacement 26 bytes cannot fit.
	if err := f.client.Group.UpdateOne(f.user.Edges.Group).SetMaxStorage(20).Exec(context.Background()); err != nil {
		t.Fatal(err)
	}
	opts, e := f.operation("/source.txt", "", "target.txt", true, true, intsets.MaxInt)
	if e == nil {
		t.Fatal("quota failure accepted")
	}
	if opts.Replaced || len(opts.StaleEntities) != 0 {
		t.Fatal("failed transaction exported stale entities")
	}
	if f.child(f.root, "target.txt").ID != target.ID || f.child(f.root, "source.txt").ID != source.ID {
		t.Fatal("rollback lost source or target")
	}
	for _, p := range []*ent.File{source, target} {
		obj, e := f.client.Entity.Query().Where(entity.HasFileWith(file.ID(p.ID))).Only(context.Background())
		if e != nil || obj.ReferenceCount != 1 {
			t.Fatal("rollback reference changed")
		}
	}
	u, e := f.client.User.Get(context.Background(), f.user.ID)
	if e != nil || u.Storage != 24 {
		t.Fatal("rollback quota changed")
	}
}

func TestDAVTargetCollectionDepthAndAncestorSafety(t *testing.T) {
	for _, depth := range []int{0, intsets.MaxInt} {
		t.Run(map[int]string{0: "zero", intsets.MaxInt: "recursive"}[depth], func(t *testing.T) {
			f := newDAVDatabaseFixture(t)
			source := f.folder(f.root, "folder")
			child := f.document(source, "child.txt", 9)
			_, e := f.operation("/folder", "", "copied", true, false, depth)
			if e != nil {
				t.Fatal(e)
			}
			copyFolder := f.child(f.root, "copied")
			n, e := f.client.File.Query().Where(file.FileChildren(copyFolder.ID)).Count(context.Background())
			if e != nil {
				t.Fatal(e)
			}
			want := 0
			if depth != 0 {
				want = 1
			}
			if n != want {
				t.Fatalf("copied children %d want %d", n, want)
			}
			if f.child(source, "child.txt").ID != child.ID {
				t.Fatal("collection COPY altered source")
			}
			_, e = f.operation("/folder/child.txt", "", "folder", true, true, intsets.MaxInt)
			if e == nil {
				t.Fatal("allowed replacing source ancestor")
			}
			_, e = f.operation("/folder", "/folder", "descendant", true, false, intsets.MaxInt)
			if e == nil {
				t.Fatal("allowed copy into descendant")
			}
		})
	}
}

func TestDAVTargetMoveAcrossFolderWithCollidingBasename(t *testing.T) {
	f := newDAVDatabaseFixture(t)
	source := f.document(f.root, "source.txt", 13)
	dst := f.folder(f.root, "destination")
	other := f.document(dst, "source.txt", 7)
	_, e := f.operation("/source.txt", "/destination", "different.txt", false, false, intsets.MaxInt)
	if e != nil {
		t.Fatal(e)
	}
	if f.child(dst, "different.txt").ID != source.ID || f.child(dst, "source.txt").ID != other.ID {
		t.Fatal("move altered unrelated basename collision")
	}
}

func TestDAVTargetCollectionLocksCannotBeBypassed(t *testing.T) {
	t.Run("locked child blocks replacement", func(t *testing.T) {
		f := newDAVDatabaseFixture(t)
		f.document(f.root, "source.txt", 13)
		folder := f.folder(f.root, "target")
		child := f.document(folder, "child.txt", 7)
		db := f.databaseFS()
		defer db.Recycle()
		ls, e := db.Lock(context.Background(), -1, f.user, true, fs.LockApp(fs.ApplicationDAV), davURI(t, "/target/child.txt"), "")
		if e != nil {
			t.Fatal(e)
		}
		defer func() { _ = db.Unlock(context.Background(), ls.LastToken()) }()
		_, e = f.operation("/source.txt", "", "target", true, true, intsets.MaxInt)
		if e == nil {
			t.Fatal("COPY overwrote a locked descendant")
		}
		if f.child(folder, "child.txt").ID != child.ID {
			t.Fatal("failed locked replacement changed target")
		}
	})
	t.Run("zero depth token is not recursive authorization", func(t *testing.T) {
		f := newDAVDatabaseFixture(t)
		source := f.folder(f.root, "source")
		f.document(source, "child.txt", 7)
		db := f.databaseFS()
		defer db.Recycle()
		ctx := context.Background()
		ls, e := db.Lock(ctx, time.Minute, f.user, true, fs.LockApp(fs.ApplicationDAV), davURI(t, "/target"), "")
		if e != nil {
			t.Fatal(e)
		}
		defer func() { _ = db.Unlock(ctx, ls.LastToken()) }()
		opts := &DAVCopyMoveOptions{DestinationName: "target", Depth: intsets.MaxInt, Overwrite: true}
		e = db.MoveOrCopy(WithDAVCopyMove(fs.LockSessionToContext(ctx, ls), opts), []*fs.URI{davURI(t, "/source")}, davURI(t, ""), true)
		if e == nil {
			t.Fatal("zero depth collection token accepted")
		}
		if count, _ := f.client.File.Query().Where(file.FileChildren(f.root.ID), file.Name("target")).Count(ctx); count != 0 {
			t.Fatal("failed request created target")
		}
	})
	t.Run("recursive token permits collection copy", func(t *testing.T) {
		f := newDAVDatabaseFixture(t)
		source := f.folder(f.root, "source")
		f.document(source, "child.txt", 7)
		db := f.databaseFS()
		defer db.Recycle()
		ctx := context.Background()
		ls, e := db.Lock(ctx, time.Minute, f.user, false, fs.LockApp(fs.ApplicationDAV), davURI(t, "/target"), "")
		if e != nil {
			t.Fatal(e)
		}
		token := ls.LastToken()
		defer func() { _ = db.Unlock(ctx, token) }()
		opts := &DAVCopyMoveOptions{DestinationName: "target", Depth: intsets.MaxInt, Overwrite: true}
		e = db.MoveOrCopy(WithDAVCopyMove(fs.LockSessionToContext(ctx, ls), opts), []*fs.URI{davURI(t, "/source")}, davURI(t, ""), true)
		if e != nil {
			t.Fatal(e)
		}
		if f.child(f.child(f.root, "target"), "child.txt").Size != 7 {
			t.Fatal("copy incomplete")
		}
	})
	t.Run("locked source can still be copied", func(t *testing.T) {
		f := newDAVDatabaseFixture(t)
		source := f.document(f.root, "source.txt", 13)
		db := f.databaseFS()
		defer db.Recycle()
		ctx := context.Background()
		ls, e := db.Lock(ctx, time.Minute, f.user, false, fs.LockApp(fs.ApplicationDAV), davURI(t, "/source.txt"), "")
		if e != nil {
			t.Fatal(e)
		}
		token := ls.LastToken()
		defer func() { _ = db.Unlock(ctx, token) }()
		_, e = f.operation("/source.txt", "", "target.txt", true, false, intsets.MaxInt)
		if e != nil {
			t.Fatal(e)
		}
		if f.child(f.root, "source.txt").ID != source.ID {
			t.Fatal("COPY altered locked source")
		}
	})
}

func TestDAVTargetIncompleteSourceRollsBackReplacement(t *testing.T) {
	f := newDAVDatabaseFixture(t)
	source := f.document(f.root, "source.txt", 13)
	target := f.document(f.root, "target.txt", 11)
	ctx := context.Background()
	obj, e := f.client.Entity.Query().Where(entity.HasFileWith(file.ID(source.ID))).Only(ctx)
	if e != nil {
		t.Fatal(e)
	}
	if e = f.client.Entity.UpdateOne(obj).SetUploadSessionID(uuid.Must(uuid.NewV4())).Exec(ctx); e != nil {
		t.Fatal(e)
	}
	opts, e := f.operation("/source.txt", "", "target.txt", true, true, intsets.MaxInt)
	if e == nil {
		t.Fatal("copied incomplete primary entity")
	}
	if opts.Replaced || len(opts.StaleEntities) > 0 || f.child(f.root, "target.txt").ID != target.ID {
		t.Fatal("incomplete source rejection did not roll back target")
	}
}

func TestDAVTargetRefreshesLockedDestinationEntitySnapshot(t *testing.T) {
	f := newDAVDatabaseFixture(t)
	f.document(f.root, "source.txt", 13)
	target := f.document(f.root, "target.txt", 11)
	ctx := context.Background()
	db := f.databaseFS()
	defer db.Recycle()
	var newlyAdded *ent.Entity
	db.fileClient = &davBeforeLockFileClient{FileClient: db.fileClient, before: func() {
		// Simulate an edit committed after path resolution but before the
		// acquired lock's consistency check returns. The old version remains
		// linked as it would under version retention.
		var err error
		newlyAdded, err = f.client.Entity.Create().SetType(int(types.EntityTypeVersion)).SetSource("synthetic-new-version").SetSize(4).SetStoragePolicy(f.policy).SetUser(f.user).AddFile(target).Save(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if err = f.client.File.UpdateOne(target).SetPrimaryEntity(newlyAdded.ID).SetSize(4).Exec(ctx); err != nil {
			t.Fatal(err)
		}
		if err = f.client.User.UpdateOne(f.user).AddStorage(4).Exec(ctx); err != nil {
			t.Fatal(err)
		}
	}}
	opts := &DAVCopyMoveOptions{DestinationName: "target.txt", Depth: intsets.MaxInt, Overwrite: true}
	if err := db.MoveOrCopy(WithDAVCopyMove(ctx, opts), []*fs.URI{davURI(t, "/source.txt")}, davURI(t, ""), true); err != nil {
		t.Fatal(err)
	}
	if newlyAdded == nil || len(opts.StaleEntities) != 2 {
		t.Fatalf("did not recycle both destination versions: %d", len(opts.StaleEntities))
	}
	actual, err := f.client.Entity.Get(ctx, newlyAdded.ID)
	if err != nil || actual.ReferenceCount != 0 {
		t.Fatal("new version reference leaked")
	}
	u, err := f.client.User.Get(ctx, f.user.ID)
	if err != nil || u.Storage != 26 {
		t.Fatalf("fresh snapshot quota: %v, %v", u, err)
	}
}

func TestDAVTargetReplacementPersistsRecycleOutboxInSameTransaction(t *testing.T) {
	f := newDAVDatabaseFixture(t)
	f.document(f.root, "source.txt", 13)
	old := f.document(f.root, "target.txt", 11)
	ctx := context.Background()
	entityModel, err := f.client.Entity.Query().Where(entity.HasFileWith(file.ID(old.ID))).Only(ctx)
	if err != nil {
		t.Fatal(err)
	}
	correlation := uuid.Must(uuid.NewV4())
	ctx = context.WithValue(ctx, logging.CorrelationIDCtx{}, correlation)
	db := f.databaseFS()
	defer db.Recycle()
	opts := &DAVCopyMoveOptions{DestinationName: "target.txt", Depth: intsets.MaxInt, Overwrite: true}
	before := time.Now().Unix()
	if err := db.MoveOrCopy(WithDAVCopyMove(ctx, opts), []*fs.URI{davURI(t, "/source.txt")}, davURI(t, ""), true); err != nil {
		t.Fatal(err)
	}
	if !opts.Replaced || opts.RecycleTask == nil || opts.CleanupDeferred {
		t.Fatal("replacement outbox result missing")
	}
	model, err := f.client.Task.Get(ctx, opts.RecycleTask.ID)
	if err != nil {
		t.Fatal("outbox did not commit with replacement")
	}
	if model.Type != queue.ExplicitEntityRecycleTaskType || model.Status != task.StatusQueued || model.UserTasks != f.user.ID || model.CorrelationID != correlation {
		t.Fatalf("incorrect task identity: %#v", model)
	}
	if model.PublicState == nil || model.PublicState.ResumeTime > time.Now().Unix() || model.PublicState.ResumeTime < before-1 {
		t.Fatal("outbox not immediately resumable")
	}
	var state struct {
		EntityIDs []int `json:"entity_ids"`
	}
	if err = json.Unmarshal([]byte(model.PrivateState), &state); err != nil || len(state.EntityIDs) != 1 || state.EntityIDs[0] != entityModel.ID {
		t.Fatal("outbox lost entity IDs")
	}
	if owner, err := opts.RecycleTask.Edges.UserOrErr(); err != nil || owner.ID != f.user.ID {
		t.Fatal("committed task owner not loaded")
	}
	// Exercise the same queued-task DB selection used by startup, without
	// importing manager into DBFS (which would create a package cycle).
	resumeCtx := context.WithValue(ctx, inventory.LoadTaskUser{}, true)
	resumeCtx = context.WithValue(resumeCtx, inventory.LoadUserGroup{}, true)
	models, err := inventory.NewTaskClient(f.client, conf.SQLiteDB, f.hasher).GetPendingTasks(resumeCtx, queue.ExplicitEntityRecycleTaskType)
	if err != nil || len(models) != 1 {
		t.Fatalf("startup cannot select outbox: %v", err)
	}
	resumed := &queue.DBTask{Task: models[0]}
	if !resumed.Persisted() || resumed.Owner() == nil || resumed.Owner().ID != f.user.ID || resumed.ResumeTime() > time.Now().Unix() {
		t.Fatal("startup task model is not resume-ready")
	}
}

func TestDAVTargetFailedReplacementLeavesNoRecycleOutbox(t *testing.T) {
	f := newDAVDatabaseFixture(t)
	f.document(f.root, "source.txt", 13)
	old := f.document(f.root, "target.txt", 11)
	ctx := context.Background()
	f.user.Edges.Group.MaxStorage = 20
	if err := f.client.Group.UpdateOne(f.user.Edges.Group).SetMaxStorage(20).Exec(ctx); err != nil {
		t.Fatal(err)
	}
	opts, err := f.operation("/source.txt", "", "target.txt", true, true, intsets.MaxInt)
	if err == nil {
		t.Fatal("over-quota replacement accepted")
	}
	if opts.RecycleTask != nil || opts.Replaced || len(opts.StaleEntities) != 0 || opts.CleanupDeferred {
		t.Fatal("rollback exported outbox state")
	}
	if n, err := f.client.Task.Query().Count(ctx); err != nil || n != 0 {
		t.Fatal("failed transaction left cleanup task")
	}
	if f.child(f.root, "target.txt").ID != old.ID {
		t.Fatal("rollback lost target")
	}
}

func TestDAVTargetRecycleOutboxFailureRollsBackReplacement(t *testing.T) {
	f := newDAVDatabaseFixture(t)
	source := f.document(f.root, "source.txt", 13)
	old := f.document(f.root, "target.txt", 11)
	ctx := context.Background()
	forced := errors.New("synthetic outbox persistence failure")
	hookReached := false
	f.client.Task.Use(func(next ent.Mutator) ent.Mutator {
		return ent.MutateFunc(func(ctx context.Context, m ent.Mutation) (ent.Value, error) {
			if m.Op().Is(ent.OpCreate) {
				hookReached = true
				return nil, forced
			}
			return next.Mutate(ctx, m)
		})
	})
	opts, err := f.operation("/source.txt", "", "target.txt", true, true, intsets.MaxInt)
	if err == nil {
		t.Fatal("task persistence failure accepted")
	}
	if !hookReached || !errors.Is(err, forced) {
		t.Fatalf("replacement failed before the intended outbox injection: %v", err)
	}
	if opts.RecycleTask != nil || opts.Replaced || len(opts.StaleEntities) != 0 {
		t.Fatal("failed outbox exported committed result")
	}
	if f.child(f.root, "source.txt").ID != source.ID || f.child(f.root, "target.txt").ID != old.ID {
		t.Fatal("outbox failure did not restore source/old target")
	}
	for _, p := range []*ent.File{source, old} {
		obj, e := f.client.Entity.Query().Where(entity.HasFileWith(file.ID(p.ID))).Only(ctx)
		if e != nil || obj.ReferenceCount != 1 {
			t.Fatal("outbox rollback changed references")
		}
	}
	u, e := f.client.User.Get(ctx, f.user.ID)
	if e != nil || u.Storage != 24 {
		t.Fatal("outbox rollback changed quota")
	}
	if n, e := f.client.Task.Query().Count(ctx); e != nil || n != 0 {
		t.Fatal("outbox failure left task")
	}
}
