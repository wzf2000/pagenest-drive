package dbfs

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/cloudreve/Cloudreve/v4/ent"
	"github.com/cloudreve/Cloudreve/v4/ent/user"
	"github.com/cloudreve/Cloudreve/v4/inventory"
	"github.com/cloudreve/Cloudreve/v4/inventory/types"
	"github.com/cloudreve/Cloudreve/v4/pkg/boolset"
	"github.com/cloudreve/Cloudreve/v4/pkg/cache"
	"github.com/cloudreve/Cloudreve/v4/pkg/conf"
	"github.com/cloudreve/Cloudreve/v4/pkg/filemanager/fs"
	"github.com/cloudreve/Cloudreve/v4/pkg/hashid"
	"github.com/cloudreve/Cloudreve/v4/pkg/serializer"
	"github.com/cloudreve/Cloudreve/v4/pkg/setting"
	"github.com/gofrs/uuid"
)

// These tests deliberately use the real share client, including hash-ID
// decoding, JSON props round trips, eager loading, and SQLite queries. An
// authorization mock would miss a stale navigator or context-hint snapshot.
type extRestrictedShareFixture struct {
	*davDatabaseFixture
	ctx          context.Context
	files        inventory.FileClient
	shares       inventory.ShareClient
	named        *ent.User
	other        *ent.User
	admin        *ent.User
	inactive     *ent.User
	manualBanned *ent.User
	systemBanned *ent.User
	anonymous    *ent.User
	shared       *ent.File
	selected     *ent.File
	sibling      *ent.File
	siblingDir   *ent.File
	secret       *ent.File
	outside      *ent.File
}

func newEXTRestrictedShareFixture(t *testing.T) *extRestrictedShareFixture {
	t.Helper()
	base := newDAVDatabaseFixture(t)
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	t.Cleanup(cancel)
	f := &extRestrictedShareFixture{
		davDatabaseFixture: base,
		ctx:                ctx,
		files:              inventory.NewFileClient(base.client, conf.SQLiteDB, base.hasher),
		shares:             inventory.NewShareClient(base.client, conf.SQLiteDB, base.hasher),
	}
	permissions := &boolset.BooleanSet{}
	boolset.Set(types.GroupPermissionShareDownload, true, permissions)
	group, err := f.client.Group.UpdateOneID(f.user.Edges.Group.ID).SetPermissions(permissions).Save(ctx)
	if err != nil {
		t.Fatal(err)
	}
	f.user.Edges.Group = group
	makeUser := func(name string, status user.Status, g *ent.Group) *ent.User {
		u, err := f.client.User.Create().SetEmail(name + "@example.test").SetNick(name).SetStatus(status).SetGroup(g).Save(ctx)
		if err != nil {
			t.Fatal(err)
		}
		u.Edges.Group = g
		return u
	}
	f.named = makeUser("named-reader", user.StatusActive, group)
	f.other = makeUser("not-in-access-list", user.StatusActive, group)
	// Recipients must be active when a real share is created. The access
	// matrix disables these accounts only after that valid grant is stored.
	f.inactive = makeUser("inactive-reader", user.StatusActive, group)
	f.manualBanned = makeUser("manual-banned-reader", user.StatusActive, group)
	f.systemBanned = makeUser("system-banned-reader", user.StatusActive, group)
	adminPermissions := &boolset.BooleanSet{}
	boolset.Set(types.GroupPermissionShareDownload, true, adminPermissions)
	boolset.Set(types.GroupPermissionIsAdmin, true, adminPermissions)
	adminGroup, err := f.client.Group.Create().SetName("share-test-admin").SetPermissions(adminPermissions).
		SetMaxStorage(1000000).SetSettings(&types.GroupSetting{MaxWalkedFiles: 1000}).SetStoragePolicyID(f.policy.ID).Save(ctx)
	if err != nil {
		t.Fatal(err)
	}
	f.admin = makeUser("administrator-not-in-access-list", user.StatusActive, adminGroup)
	f.anonymous = &ent.User{Status: user.StatusActive}
	f.anonymous.Edges.Group = group
	f.shared = f.folder(f.root, "shared-folder")
	f.selected = f.document(f.shared, "selected.txt", 11)
	f.sibling = f.document(f.shared, "sibling.txt", 13)
	f.siblingDir = f.folder(f.shared, "sibling-dir")
	f.secret = f.document(f.siblingDir, "secret.txt", 17)
	f.outside = f.folder(f.root, "outside")
	f.document(f.outside, "outside.txt", 19)
	return f
}

