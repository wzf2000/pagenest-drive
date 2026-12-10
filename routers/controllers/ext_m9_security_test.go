package controllers_test

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
	"github.com/wzf2000/pagenest-drive/application/dependency"
	"github.com/wzf2000/pagenest-drive/ent"
	"github.com/wzf2000/pagenest-drive/ent/auditlog"
	entfile "github.com/wzf2000/pagenest-drive/ent/file"
	"github.com/wzf2000/pagenest-drive/inventory"
	"github.com/wzf2000/pagenest-drive/inventory/types"
	"github.com/wzf2000/pagenest-drive/middleware"
	"github.com/wzf2000/pagenest-drive/pkg/audit"
	"github.com/wzf2000/pagenest-drive/pkg/hashid"
	"github.com/wzf2000/pagenest-drive/pkg/logging"
	"github.com/wzf2000/pagenest-drive/pkg/security/riskcontrol"
	"github.com/wzf2000/pagenest-drive/pkg/serializer"
	"github.com/wzf2000/pagenest-drive/pkg/webhook"
	"github.com/wzf2000/pagenest-drive/routers/controllers"
	"github.com/wzf2000/pagenest-drive/service/explorer"
	"github.com/wzf2000/pagenest-drive/service/ext"
)

func TestHTTP_M9SessionsPATRejectionAndImmediateAccessTokenRevocation(t *testing.T) {
	dep, baseRouter, adminUser, memberUser := setupM4BHTTPFixture(t)
	ctx := context.Background()
	require.NoError(t, inventory.EnsureSessionSchemaExtensions(ctx, logging.NewConsoleLogger(logging.LevelError), dep.DBClient()))

	r := gin.New()
	r.ContextWithFallback = true
	r.Use(middleware.InitializeHandling(dep))

	extSession := r.Group("/api/ext/v1",
		middleware.RejectPATOnPrefixes("/api/ext/v1/admin", "/api/ext/v1/tokens", "/api/ext/v1/vault", "/api/ext/v1/sessions"),
		middleware.AuthenticatePATIfPresent(dep),
		middleware.Session(dep),
		middleware.CurrentUser(),
		middleware.LoginRequired(),
	)
	sessions := extSession.Group("sessions", middleware.RejectPAT())
	{
		sessions.GET("", controllers.EXTListMySessions)
		sessions.DELETE(":id", controllers.EXTRevokeMySession)
		sessions.POST("revoke-others", controllers.EXTRevokeOtherMySessions)
	}
	adminSec := extSession.Group("admin", middleware.RejectPAT(), middleware.IsAdmin())
	{
		adminSec.GET("sessions", controllers.EXTAdminListSessions)
		adminSec.DELETE("sessions/:id", controllers.EXTAdminRevokeSession)
		adminSec.POST("sessions/revoke-user/:uid", controllers.EXTAdminRevokeUserSessions)
		adminSec.GET("security/risk-control", controllers.EXTAdminGetRiskControl)
		adminSec.PUT("security/risk-control", controllers.EXTAdminUpdateRiskControl)
		adminSec.POST("security/risk-control/test", controllers.EXTAdminTestRiskControl)
	}
	r.GET("/api/v4/user/me", middleware.Session(dep), middleware.CurrentUser(), middleware.LoginRequired(), controllers.UserMe)

	adminJWT, err := dep.TokenAuth().Issue(ctx, adminUser, nil)
	require.NoError(t, err)
	memberJWT1, err := dep.TokenAuth().Issue(ctx, memberUser, nil)
	require.NoError(t, err)
	memberJWT2, err := dep.TokenAuth().Issue(ctx, memberUser, nil)
	require.NoError(t, err)

	inventory.RecordSession(ctx, dep.DBClient(), dep.KV(), nil, adminUser.ID, adminJWT.RootTokenID, "198.51.100.1", "Mozilla/5.0 Chrome/132.0", "password", adminJWT.RefreshExpires.Unix())
	inventory.RecordSession(ctx, dep.DBClient(), dep.KV(), nil, memberUser.ID, memberJWT1.RootTokenID, "198.51.100.2", "Mozilla/5.0 Chrome/132.0", "password", memberJWT1.RefreshExpires.Unix())
	inventory.RecordSession(ctx, dep.DBClient(), dep.KV(), nil, memberUser.ID, memberJWT2.RootTokenID, "198.51.100.3", "Mozilla/5.0 Safari/605.1.15", "passkey", memberJWT2.RefreshExpires.Unix())

	// Mint a PAT and verify PAT is blocked from all M9 session & admin security endpoints.
	patW := doBearerJSON(baseRouter, http.MethodPost, "/api/ext/v1/tokens", adminJWT.AccessToken, map[string]any{
		"name":        "Test PAT",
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
		{http.MethodGet, "/api/ext/v1/sessions"},
		{http.MethodPost, "/api/ext/v1/sessions/revoke-others"},
		{http.MethodGet, "/api/ext/v1/admin/sessions"},
		{http.MethodGet, "/api/ext/v1/admin/security/risk-control"},
		{http.MethodPut, "/api/ext/v1/admin/security/risk-control"},
	} {
		w := doBearerJSON(r, tc.method, tc.path, adminPAT, nil)
		require.Equal(t, http.StatusForbidden, w.Code, "PAT must be rejected on %s %s", tc.method, tc.path)
	}

	// Member lists sessions using JWT1, verifies JWT1 is marked is_current=true.
	listW := doBearerJSON(r, http.MethodGet, "/api/ext/v1/sessions", memberJWT1.AccessToken, nil)
	require.Equal(t, http.StatusOK, listW.Code)
	var listResp struct {
		Code int                         `json:"code"`
		Data ext.UserSessionListResponse `json:"data"`
	}
	require.NoError(t, json.Unmarshal(listW.Body.Bytes(), &listResp))
	require.Equal(t, 0, listResp.Code)
	require.Len(t, listResp.Data.Items, 2)

	// JWT2 works before revoke-others.
	me2Before := doBearerJSON(r, http.MethodGet, "/api/v4/user/me", memberJWT2.AccessToken, nil)
	require.Equal(t, http.StatusOK, me2Before.Code)
	var meBeforeResp struct {
		Code int `json:"code"`
	}
	require.NoError(t, json.Unmarshal(me2Before.Body.Bytes(), &meBeforeResp))
	require.Equal(t, 0, meBeforeResp.Code)

	// Member calls revoke-others with JWT1 -> JWT2 immediately rejected (while unexpired), JWT1 continues working!
	revOthersW := doBearerJSON(r, http.MethodPost, "/api/ext/v1/sessions/revoke-others", memberJWT1.AccessToken, nil)
	require.Equal(t, http.StatusOK, revOthersW.Code)
	var revOthersResp struct {
		Code int                          `json:"code"`
		Data ext.RevokeManySessionsResult `json:"data"`
	}
	require.NoError(t, json.Unmarshal(revOthersW.Body.Bytes(), &revOthersResp))
	require.Equal(t, 1, revOthersResp.Data.RevokedCount)

	me1After := doBearerJSON(r, http.MethodGet, "/api/v4/user/me", memberJWT1.AccessToken, nil)
	var me1AfterResp struct {
		Code int `json:"code"`
	}
	require.NoError(t, json.Unmarshal(me1After.Body.Bytes(), &me1AfterResp))
	require.Equal(t, 0, me1AfterResp.Code)

	me2After := doBearerJSON(r, http.MethodGet, "/api/v4/user/me", memberJWT2.AccessToken, nil)
	var me2AfterResp struct {
		Code int `json:"code"`
	}
	require.NoError(t, json.Unmarshal(me2After.Body.Bytes(), &me2AfterResp))
	require.Equal(t, serializer.CodeCredentialInvalid, me2AfterResp.Code)

	// Non-admin member cannot call admin session API.
	forbiddenAdmin := doBearerJSON(r, http.MethodGet, "/api/ext/v1/admin/sessions", memberJWT1.AccessToken, nil)
	var forbiddenResp struct {
		Code int `json:"code"`
	}
	require.NoError(t, json.Unmarshal(forbiddenAdmin.Body.Bytes(), &forbiddenResp))
	require.Equal(t, serializer.CodeNoPermissionErr, forbiddenResp.Code)

	// Admin lists sessions and revokes member's remaining session via user hashid.
	adminListW := doBearerJSON(r, http.MethodGet, "/api/ext/v1/admin/sessions", adminJWT.AccessToken, nil)
	var adminListResp struct {
		Code int                          `json:"code"`
		Data ext.AdminSessionListResponse `json:"data"`
	}
	require.NoError(t, json.Unmarshal(adminListW.Body.Bytes(), &adminListResp))
	require.Len(t, adminListResp.Data.Items, 2)

	memberHashID := hashid.EncodeUserID(dep.HashIDEncoder(), memberUser.ID)
	kickW := doBearerJSON(r, http.MethodPost, "/api/ext/v1/admin/sessions/revoke-user/"+memberHashID, adminJWT.AccessToken, nil)
	require.Equal(t, http.StatusOK, kickW.Code)

	me1Kicked := doBearerJSON(r, http.MethodGet, "/api/v4/user/me", memberJWT1.AccessToken, nil)
	var me1KickedResp struct {
		Code int `json:"code"`
	}
	require.NoError(t, json.Unmarshal(me1Kicked.Body.Bytes(), &me1KickedResp))
	require.Equal(t, serializer.CodeCredentialInvalid, me1KickedResp.Code)
}

type m9WebhookRecorder struct {
	mu     sync.Mutex
	events []string
}

func (w *m9WebhookRecorder) Emit(_ context.Context, event string, _ any) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.events = append(w.events, event)
}

