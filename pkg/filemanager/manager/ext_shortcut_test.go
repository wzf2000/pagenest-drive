package manager

import (
	"context"
	"net/url"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/wzf2000/pagenest-drive/application/dependency"
	"github.com/wzf2000/pagenest-drive/ent"
	"github.com/wzf2000/pagenest-drive/ent/file"
	"github.com/wzf2000/pagenest-drive/ent/user"
	"github.com/wzf2000/pagenest-drive/inventory"
	"github.com/wzf2000/pagenest-drive/inventory/types"
	"github.com/wzf2000/pagenest-drive/pkg/boolset"
	"github.com/wzf2000/pagenest-drive/pkg/cache"
	"github.com/wzf2000/pagenest-drive/pkg/conf"
	"github.com/wzf2000/pagenest-drive/pkg/filemanager/fs"
	"github.com/wzf2000/pagenest-drive/pkg/filemanager/fs/dbfs"
	"github.com/wzf2000/pagenest-drive/pkg/filemanager/lock"
	"github.com/wzf2000/pagenest-drive/pkg/hashid"
	"github.com/wzf2000/pagenest-drive/pkg/logging"
)

type extShortcutDep struct{ *davRecoveryDep }

func (d *extShortcutDep) ShareClient() inventory.ShareClient {
	return inventory.NewShareClient(d.client, conf.SQLiteDB, d.hasher)
}

type extShortcutFixture struct {
	t                          *testing.T
	d                          *extShortcutDep
	owner, recipient, outsider *ent.User
	ownerRoot, recipientRoot   *ent.File
}

func newEXTShortcutFixture(t *testing.T) *extShortcutFixture {
	t.Helper()
	ctx := context.Background()
	c := davOpenRecoveryDB(t, filepath.Join(t.TempDir(), "shortcut.db")) // one real SQLite connection
	if err := c.Schema.Create(ctx); err != nil {
		t.Fatal(err)
	}
	p, err := c.StoragePolicy.Create().SetName("shortcut-policy").SetType(types.PolicyTypeLocal).SetSettings(&types.PolicySetting{}).Save(ctx)
	if err != nil {
		t.Fatal(err)
	}
	permissions := &boolset.BooleanSet{}
	boolset.Set(types.GroupPermissionShareDownload, true, permissions)
	boolset.Set(types.GroupPermissionAdvanceDelete, true, permissions)
	g, err := c.Group.Create().SetName("shortcut-users").SetStoragePolicyID(p.ID).SetMaxStorage(1000000).
		SetPermissions(permissions).SetSettings(&types.GroupSetting{MaxWalkedFiles: 1000, TrashRetention: 3600}).Save(ctx)
	if err != nil {
		t.Fatal(err)
	}
	makeUser := func(name string) (*ent.User, *ent.File) {
		u, e := c.User.Create().SetEmail(name + "@example.test").SetNick(name).SetStatus(user.StatusActive).
			SetGroup(g).SetSettings(&types.UserSetting{}).Save(ctx)
		if e != nil {
			t.Fatal(e)
		}
		u.Edges.Group = g
		r, e := c.File.Create().SetName("").SetType(int(types.FileTypeFolder)).SetOwner(u).Save(ctx)
		if e != nil {
			t.Fatal(e)
		}
		return u, r
	}
	owner, or := makeUser("shortcut-owner")
	recipient, rr := makeUser("shortcut-recipient")
	outsider, _ := makeUser("shortcut-outsider")
	hasher, err := hashid.New("ext-shortcut-real-sql")
	if err != nil {
		t.Fatal(err)
	}
	l := logging.NewConsoleLogger(logging.LevelError)
	kv := cache.NewMemoStore("", l)
	d := &extShortcutDep{&davRecoveryDep{client: c, hasher: hasher, logger: l, policy: p, kv: kv, locks: lock.NewMemLS(hasher, l)}}
	return &extShortcutFixture{t: t, d: d, owner: owner, recipient: recipient, outsider: outsider, ownerRoot: or, recipientRoot: rr}
}

