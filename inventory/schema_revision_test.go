package inventory

import (
	"bytes"
	"context"
	stdsql "database/sql"
	stdsqldriver "database/sql/driver"
	"io"
	"path/filepath"
	"strings"
	"testing"

	"entgo.io/ent/dialect"
	"entgo.io/ent/dialect/sql"
	"github.com/wzf2000/pagenest-drive/ent"
	entmigrate "github.com/wzf2000/pagenest-drive/ent/migrate"
	"github.com/wzf2000/pagenest-drive/pkg/cache"
	"github.com/wzf2000/pagenest-drive/pkg/conf"
	"github.com/wzf2000/pagenest-drive/pkg/logging"
	"github.com/stretchr/testify/require"
)

type mysqlRecordConnector struct {
	buf *bytes.Buffer
}

func (c *mysqlRecordConnector) Connect(context.Context) (stdsqldriver.Conn, error) {
	return &mysqlRecordConn{buf: c.buf}, nil
}

func (c *mysqlRecordConnector) Driver() stdsqldriver.Driver { return nil }

type mysqlRecordConn struct {
	buf *bytes.Buffer
}

func (c *mysqlRecordConn) Prepare(string) (stdsqldriver.Stmt, error) { return nil, nil }
func (c *mysqlRecordConn) Close() error                              { return nil }
func (c *mysqlRecordConn) Begin() (stdsqldriver.Tx, error)           { return &mysqlRecordTx{}, nil }
func (c *mysqlRecordConn) BeginTx(context.Context, stdsqldriver.TxOptions) (stdsqldriver.Tx, error) {
	return &mysqlRecordTx{}, nil
}

func (c *mysqlRecordConn) ExecContext(_ context.Context, query string, _ []stdsqldriver.NamedValue) (stdsqldriver.Result, error) {
	c.buf.WriteString(query)
	c.buf.WriteString(";\n")
	return stdsqldriver.RowsAffected(0), nil
}

func (c *mysqlRecordConn) QueryContext(_ context.Context, query string, _ []stdsqldriver.NamedValue) (stdsqldriver.Rows, error) {
	qLower := strings.ToLower(query)
	switch {
	case strings.Contains(qLower, "show variables"):
		return &mysqlRecordRows{
			cols: []string{"Variable_name", "Value"},
			data: [][]stdsqldriver.Value{{"version", "8.0.36"}},
		}, nil
	case strings.Contains(qLower, "@@version"):
		return &mysqlRecordRows{
			cols: []string{"@@version", "@@collation_server", "@@character_set_server", "@@lower_case_table_names"},
			data: [][]stdsqldriver.Value{{"10.11.6-MariaDB", "utf8mb4_unicode_ci", "utf8mb4", int64(0)}},
		}, nil
	case strings.Contains(qLower, "select database()"):
		return &mysqlRecordRows{
			cols: []string{"DATABASE()"},
			data: [][]stdsqldriver.Value{{"cloudreve_test"}},
		}, nil
	case strings.Contains(qLower, "schemata"):
		return &mysqlRecordRows{
			cols: []string{"SCHEMA_NAME", "DEFAULT_CHARACTER_SET_NAME", "DEFAULT_COLLATION_NAME"},
			data: [][]stdsqldriver.Value{{"cloudreve_test", "utf8mb4", "utf8mb4_unicode_ci"}},
		}, nil
	default:
		return &mysqlRecordRows{}, nil
	}
}

type mysqlRecordTx struct{}

func (t *mysqlRecordTx) Commit() error   { return nil }
func (t *mysqlRecordTx) Rollback() error { return nil }

type mysqlRecordRows struct {
	cols []string
	data [][]stdsqldriver.Value
	idx  int
}

func (r *mysqlRecordRows) Columns() []string { return r.cols }
func (r *mysqlRecordRows) Close() error      { return nil }
func (r *mysqlRecordRows) Next(dest []stdsqldriver.Value) error {
	if r.idx >= len(r.data) {
		return io.EOF
	}
	copy(dest, r.data[r.idx])
	r.idx++
	return nil
}

func collectSQLiteSchemaStatements(t *testing.T, ctx context.Context) []string {
	t.Helper()
	logger := logging.NewConsoleLogger(logging.LevelError)
	cfg := extSQLiteConfig{database: conf.Database{Type: conf.SQLiteDB, DBFile: ":memory:"}}
	client, err := NewRawEntClient(logger, cfg)
	require.NoError(t, err)
	defer client.Close()

	require.NoError(t, client.Schema.Create(ctx))

	rows, err := client.QueryContext(ctx, `SELECT sql FROM sqlite_master WHERE type IN ('table', 'index') AND sql IS NOT NULL AND name NOT LIKE 'sqlite_%' ORDER BY CASE WHEN type = 'table' THEN 0 ELSE 1 END, rowid`)
	require.NoError(t, err)
	defer rows.Close()

	var stmts []string
	for rows.Next() {
		var s string
		require.NoError(t, rows.Scan(&s))
		stmts = append(stmts, s)
	}
	require.NoError(t, rows.Err())
	return stmts
}

func TestMySQLAndSQLiteSchemaDDL(t *testing.T) {
	ctx := context.Background()

	var mysqlBuf bytes.Buffer
	mysqlDB := stdsql.OpenDB(&mysqlRecordConnector{buf: &mysqlBuf})
	defer mysqlDB.Close()
	mysqlDrv := sql.OpenDB(dialect.MySQL, mysqlDB)
	require.NoError(t, entmigrate.NewSchema(mysqlDrv).Create(ctx))
	mysqlDDL := mysqlBuf.String()

	expectedMySQLFragments := []string{
		"`content_sha256` varchar(64) NULL",
		"INDEX `entity_storage_policy_entities_size_content_sha256` (`storage_policy_entities`, `size`, `content_sha256`)",
		"INDEX `entity_storage_policy_entities_reference_count` (`storage_policy_entities`, `reference_count`)",
		"INDEX `entity_upload_session_id` (`upload_session_id`)",
		"INDEX `entity_created_by` (`created_by`)",
		"INDEX `file_owner_id_type_updated_at` (`owner_id`, `type`, `updated_at`)",
		"INDEX `file_owner_id_primary_entity` (`owner_id`, `primary_entity`)",
		"INDEX `metadata_name_value` (`name`, `value` (128))",
		"INDEX `share_user_shares_created_at` (`user_shares`, `created_at`)",
		"INDEX `share_expires` (`expires`)",
		"CREATE TABLE `file_requests`",
		"UNIQUE INDEX `token` (`token`)",
		"INDEX `filerequest_user_id_created_at` (`user_id`, `created_at`)",
		"INDEX `filerequest_file_id` (`file_id`)",
		"INDEX `filerequest_status_expires_at` (`status`, `expires_at`)",
		"CREATE TABLE `file_request_submissions`",
		"INDEX `filerequestsubmission_file_request_id_created_at` (`file_request_id`, `created_at`)",
		"CREATE TABLE `webhooks`",
		"INDEX `webhook_enabled` (`enabled`)",
		"CREATE TABLE `webhook_deliveries`",
		"INDEX `webhookdelivery_webhook_id_created_at` (`webhook_id`, `created_at`)",
		"INDEX `webhookdelivery_delivery_id` (`delivery_id`)",
		"INDEX `webhookdelivery_event_status` (`event`, `status`)",
		"CREATE TABLE `smart_views`",
		"INDEX `smartview_user_id_pinned_sort_order` (`user_id`, `pinned`, `sort_order`)",
		"INDEX `smartview_user_id_created_at` (`user_id`, `created_at`)",
		"CREATE TABLE `file_search_indexes`",
		"`content_text` longtext NULL",
		"UNIQUE INDEX `file_id` (`file_id`)",
		"INDEX `filesearchindex_owner_id_indexed_at` (`owner_id`, `indexed_at`)",
		"CREATE TABLE `shared_spaces`",
		"`description` longtext NULL",
		"UNIQUE INDEX `slug` (`slug`)",
		"UNIQUE INDEX `root_file_id` (`root_file_id`)",
		"INDEX `sharedspace_creator_id_created_at` (`creator_id`, `created_at`)",
		"INDEX `sharedspace_archived_updated_at` (`archived`, `updated_at`)",
		"CREATE TABLE `shared_space_members`",
		"UNIQUE INDEX `sharedspacemember_space_id_user_id` (`space_id`, `user_id`)",
		"INDEX `sharedspacemember_user_id_role` (`user_id`, `role`)",
		"INDEX `sharedspacemember_space_id_role` (`space_id`, `role`)",
		"CREATE TABLE `share_access_logs`",
		"INDEX `shareaccesslog_share_id_created_at` (`share_id`, `created_at`)",
		"INDEX `shareaccesslog_share_id_event_type` (`share_id`, `event_type`)",
		"CREATE TABLE `oidc_providers`",
		"UNIQUE INDEX `slug` (`slug`)",
		"INDEX `oidcprovider_enabled_sort_order` (`enabled`, `sort_order`)",
		"CREATE TABLE `oidc_identities`",
		"UNIQUE INDEX `oidcidentity_provider_id_subject` (`provider_id`, `subject`)",
		"INDEX `oidcidentity_user_id` (`user_id`)",
		"CREATE TABLE `audit_logs`",
		"INDEX `auditlog_created_at` (`created_at`)",
		"INDEX `auditlog_actor_user_id_created_at` (`actor_user_id`, `created_at`)",
		"INDEX `auditlog_category_action_created_at` (`category`, `action`, `created_at`)",
		"INDEX `auditlog_outcome_created_at` (`outcome`, `created_at`)",
		"CREATE TABLE `storage_scrub_runs`",
		"INDEX `storagescrubrun_created_at` (`created_at`)",
		"INDEX `storagescrubrun_policy_id_created_at` (`policy_id`, `created_at`)",
		"CREATE TABLE `personal_access_tokens`",
		"`path_prefix` varchar(512) NOT NULL DEFAULT '/'",
		"UNIQUE INDEX `token_hash` (`token_hash`)",
		"INDEX `personalaccesstoken_user_id_created_at` (`user_id`, `created_at`)",
		"INDEX `personalaccesstoken_token_prefix` (`token_prefix`)",
	}
	for _, frag := range expectedMySQLFragments {
		require.Contains(t, mysqlDDL, frag, "missing expected MySQL DDL fragment: %s", frag)
	}

	sqliteStmts := collectSQLiteSchemaStatements(t, ctx)
	sqliteDDL := strings.Join(sqliteStmts, "\n")

	expectedSQLiteFragments := []string{
		"`content_sha256` text NULL",
		"CREATE INDEX `entity_storage_policy_entities_size_content_sha256` ON `entities` (`storage_policy_entities`, `size`, `content_sha256`)",
		"CREATE INDEX `entity_storage_policy_entities_reference_count` ON `entities` (`storage_policy_entities`, `reference_count`)",
		"CREATE INDEX `entity_upload_session_id` ON `entities` (`upload_session_id`)",
		"CREATE INDEX `entity_created_by` ON `entities` (`created_by`)",
		"CREATE INDEX `file_owner_id_type_updated_at` ON `files` (`owner_id`, `type`, `updated_at`)",
		"CREATE INDEX `file_owner_id_primary_entity` ON `files` (`owner_id`, `primary_entity`)",
		"CREATE INDEX `metadata_name_value` ON `metadata` (`name`, `value`)",
		"CREATE INDEX `share_user_shares_created_at` ON `shares` (`user_shares`, `created_at`)",
		"CREATE INDEX `share_expires` ON `shares` (`expires`)",
		"CREATE TABLE `file_requests`",
		"CREATE UNIQUE INDEX `file_requests_token_key` ON `file_requests` (`token`)",
		"CREATE INDEX `filerequest_user_id_created_at` ON `file_requests` (`user_id`, `created_at`)",
		"CREATE INDEX `filerequest_file_id` ON `file_requests` (`file_id`)",
		"CREATE INDEX `filerequest_status_expires_at` ON `file_requests` (`status`, `expires_at`)",
		"CREATE TABLE `file_request_submissions`",
		"CREATE INDEX `filerequestsubmission_file_request_id_created_at` ON `file_request_submissions` (`file_request_id`, `created_at`)",
		"CREATE TABLE `webhooks`",
		"CREATE INDEX `webhook_enabled` ON `webhooks` (`enabled`)",
		"CREATE TABLE `webhook_deliveries`",
		"CREATE INDEX `webhookdelivery_webhook_id_created_at` ON `webhook_deliveries` (`webhook_id`, `created_at`)",
		"CREATE INDEX `webhookdelivery_delivery_id` ON `webhook_deliveries` (`delivery_id`)",
		"CREATE INDEX `webhookdelivery_event_status` ON `webhook_deliveries` (`event`, `status`)",
		"CREATE TABLE `smart_views`",
		"CREATE INDEX `smartview_user_id_pinned_sort_order` ON `smart_views` (`user_id`, `pinned`, `sort_order`)",
		"CREATE INDEX `smartview_user_id_created_at` ON `smart_views` (`user_id`, `created_at`)",
		"CREATE TABLE `file_search_indexes`",
		"CREATE UNIQUE INDEX `file_search_indexes_file_id_key` ON `file_search_indexes` (`file_id`)",
		"CREATE INDEX `filesearchindex_owner_id_indexed_at` ON `file_search_indexes` (`owner_id`, `indexed_at`)",
		"CREATE TABLE `shared_spaces`",
		"CREATE UNIQUE INDEX `shared_spaces_slug_key` ON `shared_spaces` (`slug`)",
		"CREATE UNIQUE INDEX `shared_spaces_root_file_id_key` ON `shared_spaces` (`root_file_id`)",
		"CREATE INDEX `sharedspace_creator_id_created_at` ON `shared_spaces` (`creator_id`, `created_at`)",
		"CREATE INDEX `sharedspace_archived_updated_at` ON `shared_spaces` (`archived`, `updated_at`)",
		"CREATE TABLE `shared_space_members`",
		"CREATE UNIQUE INDEX `sharedspacemember_space_id_user_id` ON `shared_space_members` (`space_id`, `user_id`)",
		"CREATE INDEX `sharedspacemember_user_id_role` ON `shared_space_members` (`user_id`, `role`)",
		"CREATE INDEX `sharedspacemember_space_id_role` ON `shared_space_members` (`space_id`, `role`)",
		"CREATE TABLE `share_access_logs`",
		"CREATE INDEX `shareaccesslog_share_id_created_at` ON `share_access_logs` (`share_id`, `created_at`)",
		"CREATE INDEX `shareaccesslog_share_id_event_type` ON `share_access_logs` (`share_id`, `event_type`)",
		"CREATE TABLE `oidc_providers`",
		"CREATE UNIQUE INDEX `oidc_providers_slug_key` ON `oidc_providers` (`slug`)",
		"CREATE INDEX `oidcprovider_enabled_sort_order` ON `oidc_providers` (`enabled`, `sort_order`)",
		"CREATE TABLE `oidc_identities`",
		"CREATE UNIQUE INDEX `oidcidentity_provider_id_subject` ON `oidc_identities` (`provider_id`, `subject`)",
		"CREATE INDEX `oidcidentity_user_id` ON `oidc_identities` (`user_id`)",
		"CREATE TABLE `audit_logs`",
		"CREATE INDEX `auditlog_created_at` ON `audit_logs` (`created_at`)",
		"CREATE INDEX `auditlog_actor_user_id_created_at` ON `audit_logs` (`actor_user_id`, `created_at`)",
		"CREATE INDEX `auditlog_category_action_created_at` ON `audit_logs` (`category`, `action`, `created_at`)",
		"CREATE INDEX `auditlog_outcome_created_at` ON `audit_logs` (`outcome`, `created_at`)",
		"CREATE TABLE `storage_scrub_runs`",
		"CREATE INDEX `storagescrubrun_created_at` ON `storage_scrub_runs` (`created_at`)",
		"CREATE INDEX `storagescrubrun_policy_id_created_at` ON `storage_scrub_runs` (`policy_id`, `created_at`)",
		"CREATE TABLE `personal_access_tokens`",
		"CREATE UNIQUE INDEX `personal_access_tokens_token_hash_key` ON `personal_access_tokens` (`token_hash`)",
		"CREATE INDEX `personalaccesstoken_user_id_created_at` ON `personal_access_tokens` (`user_id`, `created_at`)",
		"CREATE INDEX `personalaccesstoken_token_prefix` ON `personal_access_tokens` (`token_prefix`)",
	}
	for _, frag := range expectedSQLiteFragments {
		require.Contains(t, sqliteDDL, frag, "missing expected SQLite DDL fragment: %s", frag)
	}
	require.NotContains(t, sqliteDDL, "(128)")
}

