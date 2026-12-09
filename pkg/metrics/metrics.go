package metrics

import (
	"fmt"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

type httpKey struct {
	method string
	route  string
	status string
}

// Registry tracks live process and HTTP request metrics cleanly without external dependencies.
type Registry struct {
	startTime time.Time
	httpHits  sync.Map // httpKey -> *atomic.Uint64
}

// NewRegistry initializes a new process metrics registry.
func NewRegistry() *Registry {
	return &Registry{startTime: time.Now()}
}

// UptimeSeconds returns elapsed uptime since registry creation.
func (r *Registry) UptimeSeconds() float64 {
	if r == nil || r.startTime.IsZero() {
		return 0
	}
	return time.Since(r.startTime).Seconds()
}

// RecordHTTPRequest increments the counter for the given method, matched route pattern, and status code.
func (r *Registry) RecordHTTPRequest(method, route string, status int) {
	if r == nil {
		return
	}
	route = strings.TrimSpace(route)
	if route == "" {
		route = "<unmatched>"
	}
	key := httpKey{
		method: strings.ToUpper(strings.TrimSpace(method)),
		route:  route,
		status: strconv.Itoa(status),
	}
	if ptr, ok := r.httpHits.Load(key); ok {
		ptr.(*atomic.Uint64).Add(1)
		return
	}
	fresh := &atomic.Uint64{}
	actual, _ := r.httpHits.LoadOrStore(key, fresh)
	actual.(*atomic.Uint64).Add(1)
}

// HTTPRequestCounter represents a deterministic snapshot of one HTTP request metric series.
type HTTPRequestCounter struct {
	Method string `json:"method"`
	Route  string `json:"route"`
	Status string `json:"status"`
	Count  uint64 `json:"count"`
}

// SnapshotHTTPRequests returns all recorded HTTP request counters sorted deterministically.
func (r *Registry) SnapshotHTTPRequests() []HTTPRequestCounter {
	if r == nil {
		return nil
	}
	var out []HTTPRequestCounter
	r.httpHits.Range(func(k, v any) bool {
		hk := k.(httpKey)
		cnt := v.(*atomic.Uint64).Load()
		out = append(out, HTTPRequestCounter{
			Method: hk.method,
			Route:  hk.route,
			Status: hk.status,
			Count:  cnt,
		})
		return true
	})
	sort.Slice(out, func(i, j int) bool {
		if out[i].Route != out[j].Route {
			return out[i].Route < out[j].Route
		}
		if out[i].Method != out[j].Method {
			return out[i].Method < out[j].Method
		}
		return out[i].Status < out[j].Status
	})
	return out
}

// StoragePolicyMetric holds per-policy storage utilization for Prometheus & admin dashboard.
type StoragePolicyMetric struct {
	PolicyID    int    `json:"policy_id"`
	PolicyName  string `json:"policy_name"`
	PolicyType  string `json:"policy_type"`
	EntityCount int64  `json:"entity_count"`
	UsedBytes   int64  `json:"used_bytes"`
	MaxSize     int64  `json:"max_size"`
}

// CacheL1Metrics holds in-process two-tier L1 cache counters.
type CacheL1Metrics struct {
	Enabled       bool    `json:"enabled"`
	Coherent      bool    `json:"coherent"`
	Entries       int     `json:"entries"`
	MaxEntries    int     `json:"max_entries"`
	Hits          uint64  `json:"hits"`
	Misses        uint64  `json:"misses"`
	Bypassed      uint64  `json:"bypassed"`
	Evictions     uint64  `json:"evictions"`
	Invalidations uint64  `json:"invalidations"`
	HitRatio      float64 `json:"hit_ratio"`
}

// QueueMetricsSnapshot captures queue worker/backlog counters for Prometheus output.
type QueueMetricsSnapshot struct {
	Name            string `json:"name"`
	DefaultLane     string `json:"default_lane"`
	WorkerCount     int    `json:"worker_count"`
	BusyWorkers     int    `json:"busy_workers"`
	PendingTasks    int    `json:"pending_tasks"`
	SubmittedTasks  int    `json:"submitted_tasks"`
	SuccessTasks    int    `json:"success_tasks"`
	FailureTasks    int    `json:"failure_tasks"`
	DeadLetterTasks int    `json:"dead_letter_tasks"`
}

// Snapshot holds all metrics rendered by RenderPrometheus.
type Snapshot struct {
	Version           string
	Commit            string
	UptimeSeconds     float64
	Goroutines        int
	MemAllocBytes     uint64
	HTTPRequests      []HTTPRequestCounter
	DBEntitiesTotal   int64
	DBFilesTotal      int64
	DBUsersTotal      int64
	StoragePolicies   []StoragePolicyMetric
	CacheL1           *CacheL1Metrics
	Queues            []QueueMetricsSnapshot
	TasksByStatus     map[string]int64
	WebhookDeliveries map[string]int64
}

// RenderPrometheus renders s into Prometheus text exposition format 0.0.4.
func RenderPrometheus(s *Snapshot) string {
	if s == nil {
		return ""
	}
	var b strings.Builder

	writeHeader(&b, "pagenest_build_info", "PageNest build metadata.", "gauge")
	fmt.Fprintf(&b, "pagenest_build_info{version=\"%s\",commit=\"%s\"} 1\n",
		escapeLabel(s.Version), escapeLabel(s.Commit))

	writeHeader(&b, "pagenest_http_requests_total", "Total HTTP requests processed by route and status.", "counter")
	for _, hr := range s.HTTPRequests {
		fmt.Fprintf(&b, "pagenest_http_requests_total{method=\"%s\",route=\"%s\",status=\"%s\"} %d\n",
			escapeLabel(hr.Method), escapeLabel(hr.Route), escapeLabel(hr.Status), hr.Count)
	}

	writeHeader(&b, "pagenest_db_entities_total", "Total active entities in database.", "gauge")
	fmt.Fprintf(&b, "pagenest_db_entities_total %d\n", s.DBEntitiesTotal)

	writeHeader(&b, "pagenest_db_files_total", "Total active files in database.", "gauge")
	fmt.Fprintf(&b, "pagenest_db_files_total %d\n", s.DBFilesTotal)

	writeHeader(&b, "pagenest_db_users_total", "Total active users in database.", "gauge")
	fmt.Fprintf(&b, "pagenest_db_users_total %d\n", s.DBUsersTotal)

	writeHeader(&b, "pagenest_storage_used_bytes", "Total stored entity bytes per storage policy.", "gauge")
	for _, p := range s.StoragePolicies {
		fmt.Fprintf(&b, "pagenest_storage_used_bytes{policy_id=\"%d\",policy_name=\"%s\",policy_type=\"%s\"} %d\n",
			p.PolicyID, escapeLabel(p.PolicyName), escapeLabel(p.PolicyType), p.UsedBytes)
	}

	if s.CacheL1 != nil {
		writeHeader(&b, "pagenest_cache_l1_hits_total", "Total L1 cache hits.", "counter")
		fmt.Fprintf(&b, "pagenest_cache_l1_hits_total %d\n", s.CacheL1.Hits)

		writeHeader(&b, "pagenest_cache_l1_misses_total", "Total L1 cache misses.", "counter")
		fmt.Fprintf(&b, "pagenest_cache_l1_misses_total %d\n", s.CacheL1.Misses)

		writeHeader(&b, "pagenest_cache_l1_entries", "Current number of entries in L1 cache.", "gauge")
		fmt.Fprintf(&b, "pagenest_cache_l1_entries %d\n", s.CacheL1.Entries)
	}

	writeHeader(&b, "pagenest_queue_workers_active", "Configured worker count per queue.", "gauge")
	for _, q := range s.Queues {
		fmt.Fprintf(&b, "pagenest_queue_workers_active{queue=\"%s\"} %d\n", escapeLabel(q.Name), q.WorkerCount)
	}

	writeHeader(&b, "pagenest_queue_workers_busy", "Currently busy workers per queue.", "gauge")
	for _, q := range s.Queues {
		fmt.Fprintf(&b, "pagenest_queue_workers_busy{queue=\"%s\"} %d\n", escapeLabel(q.Name), q.BusyWorkers)
	}

	writeHeader(&b, "pagenest_queue_pending", "Pending tasks waiting in queue scheduler.", "gauge")
	for _, q := range s.Queues {
		fmt.Fprintf(&b, "pagenest_queue_pending{queue=\"%s\"} %d\n", escapeLabel(q.Name), q.PendingTasks)
	}

	writeHeader(&b, "pagenest_queue_submitted_total", "Total tasks submitted to queue.", "counter")
	for _, q := range s.Queues {
		fmt.Fprintf(&b, "pagenest_queue_submitted_total{queue=\"%s\"} %d\n", escapeLabel(q.Name), q.SubmittedTasks)
	}

	writeHeader(&b, "pagenest_tasks_by_status", "Persisted background tasks grouped by status.", "gauge")
	taskStatuses := make([]string, 0, len(s.TasksByStatus))
	for st := range s.TasksByStatus {
		taskStatuses = append(taskStatuses, st)
	}
	sort.Strings(taskStatuses)
	for _, st := range taskStatuses {
		fmt.Fprintf(&b, "pagenest_tasks_by_status{status=\"%s\"} %d\n", escapeLabel(st), s.TasksByStatus[st])
	}

	writeHeader(&b, "pagenest_webhook_deliveries_total", "Recorded webhook deliveries grouped by status.", "gauge")
	hookStatuses := make([]string, 0, len(s.WebhookDeliveries))
	for st := range s.WebhookDeliveries {
		hookStatuses = append(hookStatuses, st)
	}
	sort.Strings(hookStatuses)
	for _, st := range hookStatuses {
		fmt.Fprintf(&b, "pagenest_webhook_deliveries_total{status=\"%s\"} %d\n", escapeLabel(st), s.WebhookDeliveries[st])
	}

	writeHeader(&b, "go_goroutines", "Number of goroutines that currently exist.", "gauge")
	fmt.Fprintf(&b, "go_goroutines %d\n", s.Goroutines)

	writeHeader(&b, "go_memstats_alloc_bytes", "Number of bytes allocated and still in use.", "gauge")
	fmt.Fprintf(&b, "go_memstats_alloc_bytes %d\n", s.MemAllocBytes)

	writeHeader(&b, "process_uptime_seconds", "Seconds since process metrics registry started.", "gauge")
	fmt.Fprintf(&b, "process_uptime_seconds %.3f\n", s.UptimeSeconds)

	return b.String()
}

func writeHeader(b *strings.Builder, name, help, metricType string) {
	fmt.Fprintf(b, "# HELP %s %s\n# TYPE %s %s\n", name, help, name, metricType)
}

func escapeLabel(v string) string {
	v = strings.ReplaceAll(v, `\`, `\\`)
	v = strings.ReplaceAll(v, "\n", `\n`)
	v = strings.ReplaceAll(v, `"`, `\"`)
	return v
}
