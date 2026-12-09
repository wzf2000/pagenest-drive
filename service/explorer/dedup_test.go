package explorer

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"net/url"
	"os"
	"path/filepath"
	"testing"
	"time"

	"entgo.io/ent/dialect/sql"
	"github.com/cloudreve/Cloudreve/v4/application/dependency"
	"github.com/cloudreve/Cloudreve/v4/ent"
	"github.com/cloudreve/Cloudreve/v4/ent/user"
	"github.com/cloudreve/Cloudreve/v4/inventory"
	"github.com/cloudreve/Cloudreve/v4/inventory/types"
	"github.com/cloudreve/Cloudreve/v4/pkg/audit"
	"github.com/cloudreve/Cloudreve/v4/pkg/auth"
	"github.com/cloudreve/Cloudreve/v4/pkg/boolset"
	"github.com/cloudreve/Cloudreve/v4/pkg/cache"
	"github.com/cloudreve/Cloudreve/v4/pkg/conf"
	"github.com/cloudreve/Cloudreve/v4/pkg/filemanager/lock"
	"github.com/cloudreve/Cloudreve/v4/pkg/hashid"
	"github.com/cloudreve/Cloudreve/v4/pkg/logging"
	"github.com/cloudreve/Cloudreve/v4/pkg/mediameta"
	"github.com/cloudreve/Cloudreve/v4/pkg/queue"
	"github.com/cloudreve/Cloudreve/v4/pkg/search"
	"github.com/cloudreve/Cloudreve/v4/pkg/serializer"
	"github.com/cloudreve/Cloudreve/v4/pkg/setting"
	"github.com/cloudreve/Cloudreve/v4/pkg/webhook"
	"github.com/stretchr/testify/require"
)

type explorerDedupConfig struct{ conf.ConfigProvider }

func (explorerDedupConfig) System() *conf.System { return &conf.System{Mode: conf.MasterMode} }
func (explorerDedupConfig) Slave() *conf.Slave   { return &conf.Slave{} }

type explorerDedupSettings struct{ setting.Provider }

func (explorerDedupSettings) DBFS(context.Context) *setting.DBFS {
	return &setting.DBFS{MaxPageSize: 1000}
}

func (explorerDedupSettings) UploadSessionTTL(context.Context) time.Duration {
	return time.Hour
}

func (explorerDedupSettings) SiteURL(context.Context) *url.URL {
	u, _ := url.Parse("https://example.com")
	return u
}

type explorerNoopExtractor struct{ mediameta.Extractor }

func (explorerNoopExtractor) Exts() []string { return nil }

type explorerDedupDep struct {
	dependency.Dep
	client *ent.Client
	hasher hashid.Encoder
	logger logging.Logger
	kv     cache.Driver
	locks  lock.LockSystem
}

func (d *explorerDedupDep) ConfigProvider() conf.ConfigProvider { return explorerDedupConfig{} }
func (d *explorerDedupDep) Logger() logging.Logger              { return d.logger }
func (d *explorerDedupDep) DBClient() *ent.Client               { return d.client }
func (d *explorerDedupDep) KV() cache.Driver                    { return d.kv }
func (d *explorerDedupDep) NavigatorStateKV() cache.Driver      { return d.kv }
func (d *explorerDedupDep) SettingProvider() setting.Provider   { return explorerDedupSettings{} }
func (d *explorerDedupDep) HashIDEncoder() hashid.Encoder       { return d.hasher }
func (d *explorerDedupDep) LockSystem() lock.LockSystem         { return d.locks }
func (d *explorerDedupDep) GeneralAuth() auth.Auth              { return nil }
func (d *explorerDedupDep) ShareClient() inventory.ShareClient  { return nil }
func (d *explorerDedupDep) DirectLinkClient() inventory.DirectLinkClient {
	return nil
}
func (d *explorerDedupDep) FileClient() inventory.FileClient {
	return inventory.NewFileClient(d.client, conf.SQLiteDB, d.hasher)
}
func (d *explorerDedupDep) UserClient() inventory.UserClient {
	return inventory.NewUserClient(d.client)
}
func (d *explorerDedupDep) StoragePolicyClient() inventory.StoragePolicyClient {
	return inventory.NewStoragePolicyClient(d.client, d.kv)
}
func (d *explorerDedupDep) TaskClient() inventory.TaskClient {
	return inventory.NewTaskClient(d.client, conf.SQLiteDB, d.hasher)
}
func (d *explorerDedupDep) MediaMetaExtractor(context.Context) mediameta.Extractor {
	return explorerNoopExtractor{}
}
func (d *explorerDedupDep) EntityRecycleQueue(context.Context) queue.Queue { return nil }
func (d *explorerDedupDep) WebhookDispatcher() webhook.Dispatcher        { return nil }
func (d *explorerDedupDep) SmartViewClient() inventory.SmartViewClient {
	return inventory.NewSmartViewClient(d.client)
}
func (d *explorerDedupDep) SearchProvider() search.SearchProvider { return nil }
func (d *explorerDedupDep) SearchIndexer() search.Indexer         { return nil }
func (d *explorerDedupDep) AuditRecorder() audit.Recorder         { return nil }
func (d *explorerDedupDep) ForkWithLogger(ctx context.Context, _ logging.Logger) context.Context {
	return context.WithValue(ctx, dependency.DepCtx{}, d)
}

