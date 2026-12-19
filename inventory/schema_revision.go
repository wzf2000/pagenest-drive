package inventory

import (
	"context"
	"fmt"
	"strings"

	"entgo.io/ent/dialect"
	"github.com/wzf2000/pagenest-drive/ent"
	"github.com/wzf2000/pagenest-drive/ent/setting"
	"github.com/wzf2000/pagenest-drive/pkg/logging"
)

const (
	// SchemaRevisionSettingName stores the application's additive schema revision
	// without colliding with stock `db_version_*` validation keys.
	SchemaRevisionSettingName = "app_schema_revision"
	// CurrentSchemaRevision tracks the Milestone 11A additive lifecycle governance tables & indexes.
	CurrentSchemaRevision = "milestone-11a"

	// SQLiteFTS5TableName is the virtual FTS5 table mirroring file_search_indexes on SQLite.
	SQLiteFTS5TableName = "file_search_fts"
	// MySQLFullTextIndexName is the InnoDB FULLTEXT index on file_search_indexes for MariaDB/MySQL.
	MySQLFullTextIndexName = "idx_file_search_fulltext"
)

// EnsureAdditiveSchemaRevision applies idempotent additive schema updates on
// an already-validated existing database when app_schema_revision is behind.
func EnsureAdditiveSchemaRevision(ctx context.Context, l logging.Logger, client *ent.Client) error {
	upgradeNeeded, err := needsSchemaRevisionUpgrade(ctx, client)
	if err != nil {
		return fmt.Errorf("inspect database schema revision: %w", err)
	}
	if !upgradeNeeded {
		return nil
	}
	return applyAdditiveSchemaRevision(l, client, ctx)
}

func needsSchemaRevisionUpgrade(ctx context.Context, client *ent.Client) (bool, error) {
	s, err := client.Setting.Query().
		Where(setting.Name(SchemaRevisionSettingName)).
		Only(ctx)
	if err != nil {
		if ent.IsNotFound(err) {
			return true, nil
		}
		return false, err
	}
	return s.Value != CurrentSchemaRevision, nil
}

func applyAdditiveSchemaRevision(l logging.Logger, client *ent.Client, ctx context.Context) error {
	if err := client.Schema.Create(ctx); err != nil {
		return fmt.Errorf("apply additive schema updates: %w", err)
	}
	if err := EnsureAllSchemaExtensions(ctx, l, client); err != nil {
		return err
	}
	if err := recordSchemaRevision(ctx, client); err != nil {
		return fmt.Errorf("record schema revision: %w", err)
	}
	l.Info("Applied additive database schema revision %q.", CurrentSchemaRevision)
	return nil
}

// EnsureAllSchemaExtensions idempotently provisions dialect-specific additive tables
// and search indexes for fresh installations and additive schema upgrades alike.
func EnsureAllSchemaExtensions(ctx context.Context, l logging.Logger, client *ent.Client) error {
	if err := EnsureSearchSchemaExtensions(ctx, l, client); err != nil {
		return fmt.Errorf("apply search schema extensions: %w", err)
	}
	if err := EnsureReadingSchemaExtensions(ctx, l, client); err != nil {
		return fmt.Errorf("apply reading schema extensions: %w", err)
	}
	if err := EnsureFilingRulesSchemaExtensions(ctx, l, client); err != nil {
		return fmt.Errorf("apply filing rules schema extensions: %w", err)
	}
	if err := EnsureVaultSchemaExtensions(ctx, l, client); err != nil {
		return fmt.Errorf("apply vault schema extensions: %w", err)
	}
	if err := EnsureSessionSchemaExtensions(ctx, l, client); err != nil {
		return fmt.Errorf("apply session schema extensions: %w", err)
	}
	if err := EnsureCollaborationSchemaExtensions(ctx, l, client); err != nil {
		return fmt.Errorf("apply collaboration schema extensions: %w", err)
	}
	if err := EnsureLifecycleSchemaExtensions(ctx, l, client); err != nil {
		return fmt.Errorf("apply lifecycle schema extensions: %w", err)
	}
	return nil
}

// EnsureSearchSchemaExtensions idempotently provisions dialect-specific full-text
// search structures without relying on optional plugins such as MySQL ngram.
func EnsureSearchSchemaExtensions(ctx context.Context, l logging.Logger, client *ent.Client) error {
	switch client.Dialect() {
	case dialect.SQLite:
		_, err := client.ExecContext(
			ctx,
			`CREATE VIRTUAL TABLE IF NOT EXISTS file_search_fts USING fts5(file_id UNINDEXED, owner_id UNINDEXED, file_name, content_text, tokenize='unicode61')`,
		)
		if err != nil {
			msg := strings.ToLower(err.Error())
			if strings.Contains(msg, "no such module") || strings.Contains(msg, "fts5") {
				if l != nil {
					l.Warning("SQLite FTS5 module is unavailable (%s); full-text search will fall back to SQL matching.", err)
				}
				return nil
			}
			return fmt.Errorf("create sqlite fts5 virtual table: %w", err)
		}
		return nil

	case dialect.MySQL:
		hasIdx, err := hasMySQLFullTextIndex(ctx, client)
		if err != nil {
			return fmt.Errorf("inspect mysql fulltext index: %w", err)
		}
		if hasIdx {
			return nil
		}
		// MariaDB 11.4 does not ship the MySQL ngram plugin by default; create standard InnoDB FULLTEXT.
		if _, err := client.ExecContext(
			ctx,
			"ALTER TABLE `file_search_indexes` ADD FULLTEXT INDEX `"+MySQLFullTextIndexName+"` (`file_name`, `content_text`)",
		); err != nil {
			return fmt.Errorf("create mysql fulltext index: %w", err)
		}
		return nil

	default:
		return nil
	}
}

func hasMySQLFullTextIndex(ctx context.Context, client *ent.Client) (bool, error) {
	rows, err := client.QueryContext(
		ctx,
		`SELECT COUNT(*) FROM information_schema.STATISTICS WHERE TABLE_SCHEMA = DATABASE() AND TABLE_NAME = 'file_search_indexes' AND INDEX_NAME = ?`,
		MySQLFullTextIndexName,
	)
	if err != nil {
		return false, err
	}
	defer rows.Close()
	if !rows.Next() {
		return false, rows.Err()
	}
	var count int
	if err := rows.Scan(&count); err != nil {
		return false, err
	}
	return count > 0, rows.Err()
}

func recordSchemaRevision(ctx context.Context, client *ent.Client) error {
	existing, err := client.Setting.Query().
		Where(setting.Name(SchemaRevisionSettingName)).
		Only(ctx)
	if err != nil {
		if ent.IsNotFound(err) {
			return client.Setting.Create().
				SetName(SchemaRevisionSettingName).
				SetValue(CurrentSchemaRevision).
				Exec(ctx)
		}
		return err
	}
	if existing.Value == CurrentSchemaRevision {
		return nil
	}
	return client.Setting.UpdateOneID(existing.ID).
		SetValue(CurrentSchemaRevision).
		Exec(ctx)
}