func extRestrictedShareProps(ids ...int) *types.ShareProps {
	return &types.ShareProps{EXTAccess: &types.EXTShareAccess{Enabled: true, UserIDs: ids}}
}

func (f *extRestrictedShareFixture) createShare(target *ent.File, props *types.ShareProps, password string) (*ent.Share, *fs.URI) {
	f.t.Helper()
	s, err := f.shares.Upsert(f.ctx, &inventory.CreateShareParams{
		OwnerID: f.user.ID, FileID: target.ID, Props: props, Password: password,
	})
	if err != nil {
		f.t.Fatal(err)
	}
	u, err := fs.NewUriFromString(fs.NewShareUri(hashid.EncodeShareID(f.hasher, s.ID), password))
	if err != nil {
		f.t.Fatal(err)
	}
	return s, u
}

func (f *extRestrictedShareFixture) navigator(actor *ent.User) *shareNavigator {
	f.t.Helper()
	n := NewShareNavigator(actor, f.files, f.shares, f.logger, &setting.DBFS{MaxPageSize: 1000}, f.hasher).(*shareNavigator)
	f.t.Cleanup(n.Recycle)
	return n
}

func (f *extRestrictedShareFixture) database(actor *ent.User, state cache.Driver) *DBFS {
	f.t.Helper()
	return NewDatabaseFS(actor, f.files, f.shares, f.logger, f.locks, davTestSettings{},
		inventory.NewStoragePolicyClient(f.client, cache.NewMemoStore("", f.logger)), f.hasher,
		inventory.NewUserClient(f.client), cache.NewMemoStore("", f.logger), state, nil).(*DBFS)
}

func extRestrictedSharePage() *ListArgs {
	return &ListArgs{Page: &inventory.PaginationArgs{PageSize: 100, Page: 0, OrderBy: "name", Order: inventory.OrderDirectionAsc}}
}

func TestEXTRestrictedShareNamedAccessMatrix(t *testing.T) {
	f := newEXTRestrictedShareFixture(t)
	_, uri := f.createShare(f.shared, extRestrictedShareProps(f.named.ID, f.inactive.ID, f.manualBanned.ID, f.systemBanned.ID), "")
	for _, recipient := range []struct {
		actor  *ent.User
		status user.Status
	}{
		{f.inactive, user.StatusInactive},
		{f.manualBanned, user.StatusManualBanned},
		{f.systemBanned, user.StatusSysBanned},
	} {
		if err := f.client.User.UpdateOneID(recipient.actor.ID).SetStatus(recipient.status).Exec(f.ctx); err != nil {
			t.Fatal(err)
		}
		recipient.actor.Status = recipient.status
	}
	for _, tc := range []struct {
		name    string
		actor   *ent.User
		allowed bool
	}{
		{"owner-not-in-list", f.user, true},
		{"active-named-reader", f.named, true},
		{"other-active-user", f.other, false},
		{"administrator-not-in-list", f.admin, false},
		{"anonymous", f.anonymous, false},
		{"inactive-named-user", f.inactive, false},
		{"manually-banned-named-user", f.manualBanned, false},
		{"system-banned-named-user", f.systemBanned, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			n := f.navigator(tc.actor)
			_, rootErr := n.Root(f.ctx, uri)
			file, toErr := n.To(f.ctx, uri.Join(f.selected.Name))
			if !tc.allowed {
				if rootErr == nil || toErr == nil {
					t.Fatalf("restricted share admitted an unauthorized principal: Root=%v To=%v", rootErr, toErr)
				}
				return
			}
			if rootErr != nil || toErr != nil || file == nil || file.ID() != f.selected.ID {
				t.Fatalf("authorized principal could not resolve the selected file: Root=%v To=%v file=%v", rootErr, toErr, file)
			}
		})
	}
}

