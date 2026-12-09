package queue

import (
	"context"
	"errors"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"entgo.io/ent/dialect"
	"entgo.io/ent/dialect/sql"
	"github.com/wzf2000/pagenest-drive/ent"
	_ "github.com/wzf2000/pagenest-drive/ent/runtime"
	"github.com/wzf2000/pagenest-drive/ent/task"
	"github.com/wzf2000/pagenest-drive/inventory"
	"github.com/wzf2000/pagenest-drive/inventory/types"
	"github.com/wzf2000/pagenest-drive/pkg/boolset"
	"github.com/wzf2000/pagenest-drive/pkg/conf"
	"github.com/wzf2000/pagenest-drive/pkg/logging"
	"github.com/gofrs/uuid"
)

type persistenceFixture struct {
	c, other  *ent.Client
	d, otherD *sql.Driver
	owner     *ent.User
}

func newPersistenceFixture(t *testing.T) *persistenceFixture {
	t.Helper()
	path := filepath.Join(t.TempDir(), "queue.db") + "?_pragma=busy_timeout(0)&_pragma=journal_mode(DELETE)"
	open := func() (*ent.Client, *sql.Driver) {
		d, err := sql.Open("sqlite3", path)
		if err != nil {
			t.Fatal(err)
		}
		d.DB().SetMaxOpenConns(1)
		c := ent.NewClient(ent.Driver(d))
		t.Cleanup(func() { _ = c.Close() })
		return c, d
	}
	c, d := open()
	ctx := context.Background()
	if err := c.Schema.Create(ctx); err != nil {
		t.Fatal(err)
	}
	p, err := c.StoragePolicy.Create().SetName("task-persistence").SetType("local").Save(ctx)
	if err != nil {
		t.Fatal(err)
	}
	g, err := c.Group.Create().SetName("task-persistence").SetMaxStorage(1024).
		SetPermissions(&boolset.BooleanSet{}).SetStoragePolicyID(p.ID).Save(ctx)
	if err != nil {
		t.Fatal(err)
	}
	u, err := c.User.Create().SetEmail("queue-persistence@example.test").SetNick("synthetic").SetGroup(g).Save(ctx)
	if err != nil {
		t.Fatal(err)
	}
	other, otherD := open()
	return &persistenceFixture{c: c, d: d, other: other, otherD: otherD, owner: u}
}

