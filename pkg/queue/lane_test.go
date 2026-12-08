package queue

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/cloudreve/Cloudreve/v4/ent"
	"github.com/cloudreve/Cloudreve/v4/ent/task"
	"github.com/cloudreve/Cloudreve/v4/inventory"
	"github.com/cloudreve/Cloudreve/v4/inventory/types"
	"github.com/cloudreve/Cloudreve/v4/pkg/conf"
	"github.com/cloudreve/Cloudreve/v4/pkg/logging"
	"github.com/gofrs/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type laneTestTask struct {
	*InMemoryTask
	lane        Lane
	explicitSet bool
	runFn       func(context.Context) (task.Status, error)
}

func newLaneTestTask(id int, taskType string, lane Lane, explicit bool, fn func(context.Context) (task.Status, error)) *laneTestTask {
	t := &laneTestTask{
		InMemoryTask: &InMemoryTask{
			DBTask: &DBTask{
				Task: &ent.Task{
					ID:          id,
					Type:        taskType,
					PublicState: &types.TaskPublicState{},
				},
				DirectOwner: &ent.User{Email: "user@example.test"},
			},
		},
		lane:        lane,
		explicitSet: explicit,
		runFn:       fn,
	}
	return t
}

func (t *laneTestTask) Lane() Lane {
	if !t.explicitSet {
		return DefaultTaskLane(t.Type(), "")
	}
	return t.lane
}

func (t *laneTestTask) Do(ctx context.Context) (task.Status, error) {
	if t.runFn != nil {
		return t.runFn(ctx)
	}
	return task.StatusCompleted, nil
}

func TestPrioritySchedulerLaneOrderingAndSuspendedBypass(t *testing.T) {
	s := NewPriorityScheduler(0, LaneInteractive, logging.NewConsoleLogger(logging.LevelError))

	bg1 := newLaneTestTask(1, CreateArchiveTaskType, LaneBackground, true, nil)
	bg2 := newLaneTestTask(2, RemoteDownloadTaskType, LaneBackground, true, nil)
	suspendedInt := newLaneTestTask(3, ThumbTaskType, LaneInteractive, true, nil)
	suspendedInt.ResumeAfter(30 * time.Second)
	readyInt := newLaneTestTask(4, MediaMetaTaskType, LaneInteractive, true, nil)

	require.NoError(t, s.Queue(bg1))
	require.NoError(t, s.Queue(suspendedInt))
	require.NoError(t, s.Queue(bg2))
	require.NoError(t, s.Queue(readyInt))

	assert.Equal(t, 4, s.PendingCount())
	stats := s.LaneStats()
	assert.Equal(t, 2, stats[LaneInteractive].Pending)
	assert.Equal(t, 1, stats[LaneInteractive].Ready)
	assert.Equal(t, 1, stats[LaneInteractive].Suspending)
	assert.Equal(t, 2, stats[LaneBackground].Pending)
	assert.Equal(t, 2, stats[LaneBackground].Ready)

	// Interactive ready task jumps ahead of earlier background backlog, even when
	// background capacity is blocked.
	got, lane, err := s.RequestEligible(func(candidate Lane) bool {
		return candidate != LaneBackground
	})
	require.NoError(t, err)
	assert.Equal(t, LaneInteractive, lane)
	assert.Equal(t, 4, got.ID())

	// Next, suspended interactive task must NOT starve ready background tasks.
	got, lane, err = s.RequestEligible(func(Lane) bool { return false })
	assert.ErrorIs(t, err, ErrNoTaskInQueue)
	assert.Nil(t, got)

	got, lane, err = s.RequestEligible(nil)
	require.NoError(t, err)
	assert.Equal(t, LaneBackground, lane)
	assert.Equal(t, 2, got.ID())

	got, lane, err = s.RequestEligible(nil)
	require.NoError(t, err)
	assert.Equal(t, LaneBackground, lane)
	assert.Equal(t, 1, got.ID())

	require.NoError(t, s.Shutdown())
	_, _, err = s.RequestEligible(nil)
	assert.ErrorIs(t, err, ErrQueueShutdown)
}

