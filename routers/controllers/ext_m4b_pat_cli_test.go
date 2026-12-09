package controllers_test

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"mime/multipart"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"entgo.io/ent/dialect/sql"
	"github.com/wzf2000/pagenest-drive/application/dependency"
	"github.com/wzf2000/pagenest-drive/ent"
	"github.com/wzf2000/pagenest-drive/ent/user"
	"github.com/wzf2000/pagenest-drive/inventory"
	"github.com/wzf2000/pagenest-drive/inventory/types"
	"github.com/wzf2000/pagenest-drive/middleware"
	"github.com/wzf2000/pagenest-drive/pkg/audit"
	"github.com/wzf2000/pagenest-drive/pkg/auth"
	"github.com/wzf2000/pagenest-drive/pkg/boolset"
	"github.com/wzf2000/pagenest-drive/pkg/cache"
	"github.com/wzf2000/pagenest-drive/pkg/cli"
	"github.com/wzf2000/pagenest-drive/pkg/conf"
	"github.com/wzf2000/pagenest-drive/pkg/filemanager/driver"
	"github.com/wzf2000/pagenest-drive/pkg/filemanager/fs/mime"
	"github.com/wzf2000/pagenest-drive/pkg/filemanager/lock"
	"github.com/wzf2000/pagenest-drive/pkg/filemanager/manager/entitysource"
	"github.com/wzf2000/pagenest-drive/pkg/hashid"
	"github.com/wzf2000/pagenest-drive/pkg/logging"
	"github.com/wzf2000/pagenest-drive/pkg/mediameta"
	"github.com/wzf2000/pagenest-drive/pkg/pat"
	"github.com/wzf2000/pagenest-drive/pkg/queue"
	"github.com/wzf2000/pagenest-drive/pkg/request"
	"github.com/wzf2000/pagenest-drive/pkg/search"
	"github.com/wzf2000/pagenest-drive/pkg/serializer"
	"github.com/wzf2000/pagenest-drive/pkg/setting"
	"github.com/wzf2000/pagenest-drive/pkg/webhook"
	"github.com/wzf2000/pagenest-drive/routers/controllers"
	"github.com/wzf2000/pagenest-drive/service/ext"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

type m4bCtrlSettings struct {
	setting.Provider
	defaultGroup int
}

func (m4bCtrlSettings) SiteBasic(context.Context) *setting.SiteBasic {
	return &setting.SiteBasic{ID: "pagenest-ctrl-m4b", Name: "PageNest"}
}
func (m4bCtrlSettings) TokenAuth(context.Context) *setting.TokenAuth {
	return &setting.TokenAuth{AccessTokenTTL: time.Hour, RefreshTokenTTL: 24 * time.Hour}
}
func (s m4bCtrlSettings) DefaultGroup(context.Context) int         { return s.defaultGroup }
func (m4bCtrlSettings) DBFS(context.Context) *setting.DBFS         { return &setting.DBFS{MaxPageSize: 1000} }
func (m4bCtrlSettings) UploadSessionTTL(context.Context) time.Duration { return time.Hour }
func (m4bCtrlSettings) SiteURL(context.Context) *url.URL {
	u, _ := url.Parse("https://pan.example.com")
	return u
}
func (m4bCtrlSettings) EntityUrlValidDuration(context.Context) time.Duration { return time.Hour }
func (m4bCtrlSettings) EntityUrlCacheMargin(context.Context) int            { return 60 }

type m4bCtrlDep struct {
	dependency.Dep
	client       *ent.Client
	hasher       hashid.Encoder
	logger       logging.Logger
	kv           cache.Driver
	hotKV        *cache.TwoTierStore
	settings     m4bCtrlSettings
	locks        lock.LockSystem
	tokenAuth    auth.TokenAuth
	auditRec     audit.Recorder
	patTracker   *pat.UsageTracker
	searchProv   search.SearchProvider
	searchIdx    search.Indexer
	recycleQueue queue.Queue
}

