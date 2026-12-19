package ext

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/gofrs/uuid"
	"github.com/wzf2000/pagenest-drive/application/constants"
	"github.com/wzf2000/pagenest-drive/application/dependency"
	"github.com/wzf2000/pagenest-drive/ent"
	"github.com/wzf2000/pagenest-drive/ent/auditlog"
	"github.com/wzf2000/pagenest-drive/ent/file"
	"github.com/wzf2000/pagenest-drive/ent/metadata"
	"github.com/wzf2000/pagenest-drive/inventory"
	"github.com/wzf2000/pagenest-drive/inventory/types"
	"github.com/wzf2000/pagenest-drive/pkg/audit"
	"github.com/wzf2000/pagenest-drive/pkg/filemanager/fs"
	"github.com/wzf2000/pagenest-drive/pkg/filemanager/fs/dbfs"
	"github.com/wzf2000/pagenest-drive/pkg/filemanager/manager"
	"github.com/wzf2000/pagenest-drive/pkg/hashid"
	"github.com/wzf2000/pagenest-drive/pkg/serializer"
	"github.com/wzf2000/pagenest-drive/pkg/util"
)

const (
	maxLifecycleNameLen       = 191
	maxLifecycleCronLen       = 128
	maxLifecycleSampleItems   = 50
	defaultLifecycleBatchSize = 100
	maxLifecycleBatchSize     = 500
)

var validLifecycleRuleTypes = map[string]bool{
	inventory.LifecycleRuleTrashCleanup:        true,
	inventory.LifecycleRuleExpiredShareCleanup: true,
	inventory.LifecycleRuleStorageTierMigrate:  true,
}

type (
	// LifecycleFilter describes rule-scoped matching predicates stored in lifecycle_policies.filter_json.
	LifecycleFilter struct {
		OlderThanDays          int      `json:"older_than_days,omitempty"`
		PathPrefix             string   `json:"path_prefix,omitempty"`
		Extensions             []string `json:"extensions,omitempty"`
		MinSizeBytes           int64    `json:"min_size_bytes,omitempty"`
		TargetPolicyID         int      `json:"target_policy_id,omitempty"`
		IncludeExhaustedShares bool     `json:"include_exhausted_shares,omitempty"`
		BatchLimit             int      `json:"batch_limit,omitempty"`
	}

	LifecyclePolicyDTO struct {
		ID            string          `json:"id"`
		Name          string          `json:"name"`
		Enabled       bool            `json:"enabled"`
		RuleType      string          `json:"rule_type"`
		ScheduleCron  string          `json:"schedule_cron"`
		Filter        LifecycleFilter `json:"filter"`
		LastRunAt     int64           `json:"last_run_at"`
		LastRunStatus string          `json:"last_run_status"`
		CreatedAt     int64           `json:"created_at"`
		UpdatedAt     int64           `json:"updated_at"`
	}

	LifecycleStatsDTO struct {
		TotalPolicies   int64 `json:"total_policies"`
		EnabledPolicies int64 `json:"enabled_policies"`
		TotalRuns       int64 `json:"total_runs"`
		ReclaimedBytes  int64 `json:"reclaimed_bytes"`
		LastRunAt       int64 `json:"last_run_at"`
	}

	LifecyclePolicyListResponse struct {
		Items []LifecyclePolicyDTO `json:"items"`
		Stats LifecycleStatsDTO    `json:"stats"`
	}

	UpsertLifecyclePolicyInput struct {
		Name         string          `json:"name" binding:"required"`
		Enabled      bool            `json:"enabled"`
		RuleType     string          `json:"rule_type" binding:"required"`
		ScheduleCron string          `json:"schedule_cron"`
		Filter       LifecycleFilter `json:"filter"`
	}

	LifecycleSampleItem struct {
		ID       string `json:"id"`
		Name     string `json:"name"`
		Path     string `json:"path,omitempty"`
		Size     int64  `json:"size,omitempty"`
		Reason   string `json:"reason"`
		PolicyID int    `json:"policy_id,omitempty"`
		Action   string `json:"action,omitempty"` // would_delete | deleted | would_migrate | migrated | skipped
	}

	LifecycleRunSummary struct {
		Samples        []LifecycleSampleItem `json:"samples"`
		SkippedCount   int64                 `json:"skipped_count"`
		SkippedReasons map[string]int64      `json:"skipped_reasons,omitempty"`
		Errors         []string              `json:"errors,omitempty"`
		Notes          string                `json:"notes,omitempty"`
	}

	LifecycleRunDTO struct {
		ID             string              `json:"id"`
		PolicyID       string              `json:"policy_id"`
		PolicyName     string              `json:"policy_name"`
		RuleType       string              `json:"rule_type"`
		DryRun         bool                `json:"dry_run"`
		Status         string              `json:"status"`
		MatchedCount   int64               `json:"matched_count"`
		AffectedCount  int64               `json:"affected_count"`
		ReclaimedBytes int64               `json:"reclaimed_bytes"`
		Summary        LifecycleRunSummary `json:"summary"`
		TriggeredBy    int                 `json:"triggered_by"`
		StartedAt      int64               `json:"started_at"`
		FinishedAt     int64               `json:"finished_at"`
	}

	LifecycleRunListResponse struct {
		Items      []LifecycleRunDTO            `json:"items"`
		Pagination *inventory.PaginationResults `json:"pagination"`
	}

	LifecycleOption func(*lifecycleExecConfig)

	lifecycleExecConfig struct {
		nowFunc func() time.Time
	}
)

// WithLifecycleNowFunc overrides time.Now in tests.
func WithLifecycleNowFunc(fn func() time.Time) LifecycleOption {
	return func(c *lifecycleExecConfig) {
		if fn != nil {
			c.nowFunc = fn
		}
	}
}

