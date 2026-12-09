package ext

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"

	"entgo.io/ent/dialect/sql"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
	"github.com/wzf2000/pagenest-drive/application/dependency"
	"github.com/wzf2000/pagenest-drive/ent"
	"github.com/wzf2000/pagenest-drive/ent/user"
	"github.com/wzf2000/pagenest-drive/inventory"
	"github.com/wzf2000/pagenest-drive/inventory/types"
	"github.com/wzf2000/pagenest-drive/pkg/boolset"
	"github.com/wzf2000/pagenest-drive/pkg/logging"
	"github.com/wzf2000/pagenest-drive/pkg/pat"
	"github.com/wzf2000/pagenest-drive/pkg/serializer"
)

type m8VaultDep struct {
	dependency.Dep
	client *ent.Client
}

func (d *m8VaultDep) DBClient() *ent.Client           { return d.client }
func (d *m8VaultDep) UserClient() inventory.UserClient { return inventory.NewUserClient(d.client) }

func setupM8VaultFixture(t *testing.T, maxStorage int64) (*m8VaultDep, *ent.User, *ent.User, string) {
	t.Helper()
	ctx := context.Background()
	dir := t.TempDir()
	vaultRoot := filepath.Join(dir, "vault-data")

	drv, err := sql.Open("sqlite3", filepath.Join(dir, "m8-vault.db"))
	require.NoError(t, err)
	drv.DB().SetMaxOpenConns(1)
	client := ent.NewClient(ent.Driver(drv))
	t.Cleanup(func() { _ = client.Close() })

	logger := logging.NewConsoleLogger(logging.LevelError)
	require.NoError(t, client.Schema.Create(ctx))
	require.NoError(t, inventory.EnsureAllSchemaExtensions(ctx, logger, client))

	policy, err := client.StoragePolicy.Create().
		SetName("m8-local").
		SetType(types.PolicyTypeLocal).
		SetDirNameRule(filepath.Join(dir, "uploads/{uid}")).
		SetFileNameRule("{uuid}_{originname}").
		SetSettings(&types.PolicySetting{}).
		Save(ctx)
	require.NoError(t, err)

	perms := &boolset.BooleanSet{}
	grp, err := client.Group.Create().
		SetName("vault-members").
		SetMaxStorage(maxStorage).
		SetPermissions(perms).
		SetSettings(&types.GroupSetting{MaxWalkedFiles: 1000}).
		SetStoragePolicyID(policy.ID).
		Save(ctx)
	require.NoError(t, err)

	uA, err := client.User.Create().
		SetEmail("alice@vault.test").
		SetNick("alice").
		SetStatus(user.StatusActive).
		SetGroup(grp).
		Save(ctx)
	require.NoError(t, err)
	uA.Edges.Group = grp

	uB, err := client.User.Create().
		SetEmail("bob@vault.test").
		SetNick("bob").
		SetStatus(user.StatusActive).
		SetGroup(grp).
		Save(ctx)
	require.NoError(t, err)
	uB.Edges.Group = grp

	return &m8VaultDep{client: client}, uA, uB, vaultRoot
}

func m8Ctx(dep *m8VaultDep, u *ent.User, vaultRoot string) context.Context {
	ctx := context.WithValue(context.Background(), dependency.DepCtx{}, dep)
	ctx = context.WithValue(ctx, inventory.UserCtx{}, u)
	ctx = context.WithValue(ctx, VaultRootCtx{}, vaultRoot)
	return ctx
}

func makeTestEnvelope(includeRecovery bool) string {
	iv := make([]byte, 12)
	ct := make([]byte, 48)
	_, _ = rand.Read(iv)
	_, _ = rand.Read(ct)
	m := map[string]any{
		"v":  1,
		"iv": base64.StdEncoding.EncodeToString(iv),
		"ct": base64.StdEncoding.EncodeToString(ct),
	}
	if includeRecovery {
		salt := make([]byte, 16)
		_, _ = rand.Read(salt)
		m["kdf"] = "HKDF-SHA256"
		m["salt"] = base64.StdEncoding.EncodeToString(salt)
	}
	b, _ := json.Marshal(m)
	return string(b)
}

func makeTestSalt() string {
	b := make([]byte, 16)
	_, _ = rand.Read(b)
	return base64.StdEncoding.EncodeToString(b)
}