func (d *m4bCtrlDep) ConfigProvider() conf.ConfigProvider { return ctrlDedupConfig{} }
func (d *m4bCtrlDep) Logger() logging.Logger              { return d.logger }
func (d *m4bCtrlDep) DBClient() *ent.Client               { return d.client }
func (d *m4bCtrlDep) KV() cache.Driver                    { return d.kv }
func (d *m4bCtrlDep) HotKV() cache.Driver                 { return d.hotKV }
func (d *m4bCtrlDep) NavigatorStateKV() cache.Driver      { return d.kv }
func (d *m4bCtrlDep) SettingProvider() setting.Provider   { return d.settings }
func (d *m4bCtrlDep) HashIDEncoder() hashid.Encoder       { return d.hasher }
func (d *m4bCtrlDep) LockSystem() lock.LockSystem         { return d.locks }
func (d *m4bCtrlDep) GeneralAuth() auth.Auth              { return auth.HMACAuth{SecretKey: []byte("ctrl-m4b-hmac")} }
func (d *m4bCtrlDep) TokenAuth() auth.TokenAuth           { return d.tokenAuth }
func (d *m4bCtrlDep) SettingClient() inventory.SettingClient {
	return inventory.NewSettingClient(d.client, d.kv)
}
func (d *m4bCtrlDep) UserClient() inventory.UserClient {
	return inventory.NewUserClient(d.client)
}
func (d *m4bCtrlDep) GroupClient() inventory.GroupClient {
	return inventory.NewGroupClient(d.client, conf.SQLiteDB, d.kv)
}
func (d *m4bCtrlDep) FileClient() inventory.FileClient {
	return inventory.NewFileClient(d.client, conf.SQLiteDB, d.hasher)
}
func (d *m4bCtrlDep) ShareClient() inventory.ShareClient {
	return inventory.NewShareClient(d.client, conf.SQLiteDB, d.hasher)
}
func (d *m4bCtrlDep) DirectLinkClient() inventory.DirectLinkClient {
	return inventory.NewDirectLinkClient(d.client, conf.SQLiteDB, d.hasher)
}
func (d *m4bCtrlDep) StoragePolicyClient() inventory.StoragePolicyClient {
	return inventory.NewStoragePolicyClient(d.client, d.kv)
}
func (d *m4bCtrlDep) TaskClient() inventory.TaskClient {
	return inventory.NewTaskClient(d.client, conf.SQLiteDB, d.hasher)
}
func (d *m4bCtrlDep) AuditLogClient() inventory.AuditLogClient {
	return inventory.NewAuditLogClient(d.client)
}
func (d *m4bCtrlDep) PATClient() inventory.PATClient {
	return inventory.NewPATClient(d.client)
}
func (d *m4bCtrlDep) PATUsageTracker() *pat.UsageTracker             { return d.patTracker }
func (d *m4bCtrlDep) AuditRecorder() audit.Recorder                  { return d.auditRec }
func (d *m4bCtrlDep) SearchProvider() search.SearchProvider          { return d.searchProv }
func (d *m4bCtrlDep) SearchIndexer() search.Indexer                  { return d.searchIdx }
func (d *m4bCtrlDep) WebhookDispatcher() webhook.Dispatcher          { return nil }
func (d *m4bCtrlDep) RequestClient(...request.Option) request.Client { return nil }
func (d *m4bCtrlDep) MediaMetaQueue(context.Context) queue.Queue     { return nil }
func (d *m4bCtrlDep) ThumbQueue(context.Context) queue.Queue         { return nil }
func (d *m4bCtrlDep) IoIntenseQueue(context.Context) queue.Queue     { return nil }
func (d *m4bCtrlDep) RemoteDownloadQueue(context.Context) queue.Queue { return nil }
func (d *m4bCtrlDep) EntityRecycleQueue(context.Context) queue.Queue { return d.recycleQueue }
func (d *m4bCtrlDep) MediaMetaExtractor(context.Context) mediameta.Extractor {
	return m4bCtrlNoopExtractor{}
}
func (d *m4bCtrlDep) MimeDetector(context.Context) mime.MimeDetector {
	return m4bCtrlNoopMime{}
}
func (d *m4bCtrlDep) ForkWithLogger(ctx context.Context, _ logging.Logger) context.Context {
	return context.WithValue(ctx, dependency.DepCtx{}, d)
}

type m4bCtrlNoopExtractor struct{}

