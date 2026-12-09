package manager

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"io"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/wzf2000/pagenest-drive/application/dependency"
	"github.com/wzf2000/pagenest-drive/ent"
	"github.com/wzf2000/pagenest-drive/ent/user"
	"github.com/wzf2000/pagenest-drive/inventory"
	"github.com/wzf2000/pagenest-drive/inventory/types"
	"github.com/wzf2000/pagenest-drive/pkg/boolset"
	"github.com/wzf2000/pagenest-drive/pkg/cache"
	"github.com/wzf2000/pagenest-drive/pkg/filemanager/fs"
	"github.com/wzf2000/pagenest-drive/pkg/filemanager/lock"
	"github.com/wzf2000/pagenest-drive/pkg/hashid"
	"github.com/wzf2000/pagenest-drive/pkg/logging"
	"github.com/wzf2000/pagenest-drive/pkg/mediameta"
	"github.com/wzf2000/pagenest-drive/pkg/serializer"
	"github.com/wzf2000/pagenest-drive/pkg/setting"
	"github.com/gofrs/uuid"
	"github.com/stretchr/testify/require"
)

type managerDedupSettings struct{ setting.Provider }

func (managerDedupSettings) DBFS(context.Context) *setting.DBFS {
	return &setting.DBFS{MaxPageSize: 1000}
}

func (managerDedupSettings) UploadSessionTTL(context.Context) time.Duration {
	return time.Hour
}

type noopMediaMetaExtractor struct{ mediameta.Extractor }

func (noopMediaMetaExtractor) Exts() []string { return nil }

type managerDedupDep struct {
	*davRecoveryDep
}

func (d *managerDedupDep) SettingProvider() setting.Provider { return managerDedupSettings{} }
func (d *managerDedupDep) MediaMetaExtractor(context.Context) mediameta.Extractor {
	return noopMediaMetaExtractor{}
}
func (d *managerDedupDep) ForkWithLogger(ctx context.Context, _ logging.Logger) context.Context {
	return context.WithValue(ctx, dependency.DepCtx{}, d)
}

