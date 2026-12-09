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
	// FilingRuleCachePrefix is the HotKV/L2 cache prefix for folder filing rules.
	FilingRuleCachePrefix = "filing_rules_"
)

var (
	// ErrFilingRuleNotFound indicates a filing rule does not exist or is not owned by the actor.
	ErrFilingRuleNotFound = errors.New("filing rule not found")
)

// FilingRuleRecord stores an opt-in per-folder auto-filing rule for newly uploaded files.
type FilingRuleRecord struct {
	ID             string `json:"id"`
	UserID         int    `json:"-"`
	FolderID       int    `json:"-"`
	FolderURI      string `json:"folder_uri"`
	Name           string `json:"name"`
	Enabled        bool   `json:"enabled"`
	Priority       int    `json:"priority"`
	ExtensionsJSON string `json:"-"`
	NamePattern    string `json:"name_pattern"`
	TargetTemplate string `json:"target_template"`
	CreatedAt      int64  `json:"created_at"`
	UpdatedAt      int64  `json:"updated_at"`
}

// FilingRuleStore provides dialect-safe persistence for folder auto-filing rules.
type FilingRuleStore struct {
	client *ent.Client
}

// NewFilingRuleStore constructs a FilingRuleStore backed by the shared ent.Client connection pool.
func NewFilingRuleStore(client *ent.Client) *FilingRuleStore {
	return &FilingRuleStore{client: client}
}

// EnsureFilingRulesSchemaExtensions idempotently provisions the folder_filing_rules table
// and indexes across SQLite, MySQL/MariaDB, and PostgreSQL.
func EnsureFilingRulesSchemaExtensions(ctx context.Context, _ logging.Logger, client *ent.Client) error {
	if client == nil {
		return errors.New("nil database client")
	}

	var stmts []string
	switch client.Dialect() {
	case dialect.MySQL:
		stmts = []string{
			`CREATE TABLE IF NOT EXISTS folder_filing_rules (
				id VARCHAR(64) NOT NULL,
				user_id BIGINT NOT NULL,
				folder_id BIGINT NOT NULL,
				folder_uri VARCHAR(1024) NOT NULL DEFAULT '',
				name VARCHAR(128) NOT NULL,
				enabled INT NOT NULL DEFAULT 1,
				priority INT NOT NULL DEFAULT 100,
				extensions_json TEXT NOT NULL,
				name_pattern VARCHAR(255) NOT NULL DEFAULT '',
				target_template VARCHAR(512) NOT NULL,
				created_at BIGINT NOT NULL,
				updated_at BIGINT NOT NULL,
				PRIMARY KEY (id),
				INDEX idx_folder_filing_rules_user_folder (user_id, folder_id, enabled, priority),
				INDEX idx_folder_filing_rules_user_updated (user_id, updated_at)
			) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_unicode_ci`,
		}
	case dialect.Postgres:
		stmts = []string{
			`CREATE TABLE IF NOT EXISTS folder_filing_rules (
				id VARCHAR(64) PRIMARY KEY,
				user_id BIGINT NOT NULL,
				folder_id BIGINT NOT NULL,
				folder_uri VARCHAR(1024) NOT NULL DEFAULT '',
				name VARCHAR(128) NOT NULL,
				enabled INTEGER NOT NULL DEFAULT 1,
				priority INTEGER NOT NULL DEFAULT 100,
				extensions_json TEXT NOT NULL,
				name_pattern VARCHAR(255) NOT NULL DEFAULT '',
				target_template VARCHAR(512) NOT NULL,
				created_at BIGINT NOT NULL,
				updated_at BIGINT NOT NULL
			)`,
			`CREATE INDEX IF NOT EXISTS idx_folder_filing_rules_user_folder ON folder_filing_rules (user_id, folder_id, enabled, priority)`,
			`CREATE INDEX IF NOT EXISTS idx_folder_filing_rules_user_updated ON folder_filing_rules (user_id, updated_at DESC)`,
		}
	default:
		// SQLite
		stmts = []string{
			`CREATE TABLE IF NOT EXISTS folder_filing_rules (
				id TEXT PRIMARY KEY,
				user_id INTEGER NOT NULL,
				folder_id INTEGER NOT NULL,
				folder_uri TEXT NOT NULL DEFAULT '',
				name TEXT NOT NULL,
				enabled INTEGER NOT NULL DEFAULT 1,
				priority INTEGER NOT NULL DEFAULT 100,
				extensions_json TEXT NOT NULL,
				name_pattern TEXT NOT NULL DEFAULT '',
				target_template TEXT NOT NULL,
				created_at INTEGER NOT NULL,
				updated_at INTEGER NOT NULL
			)`,
			`CREATE INDEX IF NOT EXISTS idx_folder_filing_rules_user_folder ON folder_filing_rules (user_id, folder_id, enabled, priority)`,
			`CREATE INDEX IF NOT EXISTS idx_folder_filing_rules_user_updated ON folder_filing_rules (user_id, updated_at DESC)`,
		}
	}

	for _, stmt := range stmts {
		if _, err := client.ExecContext(ctx, stmt); err != nil {
			return fmt.Errorf("apply filing rules schema statement: %w", err)
		}
	}
	return nil
}