func TestLegacyDatabaseAdditiveMigrationAndExplainQueryPlan(t *testing.T) {
	ctx := context.Background()
	dbPath := filepath.Join(t.TempDir(), "legacy.db")

	newIndexNames := []string{
		"entity_storage_policy_entities_size_content_sha256",
		"entity_storage_policy_entities_reference_count",
		"entity_upload_session_id",
		"entity_created_by",
		"file_owner_id_type_updated_at",
		"file_owner_id_primary_entity",
		"metadata_name_value",
		"share_user_shares_created_at",
		"share_expires",
	}

	m3aTables := []string{
		"file_requests",
		"file_request_submissions",
		"webhooks",
		"webhook_deliveries",
		"smart_views",
		"file_search_indexes",
		"shared_spaces",
		"shared_space_members",
		"share_access_logs",
		"oidc_providers",
		"oidc_identities",
		"audit_logs",
		"storage_scrub_runs",
		"personal_access_tokens",
	}
	m3aIndexes := []string{
		"file_requests_token_key",
		"filerequest_user_id_created_at",
		"filerequest_file_id",
		"filerequest_status_expires_at",
		"filerequestsubmission_file_request_id_created_at",
		"webhook_enabled",
		"webhookdelivery_webhook_id_created_at",
		"webhookdelivery_delivery_id",
		"webhookdelivery_event_status",
		"smartview_user_id_pinned_sort_order",
		"smartview_user_id_created_at",
		"file_search_indexes_file_id_key",
		"filesearchindex_owner_id_indexed_at",
		"shared_spaces_slug_key",
		"shared_spaces_root_file_id_key",
		"sharedspace_creator_id_created_at",
		"sharedspace_archived_updated_at",
		"sharedspacemember_space_id_user_id",
		"sharedspacemember_user_id_role",
		"sharedspacemember_space_id_role",
		"shareaccesslog_share_id_created_at",
		"shareaccesslog_share_id_event_type",
		"oidc_providers_slug_key",
		"oidcprovider_enabled_sort_order",
		"oidcidentity_provider_id_subject",
		"oidcidentity_user_id",
		"auditlog_created_at",
		"auditlog_actor_user_id_created_at",
		"auditlog_category_action_created_at",
		"auditlog_outcome_created_at",
		"storagescrubrun_created_at",
		"storagescrubrun_policy_id_created_at",
		"personal_access_tokens_token_hash_key",
		"personalaccesstoken_user_id_created_at",
		"personalaccesstoken_token_prefix",
	}

	rawStmts := collectSQLiteSchemaStatements(t, ctx)
	legacyStmts := make([]string, 0, len(rawStmts))
	for _, stmt := range rawStmts {
		trimmed := strings.TrimSpace(stmt)
		trimmed = strings.ReplaceAll(trimmed, "`content_sha256` text NULL, ", "")
		skip := false
		for _, tblName := range m3aTables {
			if strings.Contains(trimmed, "`"+tblName+"`") {
				skip = true
				break
			}
		}
		if !skip {
			for _, idxName := range append(append([]string{}, newIndexNames...), m3aIndexes...) {
				if strings.Contains(trimmed, "`"+idxName+"`") {
					skip = true
					break
				}
			}
		}
		if !skip {
			legacyStmts = append(legacyStmts, trimmed)
		}
	}

	legacyConn, err := stdsql.Open("sqlite3", dbPath)
	require.NoError(t, err)
	for _, stmt := range legacyStmts {
		_, err := legacyConn.ExecContext(ctx, stmt)
		require.NoError(t, err, "failed legacy DDL: %s", stmt)
	}

	seedStmts := []string{
		`INSERT INTO settings (created_at, updated_at, name, value) VALUES ('2026-01-01', '2026-01-01', 'db_version_4.3.0', 'installed')`,
		`INSERT INTO settings (created_at, updated_at, name, value) VALUES ('2026-01-01', '2026-01-01', 'hash_id_salt', 'example-salt')`,
		`INSERT INTO settings (created_at, updated_at, name, value) VALUES ('2026-01-01', '2026-01-01', 'secret_key', 'example-secret')`,
		`INSERT INTO settings (created_at, updated_at, name, value) VALUES ('2026-01-01', '2026-01-01', 'siteID', 'example-site-id')`,
		`INSERT INTO settings (created_at, updated_at, name, value) VALUES ('2026-01-01', '2026-01-01', 'custom_preserve', 'keep-this-value')`,
		`INSERT INTO storage_policies (created_at, updated_at, name, type) VALUES ('2026-01-01', '2026-01-01', 'Local', 'local')`,
		`INSERT INTO groups (created_at, updated_at, name, permissions, storage_policy_id) VALUES ('2026-01-01', '2026-01-01', 'Default', X'00', 1)`,
		`INSERT INTO users (created_at, updated_at, email, nick, password, status, storage, group_users) VALUES ('2026-01-01', '2026-01-01', 'user@example.com', 'tester', 'hash', 0, 100, 1)`,
		`INSERT INTO entities (created_at, updated_at, type, source, size, reference_count, storage_policy_entities, created_by) VALUES ('2026-01-01', '2026-01-01', 1, 'uploads/1/a.bin', 42, 1, 1, 1)`,
		`INSERT INTO files (created_at, updated_at, type, name, owner_id, size, primary_entity, is_symbolic) VALUES ('2026-01-01', '2026-01-01', 0, 'a.bin', 1, 42, 1, 0)`,
		`INSERT INTO metadata (created_at, updated_at, name, value, file_id, is_public) VALUES ('2026-01-01', '2026-01-01', 'tag', 'legacy', 1, 1)`,
		`INSERT INTO shares (created_at, updated_at, views, downloads, file_shares, user_shares) VALUES ('2026-01-01', '2026-01-01', 0, 0, 1, 1)`,
	}
	for _, stmt := range seedStmts {
		_, err := legacyConn.ExecContext(ctx, stmt)
		require.NoError(t, err, "failed seed SQL: %s", stmt)
	}
	require.NoError(t, legacyConn.Close())

	logger := logging.NewConsoleLogger(logging.LevelError)
	cfg := extSQLiteConfig{database: conf.Database{Type: conf.SQLiteDB, DBFile: dbPath}}
	kv := cache.NewMemoStore("", nil)
	require.NoError(t, kv.Set("preserve_kv_marker", "still-here", 0))

	client, err := NewRawEntClient(logger, cfg)
	require.NoError(t, err)
	defer client.Close()

	client, err = InitializeDBClient(logger, client, kv, "4.3.0")
	require.NoError(t, err)

	// Full migrate() must NOT have re-run (it calls kv.DeleteAll()).
	marker, ok := kv.Get("preserve_kv_marker")
	require.True(t, ok)
	require.Equal(t, "still-here", marker)

	// Existing rows and settings must remain intact.
	var preservedVal string
	err = scanSingleString(ctx, client, `SELECT value FROM settings WHERE name = 'custom_preserve'`, &preservedVal)
	require.NoError(t, err)
	require.Equal(t, "keep-this-value", preservedVal)

	var revVal string
	err = scanSingleString(ctx, client, `SELECT value FROM settings WHERE name = ?`, &revVal, SchemaRevisionSettingName)
	require.NoError(t, err)
	require.Equal(t, CurrentSchemaRevision, revVal)

	// ValidateExistingDBSchema must still accept the upgraded DB cleanly.
	require.NoError(t, ValidateExistingDBSchema(ctx, client, "4.3.0"))

	// Verify content_sha256 column exists on entities and legacy row has NULL.
	e, err := client.Entity.Get(ctx, 1)
	require.NoError(t, err)
	require.Equal(t, int64(42), e.Size)
	require.Equal(t, "", e.ContentSha256)

	// Verify all Milestone 2A and Milestone 3A indexes now exist in sqlite_master.
	for _, idxName := range append(append([]string{}, newIndexNames...), m3aIndexes...) {
		var count int
		rows, err := client.QueryContext(ctx, `SELECT COUNT(*) FROM sqlite_master WHERE type = 'index' AND name = ?`, idxName)
		require.NoError(t, err)
		require.True(t, rows.Next())
		require.NoError(t, rows.Scan(&count))
		require.NoError(t, rows.Close())
		require.Equal(t, 1, count, "expected index %s to exist after additive migration", idxName)
	}
	for _, tblName := range m3aTables {
		var count int
		rows, err := client.QueryContext(ctx, `SELECT COUNT(*) FROM sqlite_master WHERE type = 'table' AND name = ?`, tblName)
		require.NoError(t, err)
		require.True(t, rows.Next())
		require.NoError(t, rows.Scan(&count))
		require.NoError(t, rows.Close())
		require.Equal(t, 1, count, "expected table %s to exist after additive migration", tblName)
	}

	// Verify EXPLAIN QUERY PLAN chooses the new composite/lookup indexes.
	planChecks := []struct {
		query         string
		expectedIndex string
	}{
		{
			query:         `EXPLAIN QUERY PLAN SELECT id FROM files WHERE owner_id = 1 AND type = 0 ORDER BY updated_at DESC`,
			expectedIndex: "file_owner_id_type_updated_at",
		},
		{
			query:         `EXPLAIN QUERY PLAN SELECT id FROM entities WHERE storage_policy_entities = 1 AND size = 42 AND content_sha256 = 'deadbeef'`,
			expectedIndex: "entity_storage_policy_entities_size_content_sha256",
		},
		{
			query:         `EXPLAIN QUERY PLAN SELECT id FROM metadata WHERE name = 'tag' AND value = 'legacy'`,
			expectedIndex: "metadata_name_value",
		},
		{
			query:         `EXPLAIN QUERY PLAN SELECT id FROM shares WHERE user_shares = 1 ORDER BY created_at DESC`,
			expectedIndex: "share_user_shares_created_at",
		},
	}
	for _, tc := range planChecks {
		plan := readExplainPlan(t, ctx, client, tc.query)
		require.Contains(t, plan, tc.expectedIndex, "query plan for %q did not use %s: %s", tc.query, tc.expectedIndex, plan)
	}

	// Second initialization is an idempotent no-op.
	client, err = InitializeDBClient(logger, client, kv, "4.3.0")
	require.NoError(t, err)
}

