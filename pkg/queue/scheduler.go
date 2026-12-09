package queue

import (
	"errors"
	"github.com/wzf2000/pagenest-drive/pkg/logging"
	"sync"
	"time"
)

var (
	// ErrQueueShutdown the queue is released and closed.
	ErrQueueShutdown = errors.New("queue has been closed and released")
	// ErrMaxCapacity Maximum size limit reached
	ErrMaxCapacity = errors.New("golang-queue: maximum size limit reached")
	// ErrNoTaskInQueue there is nothing in the queue
	ErrNoTaskInQueue = errors.New("golang-queue: no Task in queue")
	// ErrNilTask prevents a nil entry from panicking a later Request.
	ErrNilTask = errors.New("golang-queue: cannot queue a nil Task")
)

type (
	Scheduler interface {
		// Queue add a new Task into the queue
		Queue(task Task) error
		// Request get a new Task from the queue
		Request() (Task, error)
		// Shutdown stop all worker
		Shutdown() error
	}
	fifoScheduler struct {
		sync.Mutex
		taskQueue taskHeap
		capacity  int
		count     int
		exit      chan struct{}
		logger    logging.Logger
		stopOnce  sync.Once
		stopFlag  int32
	}
	taskHeap []Task
)

// Queue send Task to the buffer channel
func (s *fifoScheduler) Queue(task Task) error {
	s.Lock()
	defer s.Unlock()
	if s.stopFlag == 1 {
		return ErrQueueShutdown
	}
	if task == nil {
		return ErrNilTask
	}
	if s.capacity > 0 && s.count >= s.capacity {
		return ErrMaxCapacity
	}

	s.taskQueue.Push(task)
	s.count++

	return nil
}

// Request a new Task from channel
func (s *fifoScheduler) Request() (Task, error) {
	s.Lock()
	defer s.Unlock()
	if s.stopFlag == 1 {
		return nil, ErrQueueShutdown
	}

	if s.count == 0 {
		return nil, ErrNoTaskInQueue
	}
	// The existing implementation is a stack, not a container/heap priority
	// queue. Keep the last-in-first-out order among eligible tasks, but do not
	// let a suspended task at the tail starve ready tasks underneath it.
	now := time.Now().Unix()
	for i := len(s.taskQueue) - 1; i >= 0; i-- {
		if s.taskQueue[i].ResumeTime() > now {
			continue
		}
		data := s.taskQueue[i]
		copy(s.taskQueue[i:], s.taskQueue[i+1:])
		s.taskQueue.Pop() // Clears the vacated backing-array slot as well.
		s.count--
		return data, nil
	}

	return nil, ErrNoTaskInQueue
}

// Shutdown the worker
func (s *fifoScheduler) Shutdown() error {
	s.Lock()
	defer s.Unlock()
	if s.stopFlag == 1 {
		return ErrQueueShutdown
	}
	s.stopFlag = 1
	// Do not discard pending tasks here: slave tasks can be memory-only, and
	// persistence/recovery decisions belong to the queue's lifecycle owner.

	return nil
}

// NewFifoScheduler for create new Scheduler instance
func NewFifoScheduler(queueSize int, logger logging.Logger) Scheduler {
	w := &fifoScheduler{
		taskQueue: make(taskHeap, 0, 2),
		capacity:  queueSize,
		logger:    logger,
	}

	return w
}

// Implement heap.Interface
func (h taskHeap) Len() int {
	return len(h)
}

func (h taskHeap) Less(i, j int) bool {
	return h[i].ResumeTime() < h[j].ResumeTime()
}

func (h taskHeap) Swap(i, j int) {
	h[i], h[j] = h[j], h[i]
}

func (h *taskHeap) Push(x any) {
	*h = append(*h, x.(Task))
}

func (h *taskHeap) Pop() any {
	old := *h
	n := len(old)
	x := old[n-1]
	old[n-1] = nil // A shortened slice still keeps its backing array alive.
	*h = old[0 : n-1]
	return x
}