func (m4bCtrlNoopExtractor) Exts() []string { return nil }
func (m4bCtrlNoopExtractor) Extract(context.Context, string, entitysource.EntitySource) ([]driver.MediaMeta, error) {
	return nil, nil
}

type m4bCtrlNoopMime struct{}

func (m4bCtrlNoopMime) TypeByName(string) string { return "" }

func setupM4BHTTPFixture(t *testing.T) (*m4bCtrlDep, *gin.Engine, *ent.User, *ent.User) {
	t.Helper()
	gin.SetMode(gin.TestMode)
	ctx := context.Background()
	dir := t.TempDir()
	storageRoot := filepath.Join(dir, "uploads")
	require.NoError(t, os.MkdirAll(storageRoot, 0o755))

	drv, err := sql.Open("sqlite3", filepath.Join(dir, "ctrl-m4b.db"))
	require.NoError(t, err)
	drv.DB().SetMaxOpenConns(1)
	client := ent.NewClient(ent.Driver(drv))
	t.Cleanup(func() { _ = client.Close() })
	require.NoError(t, client.Schema.Create(ctx))
	require.NoError(t, inventory.EnsureSearchSchemaExtensions(ctx, logging.NewConsoleLogger(logging.LevelError), client))

	policy, err := client.StoragePolicy.Create().
		SetName("ctrl-m4b-local").
		SetType(types.PolicyTypeLocal).
		SetDirNameRule(filepath.Join(storageRoot, "{uid}")).
		SetFileNameRule("{uuid}_{originname}").
		SetSettings(&types.PolicySetting{}).
		Save(ctx)
	require.NoError(t, err)

	adminPerms := &boolset.BooleanSet{}
	boolset.Sets(map[types.GroupPermission]bool{
		types.GroupPermissionIsAdmin: true,
		types.GroupPermissionShare:   true,
	}, adminPerms)
	adminGroup, err := client.Group.Create().
		SetName("admins").SetMaxStorage(1024 * 1024).SetPermissions(adminPerms).SetSettings(&types.GroupSetting{MaxWalkedFiles: 10000}).SetStoragePolicyID(policy.ID).Save(ctx)
	require.NoError(t, err)

	memberPerms := &boolset.BooleanSet{}
	boolset.Sets(map[types.GroupPermission]bool{
		types.GroupPermissionShare: true,
	}, memberPerms)
	memberGroup, err := client.Group.Create().
		SetName("members").SetMaxStorage(1024 * 1024).SetPermissions(memberPerms).SetSettings(&types.GroupSetting{MaxWalkedFiles: 10000}).SetStoragePolicyID(policy.ID).Save(ctx)
	require.NoError(t, err)

	_, err = client.Group.Create().
		SetName("anonymous").SetMaxStorage(0).SetPermissions(&boolset.BooleanSet{}).Save(ctx)
	require.NoError(t, err)

	adminUser, err := client.User.Create().
		SetEmail("admin@example.test").SetNick("admin").SetStatus(user.StatusActive).SetGroup(adminGroup).Save(ctx)
	require.NoError(t, err)
	adminUser.Edges.Group = adminGroup

	memberUser, err := client.User.Create().
		SetEmail("member@example.test").SetNick("member").SetStatus(user.StatusActive).SetGroup(memberGroup).Save(ctx)
	require.NoError(t, err)
	memberUser.Edges.Group = memberGroup

	hasher, err := hashid.New("ctrl-m4b-salt")
	require.NoError(t, err)
	logger := logging.NewConsoleLogger(logging.LevelError)
	kv := cache.NewMemoStore("", logger)
	hotKV := cache.NewTwoTierStore(kv, cache.WithL1MaxEntries(64), cache.WithL1TTL(time.Minute))
	settings := m4bCtrlSettings{defaultGroup: memberGroup.ID}
	auditRec := audit.NewRecorder(inventory.NewAuditLogClient(client), logger)
	t.Cleanup(func() { auditRec.Shutdown(context.Background()) })

	fileClient := inventory.NewFileClient(client, conf.SQLiteDB, hasher)
	userClient := inventory.NewUserClient(client)
	searchProv := search.NewProvider(ctx, client, fileClient, conf.SQLiteDB, logger)
	tracker := pat.NewUsageTracker(inventory.NewPATClient(client), 60*time.Second)
	t.Cleanup(func() { tracker.Shutdown(context.Background()) })

	dep := &m4bCtrlDep{
		client:     client,
		hasher:     hasher,
		logger:     logger,
		kv:         kv,
		hotKV:      hotKV,
		settings:   settings,
		locks:      lock.NewMemLS(hasher, logger),
		tokenAuth:  auth.NewTokenAuth(hasher, settings, []byte("ctrl-m4b-jwt"), userClient, logger, kv),
		auditRec:   auditRec,
		patTracker: tracker,
		searchProv: searchProv,
	}
	dep.searchIdx = search.NewIndexer(client, fileClient, userClient, searchProv, search.DefaultContentOpener(dep), conf.SQLiteDB, logger)
	t.Cleanup(func() { dep.searchIdx.Shutdown(context.Background()) })
	dep.recycleQueue = queue.New(logger, dep.TaskClient(), queue.NewTaskRegistry(), dep, queue.WithWorkerCount(1))
	t.Cleanup(func() { dep.recycleQueue.Shutdown() })

	r := gin.New()
	r.ContextWithFallback = true
	r.Use(middleware.InitializeHandling(dep))

	v4Admin := r.Group("/api/v4", middleware.RejectPATOnPrefixes("/api/v4/admin"), middleware.CurrentUser(), middleware.LoginRequired())
	v4Admin.Group("admin", middleware.RejectPAT(), middleware.IsAdmin()).GET("summary", func(c *gin.Context) {
		c.JSON(http.StatusOK, serializer.Response{Data: "ok"})
	})

	extSession := r.Group("/api/ext/v1",
		middleware.RejectPATOnPrefixes("/api/ext/v1/admin", "/api/ext/v1/tokens"),
		middleware.CurrentUser(),
		middleware.LoginRequired(),
	)
	extSession.Group("admin", middleware.RejectPAT(), middleware.IsAdmin()).GET("audit-logs", controllers.EXTAdminListAuditLogs)
	tokens := extSession.Group("tokens", middleware.RejectPAT())
	{
		tokens.GET("", controllers.EXTListPATs)
		tokens.POST("", controllers.EXTCreatePAT)
		tokens.DELETE(":id", controllers.EXTRevokePAT)
		tokens.GET("scopes", controllers.EXTListPATScopes)
	}

	extPAT := r.Group("/api/ext/v1",
		middleware.RejectPATOnPrefixes("/api/ext/v1/admin", "/api/ext/v1/tokens"),
		middleware.AuthenticatePATIfPresent(dep),
		middleware.CurrentUser(),
		middleware.LoginRequired(),
	)
	extPAT.Group("search", middleware.RequirePATScope(pat.ScopeSearchRead)).GET("fulltext", controllers.EXTFullTextSearch)
	cli := extPAT.Group("cli")
	{
		cli.GET("whoami", controllers.EXTCLIWhoAmI)
		cli.GET("ls", middleware.RequirePATScope(pat.ScopeFilesRead), controllers.EXTCLILs)
		cli.POST("mkdir", middleware.RequirePATScope(pat.ScopeFilesWrite), controllers.EXTCLIMkdir)
		cli.POST("upload", middleware.RequirePATScope(pat.ScopeFilesWrite), controllers.EXTCLIUpload)
		cli.GET("download", middleware.RequirePATScope(pat.ScopeFilesRead), controllers.EXTCLIDownload)
		cli.DELETE("rm", middleware.RequirePATScope(pat.ScopeFilesDelete), controllers.EXTCLIRm)
		cli.POST("share", middleware.RequirePATScope(pat.ScopeSharesWrite), controllers.EXTCLIShare)
	}

	return dep, r, adminUser, memberUser
}