func (f *extShortcutFixture) source(kind types.FileType, name, password string) (*ent.File, *ent.Share, *fs.URI) {
	f.t.Helper()
	ctx := context.Background()
	file, err := f.d.client.File.Create().SetName(name).SetType(int(kind)).SetOwner(f.owner).SetParent(f.ownerRoot).Save(ctx)
	if err != nil {
		f.t.Fatal(err)
	}
	share, err := f.d.client.Share.Create().SetUser(f.owner).SetFile(file).SetPassword(password).
		SetProps(&types.ShareProps{EXTAccess: &types.EXTShareAccess{Enabled: true, UserIDs: []int{f.recipient.ID}}}).Save(ctx)
	if err != nil {
		f.t.Fatal(err)
	}
	uri, _ := fs.NewUriFromString("cloudreve://share")
	uri.U.User = url.UserPassword(hashid.EncodeShareID(f.d.hasher, share.ID), password)
	return file, share, uri
}

func (f *extShortcutFixture) ctx(actor *ent.User) context.Context {
	return context.WithValue(davRecoveryContext(f.d.davRecoveryDep, actor), dependency.DepCtx{}, f.d)
}

func TestEXTShareShortcutRootValidationAndNames(t *testing.T) {
	for _, raw := range []string{"https://example.invalid/", "cloudreve://my", "cloudreve://abc@share/child", "cloudreve://abc@share/child/..", "cloudreve://abc@share?x=1", "cloudreve://abc@share/#fragment", "cloudreve://share"} {
		uri, err := fs.NewUriFromString(raw)
		if err == nil {
			if _, err = extShortcutRoot(uri); err == nil {
				t.Fatalf("accepted non-root %s", raw)
			}
		}
	}
	uri, _ := fs.NewUriFromString("cloudreve://abc:UnitPwd42@share/")
	clean, err := extShortcutRoot(uri)
	if err != nil || clean.Password() != "" || clean.ID("") != "abc" || uri.Password() != "UnitPwd42" {
		t.Fatal("password stripping mutated caller or failed", err)
	}
	name := extShortcutName(strings.Repeat("中文", 200)+".txt", "abc", types.FileTypeFile)
	if len(name) > 240 || !strings.HasSuffix(name, " [abc].txt") {
		t.Fatal("unsafe bounded name", name)
	}
}

func TestEXTShareShortcutSavesBothTypesWithoutPasswordOrEntities(t *testing.T) {
	for _, kind := range []types.FileType{types.FileTypeFile, types.FileTypeFolder} {
		t.Run(string(rune('0'+kind)), func(t *testing.T) {
			f := newEXTShortcutFixture(t)
			source, _, uri := f.source(kind, "资料.txt", "UnitPwd42")
			ctx, cancel := context.WithTimeout(f.ctx(f.recipient), 2*time.Second)
			defer cancel()
			result, err := SaveEXTShareShortcut(ctx, f.d, f.recipient, uri)
			if err != nil {
				t.Fatal(err)
			}
			if !result.Created || result.ID == "" || !strings.HasPrefix(result.Path, "cloudreve://my/") || result.SharedPath != "cloudreve://shared_with_me/"+result.ID {
				t.Fatal("bad result", result)
			}
			id, err := f.d.hasher.Decode(result.ID, hashid.FileID)
			if err != nil {
				t.Fatal(err)
			}
			model, err := f.d.client.File.Query().Where(file.ID(id)).WithMetadata().WithEntities().Only(ctx)
			if err != nil {
				t.Fatal(err)
			}
			if model.OwnerID != f.recipient.ID || !model.IsSymbolic || model.Type != source.Type || len(model.Edges.Entities) != 0 || model.Size != 0 {
				t.Fatal("bookmark copied data or changed ownership")
			}
			values := map[string]string{}
			for _, m := range model.Edges.Metadata {
				values[m.Name] = m.Value
				if strings.Contains(m.Value, "UnitPwd42") {
					t.Fatal("password persisted")
				}
			}
			if values[dbfs.MetadataEXTShareShortcut] != "1" || values[dbfs.MetadataSharedOwner] != hashid.EncodeUserID(f.d.hasher, f.owner.ID) {
				t.Fatal("missing protected metadata")
			}
			target, _ := fs.NewUriFromString(values[dbfs.MetadataSharedRedirect])
			if target.Password() != "" || target.Path() != "/" || target.ID("") != uri.ID("") {
				t.Fatal("non-root password-bearing redirect")
			}
			again, err := SaveEXTShareShortcut(ctx, f.d, f.recipient, uri)
			if err != nil || again.Created || again.ID != result.ID {
				t.Fatal("repeat was not idempotent", err)
			}
			stored, err := f.d.client.User.Get(ctx, f.recipient.ID)
			if err != nil || stored.Storage != 0 {
				t.Fatal("bookmark charged file quota", err)
			}
		})
	}
}

