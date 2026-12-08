package queue

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/cloudreve/Cloudreve/v4/ent/task"
	"github.com/cloudreve/Cloudreve/v4/pkg/logging"
)

// Only Do is overridden: the existing DBTask provides the Task metadata.
type shutdownTestTask struct {
	*DBTask
	do func(context.Context) (task.Status, error)
}

func (t *shutdownTestTask) Do(ctx context.Context) (task.Status, error) { return t.do(ctx) }

func shutdownTestQueue() *queue {
	return New(logging.NewConsoleLogger(logging.LevelError), nil, nil, nil,
		WithMaxTaskExecution(time.Minute), WithMaxRetry(0)).(*queue)
}

func waitForSignal(t *testing.T, signal <-chan struct{}, description string) {
	t.Helper()
	select {
	case <-signal:
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for " + description)
	}
}

func requireStillWaiting(t *testing.T, signal <-chan struct{}, description string) {
	t.Helper()
	select {
	case <-signal:
		t.Fatal(description + " returned while Task.Do was still executing")
	case <-time.After(30 * time.Millisecond):
	}
}

func TestShutdownWaitTasksJoinsCanceledTaskDo(t *testing.T) {
	q := shutdownTestQueue()
	started, canceled, release, exited := make(chan struct{}), make(chan struct{}), make(chan struct{}), make(chan struct{})
	job := &shutdownTestTask{DBTask: &DBTask{}, do: func(ctx context.Context) (task.Status, error) {
		defer close(exited)
		close(started)
		<-ctx.Done()
		close(canceled)
		<-release // Deliberately delay honoring cancellation, as storage code may.
		return task.StatusCompleted, nil
	}}
	workerReturned := make(chan struct{})
	q.routineGroup.Run(func() {
		defer close(workerReturned)
		_, err := q.run(q.rootCtx, job)
		if !errors.Is(err, context.Canceled) {
			t.Errorf("worker cancellation error = %v", err)
		}
	})
	waitForSignal(t, started, "Task.Do start")
	// Make the context branch win before quit is closed. The quit branch
	// already waits for Do; it is the context branch that formerly escaped.
	q.cancel()
	waitForSignal(t, canceled, "Task.Do cancellation")
	waitForSignal(t, workerReturned, "worker context cancellation return")
	q.Shutdown() // Preserve runtime reload's existing worker-only join.
	joined, concurrentJoin := make(chan struct{}), make(chan struct{})
	go func() { q.WaitTasks(); close(joined) }()
	go func() { q.WaitTasks(); close(concurrentJoin) }()
	requireStillWaiting(t, joined, "WaitTasks")
	requireStillWaiting(t, concurrentJoin, "concurrent WaitTasks")
	close(release)
	waitForSignal(t, exited, "Task.Do exit")
	waitForSignal(t, joined, "WaitTasks completion")
	waitForSignal(t, concurrentJoin, "concurrent WaitTasks completion")
}

func TestShutdownWaitTasksJoinsTimedOutTaskDo(t *testing.T) {
	q := shutdownTestQueue()
	started, release := make(chan struct{}), make(chan struct{})
	job := &shutdownTestTask{DBTask: &DBTask{}, do: func(ctx context.Context) (task.Status, error) {
		close(started)
		<-ctx.Done()
		<-release
		return task.StatusCompleted, nil
	}}
	ctx, cancel := context.WithTimeout(q.rootCtx, 20*time.Millisecond)
	defer cancel()
	workerReturned := make(chan struct{})
	q.routineGroup.Run(func() {
		defer close(workerReturned)
		_, err := q.run(ctx, job)
		if !errors.Is(err, context.DeadlineExceeded) {
			t.Errorf("worker deadline error = %v", err)
		}
	})
	waitForSignal(t, started, "Task.Do start")
	waitForSignal(t, workerReturned, "worker deadline return")
	q.Shutdown()
	stopped := make(chan struct{})
	go func() { q.WaitTasks(); close(stopped) }()
	requireStillWaiting(t, stopped, "WaitTasks after worker timeout")
	close(release)
	waitForSignal(t, stopped, "Shutdown after actual task exit")
}

func TestShutdownWaitTasksJoinsNormalAndPanickingTaskDo(t *testing.T) {
	for _, panics := range []bool{false, true} {
		name := "normal"
		if panics {
			name = "panic"
		}
		t.Run(name, func(t *testing.T) {
			q := shutdownTestQueue()
			job := &shutdownTestTask{DBTask: &DBTask{}, do: func(context.Context) (task.Status, error) {
				if panics {
					panic("synthetic task panic")
				}
				return task.StatusCompleted, nil
			}}
			finished := make(chan struct{})
			q.routineGroup.Run(func() {
				defer close(finished)
				defer func() {
					if recovered := recover(); (recovered != nil) != panics {
						t.Errorf("panic behavior changed: %v", recovered)
					}
				}()
				status, err := q.run(q.rootCtx, job)
				if !panics && (err != nil || status != task.StatusCompleted) {
					t.Errorf("normal result = %q, %v", status, err)
				}
			})
			waitForSignal(t, finished, "task outcome")
			stopped := make(chan struct{})
			go func() { q.Shutdown(); q.WaitTasks(); close(stopped) }()
			waitForSignal(t, stopped, "Shutdown without leaked task counter")
		})
	}
}
