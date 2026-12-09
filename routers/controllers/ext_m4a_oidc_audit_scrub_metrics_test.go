package controllers_test

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"encoding/base64"
	"encoding/csv"
	"encoding/json"
	"io"
	"math/big"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"entgo.io/ent/dialect/sql"
	"github.com/cloudreve/Cloudreve/v4/application/dependency"
	"github.com/cloudreve/Cloudreve/v4/ent"
	"github.com/cloudreve/Cloudreve/v4/ent/auditlog"
	"github.com/cloudreve/Cloudreve/v4/ent/task"
	"github.com/cloudreve/Cloudreve/v4/ent/user"
	"github.com/cloudreve/Cloudreve/v4/inventory"
	"github.com/cloudreve/Cloudreve/v4/inventory/types"
	"github.com/cloudreve/Cloudreve/v4/middleware"
	"github.com/cloudreve/Cloudreve/v4/pkg/audit"
	"github.com/cloudreve/Cloudreve/v4/pkg/auth"
	"github.com/cloudreve/Cloudreve/v4/pkg/boolset"
	"github.com/cloudreve/Cloudreve/v4/pkg/cache"
	"github.com/cloudreve/Cloudreve/v4/pkg/conf"
	"github.com/cloudreve/Cloudreve/v4/pkg/filemanager/lock"
	"github.com/cloudreve/Cloudreve/v4/pkg/hashid"
	"github.com/cloudreve/Cloudreve/v4/pkg/logging"
	"github.com/cloudreve/Cloudreve/v4/pkg/metrics"
	"github.com/cloudreve/Cloudreve/v4/pkg/queue"
	"github.com/cloudreve/Cloudreve/v4/pkg/serializer"
	"github.com/cloudreve/Cloudreve/v4/pkg/setting"
	"github.com/cloudreve/Cloudreve/v4/routers/controllers"
	"github.com/cloudreve/Cloudreve/v4/service/ext"
	"github.com/gin-gonic/gin"
	"github.com/gofrs/uuid"
	"github.com/golang-jwt/jwt/v5"
	"github.com/stretchr/testify/require"
)

type m4aCtrlSettings struct {
	setting.Provider
	defaultGroup int
}

func (m4aCtrlSettings) SiteBasic(context.Context) *setting.SiteBasic {
	return &setting.SiteBasic{ID: "pagenest-ctrl-m4a", Name: "PageNest"}
}
func (m4aCtrlSettings) TokenAuth(context.Context) *setting.TokenAuth {
	return &setting.TokenAuth{AccessTokenTTL: time.Hour, RefreshTokenTTL: 24 * time.Hour}
}
func (s m4aCtrlSettings) DefaultGroup(context.Context) int         { return s.defaultGroup }
func (m4aCtrlSettings) DBFS(context.Context) *setting.DBFS         { return &setting.DBFS{MaxPageSize: 1000} }
func (m4aCtrlSettings) UploadSessionTTL(context.Context) time.Duration { return time.Hour }
func (m4aCtrlSettings) SiteURL(context.Context) *url.URL {
	u, _ := url.Parse("https://example.com")
	return u
}
func (m4aCtrlSettings) EntityUrlValidDuration(context.Context) time.Duration { return time.Hour }
func (m4aCtrlSettings) EntityUrlCacheMargin(context.Context) int            { return 60 }
func (m4aCtrlSettings) OIDCAllowPrivateNetwork(context.Context) bool         { return true }
func (m4aCtrlSettings) PrometheusMetricsToken(context.Context) string        { return "" }

type m4aCtrlDep struct {
	dependency.Dep
	client       *ent.Client
	hasher       hashid.Encoder
	logger       logging.Logger
	kv           cache.Driver
	hotKV        *cache.TwoTierStore
	settings     m4aCtrlSettings
	locks        lock.LockSystem
	tokenAuth    auth.TokenAuth
	auditRec     audit.Recorder
	metricsReg   *metrics.Registry
	recycleQueue queue.Queue
}