func lifecycleStoreFromCtx(ctx context.Context) (*inventory.LifecycleStore, dependency.Dep, error) {
	dep := dependency.FromContext(ctx)
	if dep == nil || dep.DBClient() == nil {
		return nil, nil, serializer.NewError(serializer.CodeInternalSetting, "Database client unavailable", nil)
	}
	return inventory.NewLifecycleStore(dep.DBClient()), dep, nil
}

func requireAdminLifecycleActor(ctx context.Context) (*ent.User, error) {
	u := inventory.UserFromContext(ctx)
	if u == nil || u.ID <= 0 {
		return nil, serializer.NewError(serializer.CodeCheckLogin, "Authentication required", nil)
	}
	return u, nil
}

func normalizeLifecycleFilter(ruleType string, f LifecycleFilter) (LifecycleFilter, error) {
	out := LifecycleFilter{
		OlderThanDays:          f.OlderThanDays,
		MinSizeBytes:           f.MinSizeBytes,
		TargetPolicyID:         f.TargetPolicyID,
		IncludeExhaustedShares: f.IncludeExhaustedShares,
		BatchLimit:             f.BatchLimit,
	}
	if out.OlderThanDays < 0 || out.OlderThanDays > 36500 {
		return out, serializer.NewError(serializer.CodeParamErr, "older_than_days must be between 0 and 36500", nil)
	}
	if out.MinSizeBytes < 0 {
		return out, serializer.NewError(serializer.CodeParamErr, "min_size_bytes must be >= 0", nil)
	}
	if out.BatchLimit <= 0 {
		out.BatchLimit = defaultLifecycleBatchSize
	} else if out.BatchLimit > maxLifecycleBatchSize {
		out.BatchLimit = maxLifecycleBatchSize
	}

	rawPrefix := strings.TrimSpace(strings.ReplaceAll(f.PathPrefix, "\\", "/"))
	if rawPrefix != "" {
		cleaned := path.Clean("/" + strings.TrimPrefix(rawPrefix, "/"))
		if strings.HasPrefix(cleaned, "/..") || cleaned == "/vault" || strings.HasPrefix(cleaned, "/vault/") {
			return out, serializer.NewError(serializer.CodeParamErr, "Invalid or protected path_prefix (/vault is strictly excluded)", nil)
		}
		if cleaned != "/" {
			out.PathPrefix = cleaned
		}
	}

	seenExt := make(map[string]struct{}, len(f.Extensions))
	for _, rawExt := range f.Extensions {
		for _, part := range strings.Split(rawExt, ",") {
			ext := strings.ToLower(strings.TrimPrefix(strings.TrimSpace(part), "."))
			if ext == "" || len(ext) > 24 || strings.ContainsAny(ext, `/\ `) {
				continue
			}
			if _, ok := seenExt[ext]; ok {
				continue
			}
			seenExt[ext] = struct{}{}
			out.Extensions = append(out.Extensions, ext)
		}
	}

	if ruleType == inventory.LifecycleRuleStorageTierMigrate && out.TargetPolicyID <= 0 {
		return out, serializer.NewError(serializer.CodeParamErr, "target_policy_id is required for storage_tier_migrate", nil)
	}
	return out, nil
}

func validateCronExpr(raw string) (string, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return "", nil
	}
	if len(trimmed) > maxLifecycleCronLen {
		return "", serializer.NewError(serializer.CodeParamErr, "schedule_cron is too long", nil)
	}
	fields := strings.Fields(trimmed)
	if len(fields) != 5 {
		return "", serializer.NewError(serializer.CodeParamErr, "schedule_cron must be a standard 5-field cron expression or empty", nil)
	}
	for _, field := range fields {
		for i := 0; i < len(field); i++ {
			ch := field[i]
			if !((ch >= '0' && ch <= '9') || ch == '*' || ch == ',' || ch == '-' || ch == '/') {
				return "", serializer.NewError(serializer.CodeParamErr, "schedule_cron contains invalid characters", nil)
			}
		}
	}
	return trimmed, nil
}

func validateLifecyclePolicyInput(ctx context.Context, dep dependency.Dep, req *UpsertLifecyclePolicyInput) (name, ruleType, cron string, filter LifecycleFilter, err error) {
	if req == nil {
		return "", "", "", filter, serializer.NewError(serializer.CodeParamErr, "Missing lifecycle policy payload", nil)
	}
	name = strings.TrimSpace(req.Name)
	if name == "" || len(name) > maxLifecycleNameLen {
		return "", "", "", filter, serializer.NewError(serializer.CodeParamErr, "Policy name is required (max 191 chars)", nil)
	}
	ruleType = strings.ToLower(strings.TrimSpace(req.RuleType))
	if !validLifecycleRuleTypes[ruleType] {
		return "", "", "", filter, serializer.NewError(serializer.CodeParamErr, "Unsupported lifecycle rule_type", nil)
	}
	cron, err = validateCronExpr(req.ScheduleCron)
	if err != nil {
		return "", "", "", filter, err
	}
	filter, err = normalizeLifecycleFilter(ruleType, req.Filter)
	if err != nil {
		return "", "", "", filter, err
	}
	if ruleType == inventory.LifecycleRuleStorageTierMigrate {
		targetPolicy, qErr := dep.DBClient().StoragePolicy.Get(ctx, filter.TargetPolicyID)
		if qErr != nil || targetPolicy == nil {
			return "", "", "", filter, serializer.NewError(serializer.CodeParamErr, "target_policy_id does not exist", qErr)
		}
	}
	return name, ruleType, cron, filter, nil
}

