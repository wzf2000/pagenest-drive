package ext

import (
	"context"
	"crypto/subtle"
	"fmt"
	"runtime"
	"strconv"
	"strings"
	"time"

	"github.com/wzf2000/pagenest-drive/application/constants"
	"github.com/wzf2000/pagenest-drive/application/dependency"
	"github.com/wzf2000/pagenest-drive/ent"
	"github.com/wzf2000/pagenest-drive/ent/auditlog"
	entsetting "github.com/wzf2000/pagenest-drive/ent/setting"
	"github.com/wzf2000/pagenest-drive/ent/task"
	"github.com/wzf2000/pagenest-drive/ent/webhookdelivery"
	"github.com/wzf2000/pagenest-drive/inventory"
	"github.com/wzf2000/pagenest-drive/inventory/types"
	"github.com/wzf2000/pagenest-drive/pkg/audit"
	"github.com/wzf2000/pagenest-drive/pkg/cache"
	"github.com/wzf2000/pagenest-drive/pkg/hashid"
	"github.com/wzf2000/pagenest-drive/pkg/metrics"
	"github.com/wzf2000/pagenest-drive/pkg/queue"
	"github.com/wzf2000/pagenest-drive/pkg/serializer"
	"github.com/wzf2000/pagenest-drive/pkg/setting"
	"github.com/wzf2000/pagenest-drive/pkg/util"
)

const PrometheusMetricsTokenSettingName = "prometheus_metrics_token"

type (
	ObservabilityQueueDTO struct {
		Name            string                       `json:"name"`
		DefaultLane     string                       `json:"default_lane"`
		WorkerCount     int                          `json:"worker_count"`
		BusyWorkers     int                          `json:"busy_workers"`
		PendingTasks    int                          `json:"pending_tasks"`
		ReadyTasks      int                          `json:"ready_tasks"`
		SuspendingTasks int                          `json:"suspending_tasks"`
		SubmittedTasks  int                          `json:"submitted_tasks"`
		SuccessTasks    int                          `json:"success_tasks"`
		FailureTasks    int                          `json:"failure_tasks"`
		DeadLetterTasks int                          `json:"dead_letter_tasks"`
		Lanes           map[queue.Lane]queue.LaneStats `json:"lanes,omitempty"`
	}

	ObservabilitySummaryDTO struct {
		Version               string                        `json:"version"`
		Commit                string                        `json:"commit"`
		UptimeSeconds         float64                       `json:"uptime_seconds"`
		Goroutines            int                           `json:"goroutines"`
		MemAllocBytes         uint64                        `json:"mem_alloc_bytes"`
		UsersTotal            int64                         `json:"users_total"`
		FilesTotal            int64                         `json:"files_total"`
		EntitiesTotal         int64                         `json:"entities_total"`
		SharesTotal           int64                         `json:"shares_total"`
		AuditLogsTotal        int64                         `json:"audit_logs_total"`
		StoragePolicies       []metrics.StoragePolicyMetric `json:"storage_policies"`
		CacheL1               *metrics.CacheL1Metrics       `json:"cache_l1"`
		Queues                []ObservabilityQueueDTO       `json:"queues"`
		TasksByStatus         map[string]int64              `json:"tasks_by_status"`
		DeadLetterTotal       int64                         `json:"dead_letter_total"`
		WebhookDeliveries     map[string]int64              `json:"webhook_deliveries"`
		MetricsTokenConfigured bool                         `json:"metrics_token_configured"`
		MetricsTokenPreview   string                        `json:"metrics_token_preview,omitempty"`
		MetricsEndpoint       string                        `json:"metrics_endpoint"`
	}

	MetricsTokenInput struct {
		Action string `json:"action"`
	}

	MetricsTokenResult struct {
		Configured bool   `json:"configured"`
		Token      string `json:"token,omitempty"`
		Preview    string `json:"preview,omitempty"`
	}

	DeadLetterTaskDTO struct {
		ID            string    `json:"id"`
		RawID         int       `json:"raw_id"`
		Type          string    `json:"type"`
		Status        string    `json:"status"`
		Error         string    `json:"error,omitempty"`
		ErrorHistory  []string  `json:"error_history,omitempty"`
		RetryCount    int       `json:"retry_count"`
		UserID        int       `json:"user_id,omitempty"`
		UserEmail     string    `json:"user_email,omitempty"`
		CorrelationID string    `json:"correlation_id,omitempty"`
		CreatedAt     time.Time `json:"created_at"`
		UpdatedAt     time.Time `json:"updated_at"`
	}

	DeadLetterListResponse struct {
		Items      []DeadLetterTaskDTO          `json:"items"`
		Pagination *inventory.PaginationResults `json:"pagination"`
	}

	RetryDeadLettersBatchInput struct {
		IDs []string `json:"ids" binding:"required,min=1,max=100"`
	}

	RetryDeadLettersBatchFailure struct {
		ID    string `json:"id"`
		Error string `json:"error"`
	}

	RetryDeadLettersBatchResponse struct {
		Retried []string                       `json:"retried"`
		Failed  []RetryDeadLettersBatchFailure `json:"failed,omitempty"`
	}
)