func (f *persistenceFixture) model(t *testing.T) *ent.Task {
	t.Helper()
	m, err := f.c.Task.Create().SetType("persistence-synthetic").SetStatus(task.StatusQueued).
		SetPrivateState("before").SetPublicState(&types.TaskPublicState{}).SetCorrelationID(uuid.Must(uuid.NewV4())).SetUser(f.owner).Save(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	return m
}

func persistenceArgs(status task.Status) *inventory.TaskArgs {
	return &inventory.TaskArgs{Status: status, PrivateState: "after", PublicState: &types.TaskPublicState{RetryCount: 3}}
}

type persistenceTraceDriver struct {
	dialect.Driver
	txs         atomic.Int32
	zeroChanged bool
}

func (d *persistenceTraceDriver) Tx(ctx context.Context) (dialect.Tx, error) {
	d.txs.Add(1)
	return d.Driver.Tx(ctx)
}

type zeroChangedTaskResult struct{ sql.Result }

func (zeroChangedTaskResult) RowsAffected() (int64, error) { return 0, nil }

func (d *persistenceTraceDriver) Exec(ctx context.Context, query string, args, value any) error {
	if err := d.Driver.Exec(ctx, query, args, value); err != nil {
		return err
	}
	if d.zeroChanged && strings.HasPrefix(query, "UPDATE `tasks`") {
		if r, ok := value.(*sql.Result); ok {
			*r = zeroChangedTaskResult{*r}
		}
	}
	return nil
}

func TestTaskPersistenceSingleAtomicUpdateDoesNotBeginTransaction(t *testing.T) {
	f := newPersistenceFixture(t)
	m := f.model(t)
	trace := &persistenceTraceDriver{Driver: f.d}
	c := ent.NewClient(ent.Driver(trace)) // Fixture owns the shared pool.
	client := inventory.NewTaskClient(c, conf.SQLiteDB, nil)
	if _, err := client.New(context.Background(), &inventory.TaskArgs{Type: "creation-synthetic", Status: task.StatusQueued,
		PublicState: &types.TaskPublicState{}, OwnerID: f.owner.ID, CorrelationID: uuid.Must(uuid.NewV4())}); err != nil {
		t.Fatal(err)
	}
	if trace.txs.Load() != 0 {
		t.Fatal("plain task creation opened an unnecessary transaction")
	}
	updated, err := client.Update(context.Background(), m, persistenceArgs(task.StatusProcessing))
	if err != nil {
		t.Fatal(err)
	}
	if trace.txs.Load() != 0 {
		t.Fatal("single-row state update opened an implicit BEGIN/COMMIT")
	}
	if m.Status != task.StatusQueued || m.PrivateState != "before" || m.PublicState.RetryCount != 0 {
		t.Fatal("Update mutated the caller's original model")
	}
	if updated == m || updated.Status != task.StatusProcessing || updated.PrivateState != "after" || updated.PublicState.RetryCount != 3 {
		t.Fatal("successful state update was not published as a new model")
	}
	stored, err := f.c.Task.Get(context.Background(), m.ID)
	if err != nil || stored.Status != updated.Status || stored.PrivateState != "after" {
		t.Fatalf("persisted state mismatch: %v", err)
	}
}

func TestTaskPersistenceSQLiteBusyNeverPoisonsModelOrConnection(t *testing.T) {
	for _, readLock := range []bool{false, true} {
		name := "writer-lock"
		if readLock {
			name = "reader-lock-at-autocommit"
		}
		t.Run(name, func(t *testing.T) {
			f := newPersistenceFixture(t)
			m := f.model(t)
			client := inventory.NewTaskClient(f.c, conf.SQLiteDB, nil)
			ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
			defer cancel()
			blocker, err := f.otherD.DB().BeginTx(ctx, nil)
			if err != nil {
				t.Fatal(err)
			}
			defer blocker.Rollback()
			if readLock {
				rows, err := blocker.QueryContext(ctx, "SELECT id FROM tasks WHERE id = ?", m.ID)
				if err != nil {
					t.Fatal(err)
				}
				defer rows.Close()
				if !rows.Next() {
					t.Fatal("reader did not acquire a task row")
				}
			} else if _, err := blocker.ExecContext(ctx, "UPDATE tasks SET private_state = private_state WHERE id = ?", m.ID); err != nil {
				t.Fatal(err)
			}
			_, err = client.Update(ctx, m, persistenceArgs(task.StatusProcessing))
			var coded interface{ Code() int }
			if !errors.As(err, &coded) || coded.Code()&255 != 5 {
				t.Fatalf("expected real SQLITE_BUSY, got %v", err)
			}
			if m.Status != task.StatusQueued || m.PrivateState != "before" || m.PublicState.RetryCount != 0 {
				t.Fatal("failed SQL update polluted live task state")
			}
			// Most importantly, the *same one-connection pool* can BEGIN again
			// even while the external reader/writer remains. The old UpdateOne
			// COMMIT-BUSY path returned this connection still in a transaction.
			tx, err := f.d.DB().BeginTx(ctx, nil)
			if err != nil {
				t.Fatalf("failed update poisoned the connection: %v", err)
			}
			if err := tx.Rollback(); err != nil {
				t.Fatal(err)
			}
			if err := blocker.Rollback(); err != nil {
				t.Fatal(err)
			}
			if _, err := client.Update(ctx, m, persistenceArgs(task.StatusProcessing)); err != nil {
				t.Fatalf("connection did not recover after lock release: %v", err)
			}
		})
	}
}

func TestTaskPersistenceZeroChangedRowsChecksExistence(t *testing.T) {
	f := newPersistenceFixture(t)
	m := f.model(t)
	trace := &persistenceTraceDriver{Driver: f.d, zeroChanged: true}
	client := inventory.NewTaskClient(ent.NewClient(ent.Driver(trace)), conf.SQLiteDB, nil)
	if _, err := client.Update(context.Background(), m, persistenceArgs(task.StatusProcessing)); err != nil {
		t.Fatalf("zero changed rows for an existing task was treated as missing: %v", err)
	}
	if err := f.c.Task.DeleteOneID(m.ID).Exec(context.Background()); err != nil {
		t.Fatal(err)
	}
	if _, err := client.Update(context.Background(), m, persistenceArgs(task.StatusProcessing)); !ent.IsNotFound(err) {
		t.Fatalf("missing task update error = %v", err)
	}
}

type taskSQLiteBusy struct{}

func (taskSQLiteBusy) Error() string { return "synthetic SQLITE_BUSY" }
func (taskSQLiteBusy) Code() int     { return 5 }

type taskPersistenceClient struct {
	inventory.TaskClient
	update func(context.Context, *ent.Task, *inventory.TaskArgs) (*ent.Task, error)
}

func (c *taskPersistenceClient) Update(ctx context.Context, m *ent.Task, args *inventory.TaskArgs) (*ent.Task, error) {
	return c.update(ctx, m, args)
}

type persistedProbeTask struct {
	*DBTask
	doCount, cleanupCount atomic.Int32
	done                  chan struct{}
	cleanupPanic          bool
}

func (t *persistedProbeTask) Do(context.Context) (task.Status, error) {
	t.doCount.Add(1)
	return task.StatusCompleted, nil
}
func (t *persistedProbeTask) Cleanup(context.Context) error {
	t.cleanupCount.Add(1)
	if t.cleanupPanic {
		panic("synthetic cleanup failure")
	}
	if t.done != nil {
		close(t.done)
	}
	return nil
}

type persistenceDep struct{}

func (persistenceDep) ForkWithLogger(ctx context.Context, l logging.Logger) context.Context {
	return context.WithValue(ctx, logging.LoggerCtx{}, l)
}

func persistenceQueue(f *persistenceFixture, client inventory.TaskClient) *queue {
	return New(logging.NewConsoleLogger(logging.LevelError), client, NewTaskRegistry(), persistenceDep{},
		WithWorkerCount(1), WithMaxTaskExecution(time.Second), WithMaxRetry(0), WithTaskPullInterval(time.Millisecond)).(*queue)
}

func TestTaskPersistenceTransientRetryRunsDoAndCleanupExactlyOnce(t *testing.T) {
	f := newPersistenceFixture(t)
	realClient := inventory.NewTaskClient(f.c, conf.SQLiteDB, nil)
	var starts, finishes atomic.Int32
	client := &taskPersistenceClient{TaskClient: realClient}
	client.update = func(ctx context.Context, m *ent.Task, args *inventory.TaskArgs) (*ent.Task, error) {
		if args.Status == task.StatusProcessing && starts.Add(1) <= 2 {
			return nil, taskSQLiteBusy{}
		}
		if args.Status == task.StatusCompleted && finishes.Add(1) <= 2 {
			return nil, taskSQLiteBusy{}
		}
		return realClient.Update(ctx, m, args)
	}
	q := persistenceQueue(f, client)
	job := &persistedProbeTask{DBTask: &DBTask{Task: f.model(t), DirectOwner: f.owner}}
	q.registry.Set(job.ID(), job)
	q.metric.IncBusyWorker()
	q.work(job)
	q.WaitTasks()
	if starts.Load() != 3 || finishes.Load() != 3 || job.doCount.Load() != 1 || job.cleanupCount.Load() != 1 {
		t.Fatalf("retry duplicated/skipped work: starts=%d finishes=%d Do=%d cleanup=%d", starts.Load(), finishes.Load(), job.doCount.Load(), job.cleanupCount.Load())
	}
	if q.SuccessTasks() != 1 || q.FailureTasks() != 0 || q.BusyWorkers() != 0 {
		t.Fatal("transient contention corrupted queue metrics")
	}
	if _, ok := q.registry.Get(job.ID()); ok {
		t.Fatal("completed task retained in registry")
	}
	stored, err := f.c.Task.Get(context.Background(), job.ID())
	if err != nil || stored.Status != task.StatusCompleted {
		t.Fatalf("completion not durable: %v", err)
	}
}

func TestTaskPersistencePermanentFailureRetainsRecoverableTaskAndNextWorkerRuns(t *testing.T) {
	f := newPersistenceFixture(t)
	realClient := inventory.NewTaskClient(f.c, conf.SQLiteDB, nil)
	bad := &persistedProbeTask{DBTask: &DBTask{Task: f.model(t), DirectOwner: f.owner}}
	good := &persistedProbeTask{DBTask: &DBTask{Task: f.model(t), DirectOwner: f.owner}, done: make(chan struct{})}
	badStarted := make(chan struct{})
	var attempts atomic.Int32
	client := &taskPersistenceClient{TaskClient: realClient}
	client.update = func(ctx context.Context, m *ent.Task, args *inventory.TaskArgs) (*ent.Task, error) {
		if m.ID == bad.ID() {
			if attempts.Add(1) == 1 {
				close(badStarted)
			}
			return nil, taskSQLiteBusy{}
		}
		return realClient.Update(ctx, m, args)
	}
	q := persistenceQueue(f, client)
	q.Start()
	defer func() { q.Shutdown(); q.WaitTasks() }()
	if err := q.QueueTask(context.Background(), bad); err != nil {
		t.Fatal(err)
	}
	select {
	case <-badStarted:
	case <-time.After(2 * time.Second):
		t.Fatal("bad task never reached its processing precondition")
	}
	if err := q.QueueTask(context.Background(), good); err != nil {
		t.Fatal(err)
	}
	select {
	case <-good.done:
	case <-time.After(2 * time.Second):
		t.Fatal("persistence failure killed the only queue worker")
	}
	// Drain guarantees the preceding work/deferred scheduling has ended.
	q.Shutdown()
	q.WaitTasks()
	if attempts.Load() != 10 {
		t.Fatalf("unbounded or missing retries: %d", attempts.Load())
	}
	if bad.doCount.Load() != 0 || bad.cleanupCount.Load() != 0 {
		t.Fatal("failed processing precondition ran Do/cleanup")
	}
	if q.SuccessTasks() != 1 || q.FailureTasks() != 0 {
		t.Fatal("unpersisted status was reported as durable terminal success/error")
	}
	if retained, ok := q.registry.Get(bad.ID()); !ok || retained != bad || retained.Error() == nil {
		t.Fatal("continuously unwritable task lost its explicit recovery/error record")
	}
	stored, err := f.c.Task.Get(context.Background(), bad.ID())
	if err != nil || stored.Status != task.StatusQueued {
		t.Fatalf("original durable queued row was lost: %v", err)
	}
	// Recovery of metadata does not execute the task body a second time.
	client.update = realClient.Update
	if err := q.transitStatus(context.Background(), bad, task.StatusError); err != nil {
		t.Fatal(err)
	}
	if _, ok := q.registry.Get(bad.ID()); ok {
		t.Fatal("recovered durable failure still retained in registry")
	}
}

func TestTaskPersistenceCancellationStopsBackoff(t *testing.T) {
	f := newPersistenceFixture(t)
	realClient := inventory.NewTaskClient(f.c, conf.SQLiteDB, nil)
	ctx, cancel := context.WithCancel(context.Background())
	var attempts atomic.Int32
	client := &taskPersistenceClient{TaskClient: realClient}
	client.update = func(context.Context, *ent.Task, *inventory.TaskArgs) (*ent.Task, error) {
		attempts.Add(1)
		cancel()
		return nil, taskSQLiteBusy{}
	}
	q := persistenceQueue(f, client)
	job := &persistedProbeTask{DBTask: &DBTask{Task: f.model(t), DirectOwner: f.owner}}
	if err := persistTask(ctx, job, task.StatusProcessing, q); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancelled persistence error = %v", err)
	}
	if attempts.Load() != 1 {
		t.Fatal("cancellation retried a SQL write")
	}
}