func toLifecyclePolicyDTO(rec *inventory.LifecyclePolicyRecord) LifecyclePolicyDTO {
	var f LifecycleFilter
	_ = json.Unmarshal([]byte(rec.FilterJSON), &f)
	return LifecyclePolicyDTO{
		ID:            rec.ID,
		Name:          rec.Name,
		Enabled:       rec.Enabled,
		RuleType:      rec.RuleType,
		ScheduleCron:  rec.ScheduleCron,
		Filter:        f,
		LastRunAt:     rec.LastRunAt,
		LastRunStatus: rec.LastRunStatus,
		CreatedAt:     rec.CreatedAt,
		UpdatedAt:     rec.UpdatedAt,
	}
}

func toLifecycleRunDTO(rec *inventory.LifecycleRunRecord) LifecycleRunDTO {
	summary := LifecycleRunSummary{
		Samples: []LifecycleSampleItem{},
	}
	_ = json.Unmarshal([]byte(rec.SummaryJSON), &summary)
	if summary.Samples == nil {
		summary.Samples = []LifecycleSampleItem{}
	}
	return LifecycleRunDTO{
		ID:             rec.ID,
		PolicyID:       rec.PolicyID,
		PolicyName:     rec.PolicyName,
		RuleType:       rec.RuleType,
		DryRun:         rec.DryRun,
		Status:         rec.Status,
		MatchedCount:   rec.MatchedCount,
		AffectedCount:  rec.AffectedCount,
		ReclaimedBytes: rec.ReclaimedBytes,
		Summary:        summary,
		TriggeredBy:    rec.TriggeredBy,
		StartedAt:      rec.StartedAt,
		FinishedAt:     rec.FinishedAt,
	}
}

func appendLifecycleSample(summary *LifecycleRunSummary, item LifecycleSampleItem) {
	if len(summary.Samples) < maxLifecycleSampleItems {
		summary.Samples = append(summary.Samples, item)
	}
}

func addSkipReason(summary *LifecycleRunSummary, reason string) {
	summary.SkippedCount++
	if summary.SkippedReasons == nil {
		summary.SkippedReasons = make(map[string]int64)
	}
	summary.SkippedReasons[reason]++
}

func lifecycleMatchesExt(name string, allowed []string) bool {
	if len(allowed) == 0 {
		return true
	}
	ext := strings.ToLower(strings.TrimPrefix(path.Ext(name), "."))
	if ext == "" {
		return false
	}
	for _, candidate := range allowed {
		if ext == candidate {
			return true
		}
	}
	return false
}

func lifecycleMatchesPrefix(vPath, prefix string) bool {
	if prefix == "" || prefix == "/" {
		return true
	}
	norm := path.Clean("/" + strings.TrimPrefix(strings.ReplaceAll(vPath, "\\", "/"), "/"))
	return norm == prefix || strings.HasPrefix(norm, prefix+"/")
}

func isProtectedVaultPath(vPath string) bool {
	norm := path.Clean("/" + strings.TrimPrefix(strings.ReplaceAll(vPath, "\\", "/"), "/"))
	return norm == "/vault" || strings.HasPrefix(norm, "/vault/")
}

// ListLifecyclePolicies lists all configured lifecycle policies and KPI stats.
func ListLifecyclePolicies(ctx context.Context) (*LifecyclePolicyListResponse, error) {
	store, _, err := lifecycleStoreFromCtx(ctx)
	if err != nil {
		return nil, err
	}
	recs, err := store.ListPolicies(ctx)
	if err != nil {
		return nil, serializer.NewError(serializer.CodeDBError, "Failed to list lifecycle policies", err)
	}
	stats, err := store.GetStats(ctx)
	if err != nil {
		return nil, serializer.NewError(serializer.CodeDBError, "Failed to aggregate lifecycle stats", err)
	}
	items := make([]LifecyclePolicyDTO, 0, len(recs))
	for _, r := range recs {
		items = append(items, toLifecyclePolicyDTO(r))
	}
	return &LifecyclePolicyListResponse{
		Items: items,
		Stats: LifecycleStatsDTO{
			TotalPolicies:   stats.TotalPolicies,
			EnabledPolicies: stats.EnabledPolicies,
			TotalRuns:       stats.TotalRuns,
			ReclaimedBytes:  stats.ReclaimedBytes,
			LastRunAt:       stats.LastRunAt,
		},
	}, nil
}

// CreateLifecyclePolicy validates and creates a new lifecycle policy.
func CreateLifecyclePolicy(ctx context.Context, req *UpsertLifecyclePolicyInput) (*LifecyclePolicyDTO, error) {
	actor, err := requireAdminLifecycleActor(ctx)
	if err != nil {
		return nil, err
	}
	store, dep, err := lifecycleStoreFromCtx(ctx)
	if err != nil {
		return nil, err
	}
	name, ruleType, cron, filter, err := validateLifecyclePolicyInput(ctx, dep, req)
	if err != nil {
		return nil, err
	}
	filterRaw, err := json.Marshal(filter)
	if err != nil {
		return nil, serializer.NewError(serializer.CodeParamErr, "Failed to serialize policy filter", err)
	}
	created, err := store.CreatePolicy(ctx, &inventory.LifecyclePolicyRecord{
		Name:         name,
		Enabled:      req.Enabled,
		RuleType:     ruleType,
		ScheduleCron: cron,
		FilterJSON:   string(filterRaw),
	})
	if err != nil {
		return nil, serializer.NewError(serializer.CodeDBError, "Failed to create lifecycle policy", err)
	}
	RecordAudit(ctx, audit.Entry{
		Action:     "lifecycle.policy.create",
		Category:   "admin",
		TargetType: "lifecycle_policy",
		TargetID:   created.ID,
		TargetName: created.Name,
		Details: map[string]any{
			"actor_id":  actor.ID,
			"rule_type": created.RuleType,
			"enabled":   created.Enabled,
		},
	})
	dto := toLifecyclePolicyDTO(created)
	return &dto, nil
}