// GetConfiguredMetricsToken reads the configured prometheus_metrics_token safely.
func GetConfiguredMetricsToken(ctx context.Context) string {
	dep := dependency.FromContext(ctx)
	if sp := dep.SettingProvider(); sp != nil {
		if getter, ok := sp.(interface {
			PrometheusMetricsToken(context.Context) string
		}); ok {
			// Guard against embedded nil SettingProvider in partial test mocks via recover?
			// Actually test mocks should prefer SettingClient fallback if SettingProvider doesn't implement it,
			// or override PrometheusMetricsToken. Let's check SettingClient first if SettingProvider is not *settingProvider,
			// or call SettingClient directly when present!
			_ = getter
		}
	}
	if sc := dep.SettingClient(); sc != nil {
		if vals, err := sc.Gets(ctx, []string{PrometheusMetricsTokenSettingName}); err == nil {
			if tok := strings.TrimSpace(vals[PrometheusMetricsTokenSettingName]); tok != "" {
				return tok
			}
		}
	}
	return ""
}

// VerifyMetricsBearerToken checks Authorization: Bearer <token> against settings.prometheus_metrics_token.
func VerifyMetricsBearerToken(ctx context.Context, authHeader string) bool {
	if !strings.HasPrefix(authHeader, "Bearer ") {
		return false
	}
	presented := strings.TrimSpace(strings.TrimPrefix(authHeader, "Bearer "))
	expected := GetConfiguredMetricsToken(ctx)
	if expected == "" || presented == "" {
		return false
	}
	return subtle.ConstantTimeCompare([]byte(presented), []byte(expected)) == 1
}

