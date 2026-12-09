package controllers_test

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"mime/multipart"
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
	"github.com/wzf2000/pagenest-drive/ent/webhookdelivery"
	"github.com/wzf2000/pagenest-drive/inventory"
	"github.com/wzf2000/pagenest-drive/inventory/types"
	"github.com/wzf2000/pagenest-drive/middleware"
	"github.com/wzf2000/pagenest-drive/pkg/audit"
	"github.com/wzf2000/pagenest-drive/pkg/auth"
	"github.com/wzf2000/pagenest-drive/pkg/boolset"
	"github.com/wzf2000/pagenest-drive/pkg/cache"
	"github.com/wzf2000/pagenest-drive/pkg/conf"
	"github.com/wzf2000/pagenest-drive/pkg/email"
	"github.com/wzf2000/pagenest-drive/pkg/filemanager/fs"
	"github.com/wzf2000/pagenest-drive/pkg/filemanager/fs/mime"
	"github.com/wzf2000/pagenest-drive/pkg/filemanager/lock"
	"github.com/wzf2000/pagenest-drive/pkg/filemanager/manager"
	"github.com/wzf2000/pagenest-drive/pkg/hashid"
	"github.com/wzf2000/pagenest-drive/pkg/logging"
	"github.com/wzf2000/pagenest-drive/pkg/mediameta"
	"github.com/wzf2000/pagenest-drive/pkg/metrics"
	"github.com/wzf2000/pagenest-drive/pkg/queue"
	"github.com/wzf2000/pagenest-drive/pkg/request"
	"github.com/wzf2000/pagenest-drive/pkg/search"
	"github.com/wzf2000/pagenest-drive/pkg/serializer"
	"github.com/wzf2000/pagenest-drive/pkg/setting"
	"github.com/wzf2000/pagenest-drive/pkg/webhook"
	"github.com/wzf2000/pagenest-drive/routers/controllers"
	"github.com/wzf2000/pagenest-drive/service/explorer"
	"github.com/wzf2000/pagenest-drive/service/ext"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

type extTestSettings struct{ setting.Provider }

func (extTestSettings) DBFS(context.Context) *setting.DBFS {
	return &setting.DBFS{MaxPageSize: 1000}
}
func (extTestSettings) UploadSessionTTL(context.Context) time.Duration { return time.Hour }
func (extTestSettings) SiteURL(context.Context) *url.URL {
	u, _ := url.Parse("https://example.com")
	return u
}
func (extTestSettings) EntityUrlValidDuration(context.Context) time.Duration { return time.Hour }
func (extTestSettings) EntityUrlCacheMargin(context.Context) int            { return 60 }

type extNoopExtractor struct{ mediameta.Extractor }

func (extNoopExtractor) Exts() []string { return nil }

type extStaticMimeDetector struct{}

func (extStaticMimeDetector) TypeByName(string) string { return "application/octet-stream" }

type extRoundTripFunc func(*http.Request) (*http.Response, error)

func (f extRoundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) {
	return f(r)
}

type extTestDep struct {
	dependency.Dep
	client     *ent.Client
	hasher     hashid.Encoder
	logger     logging.Logger
	kv         cache.Driver
	locks      lock.LockSystem
	dispatcher webhook.Dispatcher
	emailCli   email.Driver
}

