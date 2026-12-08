package manager

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"entgo.io/ent/dialect/sql"
	"github.com/cloudreve/Cloudreve/v4/application/dependency"
	"github.com/cloudreve/Cloudreve/v4/ent"
	"github.com/cloudreve/Cloudreve/v4/ent/entity"
	"github.com/cloudreve/Cloudreve/v4/ent/file"
	"github.com/cloudreve/Cloudreve/v4/ent/task"
	"github.com/cloudreve/Cloudreve/v4/ent/user"
	"github.com/cloudreve/Cloudreve/v4/inventory"
	"github.com/cloudreve/Cloudreve/v4/inventory/types"
	"github.com/cloudreve/Cloudreve/v4/pkg/auth"
	"github.com/cloudreve/Cloudreve/v4/pkg/boolset"
	"github.com/cloudreve/Cloudreve/v4/pkg/cache"
	"github.com/cloudreve/Cloudreve/v4/pkg/conf"
	"github.com/cloudreve/Cloudreve/v4/pkg/filemanager/fs"
	"github.com/cloudreve/Cloudreve/v4/pkg/filemanager/fs/dbfs"
	"github.com/cloudreve/Cloudreve/v4/pkg/filemanager/lock"
	"github.com/cloudreve/Cloudreve/v4/pkg/hashid"
	"github.com/cloudreve/Cloudreve/v4/pkg/logging"
	"github.com/cloudreve/Cloudreve/v4/pkg/queue"
	"github.com/cloudreve/Cloudreve/v4/pkg/setting"
	"golang.org/x/tools/container/intsets"
)

type davRecoveryConfig struct{ conf.ConfigProvider }

func (davRecoveryConfig) System() *conf.System { return &conf.System{Mode: conf.MasterMode} }
func (davRecoveryConfig) Slave() *conf.Slave   { return &conf.Slave{} }

type davRecoverySettings struct{ setting.Provider }

func (davRecoverySettings) DBFS(context.Context) *setting.DBFS {
	return &setting.DBFS{MaxPageSize: 1000}
}

// Only dependency plumbing is supplied by this fixture. The manager, DBFS,
// inventory clients, registered task factory, queue and local driver are real.
type davRecoveryDep struct {
	dependency.Dep
	client *ent.Client
	hasher hashid.Encoder
	logger logging.Logger
	policy *ent.StoragePolicy
	kv     cache.Driver
	locks  lock.LockSystem
	q      queue.Queue
}

func (d *davRecoveryDep) ConfigProvider() conf.ConfigProvider { return davRecoveryConfig{} }
func (d *davRecoveryDep) Logger() logging.Logger              { return d.logger }
func (d *davRecoveryDep) DBClient() *ent.Client               { return d.client }
func (d *davRecoveryDep) KV() cache.Driver                    { return d.kv }
func (d *davRecoveryDep) NavigatorStateKV() cache.Driver      { return d.kv }
func (d *davRecoveryDep) SettingProvider() setting.Provider   { return davRecoverySettings{} }
func (d *davRecoveryDep) HashIDEncoder() hashid.Encoder       { return d.hasher }
func (d *davRecoveryDep) LockSystem() lock.LockSystem         { return d.locks }
func (d *davRecoveryDep) GeneralAuth() auth.Auth              { return nil }
func (d *davRecoveryDep) ShareClient() inventory.ShareClient  { return nil }
func (d *davRecoveryDep) DirectLinkClient() inventory.DirectLinkClient {
	return nil
}
func (d *davRecoveryDep) FileClient() inventory.FileClient {
	return inventory.NewFileClient(d.client, conf.SQLiteDB, d.hasher)
}
func (d *davRecoveryDep) UserClient() inventory.UserClient {
	return inventory.NewUserClient(d.client)
}
func (d *davRecoveryDep) StoragePolicyClient() inventory.StoragePolicyClient {
	// Use the real SQL/transaction operator. A policy-returning stub would
	// hide a root-client query escaping the single-connection DAV transaction.
	return inventory.NewStoragePolicyClient(d.client, d.kv)
}
func (d *davRecoveryDep) TaskClient() inventory.TaskClient {
	return inventory.NewTaskClient(d.client, conf.SQLiteDB, d.hasher)
}
func (d *davRecoveryDep) EntityRecycleQueue(context.Context) queue.Queue { return d.q }
func (d *davRecoveryDep) ForkWithLogger(ctx context.Context, _ logging.Logger) context.Context {
	return context.WithValue(ctx, dependency.DepCtx{}, d)
}