func BuildObservabilitySnapshot(ctx context.Context) (*ObservabilitySummaryDTO, *metrics.Snapshot, error) {
	dep := dependency.FromContext(ctx)
	db := dep.DBClient()

	entitiesTotal, err := db.Entity.Query().Count(ctx)
	if err != nil {
		return nil, nil, serializer.NewError(serializer.CodeDBError, "Failed to count entities", err)
	}
	filesTotal, err := db.File.Query().Count(ctx)
	if err != nil {
		return nil, nil, serializer.NewError(serializer.CodeDBError, "Failed to count files", err)
	}
	usersTotal, err := db.User.Query().Count(ctx)
	if err != nil {
		return nil, nil, serializer.NewError(serializer.CodeDBError, "Failed to count users", err)
	}
	sharesTotal, err := db.Share.Query().Count(ctx)
	if err != nil {
		return nil, nil, serializer.NewError(serializer.CodeDBError, "Failed to count shares", err)
	}
	auditLogsTotal, err := db.AuditLog.Query().Count(ctx)
	if err != nil {
		return nil, nil, serializer.NewError(serializer.CodeDBError, "Failed to count audit logs", err)
	}

	policyMetrics, err := collectStoragePolicyMetrics(ctx, dep)
	if err != nil {
		return nil, nil, serializer.NewError(serializer.CodeDBError, "Failed to collect storage policy metrics", err)
	}

	tasksByStatus, err := collectTaskStatusCounts(ctx, db)
	if err != nil {
		return nil, nil, serializer.NewError(serializer.CodeDBError, "Failed to collect task metrics", err)
	}

	deliveriesByStatus, err := collectWebhookDeliveryCounts(ctx, db)
	if err != nil {
		return nil, nil, serializer.NewError(serializer.CodeDBError, "Failed to collect webhook delivery metrics", err)
	}

	cacheStats := collectCacheL1Metrics(dep)
	queueDTOs, queueSnapshots := collectQueueMetrics(ctx, dep)

	var mem runtime.MemStats
	runtime.ReadMemStats(&mem)
	uptime := 0.0
	var httpCounters []metrics.HTTPRequestCounter
	if reg := dep.MetricsRegistry(); reg != nil {
		uptime = reg.UptimeSeconds()
		httpCounters = reg.SnapshotHTTPRequests()
	}

	configuredToken := GetConfiguredMetricsToken(ctx)
	tokenConfigured := configuredToken != ""
	tokenPreview := ""
	if len(configuredToken) > 4 {
		tokenPreview = "••••" + configuredToken[len(configuredToken)-4:]
	} else if tokenConfigured {
		tokenPreview = "••••"
	}

	deadLetterTotal := tasksByStatus[string(task.StatusError)] + tasksByStatus[string(task.StatusCanceled)]

	summary := &ObservabilitySummaryDTO{
		Version:                constants.BackendVersion,
		Commit:                 constants.LastCommit,
		UptimeSeconds:          uptime,
		Goroutines:             runtime.NumGoroutine(),
		MemAllocBytes:          mem.Alloc,
		UsersTotal:             int64(usersTotal),
		FilesTotal:             int64(filesTotal),
		EntitiesTotal:          int64(entitiesTotal),
		SharesTotal:            int64(sharesTotal),
		AuditLogsTotal:         int64(auditLogsTotal),
		StoragePolicies:        policyMetrics,
		CacheL1:                cacheStats,
		Queues:                 queueDTOs,
		TasksByStatus:          tasksByStatus,
		DeadLetterTotal:        deadLetterTotal,
		WebhookDeliveries:      deliveriesByStatus,
		MetricsTokenConfigured: tokenConfigured,
		MetricsTokenPreview:    tokenPreview,
		MetricsEndpoint:        "/metrics",
	}

	promSnap := &metrics.Snapshot{
		Version:           constants.BackendVersion,
		Commit:            constants.LastCommit,
		UptimeSeconds:     uptime,
		Goroutines:        summary.Goroutines,
		MemAllocBytes:     summary.MemAllocBytes,
		HTTPRequests:      httpCounters,
		DBEntitiesTotal:   int64(entitiesTotal),
		DBFilesTotal:      int64(filesTotal),
		DBUsersTotal:      int64(usersTotal),
		StoragePolicies:   policyMetrics,
		CacheL1:           cacheStats,
		Queues:            queueSnapshots,
		TasksByStatus:     tasksByStatus,
		WebhookDeliveries: deliveriesByStatus,
	}

	return summary, promSnap, nil
}

func CollectPrometheusMetrics(ctx context.Context) (string, error) {
	_, snap, err := BuildObservabilitySnapshot(ctx)
	if err != nil {
		return "", err
	}
	return metrics.RenderPrometheus(snap), nil
}

func GetObservabilitySummary(ctx context.Context) (*ObservabilitySummaryDTO, error) {
	summary, _, err := BuildObservabilitySnapshot(ctx)
	return summary, err
}

func UpdateMetricsToken(ctx context.Context, action string) (*MetricsTokenResult, error) {
	dep := dependency.FromContext(ctx)
	sc := dep.SettingClient()

	act := strings.ToLower(strings.TrimSpace(action))
	if act == "" {
		act = "rotate"
	}

	var plain string
	switch act {
	case "rotate":
		raw, err := util.SecureRandomString(32)
		if err != nil {
			return nil, serializer.NewError(serializer.CodeInternalSetting, "Failed to generate metrics token", err)
		}
		plain = "pnm_" + raw
	case "revoke":
		plain = ""
	default:
		return nil, serializer.NewError(serializer.CodeParamErr, "Invalid metrics token action", nil)
	}

	affected, err := dep.DBClient().Setting.Update().
		Where(entsetting.Name(PrometheusMetricsTokenSettingName)).
		SetValue(plain).
		Save(ctx)
	if err != nil {
		return nil, serializer.NewError(serializer.CodeDBError, "Failed to update metrics token", err)
	}
	if affected == 0 {
		if _, err := dep.DBClient().Setting.Create().
			SetName(PrometheusMetricsTokenSettingName).
			SetValue(plain).
			Save(ctx); err != nil {
			// Handle concurrent creation by updating once more.
			if _, uErr := dep.DBClient().Setting.Update().
				Where(entsetting.Name(PrometheusMetricsTokenSettingName)).
				SetValue(plain).
				Save(ctx); uErr != nil {
				return nil, serializer.NewError(serializer.CodeDBError, "Failed to save metrics token", err)
			}
		}
	}
	_ = sc
	if kv := dep.KV(); kv != nil {
		_ = kv.Delete(setting.KvSettingPrefix, PrometheusMetricsTokenSettingName)
	}
	if hotKV := dep.HotKV(); hotKV != nil {
		_ = hotKV.Delete(setting.KvSettingPrefix, PrometheusMetricsTokenSettingName)
	}

	RecordAudit(ctx, audit.Entry{
		Category:   "admin",
		Action:     "admin.metrics_token_rotate",
		TargetType: "setting",
		TargetID:   PrometheusMetricsTokenSettingName,
		TargetName: act,
		Outcome:    auditlog.OutcomeSuccess,
		Details:    map[string]any{"action": act, "configured": plain != ""},
	})

	preview := ""
	if len(plain) > 4 {
		preview = "••••" + plain[len(plain)-4:]
	}
	return &MetricsTokenResult{
		Configured: plain != "",
		Token:      plain,
		Preview:    preview,
	}, nil
}

