package queue

import (
	"context"
	"errors"
	"fmt"
	"sync/atomic"
	"testing"
	"time"

	"github.com/cloudreve/Cloudreve/v4/ent"
	"github.com/cloudreve/Cloudreve/v4/ent/task"
	"github.com/cloudreve/Cloudreve/v4/inventory"
	"github.com/cloudreve/Cloudreve/v4/inventory/types"
	"github.com/cloudreve/Cloudreve/v4/pkg/conf"
)

type extSQLiteImportLikeTask struct {
	*DBTask
	client  *ent.Client
	doCount atomic.Int32
	cleanup atomic.Int32
	done    chan struct{}
}

func (j *extSQLiteImportLikeTask) Do(ctx context.Context) (task.Status, error) {
	j.doCount.Add(1)
	// Cover the actual Ent UpdateOne checkpoint shape used by ImportTask,
	// then a representative file metadata write/read. This is deliberately
	// import-like worker compatibility, not a full ImportModule/E2E claim.
	if err := j.client.Task.UpdateOneID(j.ID()).SetPrivateState("synthetic-import-checkpoint").Exec(ctx); err != nil {
		return task.StatusError, err
	}
	created, err := j.client.File.Create().SetName(fmt.Sprintf("synthetic-import-%d", j.ID())).
		SetType(int(types.FileTypeFile)).SetOwnerID(j.Owner().ID).Save(ctx)
	if err != nil {
		return task.StatusError, err
	}
	read, err := j.client.File.Get(ctx, created.ID)
	if err != nil || read.Name != created.Name {
		return task.StatusError, fmt.Errorf("synthetic imported metadata readback failed: %w", err)
	}
	// An already-cancelled read must leave the pool available for the next
	// processing/completed transition. The driver's precise in-flight
	// cancellation window has a separate real single-SELECT regression.
	cancelled, cancel := context.WithCancel(ctx)
	cancel()
	if rows, err := j.client.QueryContext(cancelled, "SELECT 1"); !errors.Is(err, context.Canceled) {
		if rows != nil {
			_ = rows.Close()
		}
		return task.StatusError, fmt.Errorf("cancelled read returned %v", err)
	}
	return task.StatusCompleted, nil
}

func (j *extSQLiteImportLikeTask) Cleanup(context.Context) error {
	j.cleanup.Add(1)
	close(j.done)
	return nil
}

func TestEXTSQLiteSerializedImportLikeWorkersSurviveLifetimeRotation(t *testing.T) {
	f := newPersistenceFixture(t)
	f.d.DB().SetConnMaxLifetime(time.Nanosecond)
	q := persistenceQueue(f, inventory.NewTaskClient(f.c, conf.SQLiteDB, nil))
	q.Start()
	defer func() { q.Shutdown(); q.WaitTasks() }()
	jobs := make([]*extSQLiteImportLikeTask, 0, 20)
	for i := 0; i < 20; i++ {
		j := &extSQLiteImportLikeTask{DBTask: &DBTask{Task: f.model(t), DirectOwner: f.owner}, client: f.c, done: make(chan struct{})}
		jobs = append(jobs, j)
		if err := q.QueueTask(context.Background(), j); err != nil {
			t.Fatal(err)
		}
		select {
		case <-j.done:
		case <-time.After(3 * time.Second):
			t.Fatalf("serialized import-like worker %d stalled", i)
		}
	}
	q.Shutdown()
	q.WaitTasks()
	if q.SuccessTasks() != 20 || q.FailureTasks() != 0 || q.BusyWorkers() != 0 {
		t.Fatalf("worker lifecycle counters differ: success=%d failure=%d busy=%d", q.SuccessTasks(), q.FailureTasks(), q.BusyWorkers())
	}
	for _, j := range jobs {
		if j.doCount.Load() != 1 || j.cleanup.Load() != 1 {
			t.Fatal("SQLite lifecycle duplicated a task body or cleanup")
		}
		stored, err := f.other.Task.Get(context.Background(), j.ID())
		if err != nil || stored.Status != task.StatusCompleted {
			t.Fatalf("completed task not durable on independent connection: %v", err)
		}
		if _, ok := q.registry.Get(j.ID()); ok {
			t.Fatal("completed task left a registry entry")
		}
	}
	if f.d.DB().Stats().MaxLifetimeClosed < 20 {
		t.Fatal("regression did not actually exercise repeated connection rotation")
	}
}
