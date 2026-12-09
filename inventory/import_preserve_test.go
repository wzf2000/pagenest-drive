package inventory

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/wzf2000/pagenest-drive/ent"
	"github.com/wzf2000/pagenest-drive/ent/file"
	"github.com/wzf2000/pagenest-drive/inventory/types"
)

func TestEXTImportPreservationIsAtomicAndNotInheritedByNormalVersions(t *testing.T) {
	for _, tc := range []struct {
		name                      string
		importing, preserve, want bool
	}{
		{"safe-import-default-delete", true, true, true},
		{"safe-import-explicit-delete", true, true, true},
		{"safe-import-explicit-unlink", true, true, true},
		{"legacy-import", true, false, false},
		{"new-version-not-importing", false, true, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newStorageQuotaFixture(t, 1024)
			mtime := time.Date(2026, time.November, 21, 8, 0, 7, 123456789, time.FixedZone("source-offset", 8*60*60))
			if !tc.want {
				// Legacy paths are controls; only the protected path adds UTC
				// normalization for previously unsupported offset zone names.
				mtime = mtime.UTC()
			}
			ctx := context.WithValue(context.Background(), PreserveImportSource{}, tc.preserve)
			ctx = context.WithValue(ctx, UserCtx{}, f.owner)
			fc, tx, ctx, err := WithTx(ctx, f.files(f.client))
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = Rollback(tx) }()
			if err := LockStorageUsers(ctx, tx, f.owner.ID); err != nil {
				t.Fatal(err)
			}
			created, object, diff, err := fc.CreateFile(ctx, f.root, &CreateFileParameters{Name: tc.name, FileType: types.FileTypeFile, StoragePolicyID: f.policy.ID,
				EntityParameters: &EntityParameters{EntityType: types.EntityTypeVersion, Source: "/synthetic/" + tc.name, Size: 8,
					ModifiedAt: &mtime, Importing: tc.importing}})
			if err != nil {
				_ = Rollback(tx)
				t.Fatal(err)
			}
			assertImportSourceMtime(t, object.RecycleOptions, mtime, tc.want)
			tx.AppendStorageDiff(diff)
			if err := CommitWithStorageDiff(ctx, tx, nil, NewUserClient(f.client)); err != nil {
				t.Fatal(err)
			}
			stored, err := f.client.Entity.Get(context.Background(), object.ID)
			if err != nil {
				t.Fatal(err)
			}
			assertImportSourceMtime(t, stored.RecycleOptions, mtime, tc.want)
			if got := f.used(t); got != 8 {
				t.Fatalf("stored entity not charged atomically: quota %d, want 8", got)
			}
			if tc.want {
				var options *types.EntityRecycleOption
				switch tc.name {
				case "safe-import-explicit-delete":
					options = &types.EntityRecycleOption{UnlinkOnly: false}
				case "safe-import-explicit-unlink":
					options = &types.EntityRecycleOption{UnlinkOnly: true}
				}
				testPreservedImportDelete(t, f, created.ID, object.ID, options, mtime)
			}
		})
	}
}

func assertImportSourceMtime(t *testing.T, options *types.EntityRecycleOption, want time.Time, preserved bool) {
	t.Helper()
	if !preserved {
		if options != nil {
			t.Fatalf("unexpected recycle options for unprotected entity: %+v", options)
		}
		return
	}
	if options == nil || !options.UnlinkOnly || options.EXTImportSourceMtime == nil ||
		!options.EXTImportSourceMtime.Equal(want) || options.EXTImportSourceMtime.Location() != time.UTC {
		t.Fatalf("preserved source instant or UnlinkOnly changed: %+v, want exact UTC %s", options, want.UTC())
	}
	bytes, err := json.Marshal(options)
	if err != nil {
		t.Fatal(err)
	}
	var wire struct {
		Mtime string `json:"ext_import_source_mtime"`
	}
	if err := json.Unmarshal(bytes, &wire); err != nil {
		t.Fatal(err)
	}
	if wire.Mtime != "2026-11-21T00:00:07.123456789Z" {
		t.Fatalf("wire loses source timestamp precision: %q", wire.Mtime)
	}
}

func TestEXTImportPreservationRejectsMissingOrZeroMtimeAtomically(t *testing.T) {
	for _, tc := range []struct {
		name  string
		mtime *time.Time
	}{
		{name: "missing"},
		{name: "zero", mtime: &time.Time{}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newStorageQuotaFixture(t, 1024)
			ctx := context.WithValue(context.Background(), PreserveImportSource{}, true)
			ctx = context.WithValue(ctx, UserCtx{}, f.owner)
			fc, tx, ctx, err := WithTx(ctx, f.files(f.client))
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = Rollback(tx) }()
			if err := LockStorageUsers(ctx, tx, f.owner.ID); err != nil {
				t.Fatal(err)
			}
			_, _, diff, err := fc.CreateFile(ctx, f.root, &CreateFileParameters{
				Name: tc.name, FileType: types.FileTypeFile, StoragePolicyID: f.policy.ID,
				EntityParameters: &EntityParameters{EntityType: types.EntityTypeVersion, Source: "/synthetic/" + tc.name, Size: 8,
					ModifiedAt: tc.mtime, Importing: true},
			})
			if err == nil || !strings.Contains(err.Error(), "preserved import requires a known source modification time") || len(diff) != 0 {
				t.Fatalf("unexpected missing-mtime result: diff %v, error %v", diff, err)
			}
			if err := Rollback(tx); err != nil {
				t.Fatal(err)
			}
			f.counts(t, 0, 0)
			if got := f.used(t); got != 0 {
				t.Fatalf("failed import changed quota: %d", got)
			}
		})
	}
}

func testPreservedImportDelete(t *testing.T, f *storageQuotaFixture, fileID, entityID int, options *types.EntityRecycleOption, mtime time.Time) {
	t.Helper()
	ctx := context.WithValue(context.Background(), UserCtx{}, f.owner)
	fi, err := f.client.File.Query().Where(file.ID(fileID)).WithEntities().WithMetadata().Only(ctx)
	if err != nil {
		t.Fatal(err)
	}
	fc, tx, txCtx, err := WithTx(ctx, f.files(f.client))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = Rollback(tx) }()
	if err := LockStorageUsers(txCtx, tx, f.owner.ID); err != nil {
		t.Fatal(err)
	}
	_, diff, err := fc.Delete(txCtx, []*ent.File{fi}, options)
	if err != nil {
		_ = Rollback(tx)
		t.Fatal(err)
	}
	tx.AppendStorageDiff(diff)
	if err := CommitWithStorageDiff(txCtx, tx, nil, NewUserClient(f.client)); err != nil {
		t.Fatal(err)
	}
	object, err := f.client.Entity.Get(ctx, entityID)
	if err != nil {
		t.Fatal(err)
	}
	assertImportSourceMtime(t, object.RecycleOptions, mtime, true)
	if got := f.used(t); got != 0 {
		t.Fatalf("deleting the index did not release quota: %d", got)
	}
}
