package queue

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/wzf2000/pagenest-drive/ent/task"
	"github.com/wzf2000/pagenest-drive/pkg/logging"
)

type schedulerTestTask struct {
	*DBTask
	id     int
	resume atomic.Int64
}

func newSchedulerTestTask(id int, resume int64) *schedulerTestTask {
	t := &schedulerTestTask{DBTask: &DBTask{}, id: id}
	t.resume.Store(resume)
	return t
}

func (t *schedulerTestTask) Do(context.Context) (task.Status, error) {
	return task.StatusCompleted, nil
}

func (t *schedulerTestTask) ResumeTime() int64 { return t.resume.Load() }

func newSchedulerForTest(capacity int) *fifoScheduler {
	return NewFifoScheduler(capacity, logging.NewConsoleLogger(logging.LevelError)).(*fifoScheduler)
}

func requireSchedulerStorage(t *testing.T, s *fifoScheduler, count int) {
	t.Helper()
	s.Lock()
	defer s.Unlock()
	if s.count != count || len(s.taskQueue) != count {
		t.Fatalf("count/length = %d/%d, want %d", s.count, len(s.taskQueue), count)
	}
	for i, entry := range s.taskQueue[:cap(s.taskQueue)] {
		if i < count && entry == nil {
			t.Errorf("nil active task at %d", i)
		}
		if i >= count && entry != nil {
			t.Errorf("popped task retained in backing-array slot %d", i)
		}
	}
}

func TestSchedulerEmptyCapacityAndNilTask(t *testing.T) {
	s := newSchedulerForTest(1)
	requireSchedulerStorage(t, s, 0)
	if got, err := s.Request(); got != nil || !errors.Is(err, ErrNoTaskInQueue) {
		t.Fatalf("empty Request = %v, %v", got, err)
	}
	if err := s.Queue(nil); !errors.Is(err, ErrNilTask) {
		t.Fatalf("nil Queue error = %v", err)
	}
	a, b := newSchedulerTestTask(1, 0), newSchedulerTestTask(2, 0)
	if err := s.Queue(a); err != nil {
		t.Fatal(err)
	}
	if err := s.Queue(b); !errors.Is(err, ErrMaxCapacity) {
		t.Fatalf("capacity Queue error = %v", err)
	}
	if got, err := s.Request(); got != a || err != nil {
		t.Fatalf("Request = %v, %v", got, err)
	}
	if err := s.Queue(b); err != nil {
		t.Fatalf("freed capacity was not reusable: %v", err)
	}
	requireSchedulerStorage(t, s, 1)
}

func TestSchedulerPreservesEligibleStackOrderAndBypassesSuspendedTasks(t *testing.T) {
	s := newSchedulerForTest(0)
	readyOld, readyNew := newSchedulerTestTask(1, 0), newSchedulerTestTask(2, time.Now().Unix()-1)
	futureOld, futureNew := newSchedulerTestTask(3, time.Now().Unix()+3600), newSchedulerTestTask(4, time.Now().Unix()+7200)
	for _, job := range []Task{readyOld, futureOld, readyNew, futureNew} {
		if err := s.Queue(job); err != nil {
			t.Fatal(err)
		}
	}
	for _, expected := range []Task{readyNew, readyOld} {
		if got, err := s.Request(); got != expected || err != nil {
			t.Fatalf("ready order changed or future task blocked it: got %v, %v; want %v", got, err, expected)
		}
	}
	requireSchedulerStorage(t, s, 2)
	if got, err := s.Request(); got != nil || !errors.Is(err, ErrNoTaskInQueue) {
		t.Fatalf("future task became eligible early: %v, %v", got, err)
	}
	// The deadline is read at request time rather than cached on enqueue.
	futureOld.resume.Store(0)
	if got, err := s.Request(); got != futureOld || err != nil {
		t.Fatalf("resumed task = %v, %v", got, err)
	}
	futureNew.resume.Store(0)
	if got, err := s.Request(); got != futureNew || err != nil {
		t.Fatalf("last resumed task = %v, %v", got, err)
	}
	requireSchedulerStorage(t, s, 0)
}

func TestSchedulerPopReleasesBackingArrayReference(t *testing.T) {
	job := newSchedulerTestTask(1, 0)
	h := make(taskHeap, 1, 8)
	h[0] = job
	backing := h[:cap(h)]
	if got := h.Pop(); got != job || len(h) != 0 {
		t.Fatal("Pop did not return the final task")
	}
	if backing[0] != nil {
		t.Fatal("Pop retained a reference to the task in the backing array")
	}
	// Exercise middle removal too, where copy must not duplicate a survivor
	// into a retained tail slot.
	s := newSchedulerForTest(0)
	for i := 0; i < 128; i++ {
		resume := int64(0)
		if i%2 != 0 {
			resume = time.Now().Unix() + 3600
		}
		if err := s.Queue(newSchedulerTestTask(i, resume)); err != nil {
			t.Fatal(err)
		}
	}
	for i := 0; i < 64; i++ {
		if _, err := s.Request(); err != nil {
			t.Fatal(err)
		}
		requireSchedulerStorage(t, s, 127-i)
	}
}