func TestMilestone2AToMilestone3AAdoptionMigration(t *testing.T) {
	ctx := context.Background()
	dbPath := filepath.Join(t.TempDir(), "m2a.db")

	m3aTables := map[string]bool{
		"file_requests":            true,
		"file_request_submissions": true,
		"webhooks":                 true,
		"webhook_deliveries":       true,
		"smart_views":              true,
		"file_search_indexes":      true,
		"shared_spaces":            true,
		"shared_space_members":     true,
		"share_access_logs":        true,
		"oidc_providers":           true,
		"oidc_identities":          true,
		"audit_logs":               true,
		"storage_scrub_runs":       true,
		"personal_access_tokens":   true,
	}
	m3aIndexes := []string{
		"file_requests_token_key",
		"filerequest_user_id_created_at",
		"filerequest_file_id",
		"filerequest_status_expires_at",
		"filerequestsubmission_file_request_id_created_at",
		"webhook_enabled",
		"webhookdelivery_webhook_id_created_at",
		"webhookdelivery_delivery_id",
		"webhookdelivery_event_status",
		"smartview_user_id_pinned_sort_order",
		"smartview_user_id_created_at",
		"file_search_indexes_file_id_key",
		"filesearchindex_owner_id_indexed_at",
		"shared_spaces_slug_key",
		"shared_spaces_root_file_id_key",
		"sharedspace_creator_id_created_at",
		"sharedspace_archived_updated_at",
		"sharedspacemember_space_id_user_id",
		"sharedspacemember_user_id_role",
		"sharedspacemember_space_id_role",
		"shareaccesslog_share_id_created_at",
		"shareaccesslog_share_id_event_type",
		"oidc_providers_slug_key",
		"oidcprovider_enabled_sort_order",
		"oidcidentity_provider_id_subject",
		"oidcidentity_user_id",
		"auditlog_created_at",
		"auditlog_actor_user_id_created_at",
		"auditlog_category_action_created_at",
		"auditlog_outcome_created_at",
		"storagescrubrun_created_at",
		"storagescrubrun_policy_id_created_at",
		"personal_access_tokens_token_hash_key",
		"personalaccesstoken_user_id_created_at",
		"personalaccesstoken_token_prefix",
	}

	rawStmts := collectSQLiteSchemaStatements(t, ctx)
	conn, err := stdsql.Open("sqlite3", dbPath)
	require.NoError(t, err)
	for _, stmt := range rawStmts {
		skip := false
		for tbl := range m3aTables {
			if strings.Contains(stmt, "`"+tbl+"`") {
				skip = true
				break
			}
		}
		if !skip {
			for _, idx := range m3aIndexes {
				if strings.Contains(stmt, "`"+idx+"`") {
					skip = true
					break
				}
			}
		}
		if !skip {
			_, err := conn.ExecContext(ctx, stmt)
			require.NoError(t, err)
		}
	}
	seedStmts := []string{
		`INSERT INTO settings (created_at, updated_at, name, value) VALUES ('2026-01-01', '2026-01-01', 'db_version_4.3.0', 'installed')`,
		`INSERT INTO settings (created_at, updated_at, name, value) VALUES ('2026-01-01', '2026-01-01', 'hash_id_salt', 'example-salt')`,
		`INSERT INTO settings (created_at, updated_at, name, value) VALUES ('2026-01-01', '2026-01-01', 'secret_key', 'example-secret')`,
		`INSERT INTO settings (created_at, updated_at, name, value) VALUES ('2026-01-01', '2026-01-01', 'siteID', 'example-site-id')`,
		`INSERT INTO settings (created_at, updated_at, name, value) VALUES ('2026-01-01', '2026-01-01', 'app_schema_revision', 'milestone-2a')`,
	}
	for _, s := range seedStmts {
		_, err := conn.ExecContext(ctx, s)
		require.NoError(t, err)
	}
	require.NoError(t, conn.Close())

	logger := logging.NewConsoleLogger(logging.LevelError)
	cfg := extSQLiteConfig{database: conf.Database{Type: conf.SQLiteDB, DBFile: dbPath}}
	client, err := NewRawEntClient(logger, cfg)
	require.NoError(t, err)
	defer client.Close()

	// Adoption-mode flow: ValidateExistingDBSchema + EnsureAdditiveSchemaRevision.
	require.NoError(t, ValidateExistingDBSchema(ctx, client, "4.3.0"))
	require.NoError(t, EnsureAdditiveSchemaRevision(ctx, logger, client))

	var revVal string
	err = scanSingleString(ctx, client, `SELECT value FROM settings WHERE name = ?`, &revVal, SchemaRevisionSettingName)
	require.NoError(t, err)
	require.Equal(t, CurrentSchemaRevision, revVal)

	for tbl := range m3aTables {
		var count int
		rows, err := client.QueryContext(ctx, `SELECT COUNT(*) FROM sqlite_master WHERE type = 'table' AND name = ?`, tbl)
		require.NoError(t, err)
		require.True(t, rows.Next())
		require.NoError(t, rows.Scan(&count))
		require.NoError(t, rows.Close())
		require.Equal(t, 1, count, "expected table %s", tbl)
	}
	// Idempotent second call.
	require.NoError(t, EnsureAdditiveSchemaRevision(ctx, logger, client))
}

type mysqlStatsConnector struct {
	buf       *bytes.Buffer
	indexExists bool
}

func (c *mysqlStatsConnector) Connect(context.Context) (stdsqldriver.Conn, error) {
	return &mysqlStatsConn{buf: c.buf, indexExists: c.indexExists}, nil
}

func (c *mysqlStatsConnector) Driver() stdsqldriver.Driver { return nil }

type mysqlStatsConn struct {
	buf         *bytes.Buffer
	indexExists bool
}

func (c *mysqlStatsConn) Prepare(string) (stdsqldriver.Stmt, error) { return nil, nil }
func (c *mysqlStatsConn) Close() error                              { return nil }
func (c *mysqlStatsConn) Begin() (stdsqldriver.Tx, error)           { return &mysqlRecordTx{}, nil }
func (c *mysqlStatsConn) BeginTx(context.Context, stdsqldriver.TxOptions) (stdsqldriver.Tx, error) {
	return &mysqlRecordTx{}, nil
}
func (c *mysqlStatsConn) ExecContext(_ context.Context, query string, _ []stdsqldriver.NamedValue) (stdsqldriver.Result, error) {
	c.buf.WriteString(query)
	c.buf.WriteString(";\n")
	return stdsqldriver.RowsAffected(0), nil
}
func (c *mysqlStatsConn) QueryContext(_ context.Context, query string, _ []stdsqldriver.NamedValue) (stdsqldriver.Rows, error) {
	qLower := strings.ToLower(query)
	if strings.Contains(qLower, "information_schema.statistics") {
		count := int64(0)
		if c.indexExists {
			count = 1
		}
		return &mysqlRecordRows{
			cols: []string{"COUNT(*)"},
			data: [][]stdsqldriver.Value{{count}},
		}, nil
	}
	return (&mysqlRecordConn{buf: c.buf}).QueryContext(context.Background(), query, nil)
}

