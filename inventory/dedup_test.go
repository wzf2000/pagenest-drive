package inventory

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"testing"
	"time"

	"github.com/cloudreve/Cloudreve/v4/ent"
	"github.com/cloudreve/Cloudreve/v4/ent/file"
	"github.com/cloudreve/Cloudreve/v4/inventory/types"
	"github.com/cloudreve/Cloudreve/v4/pkg/boolset"
	"github.com/cloudreve/Cloudreve/v4/pkg/conf"
	"github.com/cloudreve/Cloudreve/v4/pkg/logging"
	"github.com/gofrs/uuid"
	"github.com/stretchr/testify/require"
)

func testSHA256Hex(payload []byte) string {
	sum := sha256.Sum256(payload)
	return hex.EncodeToString(sum[:])
}

type dedupTestFixture struct {
	client  *ent.Client
	files   FileClient
	policyA *ent.StoragePolicy
	policyB *ent.StoragePolicy
	userA   *ent.User
	userB   *ent.User
	rootA   *ent.File
	rootB   *ent.File
}

func newDedupTestFixture(t *testing.T) *dedupTestFixture {
	t.Helper()
	ctx := context.Background()
	logger := logging.NewConsoleLogger(logging.LevelError)
	cfg := extSQLiteConfig{database: conf.Database{Type: conf.SQLiteDB, DBFile: ":memory:"}}
	client, err := NewRawEntClient(logger, cfg)
	require.NoError(t, err)
	t.Cleanup(func() { _ = client.Close() })

	require.NoError(t, client.Schema.Create(ctx))

	policyA, err := client.StoragePolicy.Create().
		SetName("PolicyA").
		SetType("local").
		Save(ctx)
	require.NoError(t, err)

	policyB, err := client.StoragePolicy.Create().
		SetName("PolicyB").
		SetType("local").
		Save(ctx)
	require.NoError(t, err)

	grp, err := client.Group.Create().
		SetName("DedupGroup").
		SetMaxStorage(10 * 1024 * 1024).
		SetPermissions(&boolset.BooleanSet{}).
		SetStoragePolicyID(policyA.ID).
		Save(ctx)
	require.NoError(t, err)

	userA, err := client.User.Create().
		SetEmail("dedup-a@example.test").
		SetNick("user-a").
		SetGroup(grp).
		Save(ctx)
	require.NoError(t, err)

	userB, err := client.User.Create().
		SetEmail("dedup-b@example.test").
		SetNick("user-b").
		SetGroup(grp).
		Save(ctx)
	require.NoError(t, err)

	rootA, err := client.File.Create().
		SetName(RootFolderName).
		SetType(int(types.FileTypeFolder)).
		SetOwner(userA).
		Save(ctx)
	require.NoError(t, err)

	rootB, err := client.File.Create().
		SetName(RootFolderName).
		SetType(int(types.FileTypeFolder)).
		SetOwner(userB).
		Save(ctx)
	require.NoError(t, err)

	return &dedupTestFixture{
		client:  client,
		files:   NewFileClient(client, conf.SQLiteDB, nil),
		policyA: policyA,
		policyB: policyB,
		userA:   userA,
		userB:   userB,
		rootA:   rootA,
		rootB:   rootB,
	}
}

func (f *dedupTestFixture) seedCompletedFile(t *testing.T, parent *ent.File, policyID int, name string, payload []byte, verified bool) (*ent.File, *ent.Entity) {
	t.Helper()
	ctx := context.Background()
	sha := ""
	if verified {
		sha = testSHA256Hex(payload)
	}
	createdFile, createdEntity, _, err := f.files.CreateFile(ctx, parent, &CreateFileParameters{
		FileType:        types.FileTypeFile,
		Name:            name,
		StoragePolicyID: policyID,
		EntityParameters: &EntityParameters{
			EntityType:    types.EntityTypeVersion,
			Source:        "uploads/" + name,
			Size:          int64(len(payload)),
			ContentSHA256: sha,
			Importing:     true,
		},
	})
	require.NoError(t, err)
	return createdFile, createdEntity
}