func TestEXTRestrictedShareEmptyListIsOwnerOnlyAndPublicLegacyRemainsPublic(t *testing.T) {
	f := newEXTRestrictedShareFixture(t)
	for _, tc := range []struct {
		name   string
		props  *types.ShareProps
		public bool
	}{
		{"nil-legacy-props", nil, true},
		{"legacy-props-without-access", &types.ShareProps{ShareView: true}, true},
		{"explicitly-disabled-restriction", &types.ShareProps{EXTAccess: &types.EXTShareAccess{Enabled: false, UserIDs: []int{f.named.ID}}}, true},
		{"enabled-empty-list", extRestrictedShareProps(), false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, uri := f.createShare(f.shared, tc.props, "")
			for _, actor := range []*ent.User{f.user, f.named, f.other, f.admin, f.anonymous} {
				n := f.navigator(actor)
				file, err := n.To(f.ctx, uri.Join(f.selected.Name))
				allowed := tc.public || actor.ID == f.user.ID
				if allowed && (err != nil || file == nil || file.ID() != f.selected.ID) {
					t.Fatalf("legacy/owner access changed for user %d: %v", actor.ID, err)
				}
				if !allowed && err == nil {
					t.Fatalf("an enabled empty access list admitted user %d", actor.ID)
				}
			}
		})
	}
}

func (f *extRestrictedShareFixture) revoke(s *ent.Share, reason string) {
	f.t.Helper()
	var err error
	switch reason {
	case "removed-from-list", "public-became-restricted":
		err = f.client.Share.UpdateOneID(s.ID).SetProps(extRestrictedShareProps(f.other.ID)).Exec(f.ctx)
	case "recipient-disabled":
		err = f.client.User.UpdateOneID(f.named.ID).SetStatus(user.StatusManualBanned).Exec(f.ctx)
	case "owner-disabled":
		err = f.client.User.UpdateOneID(f.user.ID).SetStatus(user.StatusInactive).Exec(f.ctx)
	case "share-expired":
		err = f.client.Share.UpdateOneID(s.ID).SetExpires(time.Now().Add(-time.Minute)).Exec(f.ctx)
	case "share-deleted":
		err = f.shares.Delete(f.ctx, s.ID)
	default:
		f.t.Fatalf("unknown revocation case %q", reason)
	}
	if err != nil {
		f.t.Fatal(err)
	}
}

func TestEXTRestrictedShareReusedNavigatorReauthorizesEveryReadEntry(t *testing.T) {
	for _, reason := range []string{"removed-from-list", "public-became-restricted", "recipient-disabled", "owner-disabled", "share-expired", "share-deleted"} {
		for _, operation := range []string{"root", "to", "children", "walk", "before-download"} {
			t.Run(reason+"/"+operation, func(t *testing.T) {
				f := newEXTRestrictedShareFixture(t)
				props := extRestrictedShareProps(f.named.ID)
				if reason == "public-became-restricted" {
					props = nil
				}
				s, uri := f.createShare(f.shared, props, "")
				n := f.navigator(f.named)
				root, err := n.Root(f.ctx, uri)
				if err != nil {
					t.Fatal("initially authorized Root failed", err)
				}
				var target *File
				if operation == "before-download" {
					target, err = n.To(f.ctx, uri.Join(f.selected.Name))
					if err != nil {
						t.Fatal("initially authorized To failed", err)
					}
				}
				f.revoke(s, reason)
				// In particular, recipient-disabled must not trust n.user.Status:
				// the actor and restored navigator still hold the active snapshot.
				if f.named.Status != user.StatusActive {
					t.Fatal("fixture accidentally refreshed the stale actor model")
				}
				callbacks := 0
				switch operation {
				case "root":
					_, err = n.Root(f.ctx, uri)
				case "to":
					_, err = n.To(f.ctx, uri.Join(f.selected.Name))
				case "children":
					_, err = n.Children(f.ctx, root, extRestrictedSharePage())
				case "walk":
					err = n.Walk(f.ctx, []*File{root}, 100, 10, func(files []*File, _ int) error {
						callbacks += len(files)
						return nil
					})
				case "before-download":
					err = n.ExecuteHook(f.ctx, fs.HookTypeBeforeDownload, target)
				}
				if err == nil || callbacks != 0 {
					t.Fatalf("cached navigator bypassed %s via %s: err=%v callbacks=%d", reason, operation, err, callbacks)
				}
			})
		}
	}
}

