package metrics

import (
	"sync"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestRegistryAndRenderPrometheusFormat(t *testing.T) {
	reg := NewRegistry()

	var wg sync.WaitGroup
	for i := 0; i < 10; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			reg.RecordHTTPRequest("GET", "/api/ext/v1/build", 200)
			reg.RecordHTTPRequest("POST", "", 404)
		}()
	}
	wg.Wait()

	out := RenderPrometheus(&Snapshot{
		Version:         "4.3.0",
		Commit:          "abc1234",
		UptimeSeconds:   12.5,
		Goroutines:      8,
		MemAllocBytes:   1048576,
		HTTPRequests:    reg.SnapshotHTTPRequests(),
		DBEntitiesTotal: 42,
		DBFilesTotal:    99,
		DBUsersTotal:    3,
		StoragePolicies: []StoragePolicyMetric{
			{PolicyID: 1, PolicyName: `Local "Main"`, PolicyType: "local", UsedBytes: 2048},
		},
		CacheL1: &CacheL1Metrics{
			Hits:    15,
			Misses:  5,
			Entries: 20,
		},
		Queues: []QueueMetricsSnapshot{
			{Name: "thumb", WorkerCount: 4, BusyWorkers: 1, PendingTasks: 2, SubmittedTasks: 9},
		},
		TasksByStatus: map[string]int64{
			"error":  2,
			"queued": 1,
		},
		WebhookDeliveries: map[string]int64{
			"success": 4,
			"failed":  1,
		},
	})

	require.Contains(t, out, `# TYPE pagenest_build_info gauge`)
	require.Contains(t, out, `pagenest_build_info{version="4.3.0",commit="abc1234"} 1`)
	require.Contains(t, out, `pagenest_http_requests_total{method="GET",route="/api/ext/v1/build",status="200"} 10`)
	require.Contains(t, out, `pagenest_http_requests_total{method="POST",route="<unmatched>",status="404"} 10`)
	require.Contains(t, out, `pagenest_storage_used_bytes{policy_id="1",policy_name="Local \"Main\"",policy_type="local"} 2048`)
	require.Contains(t, out, `pagenest_cache_l1_hits_total 15`)
	require.Contains(t, out, `pagenest_queue_workers_busy{queue="thumb"} 1`)
	require.Contains(t, out, `pagenest_tasks_by_status{status="error"} 2`)
	require.Contains(t, out, `pagenest_webhook_deliveries_total{status="failed"} 1`)
	require.Contains(t, out, `go_goroutines 8`)
	require.Contains(t, out, `process_uptime_seconds 12.500`)
}