func (d *m4aCtrlDep) ConfigProvider() conf.ConfigProvider { return ctrlDedupConfig{} }
func (d *m4aCtrlDep) Logger() logging.Logger              { return d.logger }
func (d *m4aCtrlDep) DBClient() *ent.Client               { return d.client }
func (d *m4aCtrlDep) KV() cache.Driver                    { return d.kv }
func (d *m4aCtrlDep) HotKV() cache.Driver                 { return d.hotKV }
func (d *m4aCtrlDep) NavigatorStateKV() cache.Driver      { return d.kv }
func (d *m4aCtrlDep) SettingProvider() setting.Provider   { return d.settings }
func (d *m4aCtrlDep) HashIDEncoder() hashid.Encoder       { return d.hasher }
func (d *m4aCtrlDep) LockSystem() lock.LockSystem         { return d.locks }
func (d *m4aCtrlDep) TokenAuth() auth.TokenAuth           { return d.tokenAuth }
func (d *m4aCtrlDep) SettingClient() inventory.SettingClient {
	return inventory.NewSettingClient(d.client, d.kv)
}
func (d *m4aCtrlDep) UserClient() inventory.UserClient {
	return inventory.NewUserClient(d.client)
}
func (d *m4aCtrlDep) GroupClient() inventory.GroupClient {
	return inventory.NewGroupClient(d.client, "group_", d.kv)
}
func (d *m4aCtrlDep) FileClient() inventory.FileClient {
	return inventory.NewFileClient(d.client, conf.SQLiteDB, d.hasher)
}
func (d *m4aCtrlDep) StoragePolicyClient() inventory.StoragePolicyClient {
	return inventory.NewStoragePolicyClient(d.client, d.kv)
}
func (d *m4aCtrlDep) TaskClient() inventory.TaskClient {
	return inventory.NewTaskClient(d.client, conf.SQLiteDB, d.hasher)
}
func (d *m4aCtrlDep) OIDCProviderClient() inventory.OIDCProviderClient {
	return inventory.NewOIDCProviderClient(d.client)
}
func (d *m4aCtrlDep) AuditLogClient() inventory.AuditLogClient {
	return inventory.NewAuditLogClient(d.client)
}
func (d *m4aCtrlDep) ScrubRunClient() inventory.ScrubRunClient {
	return inventory.NewScrubRunClient(d.client, conf.SQLiteDB)
}
func (d *m4aCtrlDep) AuditRecorder() audit.Recorder          { return d.auditRec }
func (d *m4aCtrlDep) MetricsRegistry() *metrics.Registry     { return d.metricsReg }
func (d *m4aCtrlDep) MediaMetaQueue(context.Context) queue.Queue { return nil }
func (d *m4aCtrlDep) EntityRecycleQueue(context.Context) queue.Queue {
	return d.recycleQueue
}
func (d *m4aCtrlDep) IoIntenseQueue(context.Context) queue.Queue      { return nil }
func (d *m4aCtrlDep) RemoteDownloadQueue(context.Context) queue.Queue { return nil }
func (d *m4aCtrlDep) ThumbQueue(context.Context) queue.Queue          { return nil }
func (d *m4aCtrlDep) ForkWithLogger(ctx context.Context, _ logging.Logger) context.Context {
	return context.WithValue(ctx, dependency.DepCtx{}, d)
}