func TestManagerRealLocalUploadHashDedupAndListDuplicates(t *testing.T) {
	ctx := context.Background()
	rawTempDir := t.TempDir()
	tempDir, err := filepath.EvalSymlinks(rawTempDir)
	require.NoError(t, err)
	uploadDirA := filepath.Join(tempDir, "storage_a")
	uploadDirB := filepath.Join(tempDir, "storage_b")
	require.NoError(t, os.MkdirAll(uploadDirA, 0o755))
	require.NoError(t, os.MkdirAll(uploadDirB, 0o755))

	dbPath := filepath.Join(tempDir, "manager-dedup.db")
	client := davOpenRecoveryDB(t, dbPath)
	require.NoError(t, client.Schema.Create(ctx))

	policyA, err := client.StoragePolicy.Create().
		SetName("local-a").
		SetType(types.PolicyTypeLocal).
		SetDirNameRule(filepath.ToSlash(uploadDirA)).
		SetFileNameRule("{uuid}_{originname}").
		SetSettings(&types.PolicySetting{}).
		Save(ctx)
	require.NoError(t, err)

	policyB, err := client.StoragePolicy.Create().
		SetName("local-b").
		SetType(types.PolicyTypeLocal).
		SetDirNameRule(filepath.ToSlash(uploadDirB)).
		SetFileNameRule("{uuid}_{originname}").
		SetSettings(&types.PolicySetting{}).
		Save(ctx)
	require.NoError(t, err)

	group, err := client.Group.Create().
		SetName("group-dedup").
		SetMaxStorage(10 * 1024 * 1024).
		SetPermissions(&boolset.BooleanSet{}).
		SetSettings(&types.GroupSetting{MaxWalkedFiles: 1000}).
		SetStoragePolicyID(policyA.ID).
		Save(ctx)
	require.NoError(t, err)

	owner, err := client.User.Create().
		SetEmail("mgr-dedup@example.test").
		SetNick("mgr-owner").
		SetStatus(user.StatusActive).
		SetGroup(group).
		Save(ctx)
	require.NoError(t, err)
	owner.Edges.Group = group

	_, err = client.File.Create().
		SetName("").
		SetType(int(types.FileTypeFolder)).
		SetOwner(owner).
		Save(ctx)
	require.NoError(t, err)

	otherGroup, err := client.Group.Create().
		SetName("group-policy-b").
		SetMaxStorage(10 * 1024 * 1024).
		SetPermissions(&boolset.BooleanSet{}).
		SetSettings(&types.GroupSetting{MaxWalkedFiles: 1000}).
		SetStoragePolicyID(policyB.ID).
		Save(ctx)
	require.NoError(t, err)

	otherOwner, err := client.User.Create().
		SetEmail("mgr-other@example.test").
		SetNick("other-owner").
		SetStatus(user.StatusActive).
		SetGroup(otherGroup).
		Save(ctx)
	require.NoError(t, err)
	otherOwner.Edges.Group = otherGroup

	_, err = client.File.Create().
		SetName("").
		SetType(int(types.FileTypeFolder)).
		SetOwner(otherOwner).
		Save(ctx)
	require.NoError(t, err)

	hasher, err := hashid.New("unit-manager-dedup-salt")
	require.NoError(t, err)
	logger := logging.NewConsoleLogger(logging.LevelError)
	kv := cache.NewMemoStore("", logger)
	dep := &managerDedupDep{
		davRecoveryDep: &davRecoveryDep{
			client: client,
			hasher: hasher,
			logger: logger,
			policy: policyA,
			kv:     kv,
			locks:  lock.NewMemLS(hasher, logger),
			q:      &davRecycleTestQueue{},
		},
	}

	reqCtx := context.WithValue(ctx, dependency.DepCtx{}, dep)
	reqCtx = context.WithValue(reqCtx, logging.LoggerCtx{}, logger)

	m := NewFileManager(dep, owner)
	defer m.Recycle()

	payload := []byte("real-local-persisted-file-payload-for-sha256-and-zero-copy-dedup")
	sum := sha256.Sum256(payload)
	expectedDigest := hex.EncodeToString(sum[:])

	// 1. Real single-shot Update writes physical file on disk and records verified content_sha256.
	srcURI, err := fs.NewUriFromString("cloudreve://my/original.txt")
	require.NoError(t, err)
	uploadedFile, err := m.Update(reqCtx, &fs.UploadRequest{
		File: io.NopCloser(bytes.NewReader(payload)),
		Mode: fs.ModeOverwrite,
		Props: &fs.UploadProps{
			Uri:  srcURI,
			Size: int64(len(payload)),
		},
	})
	require.NoError(t, err)
	require.Equal(t, expectedDigest, uploadedFile.PrimaryEntity().Model().ContentSha256)

	filesBeforeDedup, err := os.ReadDir(uploadDirA)
	require.NoError(t, err)
	require.Len(t, filesBeforeDedup, 1)

	// 2. CreateUploadSession with matching ContentSHA256 & Size triggers zero-copy instant upload on policyA.
	dupURI, err := fs.NewUriFromString("cloudreve://my/instant-dup.txt")
	require.NoError(t, err)
	cred, err := m.CreateUploadSession(reqCtx, &fs.UploadRequest{
		Props: &fs.UploadProps{
			Uri:             dupURI,
			Size:            int64(len(payload)),
			ContentSHA256:   expectedDigest,
			UploadSessionID: uuid.Must(uuid.NewV4()).String(),
			ExpireAt:        time.Now().Add(time.Hour),
		},
	})
	require.NoError(t, err)
	require.True(t, cred.InstantUpload)
	require.Equal(t, uploadedFile.PrimaryEntityID(), cred.EntityID)

	// No extra physical file created in storage_a.
	filesAfterDedup, err := os.ReadDir(uploadDirA)
	require.NoError(t, err)
	require.Len(t, filesAfterDedup, 1)

	// Physical bytes match and shared entity still points to the single file on disk.
	reusedEntity, err := client.Entity.Get(ctx, cred.EntityID)
	require.NoError(t, err)
	require.Equal(t, 2, reusedEntity.ReferenceCount)
	diskBytes, err := os.ReadFile(reusedEntity.Source)
	require.NoError(t, err)
	require.Equal(t, payload, diskBytes)

	// 3. Size mismatch MUST fall back to normal upload session (InstantUpload == false).
	wrongSizeURI, err := fs.NewUriFromString("cloudreve://my/size-mismatch.txt")
	require.NoError(t, err)
	wrongSizeCred, err := m.CreateUploadSession(reqCtx, &fs.UploadRequest{
		Props: &fs.UploadProps{
			Uri:           wrongSizeURI,
			Size:          int64(len(payload)) + 1,
			ContentSHA256: expectedDigest,
		},
	})
	require.NoError(t, err)
	require.False(t, wrongSizeCred.InstantUpload)
	require.NoError(t, m.CancelUploadSession(reqCtx, wrongSizeURI, wrongSizeCred.SessionID))

	// 4. Cross-policy CreateUploadSession MUST NOT reuse entity from policyA.
	mOther := NewFileManager(dep, otherOwner)
	defer mOther.Recycle()
	otherURI, err := fs.NewUriFromString("cloudreve://my/cross-policy.txt")
	require.NoError(t, err)
	crossCred, err := mOther.CreateUploadSession(reqCtx, &fs.UploadRequest{
		Props: &fs.UploadProps{
			Uri:           otherURI,
			Size:          int64(len(payload)),
			ContentSHA256: expectedDigest,
		},
	})
	require.NoError(t, err)
	require.False(t, crossCred.InstantUpload)
	require.NoError(t, mOther.CancelUploadSession(reqCtx, otherURI, crossCred.SessionID))

	// 5. ListDuplicateFiles returns user's duplicate group accurately.
	dupRes, err := m.ListDuplicateFiles(reqCtx, &inventory.ListDuplicateFilesParameters{})
	require.NoError(t, err)
	require.Equal(t, 1, dupRes.TotalGroups)
	require.Equal(t, 2, dupRes.TotalDuplicateFiles)
	require.Equal(t, int64(len(payload)), dupRes.TotalReclaimableBytes)
	require.Equal(t, expectedDigest, dupRes.Groups[0].ContentSHA256)

	// Anonymous and nil-user managers cannot query duplicates.
	anonMgr := NewFileManager(dep, &ent.User{})
	_, anonErr := anonMgr.ListDuplicateFiles(reqCtx, nil)
	var appErr serializer.AppError
	require.ErrorAs(t, anonErr, &appErr)
	require.Equal(t, serializer.CodeCheckLogin, appErr.ErrCode())

	nilMgr := NewFileManager(dep, nil)
	_, nilErr := nilMgr.ListDuplicateFiles(reqCtx, nil)
	require.ErrorAs(t, nilErr, &appErr)
	require.Equal(t, serializer.CodeCheckLogin, appErr.ErrCode())

	// 6. Permanently deleting instant-uploaded copy decrements reference_count without deleting shared physical file.
	require.NoError(t, m.Delete(reqCtx, []*fs.URI{dupURI}, fs.WithSkipSoftDelete(true)))
	reloadedShared, err := client.Entity.Get(ctx, reusedEntity.ID)
	require.NoError(t, err)
	require.Equal(t, 1, reloadedShared.ReferenceCount)
	_, statErr := os.Stat(filepath.Join(uploadDirA, filesBeforeDedup[0].Name()))
	require.NoError(t, statErr)

	// No duplicate groups remain after deleting the duplicate.
	dupAfterDelete, err := m.ListDuplicateFiles(reqCtx, nil)
	require.NoError(t, err)
	require.Equal(t, 0, dupAfterDelete.TotalGroups)

	// 7. Chunked upload (CreateUploadSession -> Upload -> CompleteUpload) also records verified content_sha256.
	chunkedPayload := []byte("chunk-0-part|chunk-1-part")
	chunkedSum := sha256.Sum256(chunkedPayload)
	chunkedDigest := hex.EncodeToString(chunkedSum[:])
	chunkURI, err := fs.NewUriFromString("cloudreve://my/chunked.txt")
	require.NoError(t, err)
	chunkCred, err := m.CreateUploadSession(reqCtx, &fs.UploadRequest{
		Props: &fs.UploadProps{
			Uri:  chunkURI,
			Size: int64(len(chunkedPayload)),
		},
	})
	require.NoError(t, err)
	require.False(t, chunkCred.InstantUpload)

	sessRaw, ok := kv.Get(UploadSessionCachePrefix + chunkCred.SessionID)
	require.True(t, ok)
	sessVal := sessRaw.(fs.UploadSession)
	require.NoError(t, m.Upload(reqCtx, &fs.UploadRequest{
		File:   io.NopCloser(bytes.NewReader(chunkedPayload[:12])),
		Offset: 0,
		Mode:   fs.ModeOverwrite,
		Props:  sessVal.Props.Copy(),
	}, sessVal.Policy))
	require.NoError(t, m.Upload(reqCtx, &fs.UploadRequest{
		File:   io.NopCloser(bytes.NewReader(chunkedPayload[12:])),
		Offset: 12,
		Mode:   fs.ModeOverwrite,
		Props:  sessVal.Props.Copy(),
	}, sessVal.Policy))
	completedChunked, err := m.CompleteUpload(reqCtx, &sessVal)
	require.NoError(t, err)
	require.Equal(t, chunkedDigest, completedChunked.PrimaryEntity().Model().ContentSha256)

	// 8. ImportPhysical on a real local file records verified content_sha256.
	importBytes := []byte("physical-import-verified-bytes")
	importSum := sha256.Sum256(importBytes)
	importDigest := hex.EncodeToString(importSum[:])
	importFilePath := filepath.Join(uploadDirA, "physical-imported.bin")
	require.NoError(t, os.WriteFile(importFilePath, importBytes, 0o600))
	importStat, err := os.Stat(importFilePath)
	require.NoError(t, err)
	importDstURI, err := fs.NewUriFromString("cloudreve://my/imported")
	require.NoError(t, err)
	_, err = m.Create(reqCtx, importDstURI, types.FileTypeFolder)
	require.NoError(t, err)
	require.NoError(t, m.ImportPhysical(reqCtx, importDstURI, policyA.ID, fs.PhysicalObject{
		Name:         "physical-imported.bin",
		Source:       importFilePath,
		RelativePath: "physical-imported.bin",
		Size:         int64(len(importBytes)),
		LastModify:   importStat.ModTime(),
	}, false))
	importedURI, err := fs.NewUriFromString("cloudreve://my/imported/physical-imported.bin")
	require.NoError(t, err)
	importedFile, err := m.Get(context.WithValue(reqCtx, inventory.LoadFileEntity{}, true), importedURI)
	require.NoError(t, err)
	require.Equal(t, importDigest, importedFile.PrimaryEntity().Model().ContentSha256)
}