func TestEXTRestrictedShareContextHintCannotKeepRevokedAccess(t *testing.T) {
	for _, reason := range []string{"removed-from-list", "public-became-restricted", "recipient-disabled", "share-deleted"} {
		t.Run(reason, func(t *testing.T) {
			f := newEXTRestrictedShareFixture(t)
			props := extRestrictedShareProps(f.named.ID)
			if reason == "public-became-restricted" {
				props = nil
			}
			s, uri := f.createShare(f.shared, props, "")
			state := cache.NewMemoStore("", f.logger)
			hint := uuid.Must(uuid.NewV4())
			hintedCtx := context.WithValue(f.ctx, ContextHintCtxKey{}, hint)
			first := f.database(f.named, state)
			if _, _, err := first.List(hintedCtx, uri); err != nil {
				first.Recycle()
				t.Fatal("initial authorized hinted list failed", err)
			}
			cacheKey := NavigatorStateCachePrefix + hint.String() + "_" + first.navigatorId(uri)
			first.Recycle() // This persists the actual navigator state, not a fabricated fixture.
			if _, ok := state.Get(cacheKey); !ok {
				t.Fatal("fixture did not exercise persisted context-hint state")
			}
			f.revoke(s, reason)
			restored := f.database(f.named, state)
			defer restored.Recycle()
			if _, _, err := restored.List(hintedCtx, uri); err == nil {
				t.Fatal("restored context-hint navigator retained revoked authorization")
			}
		})
	}
}

func TestEXTRestrictedShareSingleFileCannotTraverseSiblings(t *testing.T) {
	for _, restricted := range []bool{false, true} {
		name := "legacy-public"
		if restricted {
			name = "restricted"
		}
		t.Run(name, func(t *testing.T) {
			f := newEXTRestrictedShareFixture(t)
			var props *types.ShareProps
			if restricted {
				props = extRestrictedShareProps(f.named.ID)
			}
			_, uri := f.createShare(f.selected, props, "")
			n := f.navigator(f.named)
			root, err := n.To(f.ctx, uri)
			if err != nil {
				t.Fatal("single-file share virtual root failed", err)
			}
			children, err := n.Children(f.ctx, root, extRestrictedSharePage())
			if err != nil || children == nil || len(children.Files) != 1 || children.Files[0].ID() != f.selected.ID {
				t.Fatalf("single-file root leaked or omitted files: children=%v err=%v", children, err)
			}
			file, err := n.To(f.ctx, uri.Join(f.selected.Name))
			if err != nil || file == nil || file.ID() != f.selected.ID {
				t.Fatal("exact shared file could not be opened", err)
			}
			for _, path := range [][]string{
				{f.sibling.Name},
				{f.siblingDir.Name},
				{f.siblingDir.Name, f.secret.Name},
				{f.selected.Name, "child"},
				{"not-the-shared-file", f.secret.Name},
			} {
				if got, err := n.To(f.ctx, uri.Join(path...)); err == nil {
					t.Fatalf("single-file share escaped via %v: file=%v", path, got)
				}
			}
			for _, raw := range []string{"/../sibling-dir/secret.txt", "/%2e%2e/sibling-dir/secret.txt", "/sibling-dir%2fsecret.txt"} {
				attempt, err := fs.NewUriFromString(uri.String() + raw)
				if err != nil {
					t.Fatal(err)
				}
				if _, err := n.To(f.ctx, attempt); err == nil {
					t.Fatalf("single-file share escaped via encoded/normalized path %q", raw)
				}
			}
		})
	}
}