func TestQueueInteractiveNotStarvedByHeavyBurstAndLaneCaps(t *testing.T) {
	logger := logging.NewConsoleLogger(logging.LevelError)
	q := New(
		logger,
		nil,
		NewTaskRegistry(),
		persistenceDep{},
		WithWorkerCount(4),
		WithLaneConcurrency(LaneBackground, 2),
		// Deliberately long poll interval to verify immediate event-driven wakeup.
		WithTaskPullInterval(10*time.Second),
		WithName("MixedPriorityQueue"),
	)
	q.Start()
	defer q.Shutdown()

	releaseHeavy := make(chan struct{})
	var heavyStarted atomic.Int32
	var heavyInFlight atomic.Int32
	var maxHeavyInFlight atomic.Int32
	var heavyDone sync.WaitGroup
	heavyDone.Add(12)

	for i := 1; i <= 12; i++ {
		taskID := i
		require.NoError(t, q.QueueTask(context.Background(), newLaneTestTask(
			taskID,
			CreateArchiveTaskType,
			LaneBackground,
			true,
			func(ctx context.Context) (task.Status, error) {
				defer heavyDone.Done()
				cur := heavyInFlight.Add(1)
				for {
					prev := maxHeavyInFlight.Load()
					if cur <= prev || maxHeavyInFlight.CompareAndSwap(prev, cur) {
						break
					}
				}
				heavyStarted.Add(1)
				defer heavyInFlight.Add(-1)
				select {
				case <-releaseHeavy:
					return task.StatusCompleted, nil
				case <-ctx.Done():
					return task.StatusCanceled, ctx.Err()
				}
			},
		)))
	}

	// Wait until background lane reaches its cap=2.
	require.Eventually(t, func() bool {
		st := q.Stats()
		return st.Lanes[LaneBackground].Active == 2 && heavyStarted.Load() == 2
	}, 2*time.Second, 10*time.Millisecond)

	// Confirm heavy tasks remain strictly bounded to cap=2 while 10 stay queued.
	midStats := q.Stats()
	assert.Equal(t, 2, midStats.Lanes[LaneBackground].Active)
	assert.Equal(t, 10, midStats.Lanes[LaneBackground].Pending)
	assert.Equal(t, 2, midStats.Lanes[LaneBackground].ConcurrencyCap)

	// Enqueue interactive tasks while heavy lane is completely saturated:
	// interactive tasks must finish immediately using reserved worker capacity!
	var interactiveDone sync.WaitGroup
	interactiveDone.Add(4)
	for i := 100; i < 104; i++ {
		tp := ThumbTaskType
		if i%2 == 1 {
			tp = MediaMetaTaskType
		}
		require.NoError(t, q.QueueTask(context.Background(), newLaneTestTask(
			i,
			tp,
			LaneInteractive,
			true,
			func(context.Context) (task.Status, error) {
				interactiveDone.Done()
				return task.StatusCompleted, nil
			},
		)))
	}

	interactiveDoneCh := make(chan struct{})
	go func() {
		interactiveDone.Wait()
		close(interactiveDoneCh)
	}()
	select {
	case <-interactiveDoneCh:
	case <-time.After(2 * time.Second):
		t.Fatal("interactive tasks were starved by saturated background lane")
	}

	close(releaseHeavy)
	heavyDone.Wait()

	require.Eventually(t, func() bool {
		st := q.Stats()
		return st.BusyWorkers == 0 && st.PendingTasks == 0 && st.SuccessTasks == 16
	}, 2*time.Second, 10*time.Millisecond)

	assert.LessOrEqual(t, maxHeavyInFlight.Load(), int32(2))
}

func TestCrossQueueSharedHeavyLimiterIsolation(t *testing.T) {
	logger := logging.NewConsoleLogger(logging.LevelError)
	dep := persistenceDep{}
	sharedLimiter := NewConcurrencyLimiter(2)

	heavyA := New(
		logger, nil, nil, dep,
		WithWorkerCount(4),
		WithDefaultLane(LaneBackground),
		WithLaneLimiter(LaneBackground, sharedLimiter),
		WithTaskPullInterval(10*time.Second),
		WithName("HeavyArchiveQueue"),
	)
	heavyB := New(
		logger, nil, nil, dep,
		WithWorkerCount(4),
		WithDefaultLane(LaneBackground),
		WithLaneLimiter(LaneBackground, sharedLimiter),
		WithTaskPullInterval(10*time.Second),
		WithName("HeavyRemoteQueue"),
	)
	interactiveQ := New(
		logger, nil, nil, dep,
		WithWorkerCount(2),
		WithDefaultLane(LaneInteractive),
		WithTaskPullInterval(10*time.Second),
		WithName("ThumbInteractiveQueue"),
	)

	heavyA.Start()
	heavyB.Start()
	interactiveQ.Start()
	defer heavyA.Shutdown()
	defer heavyB.Shutdown()
	defer interactiveQ.Shutdown()

	gate := make(chan struct{})
	var combinedActive atomic.Int32
	var maxCombined atomic.Int32
	var heavyWG sync.WaitGroup
	heavyWG.Add(6)

	submitHeavy := func(q Queue, baseID int, tp string) {
		for i := 0; i < 3; i++ {
			require.NoError(t, q.QueueTask(context.Background(), newLaneTestTask(
				baseID+i, tp, LaneBackground, true,
				func(ctx context.Context) (task.Status, error) {
					defer heavyWG.Done()
					cur := combinedActive.Add(1)
					for {
						prev := maxCombined.Load()
						if cur <= prev || maxCombined.CompareAndSwap(prev, cur) {
							break
						}
					}
					defer combinedActive.Add(-1)
					select {
					case <-gate:
						return task.StatusCompleted, nil
					case <-ctx.Done():
						return task.StatusCanceled, ctx.Err()
					}
				},
			)))
		}
	}

	submitHeavy(heavyA, 1, ImportTaskType)
	submitHeavy(heavyB, 10, RemoteDownloadTaskType)

	require.Eventually(t, func() bool {
		return sharedLimiter.Active() == 2 && combinedActive.Load() == 2
	}, 2*time.Second, 10*time.Millisecond)

	// Shared heavy saturation must never impact interactive queue progress.
	thumbDone := make(chan struct{})
	require.NoError(t, interactiveQ.QueueTask(context.Background(), newLaneTestTask(
		99, ThumbTaskType, LaneInteractive, true,
		func(context.Context) (task.Status, error) {
			close(thumbDone)
			return task.StatusCompleted, nil
		},
	)))
	select {
	case <-thumbDone:
	case <-time.After(1 * time.Second):
		t.Fatal("interactive queue delayed by shared heavy limiter")
	}

	close(gate)
	heavyWG.Wait()
	assert.LessOrEqual(t, maxCombined.Load(), int32(2))

	require.Eventually(t, func() bool {
		return sharedLimiter.Active() == 0 && heavyA.BusyWorkers() == 0 && heavyB.BusyWorkers() == 0
	}, 2*time.Second, 10*time.Millisecond)
}