func TestMilestone3AToMilestone3BAdoptionMigration(t *testing.T) {
	ctx := context.Background()
	dbPath := filepath.Join(t.TempDir(), "m3a.db")

	m3bTables := map[string]bool{
		"smart_views":          true,
		"file_search_indexes":  true,
		"shared_spaces":        true,
		"shared_space_members": true,
		"share_access_logs":    true,
		"oidc_providers":       true,
		"oidc_identities":      true,
		"audit_logs":           true,
		"storage_scrub_runs":   true,
		"personal_access_tokens": true,
	}
	m3bIndexes := []string{
		"smartview_user_id_pinned_sort_order",
		"smartview_user_id_created_at",
		"file_search_indexes_file_id_key",
		"filesearchindex_owner_id_indexed_at",
		"shared_spaces_slug_key",
		"shared_spaces_root_file_id_key",
		"sharedspace_creator_id_created_at",
		"sharedspace_archived_updated_at",
		"sharedspacemember_space_id_user_id",
		"sharedspacemember_user_id_role",
		"sharedspacemember_space_id_role",
		"shareaccesslog_share_id_created_at",
		"shareaccesslog_share_id_event_type",
		"oidc_providers_slug_key",
		"oidcprovider_enabled_sort_order",
		"oidcidentity_provider_id_subject",
		"oidcidentity_user_id",
		"auditlog_created_at",
		"auditlog_actor_user_id_created_at",
		"auditlog_category_action_created_at",
		"auditlog_outcome_created_at",
		"storagescrubrun_created_at",
		"storagescrubrun_policy_id_created_at",
		"personal_access_tokens_token_hash_key",
		"personalaccesstoken_user_id_created_at",
		"personalaccesstoken_token_prefix",
	}

	rawStmts := collectSQLiteSchemaStatements(t, ctx)
	conn, err := stdsql.Open("sqlite3", dbPath)
	require.NoError(t, err)
	for _, stmt := range rawStmts {
		skip := false
		for tbl := range m3bTables {
			if strings.Contains(stmt, "`"+tbl+"`") {
				skip = true
				break
			}
		}
		if !skip {
			for _, idx := range m3bIndexes {
				if strings.Contains(stmt, "`"+idx+"`") {
					skip = true
					break
				}
			}
		}
		if !skip {
			_, err := conn.ExecContext(ctx, stmt)
			require.NoError(t, err)
		}
	}
	seedStmts := []string{
		`INSERT INTO settings (created_at, updated_at, name, value) VALUES ('2026-01-01', '2026-01-01', 'db_version_4.3.0', 'installed')`,
		`INSERT INTO settings (created_at, updated_at, name, value) VALUES ('2026-01-01', '2026-01-01', 'hash_id_salt', 'example-salt')`,
		`INSERT INTO settings (created_at, updated_at, name, value) VALUES ('2026-01-01', '2026-01-01', 'secret_key', 'example-secret')`,
		`INSERT INTO settings (created_at, updated_at, name, value) VALUES ('2026-01-01', '2026-01-01', 'siteID', 'example-site-id')`,
		`INSERT INTO settings (created_at, updated_at, name, value) VALUES ('2026-01-01', '2026-01-01', 'app_schema_revision', 'milestone-3a')`,
	}
	for _, s := range seedStmts {
		_, err := conn.ExecContext(ctx, s)
		require.NoError(t, err)
	}
	require.NoError(t, conn.Close())

	logger := logging.NewConsoleLogger(logging.LevelError)
	cfg := extSQLiteConfig{database: conf.Database{Type: conf.SQLiteDB, DBFile: dbPath}}
	client, err := NewRawEntClient(logger, cfg)
	require.NoError(t, err)
	defer client.Close()

	require.NoError(t, ValidateExistingDBSchema(ctx, client, "4.3.0"))
	require.NoError(t, EnsureAdditiveSchemaRevision(ctx, logger, client))

	var revVal string
	err = scanSingleString(ctx, client, `SELECT value FROM settings WHERE name = ?`, &revVal, SchemaRevisionSettingName)
	require.NoError(t, err)
	require.Equal(t, CurrentSchemaRevision, revVal)

	for tbl := range m3bTables {
		var count int
		rows, err := client.QueryContext(ctx, `SELECT COUNT(*) FROM sqlite_master WHERE type = 'table' AND name = ?`, tbl)
		require.NoError(t, err)
		require.True(t, rows.Next())
		require.NoError(t, rows.Scan(&count))
		require.NoError(t, rows.Close())
		require.Equal(t, 1, count, "expected table %s", tbl)
	}

	var ftsCount int
	rows, err := client.QueryContext(ctx, `SELECT COUNT(*) FROM sqlite_master WHERE type = 'table' AND name = ?`, SQLiteFTS5TableName)
	require.NoError(t, err)
	require.True(t, rows.Next())
	require.NoError(t, rows.Scan(&ftsCount))
	require.NoError(t, rows.Close())
	require.Equal(t, 1, ftsCount, "expected SQLite FTS5 virtual table %s", SQLiteFTS5TableName)

	// Repeated EnsureAdditiveSchemaRevision and EnsureSearchSchemaExtensions must stay idempotent.
	require.NoError(t, EnsureAdditiveSchemaRevision(ctx, logger, client))
	require.NoError(t, EnsureSearchSchemaExtensions(ctx, logger, client))
}

func TestMilestone3BToMilestone3CAdoptionMigration(t *testing.T) {
	ctx := context.Background()
	dbPath := filepath.Join(t.TempDir(), "m3b.db")

	m3cTables := map[string]bool{
		"shared_spaces":        true,
		"shared_space_members": true,
		"share_access_logs":    true,
		"oidc_providers":       true,
		"oidc_identities":      true,
		"audit_logs":           true,
		"storage_scrub_runs":   true,
		"personal_access_tokens": true,
	}
	m3cIndexes := []string{
		"shared_spaces_slug_key",
		"shared_spaces_root_file_id_key",
		"sharedspace_creator_id_created_at",
		"sharedspace_archived_updated_at",
		"sharedspacemember_space_id_user_id",
		"sharedspacemember_user_id_role",
		"sharedspacemember_space_id_role",
		"shareaccesslog_share_id_created_at",
		"shareaccesslog_share_id_event_type",
		"oidc_providers_slug_key",
		"oidcprovider_enabled_sort_order",
		"oidcidentity_provider_id_subject",
		"oidcidentity_user_id",
		"auditlog_created_at",
		"auditlog_actor_user_id_created_at",
		"auditlog_category_action_created_at",
		"auditlog_outcome_created_at",
		"storagescrubrun_created_at",
		"storagescrubrun_policy_id_created_at",
		"personal_access_tokens_token_hash_key",
		"personalaccesstoken_user_id_created_at",
		"personalaccesstoken_token_prefix",
	}

	rawStmts := collectSQLiteSchemaStatements(t, ctx)
	conn, err := stdsql.Open("sqlite3", dbPath)
	require.NoError(t, err)
	for _, stmt := range rawStmts {
		skip := false
		for tbl := range m3cTables {
			if strings.Contains(stmt, "`"+tbl+"`") {
				skip = true
				break
			}
		}
		if !skip {
			for _, idx := range m3cIndexes {
				if strings.Contains(stmt, "`"+idx+"`") {
					skip = true
					break
				}
			}
		}
		if !skip {
			_, err := conn.ExecContext(ctx, stmt)
			require.NoError(t, err)
		}
	}
	seedStmts := []string{
		`INSERT INTO settings (created_at, updated_at, name, value) VALUES ('2026-01-01', '2026-01-01', 'db_version_4.3.0', 'installed')`,
		`INSERT INTO settings (created_at, updated_at, name, value) VALUES ('2026-01-01', '2026-01-01', 'hash_id_salt', 'example-salt')`,
		`INSERT INTO settings (created_at, updated_at, name, value) VALUES ('2026-01-01', '2026-01-01', 'secret_key', 'example-secret')`,
		`INSERT INTO settings (created_at, updated_at, name, value) VALUES ('2026-01-01', '2026-01-01', 'siteID', 'example-site-id')`,
		`INSERT INTO settings (created_at, updated_at, name, value) VALUES ('2026-01-01', '2026-01-01', 'app_schema_revision', 'milestone-3b')`,
		`INSERT INTO storage_policies (created_at, updated_at, name, type) VALUES ('2026-01-01', '2026-01-01', 'Local', 'local')`,
		`INSERT INTO groups (created_at, updated_at, name, permissions, storage_policy_id) VALUES ('2026-01-01', '2026-01-01', 'Default', X'00', 1)`,
		`INSERT INTO users (created_at, updated_at, email, nick, password, status, storage, group_users) VALUES ('2026-01-01', '2026-01-01', 'user@example.test', 'tester', 'hash', 0, 100, 1)`,
		`INSERT INTO files (created_at, updated_at, type, name, owner_id, size, is_symbolic) VALUES ('2026-01-01', '2026-01-01', 0, 'legacy-note.md', 1, 128, 0)`,
		`INSERT INTO shares (created_at, updated_at, views, downloads, props, file_shares, user_shares) VALUES ('2026-01-01', '2026-01-01', 3, 1, '{"share_view":true}', 1, 1)`,
	}
	for _, s := range seedStmts {
		_, err := conn.ExecContext(ctx, s)
		require.NoError(t, err)
	}
	require.NoError(t, conn.Close())

	logger := logging.NewConsoleLogger(logging.LevelError)
	cfg := extSQLiteConfig{database: conf.Database{Type: conf.SQLiteDB, DBFile: dbPath}}
	client, err := NewRawEntClient(logger, cfg)
	require.NoError(t, err)
	defer client.Close()

	require.NoError(t, ValidateExistingDBSchema(ctx, client, "4.3.0"))
	require.NoError(t, EnsureAdditiveSchemaRevision(ctx, logger, client))

	var revVal string
	err = scanSingleString(ctx, client, `SELECT value FROM settings WHERE name = ?`, &revVal, SchemaRevisionSettingName)
	require.NoError(t, err)
	require.Equal(t, CurrentSchemaRevision, revVal)

	for tbl := range m3cTables {
		var count int
		rows, err := client.QueryContext(ctx, `SELECT COUNT(*) FROM sqlite_master WHERE type = 'table' AND name = ?`, tbl)
		require.NoError(t, err)
		require.True(t, rows.Next())
		require.NoError(t, rows.Scan(&count))
		require.NoError(t, rows.Close())
		require.Equal(t, 1, count, "expected table %s", tbl)
	}
	for _, idx := range m3cIndexes {
		var count int
		rows, err := client.QueryContext(ctx, `SELECT COUNT(*) FROM sqlite_master WHERE type = 'index' AND name = ?`, idx)
		require.NoError(t, err)
		require.True(t, rows.Next())
		require.NoError(t, rows.Scan(&count))
		require.NoError(t, rows.Close())
		require.Equal(t, 1, count, "expected index %s", idx)
	}

	// Legacy ShareProps JSON must decode cleanly without setting M3C fields.
	legacyShare, err := client.Share.Get(ctx, 1)
	require.NoError(t, err)
	require.NotNil(t, legacyShare.Props)
	require.True(t, legacyShare.Props.ShareView)
	require.Equal(t, "", legacyShare.Props.DeliveryMode)
	require.False(t, legacyShare.Props.WatermarkEnabled)
	require.False(t, legacyShare.Props.BurnAfterReading)

	// Repeated calls remain idempotent.
	require.NoError(t, EnsureAdditiveSchemaRevision(ctx, logger, client))
	require.NoError(t, EnsureSearchSchemaExtensions(ctx, logger, client))
}