func TestNormalizeSHA256AndSetEntityContentSHA256(t *testing.T) {
	rawUpper := "A3F5D2E1B4C60718293A4B5C6D7E8F90123456789ABCDEF0123456789ABCDEF0"
	norm, ok := NormalizeSHA256(rawUpper)
	require.True(t, ok)
	require.Equal(t, "a3f5d2e1b4c60718293a4b5c6d7e8f90123456789abcdef0123456789abcdef0", norm)

	for _, bad := range []string{"", "abc", rawUpper + "0", "zzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzz"} {
		_, ok := NormalizeSHA256(bad)
		require.False(t, ok, "expected rejection for invalid sha256 %q", bad)
	}

	f := newDedupTestFixture(t)
	ctx := context.Background()
	payload := []byte("verified content payload")
	fileModel, entityModel := f.seedCompletedFile(t, f.rootA, f.policyA.ID, "sample.bin", payload, false)
	require.Equal(t, "", entityModel.ContentSha256)

	require.Error(t, f.files.SetEntityContentSHA256(ctx, fileModel, entityModel.ID, "not-valid-hex"))

	digest := testSHA256Hex(payload)
	require.NoError(t, f.files.SetEntityContentSHA256(ctx, fileModel, entityModel.ID, digest))

	reloaded, err := f.client.Entity.Get(ctx, entityModel.ID)
	require.NoError(t, err)
	require.Equal(t, digest, reloaded.ContentSha256)
}