func TestEXTShareShortcutRejectsAnonymousOwnerWrongPasswordAndRevokedRecipient(t *testing.T) {
	f := newEXTShortcutFixture(t)
	_, shared, uri := f.source(types.FileTypeFile, "secret.txt", "UnitPwd42")
	for _, actor := range []*ent.User{nil, f.owner, f.outsider} {
		if _, err := SaveEXTShareShortcut(f.ctx(f.recipient), f.d, actor, uri); err == nil {
			t.Fatal("unauthorized save succeeded")
		}
	}
	wrong, _ := fs.NewUriFromString("cloudreve://" + uri.ID("") + ":wrong@share")
	if _, err := SaveEXTShareShortcut(f.ctx(f.recipient), f.d, f.recipient, wrong); err == nil {
		t.Fatal("bad password accepted")
	}
	if _, err := SaveEXTShareShortcut(f.ctx(f.recipient), f.d, f.recipient, uri); err != nil {
		t.Fatal(err)
	}
	if err := f.d.client.Share.UpdateOne(shared).SetProps(&types.ShareProps{EXTAccess: &types.EXTShareAccess{Enabled: true}}).Exec(context.Background()); err != nil {
		t.Fatal(err)
	}
	if _, err := SaveEXTShareShortcut(f.ctx(f.recipient), f.d, f.recipient, uri); err == nil {
		t.Fatal("old recipient model retained revoked access")
	}
	if n, err := f.d.client.File.Query().Where(file.OwnerID(f.recipient.ID), file.IsSymbolic(true)).Count(context.Background()); err != nil || n != 1 {
		t.Fatal("denied request wrote another entry", n, err)
	}
}

func TestEXTShareShortcutSavesBeforeRecipientOpensHome(t *testing.T) {
	f := newEXTShortcutFixture(t)
	_, _, uri := f.source(types.FileTypeFolder, "shared", "")
	ctx, cancel := context.WithTimeout(f.ctx(f.recipient), 4*time.Second)
	defer cancel()
	if err := f.d.client.File.DeleteOne(f.recipientRoot).Exec(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err := f.d.FileClient().Root(ctx, f.recipient); !ent.IsNotFound(err) {
		t.Fatal("expected recipient without a root", err)
	}
	saved, err := SaveEXTShareShortcut(ctx, f.d, f.recipient, uri)
	if err != nil || !saved.Created {
		t.Fatal("first save did not create a shortcut", err)
	}
	root, err := f.d.FileClient().Root(ctx, f.recipient)
	if err != nil {
		t.Fatal(err)
	}
	shortcut, err := f.d.client.File.Query().Where(file.OwnerID(f.recipient.ID), file.IsSymbolic(true)).Only(ctx)
	if err != nil || shortcut.FileChildren != root.ID || shortcut.Size != 0 {
		t.Fatal("shortcut is not in the new zero-quota recipient root", err)
	}
}

func TestEXTShareShortcutConcurrentSaveCreatesOneEntry(t *testing.T) {
	f := newEXTShortcutFixture(t)
	_, _, uri := f.source(types.FileTypeFolder, "shared", "UnitPwd42")
	ctx, cancel := context.WithTimeout(f.ctx(f.recipient), 4*time.Second)
	defer cancel()
	if err := f.d.client.File.DeleteOne(f.recipientRoot).Exec(ctx); err != nil {
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	start := make(chan struct{})
	results := make(chan *EXTShareShortcut, 2)
	errors := make(chan error, 4)
	for i := 0; i < 2; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			r, e := SaveEXTShareShortcut(ctx, f.d, f.recipient, uri)
			results <- r
			errors <- e
		}()
	}
	for _, raw := range []string{"cloudreve://my", "cloudreve://shared_with_me"} {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			target, _ := fs.NewUriFromString(raw)
			fm := NewFileManager(f.d, f.recipient)
			defer fm.Recycle()
			_, err := fm.Get(ctx, target)
			errors <- err
		}()
	}
	close(start)
	wg.Wait()
	close(results)
	close(errors)
	for err := range errors {
		if err != nil {
			t.Fatal(err)
		}
	}
	ids := map[string]bool{}
	created := 0
	for r := range results {
		ids[r.ID] = true
		if r.Created {
			created++
		}
	}
	if len(ids) != 1 || created != 1 {
		t.Fatal("concurrent duplicate", ids, created)
	}
	if count, err := f.d.client.File.Query().Where(file.OwnerID(f.recipient.ID), file.FileChildrenIsNil(),
		file.Name(inventory.RootFolderName)).Count(ctx); err != nil || count != 1 {
		t.Fatal("concurrent first navigation and save must share one root", count, err)
	}
}

