//go:build linux && go1.24

package manager

import (
	"context"
	"database/sql"
	"errors"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"entgo.io/ent/dialect"
	entsql "entgo.io/ent/dialect/sql"
	"github.com/wzf2000/pagenest-drive/ent"
	entfile "github.com/wzf2000/pagenest-drive/ent/file"
	"github.com/wzf2000/pagenest-drive/ent/schema"
	entuser "github.com/wzf2000/pagenest-drive/ent/user"
	"github.com/wzf2000/pagenest-drive/internal/reloadobject"
	"github.com/wzf2000/pagenest-drive/internal/reloadretention"
	"github.com/wzf2000/pagenest-drive/inventory"
	"github.com/wzf2000/pagenest-drive/inventory/types"
	"github.com/wzf2000/pagenest-drive/pkg/boolset"
	"github.com/wzf2000/pagenest-drive/pkg/conf"
	"github.com/wzf2000/pagenest-drive/pkg/filemanager/fs"
	"github.com/gofrs/uuid"
)

func readModelFixture(t *testing.T) (reloadretention.Registration, reloadobject.Locator, string, string) {
	t.Helper()
	loc, err := reloadobject.ForSession("501ce9a3-10e1-8fd3-9311-98f8f2a885aa")
	if err != nil {
		t.Fatal(err)
	}
	r := reloadretention.Registration{SessionKey: loc.SessionKey, LocatorKey: loc.KeySHA256, BindingKey: strings.Repeat("b", 64),
		OwnerID: 9, FileID: 22, EntityID: 55, PolicyID: 13, ExpiresUnix: 1020, TotalBytes: 19, ChunkBytes: 8}
	root := filepath.Join(string(filepath.Separator), "stub", "private")
	return r, loc, root, filepath.Join(root, filepath.FromSlash(loc.RelativeKey))
}

func TestReloadCommittedReadSourceAcceptsExactDerivedReservationOnly(t *testing.T) {
	reg, loc, root, source := readModelFixture(t)
	if got, err := retainedReadSource(root, reg, source); got != loc || err != nil {
		t.Fatalf("exact reserved source: %+v %v", got, err)
	}
	for _, bad := range []string{loc.RelativeKey, root + "/./" + loc.RelativeKey, root + "/other/../" + loc.RelativeKey,
		root + "-foreign/" + loc.RelativeKey, root + "/" + reloadobject.Namespace + "/ordinary.txt", source + ".bak"} {
		if _, err := retainedReadSource(root, reg, bad); !errors.Is(err, fs.ErrEntityNotExist) {
			t.Fatalf("read alias or other pathname admitted: %q (%v)", bad, err)
		}
	}
	reg.LocatorKey = strings.Repeat("a", 64)
	if _, err := retainedReadSource(root, reg, source); !errors.Is(err, fs.ErrEntityNotExist) {
		t.Fatal("mismatched locator key reached source binding")
	}
}

func TestReloadCommittedReadEntityModelPin(t *testing.T) {
	r, _, _, source := readModelFixture(t)
	obj := ent.Entity{ID: int(r.EntityID), Type: int(types.EntityTypeVersion), Source: source, Size: r.TotalBytes,
		ReferenceCount: 1, StoragePolicyEntities: int(r.PolicyID), CreatedBy: int(r.OwnerID)}
	if !retainedReadEntity(r, &obj, source) {
		t.Fatal("exact live primary rejected")
	}
	deletedCreator := obj
	deletedCreator.CreatedBy = 0
	if !retainedReadEntity(r, &deletedCreator, source) {
		t.Fatal("the optional creator's absent model field must reach the actual NULL/owner DB proof")
	}
	deleted := time.Unix(2000, 0)
	session := uuid.Nil
	for _, alter := range []func(*ent.Entity){
		func(e *ent.Entity) { e.ID++ }, func(e *ent.Entity) { e.Type = -1 }, func(e *ent.Entity) { e.Size++ },
		func(e *ent.Entity) { e.Source = "/unrelated" }, func(e *ent.Entity) { e.ReferenceCount = 0 },
		func(e *ent.Entity) { e.CreatedBy++ }, func(e *ent.Entity) { e.StoragePolicyEntities++ },
		func(e *ent.Entity) { e.DeletedAt = &deleted }, func(e *ent.Entity) { e.UploadSessionID = &session },
	} {
		other := obj
		alter(&other)
		if retainedReadEntity(r, &other, source) {
			t.Fatalf("invalid entity admitted: %+v", other)
		}
	}
}

func TestReloadCommittedReadAuthorityMustBeExplicitAndCannotUseUnboundRoot(t *testing.T) {
	if err := InstallReloadCommittedReadAuthority(nil); !errors.Is(err, fs.ErrEntityNotExist) {
		t.Fatalf("nil read authority: %v", err)
	}
	if _, err := NewReloadCommittedReadAuthority(nil, "/immutable", reloadobject.StorageIdentity{}, nil); !errors.Is(err, fs.ErrEntityNotExist) {
		t.Fatalf("unbound storage root: %v", err)
	}
	a := &ReloadCommittedReadAuthority{}
	if f, err := a.open(context.Background(), reloadretention.Registration{}, reloadobject.Locator{}, ""); f != nil || !errors.Is(err, fs.ErrEntityNotExist) {
		t.Fatalf("uninstalled authority reached storage: %v, %v", f, err)
	}
}