func TestMilestone3CToMilestone4AAdoptionMigration(t *testing.T) {
	ctx := context.Background()
	dbPath := filepath.Join(t.TempDir(), "m3c.db")

	m4aTables := map[string]bool{
		"oidc_providers":         true,
		"oidc_identities":        true,
		"audit_logs":             true,
		"storage_scrub_runs":     true,
		"personal_access_tokens": true,
	}
	m4aIndexes := []string{
		"oidc_providers_slug_key",
		"oidcprovider_enabled_sort_order",
		"oidcidentity_provider_id_subject",
		"oidcidentity_user_id",
		"auditlog_created_at",
		"auditlog_actor_user_id_created_at",
		"auditlog_category_action_created_at",
		"auditlog_outcome_created_at",
		"storagescrubrun_created_at",
		"storagescrubrun_policy_id_created_at",
		"personal_access_tokens_token_hash_key",
		"personalaccesstoken_user_id_created_at",
		"personalaccesstoken_token_prefix",
	}

	rawStmts := collectSQLiteSchemaStatements(t, ctx)
	conn, err := stdsql.Open("sqlite3", dbPath)
	require.NoError(t, err)
	for _, stmt := range rawStmts {
		skip := false
		for tbl := range m4aTables {
			if strings.Contains(stmt, "`"+tbl+"`") {
				skip = true
				break
			}
		}
		if !skip {
			for _, idx := range m4aIndexes {
				if strings.Contains(stmt, "`"+idx+"`") {
					skip = true
					break
				}
			}
		}
		if !skip {
			_, err := conn.ExecContext(ctx, stmt)
			require.NoError(t, err)
		}
	}
	seedStmts := []string{
		`INSERT INTO settings (created_at, updated_at, name, value) VALUES ('2026-01-01', '2026-01-01', 'db_version_4.3.0', 'installed')`,
		`INSERT INTO settings (created_at, updated_at, name, value) VALUES ('2026-01-01', '2026-01-01', 'hash_id_salt', 'example-salt')`,
		`INSERT INTO settings (created_at, updated_at, name, value) VALUES ('2026-01-01', '2026-01-01', 'secret_key', 'example-secret')`,
		`INSERT INTO settings (created_at, updated_at, name, value) VALUES ('2026-01-01', '2026-01-01', 'siteID', 'example-site-id')`,
		`INSERT INTO settings (created_at, updated_at, name, value) VALUES ('2026-01-01', '2026-01-01', 'app_schema_revision', 'milestone-3c')`,
		`INSERT INTO storage_policies (created_at, updated_at, name, type) VALUES ('2026-01-01', '2026-01-01', 'Local', 'local')`,
		`INSERT INTO groups (created_at, updated_at, name, permissions, storage_policy_id) VALUES ('2026-01-01', '2026-01-01', 'Default', X'00', 1)`,
		`INSERT INTO users (created_at, updated_at, email, nick, password, status, storage, group_users) VALUES ('2026-01-01', '2026-01-01', 'user@example.test', 'tester', 'hash', 0, 100, 1)`,
	}
	for _, s := range seedStmts {
		_, err := conn.ExecContext(ctx, s)
		require.NoError(t, err)
	}
	require.NoError(t, conn.Close())

	logger := logging.NewConsoleLogger(logging.LevelError)
	cfg := extSQLiteConfig{database: conf.Database{Type: conf.SQLiteDB, DBFile: dbPath}}
	client, err := NewRawEntClient(logger, cfg)
	require.NoError(t, err)
	defer client.Close()

	require.NoError(t, ValidateExistingDBSchema(ctx, client, "4.3.0"))
	require.NoError(t, EnsureAdditiveSchemaRevision(ctx, logger, client))

	var revVal string
	err = scanSingleString(ctx, client, `SELECT value FROM settings WHERE name = ?`, &revVal, SchemaRevisionSettingName)
	require.NoError(t, err)
	require.Equal(t, CurrentSchemaRevision, revVal)

	for tbl := range m4aTables {
		var count int
		rows, err := client.QueryContext(ctx, `SELECT COUNT(*) FROM sqlite_master WHERE type = 'table' AND name = ?`, tbl)
		require.NoError(t, err)
		require.True(t, rows.Next())
		require.NoError(t, rows.Scan(&count))
		require.NoError(t, rows.Close())
		require.Equal(t, 1, count, "expected table %s", tbl)
	}
	for _, idx := range m4aIndexes {
		var count int
		rows, err := client.QueryContext(ctx, `SELECT COUNT(*) FROM sqlite_master WHERE type = 'index' AND name = ?`, idx)
		require.NoError(t, err)
		require.True(t, rows.Next())
		require.NoError(t, rows.Scan(&count))
		require.NoError(t, rows.Close())
		require.Equal(t, 1, count, "expected index %s", idx)
	}

	// Idempotent second & third calls do not error or alter data.
	require.NoError(t, EnsureAdditiveSchemaRevision(ctx, logger, client))
	require.NoError(t, EnsureSearchSchemaExtensions(ctx, logger, client))
}

func TestMilestone4AToMilestone4BAdoptionMigration(t *testing.T) {
	ctx := context.Background()
	dbPath := filepath.Join(t.TempDir(), "m4a.db")

	m4bTables := map[string]bool{
		"personal_access_tokens": true,
	}
	m4bIndexes := []string{
		"personal_access_tokens_token_hash_key",
		"personalaccesstoken_user_id_created_at",
		"personalaccesstoken_token_prefix",
	}

	rawStmts := collectSQLiteSchemaStatements(t, ctx)
	conn, err := stdsql.Open("sqlite3", dbPath)
	require.NoError(t, err)
	for _, stmt := range rawStmts {
		skip := false
		for tbl := range m4bTables {
			if strings.Contains(stmt, "`"+tbl+"`") {
				skip = true
				break
			}
		}
		if !skip {
			for _, idx := range m4bIndexes {
				if strings.Contains(stmt, "`"+idx+"`") {
					skip = true
					break
				}
			}
		}
		if !skip {
			_, err := conn.ExecContext(ctx, stmt)
			require.NoError(t, err)
		}
	}
	seedStmts := []string{
		`INSERT INTO settings (created_at, updated_at, name, value) VALUES ('2026-01-01', '2026-01-01', 'db_version_4.3.0', 'installed')`,
		`INSERT INTO settings (created_at, updated_at, name, value) VALUES ('2026-01-01', '2026-01-01', 'hash_id_salt', 'example-salt')`,
		`INSERT INTO settings (created_at, updated_at, name, value) VALUES ('2026-01-01', '2026-01-01', 'secret_key', 'example-secret')`,
		`INSERT INTO settings (created_at, updated_at, name, value) VALUES ('2026-01-01', '2026-01-01', 'siteID', 'example-site-id')`,
		`INSERT INTO settings (created_at, updated_at, name, value) VALUES ('2026-01-01', '2026-01-01', 'app_schema_revision', 'milestone-4a')`,
		`INSERT INTO storage_policies (created_at, updated_at, name, type) VALUES ('2026-01-01', '2026-01-01', 'Local', 'local')`,
		`INSERT INTO groups (created_at, updated_at, name, permissions, storage_policy_id) VALUES ('2026-01-01', '2026-01-01', 'Default', X'00', 1)`,
		`INSERT INTO users (created_at, updated_at, email, nick, password, status, storage, group_users) VALUES ('2026-01-01', '2026-01-01', 'user@example.test', 'tester', 'hash', 0, 100, 1)`,
	}
	for _, s := range seedStmts {
		_, err := conn.ExecContext(ctx, s)
		require.NoError(t, err)
	}
	require.NoError(t, conn.Close())

	logger := logging.NewConsoleLogger(logging.LevelError)
	cfg := extSQLiteConfig{database: conf.Database{Type: conf.SQLiteDB, DBFile: dbPath}}
	client, err := NewRawEntClient(logger, cfg)
	require.NoError(t, err)
	defer client.Close()

	require.NoError(t, ValidateExistingDBSchema(ctx, client, "4.3.0"))
	require.NoError(t, EnsureAdditiveSchemaRevision(ctx, logger, client))

	var revVal string
	err = scanSingleString(ctx, client, `SELECT value FROM settings WHERE name = ?`, &revVal, SchemaRevisionSettingName)
	require.NoError(t, err)
	require.Equal(t, CurrentSchemaRevision, revVal)

	for _, tbl := range []string{"reading_progress", "reading_annotations", "folder_filing_rules"} {
		var count int
		rows, err := client.QueryContext(ctx, `SELECT COUNT(*) FROM sqlite_master WHERE type = 'table' AND name = ?`, tbl)
		require.NoError(t, err)
		require.True(t, rows.Next())
		require.NoError(t, rows.Scan(&count))
		require.NoError(t, rows.Close())
		require.Equal(t, 1, count, "expected reading/filing table %s", tbl)
	}
	for _, idx := range []string{"idx_folder_filing_rules_user_folder", "idx_folder_filing_rules_user_updated"} {
		var count int
		rows, err := client.QueryContext(ctx, `SELECT COUNT(*) FROM sqlite_master WHERE type = 'index' AND name = ?`, idx)
		require.NoError(t, err)
		require.True(t, rows.Next())
		require.NoError(t, rows.Scan(&count))
		require.NoError(t, rows.Close())
		require.Equal(t, 1, count, "expected filing rule index %s", idx)
	}

	for tbl := range m4bTables {
		var count int
		rows, err := client.QueryContext(ctx, `SELECT COUNT(*) FROM sqlite_master WHERE type = 'table' AND name = ?`, tbl)
		require.NoError(t, err)
		require.True(t, rows.Next())
		require.NoError(t, rows.Scan(&count))
		require.NoError(t, rows.Close())
		require.Equal(t, 1, count, "expected table %s", tbl)
	}
	for _, idx := range m4bIndexes {
		var count int
		rows, err := client.QueryContext(ctx, `SELECT COUNT(*) FROM sqlite_master WHERE type = 'index' AND name = ?`, idx)
		require.NoError(t, err)
		require.True(t, rows.Next())
		require.NoError(t, rows.Scan(&count))
		require.NoError(t, rows.Close())
		require.Equal(t, 1, count, "expected index %s", idx)
	}

	// EnsureSearchSchemaExtensions and repeated EnsureAdditiveSchemaRevision remain idempotent.
	require.NoError(t, EnsureAdditiveSchemaRevision(ctx, logger, client))
	require.NoError(t, EnsureSearchSchemaExtensions(ctx, logger, client))
	require.NoError(t, EnsureFilingRulesSchemaExtensions(ctx, logger, client))
}