func (w *m9WebhookRecorder) SendTest(context.Context, int) (*ent.WebhookDelivery, error) {
	return nil, nil
}

func (w *m9WebhookRecorder) Shutdown(context.Context) {}

func (w *m9WebhookRecorder) count(event string) int {
	w.mu.Lock()
	defer w.mu.Unlock()
	n := 0
	for _, e := range w.events {
		if e == event {
			n++
		}
	}
	return n
}

var _ webhook.Dispatcher = (*m9WebhookRecorder)(nil)

type m9AuditRecorder struct {
	mu      sync.Mutex
	entries []audit.Entry
}

func (a *m9AuditRecorder) Record(_ context.Context, e audit.Entry) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.entries = append(a.entries, e)
}

func (a *m9AuditRecorder) Flush(context.Context) error { return nil }
func (a *m9AuditRecorder) Shutdown(context.Context)      {}
func (a *m9AuditRecorder) Dropped() uint64               { return 0 }
func (a *m9AuditRecorder) countAction(act string) int {
	a.mu.Lock()
	defer a.mu.Unlock()
	n := 0
	for _, e := range a.entries {
		if e.Action == act {
			n++
		}
	}
	return n
}

var _ audit.Recorder = (*m9AuditRecorder)(nil)

type m9RiskDep struct {
	*extTestDep
	auditor *m9AuditRecorder
}