// UpdateLifecyclePolicy validates and updates an existing lifecycle policy.
func UpdateLifecyclePolicy(ctx context.Context, id string, req *UpsertLifecyclePolicyInput) (*LifecyclePolicyDTO, error) {
	actor, err := requireAdminLifecycleActor(ctx)
	if err != nil {
		return nil, err
	}
	store, dep, err := lifecycleStoreFromCtx(ctx)
	if err != nil {
		return nil, err
	}
	name, ruleType, cron, filter, err := validateLifecyclePolicyInput(ctx, dep, req)
	if err != nil {
		return nil, err
	}
	filterRaw, err := json.Marshal(filter)
	if err != nil {
		return nil, serializer.NewError(serializer.CodeParamErr, "Failed to serialize policy filter", err)
	}
	updated, err := store.UpdatePolicy(ctx, &inventory.LifecyclePolicyRecord{
		ID:           strings.TrimSpace(id),
		Name:         name,
		Enabled:      req.Enabled,
		RuleType:     ruleType,
		ScheduleCron: cron,
		FilterJSON:   string(filterRaw),
	})
	if err != nil {
		if errors.Is(err, inventory.ErrLifecyclePolicyNotFound) {
			return nil, serializer.NewError(serializer.CodeNotFound, "Lifecycle policy not found", err)
		}
		return nil, serializer.NewError(serializer.CodeDBError, "Failed to update lifecycle policy", err)
	}
	RecordAudit(ctx, audit.Entry{
		Action:     "lifecycle.policy.update",
		Category:   "admin",
		TargetType: "lifecycle_policy",
		TargetID:   updated.ID,
		TargetName: updated.Name,
		Details: map[string]any{
			"actor_id":  actor.ID,
			"rule_type": updated.RuleType,
			"enabled":   updated.Enabled,
		},
	})
	dto := toLifecyclePolicyDTO(updated)
	return &dto, nil
}

// DeleteLifecyclePolicy deletes a lifecycle policy while retaining historical runs.
func DeleteLifecyclePolicy(ctx context.Context, id string) error {
	actor, err := requireAdminLifecycleActor(ctx)
	if err != nil {
		return err
	}
	store, _, err := lifecycleStoreFromCtx(ctx)
	if err != nil {
		return err
	}
	existing, err := store.GetPolicy(ctx, id)
	if err != nil {
		if errors.Is(err, inventory.ErrLifecyclePolicyNotFound) {
			return serializer.NewError(serializer.CodeNotFound, "Lifecycle policy not found", err)
		}
		return serializer.NewError(serializer.CodeDBError, "Failed to load lifecycle policy", err)
	}
	if err := store.DeletePolicy(ctx, id); err != nil {
		if errors.Is(err, inventory.ErrLifecyclePolicyNotFound) {
			return serializer.NewError(serializer.CodeNotFound, "Lifecycle policy not found", err)
		}
		return serializer.NewError(serializer.CodeDBError, "Failed to delete lifecycle policy", err)
	}
	RecordAudit(ctx, audit.Entry{
		Action:     "lifecycle.policy.delete",
		Category:   "admin",
		TargetType: "lifecycle_policy",
		TargetID:   existing.ID,
		TargetName: existing.Name,
		Details: map[string]any{
			"actor_id":  actor.ID,
			"rule_type": existing.RuleType,
		},
	})
	return nil
}

// ListLifecycleRuns returns paginated lifecycle execution logs optionally filtered by policyID.
func ListLifecycleRuns(ctx context.Context, policyID string, page, pageSize int) (*LifecycleRunListResponse, error) {
	store, _, err := lifecycleStoreFromCtx(ctx)
	if err != nil {
		return nil, err
	}
	if page <= 0 {
		page = 1
	}
	if pageSize <= 0 {
		pageSize = 20
	}
	if pageSize > 100 {
		pageSize = 100
	}
	recs, total, err := store.ListRuns(ctx, policyID, page, pageSize)
	if err != nil {
		return nil, serializer.NewError(serializer.CodeDBError, "Failed to list lifecycle runs", err)
	}
	items := make([]LifecycleRunDTO, 0, len(recs))
	for _, r := range recs {
		items = append(items, toLifecycleRunDTO(r))
	}
	return &LifecycleRunListResponse{
		Items: items,
		Pagination: &inventory.PaginationResults{
			Page:       page,
			PageSize:   pageSize,
			TotalItems: int(total),
		},
	}, nil
}

