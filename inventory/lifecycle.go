package inventory

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"strings"
	"time"

	"entgo.io/ent/dialect"
	"github.com/wzf2000/pagenest-drive/ent"
	"github.com/wzf2000/pagenest-drive/pkg/logging"
)

const (
	LifecycleRuleTrashCleanup        = "trash_cleanup"
	LifecycleRuleExpiredShareCleanup = "expired_share_cleanup"
	LifecycleRuleStorageTierMigrate  = "storage_tier_migrate"

	LifecycleRunStatusRunning   = "running"
	LifecycleRunStatusCompleted = "completed"
	LifecycleRunStatusFailed    = "failed"
)

var (
	// ErrLifecyclePolicyNotFound indicates a lifecycle_policies record does not exist.
	ErrLifecyclePolicyNotFound = errors.New("lifecycle policy not found")
	// ErrLifecycleRunNotFound indicates a lifecycle_runs record does not exist.
	ErrLifecycleRunNotFound = errors.New("lifecycle run not found")
)

// LifecyclePolicyRecord stores an administrator-defined data lifecycle governance policy.
type LifecyclePolicyRecord struct {
	ID            string `json:"id"`
	Name          string `json:"name"`
	Enabled       bool   `json:"enabled"`
	RuleType      string `json:"rule_type"`
	ScheduleCron  string `json:"schedule_cron"`
	FilterJSON    string `json:"filter_json"`
	LastRunAt     int64  `json:"last_run_at"`
	LastRunStatus string `json:"last_run_status"`
	CreatedAt     int64  `json:"created_at"`
	UpdatedAt     int64  `json:"updated_at"`
}

// LifecycleRunRecord stores the execution summary for a dry-run or live lifecycle policy run.
type LifecycleRunRecord struct {
	ID             string `json:"id"`
	PolicyID       string `json:"policy_id"`
	PolicyName     string `json:"policy_name"`
	RuleType       string `json:"rule_type"`
	DryRun         bool   `json:"dry_run"`
	Status         string `json:"status"`
	MatchedCount   int64  `json:"matched_count"`
	AffectedCount  int64  `json:"affected_count"`
	ReclaimedBytes int64  `json:"reclaimed_bytes"`
	SummaryJSON    string `json:"summary_json"`
	TriggeredBy    int    `json:"triggered_by"`
	StartedAt      int64  `json:"started_at"`
	FinishedAt     int64  `json:"finished_at"`
}

// LifecycleStats summarizes current lifecycle policies and historical runs.
type LifecycleStats struct {
	TotalPolicies   int64
	EnabledPolicies int64
	TotalRuns       int64
	ReclaimedBytes  int64
	LastRunAt       int64
}

// LifecycleStore provides SQLite/MySQL/PostgreSQL-compatible persistence for Milestone 11A tables.
type LifecycleStore struct {
	client *ent.Client
}

// NewLifecycleStore constructs a LifecycleStore backed by the shared ent.Client.
func NewLifecycleStore(client *ent.Client) *LifecycleStore {
	return &LifecycleStore{client: client}
}

