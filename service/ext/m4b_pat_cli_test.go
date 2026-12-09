package ext

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"entgo.io/ent/dialect/sql"
	"github.com/wzf2000/pagenest-drive/application/dependency"
	"github.com/wzf2000/pagenest-drive/ent"
	"github.com/wzf2000/pagenest-drive/ent/auditlog"
	"github.com/wzf2000/pagenest-drive/ent/user"
	"github.com/wzf2000/pagenest-drive/inventory"
	"github.com/wzf2000/pagenest-drive/inventory/types"
	"github.com/wzf2000/pagenest-drive/pkg/audit"
	"github.com/wzf2000/pagenest-drive/pkg/auth"
	"github.com/wzf2000/pagenest-drive/pkg/boolset"
	"github.com/wzf2000/pagenest-drive/pkg/cache"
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
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

type m4bSvcSettings struct {
	setting.Provider
	defaultGroup int
}

func (m4bSvcSettings) SiteBasic(context.Context) *setting.SiteBasic {
	return &setting.SiteBasic{ID: "pagenest-m4b-svc", Name: "PageNest"}
}
func (m4bSvcSettings) TokenAuth(context.Context) *setting.TokenAuth {
	return &setting.TokenAuth{AccessTokenTTL: time.Hour, RefreshTokenTTL: 24 * time.Hour}
}
func (s m4bSvcSettings) DefaultGroup(context.Context) int         { return s.defaultGroup }
func (m4bSvcSettings) DBFS(context.Context) *setting.DBFS         { return &setting.DBFS{MaxPageSize: 1000} }
func (m4bSvcSettings) UploadSessionTTL(context.Context) time.Duration { return time.Hour }
func (m4bSvcSettings) SiteURL(context.Context) *url.URL {
	u, _ := url.Parse("https://pan.example.com")
	return u
}
func (m4bSvcSettings) EntityUrlValidDuration(context.Context) time.Duration { return time.Hour }
func (m4bSvcSettings) EntityUrlCacheMargin(context.Context) int            { return 60 }

type m4bSvcDep struct {
	dependency.Dep
	client       *ent.Client
	hasher       hashid.Encoder
	logger       logging.Logger
	kv           cache.Driver
	hotKV        *cache.TwoTierStore
	settings     m4bSvcSettings
	locks        lock.LockSystem
	auditRec     audit.Recorder
	searchProv   search.SearchProvider
	searchIdx    search.Indexer
	patTracker   *pat.UsageTracker
	recycleQueue queue.Queue
}

func (d *m4bSvcDep) ConfigProvider() conf.ConfigProvider { return m4aTestConfig{} }
func (d *m4bSvcDep) Logger() logging.Logger              { return d.logger }
func (d *m4bSvcDep) DBClient() *ent.Client               { return d.client }
func (d *m4bSvcDep) KV() cache.Driver                    { return d.kv }
func (d *m4bSvcDep) HotKV() cache.Driver                 { return d.hotKV }
func (d *m4bSvcDep) NavigatorStateKV() cache.Driver      { return d.kv }
func (d *m4bSvcDep) SettingProvider() setting.Provider   { return d.settings }
func (d *m4bSvcDep) HashIDEncoder() hashid.Encoder       { return d.hasher }
func (d *m4bSvcDep) LockSystem() lock.LockSystem         { return d.locks }
func (d *m4bSvcDep) GeneralAuth() auth.Auth              { return auth.HMACAuth{SecretKey: []byte("m4b-svc-hmac")} }
func (d *m4bSvcDep) SettingClient() inventory.SettingClient {
	return inventory.NewSettingClient(d.client, d.kv)
}
func (d *m4bSvcDep) UserClient() inventory.UserClient {
	return inventory.NewUserClient(d.client)
}
func (d *m4bSvcDep) GroupClient() inventory.GroupClient {
	return inventory.NewGroupClient(d.client, conf.SQLiteDB, d.kv)
}
func (d *m4bSvcDep) FileClient() inventory.FileClient {
	return inventory.NewFileClient(d.client, conf.SQLiteDB, d.hasher)
}
func (d *m4bSvcDep) ShareClient() inventory.ShareClient {
	return inventory.NewShareClient(d.client, conf.SQLiteDB, d.hasher)
}
func (d *m4bSvcDep) DirectLinkClient() inventory.DirectLinkClient {
	return inventory.NewDirectLinkClient(d.client, conf.SQLiteDB, d.hasher)
}
func (d *m4bSvcDep) StoragePolicyClient() inventory.StoragePolicyClient {
	return inventory.NewStoragePolicyClient(d.client, d.kv)
}
func (d *m4bSvcDep) TaskClient() inventory.TaskClient {
	return inventory.NewTaskClient(d.client, conf.SQLiteDB, d.hasher)
}
func (d *m4bSvcDep) AuditLogClient() inventory.AuditLogClient {
	return inventory.NewAuditLogClient(d.client)
}
func (d *m4bSvcDep) PATClient() inventory.PATClient {
	return inventory.NewPATClient(d.client)
}
func (d *m4bSvcDep) PATUsageTracker() *pat.UsageTracker             { return d.patTracker }
func (d *m4bSvcDep) AuditRecorder() audit.Recorder                  { return d.auditRec }
func (d *m4bSvcDep) SearchProvider() search.SearchProvider          { return d.searchProv }
func (d *m4bSvcDep) SearchIndexer() search.Indexer                  { return d.searchIdx }
func (d *m4bSvcDep) WebhookDispatcher() webhook.Dispatcher          { return nil }
func (d *m4bSvcDep) RequestClient(...request.Option) request.Client { return nil }
func (d *m4bSvcDep) MediaMetaQueue(context.Context) queue.Queue     { return nil }
func (d *m4bSvcDep) ThumbQueue(context.Context) queue.Queue         { return nil }
func (d *m4bSvcDep) IoIntenseQueue(context.Context) queue.Queue     { return nil }
func (d *m4bSvcDep) RemoteDownloadQueue(context.Context) queue.Queue { return nil }
func (d *m4bSvcDep) EntityRecycleQueue(context.Context) queue.Queue { return d.recycleQueue }
func (d *m4bSvcDep) MediaMetaExtractor(context.Context) mediameta.Extractor {
	return m4bNoopExtractor{}
}
func (d *m4bSvcDep) MimeDetector(context.Context) mime.MimeDetector {
	return m4bNoopMime{}
}
func (d *m4bSvcDep) ForkWithLogger(ctx context.Context, _ logging.Logger) context.Context {
	return context.WithValue(ctx, dependency.DepCtx{}, d)
}

