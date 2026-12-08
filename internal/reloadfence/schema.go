package uploadfence

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"reflect"
	"strings"
)

// SchemaDialect is chosen by the application from its authenticated database
// configuration. It is not inferred from errors or from a user request.
type SchemaDialect string

const (
	SchemaSQLite  SchemaDialect = "sqlite"
	SchemaMariaDB SchemaDialect = "mariadb"
	fenceTable                  = "upload_reload_fence_v1"
)

var (
	ErrSchemaMissing     = errors.New("upload recovery journal schema missing")
	ErrSchemaMismatch    = errors.New("upload recovery journal schema incompatible")
	ErrSchemaUnavailable = errors.New("upload recovery journal database capability unavailable")
	ErrSchemaDialect     = errors.New("unsupported upload recovery journal SQL dialect")
)

func schemaSQL(dialect SchemaDialect) (string, error) {
	switch dialect {
	case SchemaSQLite:
		return Schema, nil
	case SchemaMariaDB:
		// InnoDB is required for terminal journal and business writes to share
		// a transaction. VARBINARY makes opaque digests and state comparisons
		// byte-exact, including the distinguished empty operation marker.
		return strings.ReplaceAll(Schema, "VARCHAR(", "VARBINARY(") + " ENGINE=InnoDB", nil
	default:
		return "", ErrSchemaDialect
	}
}

// VerifySchemaAtStartup is inert when the feature is off. Enabled startup
// verifies an already-provisioned table; it never creates or repairs it.
func VerifySchemaAtStartup(ctx context.Context, db Database, dialect SchemaDialect, enabled bool) error {
	if !enabled {
		return nil
	}
	return VerifySchema(ctx, db, dialect)
}

// ProvisionSchema is for an explicit, single-writer additive migration, not
// startup fallback or requests. Existing compatible schema is a no-op;
// incompatible schema is never altered. MariaDB DDL is not a transaction
// with other schema operations. No rows or unrelated tables are changed.
func ProvisionSchema(ctx context.Context, db Database, dialect SchemaDialect) error {
	ddl, err := schemaSQL(dialect)
	if err != nil {
		return err
	}
	if err = VerifySchema(ctx, db, dialect); !errors.Is(err, ErrSchemaMissing) {
		return err
	}
	if _, err := db.ExecContext(ctx, ddl); err != nil {
		return fmt.Errorf("create upload recovery journal: %w", err)
	}
	return VerifySchema(ctx, db, dialect)
}

// VerifySchema applies read-only structural checks to the currently selected
// database. The caller must own the configured database and connection pool,
// prohibit shadow tables and concurrent DDL, and use durable engine settings.
// Catalog visibility (e.g. MariaDB's TRIGGER privilege) is limited by the DB
// account. This neither validates existing rows nor grants a writer lease.
func VerifySchema(ctx context.Context, db Database, dialect SchemaDialect) error {
	if _, err := schemaSQL(dialect); err != nil {
		return err
	}
	if db == nil || reflect.ValueOf(db).Kind() == reflect.Pointer && reflect.ValueOf(db).IsNil() {
		return ErrSchemaUnavailable
	}
	var err error
	switch dialect {
	case SchemaSQLite:
		err = verifySQLiteFenceSchema(ctx, db)
	case SchemaMariaDB:
		err = verifyMariaFenceSchema(ctx, db)
	}
	if err != nil {
		return fmt.Errorf("verify upload recovery journal: %w", err)
	}
	return nil
}

// schemaRow uses the minimal Database capability rather than requiring
// *sql.DB or QueryRowContext. Multiple metadata rows are always a refusal.
func schemaRow(ctx context.Context, db Database, query string, args []any, dest ...any) error {
	rows, err := db.QueryContext(ctx, query, args...)
	if err != nil {
		return err
	}
	defer rows.Close()
	if !rows.Next() {
		if err := rows.Err(); err != nil {
			return err
		}
		return sql.ErrNoRows
	}
	if err := rows.Scan(dest...); err != nil {
		return err
	}
	if rows.Next() {
		return ErrSchemaMismatch
	}
	return rows.Err()
}

func verifySQLiteFenceSchema(ctx context.Context, db Database) error {
	var shadows int
	if err := schemaRow(ctx, db, "SELECT COUNT(*) FROM temp.sqlite_schema WHERE name = ? COLLATE NOCASE",
		[]any{fenceTable}, &shadows); err != nil {
		return err
	}
	if shadows != 0 {
		return ErrSchemaMismatch
	}
	var name, kind string
	var ddl sql.NullString
	if err := schemaRow(ctx, db, "SELECT name, type, sql FROM main.sqlite_schema WHERE name = ? COLLATE NOCASE",
		[]any{fenceTable}, &name, &kind, &ddl); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return ErrSchemaMissing
		}
		return err
	}
	// SQLite canonicalizes the leading CREATE and omits IF NOT EXISTS in
	// sqlite_schema.sql. Requiring the remaining canonical DDL also rejects
	// enlarged shape, generated columns, implicit defaults and constraints.
	normalize := func(s string) string { return strings.ToUpper(strings.Join(strings.Fields(s), " ")) }
	expected := strings.Replace(normalize(Schema), "CREATE TABLE IF NOT EXISTS ", "CREATE TABLE ", 1)
	if name != fenceTable || kind != "table" || !ddl.Valid || normalize(ddl.String) != expected {
		return ErrSchemaMismatch
	}
	var extras int
	err := schemaRow(ctx, db, "SELECT COUNT(*) FROM main.sqlite_schema WHERE tbl_name = ? COLLATE NOCASE AND (type = 'trigger' OR (type = 'index' AND sql IS NOT NULL))",
		[]any{fenceTable}, &extras)
	if err != nil {
		return err
	}
	if extras != 0 {
		return ErrSchemaMismatch
	}
	var tempTriggers int
	if err := schemaRow(ctx, db, "SELECT COUNT(*) FROM temp.sqlite_schema WHERE tbl_name = ? COLLATE NOCASE AND type = 'trigger'",
		[]any{fenceTable}, &tempTriggers); err != nil {
		return err
	}
	if tempTriggers != 0 {
		return ErrSchemaMismatch
	}
	return nil
}