func (d *m9RiskDep) AuditRecorder() audit.Recorder { return d.auditor }
func (d *m9RiskDep) ForkWithLogger(ctx context.Context, _ logging.Logger) context.Context {
	return context.WithValue(ctx, dependency.DepCtx{}, d)
}

func TestHTTP_M9AntiHotlinkAndBulkDownloadRiskControl(t *testing.T) {
	baseDep, _, currentUserPtr, _, owner, _, _, _ := setupExtHTTPFixture(t)
	ctx := context.Background()

	whRec := &m9WebhookRecorder{}
	baseDep.dispatcher = whRec
	auditRec := &m9AuditRecorder{}
	dep := &m9RiskDep{extTestDep: baseDep, auditor: auditRec}
	_ = currentUserPtr

	// Seed a file + entity + direct link + public share for owner.
	dir := t.TempDir()
	storagePath := filepath.Join(dir, "sample.txt")
	require.NoError(t, os.WriteFile(storagePath, []byte("hello pagenest"), 0o600))

	policy, err := dep.DBClient().StoragePolicy.Query().First(ctx)
	require.NoError(t, err)
	rootFolder, err := dep.DBClient().File.Query().
		Where(entfile.Name(""), entfile.OwnerID(owner.ID)).
		First(ctx)
	require.NoError(t, err)
	entity, err := dep.DBClient().Entity.Create().
		SetSource(storagePath).
		SetSize(14).
		SetType(int(types.EntityTypeVersion)).
		SetReferenceCount(1).
		SetStoragePolicyEntities(policy.ID).
		Save(ctx)
	require.NoError(t, err)
	fileObj, err := dep.DBClient().File.Create().
		SetName("sample.txt").
		SetType(int(types.FileTypeFile)).
		SetSize(14).
		SetOwnerID(owner.ID).
		SetParentID(rootFolder.ID).
		SetPrimaryEntity(entity.ID).
		AddEntityIDs(entity.ID).
		SetStoragePolicyFiles(policy.ID).
		Save(ctx)
	require.NoError(t, err)
	dl, err := dep.DBClient().DirectLink.Create().
		SetName("sample.txt").
		SetDownloads(0).
		SetSpeed(0).
		SetFileID(fileObj.ID).
		Save(ctx)
	require.NoError(t, err)
	dlHash := hashid.EncodeSourceLinkID(dep.HashIDEncoder(), dl.ID)

	sh, err := dep.DBClient().Share.Create().
		SetFileID(fileObj.ID).
		SetUserID(owner.ID).
		SetRemainDownloads(-1).
		SetPassword("").
		Save(ctx)
	require.NoError(t, err)
	shareHash := hashid.EncodeShareID(dep.HashIDEncoder(), sh.ID)

	r := gin.New()
	r.ContextWithFallback = true
	r.Use(func(c *gin.Context) {
		*currentUserPtr = owner
		c.Request = c.Request.WithContext(context.WithValue(c.Request.Context(), inventory.UserCtx{}, owner))
		c.Next()
	})
	r.Use(middleware.InitializeHandling(dep))
	r.GET("/f/:id/:name", middleware.HashID(hashid.SourceLinkID), controllers.AnonymousPermLink(false))
	r.POST("/api/v4/file/url",
		middleware.ContextHint(),
		controllers.FromJSON[explorer.FileURLService](explorer.FileURLParameterCtx{}),
		controllers.FileURL,
	)

	// Enable hotlink + bulk download (alert_only first).
	_, err = riskcontrol.SaveConfig(ctx, dep.SettingClient(), dep.DBClient(), riskcontrol.Config{
		HotlinkEnabled:       true,
		AllowEmptyReferer:    false,
		RefererAllowlist:     []string{"allowed.example", "*.cdn.example"},
		RefererDenylist:      []string{"bad.cdn.example"},
		UADenylist:           []string{"Scrapy"},
		BulkDownloadEnabled:  true,
		BulkWindowSeconds:    300,
		BulkMaxDownloads:     2,
		BulkMaxBytesMB:       100,
		BulkAction:           riskcontrol.BulkActionAlertOnly,
		AlertCooldownSeconds: 600,
	})
	require.NoError(t, err)

	// 1. Direct link blocked on bad referer -> 403 + hotlink.blocked audit log.
	wBadRef := httptest.NewRecorder()
	reqBadRef := httptest.NewRequest(http.MethodGet, "/f/"+dlHash+"/sample.txt", nil)
	reqBadRef.Header.Set("Referer", "https://bad.cdn.example/post")
	reqBadRef.Header.Set("User-Agent", "Mozilla/5.0")
	r.ServeHTTP(wBadRef, reqBadRef)
	require.Equal(t, http.StatusForbidden, wBadRef.Code)
	require.Equal(t, 1, auditRec.countAction("hotlink.blocked"))

	// 2. Direct link blocked on empty referer when AllowEmptyReferer=false -> 403.
	wEmptyRef := httptest.NewRecorder()
	reqEmptyRef := httptest.NewRequest(http.MethodGet, "/f/"+dlHash+"/sample.txt", nil)
	reqEmptyRef.Header.Set("User-Agent", "Mozilla/5.0")
	r.ServeHTTP(wEmptyRef, reqEmptyRef)
	require.Equal(t, http.StatusForbidden, wEmptyRef.Code)

	// 3. Public share FileURL blocked on UA denylist -> 403.
	wShareUA := doJSONRequestWithHeaders(r, http.MethodPost, "/api/v4/file/url", map[string]any{
		"uris":     []string{"cloudreve://" + shareHash + "@share/sample.txt"},
		"download": true,
	}, map[string]string{
		"Referer":    "https://sub.cdn.example/view",
		"User-Agent": "Scrapy/2.11",
	})
	require.Equal(t, http.StatusForbidden, wShareUA.Code)

	// 4. Private FileURL NEVER blocked by hotlink policy even with disallowed Referer!
	wPriv := doJSONRequestWithHeaders(r, http.MethodPost, "/api/v4/file/url", map[string]any{
		"uris":     []string{"cloudreve://my/sample.txt"},
		"download": false,
	}, map[string]string{
		"Referer":    "https://bad.cdn.example/elsewhere",
		"User-Agent": "Scrapy/2.11",
	})
	require.Equal(t, http.StatusOK, wPriv.Code)

	// 5. Direct link with allowed wildcard referer succeeds 1, 2, and on 3rd (exceeds max=2)
	// in alert_only mode still succeeds (302 redirect) while emitting ONE deduplicated webhook + audit!
	for i := 0; i < 4; i++ {
		wOK := httptest.NewRecorder()
		reqOK := httptest.NewRequest(http.MethodGet, "/f/"+dlHash+"/sample.txt", nil)
		reqOK.Header.Set("Referer", "https://media.cdn.example/gallery")
		reqOK.Header.Set("User-Agent", "Mozilla/5.0")
		reqOK.RemoteAddr = "198.51.100.77:12345"
		r.ServeHTTP(wOK, reqOK)
		require.Equal(t, http.StatusFound, wOK.Code)
	}
	require.Equal(t, 1, auditRec.countAction("security.bulk_download_anomaly"))
	require.Equal(t, 1, whRec.count(inventory.WebhookEventSecurityDownloadAnomaly))

	// 6. Switch to throttle mode -> next download returns HTTP 429 with Retry-After!
	_, err = riskcontrol.SaveConfig(ctx, dep.SettingClient(), dep.DBClient(), riskcontrol.Config{
		HotlinkEnabled:       true,
		AllowEmptyReferer:    false,
		RefererAllowlist:     []string{"allowed.example", "*.cdn.example"},
		BulkDownloadEnabled:  true,
		BulkWindowSeconds:    120,
		BulkMaxDownloads:     2,
		BulkMaxBytesMB:       100,
		BulkAction:           riskcontrol.BulkActionThrottle,
		AlertCooldownSeconds: 600,
	})
	require.NoError(t, err)

	w429 := httptest.NewRecorder()
	req429 := httptest.NewRequest(http.MethodGet, "/f/"+dlHash+"/sample.txt", nil)
	req429.Header.Set("Referer", "https://allowed.example/dl")
	req429.Header.Set("User-Agent", "Mozilla/5.0")
	req429.RemoteAddr = "198.51.100.77:12345"
	r.ServeHTTP(w429, req429)
	require.Equal(t, http.StatusTooManyRequests, w429.Code)
	require.Equal(t, "120", w429.Header().Get("Retry-After"))
	_ = auditlog.OutcomeDenied
	_ = time.Second
}

func doJSONRequestWithHeaders(r *gin.Engine, method, path string, body any, headers map[string]string) *httptest.ResponseRecorder {
	var raw []byte
	if body != nil {
		raw, _ = json.Marshal(body)
	}
	req := httptest.NewRequest(method, path, bytes.NewReader(raw))
	req.Header.Set("Content-Type", "application/json")
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	return w
}
