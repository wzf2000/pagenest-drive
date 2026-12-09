package queue

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"sync/atomic"
	"time"

	"github.com/wzf2000/pagenest-drive/ent/task"
	"github.com/wzf2000/pagenest-drive/inventory"
	"github.com/wzf2000/pagenest-drive/pkg/logging"
	"github.com/jpillora/backoff"
)

type (
	Queue interface {
		// Start resume tasks and starts all workers.
		Start()
		// Shutdown stops all workers.
		Shutdown()
		// SubmitTask submits a Task to the queue.
		QueueTask(ctx context.Context, t Task) error
		// BusyWorkers returns the numbers of workers in the running process.
		BusyWorkers() int
		// BusyWorkers returns the numbers of success tasks.
		SuccessTasks() int
		// FailureTasks returns the numbers of failure tasks.
		FailureTasks() int
		// SubmittedTasks returns the numbers of submitted tasks.
		SubmittedTasks() int
		// SuspendingTasks returns the numbers of suspending tasks.
		SuspendingTasks() int
		// PendingTasks returns the current queued task backlog count.
		PendingTasks() int
		// DeadLetterTasks returns the number of tasks that entered terminal error state.
		DeadLetterTasks() int
		// Stats returns a snapshot of queue counters and per-lane telemetry.
		Stats() QueueStats
	}
	limiterSub struct {
		limiter *ConcurrencyLimiter
		id      uint64
	}
	poppedTask struct {
		task Task
		lane Lane
	}
	queue struct {
		sync.Mutex
		routineGroup *routineGroup
		// taskRoutines tracks the actual Task.Do goroutines. A worker can
		// return on context cancellation before Task.Do has honored it.
		taskRoutines sync.WaitGroup
		metric       *metric
		quit         chan struct{}
		ready        chan struct{}
		notify       chan struct{}
		scheduler    Scheduler
		stopOnce     sync.Once
		stopFlag     int32
		rootCtx      context.Context
		cancel       context.CancelFunc

		laneMu       sync.Mutex
		activeByLane map[Lane]int64
		limiterSubs  []limiterSub

		// Dependencies
		logger     logging.Logger
		taskClient inventory.TaskClient
		dep        Dep
		registry   TaskRegistry

		// Options
		*options
	}

	Dep interface {
		ForkWithLogger(ctx context.Context, l logging.Logger) context.Context
	}
)

var (
	CriticalErr = errors.New("non-retryable error")
)

func New(l logging.Logger, taskClient inventory.TaskClient, registry TaskRegistry, dep Dep, opts ...Option) Queue {
	o := newDefaultOptions()
	for _, opt := range opts {
		opt.apply(o)
	}

	ctx, cancel := context.WithCancel(context.Background())

	return &queue{
		routineGroup: newRoutineGroup(),
		scheduler:    NewPriorityScheduler(0, o.defaultLane, l),
		quit:         make(chan struct{}),
		ready:        make(chan struct{}, 1),
		notify:       make(chan struct{}, 1),
		metric:       &metric{},
		activeByLane: make(map[Lane]int64),
		options:      o,
		logger:       l,
		registry:     registry,
		taskClient:   taskClient,
		dep:          dep,
		rootCtx:      ctx,
		cancel:       cancel,
	}
}

// Start to enable all worker
func (q *queue) Start() {
	q.subscribeLimiters()
	q.routineGroup.Run(func() {
		// Resume tasks in DB
		if len(q.options.resumeTaskType) > 0 && q.taskClient != nil {

			ctx := context.TODO()
			ctx = context.WithValue(ctx, inventory.LoadTaskUser{}, true)
			ctx = context.WithValue(ctx, inventory.LoadUserGroup{}, true)
			tasks, err := q.taskClient.GetPendingTasks(ctx, q.resumeTaskType...)
			if err != nil {
				q.logger.Warning("Failed to get pending tasks from DB for given type %v: %s", q.resumeTaskType, err)
			}

			resumed := 0
			for _, t := range tasks {
				resumedTask, err := NewTaskFromModel(t)
				if err != nil {
					q.logger.Warning("Failed to resume task %d: %s", t.ID, err)
					continue
				}

				if resumedTask.Status() == task.StatusSuspending {
					q.metric.IncSuspendingTask()
					q.metric.IncSubmittedTask()
				}

				if err := q.QueueTask(ctx, resumedTask); err != nil {
					q.logger.Warning("Failed to resume task %d: %s", t.ID, err)
				}
				resumed++
			}

			q.logger.Info("Resumed %d tasks from DB.", resumed)
		}

		q.start()
	})
	q.logger.Info("Queue %q started with %d workers.", q.name, q.workerCount)
}

