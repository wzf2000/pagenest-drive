package dbfs

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/cloudreve/Cloudreve/v4/ent"
	"github.com/cloudreve/Cloudreve/v4/ent/entity"
	"github.com/cloudreve/Cloudreve/v4/ent/file"
	"github.com/cloudreve/Cloudreve/v4/inventory"
	"github.com/cloudreve/Cloudreve/v4/inventory/types"
	"github.com/cloudreve/Cloudreve/v4/pkg/filemanager/fs"
	"github.com/gofrs/uuid"
)

func TestStorageQuotaPrepareTakesUserWriteLockBeforeEveryUserForeignKey(t *testing.T) {
	for _, mode := range []string{"chained-new-file", "new-version"} {
		t.Run(mode, func(t *testing.T) {
			f := newDAVDatabaseFixture(t)
			path := "/new/deep/upload.bin"
			var entityType *types.EntityType
			if mode == "new-version" {
				f.document(f.root, "versions.txt", 13)
				path = "/versions.txt"
				version := types.EntityTypeVersion
				entityType = &version
			}
			ctx := context.Background()
			for _, query := range []string{
				"CREATE TABLE quota_lock_order (id INTEGER PRIMARY KEY, kind TEXT)",
				"CREATE TRIGGER quota_user_write AFTER UPDATE OF storage ON users BEGIN INSERT INTO quota_lock_order(kind) VALUES ('user'); END",
				"CREATE TRIGGER quota_file_fk BEFORE INSERT ON files BEGIN INSERT INTO quota_lock_order(kind) VALUES ('file'); END",
				"CREATE TRIGGER quota_entity_fk BEFORE INSERT ON entities BEGIN INSERT INTO quota_lock_order(kind) VALUES ('entity'); END",
			} {
				if _, err := f.client.ExecContext(ctx, query); err != nil {
					t.Fatal(err)
				}
			}
			db := f.databaseFS()
			defer db.Recycle()
			session, err := db.PrepareUpload(ctx, &fs.UploadRequest{Props: &fs.UploadProps{
				Uri: davURI(t, path), Size: 8, SavePath: "synthetic-unwritten-object", EntityType: entityType,
				UploadSessionID: uuid.Must(uuid.NewV4()).String(), ExpireAt: time.Now().Add(time.Hour),
			}})
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = db.Unlock(context.Background(), session.LockToken) }()
			rows, err := f.client.QueryContext(ctx, "SELECT kind FROM quota_lock_order ORDER BY id")
			if err != nil {
				t.Fatal(err)
			}
			var order []string
			for rows.Next() {
				var kind string
				if err := rows.Scan(&kind); err != nil {
					_ = rows.Close()
					t.Fatal(err)
				}
				order = append(order, kind)
			}
			if err := rows.Err(); err != nil {
				_ = rows.Close()
				t.Fatal(err)
			}
			_ = rows.Close()
			if len(order) < 3 || order[0] != "user" || order[len(order)-1] != "user" {
				t.Fatalf("expected actual lock UPDATE before FK writes, guard UPDATE last: %v", order)
			}
			if mode == "chained-new-file" && strings.Join(order, ",") != "user,file,file,file,entity,user" {
				t.Fatalf("outer prepare must lock before even intermediate-folder FKs: %v", order)
			}
			if mode == "new-version" && strings.Join(order, ",") != "user,entity,user" {
				t.Fatalf("new version must lock before entity FK, charge once: %v", order)
			}
		})
	}
}