// LifecycleSchemaSQL returns dialect-specific DDL statements for lifecycle_policies and lifecycle_runs.
func LifecycleSchemaSQL(dialectName string) []string {
	switch dialectName {
	case dialect.MySQL:
		return []string{
			`CREATE TABLE IF NOT EXISTS lifecycle_policies (
				id VARCHAR(64) NOT NULL,
				name VARCHAR(191) NOT NULL,
				enabled TINYINT(1) NOT NULL DEFAULT 0,
				rule_type VARCHAR(64) NOT NULL,
				schedule_cron VARCHAR(128) NOT NULL DEFAULT '',
				filter_json TEXT NOT NULL,
				last_run_at BIGINT NOT NULL DEFAULT 0,
				last_run_status VARCHAR(32) NOT NULL DEFAULT '',
				created_at BIGINT NOT NULL,
				updated_at BIGINT NOT NULL,
				PRIMARY KEY (id),
				INDEX idx_lifecycle_policies_enabled_type (enabled, rule_type)
			) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_unicode_ci`,
			`CREATE TABLE IF NOT EXISTS lifecycle_runs (
				id VARCHAR(64) NOT NULL,
				policy_id VARCHAR(64) NOT NULL,
				policy_name VARCHAR(191) NOT NULL DEFAULT '',
				rule_type VARCHAR(64) NOT NULL,
				dry_run TINYINT(1) NOT NULL DEFAULT 1,
				status VARCHAR(32) NOT NULL,
				matched_count BIGINT NOT NULL DEFAULT 0,
				affected_count BIGINT NOT NULL DEFAULT 0,
				reclaimed_bytes BIGINT NOT NULL DEFAULT 0,
				summary_json TEXT NOT NULL,
				triggered_by BIGINT NOT NULL DEFAULT 0,
				started_at BIGINT NOT NULL,
				finished_at BIGINT NOT NULL DEFAULT 0,
				PRIMARY KEY (id),
				INDEX idx_lifecycle_runs_policy_started (policy_id, started_at),
				INDEX idx_lifecycle_runs_started (started_at)
			) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_unicode_ci`,
		}
	case dialect.Postgres:
		return []string{
			`CREATE TABLE IF NOT EXISTS lifecycle_policies (
				id VARCHAR(64) PRIMARY KEY,
				name VARCHAR(191) NOT NULL,
				enabled BOOLEAN NOT NULL DEFAULT FALSE,
				rule_type VARCHAR(64) NOT NULL,
				schedule_cron VARCHAR(128) NOT NULL DEFAULT '',
				filter_json TEXT NOT NULL,
				last_run_at BIGINT NOT NULL DEFAULT 0,
				last_run_status VARCHAR(32) NOT NULL DEFAULT '',
				created_at BIGINT NOT NULL,
				updated_at BIGINT NOT NULL
			)`,
			`CREATE INDEX IF NOT EXISTS idx_lifecycle_policies_enabled_type ON lifecycle_policies (enabled, rule_type)`,
			`CREATE TABLE IF NOT EXISTS lifecycle_runs (
				id VARCHAR(64) PRIMARY KEY,
				policy_id VARCHAR(64) NOT NULL,
				policy_name VARCHAR(191) NOT NULL DEFAULT '',
				rule_type VARCHAR(64) NOT NULL,
				dry_run BOOLEAN NOT NULL DEFAULT TRUE,
				status VARCHAR(32) NOT NULL,
				matched_count BIGINT NOT NULL DEFAULT 0,
				affected_count BIGINT NOT NULL DEFAULT 0,
				reclaimed_bytes BIGINT NOT NULL DEFAULT 0,
				summary_json TEXT NOT NULL,
				triggered_by BIGINT NOT NULL DEFAULT 0,
				started_at BIGINT NOT NULL,
				finished_at BIGINT NOT NULL DEFAULT 0
			)`,
			`CREATE INDEX IF NOT EXISTS idx_lifecycle_runs_policy_started ON lifecycle_runs (policy_id, started_at DESC)`,
			`CREATE INDEX IF NOT EXISTS idx_lifecycle_runs_started ON lifecycle_runs (started_at DESC)`,
		}
	default:
		return []string{
			`CREATE TABLE IF NOT EXISTS lifecycle_policies (
				id TEXT PRIMARY KEY,
				name TEXT NOT NULL,
				enabled INTEGER NOT NULL DEFAULT 0,
				rule_type TEXT NOT NULL,
				schedule_cron TEXT NOT NULL DEFAULT '',
				filter_json TEXT NOT NULL,
				last_run_at INTEGER NOT NULL DEFAULT 0,
				last_run_status TEXT NOT NULL DEFAULT '',
				created_at INTEGER NOT NULL,
				updated_at INTEGER NOT NULL
			)`,
			`CREATE INDEX IF NOT EXISTS idx_lifecycle_policies_enabled_type ON lifecycle_policies (enabled, rule_type)`,
			`CREATE TABLE IF NOT EXISTS lifecycle_runs (
				id TEXT PRIMARY KEY,
				policy_id TEXT NOT NULL,
				policy_name TEXT NOT NULL DEFAULT '',
				rule_type TEXT NOT NULL,
				dry_run INTEGER NOT NULL DEFAULT 1,
				status TEXT NOT NULL,
				matched_count INTEGER NOT NULL DEFAULT 0,
				affected_count INTEGER NOT NULL DEFAULT 0,
				reclaimed_bytes INTEGER NOT NULL DEFAULT 0,
				summary_json TEXT NOT NULL,
				triggered_by INTEGER NOT NULL DEFAULT 0,
				started_at INTEGER NOT NULL,
				finished_at INTEGER NOT NULL DEFAULT 0
			)`,
			`CREATE INDEX IF NOT EXISTS idx_lifecycle_runs_policy_started ON lifecycle_runs (policy_id, started_at DESC)`,
			`CREATE INDEX IF NOT EXISTS idx_lifecycle_runs_started ON lifecycle_runs (started_at DESC)`,
		}
	}
}