// ExecuteLifecyclePolicy evaluates a policy in dry-run or live mode and records a lifecycle_runs entry.
func ExecuteLifecyclePolicy(ctx context.Context, policyID string, dryRun bool, opts ...LifecycleOption) (*LifecycleRunDTO, error) {
	actor, err := requireAdminLifecycleActor(ctx)
	if err != nil {
		return nil, err
	}
	store, dep, err := lifecycleStoreFromCtx(ctx)
	if err != nil {
		return nil, err
	}
	policy, err := store.GetPolicy(ctx, policyID)
	if err != nil {
		if errors.Is(err, inventory.ErrLifecyclePolicyNotFound) {
			return nil, serializer.NewError(serializer.CodeNotFound, "Lifecycle policy not found", err)
		}
		return nil, serializer.NewError(serializer.CodeDBError, "Failed to load lifecycle policy", err)
	}
	var filter LifecycleFilter
	_ = json.Unmarshal([]byte(policy.FilterJSON), &filter)
	filter, err = normalizeLifecycleFilter(policy.RuleType, filter)
	if err != nil {
		return nil, err
	}

	cfg := lifecycleExecConfig{nowFunc: time.Now}
	for _, opt := range opts {
		if opt != nil {
			opt(&cfg)
		}
	}
	now := cfg.nowFunc().UTC()

	run, err := store.CreateRun(ctx, &inventory.LifecycleRunRecord{
		PolicyID:    policy.ID,
		PolicyName:  policy.Name,
		RuleType:    policy.RuleType,
		DryRun:      dryRun,
		Status:      inventory.LifecycleRunStatusRunning,
		SummaryJSON: "{}",
		TriggeredBy: actor.ID,
		StartedAt:   now.UnixMilli(),
	})
	if err != nil {
		return nil, serializer.NewError(serializer.CodeDBError, "Failed to create lifecycle run record", err)
	}

	summary := LifecycleRunSummary{Samples: []LifecycleSampleItem{}}
	var (
		matchedCount   int64
		affectedCount  int64
		reclaimedBytes int64
		execErr        error
	)

	switch policy.RuleType {
	case inventory.LifecycleRuleTrashCleanup:
		matchedCount, affectedCount, reclaimedBytes, execErr = runTrashCleanup(ctx, dep, filter, dryRun, now, &summary)
	case inventory.LifecycleRuleExpiredShareCleanup:
		matchedCount, affectedCount, reclaimedBytes, execErr = runExpiredShareCleanup(ctx, dep, filter, dryRun, now, &summary)
	case inventory.LifecycleRuleStorageTierMigrate:
		matchedCount, affectedCount, reclaimedBytes, execErr = runStorageTierMigrate(ctx, dep, filter, dryRun, now, &summary)
	default:
		execErr = fmt.Errorf("unsupported lifecycle rule_type %q", policy.RuleType)
	}

	status := inventory.LifecycleRunStatusCompleted
	if execErr != nil {
		status = inventory.LifecycleRunStatusFailed
		summary.Errors = append(summary.Errors, execErr.Error())
	}
	summaryBytes, _ := json.Marshal(summary)
	finishedAt := cfg.nowFunc().UTC().UnixMilli()
	run.Status = status
	run.MatchedCount = matchedCount
	run.AffectedCount = affectedCount
	run.ReclaimedBytes = reclaimedBytes
	run.SummaryJSON = string(summaryBytes)
	run.FinishedAt = finishedAt
	if _, finishErr := store.FinishRun(ctx, run); finishErr != nil {
		return nil, serializer.NewError(serializer.CodeDBError, "Failed to finalize lifecycle run", finishErr)
	}
	_ = store.TouchPolicyLastRun(ctx, policy.ID, finishedAt, status)

	auditOutcome := auditlog.OutcomeSuccess
	if execErr != nil {
		auditOutcome = auditlog.OutcomeError
	}
	RecordAudit(ctx, audit.Entry{
		Action:     "lifecycle.policy.run",
		Category:   "admin",
		TargetType: "lifecycle_policy",
		TargetID:   policy.ID,
		TargetName: policy.Name,
		Outcome:    auditOutcome,
		Details: map[string]any{
			"actor_id":        actor.ID,
			"run_id":          run.ID,
			"rule_type":       policy.RuleType,
			"dry_run":         dryRun,
			"matched_count":   matchedCount,
			"affected_count":  affectedCount,
			"reclaimed_bytes": reclaimedBytes,
			"skipped_count":   summary.SkippedCount,
		},
	})

	dto := toLifecycleRunDTO(run)
	return &dto, nil
}

func runTrashCleanup(
	ctx context.Context,
	dep dependency.Dep,
	filter LifecycleFilter,
	dryRun bool,
	now time.Time,
	summary *LifecycleRunSummary,
) (matchedCount, affectedCount, reclaimedBytes int64, err error) {
	db := dep.DBClient()
	hasher := dep.HashIDEncoder()

	// Canonical PageNest trash representation: soft-deleted files have parent cleared
	// (file_children IS NULL) and carry sys:restore_uri metadata. Active files always
	// have either a parent folder or are user roots (no sys:restore_uri).
	trashFiles, qErr := db.File.Query().
		Where(
			file.FileChildrenIsNil(),
			file.HasMetadataWith(metadata.NameEQ(dbfs.MetadataRestoreUri)),
		).
		WithMetadata(func(mq *ent.MetadataQuery) {
			mq.Where(metadata.NameIn(dbfs.MetadataRestoreUri, dbfs.MetadataExpectedCollectTime))
		}).
		WithEntities().
		WithOwner(func(uq *ent.UserQuery) {
			uq.WithGroup()
		}).
		Limit(filter.BatchLimit * 2).
		All(ctx)
	if qErr != nil {
		return 0, 0, 0, fmt.Errorf("query trash items: %w", qErr)
	}

	cutoff := time.Time{}
	if filter.OlderThanDays > 0 {
		cutoff = now.Add(-time.Duration(filter.OlderThanDays) * 24 * time.Hour)
	}

	for _, f := range trashFiles {
		if matchedCount >= int64(filter.BatchLimit) {
			break
		}
		var restoreURI string
		for _, md := range f.Edges.Metadata {
			if md.Name == dbfs.MetadataRestoreUri {
				restoreURI = md.Value
				break
			}
		}
		if restoreURI == "" {
			// Double safety guard: never touch any record missing sys:restore_uri.
			addSkipReason(summary, "missing_restore_uri")
			continue
		}
		origPath := restoreURI
		if parsed, pErr := fs.NewUriFromString(restoreURI); pErr == nil {
			origPath = path.Clean("/" + strings.TrimPrefix(parsed.Path(), "/"))
		}
		origName := path.Base(origPath)
		if !lifecycleMatchesPrefix(origPath, filter.PathPrefix) {
			continue
		}
		if !lifecycleMatchesExt(origName, filter.Extensions) {
			continue
		}
		if filter.MinSizeBytes > 0 && f.Size < filter.MinSizeBytes {
			continue
		}
		if !cutoff.IsZero() && f.UpdatedAt.After(cutoff) {
			continue
		}

		matchedCount++
		var estBytes int64
		for _, e := range f.Edges.Entities {
			if e.ReferenceCount <= 1 {
				estBytes += e.Size
			}
		}
		if estBytes == 0 && f.Size > 0 && len(f.Edges.Entities) == 0 {
			estBytes = f.Size
		}

		encodedID := hashid.EncodeFileID(hasher, f.ID)
		if dryRun {
			reclaimedBytes += estBytes
			appendLifecycleSample(summary, LifecycleSampleItem{
				ID:     encodedID,
				Name:   origName,
				Path:   origPath,
				Size:   f.Size,
				Reason: "trashed_older_than_cutoff",
				Action: "would_delete",
			})
			continue
		}

		owner := f.Edges.Owner
		if owner == nil {
			addSkipReason(summary, "missing_owner")
			continue
		}
		fm := manager.NewFileManager(dep, owner)
		trashURI, uErr := fs.NewUriFromString(fmt.Sprintf("%s://%s/%s", constants.CloudreveScheme, constants.FileSystemTrash, f.Name))
		if uErr != nil {
			fm.Recycle()
			addSkipReason(summary, "invalid_trash_uri")
			summary.Errors = append(summary.Errors, fmt.Sprintf("file %s: %v", encodedID, uErr))
			continue
		}
		delErr := fm.Delete(ctx, []*fs.URI{trashURI}, fs.WithSysSkipSoftDelete(true), fs.WithSkipSoftDelete(true))
		fm.Recycle()
		if delErr != nil {
			addSkipReason(summary, "delete_failed")
			summary.Errors = append(summary.Errors, fmt.Sprintf("file %s (%s): %v", encodedID, origName, delErr))
			continue
		}
		affectedCount++
		reclaimedBytes += estBytes
		appendLifecycleSample(summary, LifecycleSampleItem{
			ID:     encodedID,
			Name:   origName,
			Path:   origPath,
			Size:   f.Size,
			Reason: "trashed_permanently_removed",
			Action: "deleted",
		})
	}
	return matchedCount, affectedCount, reclaimedBytes, nil
}