func TestEXTShareShortcutProtectedMetadataAndDeleteDoNotTouchSource(t *testing.T) {
	for _, kind := range []types.FileType{types.FileTypeFile, types.FileTypeFolder} {
		t.Run(string(rune('0'+kind)), func(t *testing.T) {
			f := newEXTShortcutFixture(t)
			source, shared, uri := f.source(kind, "source.txt", "UnitPwd42")
			ctx, cancel := context.WithTimeout(f.ctx(f.recipient), 3*time.Second)
			defer cancel()
			var sourceEntity *ent.Entity
			if kind == types.FileTypeFile {
				var err error
				sourceEntity, err = f.d.client.Entity.Create().SetUser(f.owner).SetStoragePolicy(f.d.policy).
					SetSource("synthetic-original-not-a-real-object").SetSize(13).SetType(int(types.EntityTypeVersion)).AddFile(source).Save(ctx)
				if err != nil {
					t.Fatal(err)
				}
				if err := f.d.client.File.UpdateOne(source).SetPrimaryEntity(sourceEntity.ID).SetSize(13).Exec(ctx); err != nil {
					t.Fatal(err)
				}
				if err := f.d.client.User.UpdateOne(f.owner).SetStorage(13).Exec(ctx); err != nil {
					t.Fatal(err)
				}
			}
			r, err := SaveEXTShareShortcut(ctx, f.d, f.recipient, uri)
			if err != nil {
				t.Fatal(err)
			}
			fm := NewFileManager(f.d, f.recipient)
			defer fm.Recycle()
			shortcutURI, _ := fs.NewUriFromString(r.SharedPath)
			ownURI, _ := fs.NewUriFromString(r.Path)
			validPatches := map[string]string{
				dbfs.MetadataEXTShareShortcut: "1",
				dbfs.MetadataSharedRedirect:   "cloudreve://" + uri.ID("") + "@share",
				dbfs.MetadataSharedOwner:      hashid.EncodeUserID(f.d.hasher, f.outsider.ID),
			}
			for key, value := range validPatches {
				if err := fm.PatchMedata(ctx, []*fs.URI{ownURI}, fs.MetadataPatch{Key: key, Value: value}); err == nil {
					t.Fatal("protected metadata patched", key)
				}
			}
			protectedID, _ := f.d.hasher.Decode(r.ID, hashid.FileID)
			protected, err := f.d.client.File.Query().Where(file.ID(protectedID)).WithMetadata().Only(ctx)
			if err != nil {
				t.Fatal(err)
			}
			for _, meta := range protected.Edges.Metadata {
				if meta.Name == dbfs.MetadataSharedRedirect && meta.Value != "cloudreve://"+uri.ID("")+"@share" {
					t.Fatal("protected redirect changed")
				}
				if meta.Name == dbfs.MetadataSharedOwner && meta.Value != hashid.EncodeUserID(f.d.hasher, f.owner.ID) {
					t.Fatal("protected owner changed")
				}
			}
			createURI, _ := fs.NewUriFromString("cloudreve://my/forged")
			if _, err := fm.Create(ctx, createURI, types.FileTypeFolder, fs.WithMetadata(map[string]string{dbfs.MetadataEXTShareShortcut: "1"})); err == nil {
				t.Fatal("marker forged on generic create")
			}
			if err := fm.Delete(ctx, []*fs.URI{shortcutURI}, fs.WithSkipSoftDelete(true)); err != nil {
				t.Fatal(err)
			}
			if _, err := f.d.client.File.Get(ctx, source.ID); err != nil {
				t.Fatal("deleted source", err)
			}
			if _, err := f.d.client.Share.Get(ctx, shared.ID); err != nil {
				t.Fatal("deleted source share", err)
			}
			id, _ := f.d.hasher.Decode(r.ID, hashid.FileID)
			if n, err := f.d.client.File.Query().Where(file.ID(id)).Count(ctx); err != nil || n != 0 {
				t.Fatal("shortcut remains", n, err)
			}
			if sourceEntity != nil {
				if _, err := f.d.client.Entity.Get(ctx, sourceEntity.ID); err != nil {
					t.Fatal("deleted source entity", err)
				}
				owner, err := f.d.client.User.Get(ctx, f.owner.ID)
				if err != nil || owner.Storage != 13 {
					t.Fatal("source quota changed", err)
				}
			}
		})
	}
}