// Shutdown stops all queues.
func (q *queue) Shutdown() {
	q.logger.Info("Shutting down queue %q...", q.name)
	defer func() {
		q.routineGroup.Wait()
	}()

	if !atomic.CompareAndSwapInt32(&q.stopFlag, 0, 1) {
		return
	}

	q.stopOnce.Do(func() {
		q.cancel()
		if q.metric.BusyWorkers() > 0 {
			q.logger.Info("shutdown all tasks in queue %q: %d workers", q.name, q.metric.BusyWorkers())
		}

		if err := q.scheduler.Shutdown(); err != nil {
			q.logger.Error("failed to shutdown scheduler in queue %q: %w", q.name, err)
		}
		q.unsubscribeLimiters()
		close(q.quit)
	})

}

// WaitTasks joins the actual Task.Do goroutines after Shutdown. This is an
// optional final-server-drain capability rather than part of Queue, so runtime
// reload keeps its existing Shutdown behavior while holding dependency locks.
// Callers must have stopped external queue producers before using this method.
func (q *queue) WaitTasks() {
	// Every run producer is tracked in routineGroup. Waiting in this order
	// ensures no taskRoutines.Add can race a zero-count taskRoutines.Wait.
	q.routineGroup.Wait()
	q.taskRoutines.Wait()
}

// BusyWorkers returns the numbers of workers in the running process.
func (q *queue) BusyWorkers() int {
	return int(q.metric.BusyWorkers())
}

// BusyWorkers returns the numbers of success tasks.
func (q *queue) SuccessTasks() int {
	return int(q.metric.SuccessTasks())
}

// BusyWorkers returns the numbers of failure tasks.
func (q *queue) FailureTasks() int {
	return int(q.metric.FailureTasks())
}

// BusyWorkers returns the numbers of submitted tasks.
func (q *queue) SubmittedTasks() int {
	return int(q.metric.SubmittedTasks())
}

// SuspendingTasks returns the numbers of suspending tasks.
func (q *queue) SuspendingTasks() int {
	return int(q.metric.SuspendingTasks())
}

// PendingTasks returns the current queued task backlog count.
func (q *queue) PendingTasks() int {
	if ls, ok := q.scheduler.(LaneScheduler); ok {
		return ls.PendingCount()
	}
	return 0
}

// DeadLetterTasks returns the count of tasks that failed terminally into error status.
func (q *queue) DeadLetterTasks() int {
	return int(q.metric.DeadLetterTasks())
}

// Stats captures queue counters, backlog, dead-letter count, and per-lane stats.
func (q *queue) Stats() QueueStats {
	defaultLane := normalizeLane(q.defaultLane)
	if defaultLane == "" {
		defaultLane = LaneInteractive
	}

	var lanes map[Lane]LaneStats
	pendingTotal := 0
	readyTotal := 0
	if ls, ok := q.scheduler.(LaneScheduler); ok {
		lanes = ls.LaneStats()
	}

	q.laneMu.Lock()
	if lanes == nil {
		lanes = make(map[Lane]LaneStats, 2)
		for _, lane := range cloneSortedLanes() {
			lanes[lane] = LaneStats{Lane: lane}
		}
	}
	for _, lane := range cloneSortedLanes() {
		st := lanes[lane]
		st.Lane = lane
		st.Active = int(q.activeByLane[lane])
		st.ConcurrencyCap = q.effectiveLaneCapLocked(lane)
		lanes[lane] = st
		pendingTotal += st.Pending
		readyTotal += st.Ready
	}
	q.laneMu.Unlock()

	return QueueStats{
		Name:            q.name,
		DefaultLane:     defaultLane,
		WorkerCount:     q.workerCount,
		BusyWorkers:     q.BusyWorkers(),
		PendingTasks:    pendingTotal,
		ReadyTasks:      readyTotal,
		SuspendingTasks: q.SuspendingTasks(),
		SubmittedTasks:  q.SubmittedTasks(),
		SuccessTasks:    q.SuccessTasks(),
		FailureTasks:    q.FailureTasks(),
		DeadLetterTasks: q.DeadLetterTasks(),
		Lanes:           lanes,
	}
}

