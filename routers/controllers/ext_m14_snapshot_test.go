package controllers_test

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
	"github.com/wzf2000/pagenest-drive/ent/auditlog"
	"github.com/wzf2000/pagenest-drive/ent/setting"
	"github.com/wzf2000/pagenest-drive/inventory"
	"github.com/wzf2000/pagenest-drive/middleware"
	"github.com/wzf2000/pagenest-drive/pkg/logging"
	"github.com/wzf2000/pagenest-drive/routers/controllers"
	"github.com/wzf2000/pagenest-drive/service/ext"
)

func TestHTTP_M14AdminSnapshotAuthRedactionDiffAndHealth(t *testing.T) {
	dep, baseRouter, adminUser, memberUser := setupM4BHTTPFixture(t)
	ctx := context.Background()
	db := dep.DBClient()
	logger := logging.NewConsoleLogger(logging.LevelError)

	require.NoError(t, inventory.EnsureAllSchemaExtensions(ctx, logger, db))

	// Seed sensitive settings, non-sensitive settings, storage policy creds, webhook secret, and vault row.
	const (
		sentinelPassword = "SUPER_SECRET_SMTP_PASS_987654"
		sentinelAPIKey   = "sk-live-secret-api-key-123456"
		sentinelPolicyAK = "AKIA_FAKE_ACCESS_KEY_1111"
		sentinelPolicySK = "FAKE_SECRET_KEY_2222"
		sentinelWHSecret = "whsec_super_secret_3333"
		sentinelVault    = "ENCRYPTED_VAULT_CIPHERTEXT_4444"
	)

	upsertSetting := func(name, val string) {
		existing, err := db.Setting.Query().Where(setting.Name(name)).Only(ctx)
		if err == nil {
			require.NoError(t, db.Setting.UpdateOneID(existing.ID).SetValue(val).Exec(ctx))
			return
		}
		require.NoError(t, db.Setting.Create().SetName(name).SetValue(val).Exec(ctx))
	}

	upsertSetting(inventory.SchemaRevisionSettingName, inventory.CurrentSchemaRevision)
	upsertSetting("siteName", "PageNest Test Drive")
	upsertSetting("smtp_password", sentinelPassword)
	upsertSetting("ext_ai_api_key", sentinelAPIKey)

	policy, err := db.StoragePolicy.Create().
		SetName("Test OSS Policy").
		SetType("s3").
		SetBucketName("test-bucket").
		SetAccessKey(sentinelPolicyAK).
		SetSecretKey(sentinelPolicySK).
		Save(ctx)
	require.NoError(t, err)

	_, err = db.Webhook.Create().
		SetName("Notify Hook").
		SetURL("https://hooks.example.com/events").
		SetSecret(sentinelWHSecret).
		SetEvents([]string{"file.uploaded"}).
		SetEnabled(true).
		Save(ctx)
	require.NoError(t, err)

	// Seed a zero-knowledge vault record to confirm strict exclusion from export & health.
	_, err = db.ExecContext(ctx,
		`INSERT INTO zk_vaults (id, user_id, name, kdf_algo, kdf_iterations, kdf_salt, wrapped_key_password, wrapped_key_recovery, key_verifier, auto_lock_minutes, created_at, updated_at) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		"vault-secret-1", adminUser.ID, "Secret Vault", "pbkdf2", 100000, "c2FsdA==", sentinelVault, "cmVjb3Zlcnk=", "dmVyaWZpZXI=", 15, 1700000000000, 1700000000000,
	)
	require.NoError(t, err)

	r := gin.New()
	r.ContextWithFallback = true
	r.Use(middleware.InitializeHandling(dep))

	extSession := r.Group("/api/ext/v1",
		middleware.RejectPATOnPrefixes("/api/ext/v1/admin"),
		middleware.AuthenticatePATIfPresent(dep),
		middleware.Session(dep),
		middleware.CurrentUser(),
		middleware.LoginRequired(),
	)
	adminSnap := extSession.Group("admin/snapshot", middleware.RejectPAT(), middleware.IsAdmin())
	{
		adminSnap.GET("export", controllers.EXTAdminExportSnapshot)
		adminSnap.POST("diff", controllers.EXTAdminDiffSnapshot)
		adminSnap.GET("health", controllers.EXTAdminSnapshotHealth)
	}

	adminJWT, err := dep.TokenAuth().Issue(ctx, adminUser, nil)
	require.NoError(t, err)
	memberJWT, err := dep.TokenAuth().Issue(ctx, memberUser, nil)
	require.NoError(t, err)

	// Mint admin PAT — must still be rejected on all admin snapshot routes.
	patW := doBearerJSON(baseRouter, http.MethodPost, "/api/ext/v1/tokens", adminJWT.AccessToken, map[string]any{
		"name":        "Snapshot Denied PAT",
		"scopes":      []string{"files:read", "files:write"},
		"path_prefix": "/",
	})
	require.Equal(t, http.StatusOK, patW.Code)
	var patResp struct {
		Data ext.CreatePATResponse `json:"data"`
	}
	require.NoError(t, json.Unmarshal(patW.Body.Bytes(), &patResp))
	adminPAT := patResp.Data.PlainToken

	for _, tc := range []struct {
		method string
		path   string
	}{
		{http.MethodGet, "/api/ext/v1/admin/snapshot/export"},
		{http.MethodPost, "/api/ext/v1/admin/snapshot/diff"},
		{http.MethodGet, "/api/ext/v1/admin/snapshot/health"},
	} {
		// Unauthenticated rejected (Cloudreve LoginRequired returns code != 0 in envelope).
		reqAnon := httptest.NewRequest(tc.method, tc.path, nil)
		wAnon := httptest.NewRecorder()
		r.ServeHTTP(wAnon, reqAnon)
		var anonEnv struct {
			Code int `json:"code"`
		}
		require.NoError(t, json.Unmarshal(wAnon.Body.Bytes(), &anonEnv))
		require.NotEqual(t, 0, anonEnv.Code, "unauthenticated must be rejected on %s", tc.path)

		// Non-admin member rejected.
		wMember := doBearerJSON(r, tc.method, tc.path, memberJWT.AccessToken, nil)
		require.Equal(t, http.StatusOK, wMember.Code, "expected envelope response for non-admin on %s", tc.path)
		var memberEnv struct {
			Code int `json:"code"`
		}
		require.NoError(t, json.Unmarshal(wMember.Body.Bytes(), &memberEnv))
		require.NotEqual(t, 0, memberEnv.Code, "non-admin must be denied on %s", tc.path)

		// Admin PAT strictly rejected.
		reqPAT := httptest.NewRequest(tc.method, tc.path, nil)
		reqPAT.Header.Set("Authorization", "Bearer "+adminPAT)
		wPAT := httptest.NewRecorder()
		r.ServeHTTP(wPAT, reqPAT)
		require.Equal(t, http.StatusForbidden, wPAT.Code, "PAT must be forbidden on %s", tc.path)
	}

	// 1. Export snapshot as admin session.
	wExport := doBearerJSON(r, http.MethodGet, "/api/ext/v1/admin/snapshot/export", adminJWT.AccessToken, nil)
	require.Equal(t, http.StatusOK, wExport.Code, wExport.Body.String())
	require.Contains(t, wExport.Header().Get("Content-Disposition"), "pagenest-config-snapshot-")
	require.Equal(t, "no-store", wExport.Header().Get("Cache-Control"))

	rawExport := wExport.Body.String()
	// Assert zero secret/credential/vault/password-hash leakage.
	for _, forbidden := range []string{
		sentinelPassword,
		sentinelAPIKey,
		sentinelPolicyAK,
		sentinelPolicySK,
		sentinelWHSecret,
		sentinelVault,
		adminUser.Password,
		"zk_vaults",
		"personal_access_tokens",
		"user_sessions",
	} {
		if forbidden == "" {
			continue
		}
		require.NotContains(t, rawExport, forbidden, "snapshot must never leak %q", forbidden)
	}

	var baseline ext.ConfigSnapshot
	require.NoError(t, json.Unmarshal(wExport.Body.Bytes(), &baseline))
	require.Equal(t, ext.SnapshotFormatVersion, baseline.SnapshotFormat)
	require.Equal(t, inventory.CurrentSchemaRevision, baseline.SchemaVersion)

	var foundSiteName, foundRedactedSMTP bool
	for _, s := range baseline.Modules.SiteSettings {
		if s.Name == "siteName" && s.Value != nil && *s.Value == "PageNest Test Drive" && !s.Redacted {
			foundSiteName = true
		}
		if s.Name == "smtp_password" && s.Redacted && s.Value == nil {
			foundRedactedSMTP = true
		}
	}
	require.True(t, foundSiteName, "expected non-sensitive siteName setting in export")
	require.True(t, foundRedactedSMTP, "expected smtp_password to be redacted in export")

	var foundPolicy, foundWebhook bool
	for _, p := range baseline.Modules.StoragePolicies {
		if p.ID == policy.ID && p.HasAccessKey && p.HasSecretKey && p.CredentialsRedacted {
			foundPolicy = true
		}
	}
	for _, wh := range baseline.Modules.Webhooks {
		if wh.Name == "Notify Hook" && wh.HasSecret && wh.SecretRedacted {
			foundWebhook = true
		}
	}
	require.True(t, foundPolicy, "expected redacted storage policy metadata in export")
	require.True(t, foundWebhook, "expected redacted webhook metadata in export")

	// Flush/check audit log record emitted.
	if rec := dep.AuditRecorder(); rec != nil {
		require.NoError(t, rec.Flush(ctx))
	}
	auditCount, err := db.AuditLog.Query().Where(auditlog.Action("admin.snapshot_exported")).Count(ctx)
	require.NoError(t, err)
	require.GreaterOrEqual(t, auditCount, 1, "expected admin.snapshot_exported audit log")

	// 2. Mutate live config slightly and verify read-only diff accuracy.
	upsertSetting("siteName", "PageNest Renamed Drive")
	upsertSetting("new_public_banner", "Welcome v2.8")
	upsertSetting("smtp_password", "ROTATED_PASSWORD_SHOULD_NOT_SHOW")

	baseBytes, err := json.Marshal(&baseline)
	require.NoError(t, err)
	reqDiff := httptest.NewRequest(http.MethodPost, "/api/ext/v1/admin/snapshot/diff", bytes.NewReader(baseBytes))
	reqDiff.Header.Set("Authorization", "Bearer "+adminJWT.AccessToken)
	reqDiff.Header.Set("Content-Type", "application/json")
	wDiff := httptest.NewRecorder()
	r.ServeHTTP(wDiff, reqDiff)
	require.Equal(t, http.StatusOK, wDiff.Code, wDiff.Body.String())

	var diffEnv struct {
		Code int                      `json:"code"`
		Data ext.SnapshotDiffResponse `json:"data"`
	}
	require.NoError(t, json.Unmarshal(wDiff.Body.Bytes(), &diffEnv))
	require.Equal(t, 0, diffEnv.Code)
	require.Equal(t, 1, diffEnv.Data.Summary.Added)
	require.Equal(t, 1, diffEnv.Data.Summary.Modified)
	require.Equal(t, 0, diffEnv.Data.Summary.Removed)
	require.NotContains(t, wDiff.Body.String(), "ROTATED_PASSWORD_SHOULD_NOT_SHOW")

	// Reject malformed JSON and oversized > 5 MiB payloads.
	reqBad := httptest.NewRequest(http.MethodPost, "/api/ext/v1/admin/snapshot/diff", strings.NewReader(`{"snapshot_format":99}`))
	reqBad.Header.Set("Authorization", "Bearer "+adminJWT.AccessToken)
	wBad := httptest.NewRecorder()
	r.ServeHTTP(wBad, reqBad)
	require.Equal(t, http.StatusBadRequest, wBad.Code)

	oversized := bytes.Repeat([]byte("a"), ext.MaxSnapshotUploadBytes+64)
	reqBig := httptest.NewRequest(http.MethodPost, "/api/ext/v1/admin/snapshot/diff", bytes.NewReader(oversized))
	reqBig.Header.Set("Authorization", "Bearer "+adminJWT.AccessToken)
	wBig := httptest.NewRecorder()
	r.ServeHTTP(wBig, reqBig)
	require.Equal(t, http.StatusBadRequest, wBig.Code)

	// 3. Health endpoint returns dialect, schema revision, SQLite integrity OK, core tables, and excludes vault.
	wHealth := doBearerJSON(r, http.MethodGet, "/api/ext/v1/admin/snapshot/health", adminJWT.AccessToken, nil)
	require.Equal(t, http.StatusOK, wHealth.Code, wHealth.Body.String())
	require.NotContains(t, wHealth.Body.String(), "zk_vault")

	var healthEnv struct {
		Code int                        `json:"code"`
		Data ext.SnapshotHealthResponse `json:"data"`
	}
	require.NoError(t, json.Unmarshal(wHealth.Body.Bytes(), &healthEnv))
	require.Equal(t, 0, healthEnv.Code)
	require.Equal(t, "ok", healthEnv.Data.Status)
	require.Equal(t, "sqlite", healthEnv.Data.Dialect)
	require.Equal(t, inventory.CurrentSchemaRevision, healthEnv.Data.SchemaVersion)
	require.True(t, healthEnv.Data.SchemaUpToDate)
	require.True(t, healthEnv.Data.IntegrityOK)
	require.Equal(t, "ok", strings.ToLower(healthEnv.Data.IntegrityCheck))
	require.NotEmpty(t, healthEnv.Data.DBVersion)
	require.GreaterOrEqual(t, len(healthEnv.Data.Tables), 10)
	require.NotEmpty(t, healthEnv.Data.StoragePolicies)
}