// EnsureLifecycleSchemaExtensions idempotently provisions lifecycle_policies and lifecycle_runs tables.
func EnsureLifecycleSchemaExtensions(ctx context.Context, _ logging.Logger, client *ent.Client) error {
	if client == nil {
		return errors.New("nil database client")
	}
	for _, stmt := range LifecycleSchemaSQL(client.Dialect()) {
		if _, err := client.ExecContext(ctx, stmt); err != nil {
			return fmt.Errorf("apply lifecycle schema statement: %w", err)
		}
	}
	return nil
}

func (s *LifecycleStore) rebind(query string) string {
	if s.client.Dialect() != dialect.Postgres {
		return query
	}
	var b strings.Builder
	b.Grow(len(query) + 16)
	idx := 1
	for i := 0; i < len(query); i++ {
		if query[i] == '?' {
			fmt.Fprintf(&b, "$%d", idx)
			idx++
			continue
		}
		b.WriteByte(query[i])
	}
	return b.String()
}

func generateLifecycleID(prefix string) (string, error) {
	var raw [12]byte
	if _, err := rand.Read(raw[:]); err != nil {
		return "", err
	}
	return prefix + "_" + hex.EncodeToString(raw[:]), nil
}

func boolToDBVal(d string, v bool) any {
	if d == dialect.Postgres {
		return v
	}
	if v {
		return 1
	}
	return 0
}

// CreatePolicy inserts a new lifecycle policy record.
func (s *LifecycleStore) CreatePolicy(ctx context.Context, rec *LifecyclePolicyRecord) (*LifecyclePolicyRecord, error) {
	if rec == nil {
		return nil, errors.New("nil lifecycle policy")
	}
	id := strings.TrimSpace(rec.ID)
	if id == "" {
		var err error
		id, err = generateLifecycleID("lcp")
		if err != nil {
			return nil, fmt.Errorf("generate lifecycle policy id: %w", err)
		}
	}
	now := time.Now().UnixMilli()
	createdAt := rec.CreatedAt
	if createdAt <= 0 {
		createdAt = now
	}
	updatedAt := rec.UpdatedAt
	if updatedAt <= 0 {
		updatedAt = now
	}
	filterJSON := strings.TrimSpace(rec.FilterJSON)
	if filterJSON == "" {
		filterJSON = "{}"
	}
	query := s.rebind(`INSERT INTO lifecycle_policies (
		id, name, enabled, rule_type, schedule_cron, filter_json, last_run_at, last_run_status, created_at, updated_at
	) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`)
	if _, err := s.client.ExecContext(ctx, query,
		id,
		rec.Name,
		boolToDBVal(s.client.Dialect(), rec.Enabled),
		rec.RuleType,
		rec.ScheduleCron,
		filterJSON,
		rec.LastRunAt,
		rec.LastRunStatus,
		createdAt,
		updatedAt,
	); err != nil {
		return nil, fmt.Errorf("insert lifecycle policy: %w", err)
	}
	out := *rec
	out.ID = id
	out.FilterJSON = filterJSON
	out.CreatedAt = createdAt
	out.UpdatedAt = updatedAt
	return &out, nil
}

// GetPolicy fetches a single lifecycle policy by ID.
func (s *LifecycleStore) GetPolicy(ctx context.Context, id string) (*LifecyclePolicyRecord, error) {
	query := s.rebind(`SELECT id, name, enabled, rule_type, schedule_cron, filter_json, last_run_at, last_run_status, created_at, updated_at
		FROM lifecycle_policies WHERE id = ?`)
	rows, err := s.client.QueryContext(ctx, query, strings.TrimSpace(id))
	if err != nil {
		return nil, fmt.Errorf("query lifecycle policy: %w", err)
	}
	defer rows.Close()
	if !rows.Next() {
		if err := rows.Err(); err != nil {
			return nil, err
		}
		return nil, ErrLifecyclePolicyNotFound
	}
	rec, err := scanLifecyclePolicy(rows)
	if err != nil {
		return nil, err
	}
	return rec, rows.Err()
}