func TestMilestone5AToMilestone6AAndMultiDialectFilingRulesDDL(t *testing.T) {
	ctx := context.Background()
	logger := logging.NewConsoleLogger(logging.LevelError)

	// 1. Upgrade SQLite DB already at milestone-5a -> milestone-6a.
	dbPath := filepath.Join(t.TempDir(), "upgrade-5a-6a.db")
	conn, err := stdsql.Open("sqlite", dbPath)
	require.NoError(t, err)
	for _, stmt := range collectSQLiteSchemaStatements(t, ctx) {
		_, err := conn.ExecContext(ctx, stmt)
		require.NoError(t, err)
	}
	for _, s := range []string{
		`INSERT INTO settings (created_at, updated_at, name, value) VALUES ('2026-01-01', '2026-01-01', 'db_version_4.3.0', 'installed')`,
		`INSERT INTO settings (created_at, updated_at, name, value) VALUES ('2026-01-01', '2026-01-01', 'hash_id_salt', 'example-salt')`,
		`INSERT INTO settings (created_at, updated_at, name, value) VALUES ('2026-01-01', '2026-01-01', 'secret_key', 'example-secret')`,
		`INSERT INTO settings (created_at, updated_at, name, value) VALUES ('2026-01-01', '2026-01-01', 'siteID', 'example-site-id')`,
		`INSERT INTO settings (created_at, updated_at, name, value) VALUES ('2026-01-01', '2026-01-01', 'app_schema_revision', 'milestone-5a')`,
	} {
		_, err := conn.ExecContext(ctx, s)
		require.NoError(t, err)
	}
	require.NoError(t, conn.Close())

	client, err := NewRawEntClient(logger, extSQLiteConfig{database: conf.Database{Type: conf.SQLiteDB, DBFile: dbPath}})
	require.NoError(t, err)
	defer client.Close()

	require.NoError(t, EnsureReadingSchemaExtensions(ctx, logger, client))
	require.NoError(t, EnsureAdditiveSchemaRevision(ctx, logger, client))

	var revVal string
	require.NoError(t, scanSingleString(ctx, client, `SELECT value FROM settings WHERE name = ?`, &revVal, SchemaRevisionSettingName))
	require.Equal(t, CurrentSchemaRevision, revVal)

	// 2. Verify MySQL DDL emitted by EnsureFilingRulesSchemaExtensions.
	var mysqlBuf bytes.Buffer
	mysqlDB := stdsql.OpenDB(&mysqlRecordConnector{buf: &mysqlBuf})
	defer mysqlDB.Close()
	entMySQL := ent.NewClient(ent.Driver(sql.OpenDB(dialect.MySQL, mysqlDB)))
	require.NoError(t, EnsureFilingRulesSchemaExtensions(ctx, logger, entMySQL))
	mysqlDDL := mysqlBuf.String()
	require.Contains(t, mysqlDDL, "CREATE TABLE IF NOT EXISTS folder_filing_rules")
	require.Contains(t, mysqlDDL, "idx_folder_filing_rules_user_folder")
	require.Contains(t, mysqlDDL, "ENGINE=InnoDB")

	// 3. Verify PostgreSQL DDL emitted by EnsureFilingRulesSchemaExtensions.
	var pgBuf bytes.Buffer
	pgDB := stdsql.OpenDB(&mysqlRecordConnector{buf: &pgBuf})
	defer pgDB.Close()
	entPG := ent.NewClient(ent.Driver(sql.OpenDB(dialect.Postgres, pgDB)))
	require.NoError(t, EnsureFilingRulesSchemaExtensions(ctx, logger, entPG))
	pgDDL := pgBuf.String()
	require.Contains(t, pgDDL, "CREATE TABLE IF NOT EXISTS folder_filing_rules")
	require.Contains(t, pgDDL, "CREATE INDEX IF NOT EXISTS idx_folder_filing_rules_user_folder")
}

func TestMilestone6AToMilestone8AAndMultiDialectVaultDDL(t *testing.T) {
	ctx := context.Background()
	logger := logging.NewConsoleLogger(logging.LevelError)

	// 1. Upgrade SQLite DB already at milestone-6a -> milestone-8a.
	dbPath := filepath.Join(t.TempDir(), "upgrade-6a-8a.db")
	conn, err := stdsql.Open("sqlite", dbPath)
	require.NoError(t, err)
	for _, stmt := range collectSQLiteSchemaStatements(t, ctx) {
		_, err := conn.ExecContext(ctx, stmt)
		require.NoError(t, err)
	}
	for _, s := range []string{
		`INSERT INTO settings (created_at, updated_at, name, value) VALUES ('2026-01-01', '2026-01-01', 'db_version_4.3.0', 'installed')`,
		`INSERT INTO settings (created_at, updated_at, name, value) VALUES ('2026-01-01', '2026-01-01', 'hash_id_salt', 'example-salt')`,
		`INSERT INTO settings (created_at, updated_at, name, value) VALUES ('2026-01-01', '2026-01-01', 'secret_key', 'example-secret')`,
		`INSERT INTO settings (created_at, updated_at, name, value) VALUES ('2026-01-01', '2026-01-01', 'siteID', 'example-site-id')`,
		`INSERT INTO settings (created_at, updated_at, name, value) VALUES ('2026-01-01', '2026-01-01', 'app_schema_revision', 'milestone-6a')`,
	} {
		_, err := conn.ExecContext(ctx, s)
		require.NoError(t, err)
	}
	require.NoError(t, conn.Close())

	client, err := NewRawEntClient(logger, extSQLiteConfig{database: conf.Database{Type: conf.SQLiteDB, DBFile: dbPath}})
	require.NoError(t, err)
	defer client.Close()

	require.NoError(t, EnsureReadingSchemaExtensions(ctx, logger, client))
	require.NoError(t, EnsureFilingRulesSchemaExtensions(ctx, logger, client))
	require.NoError(t, EnsureAdditiveSchemaRevision(ctx, logger, client))

	var revVal string
	require.NoError(t, scanSingleString(ctx, client, `SELECT value FROM settings WHERE name = ?`, &revVal, SchemaRevisionSettingName))
	require.Equal(t, CurrentSchemaRevision, revVal)

	for _, tbl := range []string{"zk_vaults", "zk_vault_items"} {
		var count int
		rows, err := client.QueryContext(ctx, `SELECT COUNT(*) FROM sqlite_master WHERE type = 'table' AND name = ?`, tbl)
		require.NoError(t, err)
		require.True(t, rows.Next())
		require.NoError(t, rows.Scan(&count))
		require.NoError(t, rows.Close())
		require.Equal(t, 1, count, "expected vault table %s", tbl)
	}
	for _, idx := range []string{"idx_zk_vaults_user_id", "idx_zk_vault_items_parent", "idx_zk_vault_items_user"} {
		var count int
		rows, err := client.QueryContext(ctx, `SELECT COUNT(*) FROM sqlite_master WHERE type = 'index' AND name = ?`, idx)
		require.NoError(t, err)
		require.True(t, rows.Next())
		require.NoError(t, rows.Scan(&count))
		require.NoError(t, rows.Close())
		require.Equal(t, 1, count, "expected vault index %s", idx)
	}

	// Idempotent re-execution.
	require.NoError(t, EnsureAdditiveSchemaRevision(ctx, logger, client))
	require.NoError(t, EnsureVaultSchemaExtensions(ctx, logger, client))

	// 2. Verify MySQL DDL emitted by EnsureVaultSchemaExtensions.
	var mysqlBuf bytes.Buffer
	mysqlDB := stdsql.OpenDB(&mysqlRecordConnector{buf: &mysqlBuf})
	defer mysqlDB.Close()
	entMySQL := ent.NewClient(ent.Driver(sql.OpenDB(dialect.MySQL, mysqlDB)))
	require.NoError(t, EnsureVaultSchemaExtensions(ctx, logger, entMySQL))
	mysqlDDL := mysqlBuf.String()
	require.Contains(t, mysqlDDL, "CREATE TABLE IF NOT EXISTS zk_vaults")
	require.Contains(t, mysqlDDL, "CREATE TABLE IF NOT EXISTS zk_vault_items")
	require.Contains(t, mysqlDDL, "idx_zk_vaults_user_id")
	require.Contains(t, mysqlDDL, "idx_zk_vault_items_parent")
	require.Contains(t, mysqlDDL, "ENGINE=InnoDB")

	// 3. Verify PostgreSQL DDL emitted by EnsureVaultSchemaExtensions.
	var pgBuf bytes.Buffer
	pgDB := stdsql.OpenDB(&mysqlRecordConnector{buf: &pgBuf})
	defer pgDB.Close()
	entPG := ent.NewClient(ent.Driver(sql.OpenDB(dialect.Postgres, pgDB)))
	require.NoError(t, EnsureVaultSchemaExtensions(ctx, logger, entPG))
	pgDDL := pgBuf.String()
	require.Contains(t, pgDDL, "CREATE TABLE IF NOT EXISTS zk_vaults")
	require.Contains(t, pgDDL, "CREATE TABLE IF NOT EXISTS zk_vault_items")
	require.Contains(t, pgDDL, "CREATE UNIQUE INDEX IF NOT EXISTS idx_zk_vaults_user_id")
	require.Contains(t, pgDDL, "CREATE INDEX IF NOT EXISTS idx_zk_vault_items_parent")
}