func TestTaskPersistenceFailedTerminalWriteHasNoCleanupOrSuccessSideEffects(t *testing.T) {
	f := newPersistenceFixture(t)
	realClient := inventory.NewTaskClient(f.c, conf.SQLiteDB, nil)
	client := &taskPersistenceClient{TaskClient: realClient, update: func(context.Context, *ent.Task, *inventory.TaskArgs) (*ent.Task, error) {
		return nil, errors.New("synthetic permanent write failure")
	}}
	q := persistenceQueue(f, client)
	job := &persistedProbeTask{DBTask: &DBTask{Task: f.model(t), DirectOwner: f.owner}}
	if _, err := realClient.Update(context.Background(), job.Task, persistenceArgs(task.StatusProcessing)); err != nil {
		t.Fatal(err)
	}
	job.Task.Status = task.StatusProcessing
	q.registry.Set(job.ID(), job)
	if err := q.transitStatus(context.Background(), job, task.StatusCompleted); err == nil {
		t.Fatal("write failure became success")
	}
	if job.cleanupCount.Load() != 0 || q.SuccessTasks() != 0 {
		t.Fatal("terminal side effects preceded durable state")
	}
	if _, ok := q.registry.Get(job.ID()); !ok {
		t.Fatal("failed terminal persistence deleted recovery registry entry")
	}
}