type m4bNoopExtractor struct{}

func (m4bNoopExtractor) Exts() []string { return nil }
func (m4bNoopExtractor) Extract(context.Context, string, entitysource.EntitySource) ([]driver.MediaMeta, error) {
	return nil, nil
}

type m4bNoopMime struct{}

func (m4bNoopMime) TypeByName(string) string { return "" }

func setupM4BSvcFixture(t *testing.T) (*m4bSvcDep, *ent.User) {
	t.Helper()
	ctx := context.Background()
	dir := t.TempDir()
	storageRoot := filepath.Join(dir, "uploads")
	require.NoError(t, os.MkdirAll(storageRoot, 0o755))

	drv, err := sql.Open("sqlite3", filepath.Join(dir, "m4b-svc.db"))
	require.NoError(t, err)
	drv.DB().SetMaxOpenConns(1)
	client := ent.NewClient(ent.Driver(drv))
	t.Cleanup(func() { _ = client.Close() })
	require.NoError(t, client.Schema.Create(ctx))
	require.NoError(t, inventory.EnsureSearchSchemaExtensions(ctx, logging.NewConsoleLogger(logging.LevelError), client))

	policy, err := client.StoragePolicy.Create().
		SetName("m4b-local").
		SetType(types.PolicyTypeLocal).
		SetDirNameRule(filepath.Join(storageRoot, "{uid}")).
		SetFileNameRule("{uuid}_{originname}").
		SetSettings(&types.PolicySetting{}).
		Save(ctx)
	require.NoError(t, err)

	perms := &boolset.BooleanSet{}
	boolset.Sets(map[types.GroupPermission]bool{
		types.GroupPermissionShare: true,
	}, perms)
	group, err := client.Group.Create().
		SetName("members").
		SetMaxStorage(1024 * 1024).
		SetPermissions(perms).
		SetSettings(&types.GroupSetting{MaxWalkedFiles: 10000}).
		SetStoragePolicyID(policy.ID).
		Save(ctx)
	require.NoError(t, err)

	u, err := client.User.Create().
		SetEmail("dev@example.test").
		SetNick("dev").
		SetStatus(user.StatusActive).
		SetGroup(group).
		Save(ctx)
	require.NoError(t, err)
	u.Edges.Group = group

	hasher, err := hashid.New("m4b-svc-salt")
	require.NoError(t, err)
	logger := logging.NewConsoleLogger(logging.LevelError)
	kv := cache.NewMemoStore("", logger)
	hotKV := cache.NewTwoTierStore(kv, cache.WithL1MaxEntries(64), cache.WithL1TTL(time.Minute))
	auditRec := audit.NewRecorder(inventory.NewAuditLogClient(client), logger)
	t.Cleanup(func() { auditRec.Shutdown(context.Background()) })

	fileClient := inventory.NewFileClient(client, conf.SQLiteDB, hasher)
	userClient := inventory.NewUserClient(client)
	searchProv := search.NewProvider(ctx, client, fileClient, conf.SQLiteDB, logger)
	tracker := pat.NewUsageTracker(inventory.NewPATClient(client), time.Minute)
	t.Cleanup(func() { tracker.Shutdown(context.Background()) })

	dep := &m4bSvcDep{
		client:     client,
		hasher:     hasher,
		logger:     logger,
		kv:         kv,
		hotKV:      hotKV,
		settings:   m4bSvcSettings{defaultGroup: group.ID},
		locks:      lock.NewMemLS(hasher, logger),
		auditRec:   auditRec,
		searchProv: searchProv,
		patTracker: tracker,
	}
	dep.searchIdx = search.NewIndexer(client, fileClient, userClient, searchProv, search.DefaultContentOpener(dep), conf.SQLiteDB, logger)
	t.Cleanup(func() { dep.searchIdx.Shutdown(context.Background()) })
	dep.recycleQueue = queue.New(logger, dep.TaskClient(), queue.NewTaskRegistry(), dep, queue.WithWorkerCount(1))
	t.Cleanup(func() { dep.recycleQueue.Shutdown() })

	return dep, u
}