func TestMilestone9ASessionSchemaUpgradeAndDialects(t *testing.T) {
	ctx := context.Background()
	logger := logging.NewConsoleLogger(logging.LevelError)

	// 1. Upgrade SQLite DB already at milestone-8a -> milestone-9a.
	dbPath := filepath.Join(t.TempDir(), "m9a-upgrade.db")
	conn, err := stdsql.Open("sqlite3", dbPath)
	require.NoError(t, err)
	bootstrap := []string{
		`CREATE TABLE settings (id integer PRIMARY KEY AUTOINCREMENT, created_at datetime NOT NULL, updated_at datetime NOT NULL, deleted_at datetime NULL, name text NOT NULL UNIQUE, value text NULL)`,
		`CREATE TABLE users (id integer PRIMARY KEY AUTOINCREMENT, email text NOT NULL DEFAULT '', nick text NOT NULL DEFAULT '')`,
		`INSERT INTO settings (created_at, updated_at, name, value) VALUES ('2026-01-01', '2026-01-01', 'db_version_4.3.0', 'installed')`,
		`INSERT INTO settings (created_at, updated_at, name, value) VALUES ('2026-01-01', '2026-01-01', 'hash_id_salt', 'example-salt')`,
		`INSERT INTO settings (created_at, updated_at, name, value) VALUES ('2026-01-01', '2026-01-01', 'secret_key', 'example-secret')`,
		`INSERT INTO settings (created_at, updated_at, name, value) VALUES ('2026-01-01', '2026-01-01', 'siteID', 'example-site-id')`,
		`INSERT INTO settings (created_at, updated_at, name, value) VALUES ('2026-01-01', '2026-01-01', 'app_schema_revision', 'milestone-8a')`,
	}
	for _, s := range bootstrap {
		_, err := conn.ExecContext(ctx, s)
		require.NoError(t, err)
	}
	require.NoError(t, conn.Close())

	client, err := NewRawEntClient(logger, extSQLiteConfig{database: conf.Database{Type: conf.SQLiteDB, DBFile: dbPath}})
	require.NoError(t, err)
	defer client.Close()

	require.NoError(t, EnsureAdditiveSchemaRevision(ctx, logger, client))

	var revVal string
	require.NoError(t, scanSingleString(ctx, client, `SELECT value FROM settings WHERE name = ?`, &revVal, SchemaRevisionSettingName))
	require.Equal(t, CurrentSchemaRevision, revVal)

	var tblCount int
	rows, err := client.QueryContext(ctx, `SELECT COUNT(*) FROM sqlite_master WHERE type = 'table' AND name = 'user_sessions'`)
	require.NoError(t, err)
	require.True(t, rows.Next())
	require.NoError(t, rows.Scan(&tblCount))
	require.NoError(t, rows.Close())
	require.Equal(t, 1, tblCount)

	for _, idx := range []string{"idx_user_sessions_root_token_id", "idx_user_sessions_user_id", "idx_user_sessions_expires_at"} {
		var count int
		idxRows, err := client.QueryContext(ctx, `SELECT COUNT(*) FROM sqlite_master WHERE type = 'index' AND name = ?`, idx)
		require.NoError(t, err)
		require.True(t, idxRows.Next())
		require.NoError(t, idxRows.Scan(&count))
		require.NoError(t, idxRows.Close())
		require.Equal(t, 1, count, "expected session index %s", idx)
	}

	// Idempotent re-execution must succeed cleanly.
	require.NoError(t, EnsureAdditiveSchemaRevision(ctx, logger, client))
	require.NoError(t, EnsureSessionSchemaExtensions(ctx, logger, client))

	// Exercise SessionStore lifecycle.
	store := NewSessionStore(client)
	_, err = store.Upsert(ctx, &UserSessionRecord{
		RootTokenID: "root-1",
		UserID:      1,
		IP:          "192.0.2.1",
		UserAgent:   "Mozilla/5.0",
		DeviceLabel: "Chrome 132 · macOS",
		LoginMethod: "password",
		ExpiresAt:   9999999999,
	})
	require.NoError(t, err)
	_, err = store.Upsert(ctx, &UserSessionRecord{
		RootTokenID: "root-2",
		UserID:      1,
		IP:          "192.0.2.2",
		UserAgent:   "Safari",
		DeviceLabel: "Safari 18 · iOS",
		LoginMethod: "passkey",
		ExpiresAt:   9999999999,
	})
	require.NoError(t, err)

	active, err := store.ListActiveByUser(ctx, 1, 100)
	require.NoError(t, err)
	require.Len(t, active, 2)

	revoked, err := store.RevokeOthersForUser(ctx, 1, "root-1", 200)
	require.NoError(t, err)
	require.Len(t, revoked, 1)
	require.Equal(t, "root-2", revoked[0].RootTokenID)

	remaining, err := store.ListActiveByUser(ctx, 1, 200)
	require.NoError(t, err)
	require.Len(t, remaining, 1)
	require.Equal(t, "root-1", remaining[0].RootTokenID)

	// 2. Verify MySQL DDL emitted by EnsureSessionSchemaExtensions.
	var mysqlBuf bytes.Buffer
	mysqlDB := stdsql.OpenDB(&mysqlRecordConnector{buf: &mysqlBuf})
	defer mysqlDB.Close()
	entMySQL := ent.NewClient(ent.Driver(sql.OpenDB(dialect.MySQL, mysqlDB)))
	require.NoError(t, EnsureSessionSchemaExtensions(ctx, logger, entMySQL))
	mysqlDDL := mysqlBuf.String()
	require.Contains(t, mysqlDDL, "CREATE TABLE IF NOT EXISTS user_sessions")
	require.Contains(t, mysqlDDL, "idx_user_sessions_root_token_id")
	require.Contains(t, mysqlDDL, "idx_user_sessions_user_id")
	require.Contains(t, mysqlDDL, "ENGINE=InnoDB")

	// 3. Verify PostgreSQL DDL emitted by EnsureSessionSchemaExtensions.
	var pgBuf bytes.Buffer
	pgDB := stdsql.OpenDB(&mysqlRecordConnector{buf: &pgBuf})
	defer pgDB.Close()
	entPG := ent.NewClient(ent.Driver(sql.OpenDB(dialect.Postgres, pgDB)))
	require.NoError(t, EnsureSessionSchemaExtensions(ctx, logger, entPG))
	pgDDL := pgBuf.String()
	require.Contains(t, pgDDL, "CREATE TABLE IF NOT EXISTS user_sessions")
	require.Contains(t, pgDDL, "CREATE UNIQUE INDEX IF NOT EXISTS idx_user_sessions_root_token_id")
	require.Contains(t, pgDDL, "CREATE INDEX IF NOT EXISTS idx_user_sessions_user_id")
}

func TestMilestone10ACollaborationSchemaUpgradeAndDialects(t *testing.T) {
	ctx := context.Background()
	logger := logging.NewConsoleLogger(logging.LevelError)

	// 1. Upgrade SQLite DB already at milestone-9a -> milestone-10a.
	dbPath := filepath.Join(t.TempDir(), "m10a-upgrade.db")
	conn, err := stdsql.Open("sqlite3", dbPath)
	require.NoError(t, err)
	bootstrap := []string{
		`CREATE TABLE settings (id integer PRIMARY KEY AUTOINCREMENT, created_at datetime NOT NULL, updated_at datetime NOT NULL, deleted_at datetime NULL, name text NOT NULL UNIQUE, value text NULL)`,
		`CREATE TABLE users (id integer PRIMARY KEY AUTOINCREMENT, email text NOT NULL DEFAULT '', nick text NOT NULL DEFAULT '')`,
		`INSERT INTO settings (created_at, updated_at, name, value) VALUES ('2026-01-01', '2026-01-01', 'db_version_4.3.0', 'installed')`,
		`INSERT INTO settings (created_at, updated_at, name, value) VALUES ('2026-01-01', '2026-01-01', 'hash_id_salt', 'example-salt')`,
		`INSERT INTO settings (created_at, updated_at, name, value) VALUES ('2026-01-01', '2026-01-01', 'secret_key', 'example-secret')`,
		`INSERT INTO settings (created_at, updated_at, name, value) VALUES ('2026-01-01', '2026-01-01', 'siteID', 'example-site-id')`,
		`INSERT INTO settings (created_at, updated_at, name, value) VALUES ('2026-01-01', '2026-01-01', 'app_schema_revision', 'milestone-9a')`,
	}
	for _, s := range bootstrap {
		_, err := conn.ExecContext(ctx, s)
		require.NoError(t, err)
	}
	require.NoError(t, conn.Close())

	client, err := NewRawEntClient(logger, extSQLiteConfig{database: conf.Database{Type: conf.SQLiteDB, DBFile: dbPath}})
	require.NoError(t, err)
	defer client.Close()

	require.NoError(t, EnsureAdditiveSchemaRevision(ctx, logger, client))

	var revVal string
	require.NoError(t, scanSingleString(ctx, client, `SELECT value FROM settings WHERE name = ?`, &revVal, SchemaRevisionSettingName))
	require.Equal(t, CurrentSchemaRevision, revVal)

	for _, tbl := range []string{"file_comments", "space_activities", "share_picks"} {
		var count int
		rows, err := client.QueryContext(ctx, `SELECT COUNT(*) FROM sqlite_master WHERE type = 'table' AND name = ?`, tbl)
		require.NoError(t, err)
		require.True(t, rows.Next())
		require.NoError(t, rows.Scan(&count))
		require.NoError(t, rows.Close())
		require.Equal(t, 1, count, "expected table %s", tbl)
	}

	// Idempotent re-execution must succeed cleanly.
	require.NoError(t, EnsureAdditiveSchemaRevision(ctx, logger, client))
	require.NoError(t, EnsureCollaborationSchemaExtensions(ctx, logger, client))

	// Exercise CollaborationStore CRUD lifecycle.
	store := NewCollaborationStore(client)
	ts := 42.5
	cmt, err := store.CreateComment(ctx, &FileCommentRecord{
		FileID:       10,
		SpaceID:      2,
		AuthorID:     1,
		AuthorName:   "Alice",
		Body:         "Check transition here",
		TimestampSec: &ts,
	})
	require.NoError(t, err)
	reply, err := store.CreateComment(ctx, &FileCommentRecord{
		FileID:     10,
		SpaceID:    2,
		ParentID:   cmt.ID,
		AuthorID:   2,
		AuthorName: "Bob",
		Body:       "Updated cut!",
	})
	require.NoError(t, err)
	list, err := store.ListFileComments(ctx, 10)
	require.NoError(t, err)
	require.Len(t, list, 2)
	require.Equal(t, cmt.ID, reply.ParentID)

	resolved, err := store.SetCommentResolved(ctx, 10, cmt.ID, true, 1, 500)
	require.NoError(t, err)
	require.Equal(t, int64(500), resolved.ResolvedAt)
	require.NoError(t, store.SoftDeleteComment(ctx, 10, cmt.ID, 600))
	afterDel, err := store.ListFileComments(ctx, 10)
	require.NoError(t, err)
	require.Empty(t, afterDel)

	_, err = store.RecordSpaceActivity(ctx, &SpaceActivityRecord{
		SpaceID:      2,
		ActorID:      1,
		ActorName:    "Alice",
		Action:       SpaceActivityUpload,
		TargetName:   "demo.mp4",
		TargetPath:   "/demo.mp4",
		MetadataJSON: `{"size":1024}`,
	})
	require.NoError(t, err)
	acts, pg, err := store.ListSpaceActivities(ctx, 2, SpaceActivityUpload, 1, 20)
	require.NoError(t, err)
	require.Len(t, acts, 1)
	require.Equal(t, 1, pg.TotalItems)

	pick, err := store.UpsertSharePick(ctx, &SharePickRecord{
		ShareID:   5,
		FileID:    10,
		FileName:  "cover.jpg",
		GuestKey:  "g_abc",
		GuestName: "Client A",
		Note:      "Favorite hero",
	})
	require.NoError(t, err)
	pick2, err := store.UpsertSharePick(ctx, &SharePickRecord{
		ShareID:   5,
		FileID:    10,
		FileName:  "cover.jpg",
		GuestKey:  "g_abc",
		GuestName: "Client A",
		Note:      "Approved for print",
	})
	require.NoError(t, err)
	require.Equal(t, pick.ID, pick2.ID)
	require.Equal(t, "Approved for print", pick2.Note)
	picks, err := store.ListSharePicks(ctx, 5)
	require.NoError(t, err)
	require.Len(t, picks, 1)
	require.NoError(t, store.DeleteSharePick(ctx, 5, 10, "g_abc"))
	picks, err = store.ListSharePicks(ctx, 5)
	require.NoError(t, err)
	require.Empty(t, picks)

	// 2. Verify MySQL DDL emitted by EnsureCollaborationSchemaExtensions.
	var mysqlBuf bytes.Buffer
	mysqlDB := stdsql.OpenDB(&mysqlRecordConnector{buf: &mysqlBuf})
	defer mysqlDB.Close()
	entMySQL := ent.NewClient(ent.Driver(sql.OpenDB(dialect.MySQL, mysqlDB)))
	require.NoError(t, EnsureCollaborationSchemaExtensions(ctx, logger, entMySQL))
	mysqlDDL := mysqlBuf.String()
	require.Contains(t, mysqlDDL, "CREATE TABLE IF NOT EXISTS file_comments")
	require.Contains(t, mysqlDDL, "CREATE TABLE IF NOT EXISTS space_activities")
	require.Contains(t, mysqlDDL, "CREATE TABLE IF NOT EXISTS share_picks")
	require.Contains(t, mysqlDDL, "idx_share_picks_unique")
	require.Contains(t, mysqlDDL, "ENGINE=InnoDB")

	// 3. Verify PostgreSQL DDL emitted by EnsureCollaborationSchemaExtensions.
	var pgBuf bytes.Buffer
	pgDB := stdsql.OpenDB(&mysqlRecordConnector{buf: &pgBuf})
	defer pgDB.Close()
	entPG := ent.NewClient(ent.Driver(sql.OpenDB(dialect.Postgres, pgDB)))
	require.NoError(t, EnsureCollaborationSchemaExtensions(ctx, logger, entPG))
	pgDDL := pgBuf.String()
	require.Contains(t, pgDDL, "CREATE TABLE IF NOT EXISTS file_comments")
	require.Contains(t, pgDDL, "CREATE TABLE IF NOT EXISTS space_activities")
	require.Contains(t, pgDDL, "CREATE TABLE IF NOT EXISTS share_picks")
	require.Contains(t, pgDDL, "CREATE UNIQUE INDEX IF NOT EXISTS idx_share_picks_unique")
	require.Contains(t, pgDDL, "CREATE INDEX IF NOT EXISTS idx_space_activities_space_created")
}