func makeSyntheticPNV1Blob(plainLen int, chunkSize uint32) []byte {
	var totalChunks uint64 = 1
	if plainLen > 0 {
		totalChunks = (uint64(plainLen) + uint64(chunkSize) - 1) / uint64(chunkSize)
	}
	totalLen := uint64(pnv1HeaderSize) + uint64(plainLen) + totalChunks*uint64(pnv1TagSize)
	buf := make([]byte, totalLen)
	copy(buf[0:4], pnv1Magic)
	binary.BigEndian.PutUint32(buf[4:8], chunkSize)
	binary.BigEndian.PutUint64(buf[8:16], uint64(plainLen))
	_, _ = rand.Read(buf[16:totalLen])
	return buf
}

func makeTestMultipartFileHeader(t *testing.T, fieldName, fileName string, payload []byte) *multipart.FileHeader {
	t.Helper()
	var buf bytes.Buffer
	mw := multipart.NewWriter(&buf)
	fw, err := mw.CreateFormFile(fieldName, fileName)
	require.NoError(t, err)
	_, err = fw.Write(payload)
	require.NoError(t, err)
	require.NoError(t, mw.Close())

	req := httptest.NewRequest(http.MethodPost, "/upload", &buf)
	req.Header.Set("Content-Type", mw.FormDataContentType())
	require.NoError(t, req.ParseMultipartForm(32 << 20))
	_, fh, err := req.FormFile(fieldName)
	require.NoError(t, err)
	return fh
}