func TestReuseEntityByContentSHA256AndRejections(t *testing.T) {
	f := newDedupTestFixture(t)
	ctx := context.Background()

	verifiedPayload := []byte("same-policy-dedup-blob-bytes")
	verifiedSHA := testSHA256Hex(verifiedPayload)
	_, srcEntity := f.seedCompletedFile(t, f.rootA, f.policyA.ID, "original.bin", verifiedPayload, true)

	// 1. Same policy + matching size + verified hash succeeds and increments reference_count.
	fc, tx, txCtx, err := WithTx(ctx, f.files)
	require.NoError(t, err)
	res, err := fc.ReuseEntityByContentSHA256(txCtx, &DedupReuseParameters{
		OwnerID:         f.userB.ID,
		Parent:          f.rootB,
		FileName:        "reused-by-b.bin",
		StoragePolicyID: f.policyA.ID,
		Size:            int64(len(verifiedPayload)),
		ContentSHA256:   verifiedSHA,
	})
	require.NoError(t, err)
	require.True(t, res.Matched)
	require.Equal(t, srcEntity.ID, res.Entity.ID)
	require.Equal(t, srcEntity.ID, res.File.PrimaryEntity)
	require.Equal(t, int64(len(verifiedPayload)), res.StorageDiff[f.userB.ID])
	require.NoError(t, Commit(tx))

	reloadedEntity, err := f.client.Entity.Get(ctx, srcEntity.ID)
	require.NoError(t, err)
	require.Equal(t, 2, reloadedEntity.ReferenceCount)

	// 2. Cross-policy must NEVER match even for the same user, hash, and size.
	fc2, tx2, txCtx2, err := WithTx(ctx, f.files)
	require.NoError(t, err)
	crossRes, err := fc2.ReuseEntityByContentSHA256(txCtx2, &DedupReuseParameters{
		OwnerID:         f.userA.ID,
		Parent:          f.rootA,
		FileName:        "cross-policy.bin",
		StoragePolicyID: f.policyB.ID,
		Size:            int64(len(verifiedPayload)),
		ContentSHA256:   verifiedSHA,
	})
	require.NoError(t, err)
	require.False(t, crossRes.Matched)
	_ = Rollback(tx2)

	// 3. Size mismatch with identical SHA-256 must NEVER match.
	fc3, tx3, txCtx3, err := WithTx(ctx, f.files)
	require.NoError(t, err)
	sizeMismatchRes, err := fc3.ReuseEntityByContentSHA256(txCtx3, &DedupReuseParameters{
		OwnerID:         f.userA.ID,
		Parent:          f.rootA,
		FileName:        "wrong-size.bin",
		StoragePolicyID: f.policyA.ID,
		Size:            int64(len(verifiedPayload)) + 1,
		ContentSHA256:   verifiedSHA,
	})
	require.NoError(t, err)
	require.False(t, sizeMismatchRes.Matched)
	_ = Rollback(tx3)

	// 4. Unverified (content_sha256 == ""), uploading (upload_session_id != nil), and stale (ref == 0) entities must NEVER match.
	f.seedCompletedFile(t, f.rootA, f.policyA.ID, "unverified.bin", []byte("unverified-only-payload"), false)
	uploadingPayload := []byte("still-uploading-blob")
	uploadingSHA := testSHA256Hex(uploadingPayload)
	sid := uuid.Must(uuid.NewV4())
	_, err = f.client.Entity.Create().
		SetType(int(types.EntityTypeVersion)).
		SetSource("uploads/pending.bin").
		SetSize(int64(len(uploadingPayload))).
		SetUploadSessionID(sid).
		SetStoragePolicyID(f.policyA.ID).
		Save(ctx)
	require.NoError(t, err)
	// Simulate an incomplete entity that somehow still has upload_session_id via raw update.
	stalePayload := []byte("stale-recycled-blob")
	staleSHA := testSHA256Hex(stalePayload)
	_, err = f.client.Entity.Create().
		SetType(int(types.EntityTypeVersion)).
		SetSource("uploads/stale.bin").
		SetSize(int64(len(stalePayload))).
		SetReferenceCount(0).
		SetContentSha256(staleSHA).
		SetStoragePolicyID(f.policyA.ID).
		Save(ctx)
	require.NoError(t, err)

	for _, tc := range []struct {
		name string
		size int64
		sha  string
	}{
		{name: "uploading-sha", size: int64(len(uploadingPayload)), sha: uploadingSHA},
		{name: "stale-ref-zero", size: int64(len(stalePayload)), sha: staleSHA},
		{name: "empty-sha", size: int64(len(verifiedPayload)), sha: ""},
		{name: "forged-bad-hex", size: int64(len(verifiedPayload)), sha: "deadbeef"},
	} {
		fcCheck, txCheck, txCtxCheck, err := WithTx(ctx, f.files)
		require.NoError(t, err)
		badRes, err := fcCheck.ReuseEntityByContentSHA256(txCtxCheck, &DedupReuseParameters{
			OwnerID:         f.userA.ID,
			Parent:          f.rootA,
			FileName:        tc.name + ".bin",
			StoragePolicyID: f.policyA.ID,
			Size:            tc.size,
			ContentSHA256:   tc.sha,
		})
		require.NoError(t, err)
		require.False(t, badRes.Matched, "expected rejection for %s", tc.name)
		_ = Rollback(txCheck)
	}

	// 5. Updating an existing file (with higher old entity ID) via dedup to reuse lower-ID srcEntity must keep srcEntity and cap old version cleanly.
	existingPayload := []byte("old-version-to-replace")
	existingFile, oldEntity := f.seedCompletedFile(t, f.rootA, f.policyA.ID, "target-update.bin", existingPayload, true)
	require.Greater(t, oldEntity.ID, srcEntity.ID)

	fcUp, txUp, txCtxUp, err := WithTx(ctx, f.files)
	require.NoError(t, err)
	upRes, err := fcUp.ReuseEntityByContentSHA256(txCtxUp, &DedupReuseParameters{
		OwnerID:         f.userA.ID,
		ExistingFile:    existingFile,
		StoragePolicyID: f.policyA.ID,
		Size:            int64(len(verifiedPayload)),
		ContentSHA256:   verifiedSHA,
	})
	require.NoError(t, err)
	require.True(t, upRes.Matched)
	require.Equal(t, srcEntity.ID, upRes.File.PrimaryEntity)
	capDiff, err := fcUp.CapEntitiesKeeping(txCtxUp, upRes.File, f.userA, 1, types.EntityTypeVersion, upRes.Entity.ID)
	require.NoError(t, err)
	require.Equal(t, -int64(len(existingPayload)), capDiff[f.userA.ID])
	require.NoError(t, Commit(txUp))

	reloadedUpdated, err := f.client.File.Query().Where(file.ID(existingFile.ID)).WithEntities().Only(ctx)
	require.NoError(t, err)
	require.Equal(t, srcEntity.ID, reloadedUpdated.PrimaryEntity)
	require.Len(t, reloadedUpdated.Edges.Entities, 1)
	require.Equal(t, srcEntity.ID, reloadedUpdated.Edges.Entities[0].ID)

	reloadedOld, err := f.client.Entity.Get(ctx, oldEntity.ID)
	require.NoError(t, err)
	require.Equal(t, 0, reloadedOld.ReferenceCount)

	// Re-uploading the exact same entity again onto existingFile is idempotent (no duplicate join row, ref stays 3).
	fcSame, txSame, txCtxSame, err := WithTx(ctx, f.files)
	require.NoError(t, err)
	sameRes, err := fcSame.ReuseEntityByContentSHA256(txCtxSame, &DedupReuseParameters{
		OwnerID:         f.userA.ID,
		ExistingFile:    reloadedUpdated,
		StoragePolicyID: f.policyA.ID,
		Size:            int64(len(verifiedPayload)),
		ContentSHA256:   verifiedSHA,
	})
	require.NoError(t, err)
	require.True(t, sameRes.Matched)
	require.Empty(t, sameRes.StorageDiff)
	require.NoError(t, Commit(txSame))

	finalSrc, err := f.client.Entity.Get(ctx, srcEntity.ID)
	require.NoError(t, err)
	require.Equal(t, 3, finalSrc.ReferenceCount)
}