func (d *extTestDep) ConfigProvider() conf.ConfigProvider { return ctrlDedupConfig{} }
func (d *extTestDep) Logger() logging.Logger              { return d.logger }
func (d *extTestDep) DBClient() *ent.Client               { return d.client }
func (d *extTestDep) KV() cache.Driver                    { return d.kv }
func (d *extTestDep) NavigatorStateKV() cache.Driver      { return d.kv }
func (d *extTestDep) SettingProvider() setting.Provider   { return extTestSettings{} }
func (d *extTestDep) HashIDEncoder() hashid.Encoder       { return d.hasher }
func (d *extTestDep) LockSystem() lock.LockSystem         { return d.locks }
func (d *extTestDep) GeneralAuth() auth.Auth {
	return auth.HMACAuth{SecretKey: []byte("example-hmac-secret")}
}
func (d *extTestDep) ShareClient() inventory.ShareClient {
	return inventory.NewShareClient(d.client, conf.SQLiteDB, d.hasher)
}
func (d *extTestDep) DirectLinkClient() inventory.DirectLinkClient {
	return inventory.NewDirectLinkClient(d.client, conf.SQLiteDB, d.hasher)
}
func (d *extTestDep) FileClient() inventory.FileClient {
	return inventory.NewFileClient(d.client, conf.SQLiteDB, d.hasher)
}
func (d *extTestDep) UserClient() inventory.UserClient {
	return inventory.NewUserClient(d.client)
}
func (d *extTestDep) StoragePolicyClient() inventory.StoragePolicyClient {
	return inventory.NewStoragePolicyClient(d.client, d.kv)
}
func (d *extTestDep) TaskClient() inventory.TaskClient {
	return inventory.NewTaskClient(d.client, conf.SQLiteDB, d.hasher)
}
func (d *extTestDep) FileRequestClient() inventory.FileRequestClient {
	return inventory.NewFileRequestClient(d.client, conf.SQLiteDB, d.hasher)
}
func (d *extTestDep) WebhookClient() inventory.WebhookClient {
	return inventory.NewWebhookClient(d.client)
}
func (d *extTestDep) WebhookDispatcher() webhook.Dispatcher { return d.dispatcher }
func (d *extTestDep) SmartViewClient() inventory.SmartViewClient {
	return inventory.NewSmartViewClient(d.client)
}
func (d *extTestDep) SpaceClient() inventory.SpaceClient {
	return inventory.NewSpaceClient(d.client, conf.SQLiteDB)
}
func (d *extTestDep) ShareAccessLogClient() inventory.ShareAccessLogClient {
	return inventory.NewShareAccessLogClient(d.client, conf.SQLiteDB)
}
func (d *extTestDep) SettingClient() inventory.SettingClient {
	return inventory.NewSettingClient(d.client, d.kv)
}
func (d *extTestDep) EmailClient(context.Context) email.Driver { return d.emailCli }
func (d *extTestDep) SearchProvider() search.SearchProvider { return nil }
func (d *extTestDep) SearchIndexer() search.Indexer         { return nil }
func (d *extTestDep) AuditRecorder() audit.Recorder         { return nil }
func (d *extTestDep) MetricsRegistry() *metrics.Registry    { return nil }
func (d *extTestDep) MediaMetaExtractor(context.Context) mediameta.Extractor {
	return extNoopExtractor{}
}
func (d *extTestDep) EntityRecycleQueue(context.Context) queue.Queue { return nil }
func (d *extTestDep) RequestClient(...request.Option) request.Client { return nil }
func (d *extTestDep) MimeDetector(context.Context) mime.MimeDetector {
	return extStaticMimeDetector{}
}
func (d *extTestDep) ForkWithLogger(ctx context.Context, _ logging.Logger) context.Context {
	return context.WithValue(ctx, dependency.DepCtx{}, d)
}

type recordedWebhookCall struct {
	Event     string
	Delivery  string
	Signature string
	Body      []byte
}