func doBearerJSON(r *gin.Engine, method, path, bearer string, body any) *httptest.ResponseRecorder {
	var buf io.Reader
	if body != nil {
		raw, _ := json.Marshal(body)
		buf = bytes.NewReader(raw)
	}
	req := httptest.NewRequest(method, path, buf)
	req.Header.Set("Content-Type", "application/json")
	if bearer != "" {
		req.Header.Set("Authorization", "Bearer "+bearer)
	}
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	return w
}

func TestHTTP_PATSecurityIsolationAndCLIEndpoints(t *testing.T) {
	dep, r, adminUser, memberUser := setupM4BHTTPFixture(t)
	ctx := context.Background()

	adminJWT, err := dep.TokenAuth().Issue(ctx, adminUser, nil)
	require.NoError(t, err)
	memberJWT, err := dep.TokenAuth().Issue(ctx, memberUser, nil)
	require.NoError(t, err)

	// 1. Session creates fine-grained PAT for admin user (used to verify admin PAT still cannot access admin/token routes).
	w := doBearerJSON(r, http.MethodGet, "/api/ext/v1/tokens/scopes", memberJWT.AccessToken, nil)
	require.Equal(t, http.StatusOK, w.Code)
	require.Contains(t, w.Body.String(), "files:read")
	require.Contains(t, w.Body.String(), "requests:write")

	createAdminW := doBearerJSON(r, http.MethodPost, "/api/ext/v1/tokens", adminJWT.AccessToken, map[string]any{
		"name":            "Admin Scoped PAT",
		"scopes":          []string{"files:read"},
		"path_prefix":     "/",
		"expires_in_days": 7,
	})
	require.Equal(t, http.StatusOK, createAdminW.Code)
	var adminPatResp struct {
		Code int                   `json:"code"`
		Data ext.CreatePATResponse `json:"data"`
	}
	require.NoError(t, json.Unmarshal(createAdminW.Body.Bytes(), &adminPatResp))
	require.Equal(t, 0, adminPatResp.Code)
	adminPAT := adminPatResp.Data.PlainToken
	require.True(t, strings.HasPrefix(adminPAT, "pn_pat_"))

	// Defense-in-depth: PAT is strictly forbidden from /api/v4/admin/*, /api/ext/v1/admin/*, and /api/ext/v1/tokens*.
	for _, tc := range []struct {
		method string
		path   string
	}{
		{http.MethodGet, "/api/v4/admin/summary"},
		{http.MethodGet, "/api/ext/v1/admin/audit-logs"},
		{http.MethodGet, "/api/ext/v1/tokens"},
		{http.MethodPost, "/api/ext/v1/tokens"},
		{http.MethodDelete, "/api/ext/v1/tokens/" + adminPatResp.Data.Token.ID},
	} {
		bw := doBearerJSON(r, tc.method, tc.path, adminPAT, map[string]any{"name": "x", "scopes": []string{"files:read"}})
		require.Equal(t, http.StatusForbidden, bw.Code, "expected 403 for PAT on %s %s", tc.method, tc.path)
	}

	// 2. Member creates a directory-sandboxed PAT at /projects/doc (must NOT match /projects/docs).
	createMemberW := doBearerJSON(r, http.MethodPost, "/api/ext/v1/tokens", memberJWT.AccessToken, map[string]any{
		"name":        "Docs CLI",
		"scopes":      []string{"files:read", "files:write", "files:delete", "shares:write", "search:read"},
		"path_prefix": "/projects/doc",
	})
	require.Equal(t, http.StatusOK, createMemberW.Code)
	var memberPatResp struct {
		Code int                   `json:"code"`
		Data ext.CreatePATResponse `json:"data"`
	}
	require.NoError(t, json.Unmarshal(createMemberW.Body.Bytes(), &memberPatResp))
	memberPAT := memberPatResp.Data.PlainToken

	// Listed tokens must never leak plain_token or token_hash.
	listW := doBearerJSON(r, http.MethodGet, "/api/ext/v1/tokens", memberJWT.AccessToken, nil)
	require.Equal(t, http.StatusOK, listW.Code)
	require.NotContains(t, listW.Body.String(), memberPAT)
	require.NotContains(t, listW.Body.String(), pat.HashToken(memberPAT))

	// 3. whoami works with PAT and flushes last_used_at.
	whoW := doBearerJSON(r, http.MethodGet, "/api/ext/v1/cli/whoami", memberPAT, nil)
	require.Equal(t, http.StatusOK, whoW.Code)
	require.Contains(t, whoW.Body.String(), `"auth_type":"pat"`)
	require.Contains(t, whoW.Body.String(), `"path_prefix":"/projects/doc"`)
	require.NoError(t, dep.PATUsageTracker().Flush(ctx))

	// 4. Directory boundary enforcement: /projects/docs & traversal attempts return 403.
	for _, badPath := range []string{
		"/projects/docs",
		"/projects/docs/secret.txt",
		"/projects/doc/../docs/secret.txt",
		"/",
	} {
		lw := doBearerJSON(r, http.MethodGet, "/api/ext/v1/cli/ls?path="+url.QueryEscape(badPath), memberPAT, nil)
		require.Equal(t, http.StatusForbidden, lw.Code, "expected 403 for path %q", badPath)
	}

	// 5. Mkdir & Multipart upload & Instant Dedup & Streaming Overwrite inside /projects/doc.
	mkW := doBearerJSON(r, http.MethodPost, "/api/ext/v1/cli/mkdir", memberPAT, map[string]any{
		"path":    "/projects/doc/nested",
		"parents": true,
	})
	require.Equal(t, http.StatusOK, mkW.Code)

	body1 := []byte("hello pagenest cli world")
	sum1 := sha256.Sum256(body1)
	hex1 := hex.EncodeToString(sum1[:])

	var mpBuf bytes.Buffer
	mw := multipart.NewWriter(&mpBuf)
	fw, err := mw.CreateFormFile("file", "note.txt")
	require.NoError(t, err)
	_, err = fw.Write(body1)
	require.NoError(t, err)
	require.NoError(t, mw.Close())

	upReq := httptest.NewRequest(http.MethodPost, "/api/ext/v1/cli/upload?dir=/projects/doc/nested", &mpBuf)
	upReq.Header.Set("Content-Type", mw.FormDataContentType())
	upReq.Header.Set("Authorization", "Bearer "+memberPAT)
	upW := httptest.NewRecorder()
	r.ServeHTTP(upW, upReq)
	require.Equal(t, http.StatusOK, upW.Code)
	require.Contains(t, upW.Body.String(), hex1)

	// Streaming upload with matching SHA-256 triggers instant deduplication.
	streamReq := httptest.NewRequest(http.MethodPost, "/api/ext/v1/cli/upload?path=/projects/doc/nested/note2.txt&sha256="+hex1, bytes.NewReader(body1))
	streamReq.Header.Set("Content-Type", "application/octet-stream")
	streamReq.Header.Set("Authorization", "Bearer "+memberPAT)
	streamW := httptest.NewRecorder()
	r.ServeHTTP(streamW, streamReq)
	require.Equal(t, http.StatusOK, streamW.Code)
	require.Contains(t, streamW.Body.String(), `"deduplicated":true`)

	// Streaming upload without overwrite fails 409; with overwrite=true updates file.
	conflictReq := httptest.NewRequest(http.MethodPost, "/api/ext/v1/cli/upload?path=/projects/doc/nested/note.txt", strings.NewReader("v2"))
	conflictReq.Header.Set("Authorization", "Bearer "+memberPAT)
	conflictW := httptest.NewRecorder()
	r.ServeHTTP(conflictW, conflictReq)
	require.Equal(t, http.StatusConflict, conflictW.Code)

	overReq := httptest.NewRequest(http.MethodPost, "/api/ext/v1/cli/upload?path=/projects/doc/nested/note.txt&overwrite=true", strings.NewReader("v2 content"))
	overReq.Header.Set("Authorization", "Bearer "+memberPAT)
	overW := httptest.NewRecorder()
	r.ServeHTTP(overW, overReq)
	require.Equal(t, http.StatusOK, overW.Code)

	// Download matches updated content.
	dlW := doBearerJSON(r, http.MethodGet, "/api/ext/v1/cli/download?path=/projects/doc/nested/note.txt", memberPAT, nil)
	require.Equal(t, http.StatusOK, dlW.Code)
	require.Equal(t, "v2 content", dlW.Body.String())

	// 6. Scope check: adminPAT only has files:read -> 403 on write/delete/share/search.
	require.Equal(t, http.StatusForbidden, doBearerJSON(r, http.MethodPost, "/api/ext/v1/cli/mkdir", adminPAT, map[string]any{"path": "/x"}).Code)
	require.Equal(t, http.StatusForbidden, doBearerJSON(r, http.MethodDelete, "/api/ext/v1/cli/rm?path=/x", adminPAT, nil).Code)
	require.Equal(t, http.StatusForbidden, doBearerJSON(r, http.MethodPost, "/api/ext/v1/cli/share", adminPAT, map[string]any{"path": "/x"}).Code)
	require.Equal(t, http.StatusForbidden, doBearerJSON(r, http.MethodGet, "/api/ext/v1/search/fulltext?q=v2", adminPAT, nil).Code)

	// 7. Fulltext search works with search:read and filters out-of-prefix files.
	outReq := httptest.NewRequest(http.MethodPost, "/api/ext/v1/cli/upload?path=/projects/docs/hidden.txt", strings.NewReader("pagenest outside prefix"))
	outReq.Header.Set("Authorization", "Bearer "+memberJWT.AccessToken)
	outW := httptest.NewRecorder()
	r.ServeHTTP(outW, outReq)
	require.Equal(t, http.StatusOK, outW.Code)
	require.Eventually(t, func() bool {
		st, stErr := dep.SearchIndexer().Stats(ctx, memberUser.ID)
		return stErr == nil && st.IndexedCount >= 3
	}, 5*time.Second, 50*time.Millisecond)

	searchW := doBearerJSON(r, http.MethodGet, "/api/ext/v1/search/fulltext?q=pagenest", memberPAT, nil)
	require.Equal(t, http.StatusOK, searchW.Code)
	require.NotContains(t, searchW.Body.String(), "hidden.txt")
	require.Contains(t, searchW.Body.String(), "note2.txt")

	// 8. Share and rm work with PAT.
	shareW := doBearerJSON(r, http.MethodPost, "/api/ext/v1/cli/share", memberPAT, map[string]any{
		"path":          "/projects/doc/nested/note.txt",
		"delivery_mode": "reading",
	})
	require.Equal(t, http.StatusOK, shareW.Code)
	require.Contains(t, shareW.Body.String(), "https://pan.example.com/s/")

	rmW := doBearerJSON(r, http.MethodDelete, "/api/ext/v1/cli/rm?path=/projects/doc/nested/note2.txt&permanent=true", memberPAT, nil)
	require.Equal(t, http.StatusOK, rmW.Code, rmW.Body.String())

	// 9. Revoked PAT -> 401; expired PAT -> 401; banned user PAT -> 401.
	revW := doBearerJSON(r, http.MethodDelete, "/api/ext/v1/tokens/"+memberPatResp.Data.Token.ID, memberJWT.AccessToken, nil)
	require.Equal(t, http.StatusOK, revW.Code)
	require.Equal(t, http.StatusUnauthorized, doBearerJSON(r, http.MethodGet, "/api/ext/v1/cli/whoami", memberPAT, nil).Code)

	// Create an already-expired token directly via inventory to test expiry enforcement.
	expGen, err := pat.GenerateToken()
	require.NoError(t, err)
	past := time.Now().UTC().Add(-time.Minute)
	_, err = dep.PATClient().Create(ctx, &inventory.CreatePATParams{
		UserID:      memberUser.ID,
		Name:        "Expired",
		TokenPrefix: expGen.TokenPrefix,
		TokenHash:   expGen.TokenHash,
		Scopes:      []string{"files:read"},
		PathPrefix:  "/",
		ExpiresAt:   &past,
	})
	require.NoError(t, err)
	require.Equal(t, http.StatusUnauthorized, doBearerJSON(r, http.MethodGet, "/api/ext/v1/cli/whoami", expGen.PlainToken, nil).Code)

	// Banned user check on adminPAT.
	require.NoError(t, dep.client.User.UpdateOneID(adminUser.ID).SetStatus(user.StatusManualBanned).Exec(ctx))
	require.Equal(t, http.StatusUnauthorized, doBearerJSON(r, http.MethodGet, "/api/ext/v1/cli/whoami", adminPAT, nil).Code)
}