func newExplorerDedupFixture(t *testing.T) (*explorerDedupDep, *ent.User, *ent.StoragePolicy, *ent.File) {
	t.Helper()
	ctx := context.Background()
	dir := t.TempDir()
	storeDir := filepath.Join(dir, "uploads")
	require.NoError(t, os.MkdirAll(storeDir, 0o755))

	drv, err := sql.Open("sqlite3", filepath.Join(dir, "explorer.db"))
	require.NoError(t, err)
	drv.DB().SetMaxOpenConns(1)
	client := ent.NewClient(ent.Driver(drv))
	t.Cleanup(func() { _ = client.Close() })
	require.NoError(t, client.Schema.Create(ctx))

	policy, err := client.StoragePolicy.Create().
		SetName("local-explorer").
		SetType(types.PolicyTypeLocal).
		SetDirNameRule(filepath.ToSlash(storeDir)).
		SetFileNameRule("{uuid}_{originname}").
		SetSettings(&types.PolicySetting{}).
		Save(ctx)
	require.NoError(t, err)

	group, err := client.Group.Create().
		SetName("explorer-users").
		SetMaxStorage(10 * 1024 * 1024).
		SetPermissions(&boolset.BooleanSet{}).
		SetSettings(&types.GroupSetting{MaxWalkedFiles: 1000}).
		SetStoragePolicyID(policy.ID).
		Save(ctx)
	require.NoError(t, err)

	u, err := client.User.Create().
		SetEmail("explorer@example.com").
		SetNick("explorer").
		SetStatus(user.StatusActive).
		SetGroup(group).
		Save(ctx)
	require.NoError(t, err)
	u.Edges.Group = group

	root, err := client.File.Create().
		SetName("").
		SetType(int(types.FileTypeFolder)).
		SetOwner(u).
		Save(ctx)
	require.NoError(t, err)

	hasher, err := hashid.New("unit-explorer-dedup-salt")
	require.NoError(t, err)
	logger := logging.NewConsoleLogger(logging.LevelError)
	kv := cache.NewMemoStore("", logger)
	dep := &explorerDedupDep{
		client: client,
		hasher: hasher,
		logger: logger,
		kv:     kv,
		locks:  lock.NewMemLS(hasher, logger),
	}
	return dep, u, policy, root
}

func TestCreateUploadSessionDedupAndListDuplicateFilesService(t *testing.T) {
	ctx := context.Background()
	dep, owner, policy, root := newExplorerDedupFixture(t)

	fc := dep.FileClient()
	payload := []byte("explorer-service-dedup-payload")
	sum := sha256.Sum256(payload)
	digest := hex.EncodeToString(sum[:])

	_, seededEntity, _, err := fc.CreateFile(ctx, root, &inventory.CreateFileParameters{
		FileType:        types.FileTypeFile,
		Name:            "existing.bin",
		StoragePolicyID: policy.ID,
		EntityParameters: &inventory.EntityParameters{
			EntityType:    types.EntityTypeVersion,
			Source:        "uploads/existing.bin",
			Size:          int64(len(payload)),
			ContentSHA256: digest,
			Importing:     true,
		},
	})
	require.NoError(t, err)

	svcCtx := context.WithValue(ctx, dependency.DepCtx{}, dep)
	svcCtx = context.WithValue(svcCtx, inventory.UserCtx{}, owner)
	svcCtx = context.WithValue(svcCtx, logging.LoggerCtx{}, dep.logger)

	// 1. Invalid non-hex content_sha256 rejected with CodeParamErr.
	badSvc := &CreateUploadSessionService{
		Uri:           "cloudreve://my/bad.bin",
		Size:          int64(len(payload)),
		PolicyID:      hashid.EncodePolicyID(dep.hasher, policy.ID),
		ContentSHA256: "not-a-valid-sha256",
	}
	_, badErr := badSvc.Create(svcCtx)
	var appErr serializer.AppError
	require.ErrorAs(t, badErr, &appErr)
	require.Equal(t, serializer.CodeParamErr, appErr.ErrCode())

	// 2. Valid ContentSHA256 triggers instant upload and populates UploadSessionResponse.File.
	dupSvc := &CreateUploadSessionService{
		Uri:           "cloudreve://my/dedup-copy.bin",
		Size:          int64(len(payload)),
		PolicyID:      hashid.EncodePolicyID(dep.hasher, policy.ID),
		ContentSHA256: digest,
	}
	resp, err := dupSvc.Create(svcCtx)
	require.NoError(t, err)
	require.True(t, resp.InstantUpload)
	require.NotNil(t, resp.File)
	require.Equal(t, "dedup-copy.bin", resp.File.Name)
	require.Equal(t, hashid.EncodeEntityID(dep.hasher, seededEntity.ID), resp.File.PrimaryEntity)

	// 3. ListDuplicateFilesService returns formatted groups with hashids and cloudreve://my paths.
	listSvc := &ListDuplicateFilesService{}
	dupResp, err := listSvc.List(svcCtx)
	require.NoError(t, err)
	require.Equal(t, 1, dupResp.TotalGroups)
	require.Equal(t, 2, dupResp.TotalDuplicateFiles)
	require.Equal(t, int64(len(payload)), dupResp.TotalReclaimableBytes)
	require.Len(t, dupResp.Groups, 1)
	require.Equal(t, digest, dupResp.Groups[0].ContentSHA256)
	require.Equal(t, hashid.EncodePolicyID(dep.hasher, policy.ID), dupResp.Groups[0].StoragePolicyID)
	require.ElementsMatch(t, []string{"cloudreve://my/existing.bin", "cloudreve://my/dedup-copy.bin"}, []string{
		dupResp.Groups[0].Files[0].Path,
		dupResp.Groups[0].Files[1].Path,
	})

	// 4. Anonymous request must fail with CodeCheckLogin.
	anonCtx := context.WithValue(ctx, dependency.DepCtx{}, dep)
	_, anonErr := listSvc.List(anonCtx)
	require.ErrorAs(t, anonErr, &appErr)
	require.Equal(t, serializer.CodeCheckLogin, appErr.ErrCode())
}