func makeMultipartHeader(t *testing.T, fieldName, fileName string, content []byte) *multipart.FileHeader {
	t.Helper()
	var buf bytes.Buffer
	w := multipart.NewWriter(&buf)
	fw, err := w.CreateFormFile(fieldName, fileName)
	require.NoError(t, err)
	_, err = fw.Write(content)
	require.NoError(t, err)
	require.NoError(t, w.Close())

	req := httptest.NewRequest(http.MethodPost, "/", &buf)
	req.Header.Set("Content-Type", w.FormDataContentType())
	require.NoError(t, req.ParseMultipartForm(10 << 20))
	_, fh, err := req.FormFile(fieldName)
	require.NoError(t, err)
	return fh
}

func TestPATLifecycleAndCLIFileOperations(t *testing.T) {
	dep, actor := setupM4BSvcFixture(t)
	baseCtx := context.WithValue(context.Background(), dependency.DepCtx{}, dep)
	baseCtx = context.WithValue(baseCtx, inventory.UserCtx{}, actor)

	days := 30
	created, err := CreateUserPAT(baseCtx, &CreatePATInput{
		Name:          "CI Bot",
		Scopes:        []string{pat.ScopeFilesRead, pat.ScopeFilesWrite, pat.ScopeFilesDelete, pat.ScopeSharesWrite, pat.ScopeSearchRead},
		PathPrefix:    "//projects\\docs/",
		ExpiresInDays: &days,
	})
	require.NoError(t, err)
	require.True(t, strings.HasPrefix(created.PlainToken, "pn_pat_"))
	require.Equal(t, "/projects/docs", created.Token.PathPrefix)
	require.True(t, created.Token.Active)
	require.NotNil(t, created.Token.ExpiresAt)

	// Listed tokens must be masked and never store plaintext in DB.
	listed, err := ListUserPATs(baseCtx)
	require.NoError(t, err)
	require.Len(t, listed, 1)
	require.Equal(t, created.Token.TokenPrefix, listed[0].TokenPrefix)

	dbRow, err := dep.PATClient().FindByTokenHash(baseCtx, pat.HashToken(created.PlainToken))
	require.NoError(t, err)
	require.NotEqual(t, created.PlainToken, dbRow.TokenHash)

	// Build scoped PAT context.
	ac, err := pat.NewAuthContext(dbRow.ID, dbRow.Name, dbRow.TokenPrefix, dbRow.Scopes, dbRow.PathPrefix, dbRow.ExpiresAt)
	require.NoError(t, err)
	patCtx := pat.WithContext(baseCtx, ac)

	// Token management cannot be called with a PAT.
	_, err = ListUserPATs(patCtx)
	require.Error(t, err)
	_, err = CreateUserPAT(patCtx, &CreatePATInput{Name: "Nested", Scopes: []string{pat.ScopeFilesRead}})
	require.Error(t, err)

	// Mkdir inside path_prefix succeeds; outside (/projects/doc or /projects/docs2) fails 403.
	_, err = CLIMkdir(patCtx, &CLIMkdirInput{Path: "/projects/docs/sub"})
	require.NoError(t, err)
	_, err = CLIMkdir(patCtx, &CLIMkdirInput{Path: "/projects/docs2/escape"})
	require.Error(t, err)
	var appErr serializer.AppError
	require.ErrorAs(t, err, &appErr)
	require.Equal(t, serializer.CodeNoPermissionErr, appErr.ErrCode())

	// Upload multipart file + verify SHA-256 and instant dedup on identical content.
	payload := []byte("PageNest milestone 4B developer CLI document")
	sum := sha256.Sum256(payload)
	expectedHex := hex.EncodeToString(sum[:])

	fh1 := makeMultipartHeader(t, "file", "readme.md", payload)
	up1, err := CLIUpload(patCtx, "/projects/docs/sub/readme.md", "", "", false, "", fh1, nil, 0)
	require.NoError(t, err)
	require.False(t, up1.Deduplicated)
	require.Equal(t, expectedHex, up1.File.SHA256)

	// Same content at second path inside path_prefix should instant-dedup.
	up2, err := CLIUpload(patCtx, "/projects/docs/sub/copy.md", "", "", false, expectedHex, nil, io.NopCloser(bytes.NewReader(payload)), int64(len(payload)))
	require.NoError(t, err)
	require.True(t, up2.Deduplicated)
	require.Equal(t, expectedHex, up2.File.SHA256)

	// Conflict without overwrite; succeeds with overwrite=true.
	fhConflict := makeMultipartHeader(t, "file", "readme.md", []byte("updated body"))
	_, err = CLIUpload(patCtx, "/projects/docs/sub/readme.md", "", "", false, "", fhConflict, nil, 0)
	require.Error(t, err)

	fhOverwrite := makeMultipartHeader(t, "file", "readme.md", []byte("updated body"))
	up3, err := CLIUpload(patCtx, "/projects/docs/sub/readme.md", "", "", true, "", fhOverwrite, nil, 0)
	require.NoError(t, err)
	require.Equal(t, int64(len("updated body")), up3.File.Size)

	// List directory includes sha256.
	lsRes, err := CLIList(patCtx, "/projects/docs/sub", 1, 100, "")
	require.NoError(t, err)
	require.Len(t, lsRes.Items, 2)
	for _, it := range lsRes.Items {
		require.NotEmpty(t, it.SHA256)
	}

	// Upload a file outside path_prefix via session, then verify search:read PAT filters it out!
	fhSecret := makeMultipartHeader(t, "file", "secret.md", []byte("milestone secret outside sandbox"))
	_, err = CLIUpload(baseCtx, "/private/secret.md", "", "", false, "", fhSecret, nil, 0)
	require.NoError(t, err)
	require.Eventually(t, func() bool {
		st, stErr := dep.SearchIndexer().Stats(baseCtx, actor.ID)
		return stErr == nil && st.IndexedCount >= 3
	}, 5*time.Second, 50*time.Millisecond)

	searchRes, err := FullTextSearch(patCtx, &FullTextSearchInput{Query: "milestone"})
	require.NoError(t, err)
	for _, item := range searchRes.Items {
		require.True(t, pat.IsPathAllowed(item.VirtualPath, "/projects/docs"), "search leaked out-of-prefix file %s", item.VirtualPath)
	}

	// Download via Gin recorder.
	gin.SetMode(gin.TestMode)
	dlW := httptest.NewRecorder()
	dlC, _ := gin.CreateTestContext(dlW)
	dlReq := httptest.NewRequest(http.MethodGet, "/api/ext/v1/cli/download?path=/projects/docs/sub/readme.md", nil)
	dlC.Request = dlReq.WithContext(patCtx)
	require.NoError(t, CLIDownload(dlC, "/projects/docs/sub/readme.md"))
	require.Equal(t, "updated body", dlW.Body.String())

	// Share creation.
	shareRes, err := CLIShare(patCtx, &CLIShareInput{
		Path:             "/projects/docs/sub/readme.md",
		DeliveryMode:     "reading",
		BurnAfterReading: true,
		ExpiresSeconds:   3600,
	})
	require.NoError(t, err)
	require.Contains(t, shareRes.URL, "https://pan.example.com/s/")
	require.Equal(t, "reading", shareRes.DeliveryMode)
	require.True(t, shareRes.BurnAfterReading)

	// Delete file.
	rmRes, err := CLIRm(patCtx, "/projects/docs/sub/copy.md", true)
	require.NoError(t, err)
	require.True(t, rmRes.Deleted)

	// Revoke token and verify audit entries exist.
	revResp, err := RevokeUserPAT(baseCtx, created.Token.ID)
	require.NoError(t, err)
	require.True(t, revResp.Revoked)
	require.NotNil(t, revResp.Token.RevokedAt)

	require.NoError(t, dep.AuditRecorder().Flush(baseCtx))
	logs, _, err := dep.AuditLogClient().List(baseCtx, &inventory.ListAuditLogArgs{Page: 1, PageSize: 50})
	require.NoError(t, err)
	actions := make(map[string]bool)
	for _, entry := range logs {
		if entry.Outcome == auditlog.OutcomeSuccess {
			actions[entry.Action] = true
		}
	}
	require.True(t, actions["pat.create"])
	require.True(t, actions["pat.revoke"])
	require.True(t, actions["file.upload"])
	require.True(t, actions["file.delete"])
	require.True(t, actions["share.create"])
}