type publicationScheduler struct{ enqueue func(Task) error }

func (s publicationScheduler) Queue(t Task) error   { return s.enqueue(t) }
func (publicationScheduler) Request() (Task, error) { return nil, ErrNoTaskInQueue }
func (publicationScheduler) Shutdown() error        { return nil }

type publicationTask struct{ *InMemoryTask }

func (*publicationTask) Do(context.Context) (task.Status, error) { return task.StatusCompleted, nil }

func newPublicationTask(id int) *publicationTask {
	return &publicationTask{InMemoryTask: &InMemoryTask{DBTask: &DBTask{
		Task:        &ent.Task{ID: id, Type: "registry-synthetic", Status: task.StatusQueued, PublicState: &types.TaskPublicState{}},
		DirectOwner: &ent.User{ID: 1, Email: "registry@example.test"},
	}}}
}

func TestTaskPersistenceRegistryPublishedBeforeSchedulerAndNotReinserted(t *testing.T) {
	q := New(logging.NewConsoleLogger(logging.LevelError), nil, NewTaskRegistry(), persistenceDep{}).(*queue)
	job := newPublicationTask(101)
	q.scheduler = publicationScheduler{enqueue: func(t Task) error {
		if registered, ok := q.registry.Get(t.ID()); !ok || registered != t {
			typeName := t.Type()
			return errors.New("scheduler saw unpublished registry task: " + typeName)
		}
		// Simulate a task completing before QueueTask returns to its caller.
		q.registry.Delete(t.ID())
		return nil
	}}
	if err := q.QueueTask(context.Background(), job); err != nil {
		t.Fatal(err)
	}
	if _, ok := q.registry.Get(job.ID()); ok {
		t.Fatal("late registry.Set resurrected an already finished task")
	}
	previous := newPublicationTask(102)
	q.registry.Set(previous.ID(), previous)
	q.scheduler = publicationScheduler{enqueue: func(Task) error { return ErrQueueShutdown }}
	if err := q.QueueTask(context.Background(), newPublicationTask(previous.ID())); !errors.Is(err, ErrQueueShutdown) {
		t.Fatal(err)
	}
	if restored, ok := q.registry.Get(previous.ID()); !ok || restored != previous {
		t.Fatal("failed scheduling did not restore previous registry entry")
	}
	if err := q.QueueTask(context.Background(), newPublicationTask(103)); !errors.Is(err, ErrQueueShutdown) {
		t.Fatal(err)
	}
	if _, ok := q.registry.Get(103); ok {
		t.Fatal("failed scheduling left a registry ghost")
	}
}

