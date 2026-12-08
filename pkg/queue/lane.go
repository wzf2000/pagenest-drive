package queue

import (
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/cloudreve/Cloudreve/v4/pkg/logging"
)

// Lane distinguishes interactive low-latency work from heavy background jobs.
type Lane string

const (
	LaneInteractive Lane = "interactive"
	LaneBackground  Lane = "background"
)

// LaneAwareTask allows tasks to explicitly declare their scheduling lane.
type LaneAwareTask interface {
	Lane() Lane
}

// LaneStats summarizes backlog and active concurrency for a single lane.
type LaneStats struct {
	Lane           Lane `json:"lane"`
	Pending        int  `json:"pending"`
	Ready          int  `json:"ready"`
	Suspending     int  `json:"suspending"`
	Active         int  `json:"active"`
	ConcurrencyCap int  `json:"concurrency_cap,omitempty"`
}

// QueueStats captures aggregate and per-lane operational queue telemetry.
type QueueStats struct {
	Name            string             `json:"name"`
	DefaultLane     Lane               `json:"default_lane"`
	WorkerCount     int                `json:"worker_count"`
	BusyWorkers     int                `json:"busy_workers"`
	PendingTasks    int                `json:"pending_tasks"`
	ReadyTasks      int                `json:"ready_tasks"`
	SuspendingTasks int                `json:"suspending_tasks"`
	SubmittedTasks  int                `json:"submitted_tasks"`
	SuccessTasks    int                `json:"success_tasks"`
	FailureTasks    int                `json:"failure_tasks"`
	DeadLetterTasks int                `json:"dead_letter_tasks"`
	Lanes           map[Lane]LaneStats `json:"lanes,omitempty"`
}

// LaneScheduler extends Scheduler with priority-lane dispatch and backlog visibility.
type LaneScheduler interface {
	Scheduler
	RequestEligible(canReserve func(Lane) bool) (Task, Lane, error)
	LaneStats() map[Lane]LaneStats
	PendingCount() int
}

func normalizeLane(lane Lane) Lane {
	switch strings.ToLower(strings.TrimSpace(string(lane))) {
	case string(LaneInteractive):
		return LaneInteractive
	case string(LaneBackground):
		return LaneBackground
	default:
		return ""
	}
}

// DefaultTaskLane maps a persisted/in-memory task type onto its default scheduling lane.
func DefaultTaskLane(taskType string, fallback Lane) Lane {
	switch taskType {
	case ThumbTaskType, MediaMetaTaskType:
		return LaneInteractive
	case CreateArchiveTaskType,
		ExtractArchiveTaskType,
		RelocateTaskType,
		ImportTaskType,
		RemoteDownloadTaskType,
		EntityRecycleRoutineTaskType,
		ExplicitEntityRecycleTaskType,
		UploadSentinelCheckTaskType,
		SlaveCreateArchiveTaskType,
		SlaveExtractArchiveType,
		SlaveUploadTaskType:
		return LaneBackground
	default:
		if normalized := normalizeLane(fallback); normalized != "" {
			return normalized
		}
		return LaneInteractive
	}
}

// ResolveTaskLane determines the effective scheduling lane for t.
func ResolveTaskLane(t Task, fallback Lane) Lane {
	if t == nil {
		if normalized := normalizeLane(fallback); normalized != "" {
			return normalized
		}
		return LaneInteractive
	}
	if aware, ok := t.(LaneAwareTask); ok {
		if normalized := normalizeLane(aware.Lane()); normalized != "" {
			return normalized
		}
	}
	return DefaultTaskLane(t.Type(), fallback)
}

// ConcurrencyLimiter caps total concurrent execution across one or more queues/lanes.
type ConcurrencyLimiter struct {
	limit  int
	mu     sync.Mutex
	active int
	nextID uint64
	wakers map[uint64]func()
}

// NewConcurrencyLimiter creates a bounded concurrency gate. Non-positive limits allow
// unbounded execution while still tracking active count cleanly.
func NewConcurrencyLimiter(limit int) *ConcurrencyLimiter {
	return &ConcurrencyLimiter{
		limit: limit,
	}
}

// Limit returns the configured maximum concurrency (<= 0 means unbounded).
func (l *ConcurrencyLimiter) Limit() int {
	if l == nil {
		return 0
	}
	return l.limit
}