func storageVersionFixture(t *testing.T, uploading bool) (*davDatabaseFixture, *DBFS, *File, *ent.Entity) {
	t.Helper()
	f := newDAVDatabaseFixture(t)
	doc := f.document(f.root, "versions.txt", 13)
	ctx := context.Background()
	create := f.client.Entity.Create().SetType(int(types.EntityTypeVersion)).SetSource("synthetic-old-version").
		SetSize(5).SetStoragePolicy(f.policy).SetUser(f.user).AddFile(doc)
	if uploading {
		create.SetUploadSessionID(uuid.Must(uuid.NewV4()))
	}
	old, err := create.Save(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if err := f.client.User.UpdateOne(f.user).AddStorage(5).Exec(ctx); err != nil {
		t.Fatal(err)
	}
	if uploading {
		if err := inventory.NewFileClient(f.client, "sqlite", f.hasher).UpsertMetadata(ctx, doc,
			map[string]string{MetadataUploadSessionID: old.UploadSessionID.String(), ThumbDisabledKey: "true"}, nil); err != nil {
			t.Fatal(err)
		}
	}
	loaded, err := f.client.File.Query().Where(file.ID(doc.ID)).WithEntities().WithMetadata().Only(ctx)
	if err != nil {
		t.Fatal(err)
	}
	db := f.databaseFS()
	t.Cleanup(db.Recycle)
	return f, db, &File{Model: loaded, OwnerModel: f.user}, old
}

func TestStorageQuotaVersionDeletionChargesExactlyOnceIncludingInheritedTx(t *testing.T) {
	for _, inherited := range []bool{false, true} {
		t.Run(map[bool]string{false: "direct", true: "inherited"}[inherited], func(t *testing.T) {
			f, db, target, old := storageVersionFixture(t, false)
			ctx := context.Background()
			var outer *inventory.Tx
			if inherited {
				fc, tx, txCtx, err := inventory.WithTx(ctx, db.fileClient)
				if err != nil {
					t.Fatal(err)
				}
				outer, ctx = tx, txCtx
				t.Cleanup(func() { _ = inventory.Rollback(tx) })
				if err := db.deleteEntity(ctx, target, old.ID); err != nil {
					t.Fatal(err)
				}
				owner, err := fc.GetClient().User.Get(ctx, f.user.ID)
				if err != nil || owner.Storage != 18 {
					t.Fatalf("inherited helper applied/committed counter early: %v %v", owner, err)
				}
				if err := inventory.CommitWithStorageDiff(ctx, outer, f.logger, db.userClient); err != nil {
					t.Fatal(err)
				}
			} else if err := db.deleteEntity(ctx, target, old.ID); err != nil {
				t.Fatal(err)
			}
			owner, err := f.client.User.Get(context.Background(), f.user.ID)
			if err != nil || owner.Storage != 13 {
				t.Fatalf("deleting one 5-byte version must charge 18→13 exactly once: %v %v", owner, err)
			}
			if linked, err := f.client.Entity.Query().Where(entity.ID(old.ID), entity.HasFile()).Exist(context.Background()); err != nil || linked {
				t.Fatalf("deleted historical version still linked: %v %v", linked, err)
			}
		})
	}
}

func TestStorageQuotaCancelVersionFailurePreservesLinkQuotaAndMetadata(t *testing.T) {
	for _, failStorage := range []bool{false, true} {
		t.Run(map[bool]string{false: "success", true: "database-write-failure"}[failStorage], func(t *testing.T) {
			f, db, target, old := storageVersionFixture(t, true)
			ctx := context.Background()
			if failStorage {
				if _, err := f.client.ExecContext(ctx, "CREATE TRIGGER reject_storage BEFORE UPDATE OF storage ON users BEGIN SELECT RAISE(ABORT, 'synthetic-cancel-storage-fault'); END"); err != nil {
					t.Fatal(err)
				}
			}
			_, err := db.CancelUploadSession(ctx, davURI(t, "/versions.txt"), old.UploadSessionID.String(), nil)
			if failStorage {
				if err == nil || !strings.Contains(err.Error(), "synthetic-cancel-storage-fault") {
					t.Fatalf("cancel swallowed database failure: %v", err)
				}
			} else if err != nil {
				t.Fatal(err)
			}
			owner, err := f.client.User.Get(ctx, f.user.ID)
			want := int64(13)
			if failStorage {
				want = 18
			}
			if err != nil || owner.Storage != want {
				t.Fatalf("cancel storage=%v, want %d; error=%v", owner, want, err)
			}
			linked, err := f.client.Entity.Query().Where(entity.ID(old.ID), entity.HasFileWith(file.ID(target.ID()))).Exist(ctx)
			if err != nil || linked != failStorage {
				t.Fatalf("cancel link/rollback=%v want %v error=%v", linked, failStorage, err)
			}
			metadata, err := f.client.Metadata.Query().Where().All(ctx)
			if err != nil {
				t.Fatal(err)
			}
			if failStorage && len(metadata) != 2 || !failStorage && len(metadata) != 0 {
				t.Fatalf("upload metadata must share counter transaction, got %d", len(metadata))
			}
		})
	}
}