func runExpiredShareCleanup(
	ctx context.Context,
	dep dependency.Dep,
	filter LifecycleFilter,
	dryRun bool,
	now time.Time,
	summary *LifecycleRunSummary,
) (matchedCount, affectedCount, reclaimedBytes int64, err error) {
	db := dep.DBClient()
	hasher := dep.HashIDEncoder()

	shares, qErr := db.Share.Query().
		WithFile().
		Limit(filter.BatchLimit * 4).
		All(ctx)
	if qErr != nil {
		return 0, 0, 0, fmt.Errorf("query shares: %w", qErr)
	}

	cutoff := time.Time{}
	if filter.OlderThanDays > 0 {
		cutoff = now.Add(-time.Duration(filter.OlderThanDays) * 24 * time.Hour)
	}

	idsToDelete := make([]int, 0)
	for _, s := range shares {
		if matchedCount >= int64(filter.BatchLimit) {
			break
		}
		isExpired := s.Expires != nil && s.Expires.Before(now)
		isExhausted := filter.IncludeExhaustedShares && s.RemainDownloads != nil && *s.RemainDownloads <= 0
		if !isExpired && !isExhausted {
			continue
		}
		reason := "expired"
		refTime := s.UpdatedAt
		if isExpired {
			refTime = *s.Expires
		} else {
			reason = "exhausted"
		}
		if !cutoff.IsZero() && refTime.After(cutoff) {
			continue
		}

		matchedCount++
		fileName := ""
		if s.Edges.File != nil {
			fileName = s.Edges.File.Name
		}
		encodedID := hashid.EncodeShareID(hasher, s.ID)
		if dryRun {
			appendLifecycleSample(summary, LifecycleSampleItem{
				ID:     encodedID,
				Name:   fileName,
				Reason: reason,
				Action: "would_delete",
			})
			continue
		}
		idsToDelete = append(idsToDelete, s.ID)
		appendLifecycleSample(summary, LifecycleSampleItem{
			ID:     encodedID,
			Name:   fileName,
			Reason: reason,
			Action: "deleted",
		})
	}

	if !dryRun && len(idsToDelete) > 0 {
		if err := dep.ShareClient().DeleteBatch(ctx, idsToDelete); err != nil {
			return matchedCount, 0, 0, fmt.Errorf("delete expired shares: %w", err)
		}
		affectedCount = int64(len(idsToDelete))
	}
	return matchedCount, affectedCount, reclaimedBytes, nil
}