type ctrlPipeListener struct {
	conns  chan net.Conn
	closed chan struct{}
	once   sync.Once
}

func (l *ctrlPipeListener) Accept() (net.Conn, error) {
	select {
	case c := <-l.conns:
		return c, nil
	case <-l.closed:
		return nil, net.ErrClosed
	}
}

func (l *ctrlPipeListener) Close() error {
	l.once.Do(func() { close(l.closed) })
	return nil
}

func (l *ctrlPipeListener) Addr() net.Addr {
	return &net.TCPAddr{IP: net.IPv4(127, 0, 0, 1), Port: 80}
}

func (l *ctrlPipeListener) DialContext(ctx context.Context, _, _ string) (net.Conn, error) {
	clientConn, serverConn := net.Pipe()
	select {
	case l.conns <- serverConn:
		return clientConn, nil
	case <-l.closed:
		_ = clientConn.Close()
		_ = serverConn.Close()
		return nil, net.ErrClosed
	case <-ctx.Done():
		_ = clientConn.Close()
		_ = serverConn.Close()
		return nil, ctx.Err()
	}
}

func TestHTTP_RealCLIClientAndSyncAgainstGinEngine(t *testing.T) {
	dep, r, _, memberUser := setupM4BHTTPFixture(t)
	ctx := context.Background()

	memberJWT, err := dep.TokenAuth().Issue(ctx, memberUser, nil)
	require.NoError(t, err)

	createW := doBearerJSON(r, http.MethodPost, "/api/ext/v1/tokens", memberJWT.AccessToken, map[string]any{
		"name":        "Real Sync Token",
		"scopes":      []string{"files:read", "files:write", "files:delete", "shares:write", "search:read"},
		"path_prefix": "/workspace",
	})
	require.Equal(t, http.StatusOK, createW.Code)
	var patResp struct {
		Code int                   `json:"code"`
		Data ext.CreatePATResponse `json:"data"`
	}
	require.NoError(t, json.Unmarshal(createW.Body.Bytes(), &patResp))

	ln := &ctrlPipeListener{conns: make(chan net.Conn, 16), closed: make(chan struct{})}
	ts := httptest.NewUnstartedServer(r)
	ts.Listener = ln
	ts.Start()
	defer ts.Close()

	httpClient := &http.Client{Transport: &http.Transport{DialContext: ln.DialContext}}
	client, err := cli.NewClient("http://127.0.0.1:80", patResp.Data.PlainToken, httpClient)
	require.NoError(t, err)

	localDir := t.TempDir()
	require.NoError(t, os.MkdirAll(filepath.Join(localDir, "docs"), 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(localDir, "docs", "intro.md"), []byte("PageNest Sync V1"), 0o644))
	require.NoError(t, os.WriteFile(filepath.Join(localDir, "extra.txt"), []byte("keep me"), 0o644))

	// First sync creates /workspace + /workspace/docs and uploads both files.
	rep1, err := cli.Sync(ctx, client, cli.SyncOptions{LocalDir: localDir, RemoteDir: "/workspace"})
	require.NoError(t, err)
	require.Equal(t, 2, rep1.CreatedDirs)
	require.Equal(t, 2, rep1.Uploaded)

	// Second sync skips both identical files by size + SHA-256!
	rep2, err := cli.Sync(ctx, client, cli.SyncOptions{LocalDir: localDir, RemoteDir: "/workspace"})
	require.NoError(t, err)
	require.Equal(t, 0, rep2.Uploaded)
	require.Equal(t, 2, rep2.Skipped)

	// Modify intro.md, remove extra.txt locally, sync with --delete.
	require.NoError(t, os.WriteFile(filepath.Join(localDir, "docs", "intro.md"), []byte("PageNest Sync V2"), 0o644))
	require.NoError(t, os.Remove(filepath.Join(localDir, "extra.txt")))
	rep3, err := cli.Sync(ctx, client, cli.SyncOptions{LocalDir: localDir, RemoteDir: "/workspace", Delete: true})
	require.NoError(t, err)
	require.Equal(t, 1, rep3.Uploaded)
	require.Equal(t, 0, rep3.Skipped)
	require.Equal(t, 1, rep3.Deleted)

	var dlOut bytes.Buffer
	_, _, err = client.Download(ctx, "/workspace/docs/intro.md", "-", &dlOut)
	require.NoError(t, err)
	require.Equal(t, "PageNest Sync V2", dlOut.String())
}