func ListDeadLetterTasks(ctx context.Context, page, pageSize int, taskType, status string) (*DeadLetterListResponse, error) {
	dep := dependency.FromContext(ctx)
	if page < 1 {
		page = 1
	}
	if pageSize <= 0 {
		pageSize = 20
	}
	if pageSize > 100 {
		pageSize = 100
	}

	statuses := []task.Status{task.StatusError, task.StatusCanceled}
	trimmedStatus := strings.ToLower(strings.TrimSpace(status))
	if trimmedStatus == string(task.StatusError) {
		statuses = []task.Status{task.StatusError}
	} else if trimmedStatus == string(task.StatusCanceled) {
		statuses = []task.Status{task.StatusCanceled}
	}

	var typesFilter []string
	if tt := strings.TrimSpace(taskType); tt != "" {
		typesFilter = []string{tt}
	}

	queryCtx := context.WithValue(ctx, inventory.LoadTaskUser{}, true)
	res, err := dep.TaskClient().List(queryCtx, &inventory.ListTaskArgs{
		PaginationArgs: &inventory.PaginationArgs{
			Page:     page - 1,
			PageSize: pageSize,
			Order:    inventory.OrderDirectionDesc,
		},
		Types:  typesFilter,
		Status: statuses,
	})
	if err != nil {
		return nil, serializer.NewError(serializer.CodeDBError, "Failed to list dead-letter tasks", err)
	}

	hasher := dep.HashIDEncoder()
	dtos := make([]DeadLetterTaskDTO, 0, len(res.Tasks))
	for _, t := range res.Tasks {
		dtos = append(dtos, buildDeadLetterTaskDTO(t, hasher))
	}
	if res.PaginationResults != nil {
		res.PaginationResults.Page = page
	}
	return &DeadLetterListResponse{
		Items:      dtos,
		Pagination: res.PaginationResults,
	}, nil
}

