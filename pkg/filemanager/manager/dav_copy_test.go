package manager

import (
	"context"
	"encoding/json"
	"errors"
	"testing"

	"github.com/cloudreve/Cloudreve/v4/application/dependency"
	"github.com/cloudreve/Cloudreve/v4/ent"
	"github.com/cloudreve/Cloudreve/v4/ent/task"
	"github.com/cloudreve/Cloudreve/v4/inventory"
	"github.com/cloudreve/Cloudreve/v4/pkg/filemanager/fs"
	"github.com/cloudreve/Cloudreve/v4/pkg/filemanager/fs/dbfs"
	"github.com/cloudreve/Cloudreve/v4/pkg/logging"
	"github.com/cloudreve/Cloudreve/v4/pkg/queue"
)

type davRecycleTestFS struct {
	fs.FileSystem
	err           error
	stale         []fs.Entity
	missingOutbox bool
}

func (f davRecycleTestFS) MoveOrCopy(ctx context.Context, _ []*fs.URI, _ *fs.URI, _ bool) error {
	if f.err != nil {
		return f.err
	}
	if opts := dbfs.DAVCopyMoveOptionsFromContext(ctx); opts != nil {
		opts.StaleEntities = f.stale
		if len(f.stale) > 0 && !f.missingOutbox {
			ids := make([]int, len(f.stale))
			for i, e := range f.stale {
				ids[i] = e.ID()
			}
			state, _ := json.Marshal(ExplicitEntityRecycleTaskState{EntityIDs: ids})
			opts.RecycleTask = &ent.Task{ID: 93, Status: task.StatusQueued, Type: queue.ExplicitEntityRecycleTaskType, PrivateState: string(state)}
			opts.RecycleTask.SetUser(inventory.UserFromContext(ctx))
		}
	}
	return nil
}

type davRecycleEntity struct {
	fs.Entity
	id int
}

func (e davRecycleEntity) ID() int { return e.id }

type davRecycleTestQueue struct {
	queue.Queue
	err   error
	tasks []queue.Task
}

func (q *davRecycleTestQueue) QueueTask(_ context.Context, task queue.Task) error {
	q.tasks = append(q.tasks, task)
	return q.err
}

type davRecycleTestDep struct {
	dependency.Dep
	q queue.Queue
}

func (d davRecycleTestDep) EntityRecycleQueue(context.Context) queue.Queue { return d.q }

func TestDAVCopyMoveSchedulesOnlyCommittedReplacementEntities(t *testing.T) {
	failure := errors.New("simulated rollback")
	for _, tc := range []struct {
		name                        string
		dav                         bool
		fsError, errorQueue         error
		stale                       []fs.Entity
		wantTasks                   int
		wantErr                     bool
		missingOutbox, wantDeferred bool
	}{
		{name: "ordinary web copy unchanged", wantTasks: 0},
		{name: "DAV creation without overwritten entity", dav: true, wantTasks: 0},
		{name: "transaction failure never recycles", dav: true, fsError: failure, stale: []fs.Entity{davRecycleEntity{id: 9}}, wantTasks: 0, wantErr: true},
		{name: "successful replacement queues normal recycler", dav: true, stale: []fs.Entity{davRecycleEntity{id: 9}, davRecycleEntity{id: 12}}, wantTasks: 1},
		{name: "committed queue failure remains successful and explicitly deferred", dav: true, stale: []fs.Entity{davRecycleEntity{id: 9}}, errorQueue: errors.New("queue unavailable"), wantTasks: 1, wantDeferred: true},
		{name: "missing committed outbox is not disguised as rollback", dav: true, stale: []fs.Entity{davRecycleEntity{id: 9}}, missingOutbox: true, wantDeferred: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			q := &davRecycleTestQueue{err: tc.errorQueue}
			m := &manager{fs: davRecycleTestFS{err: tc.fsError, stale: tc.stale, missingOutbox: tc.missingOutbox}, dep: davRecycleTestDep{q: q}, l: logging.NewConsoleLogger(logging.LevelError)}
			ctx := context.WithValue(context.Background(), inventory.UserCtx{}, &ent.User{ID: 17})
			opts := &dbfs.DAVCopyMoveOptions{DestinationName: "copy.txt", Overwrite: true}
			if tc.dav {
				ctx = dbfs.WithDAVCopyMove(ctx, opts)
			}
			err := m.MoveOrCopy(ctx, nil, nil, true)
			if (err != nil) != tc.wantErr || len(q.tasks) != tc.wantTasks {
				t.Fatalf("err=%v tasks=%d", err, len(q.tasks))
			}
			if opts.CleanupDeferred != tc.wantDeferred {
				t.Fatalf("cleanupDeferred=%v", opts.CleanupDeferred)
			}
			if len(q.tasks) > 0 {
				task, ok := q.tasks[0].(*ExplicitEntityRecycleTask)
				if !ok || task.Owner().ID != 17 {
					t.Fatal("replacement did not use owner-scoped normal recycler")
				}
				if !task.Persisted() || task.ID() != 93 || task.Status() != "queued" {
					t.Fatal("manager replaced durable outbox with a new transient task")
				}
				var state ExplicitEntityRecycleTaskState
				if err := json.Unmarshal([]byte(task.State()), &state); err != nil {
					t.Fatal(err)
				}
				if len(state.EntityIDs) != len(tc.stale) {
					t.Fatal("wrong replacement entities")
				}
				for i, id := range state.EntityIDs {
					if id != tc.stale[i].ID() {
						t.Fatal("entity identity changed")
					}
				}
			}
		})
	}
}