// QueueTask to queue single Task
func (q *queue) QueueTask(ctx context.Context, t Task) error {
	if atomic.LoadInt32(&q.stopFlag) == 1 {
		return ErrQueueShutdown
	}

	if t.Status() != task.StatusSuspending {
		if err := q.transitStatus(ctx, t, task.StatusQueued); err != nil {
			return err
		}
		q.metric.IncSubmittedTask()
	}

	// Register before publishing to the scheduler: a fast task can complete
	// and delete itself before a later registry.Set would otherwise run.
	var previous Task
	var registered bool
	if q.registry != nil {
		previous, registered = q.registry.Get(t.ID())
		q.registry.Set(t.ID(), t)
	}
	if err := q.scheduler.Queue(t); err != nil {
		if q.registry != nil {
			if registered {
				q.registry.Set(t.ID(), previous)
			} else {
				q.registry.Delete(t.ID())
			}
		}
		return err
	}
	q.wakeScheduler()
	owner := ""
	if t.Owner() != nil {
		owner = t.Owner().Email
	}
	q.logger.Info("New Task with type %q submitted to queue %q by %q", t.Type(), q.name, owner)
	return nil
}

// newContext creates a new context for a new Task iteration.
func (q *queue) newContext(t Task) context.Context {
	l := q.logger.CopyWithPrefix(fmt.Sprintf("[Cid: %s TaskID: %d Queue: %s]", t.CorrelationID(), t.ID(), q.name))
	ctx := q.dep.ForkWithLogger(q.rootCtx, l)
	ctx = context.WithValue(ctx, logging.CorrelationIDCtx{}, t.CorrelationID())
	ctx = context.WithValue(ctx, logging.LoggerCtx{}, l)
	ctx = context.WithValue(ctx, inventory.UserCtx{}, t.Owner())
	return ctx
}

func (q *queue) work(t Task) {
	q.workWithLane(t, "")
}

func (q *queue) workWithLane(t Task, lane Lane) {
	ctx := q.newContext(t)
	l := logging.FromContext(ctx)
	timeIterationStart := time.Now()

	var err error
	// to handle panic cases from inside the worker
	// in such case, we start a new goroutine
	defer func() {
		e := recover()
		if e != nil {
			l.Error("Panic error in queue %q: %v", q.name, e)
			q.failTask(ctx, t, fmt.Errorf("panic error: %v", e), time.Since(timeIterationStart))
		}
		q.releaseLaneSlot(lane)
		q.metric.DecBusyWorker()
		q.schedule()
		q.wakeScheduler()
	}()

	err = q.transitStatus(ctx, t, task.StatusProcessing)
	if err != nil {
		l.Error("failed to transit task %d to processing: %s", t.ID(), err.Error())
		q.failTask(ctx, t, err, 0)
		return
	}

	for {
		timeIterationStart = time.Now()
		var next task.Status
		next, err = q.run(ctx, t)
		if err != nil {
			l.Error("runtime error in queue %q: %s", q.name, err.Error())
			q.failTask(ctx, t, err, time.Since(timeIterationStart))
			return
		}

		// iteration completes
		t.OnIterationComplete(time.Since(timeIterationStart))
		if err := q.transitStatus(ctx, t, next); err != nil {
			q.failTask(ctx, t, err, 0)
			return
		}
		if next != task.StatusProcessing {
			break
		}
	}
}