func TestEXTRestrictedShareSingleFileWalkNeverVisitsRealParentOrSiblings(t *testing.T) {
	f := newEXTRestrictedShareFixture(t)
	_, uri := f.createShare(f.selected, extRestrictedShareProps(f.named.ID), "")
	n := f.navigator(f.named)
	for _, path := range []*fs.URI{uri, uri.Join(f.selected.Name)} {
		root, err := n.To(f.ctx, path)
		if err != nil {
			t.Fatal(err)
		}
		visited := 0
		err = n.Walk(f.ctx, []*File{root}, 100, 10, func(files []*File, _ int) error {
			for _, file := range files {
				if file.ID() != f.selected.ID {
					t.Fatalf("single-file walk visited ancestor/sibling file ID %d instead of %d", file.ID(), f.selected.ID)
				}
				visited++
			}
			return nil
		})
		if err != nil || visited != 1 {
			t.Fatalf("single-file walk must visit exactly the shared file once: visits=%d err=%v", visited, err)
		}
	}
	ownerNavigator := NewMyNavigator(f.user, f.files, inventory.NewUserClient(f.client), f.logger, &setting.DBFS{MaxPageSize: 1000}, f.hasher)
	defer ownerNavigator.Recycle()
	for _, path := range []string{"/", "/shared-folder/sibling.txt", "/shared-folder/sibling-dir"} {
		foreign, err := ownerNavigator.To(f.ctx, davURI(t, path))
		if err != nil {
			t.Fatal("failed to prepare real non-share-scoped file", err)
		}
		callbacks := 0
		err = n.Walk(f.ctx, []*File{foreign}, 100, 10, func(files []*File, _ int) error {
			callbacks += len(files)
			return nil
		})
		if err == nil || callbacks != 0 {
			t.Fatalf("single-file walk accepted an unrelated real file at %q: err=%v visits=%d", path, err, callbacks)
		}
	}
}

