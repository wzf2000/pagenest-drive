package dbfs

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/cloudreve/Cloudreve/v4/ent"
	"github.com/cloudreve/Cloudreve/v4/ent/entity"
	"github.com/cloudreve/Cloudreve/v4/ent/file"
	"github.com/cloudreve/Cloudreve/v4/inventory"
	"github.com/cloudreve/Cloudreve/v4/inventory/types"
	"github.com/cloudreve/Cloudreve/v4/pkg/cache"
	"github.com/cloudreve/Cloudreve/v4/pkg/filemanager/fs"
	"github.com/cloudreve/Cloudreve/v4/pkg/serializer"
	"github.com/gofrs/uuid"
	"golang.org/x/tools/container/intsets"
)

func extTestPolicy(t *testing.T, f *davDatabaseFixture, name string, maxSize int64, extensions ...string) *ent.StoragePolicy {
	t.Helper()
	p, err := f.client.StoragePolicy.Create().SetName(name).SetType("local").SetMaxSize(maxSize).
		SetSettings(&types.PolicySetting{FileType: extensions}).Save(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	return p
}

func extTestPool(t *testing.T, f *davDatabaseFixture, assignments ...types.EXTStoragePolicyAssignment) {
	t.Helper()
	if err := f.client.Group.UpdateOneID(f.user.Edges.Group.ID).SetSettings(&types.GroupSetting{
		MaxWalkedFiles: 1000, EXTStoragePolicies: assignments,
	}).Exec(context.Background()); err != nil {
		t.Fatal(err)
	}
	// Deliberately do not replace the owner model held by the navigator. A
	// context hint can contain exactly this older group/settings snapshot.
}

func extTestFS(f *davDatabaseFixture) *DBFS {
	db := f.databaseFS()
	db.storagePolicyClient = inventory.NewStoragePolicyClient(f.client, cache.NewMemoStore("", f.logger))
	return db
}

func extTestUpload(t *testing.T, name string, size int64, requested int) *fs.UploadRequest {
	t.Helper()
	return &fs.UploadRequest{Props: &fs.UploadProps{
		Uri: davURI(t, "/"+name), Size: size, PreferredStoragePolicy: requested,
		SavePath:        "synthetic-no-physical-write-" + name,
		UploadSessionID: uuid.Must(uuid.NewV4()).String(), ExpireAt: time.Now().Add(time.Hour),
	}}
}

func TestEXTWeightedPolicyLegacySinglePolicyIsNotRandomized(t *testing.T) {
	f := newDAVDatabaseFixture(t)
	other := extTestPolicy(t, f, "not-assigned", 0)
	db := extTestFS(f)
	defer db.Recycle()
	ancestor := &File{Model: f.root, OwnerModel: f.user}
	for _, requested := range []int{0, f.policy.ID, other.ID} {
		p, err := db.chooseUploadPolicy(context.Background(), ancestor, extTestUpload(t, "legacy.bin", 8, requested))
		if err != nil || p.ID != f.policy.ID {
			t.Fatal("unconfigured legacy behavior changed", requested, p, err)
		}
	}
}

func TestEXTWeightedPolicyFiltersBeforeElectionAndBatchPreflight(t *testing.T) {
	f := newDAVDatabaseFixture(t)
	text := extTestPolicy(t, f, "text", 64, "txt")
	image := extTestPolicy(t, f, "image", 128, "jpg")
	extTestPool(t, f,
		types.EXTStoragePolicyAssignment{PolicyID: text.ID, Weight: 1000000},
		types.EXTStoragePolicyAssignment{PolicyID: image.ID, Weight: 1})
	db := extTestFS(f)
	defer db.Recycle()
	ancestor := &File{Model: f.root, OwnerModel: f.user}
	for i := 0; i < 20; i++ {
		p, err := db.chooseUploadPolicy(context.Background(), ancestor, extTestUpload(t, "photo.JPG", 80, 0))
		if err != nil || p.ID != image.ID {
			t.Fatal("ineligible high-weight text policy caused random rejection", p, err)
		}
	}
	if err := db.PreValidateUpload(context.Background(), davURI(t, "/"),
		fs.PreValidateFile{Name: "note.txt", Size: 8}, fs.PreValidateFile{Name: "photo.jpg", Size: 80}); err != nil {
		t.Fatal("batch must accept different eligible policies without electing one", err)
	}
	if _, err := db.chooseUploadPolicy(context.Background(), ancestor, extTestUpload(t, "photo.jpg", 129, 0)); err == nil {
		t.Fatal("file larger than every eligible policy was accepted")
	}
	if _, err := db.chooseUploadPolicy(context.Background(), ancestor, extTestUpload(t, "unsupported.exe", 8, 0)); err == nil {
		t.Fatal("unsupported extension was accepted")
	}
}

func TestEXTWeightedPolicyExplicitSelectionCannotEscapeActivePool(t *testing.T) {
	f := newDAVDatabaseFixture(t)
	active := extTestPolicy(t, f, "active", 128)
	disabled := extTestPolicy(t, f, "disabled", 128)
	outside := extTestPolicy(t, f, "outside", 128)
	extTestPool(t, f,
		types.EXTStoragePolicyAssignment{PolicyID: active.ID, Weight: 1},
		types.EXTStoragePolicyAssignment{PolicyID: disabled.ID, Weight: 0})
	db := extTestFS(f)
	defer db.Recycle()
	ancestor := &File{Model: f.root, OwnerModel: f.user}
	for _, requested := range []int{f.policy.ID, disabled.ID, outside.ID, -1} {
		_, err := db.chooseUploadPolicy(context.Background(), ancestor, extTestUpload(t, "selection.bin", 8, requested))
		var app serializer.AppError
		if !errors.As(err, &app) || app.ErrCode() != serializer.CodePolicyNotAllowed {
			t.Fatal("unassigned/base/disabled policy was not precisely denied", requested, err)
		}
	}
	p, err := db.chooseUploadPolicy(context.Background(), ancestor, extTestUpload(t, "selection.bin", 8, active.ID))
	if err != nil || p.ID != active.ID {
		t.Fatal("explicit active policy was denied", p, err)
	}
}

func TestEXTWeightedPolicyReloadsPoolAndMembershipDespiteStaleOwnerModel(t *testing.T) {
	f := newDAVDatabaseFixture(t)
	a, b := extTestPolicy(t, f, "first", 0), extTestPolicy(t, f, "second", 0)
	db := extTestFS(f)
	defer db.Recycle()
	ancestor := &File{Model: f.root, OwnerModel: f.user}
	extTestPool(t, f, types.EXTStoragePolicyAssignment{PolicyID: a.ID, Weight: 1})
	p, err := db.chooseUploadPolicy(context.Background(), ancestor, extTestUpload(t, "first.bin", 8, 0))
	if err != nil || p.ID != a.ID {
		t.Fatal("newly configured pool was not observed", p, err)
	}
	extTestPool(t, f, types.EXTStoragePolicyAssignment{PolicyID: b.ID, Weight: 1})
	if _, err := db.chooseUploadPolicy(context.Background(), ancestor, extTestUpload(t, "revoked.bin", 8, a.ID)); err == nil {
		t.Fatal("stale owner model retained a revoked policy")
	}
	otherGroup, err := f.client.Group.Create().SetName("new-membership").SetMaxStorage(1000000).
		SetPermissions(f.user.Edges.Group.Permissions).SetStoragePolicies(a).SetSettings(&types.GroupSetting{
		EXTStoragePolicies: []types.EXTStoragePolicyAssignment{{PolicyID: a.ID, Weight: 1}},
	}).Save(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if err := f.client.User.UpdateOne(f.user).SetGroup(otherGroup).Exec(context.Background()); err != nil {
		t.Fatal(err)
	}
	p, err = db.chooseUploadPolicy(context.Background(), ancestor, extTestUpload(t, "membership.bin", 8, 0))
	if err != nil || p.ID != a.ID {
		t.Fatal("current group membership was not reloaded", p, err)
	}
}

func TestEXTWeightedPolicySessionPinsEntityAndSurvivesConfigurationChange(t *testing.T) {
	f := newDAVDatabaseFixture(t)
	selected := extTestPolicy(t, f, "session-selected", 0)
	extTestPool(t, f, types.EXTStoragePolicyAssignment{PolicyID: selected.ID, Weight: 1})
	db := extTestFS(f)
	defer db.Recycle()
	session, err := db.PrepareUpload(context.Background(), extTestUpload(t, "pinned.bin", 8, 0))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Unlock(context.Background(), session.LockToken) }()
	stored, err := f.client.Entity.Get(context.Background(), session.EntityID)
	if err != nil || session.Policy.ID != selected.ID || stored.StoragePolicyEntities != selected.ID {
		t.Fatal("selection was not pinned consistently to entity and session", err)
	}
	extTestPool(t, f, types.EXTStoragePolicyAssignment{PolicyID: f.policy.ID, Weight: 1})
	if _, err := db.CompleteUpload(context.Background(), session); err != nil {
		t.Fatal("configuration change invalidated an already-admitted session", err)
	}
	stored, err = f.client.Entity.Get(context.Background(), session.EntityID)
	if err != nil || stored.StoragePolicyEntities != selected.ID {
		t.Fatal("existing entity was migrated during completion", err)
	}
	owner, err := f.client.User.Get(context.Background(), f.user.ID)
	if err != nil || owner.Storage != 8 {
		t.Fatal("weighted selection broke atomic quota accounting", err)
	}
}

func TestEXTWeightedPolicyAdministrativeImportKeepsPhysicalPolicy(t *testing.T) {
	f := newDAVDatabaseFixture(t)
	assigned := extTestPolicy(t, f, "weighted-only", 0)
	imported := extTestPolicy(t, f, "admin-import-outside-pool", 0)
	extTestPool(t, f, types.EXTStoragePolicyAssignment{PolicyID: assigned.ID, Weight: 1})
	db := extTestFS(f)
	defer db.Recycle()
	req := extTestUpload(t, "imported.bin", 8, imported.ID)
	req.ImportFrom = &fs.PhysicalObject{Source: "synthetic-existing-object", RelativePath: "imported.bin", Size: 8}
	session, err := db.PrepareUpload(context.Background(), req)
	if err != nil {
		t.Fatal(err)
	}
	if session.Policy.ID != imported.ID || session.Props.SavePath != req.Props.SavePath || session.LockToken != "" {
		t.Fatal("administrative import was reassigned or given a normal upload lock")
	}
}

func TestEXTWeightedPolicyListOnlyHintsAutoAndDoesNotElect(t *testing.T) {
	f := newDAVDatabaseFixture(t)
	first, second := extTestPolicy(t, f, "display-first", 64), extTestPolicy(t, f, "display-second", 128)
	extTestPool(t, f,
		types.EXTStoragePolicyAssignment{PolicyID: first.ID, Weight: 1},
		types.EXTStoragePolicyAssignment{PolicyID: second.ID, Weight: 1000000})
	db := extTestFS(f)
	defer db.Recycle()
	for i := 0; i < 3; i++ {
		_, result, err := db.List(context.Background(), davURI(t, "/"))
		if err != nil || !result.EXTServerAuto || result.StoragePolicy.ID != first.ID {
			t.Fatal("list hint must be deterministic, current and separate from election", err)
		}
	}
	extTestPool(t, f)
	_, result, err := db.List(context.Background(), davURI(t, "/"))
	if err != nil || result.EXTServerAuto || result.StoragePolicy.ID != f.policy.ID {
		t.Fatal("cleared configuration did not restore the original list policy", err)
	}
}

func extStoredDocument(t *testing.T, f *davDatabaseFixture, parent *ent.File, name string, size int64, policy *ent.StoragePolicy) *ent.File {
	t.Helper()
	doc := f.document(parent, name, size)
	primary, err := f.client.Entity.Query().Where(entity.HasFileWith(file.ID(doc.ID))).Only(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if err := f.client.Entity.UpdateOne(primary).SetStoragePolicy(policy).Exec(context.Background()); err != nil {
		t.Fatal(err)
	}
	// Keep a deliberately unrelated base-policy stamp. Only the primary
	// entity identifies where the existing bytes actually reside.
	if err := f.client.File.UpdateOne(doc).SetStoragePolicyFiles(f.policy.ID).Exec(context.Background()); err != nil {
		t.Fatal(err)
	}
	current, err := f.client.File.Get(context.Background(), doc.ID)
	if err != nil {
		t.Fatal(err)
	}
	return current
}

func TestEXTWeightedPolicyRenameUsesPrimaryEntityNotBaseAndLeavesFoldersAlone(t *testing.T) {
	f := newDAVDatabaseFixture(t)
	image := extTestPolicy(t, f, "historical-image", 64, "jpg")
	if err := f.client.StoragePolicy.UpdateOne(f.policy).SetSettings(&types.PolicySetting{FileType: []string{"txt"}}).Exec(context.Background()); err != nil {
		t.Fatal(err)
	}
	// The old image policy is no longer available for new uploads, but an
	// existing owned entity remains readable and can be renamed legally.
	extTestPool(t, f, types.EXTStoragePolicyAssignment{PolicyID: f.policy.ID, Weight: 1})
	doc := extStoredDocument(t, f, f.root, "photo.jpg", 8, image)
	f.folder(f.root, "folder")
	db := extTestFS(f)
	defer db.Recycle()
	if _, err := db.Rename(context.Background(), davURI(t, "/photo.jpg"), "renamed.jpg"); err != nil {
		t.Fatal("legal historical-entity rename incorrectly used the text base policy", err)
	}
	if _, err := db.Rename(context.Background(), davURI(t, "/renamed.jpg"), "blocked.exe"); err == nil {
		t.Fatal("rename bypassed the primary policy extension restriction")
	}
	if _, err := db.Rename(context.Background(), davURI(t, "/folder"), "folder-renamed"); err != nil {
		t.Fatal("folder rename incorrectly required a primary entity", err)
	}
	current, err := f.client.File.Get(context.Background(), doc.ID)
	if err != nil || current.Name != "renamed.jpg" || current.PrimaryEntity != doc.PrimaryEntity {
		t.Fatal("rename changed the entity or wrong name", err)
	}
	primary, err := f.client.Entity.Get(context.Background(), doc.PrimaryEntity)
	if err != nil || primary.StoragePolicyEntities != image.ID {
		t.Fatal("rename migrated the physical storage policy", err)
	}
}

func TestEXTWeightedPolicyHeterogeneousOrdinaryCopyAndDAVCopyMove(t *testing.T) {
	for _, operation := range []string{"ordinary-copy", "dav-copy", "dav-move"} {
		t.Run(operation, func(t *testing.T) {
			f := newDAVDatabaseFixture(t)
			image := extTestPolicy(t, f, "weighted-image", 64, "jpg")
			if err := f.client.StoragePolicy.UpdateOne(f.policy).SetSettings(&types.PolicySetting{FileType: []string{"txt"}}).Exec(context.Background()); err != nil {
				t.Fatal(err)
			}
			extTestPool(t, f,
				types.EXTStoragePolicyAssignment{PolicyID: f.policy.ID, Weight: 1000000},
				types.EXTStoragePolicyAssignment{PolicyID: image.ID, Weight: 1})
			source := extStoredDocument(t, f, f.root, "photo.jpg", 8, image)
			destination := f.folder(f.root, "destination")
			db := extTestFS(f)
			defer db.Recycle()
			ctx, isCopy := context.Background(), operation != "dav-move"
			name := "photo.jpg"
			if operation != "ordinary-copy" {
				name = "renamed.jpg"
				ctx = WithDAVCopyMove(ctx, &DAVCopyMoveOptions{DestinationName: name, Depth: intsets.MaxInt, Overwrite: true})
			}
			if err := db.MoveOrCopy(ctx, []*fs.URI{davURI(t, "/photo.jpg")}, davURI(t, "/destination"), isCopy); err != nil {
				t.Fatal("legal heterogeneous operation used only the unrelated base policy", err)
			}
			copied := f.child(destination, name)
			if copied.PrimaryEntity != source.PrimaryEntity {
				t.Fatal("logical organization changed the existing primary entity")
			}
			original, err := f.client.File.Get(context.Background(), source.ID)
			if err != nil {
				t.Fatal(err)
			}
			if isCopy && (original.FileChildren != f.root.ID || original.Name != "photo.jpg") {
				t.Fatal("copy moved or renamed its source")
			}
			if !isCopy && (original.ID != copied.ID || original.FileChildren != destination.ID) {
				t.Fatal("move failed to retain the original file identity")
			}
			primary, err := f.client.Entity.Get(context.Background(), source.PrimaryEntity)
			if err != nil || primary.StoragePolicyEntities != image.ID {
				t.Fatal("copy/move migrated historical bytes", err)
			}
		})
	}
}

func TestEXTWeightedPolicyRecursiveCopyFailureRollsBackAndPreservesDAVOverwrite(t *testing.T) {
	for _, dav := range []bool{false, true} {
		t.Run(map[bool]string{false: "ordinary", true: "dav-overwrite"}[dav], func(t *testing.T) {
			f := newDAVDatabaseFixture(t)
			image := extTestPolicy(t, f, "small-image", 64, "jpg")
			text := extTestPolicy(t, f, "small-text", 64, "txt")
			extTestPool(t, f,
				types.EXTStoragePolicyAssignment{PolicyID: text.ID, Weight: 1},
				types.EXTStoragePolicyAssignment{PolicyID: image.ID, Weight: 1})
			bundle := f.folder(f.root, "bundle")
			source := extStoredDocument(t, f, bundle, "too-large.jpg", 128, image)
			destination := f.folder(f.root, "destination")
			var original *ent.File
			if dav {
				existing := f.folder(destination, "bundle")
				original = extStoredDocument(t, f, existing, "keep.txt", 3, text)
			}
			before, err := f.client.User.Get(context.Background(), f.user.ID)
			if err != nil {
				t.Fatal(err)
			}
			db := extTestFS(f)
			defer db.Recycle()
			ctx := context.Background()
			if dav {
				ctx = WithDAVCopyMove(ctx, &DAVCopyMoveOptions{DestinationName: "bundle", Depth: intsets.MaxInt, Overwrite: true})
			}
			if err := db.MoveOrCopy(ctx, []*fs.URI{davURI(t, "/bundle")}, davURI(t, "/destination"), true); err == nil {
				t.Fatal("recursive copy accepted a descendant too large for every target policy")
			}
			if !dav {
				count, err := f.client.File.Query().Where(file.FileChildren(destination.ID)).Count(context.Background())
				if err != nil || count != 0 {
					t.Fatal("failed recursive copy left a partial target directory", count, err)
				}
			} else if current, err := f.client.File.Get(context.Background(), original.ID); err != nil || current.PrimaryEntity != original.PrimaryEntity {
				t.Fatal("failed DAV replacement lost its original target", err)
			}
			after, err := f.client.User.Get(context.Background(), f.user.ID)
			if err != nil || after.Storage != before.Storage {
				t.Fatal("failed copy changed quota", err)
			}
			primary, err := f.client.Entity.Get(context.Background(), source.PrimaryEntity)
			if err != nil || primary.ReferenceCount != 1 {
				t.Fatal("failed copy leaked a source reference", err)
			}
			tasks, err := f.client.Task.Query().Count(context.Background())
			if err != nil || tasks != 0 {
				t.Fatal("failed replacement leaked a recycler outbox", tasks, err)
			}
		})
	}
}

func TestEXTWeightedPolicyEmptyFileSkipsUnsupportedOneDriveCandidate(t *testing.T) {
	f := newDAVDatabaseFixture(t)
	od, err := f.client.StoragePolicy.Create().SetName("onedrive-empty-unsupported").SetType(types.PolicyTypeOd).
		SetSettings(&types.PolicySetting{}).Save(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	extTestPool(t, f,
		types.EXTStoragePolicyAssignment{PolicyID: od.ID, Weight: 1000000},
		types.EXTStoragePolicyAssignment{PolicyID: f.policy.ID, Weight: 1})
	db := extTestFS(f)
	defer db.Recycle()
	ancestor := &File{Model: f.root, OwnerModel: f.user}
	for i := 0; i < 3; i++ {
		p, err := db.chooseUploadPolicy(context.Background(), ancestor, extTestUpload(t, "empty.txt", 0, 0))
		if err != nil || p.ID != f.policy.ID {
			t.Fatal("auto selection chose a provider known to reject empty uploads", p, err)
		}
	}
	if _, err := db.chooseUploadPolicy(context.Background(), ancestor, extTestUpload(t, "empty.txt", 0, od.ID)); err == nil {
		t.Fatal("explicit unsupported empty upload was accepted")
	}
}

func TestEXTWeightedPolicyExplicitUnsupportedDriverFailsClosed(t *testing.T) {
	f := newDAVDatabaseFixture(t)
	p := extTestPolicy(t, f, "unsupported-driver", 0)
	extTestPool(t, f, types.EXTStoragePolicyAssignment{PolicyID: p.ID, Weight: 1})
	db := extTestFS(f)
	defer db.Recycle()
	ancestor := &File{Model: f.root, OwnerModel: f.user}
	for _, driver := range []string{"load_balance", "unknown-unit-driver"} {
		if err := f.client.StoragePolicy.UpdateOne(p).SetType(driver).
			SetSettings(&types.PolicySetting{Relay: true}).Exec(context.Background()); err != nil {
			t.Fatal(err)
		}
		for _, requested := range []int{0, p.ID} {
			if _, err := db.chooseUploadPolicy(context.Background(), ancestor, extTestUpload(t, "unsupported.bin", 8, requested)); err == nil {
				t.Fatal("unsupported policy driver was admitted", driver, requested)
			}
		}
	}
}