func TestMilestone11ALifecycleSchemaUpgradeAndDialects(t *testing.T) {
	ctx := context.Background()
	logger := logging.NewConsoleLogger(logging.LevelError)

	// 1. Upgrade SQLite DB already at milestone-10a -> milestone-11a.
	dbPath := filepath.Join(t.TempDir(), "m11a-upgrade.db")
	conn, err := stdsql.Open("sqlite3", dbPath)
	require.NoError(t, err)
	bootstrap := []string{
		`CREATE TABLE settings (id integer PRIMARY KEY AUTOINCREMENT, created_at datetime NOT NULL, updated_at datetime NOT NULL, deleted_at datetime NULL, name text NOT NULL UNIQUE, value text NULL)`,
		`CREATE TABLE users (id integer PRIMARY KEY AUTOINCREMENT, email text NOT NULL DEFAULT '', nick text NOT NULL DEFAULT '')`,
		`INSERT INTO settings (created_at, updated_at, name, value) VALUES ('2026-01-01', '2026-01-01', 'db_version_4.3.0', 'installed')`,
		`INSERT INTO settings (created_at, updated_at, name, value) VALUES ('2026-01-01', '2026-01-01', 'hash_id_salt', 'example-salt')`,
		`INSERT INTO settings (created_at, updated_at, name, value) VALUES ('2026-01-01', '2026-01-01', 'secret_key', 'example-secret')`,
		`INSERT INTO settings (created_at, updated_at, name, value) VALUES ('2026-01-01', '2026-01-01', 'siteID', 'example-site-id')`,
		`INSERT INTO settings (created_at, updated_at, name, value) VALUES ('2026-01-01', '2026-01-01', 'app_schema_revision', 'milestone-10a')`,
	}
	for _, s := range bootstrap {
		_, err := conn.ExecContext(ctx, s)
		require.NoError(t, err)
	}
	require.NoError(t, conn.Close())

	client, err := NewRawEntClient(logger, extSQLiteConfig{database: conf.Database{Type: conf.SQLiteDB, DBFile: dbPath}})
	require.NoError(t, err)
	defer client.Close()

	require.NoError(t, EnsureAdditiveSchemaRevision(ctx, logger, client))

	var revVal string
	require.NoError(t, scanSingleString(ctx, client, `SELECT value FROM settings WHERE name = ?`, &revVal, SchemaRevisionSettingName))
	require.Equal(t, "milestone-11a", revVal)

	for _, tbl := range []string{"lifecycle_policies", "lifecycle_runs"} {
		var count int
		rows, err := client.QueryContext(ctx, `SELECT COUNT(*) FROM sqlite_master WHERE type = 'table' AND name = ?`, tbl)
		require.NoError(t, err)
		require.True(t, rows.Next())
		require.NoError(t, rows.Scan(&count))
		require.NoError(t, rows.Close())
		require.Equal(t, 1, count, "expected table %s", tbl)
	}

	// Idempotent re-execution must succeed cleanly.
	require.NoError(t, EnsureAdditiveSchemaRevision(ctx, logger, client))
	require.NoError(t, EnsureLifecycleSchemaExtensions(ctx, logger, client))

	// Exercise LifecycleStore CRUD lifecycle.
	store := NewLifecycleStore(client)
	pol, err := store.CreatePolicy(ctx, &LifecyclePolicyRecord{
		Name:         "Clean old trash",
		Enabled:      false,
		RuleType:     LifecycleRuleTrashCleanup,
		ScheduleCron: "0 3 * * *",
		FilterJSON:   `{"older_than_days":30}`,
	})
	require.NoError(t, err)
	require.Equal(t, "Clean old trash", pol.Name)
	require.False(t, pol.Enabled)

	pol.Enabled = true
	updated, err := store.UpdatePolicy(ctx, pol)
	require.NoError(t, err)
	require.True(t, updated.Enabled)

	listed, err := store.ListPolicies(ctx)
	require.NoError(t, err)
	require.Len(t, listed, 1)

	run, err := store.CreateRun(ctx, &LifecycleRunRecord{
		PolicyID:    pol.ID,
		PolicyName:  pol.Name,
		RuleType:    pol.RuleType,
		DryRun:      true,
		Status:      LifecycleRunStatusRunning,
		SummaryJSON: `{"samples":[]}`,
		TriggeredBy: 1,
	})
	require.NoError(t, err)
	run.Status = LifecycleRunStatusCompleted
	run.MatchedCount = 3
	run.AffectedCount = 0
	run.ReclaimedBytes = 4096
	_, err = store.FinishRun(ctx, run)
	require.NoError(t, err)

	runs, total, err := store.ListRuns(ctx, pol.ID, 1, 10)
	require.NoError(t, err)
	require.Equal(t, int64(1), total)
	require.Len(t, runs, 1)
	require.True(t, runs[0].DryRun)

	stats, err := store.GetStats(ctx)
	require.NoError(t, err)
	require.Equal(t, int64(1), stats.TotalPolicies)
	require.Equal(t, int64(1), stats.EnabledPolicies)
	require.Equal(t, int64(1), stats.TotalRuns)
	require.Equal(t, int64(0), stats.ReclaimedBytes) // dry-run must not count as reclaimed

	require.NoError(t, store.DeletePolicy(ctx, pol.ID))
	afterDel, err := store.ListPolicies(ctx)
	require.NoError(t, err)
	require.Empty(t, afterDel)

	// 2. Verify MySQL/MariaDB DDL emitted by EnsureLifecycleSchemaExtensions.
	var mysqlBuf bytes.Buffer
	mysqlDB := stdsql.OpenDB(&mysqlRecordConnector{buf: &mysqlBuf})
	defer mysqlDB.Close()
	entMySQL := ent.NewClient(ent.Driver(sql.OpenDB(dialect.MySQL, mysqlDB)))
	require.NoError(t, EnsureLifecycleSchemaExtensions(ctx, logger, entMySQL))
	mysqlDDL := mysqlBuf.String()
	require.Contains(t, mysqlDDL, "CREATE TABLE IF NOT EXISTS lifecycle_policies")
	require.Contains(t, mysqlDDL, "CREATE TABLE IF NOT EXISTS lifecycle_runs")
	require.Contains(t, mysqlDDL, "ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_unicode_ci")

	// 3. Verify PostgreSQL DDL emitted by EnsureLifecycleSchemaExtensions.
	var pgBuf bytes.Buffer
	pgDB := stdsql.OpenDB(&mysqlRecordConnector{buf: &pgBuf})
	defer pgDB.Close()
	entPG := ent.NewClient(ent.Driver(sql.OpenDB(dialect.Postgres, pgDB)))
	require.NoError(t, EnsureLifecycleSchemaExtensions(ctx, logger, entPG))
	pgDDL := pgBuf.String()
	require.Contains(t, pgDDL, "CREATE TABLE IF NOT EXISTS lifecycle_policies")
	require.Contains(t, pgDDL, "CREATE TABLE IF NOT EXISTS lifecycle_runs")
	require.Contains(t, pgDDL, "CREATE INDEX IF NOT EXISTS idx_lifecycle_runs_policy_started")
}

func TestMySQLEnsureSearchSchemaExtensionsIdempotent(t *testing.T) {
	ctx := context.Background()
	logger := logging.NewConsoleLogger(logging.LevelError)

	// 1. When idx_file_search_fulltext is missing, create standard InnoDB FULLTEXT without ngram parser.
	var missingBuf bytes.Buffer
	missingDB := stdsql.OpenDB(&mysqlStatsConnector{buf: &missingBuf, indexExists: false})
	defer missingDB.Close()
	entMissing := ent.NewClient(ent.Driver(sql.OpenDB(dialect.MySQL, missingDB)))
	require.NoError(t, EnsureSearchSchemaExtensions(ctx, logger, entMissing))
	ddl := missingBuf.String()
	require.Contains(t, ddl, "ALTER TABLE `file_search_indexes` ADD FULLTEXT INDEX `idx_file_search_fulltext` (`file_name`, `content_text`)")
	require.NotContains(t, strings.ToLower(ddl), "ngram")

	// 2. When idx_file_search_fulltext already exists, no ALTER TABLE is issued.
	var existingBuf bytes.Buffer
	existingDB := stdsql.OpenDB(&mysqlStatsConnector{buf: &existingBuf, indexExists: true})
	defer existingDB.Close()
	entExisting := ent.NewClient(ent.Driver(sql.OpenDB(dialect.MySQL, existingDB)))
	require.NoError(t, EnsureSearchSchemaExtensions(ctx, logger, entExisting))
	require.NotContains(t, existingBuf.String(), "ALTER TABLE")
}

func scanSingleString(ctx context.Context, client interface {
	QueryContext(context.Context, string, ...any) (*stdsql.Rows, error)
}, query string, dst *string, args ...any) error {
	rows, err := client.QueryContext(ctx, query, args...)
	if err != nil {
		return err
	}
	defer rows.Close()
	if !rows.Next() {
		return stdsql.ErrNoRows
	}
	return rows.Scan(dst)
}

func readExplainPlan(t *testing.T, ctx context.Context, client interface {
	QueryContext(context.Context, string, ...any) (*stdsql.Rows, error)
}, query string) string {
	t.Helper()
	rows, err := client.QueryContext(ctx, query)
	require.NoError(t, err)
	defer rows.Close()
	var lines []string
	for rows.Next() {
		var id, parent, notused int
		var detail string
		require.NoError(t, rows.Scan(&id, &parent, &notused, &detail))
		lines = append(lines, detail)
	}
	require.NoError(t, rows.Err())
	return strings.Join(lines, " | ")
}