func setupM4AHTTPFixture(t *testing.T, oidcHTTP *http.Client) (*m4aCtrlDep, *gin.Engine, **ent.User, *ent.User, *ent.User, *ent.Group, *ent.StoragePolicy, string) {
	t.Helper()
	gin.SetMode(gin.TestMode)
	ctx := context.Background()
	dir := t.TempDir()
	storageRoot := filepath.Join(dir, "uploads")
	require.NoError(t, os.MkdirAll(storageRoot, 0o755))

	drv, err := sql.Open("sqlite3", filepath.Join(dir, "ctrl-m4a.db"))
	require.NoError(t, err)
	drv.DB().SetMaxOpenConns(1)
	client := ent.NewClient(ent.Driver(drv))
	t.Cleanup(func() { _ = client.Close() })
	require.NoError(t, client.Schema.Create(ctx))

	policy, err := client.StoragePolicy.Create().
		SetName("ctrl-local").
		SetType(types.PolicyTypeLocal).
		SetDirNameRule(filepath.Join(storageRoot, "{uid}")).
		SetFileNameRule("{uuid}_{originname}").
		SetSettings(&types.PolicySetting{}).
		Save(ctx)
	require.NoError(t, err)

	adminPerms := &boolset.BooleanSet{}
	boolset.Sets(map[types.GroupPermission]bool{types.GroupPermissionIsAdmin: true}, adminPerms)
	adminGroup, err := client.Group.Create().
		SetName("admins").SetMaxStorage(1024 * 1024).SetPermissions(adminPerms).SetStoragePolicyID(policy.ID).Save(ctx)
	require.NoError(t, err)

	memberGroup, err := client.Group.Create().
		SetName("members").SetMaxStorage(1024 * 1024).SetPermissions(&boolset.BooleanSet{}).SetStoragePolicyID(policy.ID).Save(ctx)
	require.NoError(t, err)

	_, err = client.Group.Create().
		SetName("anonymous").SetMaxStorage(0).SetPermissions(&boolset.BooleanSet{}).Save(ctx)
	require.NoError(t, err)

	adminUser, err := client.User.Create().
		SetEmail("admin@example.com").SetNick("admin").SetStatus(user.StatusActive).SetGroup(adminGroup).Save(ctx)
	require.NoError(t, err)
	adminUser.Edges.Group = adminGroup

	memberUser, err := client.User.Create().
		SetEmail("member@example.com").SetNick("member").SetStatus(user.StatusActive).SetGroup(memberGroup).Save(ctx)
	require.NoError(t, err)
	memberUser.Edges.Group = memberGroup

	hasher, err := hashid.New("ctrl-m4a-salt")
	require.NoError(t, err)
	logger := logging.NewConsoleLogger(logging.LevelError)
	kv := cache.NewMemoStore("", logger)
	hotKV := cache.NewTwoTierStore(kv, cache.WithL1MaxEntries(64), cache.WithL1TTL(time.Minute))
	settings := m4aCtrlSettings{defaultGroup: memberGroup.ID}
	auditRec := audit.NewRecorder(inventory.NewAuditLogClient(client), logger)
	t.Cleanup(func() { auditRec.Shutdown(context.Background()) })

	reg := metrics.NewRegistry()
	queue.RegisterResumableTaskFactory(queue.ExplicitEntityRecycleTaskType, func(m *ent.Task) queue.Task {
		return &m4aCtrlStubTask{InMemoryTask: &queue.InMemoryTask{DBTask: &queue.DBTask{Task: m, DirectOwner: memberUser}}}
	})

	dep := &m4aCtrlDep{
		client:     client,
		hasher:     hasher,
		logger:     logger,
		kv:         kv,
		hotKV:      hotKV,
		settings:   settings,
		locks:      lock.NewMemLS(hasher, logger),
		tokenAuth:  auth.NewTokenAuth(hasher, settings, []byte("ctrl-m4a-jwt"), inventory.NewUserClient(client), logger, kv),
		auditRec:   auditRec,
		metricsReg: reg,
	}
	dep.recycleQueue = queue.New(logger, dep.TaskClient(), queue.NewTaskRegistry(), dep, queue.WithWorkerCount(1))

	var currentActor *ent.User
	r := gin.New()
	r.ContextWithFallback = true
	r.Use(func(c *gin.Context) {
		c.Next()
		route := c.FullPath()
		if route == "" {
			route = "unmatched"
		}
		reg.RecordHTTPRequest(c.Request.Method, route, c.Writer.Status())
	})
	r.Use(func(c *gin.Context) {
		reqCtx := context.WithValue(c.Request.Context(), dependency.DepCtx{}, dep)
		reqCtx = context.WithValue(reqCtx, logging.LoggerCtx{}, logger)
		if oidcHTTP != nil {
			reqCtx = ext.WithOIDCHTTPClient(reqCtx, oidcHTTP)
		}
		if currentActor != nil {
			reqCtx = context.WithValue(reqCtx, inventory.UserCtx{}, currentActor)
		}
		c.Request = c.Request.WithContext(reqCtx)
		c.Next()
	})

	r.GET("/metrics", controllers.PrometheusMetricsHandler(dep))

	publicOIDC := r.Group("/api/ext/v1/auth/oidc")
	{
		publicOIDC.GET("providers", controllers.EXTListPublicOIDCProviders)
		publicOIDC.GET(":slug/start", controllers.EXTStartOIDCLogin)
		publicOIDC.GET(":slug/callback", controllers.EXTOIDCCallback)
		publicOIDC.POST("exchange", controllers.EXTExchangeOIDCCode)
	}

	adminM4A := r.Group("/api/ext/v1/admin", middleware.LoginRequired(), middleware.IsAdmin())
	{
		oidcAdmin := adminM4A.Group("oidc")
		{
			oidcAdmin.GET("providers", controllers.EXTAdminListOIDCProviders)
			oidcAdmin.POST("providers", controllers.EXTAdminCreateOIDCProvider)
			oidcAdmin.PATCH("providers/:id", controllers.EXTAdminUpdateOIDCProvider)
			oidcAdmin.DELETE("providers/:id", controllers.EXTAdminDeleteOIDCProvider)
			oidcAdmin.POST("discover", controllers.EXTAdminDiscoverOIDC)
		}
		adminM4A.GET("audit-logs", controllers.EXTAdminListAuditLogs)
		adminM4A.GET("audit-logs/export", controllers.EXTAdminExportAuditLogs)
		adminM4A.POST("storage/scrub", controllers.EXTAdminTriggerScrub)
		adminM4A.GET("storage/scrub/runs", controllers.EXTAdminListScrubRuns)
		adminM4A.GET("storage/scrub/runs/:id", controllers.EXTAdminGetScrubRun)
		adminM4A.GET("metrics", controllers.EXTAdminPrometheusMetrics)
		obs := adminM4A.Group("observability")
		{
			obs.GET("summary", controllers.EXTAdminObservabilitySummary)
			obs.POST("metrics-token", controllers.EXTAdminRotateMetricsToken)
			obs.GET("dead-letters", controllers.EXTAdminListDeadLetters)
			obs.POST("dead-letters/:id/retry", controllers.EXTAdminRetryDeadLetter)
			obs.POST("dead-letters/retry-batch", controllers.EXTAdminRetryDeadLettersBatch)
			obs.DELETE("dead-letters/:id", controllers.EXTAdminDeleteDeadLetter)
		}
	}

	return dep, r, &currentActor, adminUser, memberUser, memberGroup, policy, storageRoot
}

