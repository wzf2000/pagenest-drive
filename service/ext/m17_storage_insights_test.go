package ext

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"github.com/wzf2000/pagenest-drive/ent/file"
	"github.com/wzf2000/pagenest-drive/inventory/types"
	"github.com/wzf2000/pagenest-drive/pkg/pat"
	"github.com/wzf2000/pagenest-drive/pkg/serializer"
)

func TestM17ClassifyStorageCategory(t *testing.T) {
	cases := map[string]string{
		"report.PDF":        StorageCategoryDocuments,
		"notes.md":          StorageCategoryDocuments,
		"photo.JPG":         StorageCategoryPhotos,
		"cover.webp":        StorageCategoryPhotos,
		"clip.mkv":          StorageCategoryVideo,
		"song.flac":         StorageCategoryAudio,
		"backup.tar.gz":     StorageCategoryArchives,
		"archive.7z":        StorageCategoryArchives,
		"binary.bin":        StorageCategoryOther,
		"README":            StorageCategoryOther,
		"data.unknown_type": StorageCategoryOther,
	}
	for name, want := range cases {
		require.Equal(t, want, ClassifyStorageCategory(name), "file=%s", name)
	}
}

func TestM17StorageInsightsIsolationVaultCategoriesTrashAndPAT(t *testing.T) {
	dep, userA, userB := setupM6Fixture(t)
	ctx := context.Background()
	ctxA := m6UserCtx(dep, userA)
	ctxB := m6UserCtx(dep, userB)
	db := dep.DBClient()

	_, err := CLIMkdir(ctxA, &CLIMkdirInput{Path: "/Documents"})
	require.NoError(t, err)
	_, err = CLIMkdir(ctxB, &CLIMkdirInput{Path: "/PrivateB"})
	require.NoError(t, err)

	rootA, err := dep.FileClient().Root(ctx, userA)
	require.NoError(t, err)
	rootB, err := dep.FileClient().Root(ctx, userB)
	require.NoError(t, err)

	makeFolder := func(ownerID, parentID int, name string) int {
		f, fErr := db.File.Create().
			SetName(name).
			SetType(int(types.FileTypeFolder)).
			SetOwnerID(ownerID).
			SetFileChildren(parentID).
			SetSize(0).
			Save(ctx)
		require.NoError(t, fErr)
		return f.ID
	}

	makeFile := func(ownerID, parentID int, name string, size int64, updatedAt time.Time) int {
		f, fErr := db.File.Create().
			SetName(name).
			SetType(int(types.FileTypeFile)).
			SetOwnerID(ownerID).
			SetFileChildren(parentID).
			SetSize(size).
			SetUpdatedAt(updatedAt).
			Save(ctx)
		require.NoError(t, fErr)
		return f.ID
	}

	now := time.Date(2026, 12, 20, 12, 0, 0, 0, time.UTC)
	oldDate := now.AddDate(0, 0, -240)
	recentDate := now.AddDate(0, 0, -10)

	// User A active folders
	docsRow, err := db.File.Query().Where(file.OwnerID(userA.ID), file.Name("Documents")).Only(ctx)
	require.NoError(t, err)
	docsID := docsRow.ID
	subDocsID := makeFolder(userA.ID, docsID, "Specs")
	mediaID := makeFolder(userA.ID, rootA.ID, "Media")
	vaultID := makeFolder(userA.ID, rootA.ID, "vault")
	vaultSubID := makeFolder(userA.ID, vaultID, "keys")

	// User A active files across all 6 categories
	makeFile(userA.ID, subDocsID, "architecture.pdf", 8*1024*1024, oldDate)     // documents, cold large
	makeFile(userA.ID, docsID, "old-note.md", 1024, oldDate)                    // documents, old small (not cold)
	makeFile(userA.ID, mediaID, "hero.webp", 2*1024*1024, recentDate)           // photos
	makeFile(userA.ID, mediaID, "demo.mp4", 12*1024*1024, recentDate)           // video, recent large (not cold)
	makeFile(userA.ID, mediaID, "track.flac", 4*1024*1024, oldDate)             // audio, <5MiB
	makeFile(userA.ID, rootA.ID, "bundle.zip", 6*1024*1024, oldDate)            // archives, cold large
	makeFile(userA.ID, rootA.ID, "payload.dat", 512*1024, recentDate)           // other

	// Zero-knowledge /vault files — MUST NEVER appear in insights
	makeFile(userA.ID, vaultID, "secret-vault.mp4", 99*1024*1024, oldDate)
	makeFile(userA.ID, vaultSubID, "recovery.pdf", 50*1024*1024, oldDate)

	// User A trashed files: one detached directly, one inside a detached trashed folder
	trashDirect, err := db.File.Create().
		SetName("uuid-trashed-direct.bin").
		SetType(int(types.FileTypeFile)).
		SetOwnerID(userA.ID).
		SetSize(3 * 1024 * 1024).
		SetUpdatedAt(oldDate).
		Save(ctx)
	require.NoError(t, err)
	_ = trashDirect

	trashFolder, err := db.File.Create().
		SetName("uuid-trashed-folder").
		SetType(int(types.FileTypeFolder)).
		SetOwnerID(userA.ID).
		SetSize(0).
		Save(ctx)
	require.NoError(t, err)
	makeFile(userA.ID, trashFolder.ID, "inside-trash.zip", 4*1024*1024, oldDate)

	// Ensure symbolic files are ignored
	_, err = db.File.Create().
		SetName("shortcut.pdf").
		SetType(int(types.FileTypeFile)).
		SetOwnerID(userA.ID).
		SetFileChildren(docsID).
		SetIsSymbolic(true).
		SetSize(77 * 1024 * 1024).
		Save(ctx)
	require.NoError(t, err)

	// User B files — MUST be strictly isolated from User A
	bFolderRow, err := db.File.Query().Where(file.OwnerID(userB.ID), file.Name("PrivateB")).Only(ctx)
	require.NoError(t, err)
	bFolder := bFolderRow.ID
	_ = rootB
	makeFile(userB.ID, bFolder, "b-secret.mov", 120*1024*1024, oldDate)

	// Verify User A insights
	resA, err := GetStorageInsights(ctxA, StorageInsightsOptions{Now: now})
	require.NoError(t, err)
	require.True(t, resA.VaultExcluded)
	require.Equal(t, 7, resA.FileCount)
	require.Equal(t, 3, resA.FolderCount) // Documents, Documents/Specs, Media (vault & vault/keys excluded)

	expectedActive := int64(8*1024*1024 + 1024 + 2*1024*1024 + 12*1024*1024 + 4*1024*1024 + 6*1024*1024 + 512*1024)
	require.Equal(t, expectedActive, resA.AnalyzedBytes)

	catMap := make(map[string]StorageCategoryBucketDTO, len(resA.Categories))
	for _, c := range resA.Categories {
		catMap[c.Key] = c
	}
	require.Len(t, resA.Categories, 6)
	require.Equal(t, int64(8*1024*1024+1024), catMap[StorageCategoryDocuments].Bytes)
	require.Equal(t, 2, catMap[StorageCategoryDocuments].Count)
	require.Equal(t, int64(2*1024*1024), catMap[StorageCategoryPhotos].Bytes)
	require.Equal(t, int64(12*1024*1024), catMap[StorageCategoryVideo].Bytes)
	require.Equal(t, int64(4*1024*1024), catMap[StorageCategoryAudio].Bytes)
	require.Equal(t, int64(6*1024*1024), catMap[StorageCategoryArchives].Bytes)
	require.Equal(t, int64(512*1024), catMap[StorageCategoryOther].Bytes)

	// Top file should be demo.mp4 (12 MiB), never /vault or User B
	require.NotEmpty(t, resA.TopFiles)
	require.Equal(t, "demo.mp4", resA.TopFiles[0].Name)
	for _, tf := range resA.TopFiles {
		require.NotContains(t, tf.VirtualPath, "/vault")
		require.NotEqual(t, "b-secret.mov", tf.Name)
		require.NotEqual(t, "shortcut.pdf", tf.Name)
	}

	// Top folders should include /Media (18 MiB), /Documents (8 MiB + 1024), /Documents/Specs (8 MiB)
	require.Len(t, resA.TopFolders, 3)
	require.Equal(t, "/Media", resA.TopFolders[0].VirtualPath)
	require.Equal(t, int64(18*1024*1024), resA.TopFolders[0].Bytes)
	require.Equal(t, "/Documents", resA.TopFolders[1].VirtualPath)
	require.Equal(t, int64(8*1024*1024+1024), resA.TopFolders[1].Bytes)
	require.Equal(t, int64(1024), resA.TopFolders[1].DirectBytes)
	require.Equal(t, "/Documents/Specs", resA.TopFolders[2].VirtualPath)

	// Cold large files (>=180d & >=5MiB): architecture.pdf (8 MiB) and bundle.zip (6 MiB)
	require.Equal(t, 2, resA.ColdTotalCount)
	require.Equal(t, int64(14*1024*1024), resA.ColdTotalBytes)
	require.Len(t, resA.ColdFiles, 2)
	require.Equal(t, "architecture.pdf", resA.ColdFiles[0].Name)
	require.Equal(t, "bundle.zip", resA.ColdFiles[1].Name)
	require.GreaterOrEqual(t, resA.ColdFiles[0].DaysStale, 239)

	// Trash stats: 3 MiB direct + 4 MiB inside trashed folder = 7 MiB, 2 files
	require.Equal(t, 2, resA.TrashCount)
	require.Equal(t, int64(7*1024*1024), resA.TrashBytes)
	require.Equal(t, int64(21*1024*1024), resA.ReclaimableHintBytes)

	// Verify User B only sees User B's file
	resB, err := GetStorageInsights(ctxB, StorageInsightsOptions{Now: now})
	require.NoError(t, err)
	require.Equal(t, 1, resB.FileCount)
	require.Equal(t, int64(120*1024*1024), resB.AnalyzedBytes)
	require.Equal(t, 0, resB.TrashCount)

	// Verify PAT without files:read is rejected
	noReadAC, err := pat.NewAuthContext(1, "no-read", "pn_1", []string{pat.ScopeSharesRead}, "/", nil)
	require.NoError(t, err)
	noScopeCtx := pat.WithContext(ctxA, noReadAC)
	_, err = GetStorageInsights(noScopeCtx, StorageInsightsOptions{Now: now})
	require.Error(t, err)
	var appErr serializer.AppError
	require.True(t, errors.As(err, &appErr))
	require.Equal(t, serializer.CodeNoPermissionErr, appErr.Code)

	// Verify PAT with files:read and path_prefix="/Documents" restricts scope and hides trash
	docsOnlyAC, err := pat.NewAuthContext(2, "docs-only", "pn_2", []string{pat.ScopeFilesRead}, "/Documents", nil)
	require.NoError(t, err)
	scopedCtx := pat.WithContext(ctxA, docsOnlyAC)
	resScoped, err := GetStorageInsights(scopedCtx, StorageInsightsOptions{Now: now})
	require.NoError(t, err)
	require.Equal(t, "/Documents", resScoped.ScopedPathPrefix)
	require.Equal(t, 2, resScoped.FileCount)
	require.Equal(t, 2, resScoped.FolderCount)
	require.Equal(t, int64(8*1024*1024+1024), resScoped.AnalyzedBytes)
	require.Equal(t, 0, resScoped.TrashCount)
	require.Equal(t, int64(0), resScoped.TrashBytes)
	require.Equal(t, 1, resScoped.ColdTotalCount)
	require.Equal(t, "architecture.pdf", resScoped.ColdFiles[0].Name)

	// Sanity check DB query didn't leave soft-deleted rows leaking
	_, err = db.File.UpdateOneID(trashDirect.ID).SetDeletedAt(now).Save(ctx)
	require.NoError(t, err)
	resAfter, err := GetStorageInsights(ctxA, StorageInsightsOptions{Now: now})
	require.NoError(t, err)
	require.Equal(t, 1, resAfter.TrashCount)
	require.Equal(t, int64(4*1024*1024), resAfter.TrashBytes)

	// Sanity verify Ent field exists (no unused import)
	cnt, err := db.File.Query().Where(file.OwnerID(userA.ID), file.DeletedAtIsNil()).Count(ctx)
	require.NoError(t, err)
	require.Positive(t, cnt)
}