func TestEXTRestrictedShareFolderRootCannotEscapeAndRemainsReadOnly(t *testing.T) {
	f := newEXTRestrictedShareFixture(t)
	_, uri := f.createShare(f.shared, extRestrictedShareProps(f.named.ID), "correct-password")
	n := f.navigator(f.named)
	file, err := n.To(f.ctx, uri.Join(f.siblingDir.Name, f.secret.Name))
	if err != nil || file == nil || file.ID() != f.secret.ID {
		t.Fatal("nested file inside the authorized folder was denied", err)
	}
	for _, raw := range []string{"/../outside/outside.txt", "/%2e%2e/outside/outside.txt", "/sibling-dir/../../outside/outside.txt"} {
		attempt, err := fs.NewUriFromString(uri.String() + raw)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := n.To(f.ctx, attempt); err == nil {
			t.Fatalf("folder share escaped its authorized root with %q", raw)
		}
	}
	wrongPassword, err := fs.NewUriFromString(fs.NewShareUri(uri.ID(""), "wrong-password"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := n.To(f.ctx, wrongPassword.Join(f.selected.Name)); err == nil {
		t.Fatal("reused authorized navigator ignored the new request's wrong password")
	}
	for _, capability := range []NavigatorCapability{
		NavigatorCapabilityCreateFile, NavigatorCapabilityRenameFile, NavigatorCapabilityUploadFile,
		NavigatorCapabilityUpdateMetadata, NavigatorCapabilityDeleteFile, NavigatorCapabilitySoftDelete,
		NavigatorCapabilityRestore, NavigatorCapabilityShare,
	} {
		if n.Capabilities(false).Capability.Enabled(int(capability)) {
			t.Fatalf("restricted read-only share advertises mutating capability %d", capability)
		}
	}
}

func TestEXTRestrictedShareSingleFileVirtualParentDisclosesNoRealParentAttributes(t *testing.T) {
	f := newEXTRestrictedShareFixture(t)
	parentTime := time.Date(2025, 3, 4, 5, 6, 7, 0, time.UTC)
	before, err := f.client.File.UpdateOne(f.shared).SetName("sensitive-parent-directory").SetSize(837).
		SetUpdatedAt(parentTime).
		SetProps(&types.FileProps{View: &types.ExplorerView{View: "list", PageSize: 47}}).Save(f.ctx)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.client.Metadata.Create().SetName("parent-sensitive-marker").SetValue("parent-private-value").
		SetIsPublic(true).SetFile(before).Save(f.ctx); err != nil {
		t.Fatal(err)
	}
	_, uri := f.createShare(f.selected, extRestrictedShareProps(f.named.ID), "")
	for _, actor := range []*ent.User{f.named, f.user} {
		t.Run(actor.Nick, func(t *testing.T) {
			db := f.database(actor, cache.NewMemoStore("", f.logger))
			defer db.Recycle()
			parent, listing, err := db.List(f.ctx, uri, WithFilePublicMetadata())
			if err != nil {
				t.Fatal("single-file listing regressed", err)
			}
			if parent.ID() != 0 || parent.Name() != "" || parent.Size() != 0 || !parent.CreatedAt().IsZero() ||
				!parent.UpdatedAt().IsZero() || len(parent.Metadata()) != 0 || parent.View() != nil ||
				parent.ExtendedInfo() != nil || parent.FolderSummary() != nil || parent.PrimaryEntityID() != 0 {
				t.Fatal("virtual listing parent disclosed real parent attributes")
			}
			if parent.Owner() == nil || parent.Owner().ID != f.user.ID || parent.OwnerID() != f.user.ID ||
				!parent.Uri(false).IsSame(uri, hashid.EncodeUserID(f.hasher, actor.ID)) {
				t.Fatal("virtual parent lost the legitimate owner or share address")
			}
			// OwnerExtended's established single-file SourceUri is this internal
			// parent URI; clients append share.Name themselves. It is never used
			// as the public virtual parent's response path or identity.
			ownerParentPath := newMyIDUri(hashid.EncodeUserID(f.hasher, f.user.ID)).Join(before.Name)
			if !parent.Uri(true).IsSame(ownerParentPath, hashid.EncodeUserID(f.hasher, f.user.ID)) {
				t.Fatal("single-file ownerExtended parent SourceUri protocol changed")
			}
			if !listing.SingleFileView || listing.View != nil || len(listing.Files) != 1 || listing.Files[0].ID() != f.selected.ID {
				t.Fatal("virtual parent changed the shared file identity/listing")
			}
			selected, err := db.Get(f.ctx, uri.Join(f.selected.Name), WithFileEntities())
			if err != nil || selected.ID() != f.selected.ID || selected.PrimaryEntityID() == 0 {
				t.Fatal("the actual shared file is no longer readable", err)
			}
			ownerPath := newMyIDUri(hashid.EncodeUserID(f.hasher, f.user.ID)).Join(before.Name, f.selected.Name)
			if !selected.Uri(true).IsSame(ownerPath, hashid.EncodeUserID(f.hasher, f.user.ID)) {
				t.Fatal("virtual root broke internal file locking/address translation")
			}
			if err := db.cache.Set(folderSummaryCachePrefix+"0", fs.FolderSummary{Size: 987654321, Completed: true}, 60); err != nil {
				t.Fatal(err)
			}
			virtual, err := db.Get(f.ctx, uri, WithExtendedInfo(), WithLoadFolderSummary())
			if err != nil || virtual.ID() != 0 || virtual.FolderSummary() != nil || len(virtual.Metadata()) != 0 {
				t.Fatal("virtual root queried/cached a real directory summary", err)
			}
			err = db.PatchProps(f.ctx, uri, &types.FileProps{View: &types.ExplorerView{View: "grid"}}, false)
			var app serializer.AppError
			if !errors.As(err, &app) || app.ErrCode() != fs.ErrNotSupportedAction.ErrCode() {
				t.Fatal("virtual root view must be explicitly unsupported, not written as row 0", err)
			}
		})
	}
	after, err := f.client.File.Get(f.ctx, before.ID)
	if err != nil || after.Name != before.Name || after.Size != before.Size || !after.CreatedAt.Equal(before.CreatedAt) ||
		!after.UpdatedAt.Equal(before.UpdatedAt) || after.Props == nil || after.Props.View == nil || after.Props.View.View != "list" {
		t.Fatal("virtual-root sanitization mutated the real parent model", err)
	}
	if count, err := f.client.Metadata.Query().Count(f.ctx); err != nil || count != 1 {
		t.Fatal("virtual-root sanitization mutated the real parent's metadata", err)
	}
}