const laneRecoverableTestTaskType = "lane_recoverable_test"

type persistedLaneTestTask struct {
	*DBTask
	fail     bool
	executed *atomic.Int32
}

func (t *persistedLaneTestTask) Do(context.Context) (task.Status, error) {
	if t.executed != nil {
		t.executed.Add(1)
	}
	if t.fail {
		return task.StatusError, errors.Join(CriticalErr, fmt.Errorf("terminal synthetic failure"))
	}
	return task.StatusCompleted, nil
}

func TestQueueDeadLetterAndPersistenceRecoveryCompatibility(t *testing.T) {
	f := newPersistenceFixture(t)
	taskClient := inventory.NewTaskClient(f.c, conf.SQLiteDB, nil)
	owner := f.owner

	var recoveredExec atomic.Int32
	RegisterResumableTaskFactory(laneRecoverableTestTaskType, func(m *ent.Task) Task {
		return &persistedLaneTestTask{
			DBTask:   &DBTask{Task: m},
			executed: &recoveredExec,
		}
	})

	logger := logging.NewConsoleLogger(logging.LevelError)
	dep := persistenceDep{}

	// 1. Trigger a terminal StatusError (dead-lettered task) and verify DeadLetterTasks metric.
	q1 := New(
		logger,
		taskClient,
		NewTaskRegistry(),
		dep,
		WithWorkerCount(1),
		WithName("DeadLetterQueue"),
	)
	q1.Start()

	deadTask := &persistedLaneTestTask{
		DBTask: &DBTask{
			DirectOwner: owner,
			Task: &ent.Task{
				Type:        laneRecoverableTestTaskType,
				PublicState: &types.TaskPublicState{},
			},
		},
		fail: true,
	}
	require.NoError(t, q1.QueueTask(context.Background(), deadTask))
	require.Eventually(t, func() bool {
		st := q1.Stats()
		return st.DeadLetterTasks == 1 && st.FailureTasks == 1 && st.BusyWorkers == 0
	}, 2*time.Second, 10*time.Millisecond)
	q1.Shutdown()

	// 2. Seed a persisted Queued task in DB directly (simulating restart crash recovery)
	// and confirm new priority-lane Queue resumes and completes it cleanly.
	stateJSON, err := json.Marshal(map[string]string{"origin": "example.test"})
	require.NoError(t, err)
	_, err = taskClient.New(context.Background(), &inventory.TaskArgs{
		Status:        task.StatusQueued,
		Type:          laneRecoverableTestTaskType,
		PrivateState:  string(stateJSON),
		PublicState:   &types.TaskPublicState{},
		OwnerID:       owner.ID,
		CorrelationID: uuid.Must(uuid.NewV4()),
	})
	require.NoError(t, err)

	q2 := New(
		logger,
		taskClient,
		NewTaskRegistry(),
		dep,
		WithWorkerCount(2),
		WithDefaultLane(LaneBackground),
		WithResumeTaskType(laneRecoverableTestTaskType),
		WithName("RecoveredQueue"),
	)
	q2.Start()
	defer q2.Shutdown()

	require.Eventually(t, func() bool {
		return recoveredExec.Load() == 1 && q2.SuccessTasks() == 1
	}, 2*time.Second, 10*time.Millisecond)
}