// ListPolicies returns all lifecycle policies ordered by creation time descending.
func (s *LifecycleStore) ListPolicies(ctx context.Context) ([]*LifecyclePolicyRecord, error) {
	rows, err := s.client.QueryContext(ctx, `SELECT id, name, enabled, rule_type, schedule_cron, filter_json, last_run_at, last_run_status, created_at, updated_at
		FROM lifecycle_policies ORDER BY created_at DESC, id ASC`)
	if err != nil {
		return nil, fmt.Errorf("list lifecycle policies: %w", err)
	}
	defer rows.Close()
	var out []*LifecyclePolicyRecord
	for rows.Next() {
		rec, err := scanLifecyclePolicy(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, rec)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	if out == nil {
		out = []*LifecyclePolicyRecord{}
	}
	return out, nil
}

// UpdatePolicy updates mutable fields of an existing lifecycle policy.
func (s *LifecycleStore) UpdatePolicy(ctx context.Context, rec *LifecyclePolicyRecord) (*LifecyclePolicyRecord, error) {
	if rec == nil || strings.TrimSpace(rec.ID) == "" {
		return nil, ErrLifecyclePolicyNotFound
	}
	filterJSON := strings.TrimSpace(rec.FilterJSON)
	if filterJSON == "" {
		filterJSON = "{}"
	}
	updatedAt := rec.UpdatedAt
	if updatedAt <= 0 {
		updatedAt = time.Now().UnixMilli()
	}
	query := s.rebind(`UPDATE lifecycle_policies
		SET name = ?, enabled = ?, rule_type = ?, schedule_cron = ?, filter_json = ?, updated_at = ?
		WHERE id = ?`)
	res, err := s.client.ExecContext(ctx, query,
		rec.Name,
		boolToDBVal(s.client.Dialect(), rec.Enabled),
		rec.RuleType,
		rec.ScheduleCron,
		filterJSON,
		updatedAt,
		strings.TrimSpace(rec.ID),
	)
	if err != nil {
		return nil, fmt.Errorf("update lifecycle policy: %w", err)
	}
	if n, nErr := res.RowsAffected(); nErr == nil && n == 0 {
		return nil, ErrLifecyclePolicyNotFound
	}
	return s.GetPolicy(ctx, rec.ID)
}

// DeletePolicy deletes a lifecycle policy by ID. Existing run history is preserved for auditability.
func (s *LifecycleStore) DeletePolicy(ctx context.Context, id string) error {
	query := s.rebind(`DELETE FROM lifecycle_policies WHERE id = ?`)
	res, err := s.client.ExecContext(ctx, query, strings.TrimSpace(id))
	if err != nil {
		return fmt.Errorf("delete lifecycle policy: %w", err)
	}
	if n, nErr := res.RowsAffected(); nErr == nil && n == 0 {
		return ErrLifecyclePolicyNotFound
	}
	return nil
}

// TouchPolicyLastRun updates last_run_at and last_run_status after a run finishes.
func (s *LifecycleStore) TouchPolicyLastRun(ctx context.Context, id string, finishedAt int64, status string) error {
	query := s.rebind(`UPDATE lifecycle_policies SET last_run_at = ?, last_run_status = ?, updated_at = ? WHERE id = ?`)
	_, err := s.client.ExecContext(ctx, query, finishedAt, status, finishedAt, strings.TrimSpace(id))
	if err != nil {
		return fmt.Errorf("touch lifecycle policy last run: %w", err)
	}
	return nil
}

// CreateRun inserts a new lifecycle_runs record in running state.
func (s *LifecycleStore) CreateRun(ctx context.Context, rec *LifecycleRunRecord) (*LifecycleRunRecord, error) {
	if rec == nil {
		return nil, errors.New("nil lifecycle run")
	}
	id := strings.TrimSpace(rec.ID)
	if id == "" {
		var err error
		id, err = generateLifecycleID("lcr")
		if err != nil {
			return nil, fmt.Errorf("generate lifecycle run id: %w", err)
		}
	}
	startedAt := rec.StartedAt
	if startedAt <= 0 {
		startedAt = time.Now().UnixMilli()
	}
	status := strings.TrimSpace(rec.Status)
	if status == "" {
		status = LifecycleRunStatusRunning
	}
	summaryJSON := strings.TrimSpace(rec.SummaryJSON)
	if summaryJSON == "" {
		summaryJSON = "{}"
	}
	query := s.rebind(`INSERT INTO lifecycle_runs (
		id, policy_id, policy_name, rule_type, dry_run, status,
		matched_count, affected_count, reclaimed_bytes, summary_json,
		triggered_by, started_at, finished_at
	) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`)
	if _, err := s.client.ExecContext(ctx, query,
		id,
		rec.PolicyID,
		rec.PolicyName,
		rec.RuleType,
		boolToDBVal(s.client.Dialect(), rec.DryRun),
		status,
		rec.MatchedCount,
		rec.AffectedCount,
		rec.ReclaimedBytes,
		summaryJSON,
		rec.TriggeredBy,
		startedAt,
		rec.FinishedAt,
	); err != nil {
		return nil, fmt.Errorf("insert lifecycle run: %w", err)
	}
	out := *rec
	out.ID = id
	out.Status = status
	out.SummaryJSON = summaryJSON
	out.StartedAt = startedAt
	return &out, nil
}

// FinishRun updates a run record with its terminal status, counters, and summary JSON.
func (s *LifecycleStore) FinishRun(ctx context.Context, rec *LifecycleRunRecord) (*LifecycleRunRecord, error) {
	if rec == nil || strings.TrimSpace(rec.ID) == "" {
		return nil, ErrLifecycleRunNotFound
	}
	finishedAt := rec.FinishedAt
	if finishedAt <= 0 {
		finishedAt = time.Now().UnixMilli()
	}
	summaryJSON := strings.TrimSpace(rec.SummaryJSON)
	if summaryJSON == "" {
		summaryJSON = "{}"
	}
	query := s.rebind(`UPDATE lifecycle_runs
		SET status = ?, matched_count = ?, affected_count = ?, reclaimed_bytes = ?, summary_json = ?, finished_at = ?
		WHERE id = ?`)
	res, err := s.client.ExecContext(ctx, query,
		rec.Status,
		rec.MatchedCount,
		rec.AffectedCount,
		rec.ReclaimedBytes,
		summaryJSON,
		finishedAt,
		strings.TrimSpace(rec.ID),
	)
	if err != nil {
		return nil, fmt.Errorf("finish lifecycle run: %w", err)
	}
	if n, nErr := res.RowsAffected(); nErr == nil && n == 0 {
		return nil, ErrLifecycleRunNotFound
	}
	out := *rec
	out.SummaryJSON = summaryJSON
	out.FinishedAt = finishedAt
	return &out, nil
}

// ListRuns returns paginated lifecycle runs, optionally filtered by policy_id.
func (s *LifecycleStore) ListRuns(ctx context.Context, policyID string, page, pageSize int) ([]*LifecycleRunRecord, int64, error) {
	if page <= 0 {
		page = 1
	}
	if pageSize <= 0 {
		pageSize = 20
	}
	if pageSize > 100 {
		pageSize = 100
	}
	offset := (page - 1) * pageSize
	trimmedPID := strings.TrimSpace(policyID)

	var (
		total     int64
		countRows *sql.Rows
		err       error
	)
	if trimmedPID != "" {
		countRows, err = s.client.QueryContext(ctx, s.rebind(`SELECT COUNT(*) FROM lifecycle_runs WHERE policy_id = ?`), trimmedPID)
	} else {
		countRows, err = s.client.QueryContext(ctx, `SELECT COUNT(*) FROM lifecycle_runs`)
	}
	if err != nil {
		return nil, 0, fmt.Errorf("count lifecycle runs: %w", err)
	}
	if countRows.Next() {
		if scanErr := countRows.Scan(&total); scanErr != nil {
			_ = countRows.Close()
			return nil, 0, scanErr
		}
	}
	_ = countRows.Close()

	var rows *sql.Rows
	if trimmedPID != "" {
		rows, err = s.client.QueryContext(ctx, s.rebind(`SELECT id, policy_id, policy_name, rule_type, dry_run, status,
			matched_count, affected_count, reclaimed_bytes, summary_json, triggered_by, started_at, finished_at
			FROM lifecycle_runs WHERE policy_id = ? ORDER BY started_at DESC, id DESC LIMIT ? OFFSET ?`),
			trimmedPID, pageSize, offset)
	} else {
		rows, err = s.client.QueryContext(ctx, s.rebind(`SELECT id, policy_id, policy_name, rule_type, dry_run, status,
			matched_count, affected_count, reclaimed_bytes, summary_json, triggered_by, started_at, finished_at
			FROM lifecycle_runs ORDER BY started_at DESC, id DESC LIMIT ? OFFSET ?`),
			pageSize, offset)
	}
	if err != nil {
		return nil, 0, fmt.Errorf("list lifecycle runs: %w", err)
	}
	defer rows.Close()

	var out []*LifecycleRunRecord
	for rows.Next() {
		rec, scanErr := scanLifecycleRun(rows)
		if scanErr != nil {
			return nil, 0, scanErr
		}
		out = append(out, rec)
	}
	if err := rows.Err(); err != nil {
		return nil, 0, err
	}
	if out == nil {
		out = []*LifecycleRunRecord{}
	}
	return out, total, nil
}

// GetStats returns aggregate KPI statistics across policies and runs (live reclaimed bytes only).
func (s *LifecycleStore) GetStats(ctx context.Context) (*LifecycleStats, error) {
	stats := &LifecycleStats{}
	if err := s.scanLifecycleStatsRow(ctx, `SELECT COUNT(*) FROM lifecycle_policies`, &stats.TotalPolicies); err != nil {
		return nil, err
	}
	if err := s.scanLifecycleStatsRow(ctx, s.rebind(`SELECT COUNT(*) FROM lifecycle_policies WHERE enabled = ?`), &stats.EnabledPolicies, boolToDBVal(s.client.Dialect(), true)); err != nil {
		return nil, err
	}
	if err := s.scanLifecycleStatsRow(ctx, `SELECT COUNT(*) FROM lifecycle_runs`, &stats.TotalRuns); err != nil {
		return nil, err
	}
	if err := s.scanLifecycleStatsRow(ctx, s.rebind(`SELECT COALESCE(SUM(reclaimed_bytes), 0) FROM lifecycle_runs WHERE dry_run = ? AND status = ?`), &stats.ReclaimedBytes, boolToDBVal(s.client.Dialect(), false), LifecycleRunStatusCompleted); err != nil {
		return nil, err
	}
	if err := s.scanLifecycleStatsRow(ctx, `SELECT COALESCE(MAX(finished_at), 0) FROM lifecycle_runs`, &stats.LastRunAt); err != nil {
		return nil, err
	}
	return stats, nil
}

func (s *LifecycleStore) scanLifecycleStatsRow(ctx context.Context, query string, dest *int64, args ...any) error {
	rows, err := s.client.QueryContext(ctx, query, args...)
	if err != nil {
		return fmt.Errorf("query lifecycle stats: %w", err)
	}
	defer rows.Close()
	if rows.Next() {
		if err := rows.Scan(dest); err != nil {
			return err
		}
	}
	return rows.Err()
}

func scanLifecycleBool(raw any) bool {
	switch v := raw.(type) {
	case bool:
		return v
	case int64:
		return v != 0
	case int:
		return v != 0
	case []byte:
		s := strings.TrimSpace(string(v))
		return s == "1" || strings.EqualFold(s, "true") || strings.EqualFold(s, "t")
	case string:
		s := strings.TrimSpace(v)
		return s == "1" || strings.EqualFold(s, "true") || strings.EqualFold(s, "t")
	default:
		return false
	}
}

func scanLifecyclePolicy(rows *sql.Rows) (*LifecyclePolicyRecord, error) {
	var (
		rec        LifecyclePolicyRecord
		enabledRaw any
	)
	if err := rows.Scan(
		&rec.ID,
		&rec.Name,
		&enabledRaw,
		&rec.RuleType,
		&rec.ScheduleCron,
		&rec.FilterJSON,
		&rec.LastRunAt,
		&rec.LastRunStatus,
		&rec.CreatedAt,
		&rec.UpdatedAt,
	); err != nil {
		return nil, err
	}
	rec.Enabled = scanLifecycleBool(enabledRaw)
	return &rec, nil
}

func scanLifecycleRun(rows *sql.Rows) (*LifecycleRunRecord, error) {
	var (
		rec       LifecycleRunRecord
		dryRunRaw any
	)
	if err := rows.Scan(
		&rec.ID,
		&rec.PolicyID,
		&rec.PolicyName,
		&rec.RuleType,
		&dryRunRaw,
		&rec.Status,
		&rec.MatchedCount,
		&rec.AffectedCount,
		&rec.ReclaimedBytes,
		&rec.SummaryJSON,
		&rec.TriggeredBy,
		&rec.StartedAt,
		&rec.FinishedAt,
	); err != nil {
		return nil, err
	}
	rec.DryRun = scanLifecycleBool(dryRunRaw)
	return &rec, nil
}
