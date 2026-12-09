package dependency

import (
	"context"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"

	"entgo.io/ent/dialect/sql"
	"github.com/wzf2000/pagenest-drive/ent"
	_ "github.com/wzf2000/pagenest-drive/ent/runtime"
	"github.com/wzf2000/pagenest-drive/ent/task"
	_ "github.com/wzf2000/pagenest-drive/internal/sqlitecompat"
	"github.com/wzf2000/pagenest-drive/inventory"
	"github.com/wzf2000/pagenest-drive/inventory/types"
	"github.com/wzf2000/pagenest-drive/pkg/boolset"
	"github.com/wzf2000/pagenest-drive/pkg/cache"
	"github.com/wzf2000/pagenest-drive/pkg/conf"
	"github.com/wzf2000/pagenest-drive/pkg/logging"
	"github.com/wzf2000/pagenest-drive/pkg/queue"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type testConfProvider struct {
	conf.ConfigProvider
	dbPath string
}

func (c *testConfProvider) System() *conf.System { return &conf.System{Mode: conf.MasterMode} }
func (c *testConfProvider) Slave() *conf.Slave   { return &conf.Slave{} }
func (c *testConfProvider) Database() *conf.Database {
	return &conf.Database{Type: conf.SQLiteDB, DBFile: c.dbPath}
}
func (c *testConfProvider) Redis() *conf.Redis { return &conf.Redis{} }
func (c *testConfProvider) OptionOverwrite() map[string]any {
	return nil
}

type depLaneTask struct {
	*queue.InMemoryTask
	run func(context.Context) (task.Status, error)
}

func newDepLaneTask(id int, tp string, fn func(context.Context) (task.Status, error)) *depLaneTask {
	return &depLaneTask{
		InMemoryTask: &queue.InMemoryTask{
			DBTask: &queue.DBTask{
				Task: &ent.Task{
					ID:          id,
					Type:        tp,
					PublicState: &types.TaskPublicState{},
				},
				DirectOwner: &ent.User{Email: "worker@example.test"},
			},
		},
		run: fn,
	}
}

func (t *depLaneTask) Do(ctx context.Context) (task.Status, error) {
	if t.run != nil {
		return t.run(ctx)
	}
	return task.StatusCompleted, nil
}

func TestDependencyHotKVAndPriorityQueuesIntegration(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	dbPath := filepath.Join(dir, "dep-test.db")
	drv, err := sql.Open("sqlite3", dbPath+"?_pragma=busy_timeout(10000)&_pragma=journal_mode(WAL)")
	require.NoError(t, err)
	drv.DB().SetMaxOpenConns(1)
	dbClient := ent.NewClient(ent.Driver(drv))
	defer dbClient.Close()
	require.NoError(t, dbClient.Schema.Create(ctx))

	logger := logging.NewConsoleLogger(logging.LevelError)
	kv := cache.NewMemoStore("", logger)

	d := &dependency{
		configProvider: &testConfProvider{dbPath: dbPath},
		logger:         logger,
		rawEntClient:   dbClient,
		dbClient:       dbClient,
		kv:             kv,
	}

	// Seed DB settings, policy, and group directly.
	require.NoError(t, d.DBClient().Setting.Create().SetName("siteName").SetValue("Initial Site").Exec(ctx))
	require.NoError(t, d.DBClient().Setting.Create().SetName("queue_thumb_worker_num").SetValue("3").Exec(ctx))
	require.NoError(t, d.DBClient().Setting.Create().SetName("queue_io_intense_worker_num").SetValue("6").Exec(ctx))
	require.NoError(t, d.DBClient().Setting.Create().SetName("queue_remote_download_worker_num").SetValue("4").Exec(ctx))

	p, err := d.DBClient().StoragePolicy.Create().SetName("Policy Alpha").SetType(types.PolicyTypeLocal).Save(ctx)
	require.NoError(t, err)
	g, err := d.DBClient().Group.Create().SetName("Group Alpha").SetMaxStorage(1000).
		SetPermissions(&boolset.BooleanSet{}).SetStoragePolicyID(p.ID).Save(ctx)
	require.NoError(t, err)

	// HotKV must wrap KV in TwoTierStore and preserve raw KV identity separately.
	hotKV, ok := d.HotKV().(*cache.TwoTierStore)
	require.True(t, ok)
	assert.Same(t, kv, d.KV())

	// Warm settings / policy / group in L1.
	assert.Equal(t, "Initial Site", d.SettingProvider().SiteBasic(ctx).Name)
	hitsBefore := hotKV.Stats().Hits
	assert.Equal(t, "Initial Site", d.SettingProvider().SiteBasic(ctx).Name)
	assert.Greater(t, hotKV.Stats().Hits, hitsBefore)

	_, err = d.StoragePolicyClient().GetPolicyByID(ctx, p.ID)
	require.NoError(t, err)
	polHitsBefore := hotKV.Stats().Hits
	_, err = d.StoragePolicyClient().GetPolicyByID(ctx, p.ID)
	require.NoError(t, err)
	assert.Equal(t, polHitsBefore+1, hotKV.Stats().Hits)

	_, err = d.GroupClient().GetByID(ctx, g.ID)
	require.NoError(t, err)
	grpHitsBefore := hotKV.Stats().Hits
	_, err = d.GroupClient().GetByID(ctx, g.ID)
	require.NoError(t, err)
	assert.Equal(t, grpHitsBefore+1, hotKV.Stats().Hits)

	// Admin setting invalidation through raw KV() and direct SettingClient.Set both
	// invalidate HotKV L1 synchronously.
	require.NoError(t, d.SettingClient().Set(ctx, map[string]string{"siteName": "Updated Site"}))
	assert.Equal(t, "Updated Site", d.SettingProvider().SiteBasic(ctx).Name)

	// Simulate transactional admin SetSetting: DB updated inside TX (bypassing client cache clear),
	// followed by explicit raw d.KV().Delete("setting_", "siteName").
	sc, tx, txCtx, err := inventory.WithTx(ctx, d.SettingClient())
	require.NoError(t, err)
	require.NoError(t, sc.Set(txCtx, map[string]string{"siteName": "Site V3"}))
	require.NoError(t, inventory.Commit(tx))
	assert.Equal(t, "Updated Site", d.SettingProvider().SiteBasic(ctx).Name, "still cached before raw KV Delete")
	require.NoError(t, d.KV().Delete("setting_", "siteName"))
	assert.Equal(t, "Site V3", d.SettingProvider().SiteBasic(ctx).Name)

	// Verify queues are wired with distinct lanes & heavy limiter isolation.
	thumbQ := d.ThumbQueue(ctx)
	ioQ := d.IoIntenseQueue(ctx)
	rdQ := d.RemoteDownloadQueue(ctx)
	require.NotNil(t, thumbQ)
	require.NotNil(t, ioQ)
	require.NotNil(t, rdQ)

	assert.Equal(t, queue.LaneInteractive, thumbQ.Stats().DefaultLane)
	assert.Equal(t, 3, thumbQ.Stats().WorkerCount)
	assert.Equal(t, queue.LaneBackground, ioQ.Stats().DefaultLane)
	assert.Equal(t, queue.LaneBackground, rdQ.Stats().DefaultLane)
	assert.Equal(t, d.heavyTaskLimiter().Limit(), ioQ.Stats().Lanes[queue.LaneBackground].ConcurrencyCap)

	// Run concurrent heavy + interactive tasks through real wired queues.
	thumbQ.Start()
	ioQ.Start()

	var ioDone, thumbDone sync.WaitGroup
	var ioCount, thumbCount atomic.Int32
	ioDone.Add(2)
	thumbDone.Add(2)

	for i := 1; i <= 2; i++ {
		require.NoError(t, ioQ.QueueTask(ctx, newDepLaneTask(i, queue.ImportTaskType, func(context.Context) (task.Status, error) {
			defer ioDone.Done()
			ioCount.Add(1)
			return task.StatusCompleted, nil
		})))
		require.NoError(t, thumbQ.QueueTask(ctx, newDepLaneTask(100+i, queue.ThumbTaskType, func(context.Context) (task.Status, error) {
			defer thumbDone.Done()
			thumbCount.Add(1)
			return task.StatusCompleted, nil
		})))
	}
	ioDone.Wait()
	thumbDone.Wait()
	assert.Equal(t, int32(2), ioCount.Load())
	assert.Equal(t, int32(2), thumbCount.Load())

	require.NoError(t, d.Shutdown(ctx))
}