func setupExtHTTPFixture(t *testing.T) (*extTestDep, *gin.Engine, **ent.User, *ent.User, *ent.User, *ent.User, *[]recordedWebhookCall, *sync.Mutex) {
	t.Helper()
	gin.SetMode(gin.TestMode)
	ctx := context.Background()
	dir := t.TempDir()
	storageDir := filepath.Join(dir, "uploads")
	require.NoError(t, os.MkdirAll(storageDir, 0o755))

	drv, err := sql.Open("sqlite3", filepath.Join(dir, "ext.db"))
	require.NoError(t, err)
	drv.DB().SetMaxOpenConns(1)
	client := ent.NewClient(ent.Driver(drv))
	t.Cleanup(func() { _ = client.Close() })
	require.NoError(t, client.Schema.Create(ctx))

	policy, err := client.StoragePolicy.Create().
		SetName("local-ext").
		SetType(types.PolicyTypeLocal).
		SetDirNameRule(filepath.Join(storageDir, "{uid}")).
		SetFileNameRule("{randomkey8}_{originname}").
		SetSettings(&types.PolicySetting{}).
		Save(ctx)
	require.NoError(t, err)

	adminPerms := &boolset.BooleanSet{}
	boolset.Sets(map[types.GroupPermission]bool{
		types.GroupPermissionIsAdmin:       true,
		types.GroupPermissionShare:         true,
		types.GroupPermissionShareDownload: true,
	}, adminPerms)
	adminGroup, err := client.Group.Create().
		SetName("admins").
		SetMaxStorage(1024 * 1024).
		SetPermissions(adminPerms).
		SetStoragePolicyID(policy.ID).
		Save(ctx)
	require.NoError(t, err)

	userPerms := &boolset.BooleanSet{}
	boolset.Sets(map[types.GroupPermission]bool{
		types.GroupPermissionShare:         true,
		types.GroupPermissionShareDownload: true,
	}, userPerms)
	userGroup, err := client.Group.Create().
		SetName("members").
		SetMaxStorage(500). // Tight 500-byte quota to verify quota checks and quota.warning.
		SetPermissions(userPerms).
		SetStoragePolicyID(policy.ID).
		Save(ctx)
	require.NoError(t, err)

	adminUser, err := client.User.Create().
		SetEmail("admin@example.com").
		SetNick("admin").
		SetStatus(user.StatusActive).
		SetGroup(adminGroup).
		Save(ctx)
	require.NoError(t, err)
	adminUser.Edges.Group = adminGroup

	ownerUser, err := client.User.Create().
		SetEmail("owner@example.com").
		SetNick("owner").
		SetStatus(user.StatusActive).
		SetGroup(userGroup).
		Save(ctx)
	require.NoError(t, err)
	ownerUser.Edges.Group = userGroup

	otherUser, err := client.User.Create().
		SetEmail("other@example.com").
		SetNick("other").
		SetStatus(user.StatusActive).
		SetGroup(userGroup).
		Save(ctx)
	require.NoError(t, err)
	otherUser.Edges.Group = userGroup

	ownerRoot, err := client.File.Create().
		SetName("").
		SetType(int(types.FileTypeFolder)).
		SetOwner(ownerUser).
		Save(ctx)
	require.NoError(t, err)

	inboxFolder, err := client.File.Create().
		SetName("Inbox").
		SetType(int(types.FileTypeFolder)).
		SetOwner(ownerUser).
		SetParent(ownerRoot).
		Save(ctx)
	require.NoError(t, err)

	// Pre-populate an existing secret file inside Inbox to prove write-only isolation.
	fc := inventory.NewFileClient(client, conf.SQLiteDB, nil)
	_, _, _, err = fc.CreateFile(ctx, inboxFolder, &inventory.CreateFileParameters{
		FileType:        types.FileTypeFile,
		Name:            "existing-confidential.txt",
		StoragePolicyID: policy.ID,
		EntityParameters: &inventory.EntityParameters{
			EntityType: types.EntityTypeVersion,
			Source:     filepath.Join(storageDir, "seed.txt"),
			Size:       10,
			Importing:  true,
		},
	})
	require.NoError(t, err)

	hasher, err := hashid.New("unit-ext-test-salt")
	require.NoError(t, err)
	logger := logging.NewConsoleLogger(logging.LevelError)
	kv := cache.NewMemoStore("", logger)

	var callsMu sync.Mutex
	var calls []recordedWebhookCall
	mockHTTP := &http.Client{
		Timeout: 2 * time.Second,
		Transport: extRoundTripFunc(func(r *http.Request) (*http.Response, error) {
			b, _ := io.ReadAll(r.Body)
			callsMu.Lock()
			calls = append(calls, recordedWebhookCall{
				Event:     r.Header.Get(webhook.EventHeader),
				Delivery:  r.Header.Get(webhook.DeliveryHeader),
				Signature: r.Header.Get(webhook.SignatureHeader),
				Body:      b,
			})
			callsMu.Unlock()
			return &http.Response{
				StatusCode: http.StatusOK,
				Body:       io.NopCloser(bytes.NewBufferString(`{"received":true}`)),
				Header:     make(http.Header),
			}, nil
		}),
	}

	whClient := inventory.NewWebhookClient(client)
	dispatcher := webhook.NewDispatcher(
		whClient,
		logger,
		webhook.WithWorkerCount(2),
		webhook.WithBaseBackoff(5*time.Millisecond),
		webhook.WithMaxBackoff(15*time.Millisecond),
		webhook.WithHTTPClient(mockHTTP),
		webhook.WithSiteURLProvider(func(context.Context) string { return "https://example.com" }),
	)
	t.Cleanup(func() { dispatcher.Shutdown(context.Background()) })

	dep := &extTestDep{
		client:     client,
		hasher:     hasher,
		logger:     logger,
		kv:         kv,
		locks:      lock.NewMemLS(hasher, logger),
		dispatcher: dispatcher,
	}

	var currentActor *ent.User
	r := gin.New()
	r.ContextWithFallback = true
	r.Use(func(c *gin.Context) {
		reqCtx := context.WithValue(c.Request.Context(), dependency.DepCtx{}, dep)
		reqCtx = context.WithValue(reqCtx, logging.LoggerCtx{}, logger)
		if currentActor != nil {
			reqCtx = context.WithValue(reqCtx, inventory.UserCtx{}, currentActor)
		} else {
			reqCtx = context.WithValue(reqCtx, inventory.UserCtx{}, &ent.User{
				ID: 0,
				Edges: ent.UserEdges{
					Group: userGroup,
				},
			})
		}
		c.Request = c.Request.WithContext(reqCtx)
		c.Next()
	})

	pub := r.Group("/api/ext/v1", middleware.CacheControl())
	{
		pub.GET("collect/:token", controllers.EXTGetPublicCollect)
		pub.POST("collect/:token/unlock", controllers.EXTUnlockPublicCollect)
		pub.POST("collect/:token/upload", controllers.EXTPublicCollectUpload)
	}
	authGroup := r.Group("/api/ext/v1", middleware.CacheControl(), middleware.LoginRequired())
	{
		authGroup.GET("file-requests", controllers.EXTListFileRequests)
		authGroup.POST("file-requests", controllers.EXTCreateFileRequest)
		authGroup.GET("file-requests/:id", controllers.EXTGetFileRequest)
		authGroup.PATCH("file-requests/:id", controllers.EXTUpdateFileRequest)
		authGroup.DELETE("file-requests/:id", controllers.EXTDeleteFileRequest)
		authGroup.GET("file-requests/:id/submissions", controllers.EXTListFileRequestSubmissions)

		adminHooks := authGroup.Group("admin/webhooks", middleware.IsAdmin())
		{
			adminHooks.GET("", controllers.EXTAdminListWebhooks)
			adminHooks.POST("", controllers.EXTAdminCreateWebhook)
			adminHooks.GET(":id", controllers.EXTAdminGetWebhook)
			adminHooks.PATCH(":id", controllers.EXTAdminUpdateWebhook)
			adminHooks.DELETE(":id", controllers.EXTAdminDeleteWebhook)
			adminHooks.POST(":id/test", controllers.EXTAdminSendTestWebhook)
			adminHooks.GET(":id/deliveries", controllers.EXTAdminListWebhookDeliveries)
		}
	}

	// Register share URL and local upload endpoints to test share.downloaded and upload.completed webhooks.
	r.POST("/api/v4/file/url",
		middleware.ContextHint(),
		controllers.FromJSON[explorer.FileURLService](explorer.FileURLParameterCtx{}),
		controllers.FileURL,
	)
	r.PUT("/api/v4/file/upload",
		middleware.LoginRequired(),
		controllers.FromJSON[explorer.CreateUploadSessionService](explorer.CreateUploadSessionParameterCtx{}),
		controllers.CreateUploadSession,
	)
	r.POST("/api/v4/file/upload/:sessionId/:index",
		middleware.LoginRequired(),
		controllers.FromUri[explorer.UploadService](explorer.UploadParameterCtx{}),
		controllers.FileUpload,
	)

	return dep, r, &currentActor, adminUser, ownerUser, otherUser, &calls, &callsMu
}