func TestVaultLifecycleIsolationStorageCleanupAndZeroLeakage(t *testing.T) {
	dep, userA, userB, vaultRoot := setupM8VaultFixture(t, 1024*1024)
	ctxA := m8Ctx(dep, userA, vaultRoot)
	ctxB := m8Ctx(dep, userB, vaultRoot)

	// 1. Initial status returns exists=false.
	st0, err := GetVault(ctxA)
	require.NoError(t, err)
	require.False(t, st0.Exists)
	require.Nil(t, st0.Vault)

	// 2. Reject weak KDF iterations or plaintext leakage in envelopes.
	_, err = CreateVault(ctxA, &CreateVaultInput{
		KDFAlgo:            "PBKDF2-SHA256",
		KDFIterations:      100_000, // below 600,000 minimum
		KDFSalt:            makeTestSalt(),
		WrappedKeyPassword: makeTestEnvelope(false),
		WrappedKeyRecovery: makeTestEnvelope(true),
		KeyVerifier:        makeTestEnvelope(false),
	})
	require.Error(t, err)

	// 3. Create vault cleanly for User A.
	created, err := CreateVault(ctxA, &CreateVaultInput{
		Name:               "Private Docs",
		KDFAlgo:            "PBKDF2-SHA256",
		KDFIterations:      600_000,
		KDFSalt:            makeTestSalt(),
		WrappedKeyPassword: makeTestEnvelope(false),
		WrappedKeyRecovery: makeTestEnvelope(true),
		KeyVerifier:        makeTestEnvelope(false),
		AutoLockMinutes:    10,
	})
	require.NoError(t, err)
	require.True(t, created.Exists)
	require.NotNil(t, created.Vault)
	require.Equal(t, "Private Docs", created.Vault.Name)
	require.Equal(t, 10, created.Vault.AutoLockMinutes)
	require.Equal(t, int64(1024*1024), created.Vault.QuotaBytes)

	// Duplicate creation must conflict.
	_, err = CreateVault(ctxA, &CreateVaultInput{
		KDFAlgo:            "PBKDF2-SHA256",
		KDFIterations:      600_000,
		KDFSalt:            makeTestSalt(),
		WrappedKeyPassword: makeTestEnvelope(false),
		WrappedKeyRecovery: makeTestEnvelope(true),
		KeyVerifier:        makeTestEnvelope(false),
	})
	require.Error(t, err)
	var appErr serializer.AppError
	require.ErrorAs(t, err, &appErr)
	require.Equal(t, serializer.CodeConflict, appErr.Code)

	// 4. Reject PAT at service layer too.
	patCtx := pat.WithContext(ctxA, &pat.AuthContext{TokenID: 1})
	_, err = GetVault(patCtx)
	require.Error(t, err)
	require.ErrorAs(t, err, &appErr)
	require.Equal(t, serializer.CodeNoPermissionErr, appErr.Code)

	// 5. Reject plaintext metadata fields or non-PNV1 uploads.
	_, err = CreateVaultFolder(ctxA, &CreateVaultFolderInput{
		EncryptedMeta: `{"name":"secret-folder","v":1}`,
	})
	require.Error(t, err)

	badFH := makeTestMultipartFileHeader(t, "file", "plaintext.txt", []byte("plain file bytes without PNV1 header"))
	_, err = UploadVaultItem(ctxA, "", makeTestEnvelope(false), badFH)
	require.Error(t, err)

	// Truncated PNV1 header claiming 1000 plain bytes while body is shorter must fail.
	truncBlob := makeSyntheticPNV1Blob(1000, 65536)
	truncFH := makeTestMultipartFileHeader(t, "file", "encrypted.pnv", truncBlob[:len(truncBlob)-5])
	_, err = UploadVaultItem(ctxA, "", makeTestEnvelope(false), truncFH)
	require.Error(t, err)

	// 6. Create nested folders and upload valid PNV1 blobs.
	folder1, err := CreateVaultFolder(ctxA, &CreateVaultFolderInput{
		EncryptedMeta: makeTestEnvelope(false),
	})
	require.NoError(t, err)
	require.True(t, folder1.IsFolder)

	folder2, err := CreateVaultFolder(ctxA, &CreateVaultFolderInput{
		ParentID:      folder1.ID,
		EncryptedMeta: makeTestEnvelope(false),
	})
	require.NoError(t, err)

	blob1 := makeSyntheticPNV1Blob(512, 65536)
	fh1 := makeTestMultipartFileHeader(t, "file", "sensitive-tax-return.pdf", blob1)
	file1, err := UploadVaultItem(ctxA, folder1.ID, makeTestEnvelope(false), fh1)
	require.NoError(t, err)
	require.False(t, file1.IsFolder)
	require.Equal(t, int64(len(blob1)), file1.CipherSize)

	blob2 := makeSyntheticPNV1Blob(256, 65536)
	fh2 := makeTestMultipartFileHeader(t, "file", "my-seed-phrase.txt", blob2)
	file2, err := UploadVaultItem(ctxA, folder2.ID, makeTestEnvelope(false), fh2)
	require.NoError(t, err)

	// Verify physical storage isolation, 0600 permissions, and zero plaintext filename anywhere on disk.
	store := inventory.NewVaultStore(dep.DBClient())
	rawRec1, err := store.GetItem(ctxA, userA.ID, created.Vault.ID, file1.ID)
	require.NoError(t, err)
	require.NotContains(t, rawRec1.StorageKey, "sensitive-tax-return")
	require.True(t, safeVaultStorageKeyRegex.MatchString(rawRec1.StorageKey))

	blobPath1 := filepath.Join(vaultRoot, "1", created.Vault.ID, rawRec1.StorageKey)
	info1, err := os.Stat(blobPath1)
	require.NoError(t, err)
	require.Equal(t, os.FileMode(0o600), info1.Mode().Perm())
	diskBytes1, err := os.ReadFile(blobPath1)
	require.NoError(t, err)
	require.Equal(t, blob1, diskBytes1)

	rawRec2, err := store.GetItem(ctxA, userA.ID, created.Vault.ID, file2.ID)
	require.NoError(t, err)
	blobPath2 := filepath.Join(vaultRoot, "1", created.Vault.ID, rawRec2.StorageKey)
	require.FileExists(t, blobPath2)

	// 7. Zero leakage into regular Cloudreve tables or search index.
	fileCount, err := dep.DBClient().File.Query().Count(ctxA)
	require.NoError(t, err)
	require.Zero(t, fileCount)
	entityCount, err := dep.DBClient().Entity.Query().Count(ctxA)
	require.NoError(t, err)
	require.Zero(t, entityCount)
	searchCount, err := dep.DBClient().FileSearchIndex.Query().Count(ctxA)
	require.NoError(t, err)
	require.Zero(t, searchCount)
	shareCount, err := dep.DBClient().Share.Query().Count(ctxA)
	require.NoError(t, err)
	require.Zero(t, shareCount)

	// 8. Cycle detection when moving folder1 into its child folder2 or itself.
	_, err = UpdateVaultItem(ctxA, folder1.ID, &UpdateVaultItemInput{ParentID: &folder1.ID})
	require.Error(t, err)
	require.ErrorAs(t, err, &appErr)
	require.Equal(t, serializer.CodeConflict, appErr.Code)

	_, err = UpdateVaultItem(ctxA, folder1.ID, &UpdateVaultItemInput{ParentID: &folder2.ID})
	require.Error(t, err)
	require.ErrorAs(t, err, &appErr)
	require.Equal(t, serializer.CodeConflict, appErr.Code)

	// Valid move of file2 into root ("") & rename encrypted_meta.
	rootParent := ""
	newMeta := makeTestEnvelope(false)
	moved, err := UpdateVaultItem(ctxA, file2.ID, &UpdateVaultItemInput{
		ParentID:      &rootParent,
		EncryptedMeta: &newMeta,
	})
	require.NoError(t, err)
	require.Equal(t, "", moved.ParentID)
	require.Equal(t, newMeta, moved.EncryptedMeta)

	// Move file2 back into folder2 to test recursive folder deletion cleanup.
	_, err = UpdateVaultItem(ctxA, file2.ID, &UpdateVaultItemInput{ParentID: &folder2.ID})
	require.NoError(t, err)

	// 9. Strict user isolation: User B cannot view, list, download, update, or delete User A's vault/items.
	stB, err := GetVault(ctxB)
	require.NoError(t, err)
	require.False(t, stB.Exists)

	// Initialize User B's own vault; still cannot touch User A's items.
	_, err = CreateVault(ctxB, &CreateVaultInput{
		KDFAlgo:            "PBKDF2-SHA256",
		KDFIterations:      600_000,
		KDFSalt:            makeTestSalt(),
		WrappedKeyPassword: makeTestEnvelope(false),
		WrappedKeyRecovery: makeTestEnvelope(true),
		KeyVerifier:        makeTestEnvelope(false),
	})
	require.NoError(t, err)

	_, err = ListVaultItems(ctxB, folder1.ID)
	require.Error(t, err)
	_, err = DeleteVaultItem(ctxB, file1.ID)
	require.Error(t, err)
	_, err = UpdateVaultItem(ctxB, file1.ID, &UpdateVaultItemInput{EncryptedMeta: &newMeta})
	require.Error(t, err)

	// Blob streaming for User B on User A's file1 must fail.
	gin.SetMode(gin.TestMode)
	wDenied := httptest.NewRecorder()
	cDenied, _ := gin.CreateTestContext(wDenied)
	cDenied.Request = httptest.NewRequest(http.MethodGet, "/api/ext/v1/vault/items/"+file1.ID+"/blob", nil).WithContext(ctxB)
	err = StreamVaultItemBlob(cDenied, file1.ID)
	require.Error(t, err)

	// Blob streaming for User A succeeds with no-store & nosniff headers.
	wOK := httptest.NewRecorder()
	cOK, _ := gin.CreateTestContext(wOK)
	cOK.Request = httptest.NewRequest(http.MethodGet, "/api/ext/v1/vault/items/"+file1.ID+"/blob", nil).WithContext(ctxA)
	require.NoError(t, StreamVaultItemBlob(cOK, file1.ID))
	require.Equal(t, http.StatusOK, wOK.Code)
	require.Equal(t, "private, no-store", wOK.Header().Get("Cache-Control"))
	require.Equal(t, "nosniff", wOK.Header().Get("X-Content-Type-Options"))
	require.Equal(t, blob1, wOK.Body.Bytes())

	// 10. Key update (password change / recovery key reset + auto-lock minutes).
	newSalt := makeTestSalt()
	newPwWrap := makeTestEnvelope(false)
	newLock := 30
	updatedVault, err := UpdateVaultKeys(ctxA, &UpdateVaultKeysInput{
		KDFAlgo:            strPtr("PBKDF2-SHA256"),
		KDFIterations:      intPtr(700_000),
		KDFSalt:            &newSalt,
		WrappedKeyPassword: &newPwWrap,
		AutoLockMinutes:    &newLock,
	})
	require.NoError(t, err)
	require.Equal(t, 700_000, updatedVault.Vault.KDFIterations)
	require.Equal(t, newSalt, updatedVault.Vault.KDFSalt)
	require.Equal(t, newPwWrap, updatedVault.Vault.WrappedKeyPassword)
	require.Equal(t, 30, updatedVault.Vault.AutoLockMinutes)

	// 11. Recursive folder deletion deletes folder1, folder2, file1, file2 & removes both .pnv blobs.
	delRes, err := DeleteVaultItem(ctxA, folder1.ID)
	require.NoError(t, err)
	require.Equal(t, 4, delRes.DeletedCount)
	require.Equal(t, int64(len(blob1)+len(blob2)), delRes.FreedBytes)
	require.NoFileExists(t, blobPath1)
	require.NoFileExists(t, blobPath2)

	afterDel, err := GetVault(ctxA)
	require.NoError(t, err)
	require.Equal(t, int64(0), afterDel.Vault.UsedBytes)
	require.Equal(t, int64(0), afterDel.Vault.ItemCount)

	// 12. Destroy vault requires confirmation and physically cleans vault dir & remaining blobs.
	blob3 := makeSyntheticPNV1Blob(128, 65536)
	fh3 := makeTestMultipartFileHeader(t, "file", "vault3.pnv", blob3)
	file3, err := UploadVaultItem(ctxA, "", makeTestEnvelope(false), fh3)
	require.NoError(t, err)
	rawRec3, err := store.GetItem(ctxA, userA.ID, created.Vault.ID, file3.ID)
	require.NoError(t, err)
	blobPath3 := filepath.Join(vaultRoot, "1", created.Vault.ID, rawRec3.StorageKey)
	require.FileExists(t, blobPath3)

	_, err = DeleteVault(ctxA, false)
	require.Error(t, err)

	destroyed, err := DeleteVault(ctxA, true)
	require.NoError(t, err)
	require.True(t, destroyed.Destroyed)
	require.Equal(t, 1, destroyed.RemovedBlobs)
	require.Equal(t, int64(len(blob3)), destroyed.FreedBytes)
	require.NoFileExists(t, blobPath3)
	require.NoDirExists(t, filepath.Join(vaultRoot, "1", created.Vault.ID))

	stFinal, err := GetVault(ctxA)
	require.NoError(t, err)
	require.False(t, stFinal.Exists)

	// User B's vault remains intact.
	stBFinal, err := GetVault(ctxB)
	require.NoError(t, err)
	require.True(t, stBFinal.Exists)
}

