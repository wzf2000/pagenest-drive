package admin

import (
	"context"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/cloudreve/Cloudreve/v4/application/dependency"
	"github.com/cloudreve/Cloudreve/v4/ent"
	"github.com/cloudreve/Cloudreve/v4/ent/task"
	"github.com/cloudreve/Cloudreve/v4/inventory/types"
	"github.com/cloudreve/Cloudreve/v4/pkg/audit"
	"github.com/cloudreve/Cloudreve/v4/pkg/logging"
	"github.com/cloudreve/Cloudreve/v4/pkg/metrics"
	"github.com/cloudreve/Cloudreve/v4/pkg/queue"
	"github.com/cloudreve/Cloudreve/v4/pkg/setting"
	"github.com/cloudreve/Cloudreve/v4/pkg/util"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type metricsTestDep struct {
	dependency.Dep
	queues map[setting.QueueType]queue.Queue
}

func (d *metricsTestDep) MediaMetaQueue(context.Context) queue.Queue      { return d.queues[setting.QueueTypeMediaMeta] }
func (d *metricsTestDep) EntityRecycleQueue(context.Context) queue.Queue  { return d.queues[setting.QueueTypeEntityRecycle] }
func (d *metricsTestDep) IoIntenseQueue(context.Context) queue.Queue      { return d.queues[setting.QueueTypeIOIntense] }
func (d *metricsTestDep) RemoteDownloadQueue(context.Context) queue.Queue { return d.queues[setting.QueueTypeRemoteDownload] }
func (d *metricsTestDep) ThumbQueue(context.Context) queue.Queue          { return d.queues[setting.QueueTypeThumb] }
func (d *metricsTestDep) AuditRecorder() audit.Recorder                  { return nil }
func (d *metricsTestDep) MetricsRegistry() *metrics.Registry             { return nil }
func (d *metricsTestDep) ForkWithLogger(ctx context.Context, l logging.Logger) context.Context {
	return context.WithValue(ctx, logging.LoggerCtx{}, l)
}

type metricsStubTask struct {
	*queue.InMemoryTask
	fail bool
}

func (t *metricsStubTask) Do(context.Context) (task.Status, error) {
	if t.fail {
		return task.StatusError, queue.CriticalErr
	}
	return task.StatusCompleted, nil
}

func TestGetQueueMetricsIncludesLaneBacklogAndDeadLetters(t *testing.T) {
	logger := logging.NewConsoleLogger(logging.LevelError)
	dep := &metricsTestDep{}

	ioQ := queue.New(logger, nil, nil, dep, queue.WithWorkerCount(1), queue.WithDefaultLane(queue.LaneBackground))
	// Submit 2 heavy tasks before starting ioQ to verify queued backlog count.
	for i := 1; i <= 2; i++ {
		require.NoError(t, ioQ.QueueTask(context.Background(), &metricsStubTask{
			InMemoryTask: &queue.InMemoryTask{
				DBTask: &queue.DBTask{
					Task:        &ent.Task{ID: i, Type: queue.CreateArchiveTaskType, PublicState: &types.TaskPublicState{}},
					DirectOwner: &ent.User{Email: "admin@example.test"},
				},
			},
		}))
	}

	thumbQ := queue.New(logger, nil, nil, dep, queue.WithWorkerCount(1), queue.WithDefaultLane(queue.LaneInteractive))
	thumbQ.Start()
	defer thumbQ.Shutdown()
	require.NoError(t, thumbQ.QueueTask(context.Background(), &metricsStubTask{
		InMemoryTask: &queue.InMemoryTask{
			DBTask: &queue.DBTask{
				Task:        &ent.Task{ID: 10, Type: queue.ThumbTaskType, PublicState: &types.TaskPublicState{}},
				DirectOwner: &ent.User{Email: "user@example.test"},
			},
		},
		fail: true,
	}))
	require.Eventually(t, func() bool {
		return thumbQ.DeadLetterTasks() == 1
	}, 2*time.Second, 10*time.Millisecond)

	dep.queues = map[setting.QueueType]queue.Queue{
		setting.QueueTypeMediaMeta:      queue.New(logger, nil, nil, dep, queue.WithDefaultLane(queue.LaneInteractive)),
		setting.QueueTypeEntityRecycle:  queue.New(logger, nil, nil, dep, queue.WithDefaultLane(queue.LaneBackground)),
		setting.QueueTypeIOIntense:      ioQ,
		setting.QueueTypeRemoteDownload: queue.New(logger, nil, nil, dep, queue.WithDefaultLane(queue.LaneBackground)),
		setting.QueueTypeThumb:          thumbQ,
	}

	gin.SetMode(gin.TestMode)
	r := gin.New()
	r.ContextWithFallback = true
	var (
		metrics []QueueMetric
		callErr error
	)
	r.GET("/metrics", func(c *gin.Context) {
		util.WithValue(c, dependency.DepCtx{}, dep)
		metrics, callErr = GetQueueMetrics(c)
	})
	req := httptest.NewRequest("GET", "https://admin.example.com/metrics", nil)
	r.ServeHTTP(httptest.NewRecorder(), req)

	require.NoError(t, callErr)
	require.Len(t, metrics, 5)

	byName := make(map[setting.QueueType]QueueMetric, len(metrics))
	for _, m := range metrics {
		byName[m.Name] = m
	}

	ioMetric := byName[setting.QueueTypeIOIntense]
	assert.Equal(t, queue.LaneBackground, ioMetric.DefaultLane)
	assert.Equal(t, 2, ioMetric.PendingTasks)
	assert.Equal(t, 2, ioMetric.Lanes[queue.LaneBackground].Pending)

	thumbMetric := byName[setting.QueueTypeThumb]
	assert.Equal(t, queue.LaneInteractive, thumbMetric.DefaultLane)
	assert.Equal(t, 1, thumbMetric.DeadLetterTasks)
	assert.Equal(t, 1, thumbMetric.FailureTasks)
}