func doJSONRequest(r *gin.Engine, method, path string, body any) *httptest.ResponseRecorder {
	var reader io.Reader
	if body != nil {
		b, _ := json.Marshal(body)
		reader = bytes.NewReader(b)
	}
	req := httptest.NewRequest(method, path, reader)
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	return w
}

func doMultipartUpload(r *gin.Engine, path, fieldFile, fileName string, content []byte, fields map[string]string) *httptest.ResponseRecorder {
	var buf bytes.Buffer
	mw := multipart.NewWriter(&buf)
	for k, v := range fields {
		_ = mw.WriteField(k, v)
	}
	fw, _ := mw.CreateFormFile(fieldFile, fileName)
	_, _ = fw.Write(content)
	_ = mw.Close()

	req := httptest.NewRequest(http.MethodPost, path, &buf)
	req.Header.Set("Content-Type", mw.FormDataContentType())
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	return w
}

func TestFileRequestsWriteOnlyValidationGroupingAndIsolation(t *testing.T) {
	dep, r, actorPtr, _, owner, other, _, _ := setupExtHTTPFixture(t)
	ctx := context.Background()

	// 1. Owner creates a password-protected, extension/size/count-limited, group-by-submitter request.
	*actorPtr = owner
	wCreate := doJSONRequest(r, http.MethodPost, "/api/ext/v1/file-requests", map[string]any{
		"uri":                "cloudreve://my/Inbox",
		"title":              "Q4 Design Drop",
		"description":        "Submit PDF or TXT drafts",
		"password":           "drop-secret",
		"max_file_size":      250,
		"max_files":          2,
		"allowed_exts":       []string{".pdf", "TXT"},
		"group_by_submitter": true,
		"slug":               "q4-designs",
	})
	require.Equal(t, http.StatusOK, wCreate.Code)
	var createResp struct {
		Code int                `json:"code"`
		Data ext.FileRequestDTO `json:"data"`
	}
	require.NoError(t, json.Unmarshal(wCreate.Body.Bytes(), &createResp))
	require.Equal(t, 0, createResp.Code)
	frDTO := createResp.Data
	require.Equal(t, "q4-designs", frDTO.Token)
	require.True(t, frDTO.HasPassword)
	require.Equal(t, []string{"pdf", "txt"}, frDTO.AllowedExts)

	// 2. Other authenticated user cannot inspect, update, list submissions, or delete owner's file request.
	*actorPtr = other
	for _, tc := range []struct {
		method string
		path   string
		body   any
	}{
		{http.MethodGet, "/api/ext/v1/file-requests/" + frDTO.ID, nil},
		{http.MethodGet, "/api/ext/v1/file-requests/" + frDTO.ID + "/submissions", nil},
		{http.MethodPatch, "/api/ext/v1/file-requests/" + frDTO.ID, map[string]any{"status": "closed"}},
		{http.MethodDelete, "/api/ext/v1/file-requests/" + frDTO.ID, nil},
	} {
		w := doJSONRequest(r, tc.method, tc.path, tc.body)
		var resp serializer.Response
		require.NoError(t, json.Unmarshal(w.Body.Bytes(), &resp))
		require.Equal(t, serializer.CodeNotFound, resp.Code, "expected isolation 404 on %s %s", tc.method, tc.path)
	}

	// 3. Anonymous public inspection: strictly write-only, hides locked metadata and never leaks owner paths/files.
	*actorPtr = nil
	wPub := doJSONRequest(r, http.MethodGet, "/api/ext/v1/collect/q4-designs", nil)
	bodyStr := wPub.Body.String()
	require.NotContains(t, bodyStr, "existing-confidential.txt")
	require.NotContains(t, bodyStr, "cloudreve://")
	require.NotContains(t, bodyStr, owner.Email)
	require.NotContains(t, bodyStr, "Submit PDF or TXT drafts") // Hidden until unlocked.
	var pubResp struct {
		Code int                       `json:"code"`
		Data ext.PublicFileRequestInfo `json:"data"`
	}
	require.NoError(t, json.Unmarshal(wPub.Body.Bytes(), &pubResp))
	require.Equal(t, 0, pubResp.Code)
	require.True(t, pubResp.Data.RequiresPassword)
	require.False(t, pubResp.Data.Unlocked)

	// Unlock rejects wrong password, accepts right password.
	wBadUnlock := doJSONRequest(r, http.MethodPost, "/api/ext/v1/collect/q4-designs/unlock", map[string]string{"password": "wrong"})
	var badUnlockResp serializer.Response
	require.NoError(t, json.Unmarshal(wBadUnlock.Body.Bytes(), &badUnlockResp))
	require.Equal(t, serializer.CodeIncorrectPassword, badUnlockResp.Code)

	wGoodUnlock := doJSONRequest(r, http.MethodPost, "/api/ext/v1/collect/q4-designs/unlock", map[string]string{"password": "drop-secret"})
	var goodUnlockResp struct {
		Code int                       `json:"code"`
		Data ext.PublicFileRequestInfo `json:"data"`
	}
	require.NoError(t, json.Unmarshal(wGoodUnlock.Body.Bytes(), &goodUnlockResp))
	require.Equal(t, 0, goodUnlockResp.Code)
	require.True(t, goodUnlockResp.Data.Unlocked)
	require.Equal(t, "Submit PDF or TXT drafts", goodUnlockResp.Data.Description)

	// 4. Reject bad password, disallowed extension, oversized file, and quota overrun.
	wBadPwdUpload := doMultipartUpload(r, "/api/ext/v1/collect/q4-designs/upload", "file", "note.txt", []byte("hello"), map[string]string{"password": "nope"})
	var errResp serializer.Response
	require.NoError(t, json.Unmarshal(wBadPwdUpload.Body.Bytes(), &errResp))
	require.Equal(t, serializer.CodeIncorrectPassword, errResp.Code)

	wBadExt := doMultipartUpload(r, "/api/ext/v1/collect/q4-designs/upload", "file", "malware.exe", []byte("MZ"), map[string]string{"password": "drop-secret"})
	require.NoError(t, json.Unmarshal(wBadExt.Body.Bytes(), &errResp))
	require.Equal(t, serializer.CodeParamErr, errResp.Code)

	wTooBig := doMultipartUpload(r, "/api/ext/v1/collect/q4-designs/upload", "file", "big.txt", bytes.Repeat([]byte("a"), 260), map[string]string{"password": "drop-secret"})
	require.NoError(t, json.Unmarshal(wTooBig.Body.Bytes(), &errResp))
	require.Equal(t, serializer.CodeFileTooLarge, errResp.Code)

	// 5. Valid upload #1 with traversal-looking submitter name gets safely grouped inside Inbox without path escape.
	wUpload1 := doMultipartUpload(r, "/api/ext/v1/collect/q4-designs/upload", "file", "summary.txt", bytes.Repeat([]byte("A"), 200), map[string]string{
		"password":       "drop-secret",
		"submitter_name": "../../Alice",
		"submitter_note": "First draft",
	})
	var up1Resp struct {
		Code int                          `json:"code"`
		Data ext.CollectSubmissionReceipt `json:"data"`
	}
	require.NoError(t, json.Unmarshal(wUpload1.Body.Bytes(), &up1Resp))
	require.Equal(t, 0, up1Resp.Code)
	require.Equal(t, "summary.txt", up1Resp.Data.FileName)
	require.True(t, up1Resp.Data.Grouped)

	// 6. Valid upload #2 with same filename & submitter does not overwrite upload #1 and hides collision suffix in public receipt.
	wUpload2 := doMultipartUpload(r, "/api/ext/v1/collect/q4-designs/upload", "file", "summary.txt", bytes.Repeat([]byte("B"), 200), map[string]string{
		"password":       "drop-secret",
		"submitter_name": "../../Alice",
		"submitter_note": "Second draft",
	})
	var up2Resp struct {
		Code int                          `json:"code"`
		Data ext.CollectSubmissionReceipt `json:"data"`
	}
	require.NoError(t, json.Unmarshal(wUpload2.Body.Bytes(), &up2Resp))
	require.Equal(t, 0, up2Resp.Code)
	require.Equal(t, "summary.txt", up2Resp.Data.FileName)

	// 7. Upload #3 hits max_files = 2 limit.
	wUpload3 := doMultipartUpload(r, "/api/ext/v1/collect/q4-designs/upload", "file", "extra.txt", []byte("C"), map[string]string{
		"password": "drop-secret",
	})
	require.NoError(t, json.Unmarshal(wUpload3.Body.Bytes(), &errResp))
	require.Equal(t, serializer.CodeNoPermissionErr, errResp.Code)

	// 8. Raise max_files to 5, then verify owner quota (500 bytes, already used 400) blocks a 150-byte upload!
	*actorPtr = owner
	wPatch := doJSONRequest(r, http.MethodPatch, "/api/ext/v1/file-requests/"+frDTO.ID, map[string]any{"max_files": 5})
	require.Equal(t, http.StatusOK, wPatch.Code)

	*actorPtr = nil
	wQuota := doMultipartUpload(r, "/api/ext/v1/collect/q4-designs/upload", "file", "overquota.txt", bytes.Repeat([]byte("Q"), 150), map[string]string{
		"password": "drop-secret",
	})
	require.NoError(t, json.Unmarshal(wQuota.Body.Bytes(), &errResp))
	require.Equal(t, serializer.CodeInsufficientCapacity, errResp.Code)

	// 9. Owner sees both grouped submissions and physical files stored safely under Inbox/____Alice/.
	*actorPtr = owner
	wSubs := doJSONRequest(r, http.MethodGet, "/api/ext/v1/file-requests/"+frDTO.ID+"/submissions", nil)
	var subsResp struct {
		Code int                                   `json:"code"`
		Data ext.FileRequestSubmissionListResponse `json:"data"`
	}
	require.NoError(t, json.Unmarshal(wSubs.Body.Bytes(), &subsResp))
	require.Equal(t, 0, subsResp.Code)
	require.Len(t, subsResp.Data.Items, 2)
	require.NotEqual(t, subsResp.Data.Items[0].FileName, subsResp.Data.Items[1].FileName)
	require.Equal(t, "_.._Alice", subsResp.Data.Items[0].TargetSubpath)

	m := manager.NewFileManager(dep, owner)
	defer m.Recycle()
	subURI, err := fs.NewUriFromString("cloudreve://my/Inbox/_.._Alice")
	require.NoError(t, err)
	_, listRes, err := m.List(ctx, subURI, &manager.ListArgs{PageSize: 10})
	require.NoError(t, err)
	require.Len(t, listRes.Files, 2)

	// 10. Closed and expired file requests must reject uploads.
	doJSONRequest(r, http.MethodPatch, "/api/ext/v1/file-requests/"+frDTO.ID, map[string]any{"status": "closed"})
	*actorPtr = nil
	wClosed := doMultipartUpload(r, "/api/ext/v1/collect/q4-designs/upload", "file", "closed.txt", []byte("x"), map[string]string{"password": "drop-secret"})
	require.NoError(t, json.Unmarshal(wClosed.Body.Bytes(), &errResp))
	require.Equal(t, serializer.CodeNoPermissionErr, errResp.Code)

	*actorPtr = owner
	past := time.Now().Add(-time.Hour)
	doJSONRequest(r, http.MethodPatch, "/api/ext/v1/file-requests/"+frDTO.ID, map[string]any{"status": "enabled", "expires_at": past})
	*actorPtr = nil
	wExpired := doMultipartUpload(r, "/api/ext/v1/collect/q4-designs/upload", "file", "late.txt", []byte("x"), map[string]string{"password": "drop-secret"})
	require.NoError(t, json.Unmarshal(wExpired.Body.Bytes(), &errResp))
	require.Equal(t, serializer.CodeNoPermissionErr, errResp.Code)
}