func runStorageTierMigrate(
	ctx context.Context,
	dep dependency.Dep,
	filter LifecycleFilter,
	dryRun bool,
	now time.Time,
	summary *LifecycleRunSummary,
) (matchedCount, affectedCount, reclaimedBytes int64, err error) {
	db := dep.DBClient()
	hasher := dep.HashIDEncoder()

	if filter.TargetPolicyID <= 0 {
		return 0, 0, 0, errors.New("target_policy_id is required")
	}
	targetPolicy, err := db.StoragePolicy.Get(ctx, filter.TargetPolicyID)
	if err != nil || targetPolicy == nil {
		return 0, 0, 0, fmt.Errorf("target storage policy %d not found", filter.TargetPolicyID)
	}

	policies, err := db.StoragePolicy.Query().All(ctx)
	if err != nil {
		return 0, 0, 0, fmt.Errorf("query storage policies: %w", err)
	}
	policyMap := make(map[int]*ent.StoragePolicy, len(policies))
	for _, p := range policies {
		policyMap[p.ID] = p
	}

	// Select only regular active files not already on the target policy.
	// Trashed items have file_children IS NULL / sys:restore_uri; zero-knowledge vault items live in zk_vault_items.
	candidates, qErr := db.File.Query().
		Where(
			file.Type(int(types.FileTypeFile)),
			file.DeletedAtIsNil(),
			file.IsSymbolic(false),
			file.FileChildrenNotNil(),
		).
		WithEntities().
		WithMetadata(func(mq *ent.MetadataQuery) {
			mq.Where(metadata.NameEQ(dbfs.MetadataRestoreUri))
		}).
		WithOwner().
		Order(ent.Asc(file.FieldUpdatedAt)).
		Limit(filter.BatchLimit * 4).
		All(ctx)
	if qErr != nil {
		return 0, 0, 0, fmt.Errorf("query migration candidates: %w", qErr)
	}

	cutoff := time.Time{}
	if filter.OlderThanDays > 0 {
		cutoff = now.Add(-time.Duration(filter.OlderThanDays) * 24 * time.Hour)
	}

	activePathsByOwner := make(map[int]map[int]string)
	resolvePath := func(f *ent.File) (string, bool) {
		paths, ok := activePathsByOwner[f.OwnerID]
		if !ok {
			pMap, pErr := dep.FileClient().ActiveFolderVirtualPaths(ctx, f.OwnerID)
			if pErr != nil {
				return "", false
			}
			paths = pMap
			activePathsByOwner[f.OwnerID] = paths
		}
		parentPath, active := paths[f.FileChildren]
		if !active {
			return "", false
		}
		return joinVirtualPath(parentPath, f.Name), true
	}

	for _, f := range candidates {
		if matchedCount >= int64(filter.BatchLimit) {
			break
		}
		if len(f.Edges.Metadata) > 0 {
			// Guard against any trash record retaining stale parent links.
			addSkipReason(summary, "trash_item_excluded")
			continue
		}
		if !cutoff.IsZero() && f.UpdatedAt.After(cutoff) {
			continue
		}
		if filter.MinSizeBytes > 0 && f.Size < filter.MinSizeBytes {
			continue
		}
		if !lifecycleMatchesExt(f.Name, filter.Extensions) {
			continue
		}
		vPath, active := resolvePath(f)
		if !active {
			addSkipReason(summary, "inactive_parent")
			continue
		}
		if isProtectedVaultPath(vPath) {
			addSkipReason(summary, "vault_excluded")
			continue
		}
		if !lifecycleMatchesPrefix(vPath, filter.PathPrefix) {
			continue
		}

		var primaryEntity *ent.Entity
		for _, e := range f.Edges.Entities {
			if e.ID == f.PrimaryEntity && e.DeletedAt == nil && e.UploadSessionID == nil {
				primaryEntity = e
				break
			}
		}
		if primaryEntity == nil {
			addSkipReason(summary, "missing_primary_entity")
			continue
		}
		if primaryEntity.StoragePolicyEntities == targetPolicy.ID {
			continue
		}
		sourcePolicy := policyMap[primaryEntity.StoragePolicyEntities]
		if sourcePolicy == nil {
			addSkipReason(summary, "missing_source_policy")
			continue
		}

		matchedCount++
		encodedID := hashid.EncodeFileID(hasher, f.ID)
		if sourcePolicy.Type != types.PolicyTypeLocal || targetPolicy.Type != types.PolicyTypeLocal {
			reason := fmt.Sprintf("unsupported_driver_pair_%s_to_%s", sourcePolicy.Type, targetPolicy.Type)
			addSkipReason(summary, reason)
			appendLifecycleSample(summary, LifecycleSampleItem{
				ID:       encodedID,
				Name:     f.Name,
				Path:     vPath,
				Size:     primaryEntity.Size,
				PolicyID: sourcePolicy.ID,
				Reason:   reason,
				Action:   "skipped",
			})
			continue
		}

		if dryRun {
			reclaimedBytes += primaryEntity.Size
			appendLifecycleSample(summary, LifecycleSampleItem{
				ID:       encodedID,
				Name:     f.Name,
				Path:     vPath,
				Size:     primaryEntity.Size,
				PolicyID: sourcePolicy.ID,
				Reason:   fmt.Sprintf("migrate_%d_to_%d", sourcePolicy.ID, targetPolicy.ID),
				Action:   "would_migrate",
			})
			continue
		}

		migratedBytes, mErr := migrateLocalEntitySafely(ctx, db, f, primaryEntity, sourcePolicy, targetPolicy, vPath, now)
		if mErr != nil {
			addSkipReason(summary, "migrate_failed")
			summary.Errors = append(summary.Errors, fmt.Sprintf("file %s (%s): %v", encodedID, f.Name, mErr))
			continue
		}
		affectedCount++
		reclaimedBytes += migratedBytes
		appendLifecycleSample(summary, LifecycleSampleItem{
			ID:       encodedID,
			Name:     f.Name,
			Path:     vPath,
			Size:     migratedBytes,
			PolicyID: targetPolicy.ID,
			Reason:   fmt.Sprintf("migrated_%d_to_%d", sourcePolicy.ID, targetPolicy.ID),
			Action:   "migrated",
		})
	}
	if dryRun {
		summary.Notes = "Dry-run preview only. Zero files were copied or modified."
	}
	return matchedCount, affectedCount, reclaimedBytes, nil
}

func resolveLifecycleTargetSavePath(targetPolicy *ent.StoragePolicy, ownerID int, fileName, virtualPath string, now time.Time) string {
	dirRule := filepath.ToSlash(strings.TrimSpace(targetPolicy.DirNameRule))
	if dirRule == "" {
		dirRule = "uploads/{uid}/{date}"
	}
	baseTable := map[string]string{
		"{uid}":      strconv.Itoa(ownerID),
		"{datetime}": now.Format("20060102150405"),
		"{date}":     now.Format("20060102"),
		"{year}":     now.Format("2006"),
		"{month}":    now.Format("01"),
		"{day}":      now.Format("02"),
		"{hour}":     now.Format("15"),
		"{minute}":   now.Format("04"),
		"{second}":   now.Format("05"),
		"{path}":     path.Dir(virtualPath),
	}
	dirRule = util.Replace(baseTable, dirRule)
	if strings.HasPrefix(dirRule, "/") {
		dirRule = path.Clean(dirRule)
	} else {
		dirRule = strings.TrimLeft(path.Clean("/"+dirRule), "/")
	}

	ext := filepath.Ext(fileName)
	uid := uuid.Must(uuid.NewV4()).String()
	nameRule := strings.TrimSpace(targetPolicy.FileNameRule)
	if nameRule == "" {
		nameRule = "{uuid}_{originname}"
	}
	nameRule = util.Replace(baseTable, nameRule)
	nameRule = util.Replace(map[string]string{
		"{originname}":             fileName,
		"{ext}":                    ext,
		"{originname_without_ext}": strings.TrimSuffix(fileName, ext),
		"{uuid}":                   uid,
	}, nameRule)
	nameRule = path.Base(strings.ReplaceAll(nameRule, "\\", "/"))
	if nameRule == "" || nameRule == "." || nameRule == ".." {
		nameRule = uid + ext
	}
	if dirRule == "" || dirRule == "." {
		return nameRule
	}
	return path.Join(dirRule, nameRule)
}