func TestSchedulerConcurrentCapacityIsExact(t *testing.T) {
	const capacity, callers = 7, 128
	s := newSchedulerForTest(capacity)
	start := make(chan struct{})
	var wg sync.WaitGroup
	var accepted atomic.Int64
	for i := 0; i < callers; i++ {
		wg.Add(1)
		go func(id int) {
			defer wg.Done()
			<-start
			err := s.Queue(newSchedulerTestTask(id, 0))
			if err == nil {
				accepted.Add(1)
			} else if !errors.Is(err, ErrMaxCapacity) {
				t.Errorf("unexpected Queue error = %v", err)
			}
		}(i)
	}
	close(start)
	wg.Wait()
	if got := accepted.Load(); got != capacity {
		t.Fatalf("capacity race accepted %d tasks, want %d", got, capacity)
	}
	requireSchedulerStorage(t, s, capacity)
}

func TestSchedulerConcurrentEmptyRequestsNeverUnderflow(t *testing.T) {
	s := newSchedulerForTest(0)
	job := newSchedulerTestTask(1, 0)
	if err := s.Queue(job); err != nil {
		t.Fatal(err)
	}
	start := make(chan struct{})
	var wg sync.WaitGroup
	var accepted atomic.Int64
	for i := 0; i < 64; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			got, err := s.Request()
			if err == nil {
				if got != job {
					t.Error("Request returned a different task")
				}
				accepted.Add(1)
			} else if got != nil || !errors.Is(err, ErrNoTaskInQueue) {
				t.Errorf("unexpected Request = %v, %v", got, err)
			}
		}()
	}
	close(start)
	wg.Wait()
	if accepted.Load() != 1 {
		t.Fatalf("the same task was returned %d times", accepted.Load())
	}
	requireSchedulerStorage(t, s, 0)
}

func TestSchedulerShutdownIsLinearizedAndPreservesPendingTasks(t *testing.T) {
	s := newSchedulerForTest(0)
	job := newSchedulerTestTask(1, 0)
	if err := s.Queue(job); err != nil {
		t.Fatal(err)
	}
	start := make(chan struct{})
	var wg sync.WaitGroup
	var stopped atomic.Int64
	for i := 0; i < 32; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			if err := s.Shutdown(); err == nil {
				stopped.Add(1)
			} else if !errors.Is(err, ErrQueueShutdown) {
				t.Errorf("unexpected Shutdown = %v", err)
			}
		}()
	}
	close(start)
	wg.Wait()
	if stopped.Load() != 1 {
		t.Fatalf("Shutdown succeeded %d times, want once", stopped.Load())
	}
	if err := s.Queue(newSchedulerTestTask(2, 0)); !errors.Is(err, ErrQueueShutdown) {
		t.Fatalf("Queue after Shutdown = %v", err)
	}
	if got, err := s.Request(); got != nil || !errors.Is(err, ErrQueueShutdown) {
		t.Fatalf("Request after Shutdown = %v, %v", got, err)
	}
	requireSchedulerStorage(t, s, 1)
	if s.taskQueue[0] != job {
		t.Fatal("Shutdown silently discarded the pending task")
	}
}

func TestSchedulerConcurrentQueueRequestAndShutdown(t *testing.T) {
	const producers, perProducer, consumers = 8, 128, 8
	s := newSchedulerForTest(0)
	start := make(chan struct{})
	var producersDone, consumersDone sync.WaitGroup
	var accepted atomic.Int64
	var gotMu sync.Mutex
	gotIDs := make(map[int]struct{})
	for producer := 0; producer < producers; producer++ {
		producersDone.Add(1)
		go func(producer int) {
			defer producersDone.Done()
			<-start
			for n := 0; n < perProducer; n++ {
				if err := s.Queue(newSchedulerTestTask(producer*perProducer+n, 0)); err == nil {
					accepted.Add(1)
				} else if !errors.Is(err, ErrQueueShutdown) {
					t.Errorf("unexpected producer error = %v", err)
				}
			}
		}(producer)
	}
	for consumer := 0; consumer < consumers; consumer++ {
		consumersDone.Add(1)
		go func() {
			defer consumersDone.Done()
			<-start
			// Finite attempts exercise the empty path without unbounded polling.
			for n := 0; n < producers*perProducer; n++ {
				job, err := s.Request()
				if err != nil {
					if !errors.Is(err, ErrNoTaskInQueue) && !errors.Is(err, ErrQueueShutdown) {
						t.Errorf("unexpected consumer error = %v", err)
					}
					continue
				}
				gotMu.Lock()
				id := job.(*schedulerTestTask).id
				if _, duplicate := gotIDs[id]; duplicate {
					t.Errorf("task %d returned twice", id)
				}
				gotIDs[id] = struct{}{}
				gotMu.Unlock()
			}
		}()
	}
	close(start)
	producersDone.Wait()
	if err := s.Shutdown(); err != nil {
		t.Fatal(err)
	}
	consumersDone.Wait()
	s.Lock()
	defer s.Unlock()
	if s.count != len(s.taskQueue) || int(accepted.Load()) != len(gotIDs)+s.count {
		t.Fatalf("task accounting mismatch: accepted=%d requested=%d pending=%d/%d", accepted.Load(), len(gotIDs), s.count, len(s.taskQueue))
	}
	for _, job := range s.taskQueue {
		if _, duplicate := gotIDs[job.(*schedulerTestTask).id]; duplicate {
			t.Error("returned task still pending")
		}
	}
}