func TestTaskPersistenceNonTransientWriteFailureIsNotRetried(t *testing.T) {
	f := newPersistenceFixture(t)
	realClient := inventory.NewTaskClient(f.c, conf.SQLiteDB, nil)
	var attempts atomic.Int32
	client := &taskPersistenceClient{TaskClient: realClient, update: func(context.Context, *ent.Task, *inventory.TaskArgs) (*ent.Task, error) {
		attempts.Add(1)
		return nil, errors.New("synthetic permanent error")
	}}
	q := persistenceQueue(f, client)
	job := &persistedProbeTask{DBTask: &DBTask{Task: f.model(t), DirectOwner: f.owner}}
	if err := persistTask(context.Background(), job, task.StatusProcessing, q); err == nil {
		t.Fatal("permanent error was swallowed")
	}
	if attempts.Load() != 1 {
		t.Fatal("non-transient database error was retried")
	}
}

func TestTaskPersistenceCleanupPanicDoesNotResurrectCompletedRegistryTask(t *testing.T) {
	f := newPersistenceFixture(t)
	client := inventory.NewTaskClient(f.c, conf.SQLiteDB, nil)
	q := persistenceQueue(f, client)
	job := &persistedProbeTask{DBTask: &DBTask{Task: f.model(t), DirectOwner: f.owner}, cleanupPanic: true}
	q.registry.Set(job.ID(), job)
	q.metric.IncBusyWorker()
	q.work(job)
	q.WaitTasks()
	if job.doCount.Load() != 1 || job.cleanupCount.Load() != 1 || q.SuccessTasks() != 1 || q.FailureTasks() != 0 {
		t.Fatal("cleanup panic replayed side effects or corrupted durable completion metrics")
	}
	if _, ok := q.registry.Get(job.ID()); ok {
		t.Fatal("cleanup panic resurrected a completed registry task")
	}
	stored, err := f.c.Task.Get(context.Background(), job.ID())
	if err != nil || stored.Status != task.StatusCompleted {
		t.Fatalf("cleanup panic damaged durable completion: %v", err)
	}
}