func (q *queue) failTask(ctx context.Context, t Task, cause error, elapsed time.Duration) {
	t.OnError(cause, elapsed)
	if err := q.transitStatus(ctx, t, task.StatusError); err != nil {
		// With a continuously unwritable DB, no code can honestly promise a
		// durable terminal status. Preserve the live task/error for inspection
		// and the existing DB row for explicit retry/restart recovery. Do not
		// rerun Do, spin forever, run terminal cleanup or report completion.
		t.OnError(fmt.Errorf("task state persistence failed; recovery required: %w", err), 0)
		if q.registry != nil {
			q.registry.Set(t.ID(), t)
		}
		logging.FromContext(ctx).Error("Task %d terminal durability is unconfirmed; retained for recovery: %v", t.ID(), err)
	}
}

func (q *queue) run(ctx context.Context, t Task) (task.Status, error) {
	l := logging.FromContext(ctx)

	// create channel with buffer size 1 to avoid goroutine leak
	done := make(chan struct {
		err  error
		next task.Status
	}, 1)
	panicChan := make(chan interface{}, 1)
	startTime := time.Now()
	ctx, cancel := context.WithTimeout(ctx, q.maxTaskExecution-t.Executed())
	defer func() {
		cancel()
	}()

	// run the job
	q.taskRoutines.Add(1)
	go func() {
		defer q.taskRoutines.Done()
		// handle panic issue
		defer func() {
			if p := recover(); p != nil {
				panicChan <- p
			}
		}()

		l.Debug("Iteration started.")
		next, err := t.Do(ctx)
		l.Debug("Iteration ended with err=%s", err)
		if err != nil && q.maxRetry-t.Retried() > 0 && !errors.Is(err, CriticalErr) && atomic.LoadInt32(&q.stopFlag) != 1 {
			// Retry needed
			t.OnRetry(err)
			b := &backoff.Backoff{
				Max:    q.backoffMaxDuration,
				Factor: q.backoffFactor,
			}
			delay := q.retryDelay
			if q.retryDelay == 0 {
				delay = b.ForAttempt(float64(t.Retried()))
			}

			// Resume after to retry
			l.Info("Will be retried in %s", delay)
			t.OnSuspend(time.Now().Add(delay).Unix())
			err = nil
			next = task.StatusSuspending
		}

		done <- struct {
			err  error
			next task.Status
		}{err: err, next: next}
	}()

	select {
	case p := <-panicChan:
		panic(p)
	case <-ctx.Done(): // timeout reached
		return task.StatusError, ctx.Err()
	case <-q.quit: // shutdown service
		// cancel job
		cancel()

		leftTime := q.maxTaskExecution - t.Executed() - time.Since(startTime)
		// wait job
		select {
		case <-time.After(leftTime):
			return task.StatusError, context.DeadlineExceeded
		case r := <-done: // job finish
			return r.next, r.err
		case p := <-panicChan:
			panic(p)
		}
	case r := <-done: // job finish
		return r.next, r.err
	}
}

// beforeTaskStart updates Task status from queued to processing
func (q *queue) transitStatus(ctx context.Context, task Task, to task.Status) (err error) {
	old := task.Status()
	transition, ok := stateTransitions[task.Status()][to]
	if !ok {
		err = fmt.Errorf("invalid state transition from %s to %s", old, to)
	} else {
		if innerErr := transition(ctx, task, to, q); innerErr != nil {
			err = fmt.Errorf("failed to transit Task status from %s to %s: %w", old, to, innerErr)
		}
	}

	l := logging.FromContext(ctx)
	if err != nil {
		l.Error("Task %d state transition failed: %v", task.ID(), err)
		return
	}

	l.Info("Task %d status changed from %q to %q.", task.ID(), old, to)
	return
}

// schedule to check worker number
func (q *queue) schedule() {
	q.Lock()
	defer q.Unlock()
	if q.BusyWorkers() >= q.workerCount {
		return
	}

	select {
	case q.ready <- struct{}{}:
	default:
	}
}

func (q *queue) wakeScheduler() {
	select {
	case q.notify <- struct{}{}:
	default:
	}
}

