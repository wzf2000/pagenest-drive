package controllers_test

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
	"path/filepath"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
	"github.com/wzf2000/pagenest-drive/inventory"
	"github.com/wzf2000/pagenest-drive/middleware"
	"github.com/wzf2000/pagenest-drive/pkg/logging"
	"github.com/wzf2000/pagenest-drive/routers/controllers"
	"github.com/wzf2000/pagenest-drive/service/ext"
)

func makeHTTPTestEnvelope(includeRecovery bool) string {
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

func makeHTTPTestSalt() string {
	b := make([]byte, 16)
	_, _ = rand.Read(b)
	return base64.StdEncoding.EncodeToString(b)
}

func makeHTTPSyntheticPNV1(plainLen int) []byte {
	const chunkSize uint32 = 65536
	var totalChunks uint64 = 1
	if plainLen > 0 {
		totalChunks = (uint64(plainLen) + uint64(chunkSize) - 1) / uint64(chunkSize)
	}
	totalLen := 92 + uint64(plainLen) + totalChunks*16
	buf := make([]byte, totalLen)
	copy(buf[0:4], "PNV1")
	binary.BigEndian.PutUint32(buf[4:8], chunkSize)
	binary.BigEndian.PutUint64(buf[8:16], uint64(plainLen))
	_, _ = rand.Read(buf[16:totalLen])
	return buf
}

func TestHTTP_VaultEndToEndPATRejectionAndIsolation(t *testing.T) {
	dep, baseRouter, adminUser, memberUser := setupM4BHTTPFixture(t)
	ctx := context.Background()
	require.NoError(t, inventory.EnsureVaultSchemaExtensions(ctx, logging.NewConsoleLogger(logging.LevelError), dep.DBClient()))

	vaultRoot := filepath.Join(t.TempDir(), "vault-http-data")

	// Build a router mirroring router.go's sessionAuth + RejectPATOnPrefixes + vault routes.
	r := gin.New()
	r.ContextWithFallback = true
	r.Use(middleware.InitializeHandling(dep))
	r.Use(func(c *gin.Context) {
		c.Request = c.Request.WithContext(context.WithValue(c.Request.Context(), ext.VaultRootCtx{}, vaultRoot))
		c.Next()
	})

	extSession := r.Group("/api/ext/v1",
		middleware.RejectPATOnPrefixes("/api/ext/v1/admin", "/api/ext/v1/tokens", "/api/ext/v1/vault"),
		middleware.Session(dep),
		middleware.CurrentUser(),
		middleware.LoginRequired(),
	)
	vault := extSession.Group("vault", middleware.RejectPAT())
	{
		vault.GET("", controllers.EXTGetVault)
		vault.POST("", controllers.EXTCreateVault)
		vault.PATCH("keys", controllers.EXTUpdateVaultKeys)
		vault.DELETE("", controllers.EXTDeleteVault)
		vault.GET("items", controllers.EXTListVaultItems)
		vault.POST("folders", controllers.EXTCreateVaultFolder)
		vault.POST("items", controllers.EXTUploadVaultItem)
		vault.GET("items/:id/blob", controllers.EXTDownloadVaultItemBlob)
		vault.PATCH("items/:id", controllers.EXTUpdateVaultItem)
		vault.DELETE("items/:id", controllers.EXTDeleteVaultItem)
	}

	adminJWT, err := dep.TokenAuth().Issue(ctx, adminUser, nil)
	require.NoError(t, err)
	memberJWT, err := dep.TokenAuth().Issue(ctx, memberUser, nil)
	require.NoError(t, err)

	// Mint a PAT via baseRouter's /tokens endpoint to prove PAT is denied on all vault endpoints.
	patW := doBearerJSON(baseRouter, http.MethodPost, "/api/ext/v1/tokens", adminJWT.AccessToken, map[string]any{
		"name":        "Admin Full PAT",
		"scopes":      []string{"files:read", "files:write", "files:delete"},
		"path_prefix": "/",
	})
	require.Equal(t, http.StatusOK, patW.Code)
	var patResp struct {
		Code int                   `json:"code"`
		Data ext.CreatePATResponse `json:"data"`
	}
	require.NoError(t, json.Unmarshal(patW.Body.Bytes(), &patResp))
	adminPAT := patResp.Data.PlainToken

	for _, tc := range []struct {
		method string
		path   string
	}{
		{http.MethodGet, "/api/ext/v1/vault"},
		{http.MethodPost, "/api/ext/v1/vault"},
		{http.MethodPatch, "/api/ext/v1/vault/keys"},
		{http.MethodDelete, "/api/ext/v1/vault?confirm=true"},
		{http.MethodGet, "/api/ext/v1/vault/items"},
		{http.MethodPost, "/api/ext/v1/vault/folders"},
		{http.MethodPost, "/api/ext/v1/vault/items"},
		{http.MethodGet, "/api/ext/v1/vault/items/fake/blob"},
		{http.MethodPatch, "/api/ext/v1/vault/items/fake"},
		{http.MethodDelete, "/api/ext/v1/vault/items/fake"},
	} {
		pw := doBearerJSON(r, tc.method, tc.path, adminPAT, nil)
		require.Equal(t, http.StatusForbidden, pw.Code, "PAT must be rejected on %s %s", tc.method, tc.path)
	}

	// 1. Admin creates vault via session JWT.
	createW := doBearerJSON(r, http.MethodPost, "/api/ext/v1/vault", adminJWT.AccessToken, map[string]any{
		"name":                 "Admin Secret Vault",
		"kdf_algo":             "PBKDF2-SHA256",
		"kdf_iterations":       600000,
		"kdf_salt":             makeHTTPTestSalt(),
		"wrapped_key_password": makeHTTPTestEnvelope(false),
		"wrapped_key_recovery": makeHTTPTestEnvelope(true),
		"key_verifier":         makeHTTPTestEnvelope(false),
		"auto_lock_minutes":    15,
	})
	require.Equal(t, http.StatusOK, createW.Code)
	var createRes struct {
		Code int                     `json:"code"`
		Data ext.VaultStatusResponse `json:"data"`
	}
	require.NoError(t, json.Unmarshal(createW.Body.Bytes(), &createRes))
	require.Equal(t, 0, createRes.Code)
	require.True(t, createRes.Data.Exists)
	require.NotNil(t, createRes.Data.Vault)

	// 2. Create encrypted folder.
	folderW := doBearerJSON(r, http.MethodPost, "/api/ext/v1/vault/folders", adminJWT.AccessToken, map[string]any{
		"parent_id":      "",
		"encrypted_meta": makeHTTPTestEnvelope(false),
	})
	require.Equal(t, http.StatusOK, folderW.Code)
	var folderRes struct {
		Code int              `json:"code"`
		Data ext.VaultItemDTO `json:"data"`
	}
	require.NoError(t, json.Unmarshal(folderW.Body.Bytes(), &folderRes))
	require.Equal(t, 0, folderRes.Code)
	require.True(t, folderRes.Data.IsFolder)

	// 3. Upload ciphertext blob inside folder.
	cipherBlob := makeHTTPSyntheticPNV1(2048)
	var mpBuf bytes.Buffer
	mw := multipart.NewWriter(&mpBuf)
	require.NoError(t, mw.WriteField("parent_id", folderRes.Data.ID))
	require.NoError(t, mw.WriteField("encrypted_meta", makeHTTPTestEnvelope(false)))
	fw, err := mw.CreateFormFile("file", "encrypted.pnv")
	require.NoError(t, err)
	_, err = fw.Write(cipherBlob)
	require.NoError(t, err)
	require.NoError(t, mw.Close())

	upReq := httptest.NewRequest(http.MethodPost, "/api/ext/v1/vault/items", &mpBuf)
	upReq.Header.Set("Content-Type", mw.FormDataContentType())
	upReq.Header.Set("Authorization", "Bearer "+adminJWT.AccessToken)
	upW := httptest.NewRecorder()
	r.ServeHTTP(upW, upReq)
	require.Equal(t, http.StatusOK, upW.Code)
	var itemRes struct {
		Code int              `json:"code"`
		Data ext.VaultItemDTO `json:"data"`
	}
	require.NoError(t, json.Unmarshal(upW.Body.Bytes(), &itemRes))
	require.Equal(t, 0, itemRes.Code)
	require.Equal(t, int64(len(cipherBlob)), itemRes.Data.CipherSize)

	// 4. Download ciphertext blob with session JWT.
	dlReq := httptest.NewRequest(http.MethodGet, "/api/ext/v1/vault/items/"+itemRes.Data.ID+"/blob", nil)
	dlReq.Header.Set("Authorization", "Bearer "+adminJWT.AccessToken)
	dlW := httptest.NewRecorder()
	r.ServeHTTP(dlW, dlReq)
	require.Equal(t, http.StatusOK, dlW.Code)
	require.Equal(t, "private, no-store", dlW.Header().Get("Cache-Control"))
	require.Equal(t, "nosniff", dlW.Header().Get("X-Content-Type-Options"))
	require.Equal(t, cipherBlob, dlW.Body.Bytes())

	// 5. Member user cannot access admin's vault item or blob.
	memberDlReq := httptest.NewRequest(http.MethodGet, "/api/ext/v1/vault/items/"+itemRes.Data.ID+"/blob", nil)
	memberDlReq.Header.Set("Authorization", "Bearer "+memberJWT.AccessToken)
	memberDlW := httptest.NewRecorder()
	r.ServeHTTP(memberDlW, memberDlReq)
	require.Equal(t, http.StatusOK, memberDlW.Code)
	var errRes struct {
		Code int `json:"code"`
	}
	require.NoError(t, json.Unmarshal(memberDlW.Body.Bytes(), &errRes))
	require.NotEqual(t, 0, errRes.Code)

	// 6. Update item metadata + move to root, update keys, then destroy vault with confirm=true.
	patchItemW := doBearerJSON(r, http.MethodPatch, "/api/ext/v1/vault/items/"+itemRes.Data.ID, adminJWT.AccessToken, map[string]any{
		"parent_id":      "",
		"encrypted_meta": makeHTTPTestEnvelope(false),
	})
	require.Equal(t, http.StatusOK, patchItemW.Code)

	patchKeysW := doBearerJSON(r, http.MethodPatch, "/api/ext/v1/vault/keys", adminJWT.AccessToken, map[string]any{
		"kdf_algo":             "PBKDF2-SHA256",
		"kdf_iterations":       650000,
		"kdf_salt":             makeHTTPTestSalt(),
		"wrapped_key_password": makeHTTPTestEnvelope(false),
		"auto_lock_minutes":    20,
	})
	require.Equal(t, http.StatusOK, patchKeysW.Code)

	// Destroy without confirmation fails.
	delUnconfirmed := doBearerJSON(r, http.MethodDelete, "/api/ext/v1/vault", adminJWT.AccessToken, nil)
	require.NoError(t, json.Unmarshal(delUnconfirmed.Body.Bytes(), &errRes))
	require.NotEqual(t, 0, errRes.Code)

	// Destroy with confirmation succeeds.
	delConfirmed := doBearerJSON(r, http.MethodDelete, "/api/ext/v1/vault?confirm=true", adminJWT.AccessToken, nil)
	require.Equal(t, http.StatusOK, delConfirmed.Code)
	var delRes struct {
		Code int                     `json:"code"`
		Data ext.DeleteVaultResponse `json:"data"`
	}
	require.NoError(t, json.Unmarshal(delConfirmed.Body.Bytes(), &delRes))
	require.Equal(t, 0, delRes.Code)
	require.True(t, delRes.Data.Destroyed)
	require.Equal(t, 1, delRes.Data.RemovedBlobs)
}