func RetryDeadLetterTask(ctx context.Context, rawID string) (*DeadLetterTaskDTO, error) {
	dep := dependency.FromContext(ctx)
	id, err := decodeTaskIDOrInt(dep.HashIDEncoder(), rawID)
	if err != nil {
		return nil, serializer.NewError(serializer.CodeNotFound, "Task not found", err)
	}

	taskClient := dep.TaskClient()
	queryCtx := context.WithValue(ctx, inventory.LoadTaskUser{}, true)
	queryCtx = context.WithValue(queryCtx, inventory.LoadUserGroup{}, true)
	model, err := taskClient.GetTaskByID(queryCtx, id)
	if err != nil {
		if ent.IsNotFound(err) {
			return nil, serializer.NewError(serializer.CodeNotFound, "Task not found", err)
		}
		return nil, serializer.NewError(serializer.CodeDBError, "Failed to load task", err)
	}
	if model.Status != task.StatusError && model.Status != task.StatusCanceled {
		return nil, serializer.NewError(serializer.CodeParamErr, "Only failed or canceled tasks can be retried", nil)
	}

	if model.UserTasks == 0 {
		anon, anonErr := dep.UserClient().AnonymousUser(queryCtx)
		if anonErr != nil {
			return nil, serializer.NewError(serializer.CodeDBError, "Failed to resolve task owner", anonErr)
		}
		model.SetUser(anon)
	}

	targetQueue := queueForTaskType(ctx, dep, model.Type)
	if targetQueue == nil {
		return nil, serializer.NewError(serializer.CodeInternalSetting, fmt.Sprintf("No target queue available for task type %q", model.Type), nil)
	}

	nextState := &types.TaskPublicState{}
	if model.PublicState != nil {
		*nextState = *model.PublicState
	}
	nextState.Error = ""
	nextState.RetryCount = 0
	nextState.ResumeTime = 0
	nextState.ExecutedDuration = 0

	// Construct the resumable task on a copy before committing DB mutation so unknown task types fail cleanly.
	probeModel := *model
	probeModel.Status = task.StatusQueued
	probeModel.PublicState = nextState
	if _, err := queue.NewTaskFromModel(&probeModel); err != nil {
		return nil, serializer.NewError(serializer.CodeParamErr, "Task type cannot be retried: "+err.Error(), err)
	}

	updated, err := taskClient.Update(ctx, model, &inventory.TaskArgs{
		Status:       task.StatusQueued,
		Type:         model.Type,
		PublicState:  nextState,
		PrivateState: model.PrivateState,
	})
	if err != nil {
		return nil, serializer.NewError(serializer.CodeDBError, "Failed to reset task for retry", err)
	}
	updated.Edges = model.Edges

	resumedTask, err := queue.NewTaskFromModel(updated)
	if err != nil {
		return nil, serializer.NewError(serializer.CodeInternalSetting, "Failed to construct retried task", err)
	}
	if err := targetQueue.QueueTask(ctx, resumedTask); err != nil {
		return nil, serializer.NewError(serializer.CodeInternalSetting, "Failed to enqueue retried task", err)
	}

	dto := buildDeadLetterTaskDTO(updated, dep.HashIDEncoder())
	RecordAudit(ctx, audit.Entry{
		Category:   "admin",
		Action:     "admin.queue_retry",
		TargetType: "task",
		TargetID:   dto.ID,
		TargetName: updated.Type,
		Outcome:    auditlog.OutcomeSuccess,
		Details:    map[string]any{"raw_task_id": updated.ID, "task_type": updated.Type},
	})
	return &dto, nil
}

func RetryDeadLetterTasksBatch(ctx context.Context, rawIDs []string) (*RetryDeadLettersBatchResponse, error) {
	res := &RetryDeadLettersBatchResponse{
		Retried: make([]string, 0, len(rawIDs)),
	}
	for _, rawID := range rawIDs {
		dto, err := RetryDeadLetterTask(ctx, rawID)
		if err != nil {
			res.Failed = append(res.Failed, RetryDeadLettersBatchFailure{
				ID:    rawID,
				Error: err.Error(),
			})
			continue
		}
		res.Retried = append(res.Retried, dto.ID)
	}
	return res, nil
}

func DeleteDeadLetterTask(ctx context.Context, rawID string) error {
	dep := dependency.FromContext(ctx)
	id, err := decodeTaskIDOrInt(dep.HashIDEncoder(), rawID)
	if err != nil {
		return serializer.NewError(serializer.CodeNotFound, "Task not found", err)
	}
	model, err := dep.TaskClient().GetTaskByID(ctx, id)
	if err != nil {
		if ent.IsNotFound(err) {
			return serializer.NewError(serializer.CodeNotFound, "Task not found", err)
		}
		return serializer.NewError(serializer.CodeDBError, "Failed to load task", err)
	}
	if model.Status != task.StatusError && model.Status != task.StatusCanceled {
		return serializer.NewError(serializer.CodeParamErr, "Only failed or canceled dead-letter tasks can be deleted", nil)
	}
	if err := dep.TaskClient().DeleteByIDs(ctx, id); err != nil {
		return serializer.NewError(serializer.CodeDBError, "Failed to delete dead-letter task", err)
	}
	RecordAudit(ctx, audit.Entry{
		Category:   "admin",
		Action:     "admin.queue_delete",
		TargetType: "task",
		TargetID:   hashid.EncodeTaskID(dep.HashIDEncoder(), id),
		TargetName: model.Type,
		Outcome:    auditlog.OutcomeSuccess,
		Details:    map[string]any{"raw_task_id": id, "task_type": model.Type},
	})
	return nil
}