func TestWebhooksAdminRBACSSRFAndEventTriggers(t *testing.T) {
	dep, r, actorPtr, adminUser, owner, _, calls, callsMu := setupExtHTTPFixture(t)
	ctx := context.Background()

	// 1. RBAC: anonymous and non-admin rejected on admin webhook endpoints.
	*actorPtr = nil
	wAnon := doJSONRequest(r, http.MethodGet, "/api/ext/v1/admin/webhooks", nil)
	var errResp serializer.Response
	require.NoError(t, json.Unmarshal(wAnon.Body.Bytes(), &errResp))
	require.Equal(t, serializer.CodeCheckLogin, errResp.Code)

	*actorPtr = owner
	wNonAdmin := doJSONRequest(r, http.MethodGet, "/api/ext/v1/admin/webhooks", nil)
	require.NoError(t, json.Unmarshal(wNonAdmin.Body.Bytes(), &errResp))
	require.Equal(t, serializer.CodeNoPermissionErr, errResp.Code)

	// 2. Admin SSRF validation rejects loopback/private targets on create.
	*actorPtr = adminUser
	wSSRF := doJSONRequest(r, http.MethodPost, "/api/ext/v1/admin/webhooks", map[string]any{
		"name":   "Bad Hook",
		"url":    "http://169.254.169.254/latest/meta-data/",
		"events": []string{inventory.WebhookEventUploadCompleted},
	})
	require.NoError(t, json.Unmarshal(wSSRF.Body.Bytes(), &errResp))
	require.Equal(t, serializer.CodeParamErr, errResp.Code)

	// 3. Admin creates valid webhook subscribing to all 4 events.
	secret := "ext-webhook-signing-secret"
	wCreate := doJSONRequest(r, http.MethodPost, "/api/ext/v1/admin/webhooks", map[string]any{
		"name":        "Audit Receiver",
		"url":         "https://example.com/hooks/pagenest",
		"secret":      secret,
		"events":      inventory.AllWebhookEvents,
		"enabled":     true,
		"max_retries": 2,
	})
	var createHookResp struct {
		Code int            `json:"code"`
		Data ext.WebhookDTO `json:"data"`
	}
	require.NoError(t, json.Unmarshal(wCreate.Body.Bytes(), &createHookResp))
	require.Equal(t, 0, createHookResp.Code)
	hookID := createHookResp.Data.ID
	require.True(t, createHookResp.Data.HasSecret)
	require.True(t, strings.HasPrefix(createHookResp.Data.SecretPreview, "••••"))

	// 4. Test send endpoint delivers signed payload and records delivery history.
	wTest := doJSONRequest(r, http.MethodPost, "/api/ext/v1/admin/webhooks/"+hookID+"/test", nil)
	var testResp struct {
		Code int                    `json:"code"`
		Data ext.WebhookDeliveryDTO `json:"data"`
	}
	require.NoError(t, json.Unmarshal(wTest.Body.Bytes(), &testResp))
	require.Equal(t, 0, testResp.Code)
	require.Equal(t, string(webhookdelivery.StatusSuccess), testResp.Data.Status)
	require.NotNil(t, testResp.Data.HTTPStatus)
	require.Equal(t, http.StatusOK, *testResp.Data.HTTPStatus)

	// 5. Trigger file_request.submitted + quota.warning via large upload (>85% of 500 bytes).
	*actorPtr = owner
	wFR := doJSONRequest(r, http.MethodPost, "/api/ext/v1/file-requests", map[string]any{
		"uri":   "cloudreve://my/Inbox",
		"title": "Hook Trigger Drop",
		"slug":  "hook-drop",
	})
	require.Equal(t, http.StatusOK, wFR.Code)

	*actorPtr = nil
	wUpload := doMultipartUpload(r, "/api/ext/v1/collect/hook-drop/upload", "file", "quota-trigger.txt", bytes.Repeat([]byte("X"), 440), nil)
	require.Equal(t, http.StatusOK, wUpload.Code)

	// 6. Trigger share.downloaded via FileURL download request on a shared file.
	*actorPtr = owner
	m := manager.NewFileManager(dep, owner)
	defer m.Recycle()
	sharedURI, err := fs.NewUriFromString("cloudreve://my/Inbox/existing-confidential.txt")
	require.NoError(t, err)
	shareEnt, err := m.CreateOrUpdateShare(ctx, sharedURI, &manager.CreateShareArgs{})
	require.NoError(t, err)
	shareHashID := hashid.EncodeShareID(dep.HashIDEncoder(), shareEnt.ID)

	*actorPtr = nil
	wShareDL := doJSONRequest(r, http.MethodPost, "/api/v4/file/url", map[string]any{
		"uris":     []string{fs.NewShareUri(shareHashID, "") + "/existing-confidential.txt"},
		"download": true,
	})
	require.Equal(t, http.StatusOK, wShareDL.Code, wShareDL.Body.String())
	require.NoError(t, json.Unmarshal(wShareDL.Body.Bytes(), &errResp))
	require.Equal(t, 0, errResp.Code, wShareDL.Body.String())

	// 7. Trigger upload.completed via normal owner upload session + chunk upload.
	*actorPtr = owner
	wSession := doJSONRequest(r, http.MethodPut, "/api/v4/file/upload", map[string]any{
		"uri":       "cloudreve://my/Inbox/direct-upload.txt",
		"size":      12,
		"policy_id": hashid.EncodePolicyID(dep.HashIDEncoder(), 1),
	})
	var sessResp struct {
		Code int                            `json:"code"`
		Data explorer.UploadSessionResponse `json:"data"`
	}
	require.NoError(t, json.Unmarshal(wSession.Body.Bytes(), &sessResp))
	require.Equal(t, 0, sessResp.Code, wSession.Body.String())

	chunkReq := httptest.NewRequest(http.MethodPost, "/api/v4/file/upload/"+sessResp.Data.SessionID+"/0", strings.NewReader("hello-world!"))
	chunkReq.Header.Set("Content-Length", "12")
	wChunk := httptest.NewRecorder()
	r.ServeHTTP(wChunk, chunkReq)
	require.Equal(t, http.StatusOK, wChunk.Code, wChunk.Body.String())
	var chunkResp serializer.Response
	require.NoError(t, json.Unmarshal(wChunk.Body.Bytes(), &chunkResp))
	require.Equal(t, 0, chunkResp.Code, wChunk.Body.String())

	// Wait for async workers to deliver all queued events and check HMAC signatures.
	deadline := time.Now().Add(3 * time.Second)
	var seen map[string]bool
	for {
		callsMu.Lock()
		seen = map[string]bool{}
		for _, c := range *calls {
			seen[c.Event] = true
		}
		callsMu.Unlock()
		if seen[inventory.WebhookEventFileRequestSubmitted] &&
			seen[inventory.WebhookEventQuotaWarning] &&
			seen[inventory.WebhookEventShareDownloaded] &&
			seen[inventory.WebhookEventUploadCompleted] {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("missing expected webhook events before timeout, seen=%v", seen)
		}
		time.Sleep(15 * time.Millisecond)
	}

	callsMu.Lock()
	snapshot := append([]recordedWebhookCall(nil), (*calls)...)
	callsMu.Unlock()
	for _, c := range snapshot {
		require.True(t, webhook.VerifySignature(secret, c.Body, c.Signature), "invalid HMAC signature for event %s", c.Event)
	}

	// Admin delivery history lists recorded deliveries.
	*actorPtr = adminUser
	wHist := doJSONRequest(r, http.MethodGet, "/api/ext/v1/admin/webhooks/"+hookID+"/deliveries?page=1&page_size=20", nil)
	var histResp struct {
		Code int                             `json:"code"`
		Data ext.WebhookDeliveryListResponse `json:"data"`
	}
	require.NoError(t, json.Unmarshal(wHist.Body.Bytes(), &histResp))
	require.Equal(t, 0, histResp.Code)
	require.GreaterOrEqual(t, len(histResp.Data.Items), 4)
}