func TestReloadCommittedReadCopySurvivesOriginalFileAndCreatorDeletion(t *testing.T) {
	ctx := context.Background()
	// Use the same SQLite driver registered by inventory, including FK rules.
	conn, err := sql.Open("sqlite3", filepath.Join(t.TempDir(), "attachments.db"))
	if err != nil {
		t.Fatal(err)
	}
	db := ent.NewClient(ent.Driver(entsql.OpenDB(dialect.SQLite, conn)))
	t.Cleanup(func() { _ = db.Close() })
	if err := db.Schema.Create(ctx); err != nil {
		t.Fatal(err)
	}
	r, _, _, source := readModelFixture(t)
	p := db.StoragePolicy.Create().SetName("Private local").SetType(types.PolicyTypeLocal).SaveX(ctx)
	g := db.Group.Create().SetName("Private group").SetPermissions(&boolset.BooleanSet{0}).SaveX(ctx)
	creator := db.User.Create().SetEmail("original@example.test").SetNick("Original").SetStatus(entuser.StatusActive).SetGroup(g).SaveX(ctx)
	recipient := db.User.Create().SetEmail("copy@example.test").SetNick("Copy").SetStatus(entuser.StatusActive).SetGroup(g).SaveX(ctx)
	root := func(u *ent.User) *ent.File {
		return db.File.Create().SetOwner(u).SetName("Root").SetType(int(types.FileTypeFolder)).SaveX(ctx)
	}
	srcRoot, dstRoot := root(creator), root(recipient)
	obj := db.Entity.Create().SetSource(source).SetType(int(types.EntityTypeVersion)).SetSize(r.TotalBytes).SetUser(creator).
		SetStoragePolicy(p).SaveX(ctx)
	original := db.File.Create().SetName("source.bin").SetType(int(types.FileTypeFile)).SetOwner(creator).SetParent(srcRoot).
		SetStoragePolicyFiles(p.ID).SetPrimaryEntity(obj.ID).SetSize(obj.Size).AddEntities(obj).SaveX(ctx)
	r.OwnerID, r.FileID, r.EntityID, r.PolicyID = int64(creator.ID), int64(original.ID), int64(obj.ID), int64(p.ID)
	a := &ReloadCommittedReadAuthority{db: db}
	accepted := func(label string) {
		t.Helper()
		if err := a.verifyAssociation(ctx, r, source); err != nil {
			t.Fatalf("%s: %v", label, err)
		}
	}
	refused := func(label string) {
		t.Helper()
		if err := a.verifyAssociation(ctx, r, source); !errors.Is(err, fs.ErrEntityNotExist) {
			t.Fatalf("%s: expected refusal, got %v", label, err)
		}
	}
	accepted("original stock attachment")
	requested := db.File.Query().Where(entfile.IDEQ(original.ID)).WithEntities().WithMetadata().OnlyX(ctx)
	stock := inventory.NewFileClient(db, conf.SQLiteDB, nil)
	copied, _, err := stock.Copy(ctx, []*ent.File{requested}, map[int][]*ent.File{srcRoot.ID: {dstRoot}})
	if err != nil {
		t.Fatal(err)
	}
	copy := copied[original.ID][0]
	if copy.ID == original.ID || copy.OwnerID != recipient.ID || copy.PrimaryEntity != obj.ID {
		t.Fatal("stock copy did not retain the original entity under the recipient")
	}
	retire, _, err := stock.Delete(ctx, []*ent.File{requested}, nil)
	_, originalLookup := db.File.Get(schema.SkipSoftDelete(ctx), original.ID)
	if err != nil || len(retire) != 0 || !ent.IsNotFound(originalLookup) {
		t.Fatalf("stock deletion did not leave solely the copy attached: %v", err)
	}
	accepted("live copy after stock original delete")
	db.Entity.UpdateOneID(obj.ID).ClearCreatedBy().ExecX(ctx)
	refused("null creator while original account exists")
	db.Entity.UpdateOneID(obj.ID).SetCreatedBy(recipient.ID).ExecX(ctx)
	refused("creator replaced by copy recipient")
	db.Entity.UpdateOneID(obj.ID).SetCreatedBy(creator.ID).ExecX(ctx)
	if err := db.File.DeleteOneID(srcRoot.ID).Exec(schema.SkipSoftDelete(ctx)); err != nil {
		t.Fatal(err)
	}
	if err := db.User.DeleteOneID(creator.ID).Exec(schema.SkipSoftDelete(ctx)); err != nil {
		t.Fatal(err)
	}
	if object := db.Entity.GetX(ctx, obj.ID); object.CreatedBy != 0 || object.ReferenceCount != 1 {
		t.Fatal("creator FK was not cleared or copy count changed")
	}
	accepted("live copy after creator hard delete cleared only the optional FK")

	// An ID without the actual edge is not proof of a current version.
	primary := db.Entity.Create().SetSource("ordinary-version").SetType(int(types.EntityTypeVersion)).SetSize(7).
		SetStoragePolicy(p).SetUser(recipient).SaveX(ctx)
	db.File.UpdateOneID(copy.ID).SetPrimaryEntity(primary.ID).SetSize(primary.Size).ExecX(ctx)
	refused("copy with an unrelated primary ID")
	db.File.UpdateOneID(copy.ID).AddEntities(primary).ExecX(ctx)
	accepted("retained historical version attached to a copy with its own primary")
	db.File.UpdateOneID(copy.ID).SetSize(primary.Size + 1).ExecX(ctx)
	refused("logical size drift on the copy's primary")
	db.File.UpdateOneID(copy.ID).SetSize(primary.Size).SetIsSymbolic(true).ExecX(ctx)
	refused("symbolic entry is not a physical attachment")
	db.File.UpdateOneID(copy.ID).SetIsSymbolic(false).RemoveEntityIDs(obj.ID).ExecX(ctx)
	refused("orphan entity despite a stale positive reference count")
}