func (s *FilingRuleStore) bindQuery(query string) string {
	if s.client.Dialect() != dialect.Postgres {
		return query
	}
	var out strings.Builder
	out.Grow(len(query) + 16)
	idx := 1
	for i := 0; i < len(query); i++ {
		if query[i] == '?' {
			fmt.Fprintf(&out, "$%d", idx)
			idx++
		} else {
			out.WriteByte(query[i])
		}
	}
	return out.String()
}

// CreateRule inserts a new folder auto-filing rule for userID.
func (s *FilingRuleStore) CreateRule(ctx context.Context, rec *FilingRuleRecord) (*FilingRuleRecord, error) {
	now := time.Now().UnixMilli()
	if rec.ID == "" {
		id, err := newFilingRuleID()
		if err != nil {
			return nil, err
		}
		rec.ID = id
	}
	if rec.CreatedAt <= 0 {
		rec.CreatedAt = now
	}
	if rec.UpdatedAt <= 0 {
		rec.UpdatedAt = now
	}
	if rec.ExtensionsJSON == "" {
		rec.ExtensionsJSON = "[]"
	}
	enabledVal := 0
	if rec.Enabled {
		enabledVal = 1
	}

	q := s.bindQuery(`INSERT INTO folder_filing_rules
		(id, user_id, folder_id, folder_uri, name, enabled, priority, extensions_json, name_pattern, target_template, created_at, updated_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`)
	if _, err := s.client.ExecContext(ctx, q,
		rec.ID, rec.UserID, rec.FolderID, rec.FolderURI, rec.Name,
		enabledVal, rec.Priority, rec.ExtensionsJSON, rec.NamePattern, rec.TargetTemplate,
		rec.CreatedAt, rec.UpdatedAt,
	); err != nil {
		return nil, err
	}
	return rec, nil
}

