package dependency

import (
	"context"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/cloudreve/Cloudreve/v4/pkg/queue"
)

// A third-party queue without the optional lifetime join cannot be reaped on
// the assumption that worker shutdown also joined all actual task writers.
type unknownRetiredQueue struct {
	queue.Queue
	stopped bool
}

func (q *unknownRetiredQueue) Shutdown() { q.stopped = true }

type nonComparableRetiredQueue struct {
	queue.Queue
	payload []byte
	stops   *atomic.Int32
}

func (q nonComparableRetiredQueue) Shutdown()  { q.stops.Add(1) }
func (q nonComparableRetiredQueue) WaitTasks() { panic("unidentifiable queue must not be reaped") }

func retireProbe(t *testing.T, d *dependency, q queue.Queue) <-chan struct{} {
	t.Helper()
	d.mu.Lock()
	defer d.mu.Unlock()
	d.retireQueueLocked(q)
	return d.retiredReapers[q]
}

func requireRetiredQueues(t *testing.T, d *dependency, expected int) {
	t.Helper()
	d.mu.Lock()
	defer d.mu.Unlock()
	if len(d.retiredQueues) != expected {
		t.Fatalf("retired registry length = %d, want %d", len(d.retiredQueues), expected)
	}
	if expected == 0 && (d.retiredQueues != nil || d.retiredReapers != nil) {
		t.Fatal("empty retirement registry kept its backing storage/reaper map")
	}
}

func TestRetiredQueueRemainsUntilActualWritersReturn(t *testing.T) {
	d := &dependency{}
	q := newFinalDrainProbe()
	// A real Do goroutine may still access dependencies during cancellation.
	q.onJoin = func() { d.mu.Lock(); d.mu.Unlock() }
	joined := retireProbe(t, d, q)
	awaitFinalDrainSignal(t, q.stopped, "retired worker shutdown")
	awaitFinalDrainSignal(t, q.joining, "actual writer join outside dependency lock")
	requireRetiredQueues(t, d, 1)
	select {
	case <-joined:
		t.Fatal("active writer queue was reaped")
	default:
	}
	d.mu.Lock()
	backing := d.retiredQueues[:cap(d.retiredQueues)]
	d.mu.Unlock()
	close(q.release)
	awaitFinalDrainSignal(t, joined, "retired writer reaping")
	requireRetiredQueues(t, d, 0)
	for _, retained := range backing {
		if retained != nil {
			t.Fatal("reaper left a strong queue reference in the backing array")
		}
	}
}

func TestRetiredQueueDuplicateReapingRetainsUnknownImplementations(t *testing.T) {
	d := &dependency{}
	q, unknown := newFinalDrainProbe(), &unknownRetiredQueue{}
	first := retireProbe(t, d, q)
	second := retireProbe(t, d, q)
	if first == nil || first != second {
		t.Fatal("duplicate retirement launched a second lifetime reaper")
	}
	d.mu.Lock()
	d.retireQueueLocked(unknown)
	backing := d.retiredQueues[:cap(d.retiredQueues)]
	if !unknown.stopped || len(d.retiredReapers) != 1 {
		d.mu.Unlock()
		t.Fatal("unknown queue lifetime must remain conservatively tracked")
	}
	d.mu.Unlock()
	close(q.release)
	awaitFinalDrainSignal(t, first, "duplicate queue reaping")
	requireRetiredQueues(t, d, 1)
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.retiredQueues[0] != unknown || d.retiredReapers != nil {
		t.Fatal("reaping changed the unknown queue or retained a finished reaper")
	}
	for i := 1; i < len(backing); i++ {
		if backing[i] != nil {
			t.Fatal("compaction kept a duplicate queue in a vacated tail slot")
		}
	}
}

func TestRetiredQueueNonComparableLifetimeIsConservative(t *testing.T) {
	d := &dependency{}
	stops := &atomic.Int32{}
	q := nonComparableRetiredQueue{payload: []byte("synthetic"), stops: stops}
	d.mu.Lock()
	d.retireQueueLocked(q)
	if stops.Load() != 1 || len(d.retiredQueues) != 1 || d.retiredReapers != nil {
		d.mu.Unlock()
		t.Fatal("non-comparable implementation should be stopped and retained without a reaper")
	}
	d.mu.Unlock()
}

func TestRetiredQueueReaperAndFinalShutdownDoNotLoseWriterJoin(t *testing.T) {
	retired, current := newFinalDrainProbe(), newFinalDrainProbe()
	d := &dependency{thumbQueue: current}
	reaped := retireProbe(t, d, retired)
	awaitFinalDrainSignal(t, retired.joining, "retired writer join")
	done := make(chan error, 1)
	go func() { done <- d.Shutdown(context.Background()) }()
	awaitFinalDrainSignal(t, current.joining, "final current writer join")
	// Reaper now finishes its own join but must wait for final shutdown's
	// captured registry to finish before removing any captured entries.
	close(retired.release)
	requireRetiredQueues(t, d, 1)
	select {
	case err := <-done:
		t.Fatalf("final shutdown ignored current writer: %v", err)
	default:
	}
	close(current.release)
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("final shutdown and reaper deadlocked")
	}
	awaitFinalDrainSignal(t, reaped, "post-final no-op reaper")
	requireRetiredQueues(t, d, 0)
}

func TestRetiredQueueRepeatedReloadDoesNotGrowRegistry(t *testing.T) {
	d := &dependency{}
	for i := 0; i < 100; i++ {
		q := newFinalDrainProbe()
		close(q.release)
		done := retireProbe(t, d, q)
		awaitFinalDrainSignal(t, done, "completed retired queue reaping")
		requireRetiredQueues(t, d, 0)
	}
}

func TestRetiredQueueConcurrentReapersAndFinalShutdown(t *testing.T) {
	const count = 32
	d := &dependency{}
	queues := make([]*finalDrainProbe, count)
	completed := make([]<-chan struct{}, count)
	for i := range queues {
		queues[i] = newFinalDrainProbe()
		completed[i] = retireProbe(t, d, queues[i])
	}
	done := make(chan error, 1)
	start := make(chan struct{})
	var released sync.WaitGroup
	for _, q := range queues {
		released.Add(1)
		go func(q *finalDrainProbe) {
			defer released.Done()
			<-start
			close(q.release)
		}(q)
	}
	go func() { <-start; done <- d.Shutdown(context.Background()) }()
	close(start)
	released.Wait()
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("concurrent reapers and final shutdown did not finish")
	}
	for _, signal := range completed {
		awaitFinalDrainSignal(t, signal, "concurrent reaper completion")
	}
	requireRetiredQueues(t, d, 0)
}
