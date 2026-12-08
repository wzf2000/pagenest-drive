package dependency

import (
	"context"
	"sync"
	"testing"
	"time"

	"github.com/cloudreve/Cloudreve/v4/pkg/queue"
)

type finalDrainProbe struct {
	queue.Queue
	stopped, joining, release chan struct{}
	stopOnce, joinOnce        sync.Once
	onShutdown                func()
	onJoin                    func()
}

func newFinalDrainProbe() *finalDrainProbe {
	return &finalDrainProbe{stopped: make(chan struct{}), joining: make(chan struct{}), release: make(chan struct{})}
}

func (q *finalDrainProbe) Shutdown() {
	q.stopOnce.Do(func() {
		if q.onShutdown != nil {
			q.onShutdown()
		}
		close(q.stopped)
	})
}

func (q *finalDrainProbe) WaitTasks() {
	q.joinOnce.Do(func() {
		if q.onJoin != nil {
			q.onJoin()
		}
		close(q.joining)
	})
	<-q.release
}

func awaitFinalDrainSignal(t *testing.T, signal <-chan struct{}, label string) {
	t.Helper()
	select {
	case <-signal:
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for " + label)
	}
}

func TestFinalShutdownJoinsCurrentAndRetiredQueuesWithoutDependencyMutex(t *testing.T) {
	current, retired := newFinalDrainProbe(), newFinalDrainProbe()
	d := &dependency{thumbQueue: current, retiredQueues: []queue.Queue{retired}}
	for _, q := range []*finalDrainProbe{current, retired} {
		// Real tasks can still retrieve dependencies while they honor cancel.
		q.onShutdown = func() { d.mu.Lock(); d.mu.Unlock() }
		q.onJoin = func() { d.mu.Lock(); d.mu.Unlock() }
	}
	done := make(chan error, 1)
	go func() { done <- d.Shutdown(context.Background()) }()
	awaitFinalDrainSignal(t, current.joining, "current queue join")
	awaitFinalDrainSignal(t, retired.joining, "retired queue join")
	select {
	case err := <-done:
		t.Fatalf("shutdown returned before actual writers: %v", err)
	case <-time.After(30 * time.Millisecond):
	}
	close(retired.release)
	select {
	case err := <-done:
		t.Fatalf("shutdown ignored current queue writers: %v", err)
	case <-time.After(30 * time.Millisecond):
	}
	close(current.release)
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("shutdown did not finish after both queue writers exited")
	}
	d.mu.Lock()
	remaining := len(d.retiredQueues)
	d.mu.Unlock()
	if remaining != 0 {
		t.Fatalf("joined retired queues were retained: %d", remaining)
	}
}

func TestFinalShutdownRejectsNewQueueDuringDrain(t *testing.T) {
	current, late := newFinalDrainProbe(), newFinalDrainProbe()
	d := &dependency{thumbQueue: current}
	done := make(chan error, 1)
	go func() { done <- d.Shutdown(context.Background()) }()
	awaitFinalDrainSignal(t, current.joining, "current queue join")
	// HTTP/cron should already have stopped. If an unexpected producer still
	// changes queues, final drain must not claim a safe checkpoint boundary.
	d.mu.Lock()
	d.retiredQueues = append(d.retiredQueues, late)
	d.mu.Unlock()
	close(current.release)
	select {
	case err := <-done:
		if err == nil {
			t.Fatal("queue added during drain was silently ignored")
		}
	case <-time.After(2 * time.Second):
		t.Fatal("shutdown failed to report new queue")
	}
	d.mu.Lock()
	remaining := len(d.retiredQueues)
	d.mu.Unlock()
	if remaining != 1 {
		t.Fatalf("unjoined late queue must remain available for recovery, got %d", remaining)
	}
}