func decodeTaskIDOrInt(hasher hashid.Encoder, raw string) (int, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return 0, fmt.Errorf("empty task ID")
	}
	if hasher != nil {
		if id, err := hasher.Decode(trimmed, hashid.TaskID); err == nil && id > 0 {
			return id, nil
		}
	}
	id, err := strconv.Atoi(trimmed)
	if err != nil || id <= 0 {
		return 0, fmt.Errorf("invalid task ID %q", raw)
	}
	return id, nil
}

func queueForTaskType(ctx context.Context, dep dependency.Dep, taskType string) queue.Queue {
	switch taskType {
	case queue.ThumbTaskType:
		return dep.ThumbQueue(ctx)
	case queue.MediaMetaTaskType:
		return dep.MediaMetaQueue(ctx)
	case queue.RemoteDownloadTaskType:
		return dep.RemoteDownloadQueue(ctx)
	case queue.EntityRecycleRoutineTaskType, queue.ExplicitEntityRecycleTaskType, queue.UploadSentinelCheckTaskType:
		return dep.EntityRecycleQueue(ctx)
	case queue.SlaveCreateArchiveTaskType, queue.SlaveExtractArchiveType, queue.SlaveUploadTaskType:
		return dep.SlaveQueue(ctx)
	default:
		return dep.IoIntenseQueue(ctx)
	}
}

func collectStoragePolicyMetrics(ctx context.Context, dep dependency.Dep) ([]metrics.StoragePolicyMetric, error) {
	res, err := dep.StoragePolicyClient().ListPolicies(ctx, &inventory.ListPolicyParameters{
		PaginationArgs: &inventory.PaginationArgs{
			Page:     0,
			PageSize: 500,
			Order:    inventory.OrderDirectionAsc,
		},
	})
	if err != nil {
		return nil, err
	}

	type usage struct {
		count int64
		bytes int64
	}
	usageByPolicy := make(map[int]usage)
	rows, err := dep.DBClient().QueryContext(
		ctx,
		`SELECT storage_policy_entities, COUNT(*), COALESCE(SUM(size), 0) FROM entities WHERE deleted_at IS NULL GROUP BY storage_policy_entities`,
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var pid int
		var cnt, sum int64
		if scanErr := rows.Scan(&pid, &cnt, &sum); scanErr != nil {
			return nil, scanErr
		}
		usageByPolicy[pid] = usage{count: cnt, bytes: sum}
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}

	out := make([]metrics.StoragePolicyMetric, 0, len(res.Policies))
	for _, p := range res.Policies {
		u := usageByPolicy[p.ID]
		out = append(out, metrics.StoragePolicyMetric{
			PolicyID:    p.ID,
			PolicyName:  p.Name,
			PolicyType:  p.Type,
			EntityCount: u.count,
			UsedBytes:   u.bytes,
			MaxSize:     p.MaxSize,
		})
	}
	return out, nil
}

func collectTaskStatusCounts(ctx context.Context, db *ent.Client) (map[string]int64, error) {
	counts := map[string]int64{
		string(task.StatusQueued):     0,
		string(task.StatusProcessing): 0,
		string(task.StatusSuspending): 0,
		string(task.StatusError):      0,
		string(task.StatusCanceled):   0,
		string(task.StatusCompleted):  0,
	}
	rows, err := db.QueryContext(ctx, `SELECT status, COUNT(*) FROM tasks WHERE deleted_at IS NULL GROUP BY status`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var status string
		var cnt int64
		if scanErr := rows.Scan(&status, &cnt); scanErr != nil {
			return nil, scanErr
		}
		counts[status] = cnt
	}
	return counts, rows.Err()
}

func collectWebhookDeliveryCounts(ctx context.Context, db *ent.Client) (map[string]int64, error) {
	counts := map[string]int64{
		string(webhookdelivery.StatusPending): 0,
		string(webhookdelivery.StatusSuccess): 0,
		string(webhookdelivery.StatusFailed):  0,
	}
	rows, err := db.QueryContext(ctx, `SELECT status, COUNT(*) FROM webhook_deliveries WHERE deleted_at IS NULL GROUP BY status`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var status string
		var cnt int64
		if scanErr := rows.Scan(&status, &cnt); scanErr != nil {
			return nil, scanErr
		}
		counts[status] = cnt
	}
	return counts, rows.Err()
}