func TestFileRequestsConcurrentMaxFilesRaceSafe(t *testing.T) {
	dep, r, actorPtr, _, owner, _, _, _ := setupExtHTTPFixture(t)
	// Raise owner storage quota so only max_files = 3 gates concurrent uploads.
	ctx := context.Background()
	_, err := dep.client.Group.UpdateOne(owner.Edges.Group).SetMaxStorage(10 * 1024 * 1024).Save(ctx)
	require.NoError(t, err)
	owner.Edges.Group.MaxStorage = 10 * 1024 * 1024

	*actorPtr = owner
	wFR := doJSONRequest(r, http.MethodPost, "/api/ext/v1/file-requests", map[string]any{
		"uri":       "cloudreve://my/Inbox",
		"title":     "Concurrent Cap",
		"max_files": 3,
		"slug":      "race-cap",
	})
	require.Equal(t, http.StatusOK, wFR.Code)

	var frCreate struct {
		Code int                `json:"code"`
		Data ext.FileRequestDTO `json:"data"`
	}
	require.NoError(t, json.Unmarshal(wFR.Body.Bytes(), &frCreate))
	require.Equal(t, 0, frCreate.Code)

	// Switch to anonymous for concurrent uploads using a dedicated thread-safe router without actorPtr race.
	anonRouter := gin.New()
	anonRouter.ContextWithFallback = true
	anonRouter.Use(func(c *gin.Context) {
		reqCtx := context.WithValue(c.Request.Context(), dependency.DepCtx{}, dep)
		reqCtx = context.WithValue(reqCtx, logging.LoggerCtx{}, dep.logger)
		reqCtx = context.WithValue(reqCtx, inventory.UserCtx{}, &ent.User{ID: 0})
		c.Request = c.Request.WithContext(reqCtx)
		c.Next()
	})
	anonRouter.POST("/api/ext/v1/collect/:token/upload", controllers.EXTPublicCollectUpload)

	const totalAttempts = 6
	var wg sync.WaitGroup
	var successMu sync.Mutex
	successes := 0
	for i := 0; i < totalAttempts; i++ {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			name := "concurrent-" + string(rune('a'+idx)) + ".txt"
			w := doMultipartUpload(anonRouter, "/api/ext/v1/collect/race-cap/upload", "file", name, []byte("concurrent-payload"), nil)
			var resp serializer.Response
			if err := json.Unmarshal(w.Body.Bytes(), &resp); err == nil && resp.Code == 0 {
				successMu.Lock()
				successes++
				successMu.Unlock()
			}
		}(i)
	}
	wg.Wait()

	require.Equal(t, 3, successes)
	frModel, err := dep.FileRequestClient().GetByToken(ctx, "race-cap")
	require.NoError(t, err)
	require.Equal(t, 3, frModel.SubmittedCount)
}