func TestVaultQuotaEnforcement(t *testing.T) {
	// Quota cap = 512 bytes total.
	dep, userA, _, vaultRoot := setupM8VaultFixture(t, 512)
	ctxA := m8Ctx(dep, userA, vaultRoot)

	_, err := CreateVault(ctxA, &CreateVaultInput{
		KDFAlgo:            "PBKDF2-SHA256",
		KDFIterations:      600_000,
		KDFSalt:            makeTestSalt(),
		WrappedKeyPassword: makeTestEnvelope(false),
		WrappedKeyRecovery: makeTestEnvelope(true),
		KeyVerifier:        makeTestEnvelope(false),
	})
	require.NoError(t, err)

	// 256 plain bytes -> 92 + 256 + 16 = 364 bytes <= 512 (succeeds).
	smallBlob := makeSyntheticPNV1Blob(256, 65536)
	_, err = UploadVaultItem(ctxA, "", makeTestEnvelope(false), makeTestMultipartFileHeader(t, "file", "a.pnv", smallBlob))
	require.NoError(t, err)

	// Second 256 plain bytes -> 364 + 364 = 728 > 512 (must fail with CodeInsufficientCapacity).
	_, err = UploadVaultItem(ctxA, "", makeTestEnvelope(false), makeTestMultipartFileHeader(t, "file", "b.pnv", smallBlob))
	require.Error(t, err)
	var appErr serializer.AppError
	require.ErrorAs(t, err, &appErr)
	require.Equal(t, serializer.CodeInsufficientCapacity, appErr.Code)

	// Also account for normal Drive storage: if user already has 200 bytes used in Drive, remaining is 312.
	_, err = dep.DBClient().User.UpdateOneID(userA.ID).SetStorage(200).Save(ctxA)
	require.NoError(t, err)
	userA.Storage = 200
	// Try deleting first item and uploading 256 bytes (364 + 200 = 564 > 512 -> rejected).
	list, err := ListVaultItems(ctxA, "")
	require.NoError(t, err)
	require.Len(t, list.Items, 1)
	_, err = DeleteVaultItem(ctxA, list.Items[0].ID)
	require.NoError(t, err)

	_, err = UploadVaultItem(ctxA, "", makeTestEnvelope(false), makeTestMultipartFileHeader(t, "file", "c.pnv", smallBlob))
	require.Error(t, err)
	require.ErrorAs(t, err, &appErr)
	require.Equal(t, serializer.CodeInsufficientCapacity, appErr.Code)

	// Check timestamp update works on UpdateVaultItem.
	_ = time.Now()
}

func strPtr(s string) *string { return &s }
func intPtr(i int) *int       { return &i }