func (q *queue) subscribeLimiters() {
	if atomic.LoadInt32(&q.stopFlag) == 1 || len(q.laneLimiters) == 0 {
		return
	}
	q.laneMu.Lock()
	defer q.laneMu.Unlock()
	if atomic.LoadInt32(&q.stopFlag) == 1 || len(q.limiterSubs) > 0 {
		return
	}
	seen := make(map[*ConcurrencyLimiter]struct{}, len(q.laneLimiters))
	for _, limiter := range q.laneLimiters {
		if limiter == nil {
			continue
		}
		if _, dup := seen[limiter]; dup {
			continue
		}
		seen[limiter] = struct{}{}
		id := limiter.addWakeListener(q.wakeScheduler)
		q.limiterSubs = append(q.limiterSubs, limiterSub{limiter: limiter, id: id})
	}
}

func (q *queue) unsubscribeLimiters() {
	q.laneMu.Lock()
	subs := q.limiterSubs
	q.limiterSubs = nil
	q.laneMu.Unlock()

	for _, sub := range subs {
		sub.limiter.removeWakeListener(sub.id)
	}
}

func (q *queue) effectiveLaneCapLocked(lane Lane) int {
	capVal := q.laneCaps[lane]
	if limiter := q.laneLimiters[lane]; limiter != nil && limiter.Limit() > 0 {
		if capVal <= 0 || limiter.Limit() < capVal {
			capVal = limiter.Limit()
		}
	}
	return capVal
}

func (q *queue) tryReserveLane(lane Lane) bool {
	q.laneMu.Lock()
	defer q.laneMu.Unlock()
	if capLimit := q.laneCaps[lane]; capLimit > 0 && q.activeByLane[lane] >= int64(capLimit) {
		return false
	}
	if limiter := q.laneLimiters[lane]; limiter != nil {
		if !limiter.TryAcquire() {
			return false
		}
	}
	q.activeByLane[lane]++
	return true
}

func (q *queue) releaseLaneSlot(lane Lane) {
	if lane == "" {
		return
	}
	q.laneMu.Lock()
	if q.activeByLane[lane] > 0 {
		q.activeByLane[lane]--
	}
	limiter := q.laneLimiters[lane]
	q.laneMu.Unlock()

	if limiter != nil {
		limiter.Release()
	}
}

func (q *queue) tryPopTask() (Task, Lane, error) {
	if ls, ok := q.scheduler.(LaneScheduler); ok {
		return ls.RequestEligible(q.tryReserveLane)
	}
	t, err := q.scheduler.Request()
	if err != nil || t == nil {
		return t, "", err
	}
	lane := ResolveTaskLane(t, q.defaultLane)
	q.laneMu.Lock()
	q.activeByLane[lane]++
	q.laneMu.Unlock()
	return t, lane, nil
}

// start to start all worker
func (q *queue) start() {
	tasks := make(chan poppedTask, 1)

	for {
		// check worker number
		q.schedule()

		select {
		// wait worker ready
		case <-q.ready:
		case <-q.quit:
			return
		}

		// request Task from queue in background
		q.routineGroup.Run(func() {
			for {
				t, lane, err := q.tryPopTask()
				if t != nil {
					tasks <- poppedTask{task: t, lane: lane}
					return
				}

				if err != nil && !errors.Is(err, ErrNoTaskInQueue) {
					select {
					case <-q.quit:
						close(tasks)
						return
					default:
					}
				}

				timer := time.NewTimer(q.taskPullInterval)
				select {
				case <-q.quit:
					timer.Stop()
					if err != nil && !errors.Is(err, ErrNoTaskInQueue) {
						close(tasks)
						return
					}
				case <-q.notify:
					timer.Stop()
				case <-timer.C:
				}

				select {
				case <-q.quit:
					if err != nil && !errors.Is(err, ErrNoTaskInQueue) {
						close(tasks)
						return
					}
				default:
				}
			}
		})

		popped, ok := <-tasks
		if !ok {
			return
		}

		// start new Task
		q.metric.IncBusyWorker()
		q.routineGroup.Run(func() {
			q.workWithLane(popped.task, popped.lane)
		})
	}
}