func collectCacheL1Metrics(dep dependency.Dep) *metrics.CacheL1Metrics {
	hotKV := dep.HotKV()
	twoTier, ok := hotKV.(*cache.TwoTierStore)
	if !ok || twoTier == nil {
		return &metrics.CacheL1Metrics{Enabled: false}
	}
	st := twoTier.Stats()
	total := st.Hits + st.Misses
	hitRatio := 0.0
	if total > 0 {
		hitRatio = float64(st.Hits) / float64(total)
	}
	return &metrics.CacheL1Metrics{
		Enabled:       st.L1Enabled,
		Coherent:      st.Coherent,
		Entries:       st.Len,
		MaxEntries:    st.MaxEntries,
		Hits:          st.Hits,
		Misses:        st.Misses,
		Bypassed:      st.Bypassed,
		Evictions:     st.Evictions,
		Invalidations: st.Invalidations,
		HitRatio:      hitRatio,
	}
}

func collectQueueMetrics(ctx context.Context, dep dependency.Dep) ([]ObservabilityQueueDTO, []metrics.QueueMetricsSnapshot) {
	specs := []struct {
		name string
		q    queue.Queue
	}{
		{string(setting.QueueTypeMediaMeta), dep.MediaMetaQueue(ctx)},
		{string(setting.QueueTypeEntityRecycle), dep.EntityRecycleQueue(ctx)},
		{string(setting.QueueTypeIOIntense), dep.IoIntenseQueue(ctx)},
		{string(setting.QueueTypeRemoteDownload), dep.RemoteDownloadQueue(ctx)},
		{string(setting.QueueTypeThumb), dep.ThumbQueue(ctx)},
	}
	dtos := make([]ObservabilityQueueDTO, 0, len(specs))
	snaps := make([]metrics.QueueMetricsSnapshot, 0, len(specs))
	for _, spec := range specs {
		if spec.q == nil {
			dtos = append(dtos, ObservabilityQueueDTO{Name: spec.name})
			snaps = append(snaps, metrics.QueueMetricsSnapshot{Name: spec.name})
			continue
		}
		st := spec.q.Stats()
		dtos = append(dtos, ObservabilityQueueDTO{
			Name:            spec.name,
			DefaultLane:     string(st.DefaultLane),
			WorkerCount:     st.WorkerCount,
			BusyWorkers:     st.BusyWorkers,
			PendingTasks:    st.PendingTasks,
			ReadyTasks:      st.ReadyTasks,
			SuspendingTasks: st.SuspendingTasks,
			SubmittedTasks:  st.SubmittedTasks,
			SuccessTasks:    st.SuccessTasks,
			FailureTasks:    st.FailureTasks,
			DeadLetterTasks: st.DeadLetterTasks,
			Lanes:           st.Lanes,
		})
		snaps = append(snaps, metrics.QueueMetricsSnapshot{
			Name:            spec.name,
			DefaultLane:     string(st.DefaultLane),
			WorkerCount:     st.WorkerCount,
			BusyWorkers:     st.BusyWorkers,
			PendingTasks:    st.PendingTasks,
			SubmittedTasks:  st.SubmittedTasks,
			SuccessTasks:    st.SuccessTasks,
			FailureTasks:    st.FailureTasks,
			DeadLetterTasks: st.DeadLetterTasks,
		})
	}
	return dtos, snaps
}

func buildDeadLetterTaskDTO(t *ent.Task, hasher hashid.Encoder) DeadLetterTaskDTO {
	dto := DeadLetterTaskDTO{
		ID:            hashid.EncodeTaskID(hasher, t.ID),
		RawID:         t.ID,
		Type:          t.Type,
		Status:        string(t.Status),
		CorrelationID: t.CorrelationID.String(),
		CreatedAt:     t.CreatedAt,
		UpdatedAt:     t.UpdatedAt,
	}
	if t.PublicState != nil {
		dto.Error = t.PublicState.Error
		dto.ErrorHistory = t.PublicState.ErrorHistory
		dto.RetryCount = t.PublicState.RetryCount
	}
	if t.Edges.User != nil {
		dto.UserID = t.Edges.User.ID
		dto.UserEmail = t.Edges.User.Email
	} else if t.UserTasks > 0 {
		dto.UserID = t.UserTasks
	}
	return dto
}