// GetRule returns a single filing rule owned by userID.
func (s *FilingRuleStore) GetRule(ctx context.Context, userID int, id string) (*FilingRuleRecord, error) {
	q := s.bindQuery(`SELECT id, user_id, folder_id, folder_uri, name, enabled, priority, extensions_json, name_pattern, target_template, created_at, updated_at
		FROM folder_filing_rules WHERE id = ? AND user_id = ?`)
	rows, err := s.client.QueryContext(ctx, q, id, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	if !rows.Next() {
		if err := rows.Err(); err != nil {
			return nil, err
		}
		return nil, ErrFilingRuleNotFound
	}
	rec, err := scanFilingRuleRow(rows)
	if err != nil {
		return nil, err
	}
	return rec, rows.Err()
}

// ListRules returns all filing rules owned by userID, optionally scoped to folderID (> 0).
func (s *FilingRuleStore) ListRules(ctx context.Context, userID int, folderID int) ([]*FilingRuleRecord, error) {
	var (
		q    string
		args []any
	)
	if folderID > 0 {
		q = s.bindQuery(`SELECT id, user_id, folder_id, folder_uri, name, enabled, priority, extensions_json, name_pattern, target_template, created_at, updated_at
			FROM folder_filing_rules WHERE user_id = ? AND folder_id = ? ORDER BY priority ASC, created_at ASC`)
		args = []any{userID, folderID}
	} else {
		q = s.bindQuery(`SELECT id, user_id, folder_id, folder_uri, name, enabled, priority, extensions_json, name_pattern, target_template, created_at, updated_at
			FROM folder_filing_rules WHERE user_id = ? ORDER BY folder_id ASC, priority ASC, created_at ASC`)
		args = []any{userID}
	}
	return s.queryRules(ctx, q, args...)
}

// ListEnabledRulesForFolder returns enabled filing rules for userID and folderID sorted by priority.
func (s *FilingRuleStore) ListEnabledRulesForFolder(ctx context.Context, userID int, folderID int) ([]*FilingRuleRecord, error) {
	q := s.bindQuery(`SELECT id, user_id, folder_id, folder_uri, name, enabled, priority, extensions_json, name_pattern, target_template, created_at, updated_at
		FROM folder_filing_rules WHERE user_id = ? AND folder_id = ? AND enabled = 1 ORDER BY priority ASC, created_at ASC`)
	return s.queryRules(ctx, q, userID, folderID)
}

// HasAnyEnabledRulesForUser checks cheaply whether userID has at least one enabled filing rule.
func (s *FilingRuleStore) HasAnyEnabledRulesForUser(ctx context.Context, userID int) (bool, error) {
	q := s.bindQuery(`SELECT 1 FROM folder_filing_rules WHERE user_id = ? AND enabled = 1 LIMIT 1`)
	rows, err := s.client.QueryContext(ctx, q, userID)
	if err != nil {
		return false, err
	}
	defer rows.Close()
	has := rows.Next()
	return has, rows.Err()
}

// UpdateRule persists changes to a rule owned by userID.
func (s *FilingRuleStore) UpdateRule(ctx context.Context, rec *FilingRuleRecord) (*FilingRuleRecord, error) {
	rec.UpdatedAt = time.Now().UnixMilli()
	enabledVal := 0
	if rec.Enabled {
		enabledVal = 1
	}
	if rec.ExtensionsJSON == "" {
		rec.ExtensionsJSON = "[]"
	}
	q := s.bindQuery(`UPDATE folder_filing_rules
		SET name = ?, enabled = ?, priority = ?, extensions_json = ?, name_pattern = ?, target_template = ?, folder_uri = ?, updated_at = ?
		WHERE id = ? AND user_id = ?`)
	res, err := s.client.ExecContext(ctx, q,
		rec.Name, enabledVal, rec.Priority, rec.ExtensionsJSON, rec.NamePattern, rec.TargetTemplate, rec.FolderURI, rec.UpdatedAt,
		rec.ID, rec.UserID,
	)
	if err != nil {
		return nil, err
	}
	if affected, aErr := res.RowsAffected(); aErr == nil && affected == 0 {
		return nil, ErrFilingRuleNotFound
	}
	return rec, nil
}

// DeleteRule removes a filing rule owned by userID.
func (s *FilingRuleStore) DeleteRule(ctx context.Context, userID int, id string) error {
	q := s.bindQuery(`DELETE FROM folder_filing_rules WHERE id = ? AND user_id = ?`)
	res, err := s.client.ExecContext(ctx, q, id, userID)
	if err != nil {
		return err
	}
	affected, err := res.RowsAffected()
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	if affected == 0 {
		return ErrFilingRuleNotFound
	}
	return nil
}

func (s *FilingRuleStore) queryRules(ctx context.Context, q string, args ...any) ([]*FilingRuleRecord, error) {
	rows, err := s.client.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]*FilingRuleRecord, 0)
	for rows.Next() {
		rec, err := scanFilingRuleRow(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, rec)
	}
	return out, rows.Err()
}

func scanFilingRuleRow(rows *sql.Rows) (*FilingRuleRecord, error) {
	var (
		rec        FilingRuleRecord
		enabledInt int
	)
	if err := rows.Scan(
		&rec.ID, &rec.UserID, &rec.FolderID, &rec.FolderURI, &rec.Name,
		&enabledInt, &rec.Priority, &rec.ExtensionsJSON, &rec.NamePattern, &rec.TargetTemplate,
		&rec.CreatedAt, &rec.UpdatedAt,
	); err != nil {
		return nil, err
	}
	rec.Enabled = enabledInt != 0
	return &rec, nil
}

func newFilingRuleID() (string, error) {
	var b [12]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", err
	}
	return "rule_" + hex.EncodeToString(b[:]), nil
}