func doM4AJSON(r *gin.Engine, method, path string, body any) *httptest.ResponseRecorder {
	var buf io.Reader
	if body != nil {
		raw, _ := json.Marshal(body)
		buf = bytes.NewReader(raw)
	}
	req := httptest.NewRequest(method, path, buf)
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	return w
}

func TestHTTP_OIDC_Audit_Scrub_Metrics_And_DeadLetters(t *testing.T) {
	priv, err := rsa.GenerateKey(rand.Reader, 2048)
	require.NoError(t, err)
	jwksJSON, _ := json.Marshal(map[string]any{
		"keys": []map[string]any{{
			"kty": "RSA", "alg": "RS256", "use": "sig", "kid": "k1",
			"n": base64.RawURLEncoding.EncodeToString(priv.PublicKey.N.Bytes()),
			"e": base64.RawURLEncoding.EncodeToString(big.NewInt(int64(priv.PublicKey.E)).Bytes()),
		}},
	})

	var nonceCapture, challengeCapture string
	mockIdP := &http.Client{
		Timeout: 2 * time.Second,
		Transport: extRoundTripFunc(func(req *http.Request) (*http.Response, error) {
			rec := httptest.NewRecorder()
			switch req.URL.Path {
			case "/.well-known/openid-configuration":
				_ = json.NewEncoder(rec).Encode(map[string]any{
					"issuer":                 "https://sso.example.test",
					"authorization_endpoint": "https://sso.example.test/auth",
					"token_endpoint":         "https://sso.example.test/token",
					"userinfo_endpoint":      "https://sso.example.test/userinfo",
					"jwks_uri":               "https://sso.example.test/jwks",
				})
			case "/jwks":
				_, _ = rec.Write(jwksJSON)
			case "/token":
				b, _ := io.ReadAll(req.Body)
				form, _ := url.ParseQuery(string(b))
				sum := sha256.Sum256([]byte(form.Get("code_verifier")))
				require.Equal(t, challengeCapture, base64.RawURLEncoding.EncodeToString(sum[:]))
				tok := jwt.NewWithClaims(jwt.SigningMethodRS256, jwt.MapClaims{
					"iss": "https://sso.example.test", "sub": "http-sub-1", "aud": "cid-1",
					"nonce": nonceCapture, "email": "sso-user@example.test", "email_verified": true,
					"name": "SSO User", "exp": time.Now().Add(time.Hour).Unix(),
				})
				tok.Header["kid"] = "k1"
				signed, _ := tok.SignedString(priv)
				_ = json.NewEncoder(rec).Encode(map[string]any{"access_token": "tok", "id_token": signed})
			case "/userinfo":
				_ = json.NewEncoder(rec).Encode(map[string]any{"sub": "http-sub-1", "email": "sso-user@example.test", "email_verified": true})
			}
			return rec.Result(), nil
		}),
	}

	dep, r, actorRef, adminUser, memberUser, _, policy, storageRoot := setupM4AHTTPFixture(t, mockIdP)
	ctx := context.Background()

	// 1. Non-admin cannot access admin endpoints
	*actorRef = memberUser
	w := doM4AJSON(r, http.MethodGet, "/api/ext/v1/admin/oidc/providers", nil)
	var errResp serializer.Response
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &errResp))
	require.Equal(t, serializer.CodeNoPermissionErr, errResp.Code)

	// 2. Admin creates OIDC provider and browser login flow works end-to-end
	*actorRef = adminUser
	w = doM4AJSON(r, http.MethodPost, "/api/ext/v1/admin/oidc/providers", map[string]any{
		"slug": "corp-oidc", "name": "Corp SSO", "provider_type": "oidc",
		"issuer_url": "https://sso.example.test", "client_id": "cid-1", "client_secret": "top-secret-phrase",
	})
	require.Equal(t, http.StatusOK, w.Code)
	require.NotContains(t, w.Body.String(), "top-secret-phrase")

	*actorRef = nil
	w = doM4AJSON(r, http.MethodGet, "/api/ext/v1/auth/oidc/providers", nil)
	require.Equal(t, http.StatusOK, w.Code)
	require.Contains(t, w.Body.String(), "corp-oidc")
	require.NotContains(t, w.Body.String(), "top-secret-phrase")

	startW := doM4AJSON(r, http.MethodGet, "/api/ext/v1/auth/oidc/corp-oidc/start?redirect=/files", nil)
	require.Equal(t, http.StatusFound, startW.Code)
	locURL, err := url.Parse(startW.Header().Get("Location"))
	require.NoError(t, err)
	challengeCapture = locURL.Query().Get("code_challenge")
	nonceCapture = locURL.Query().Get("nonce")

	cbW := doM4AJSON(r, http.MethodGet, "/api/ext/v1/auth/oidc/corp-oidc/callback?code=c1&state="+url.QueryEscape(locURL.Query().Get("state")), nil)
	require.Equal(t, http.StatusFound, cbW.Code)
	redirURL, err := url.Parse(cbW.Header().Get("Location"))
	require.NoError(t, err)
	require.Equal(t, "/session/oidc-callback", redirURL.Path)

	exchW := doM4AJSON(r, http.MethodPost, "/api/ext/v1/auth/oidc/exchange", map[string]string{
		"code": redirURL.Query().Get("code"),
	})
	var exchResp struct {
		Code int                      `json:"code"`
		Data ext.OIDCExchangeResponse `json:"data"`
	}
	require.NoError(t, json.Unmarshal(exchW.Body.Bytes(), &exchResp))
	require.Zero(t, exchResp.Code)
	require.NotEmpty(t, exchResp.Data.Token.AccessToken)

	// 3. Audit log formula injection CSV export + JSON stream
	dep.AuditRecorder().Record(ctx, audit.Entry{
		Category:   "admin",
		Action:     "admin.test_export",
		TargetType: "file",
		TargetName: "=cmd|'/C calc'!A0",
		ActorEmail: "+evil@example.com",
		Outcome:    auditlog.OutcomeSuccess,
	})
	require.NoError(t, dep.AuditRecorder().Flush(ctx))

	*actorRef = adminUser
	csvW := doM4AJSON(r, http.MethodGet, "/api/ext/v1/admin/audit-logs/export?format=csv&category=admin", nil)
	require.Equal(t, http.StatusOK, csvW.Code)
	require.Contains(t, csvW.Header().Get("Content-Type"), "text/csv")
	records, err := csv.NewReader(strings.NewReader(csvW.Body.String())).ReadAll()
	require.NoError(t, err)
	require.GreaterOrEqual(t, len(records), 2)
	foundEscaped := false
	for _, row := range records[1:] {
		if strings.Contains(row[9], "cmd|") {
			foundEscaped = true
			require.True(t, strings.HasPrefix(row[3], "'+evil"), "expected escaped actor email, got %q", row[3])
			require.True(t, strings.HasPrefix(row[9], "'=cmd"), "expected escaped target name, got %q", row[9])
		}
	}
	require.True(t, foundEscaped)

	jsonW := doM4AJSON(r, http.MethodGet, "/api/ext/v1/admin/audit-logs/export?format=json&action=admin.test_export", nil)
	require.Equal(t, http.StatusOK, jsonW.Code)
	var exportedJSON []ext.AuditLogDTO
	require.NoError(t, json.Unmarshal(jsonW.Body.Bytes(), &exportedJSON))
	require.Len(t, exportedJSON, 1)

	// 4. Storage scrub HTTP endpoints
	oldOrphan := filepath.Join(storageRoot, "2", "http-orphan.bin")
	require.NoError(t, os.MkdirAll(filepath.Dir(oldOrphan), 0o755))
	require.NoError(t, os.WriteFile(oldOrphan, []byte("orphan"), 0o644))
	past := time.Now().Add(-30 * time.Minute)
	require.NoError(t, os.Chtimes(oldOrphan, past, past))

	scrubW := doM4AJSON(r, http.MethodPost, "/api/ext/v1/admin/storage/scrub", map[string]any{
		"policy_id":          policy.ID,
		"mode":               "repair",
		"quarantine_orphans": true,
	})
	var scrubResp struct {
		Code int             `json:"code"`
		Data ext.ScrubRunDTO `json:"data"`
	}
	require.NoError(t, json.Unmarshal(scrubW.Body.Bytes(), &scrubResp))
	require.Zero(t, scrubResp.Code)
	require.Equal(t, int64(1), scrubResp.Data.OrphanFileCount)
	require.NoFileExists(t, oldOrphan)

	runsW := doM4AJSON(r, http.MethodGet, "/api/ext/v1/admin/storage/scrub/runs", nil)
	require.Equal(t, http.StatusOK, runsW.Code)
	require.Contains(t, runsW.Body.String(), scrubResp.Data.ID)

	// 5. Prometheus /metrics auth (401 anon, 403 non-admin, 200 admin JWT, 401 wrong bearer, 200 valid bearer)
	*actorRef = nil
	anonMetrics := httptest.NewRecorder()
	r.ServeHTTP(anonMetrics, httptest.NewRequest(http.MethodGet, "/metrics", nil))
	require.Equal(t, http.StatusUnauthorized, anonMetrics.Code)

	memberTok, err := dep.TokenAuth().Issue(ctx, memberUser, nil)
	require.NoError(t, err)
	memberReq := httptest.NewRequest(http.MethodGet, "/metrics", nil)
	memberReq.Header.Set("Authorization", "Bearer "+memberTok.AccessToken)
	memberMetrics := httptest.NewRecorder()
	r.ServeHTTP(memberMetrics, memberReq)
	require.Equal(t, http.StatusForbidden, memberMetrics.Code)

	adminTok, err := dep.TokenAuth().Issue(ctx, adminUser, nil)
	require.NoError(t, err)
	adminReq := httptest.NewRequest(http.MethodGet, "/metrics", nil)
	adminReq.Header.Set("Authorization", "Bearer "+adminTok.AccessToken)
	adminMetrics := httptest.NewRecorder()
	r.ServeHTTP(adminMetrics, adminReq)
	require.Equal(t, http.StatusOK, adminMetrics.Code)
	require.Contains(t, adminMetrics.Header().Get("Content-Type"), "text/plain")
	require.Contains(t, adminMetrics.Body.String(), "pagenest_http_requests_total")

	*actorRef = adminUser
	rotW := doM4AJSON(r, http.MethodPost, "/api/ext/v1/admin/observability/metrics-token", map[string]string{"action": "rotate"})
	var rotResp struct {
		Code int                    `json:"code"`
		Data ext.MetricsTokenResult `json:"data"`
	}
	require.NoError(t, json.Unmarshal(rotW.Body.Bytes(), &rotResp))
	require.Zero(t, rotResp.Code)
	require.NotEmpty(t, rotResp.Data.Token)

	*actorRef = nil
	bearerReq := httptest.NewRequest(http.MethodGet, "/metrics", nil)
	bearerReq.Header.Set("Authorization", "Bearer "+rotResp.Data.Token)
	bearerMetrics := httptest.NewRecorder()
	r.ServeHTTP(bearerMetrics, bearerReq)
	require.Equal(t, http.StatusOK, bearerMetrics.Code)

	badBearerReq := httptest.NewRequest(http.MethodGet, "/metrics", nil)
	badBearerReq.Header.Set("Authorization", "Bearer wrong-tok")
	badBearerMetrics := httptest.NewRecorder()
	r.ServeHTTP(badBearerMetrics, badBearerReq)
	require.Equal(t, http.StatusUnauthorized, badBearerMetrics.Code)

	// 6. Observability summary & dead-letter queue retry + batch retry + delete
	t1, err := dep.DBClient().Task.Create().SetType(queue.ExplicitEntityRecycleTaskType).SetStatus(task.StatusError).
		SetCorrelationID(uuid.Must(uuid.NewV4())).
		SetUser(memberUser).SetPublicState(&types.TaskPublicState{Error: "err-1", RetryCount: 2}).Save(ctx)
	require.NoError(t, err)
	t2, err := dep.DBClient().Task.Create().SetType(queue.ExplicitEntityRecycleTaskType).SetStatus(task.StatusError).
		SetCorrelationID(uuid.Must(uuid.NewV4())).
		SetUser(memberUser).SetPublicState(&types.TaskPublicState{Error: "err-2", RetryCount: 1}).Save(ctx)
	require.NoError(t, err)

	*actorRef = adminUser
	sumW := doM4AJSON(r, http.MethodGet, "/api/ext/v1/admin/observability/summary", nil)
	require.Equal(t, http.StatusOK, sumW.Code)
	require.NotContains(t, sumW.Body.String(), rotResp.Data.Token)

	dlW := doM4AJSON(r, http.MethodGet, "/api/ext/v1/admin/observability/dead-letters", nil)
	var dlResp struct {
		Code int                        `json:"code"`
		Data ext.DeadLetterListResponse `json:"data"`
	}
	require.NoError(t, json.Unmarshal(dlW.Body.Bytes(), &dlResp))
	require.Len(t, dlResp.Data.Items, 2)

	batchW := doM4AJSON(r, http.MethodPost, "/api/ext/v1/admin/observability/dead-letters/retry-batch", map[string]any{
		"ids": []string{dlResp.Data.Items[0].ID, dlResp.Data.Items[1].ID},
	})
	var batchResp struct {
		Code int                               `json:"code"`
		Data ext.RetryDeadLettersBatchResponse `json:"data"`
	}
	require.NoError(t, json.Unmarshal(batchW.Body.Bytes(), &batchResp))
	require.Len(t, batchResp.Data.Retried, 2)

	_, err = dep.DBClient().Task.UpdateOneID(t1.ID).SetStatus(task.StatusError).Save(ctx)
	require.NoError(t, err)
	delW := doM4AJSON(r, http.MethodDelete, "/api/ext/v1/admin/observability/dead-letters/"+hashid.EncodeTaskID(dep.HashIDEncoder(), t1.ID), nil)
	require.Equal(t, http.StatusOK, delW.Code)
	_ = t2
}

type m4aCtrlStubTask struct {
	*queue.InMemoryTask
}

func (t *m4aCtrlStubTask) Do(context.Context) (task.Status, error) {
	return task.StatusCompleted, nil
}