// Active returns the current number of held slots.
func (l *ConcurrencyLimiter) Active() int {
	if l == nil {
		return 0
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.active
}

// TryAcquire reserves one execution slot without blocking.
func (l *ConcurrencyLimiter) TryAcquire() bool {
	if l == nil {
		return true
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.limit > 0 && l.active >= l.limit {
		return false
	}
	l.active++
	return true
}

// Release frees one slot and notifies subscribed dispatchers immediately.
func (l *ConcurrencyLimiter) Release() {
	if l == nil {
		return
	}
	l.mu.Lock()
	if l.active > 0 {
		l.active--
	}
	var callbacks []func()
	if len(l.wakers) > 0 {
		callbacks = make([]func(), 0, len(l.wakers))
		for _, fn := range l.wakers {
			callbacks = append(callbacks, fn)
		}
	}
	l.mu.Unlock()

	for _, fn := range callbacks {
		fn()
	}
}

func (l *ConcurrencyLimiter) addWakeListener(fn func()) uint64 {
	if l == nil || fn == nil {
		return 0
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.wakers == nil {
		l.wakers = make(map[uint64]func())
	}
	l.nextID++
	id := l.nextID
	l.wakers[id] = fn
	return id
}

func (l *ConcurrencyLimiter) removeWakeListener(id uint64) {
	if l == nil || id == 0 {
		return
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	delete(l.wakers, id)
}

type priorityScheduler struct {
	mu           sync.Mutex
	capacity     int
	fallbackLane Lane
	interactive  taskHeap
	background   taskHeap
	logger       logging.Logger
	stopOnce     sync.Once
	stopFlag     int32
}

// NewPriorityScheduler creates a two-lane scheduler that prioritizes interactive tasks
// over background tasks while keeping each lane's suspended-task bypass semantics intact.
func NewPriorityScheduler(queueSize int, fallbackLane Lane, logger logging.Logger) LaneScheduler {
	if normalized := normalizeLane(fallbackLane); normalized != "" {
		fallbackLane = normalized
	} else {
		fallbackLane = LaneInteractive
	}
	return &priorityScheduler{
		capacity:     queueSize,
		fallbackLane: fallbackLane,
		interactive:  make(taskHeap, 0, 2),
		background:   make(taskHeap, 0, 2),
		logger:       logger,
	}
}

func (s *priorityScheduler) Queue(task Task) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if atomic.LoadInt32(&s.stopFlag) == 1 {
		return ErrQueueShutdown
	}
	if task == nil {
		return ErrNilTask
	}
	if s.capacity > 0 && len(s.interactive)+len(s.background) >= s.capacity {
		return ErrMaxCapacity
	}

	switch ResolveTaskLane(task, s.fallbackLane) {
	case LaneBackground:
		s.background.Push(task)
	default:
		s.interactive.Push(task)
	}
	return nil
}

func (s *priorityScheduler) Request() (Task, error) {
	t, _, err := s.RequestEligible(nil)
	return t, err
}

func (s *priorityScheduler) RequestEligible(canReserve func(Lane) bool) (Task, Lane, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if atomic.LoadInt32(&s.stopFlag) == 1 {
		return nil, "", ErrQueueShutdown
	}
	if len(s.interactive)+len(s.background) == 0 {
		return nil, "", ErrNoTaskInQueue
	}

	now := time.Now().Unix()
	if t, ok := popReadyFromLane(&s.interactive, now, LaneInteractive, canReserve); ok {
		return t, LaneInteractive, nil
	}
	if t, ok := popReadyFromLane(&s.background, now, LaneBackground, canReserve); ok {
		return t, LaneBackground, nil
	}
	return nil, "", ErrNoTaskInQueue
}

func popReadyFromLane(h *taskHeap, now int64, lane Lane, canReserve func(Lane) bool) (Task, bool) {
	heapRef := *h
	for i := len(heapRef) - 1; i >= 0; i-- {
		if heapRef[i].ResumeTime() > now {
			continue
		}
		// Only attempt slot reservation once a ready task in this lane is confirmed.
		if canReserve != nil && !canReserve(lane) {
			return nil, false
		}
		data := heapRef[i]
		copy(heapRef[i:], heapRef[i+1:])
		h.Pop()
		return data, true
	}
	return nil, false
}

func (s *priorityScheduler) Shutdown() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !atomic.CompareAndSwapInt32(&s.stopFlag, 0, 1) {
		return ErrQueueShutdown
	}
	return nil
}

func (s *priorityScheduler) PendingCount() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.interactive) + len(s.background)
}

func (s *priorityScheduler) LaneStats() map[Lane]LaneStats {
	s.mu.Lock()
	defer s.mu.Unlock()
	now := time.Now().Unix()
	return map[Lane]LaneStats{
		LaneInteractive: countHeapStats(LaneInteractive, s.interactive, now),
		LaneBackground:  countHeapStats(LaneBackground, s.background, now),
	}
}

func countHeapStats(lane Lane, h taskHeap, now int64) LaneStats {
	st := LaneStats{
		Lane:    lane,
		Pending: len(h),
	}
	for _, t := range h {
		if t.ResumeTime() > now {
			st.Suspending++
		} else {
			st.Ready++
		}
	}
	return st
}

// cloneSortedLanes returns a deterministic lane list for stable metric iteration.
func cloneSortedLanes() []Lane {
	return slices.Clone([]Lane{LaneInteractive, LaneBackground})
}