func TestEXTShareShortcutDoesNotRetainPasswordOrRouteAuthorization(t *testing.T) {
	f := newEXTShortcutFixture(t)
	_, _, uri := f.source(types.FileTypeFile, "source.txt", "UnitPwd42")
	r, err := SaveEXTShareShortcut(f.ctx(f.recipient), f.d, f.recipient, uri)
	if err != nil {
		t.Fatal(err)
	}
	fm := NewFileManager(f.d, f.recipient)
	defer fm.Recycle()
	own, _ := fs.NewUriFromString(r.Path)
	if _, _, err := fm.SharedAddressTranslation(f.ctx(f.recipient), own); err == nil {
		t.Fatal("saved password still authorizes a later open")
	}
}

func TestEXTShareShortcutNameConflictNeverChangesUnrelatedFolder(t *testing.T) {
	f := newEXTShortcutFixture(t)
	source, _, uri := f.source(types.FileTypeFolder, "documents", "")
	ctx, cancel := context.WithTimeout(f.ctx(f.recipient), 2*time.Second)
	defer cancel()
	name := extShortcutName(source.Name, uri.ID(""), types.FileTypeFolder)
	unrelated, err := f.d.client.File.Create().SetOwner(f.recipient).SetParent(f.recipientRoot).SetName(name).SetType(int(types.FileTypeFolder)).Save(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := SaveEXTShareShortcut(ctx, f.d, f.recipient, uri); err == nil {
		t.Fatal("same-name folder silently became a bookmark")
	}
	stored, err := f.d.client.File.Query().Where(file.ID(unrelated.ID)).WithMetadata().Only(ctx)
	if err != nil || stored.IsSymbolic || len(stored.Edges.Metadata) != 0 {
		t.Fatal("name conflict altered unrelated folder", err)
	}
}

func TestEXTShareShortcutCannotResolveAnotherUsersOrNestedEntry(t *testing.T) {
	f := newEXTShortcutFixture(t)
	_, _, uri := f.source(types.FileTypeFile, "source.txt", "")
	r, err := SaveEXTShareShortcut(f.ctx(f.recipient), f.d, f.recipient, uri)
	if err != nil {
		t.Fatal(err)
	}
	fm := NewFileManager(f.d, f.outsider)
	defer fm.Recycle()
	for _, raw := range []string{r.SharedPath, r.SharedPath + "/child", "cloudreve://" + r.ID + "@shared_with_me"} {
		u, _ := fs.NewUriFromString(raw)
		if _, err := fm.Get(f.ctx(f.outsider), u); err == nil {
			t.Fatal("foreign/nested entry resolved", raw)
		}
	}
}
