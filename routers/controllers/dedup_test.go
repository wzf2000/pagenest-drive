package controllers_test

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"testing"
	"time"

	"entgo.io/ent/dialect/sql"
	"github.com/cloudreve/Cloudreve/v4/application/dependency"
	"github.com/cloudreve/Cloudreve/v4/ent"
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
	"github.com/cloudreve/Cloudreve/v4/pkg/queue"
	"github.com/cloudreve/Cloudreve/v4/pkg/search"
	"github.com/cloudreve/Cloudreve/v4/pkg/serializer"
	"github.com/cloudreve/Cloudreve/v4/pkg/setting"
	"github.com/cloudreve/Cloudreve/v4/pkg/webhook"
	"github.com/cloudreve/Cloudreve/v4/routers/controllers"
	"github.com/cloudreve/Cloudreve/v4/service/explorer"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

type ctrlDedupConfig struct{ conf.ConfigProvider }

func (ctrlDedupConfig) System() *conf.System { return &conf.System{Mode: conf.MasterMode} }
func (ctrlDedupConfig) Slave() *conf.Slave   { return &conf.Slave{} }

type ctrlDedupSettings struct{ setting.Provider }

func (ctrlDedupSettings) DBFS(context.Context) *setting.DBFS {
	return &setting.DBFS{MaxPageSize: 1000}
}
func (ctrlDedupSettings) UploadSessionTTL(context.Context) time.Duration { return time.Hour }
func (ctrlDedupSettings) SiteURL(context.Context) *url.URL {
	u, _ := url.Parse("https://example.com")
	return u
}

type ctrlDedupDep struct {
	dependency.Dep
	client *ent.Client
	hasher hashid.Encoder
	logger logging.Logger
	kv     cache.Driver
	locks  lock.LockSystem
}

func (d *ctrlDedupDep) ConfigProvider() conf.ConfigProvider { return ctrlDedupConfig{} }
func (d *ctrlDedupDep) Logger() logging.Logger              { return d.logger }
func (d *ctrlDedupDep) DBClient() *ent.Client               { return d.client }
func (d *ctrlDedupDep) KV() cache.Driver                    { return d.kv }
func (d *ctrlDedupDep) NavigatorStateKV() cache.Driver      { return d.kv }
func (d *ctrlDedupDep) SettingProvider() setting.Provider   { return ctrlDedupSettings{} }
func (d *ctrlDedupDep) HashIDEncoder() hashid.Encoder       { return d.hasher }
func (d *ctrlDedupDep) LockSystem() lock.LockSystem         { return d.locks }
func (d *ctrlDedupDep) GeneralAuth() auth.Auth              { return nil }
func (d *ctrlDedupDep) ShareClient() inventory.ShareClient  { return nil }
func (d *ctrlDedupDep) DirectLinkClient() inventory.DirectLinkClient {
	return nil
}
func (d *ctrlDedupDep) FileClient() inventory.FileClient {
	return inventory.NewFileClient(d.client, conf.SQLiteDB, d.hasher)
}
func (d *ctrlDedupDep) UserClient() inventory.UserClient {
	return inventory.NewUserClient(d.client)
}
func (d *ctrlDedupDep) StoragePolicyClient() inventory.StoragePolicyClient {
	return inventory.NewStoragePolicyClient(d.client, d.kv)
}
func (d *ctrlDedupDep) TaskClient() inventory.TaskClient {
	return inventory.NewTaskClient(d.client, conf.SQLiteDB, d.hasher)
}
func (d *ctrlDedupDep) EntityRecycleQueue(context.Context) queue.Queue { return nil }
func (d *ctrlDedupDep) WebhookDispatcher() webhook.Dispatcher        { return nil }
func (d *ctrlDedupDep) SmartViewClient() inventory.SmartViewClient {
	return inventory.NewSmartViewClient(d.client)
}
func (d *ctrlDedupDep) SearchProvider() search.SearchProvider { return nil }
func (d *ctrlDedupDep) SearchIndexer() search.Indexer         { return nil }
func (d *ctrlDedupDep) AuditRecorder() audit.Recorder         { return nil }
func (d *ctrlDedupDep) ForkWithLogger(ctx context.Context, _ logging.Logger) context.Context {
	return context.WithValue(ctx, dependency.DepCtx{}, d)
}