func verifyMariaFenceSchema(ctx context.Context, db Database) error {
	var selectedDatabase sql.NullString
	if err := schemaRow(ctx, db, "SELECT DATABASE()", nil, &selectedDatabase); err != nil {
		return err
	}
	if !selectedDatabase.Valid || selectedDatabase.String == "" {
		return ErrSchemaUnavailable
	}
	args := []any{selectedDatabase.String, fenceTable}
	var name, kind string
	var engine sql.NullString
	if err := schemaRow(ctx, db, "SELECT TABLE_NAME, TABLE_TYPE, ENGINE FROM information_schema.TABLES WHERE BINARY TABLE_SCHEMA = ? AND BINARY TABLE_NAME = ?",
		args, &name, &kind, &engine); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return ErrSchemaMissing
		}
		return err
	}
	if name != fenceTable || kind != "BASE TABLE" || !engine.Valid || !strings.EqualFold(engine.String, "InnoDB") {
		return ErrSchemaMismatch
	}
	var showName, ddl string
	if err := schemaRow(ctx, db, "SHOW CREATE TABLE upload_reload_fence_v1", nil, &showName, &ddl); err != nil {
		return err
	}
	// Resolve the live name too: information_schema alone may omit a
	// connection-local temporary table shadowing the permanent table.
	if showName != fenceTable || !strings.HasPrefix(strings.ToUpper(ddl), "CREATE TABLE ") {
		return ErrSchemaMismatch
	}
	if err := verifyMariaFenceColumns(ctx, db, args); err != nil {
		return err
	}
	var index, column string
	var nonUnique, position int
	var prefix sql.NullInt64
	if err := schemaRow(ctx, db, "SELECT INDEX_NAME, NON_UNIQUE, SEQ_IN_INDEX, COLUMN_NAME, SUB_PART FROM information_schema.STATISTICS WHERE BINARY TABLE_SCHEMA = ? AND BINARY TABLE_NAME = ?",
		args, &index, &nonUnique, &position, &column, &prefix); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return ErrSchemaMismatch
		}
		return err
	}
	if index != "PRIMARY" || nonUnique != 0 || position != 1 || column != "session_key" || prefix.Valid {
		return ErrSchemaMismatch
	}
	var constraints, triggers int
	if err := schemaRow(ctx, db, "SELECT (SELECT COUNT(*) FROM information_schema.TABLE_CONSTRAINTS WHERE BINARY TABLE_SCHEMA = ? AND BINARY TABLE_NAME = ? AND CONSTRAINT_TYPE <> 'PRIMARY KEY'), (SELECT COUNT(*) FROM information_schema.TRIGGERS WHERE BINARY EVENT_OBJECT_SCHEMA = ? AND BINARY EVENT_OBJECT_TABLE = ?)",
		[]any{args[0], args[1], args[0], args[1]}, &constraints, &triggers); err != nil {
		return err
	}
	if constraints != 0 || triggers != 0 {
		return ErrSchemaMismatch
	}
	return nil
}

func verifyMariaFenceColumns(ctx context.Context, db Database, args []any) error {
	rows, err := db.QueryContext(ctx, "SELECT COLUMN_NAME, COLUMN_TYPE, IS_NULLABLE, COLUMN_DEFAULT, EXTRA, COLLATION_NAME FROM information_schema.COLUMNS WHERE BINARY TABLE_SCHEMA = ? AND BINARY TABLE_NAME = ? ORDER BY ORDINAL_POSITION", args...)
	if err != nil {
		return err
	}
	defer rows.Close()
	expected := [...]struct{ name, kind string }{
		{"session_key", "varbinary(64)"}, {"binding_key", "varbinary(64)"}, {"epoch_key", "varbinary(64)"},
		{"operation_key", "varbinary(64)"}, {"fence_state", "varbinary(12)"}, {"next_index", "bigint"},
	}
	i := 0
	for rows.Next() {
		var name, kind, nullable, extra string
		var defaultValue, collation sql.NullString
		if err := rows.Scan(&name, &kind, &nullable, &defaultValue, &extra, &collation); err != nil {
			return err
		}
		if i == len(expected) {
			return ErrSchemaMismatch
		}
		kind = strings.ToLower(kind)
		want := expected[i]
		if name != want.name || !(kind == want.kind || want.kind == "bigint" && kind == "bigint(20)") ||
			nullable != "NO" || defaultValue.Valid || extra != "" || collation.Valid {
			return ErrSchemaMismatch
		}
		i++
	}
	if err := rows.Err(); err != nil {
		return err
	}
	if i != len(expected) {
		return ErrSchemaMismatch
	}
	return nil
}