func TestListDuplicateFilesIsolationAndTrashExclusion(t *testing.T) {
	f := newDedupTestFixture(t)
	ctx := context.Background()

	docsFolder, err := f.client.File.Create().
		SetName("docs").
		SetType(int(types.FileTypeFolder)).
		SetOwner(f.userA).
		SetParent(f.rootA).
		Save(ctx)
	require.NoError(t, err)

	trashedFolder, err := f.client.File.Create().
		SetName(uuid.Must(uuid.NewV4()).String()).
		SetType(int(types.FileTypeFolder)).
		SetOwner(f.userA).
		Save(ctx)
	require.NoError(t, err)

	payloadShared := make([]byte, 1024)
	for i := range payloadShared {
		payloadShared[i] = byte(i%251 + 1)
	}
	payloadDistinct := []byte("two-distinct-entities-same-content")
	payloadUnique := []byte("completely-unique-file")

	// Group 1 (shared entity via dedup, size 1024 -> Reclaimable 1024, DistinctEntities 1)
	_, sharedEntity := f.seedCompletedFile(t, docsFolder, f.policyA.ID, "report.pdf", payloadShared, true)
	fc, tx, txCtx, err := WithTx(ctx, f.files)
	require.NoError(t, err)
	_, err = fc.ReuseEntityByContentSHA256(txCtx, &DedupReuseParameters{
		OwnerID:         f.userA.ID,
		Parent:          f.rootA,
		FileName:        "report-copy.pdf",
		StoragePolicyID: f.policyA.ID,
		Size:            int64(len(payloadShared)),
		ContentSHA256:   testSHA256Hex(payloadShared),
	})
	require.NoError(t, err)
	require.NoError(t, Commit(tx))

	// Trashed copy with same content must NOT appear in duplicate group.
	f.seedCompletedFile(t, trashedFolder, f.policyA.ID, "trashed-copy.pdf", payloadShared, true)

	// Group 2 (two separate entities with identical SHA-256, size 34 -> DistinctEntities 2)
	f.seedCompletedFile(t, f.rootA, f.policyA.ID, "dup-1.txt", payloadDistinct, true)
	f.seedCompletedFile(t, docsFolder, f.policyA.ID, "dup-2.txt", payloadDistinct, true)

	// Unique file & unverified duplicate files must NOT appear.
	f.seedCompletedFile(t, f.rootA, f.policyA.ID, "unique.txt", payloadUnique, true)
	f.seedCompletedFile(t, f.rootA, f.policyA.ID, "unverified-a.txt", []byte("unverified"), false)
	f.seedCompletedFile(t, f.rootA, f.policyA.ID, "unverified-b.txt", []byte("unverified"), false)

	// User B duplicates must stay isolated from User A.
	f.seedCompletedFile(t, f.rootB, f.policyA.ID, "b1.bin", payloadDistinct, true)
	f.seedCompletedFile(t, f.rootB, f.policyA.ID, "b2.bin", payloadDistinct, true)

	resA, err := f.files.ListDuplicateFiles(ctx, f.userA.ID, &ListDuplicateFilesParameters{Page: 0, PageSize: 20})
	require.NoError(t, err)
	require.Equal(t, 2, resA.TotalGroups)
	require.Equal(t, 4, resA.TotalDuplicateFiles)
	require.Equal(t, int64(len(payloadShared)+len(payloadDistinct)), resA.TotalReclaimableBytes)
	require.Len(t, resA.Groups, 2)

	// Sorted by ReclaimableBytes DESC -> Group 1 first.
	g1 := resA.Groups[0]
	require.Equal(t, testSHA256Hex(payloadShared), g1.ContentSHA256)
	require.Equal(t, 2, g1.FileCount)
	require.Equal(t, 1, g1.DistinctEntities)
	require.Equal(t, int64(1024), g1.ReclaimableBytes)
	pathsG1 := []string{g1.Files[0].Path, g1.Files[1].Path}
	require.ElementsMatch(t, []string{"/docs/report.pdf", "/report-copy.pdf"}, pathsG1)
	require.Equal(t, sharedEntity.ID, g1.Files[0].PrimaryEntity.ID)

	g2 := resA.Groups[1]
	require.Equal(t, testSHA256Hex(payloadDistinct), g2.ContentSHA256)
	require.Equal(t, 2, g2.FileCount)
	require.Equal(t, 2, g2.DistinctEntities)
	require.Equal(t, int64(len(payloadDistinct)), g2.ReclaimableBytes)

	// Verify pagination & MinSize filter.
	paged, err := f.files.ListDuplicateFiles(ctx, f.userA.ID, &ListDuplicateFilesParameters{Page: 1, PageSize: 1})
	require.NoError(t, err)
	require.Equal(t, 2, paged.TotalGroups)
	require.Len(t, paged.Groups, 1)
	require.Equal(t, testSHA256Hex(payloadDistinct), paged.Groups[0].ContentSHA256)

	filtered, err := f.files.ListDuplicateFiles(ctx, f.userA.ID, &ListDuplicateFilesParameters{MinSize: 100})
	require.NoError(t, err)
	require.Equal(t, 1, filtered.TotalGroups)
	require.Equal(t, testSHA256Hex(payloadShared), filtered.Groups[0].ContentSHA256)

	// Verify User B sees only User B duplicates.
	resB, err := f.files.ListDuplicateFiles(ctx, f.userB.ID, nil)
	require.NoError(t, err)
	require.Equal(t, 1, resB.TotalGroups)
	require.Equal(t, 2, resB.TotalDuplicateFiles)
	require.ElementsMatch(t, []string{"/b1.bin", "/b2.bin"}, []string{resB.Groups[0].Files[0].Path, resB.Groups[0].Files[1].Path})

	// Unused entity check for reference verification.
	_, err = f.client.Entity.Get(ctx, sharedEntity.ID)
	require.NoError(t, err)
	_ = time.Now()
}