func TestListDuplicateFilesHTTPControllerAndAuthGuard(t *testing.T) {
	gin.SetMode(gin.TestMode)
	ctx := context.Background()
	dir := t.TempDir()

	drv, err := sql.Open("sqlite3", filepath.Join(dir, "ctrl-dedup.db"))
	require.NoError(t, err)
	drv.DB().SetMaxOpenConns(1)
	client := ent.NewClient(ent.Driver(drv))
	t.Cleanup(func() { _ = client.Close() })
	require.NoError(t, client.Schema.Create(ctx))

	policy, err := client.StoragePolicy.Create().
		SetName("ctrl-local").
		SetType(types.PolicyTypeLocal).
		SetSettings(&types.PolicySetting{}).
		Save(ctx)
	require.NoError(t, err)

	group, err := client.Group.Create().
		SetName("ctrl-users").
		SetMaxStorage(10 * 1024 * 1024).
		SetPermissions(&boolset.BooleanSet{}).
		SetStoragePolicyID(policy.ID).
		Save(ctx)
	require.NoError(t, err)

	owner, err := client.User.Create().
		SetEmail("ctrl-owner@example.test").
		SetNick("ctrl-owner").
		SetStatus(user.StatusActive).
		SetGroup(group).
		Save(ctx)
	require.NoError(t, err)
	owner.Edges.Group = group

	root, err := client.File.Create().
		SetName("").
		SetType(int(types.FileTypeFolder)).
		SetOwner(owner).
		Save(ctx)
	require.NoError(t, err)

	hasher, err := hashid.New("unit-ctrl-dedup-salt")
	require.NoError(t, err)
	logger := logging.NewConsoleLogger(logging.LevelError)
	kv := cache.NewMemoStore("", logger)
	dep := &ctrlDedupDep{
		client: client,
		hasher: hasher,
		logger: logger,
		kv:     kv,
		locks:  lock.NewMemLS(hasher, logger),
	}

	payload := []byte("controller-http-duplicate-bytes")
	sum := sha256.Sum256(payload)
	digest := hex.EncodeToString(sum[:])
	fc := dep.FileClient()

	for _, name := range []string{"alpha.bin", "beta.bin"} {
		_, _, _, err := fc.CreateFile(ctx, root, &inventory.CreateFileParameters{
			FileType:        types.FileTypeFile,
			Name:            name,
			StoragePolicyID: policy.ID,
			EntityParameters: &inventory.EntityParameters{
				EntityType:    types.EntityTypeVersion,
				Source:        "uploads/" + name,
				Size:          int64(len(payload)),
				ContentSHA256: digest,
				Importing:     true,
			},
		})
		require.NoError(t, err)
	}

	var currentUser *ent.User
	r := gin.New()
	r.ContextWithFallback = true
	r.Use(func(c *gin.Context) {
		reqCtx := context.WithValue(c.Request.Context(), dependency.DepCtx{}, dep)
		reqCtx = context.WithValue(reqCtx, logging.LoggerCtx{}, logger)
		if currentUser != nil {
			reqCtx = context.WithValue(reqCtx, inventory.UserCtx{}, currentUser)
		}
		c.Request = c.Request.WithContext(reqCtx)
		c.Next()
	})
	r.GET("/api/v4/file/duplicates",
		middleware.LoginRequired(),
		controllers.FromQuery[explorer.ListDuplicateFilesService](explorer.ListDuplicateFilesParameterCtx{}),
		controllers.ListDuplicateFiles,
	)

	// 1. Unauthenticated request blocked with CodeCheckLogin.
	currentUser = nil
	wAnon := httptest.NewRecorder()
	r.ServeHTTP(wAnon, httptest.NewRequest(http.MethodGet, "/api/v4/file/duplicates", nil))
	var anonResp serializer.Response
	require.NoError(t, json.Unmarshal(wAnon.Body.Bytes(), &anonResp))
	require.Equal(t, serializer.CodeCheckLogin, anonResp.Code)

	// 2. Authenticated user gets accurate duplicate groups.
	currentUser = owner
	wAuth := httptest.NewRecorder()
	r.ServeHTTP(wAuth, httptest.NewRequest(http.MethodGet, "/api/v4/file/duplicates?page=0&page_size=10", nil))
	require.Equal(t, http.StatusOK, wAuth.Code)

	var authResp struct {
		Code int                             `json:"code"`
		Data explorer.DuplicateFilesResponse `json:"data"`
	}
	require.NoError(t, json.Unmarshal(wAuth.Body.Bytes(), &authResp))
	require.Equal(t, 0, authResp.Code)
	require.Equal(t, 1, authResp.Data.TotalGroups)
	require.Equal(t, 2, authResp.Data.TotalDuplicateFiles)
	require.Equal(t, digest, authResp.Data.Groups[0].ContentSHA256)
}