func migrateLocalEntitySafely(
	ctx context.Context,
	db *ent.Client,
	f *ent.File,
	oldEntity *ent.Entity,
	_ *ent.StoragePolicy,
	targetPolicy *ent.StoragePolicy,
	virtualPath string,
	now time.Time,
) (int64, error) {
	srcPath := util.RelativePath(filepath.FromSlash(oldEntity.Source))
	srcFile, err := os.Open(srcPath)
	if err != nil {
		return 0, fmt.Errorf("open source entity: %w", err)
	}
	defer srcFile.Close()

	dstRel := resolveLifecycleTargetSavePath(targetPolicy, f.OwnerID, f.Name, virtualPath, now)
	dstAbs := util.RelativePath(filepath.FromSlash(dstRel))
	if err := os.MkdirAll(filepath.Dir(dstAbs), 0o750); err != nil {
		return 0, fmt.Errorf("create target directory: %w", err)
	}

	tmpPath := dstAbs + ".pagenest-migrate.tmp"
	dstFile, err := os.OpenFile(tmpPath, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o640)
	if err != nil {
		return 0, fmt.Errorf("open target temp file: %w", err)
	}

	hasher := sha256.New()
	written, copyErr := io.Copy(io.MultiWriter(dstFile, hasher), srcFile)
	syncErr := dstFile.Sync()
	closeErr := dstFile.Close()
	if copyErr != nil || syncErr != nil || closeErr != nil {
		_ = os.Remove(tmpPath)
		if copyErr != nil {
			return 0, fmt.Errorf("copy entity data: %w", copyErr)
		}
		if syncErr != nil {
			return 0, fmt.Errorf("sync temp file: %w", syncErr)
		}
		return 0, fmt.Errorf("close temp file: %w", closeErr)
	}

	sumHex := hex.EncodeToString(hasher.Sum(nil))
	if oldEntity.Size > 0 && written != oldEntity.Size {
		_ = os.Remove(tmpPath)
		return 0, fmt.Errorf("size mismatch after copy: got %d want %d", written, oldEntity.Size)
	}
	if oldEntity.ContentSha256 != "" && !strings.EqualFold(oldEntity.ContentSha256, sumHex) {
		_ = os.Remove(tmpPath)
		return 0, fmt.Errorf("sha256 mismatch after copy")
	}

	if err := os.Rename(tmpPath, dstAbs); err != nil {
		_ = os.Remove(tmpPath)
		return 0, fmt.Errorf("commit migrated file: %w", err)
	}

	tx, err := db.Tx(ctx)
	if err != nil {
		_ = os.Remove(dstAbs)
		return 0, fmt.Errorf("start db tx: %w", err)
	}
	createEnt := tx.Entity.Create().
		SetType(oldEntity.Type).
		SetSource(dstRel).
		SetSize(written).
		SetReferenceCount(1).
		SetStoragePolicyID(targetPolicy.ID).
		SetContentSha256(sumHex)
	if oldEntity.CreatedBy > 0 {
		createEnt = createEnt.SetCreatedBy(oldEntity.CreatedBy)
	}
	newEnt, err := createEnt.Save(ctx)
	if err != nil {
		_ = tx.Rollback()
		_ = os.Remove(dstAbs)
		return 0, fmt.Errorf("create target entity: %w", err)
	}

	if _, err := tx.File.UpdateOneID(f.ID).
		SetPrimaryEntity(newEnt.ID).
		SetStoragePolicyFiles(targetPolicy.ID).
		AddEntityIDs(newEnt.ID).
		RemoveEntityIDs(oldEntity.ID).
		Save(ctx); err != nil {
		_ = tx.Rollback()
		_ = os.Remove(dstAbs)
		return 0, fmt.Errorf("relink file to target entity: %w", err)
	}

	oldRefUpdated, err := tx.Entity.UpdateOneID(oldEntity.ID).
		AddReferenceCount(-1).
		Save(ctx)
	if err != nil {
		_ = tx.Rollback()
		_ = os.Remove(dstAbs)
		return 0, fmt.Errorf("decrement old entity refcount: %w", err)
	}

	removeOldDisk := false
	if oldRefUpdated.ReferenceCount <= 0 {
		if err := tx.Entity.UpdateOneID(oldEntity.ID).
			SetReferenceCount(0).
			SetDeletedAt(now).
			Exec(ctx); err != nil {
			_ = tx.Rollback()
			_ = os.Remove(dstAbs)
			return 0, fmt.Errorf("mark old entity deleted: %w", err)
		}
		removeOldDisk = true
	}

	if err := tx.Commit(); err != nil {
		_ = tx.Rollback()
		_ = os.Remove(dstAbs)
		return 0, fmt.Errorf("commit migration tx: %w", err)
	}

	if removeOldDisk && oldEntity.Source != "" && oldEntity.Source != dstRel {
		_ = os.Remove(srcPath)
	}
	return written, nil
}