func davOpenRecoveryDB(t *testing.T, path string) *ent.Client {
	t.Helper()
	driver, err := sql.Open("sqlite3", path)
	if err != nil {
		t.Fatal(err)
	}
	driver.DB().SetMaxOpenConns(1)
	client := ent.NewClient(ent.Driver(driver))
	t.Cleanup(func() { _ = client.Close() })
	return client
}

func davRecoveryContext(d *davRecoveryDep, owner *ent.User) context.Context {
	ctx := context.WithValue(context.Background(), dependency.DepCtx{}, d)
	ctx = context.WithValue(ctx, inventory.UserCtx{}, owner)
	return context.WithValue(ctx, logging.LoggerCtx{}, d.logger)
}

func TestDAVCopyMoveDurableOutboxResumesAfterQueueFailureAndDatabaseReopen(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	dbPath := filepath.Join(dir, "dav-recovery.db")
	client := davOpenRecoveryDB(t, dbPath)
	if err := client.Schema.Create(ctx); err != nil {
		t.Fatal(err)
	}
	policy, err := client.StoragePolicy.Create().SetName("unit-local").SetType(types.PolicyTypeLocal).Save(ctx)
	if err != nil {
		t.Fatal(err)
	}
	group, err := client.Group.Create().SetName("unit-owner").SetPermissions(&boolset.BooleanSet{}).
		SetMaxStorage(1000000).SetSettings(&types.GroupSetting{MaxWalkedFiles: 1000}).SetStoragePolicyID(policy.ID).Save(ctx)
	if err != nil {
		t.Fatal(err)
	}
	owner, err := client.User.Create().SetEmail("outbox-recovery@example.test").SetNick("synthetic").
		SetGroup(group).SetStatus(user.StatusActive).Save(ctx)
	if err != nil {
		t.Fatal(err)
	}
	owner.Edges.Group = group
	root, err := client.File.Create().SetName("").SetType(int(types.FileTypeFolder)).SetOwner(owner).Save(ctx)
	if err != nil {
		t.Fatal(err)
	}
	sourceBytes, oldBytes := []byte("source-data-bytes"), []byte("old-target-bytes")
	sourcePath, oldPath := filepath.Join(dir, "source-object.bin"), filepath.Join(dir, "old-object.bin")
	for path, bytes := range map[string][]byte{sourcePath: sourceBytes, oldPath: oldBytes} {
		if err := os.WriteFile(path, bytes, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	createDocument := func(name, objectPath string, bytes []byte) (*ent.File, *ent.Entity) {
		t.Helper()
		f, err := client.File.Create().SetName(name).SetType(int(types.FileTypeFile)).SetSize(int64(len(bytes))).SetOwner(owner).SetParent(root).Save(ctx)
		if err != nil {
			t.Fatal(err)
		}
		e, err := client.Entity.Create().SetType(int(types.EntityTypeVersion)).SetSource(objectPath).SetSize(int64(len(bytes))).
			SetStoragePolicy(policy).SetUser(owner).AddFile(f).Save(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if err := client.File.UpdateOne(f).SetPrimaryEntity(e.ID).Exec(ctx); err != nil {
			t.Fatal(err)
		}
		return f, e
	}
	source, sourceEntity := createDocument("source.bin", sourcePath, sourceBytes)
	_, oldEntity := createDocument("target.bin", oldPath, oldBytes)
	if err := client.User.UpdateOne(owner).SetStorage(int64(len(sourceBytes) + len(oldBytes))).Exec(ctx); err != nil {
		t.Fatal(err)
	}
	owner.Storage = int64(len(sourceBytes) + len(oldBytes))
	hasher, err := hashid.New("unit-durable-dav-recovery")
	if err != nil {
		t.Fatal(err)
	}
	logger := logging.NewConsoleLogger(logging.LevelError)
	failedQueue := &davRecycleTestQueue{err: queue.ErrQueueShutdown}
	d := &davRecoveryDep{client: client, hasher: hasher, logger: logger, policy: policy,
		kv: cache.NewMemoStore("", logger), locks: lock.NewMemLS(hasher, logger), q: failedQueue}
	requestCtx, cancelRequest := context.WithTimeout(davRecoveryContext(d, owner), 2*time.Second)
	defer cancelRequest()
	opts := &dbfs.DAVCopyMoveOptions{DestinationName: "target.bin", Depth: intsets.MaxInt, Overwrite: true}
	sourceURI, err := fs.NewUriFromString("cloudreve://my/source.bin")
	if err != nil {
		t.Fatal(err)
	}
	rootURI, err := fs.NewUriFromString("cloudreve://my")
	if err != nil {
		t.Fatal(err)
	}
	fm := NewFileManager(d, owner)
	if err := fm.MoveOrCopy(dbfs.WithDAVCopyMove(requestCtx, opts), []*fs.URI{sourceURI}, rootURI, true); err != nil {
		t.Fatal("queue failure falsely reported committed COPY as failure: ", err)
	}
	fm.Recycle()
	if !opts.Replaced || !opts.CleanupDeferred || opts.RecycleTask == nil || len(failedQueue.tasks) != 1 {
		t.Fatal("replacement did not retain its deferred durable outbox")
	}
	taskID := opts.RecycleTask.ID
	if taskID == 0 || failedQueue.tasks[0].ID() != taskID || !failedQueue.tasks[0].Persisted() {
		t.Fatal("manager enqueue did not reuse the committed task ID")
	}
	if status, err := client.Task.Get(ctx, taskID); err != nil || status.Status != task.StatusQueued {
		t.Fatal("failed queue removed or changed durable pending task")
	}
	if _, err := os.Stat(oldPath); err != nil {
		t.Fatal("old object was deleted before queue recovery")
	}
	if err := client.Close(); err != nil {
		t.Fatal(err)
	}
	// Model a process restart: discard manager/queue/KV/locks and reopen the
	// same SQLite file. Do not replace or re-register the real task factory.
	reopened := davOpenRecoveryDB(t, dbPath)
	restoredPolicy, err := reopened.StoragePolicy.Get(ctx, policy.ID)
	if err != nil {
		t.Fatal(err)
	}
	d2 := &davRecoveryDep{client: reopened, hasher: hasher, logger: logger, policy: restoredPolicy,
		kv: cache.NewMemoStore("", logger), locks: lock.NewMemLS(hasher, logger)}
	q := queue.New(logger, d2.TaskClient(), queue.NewTaskRegistry(), d2,
		queue.WithName("unit-dav-outbox-recovery"), queue.WithWorkerCount(1),
		queue.WithResumeTaskType(queue.ExplicitEntityRecycleTaskType), queue.WithTaskPullInterval(time.Millisecond),
		queue.WithMaxTaskExecution(2*time.Second), queue.WithMaxRetry(0))
	d2.q = q
	q.Start()
	defer func() {
		q.Shutdown()
		if joiner, ok := q.(interface{ WaitTasks() }); ok {
			joiner.WaitTasks()
		}
	}()
	deadline := time.NewTimer(5 * time.Second)
	defer deadline.Stop()
	poll := time.NewTicker(10 * time.Millisecond)
	defer poll.Stop()
	for {
		model, err := reopened.Task.Get(ctx, taskID)
		if err != nil {
			t.Fatal(err)
		}
		if model.Status == task.StatusCompleted {
			break
		}
		if model.Status == task.StatusError || model.Status == task.StatusCanceled {
			t.Fatalf("real recycler failed: status=%s error=%s", model.Status, model.PublicState.Error)
		}
		select {
		case <-deadline.C:
			t.Fatal("real queue did not complete restored outbox")
		case <-poll.C:
		}
	}
	if n, err := reopened.Task.Query().Count(ctx); err != nil || n != 1 {
		t.Fatal("recovery created an extra cleanup task instead of resuming the original")
	}
	if n, err := reopened.Entity.Query().Where(entity.ID(oldEntity.ID)).Count(ctx); err != nil || n != 0 {
		t.Fatal("real recycler did not remove the stale entity")
	}
	if _, err := os.Stat(oldPath); !os.IsNotExist(err) {
		t.Fatalf("real local driver did not remove old object: %v", err)
	}
	actualSource, err := reopened.File.Get(ctx, source.ID)
	if err != nil {
		t.Fatal("COPY source disappeared after recovery")
	}
	actualCopy, err := reopened.File.Query().Where(file.FileChildren(root.ID), file.Name("target.bin")).Only(ctx)
	if err != nil || actualCopy.ID == source.ID || actualCopy.PrimaryEntity != sourceEntity.ID || actualSource.PrimaryEntity != sourceEntity.ID {
		t.Fatal("source and copied destination did not remain live")
	}
	actualEntity, err := reopened.Entity.Get(ctx, sourceEntity.ID)
	if err != nil || actualEntity.ReferenceCount != 2 {
		t.Fatal("recycler destroyed a live source or copied reference")
	}
	actualBytes, err := os.ReadFile(sourcePath)
	if err != nil || string(actualBytes) != string(sourceBytes) {
		t.Fatal("recovery modified source object bytes")
	}
	actualUser, err := reopened.User.Get(ctx, owner.ID)
	if err != nil || actualUser.Storage != int64(2*len(sourceBytes)) {
		t.Fatal("recovery corrupted COPY quota")
	}
	if q.SuccessTasks() != 1 || q.FailureTasks() != 0 {
		t.Fatal("recovery queue did not execute exactly one genuine successful task")
	}
}
