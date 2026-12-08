package reloadretention

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
)

type Dialect string

const (
	SQLite  Dialect = "sqlite"
	MariaDB Dialect = "mariadb"
)

var (
	ErrDialect        = errors.New("unsupported upload retention SQL dialect")
	ErrSchemaMissing  = errors.New("upload retention schema is not installed")
	ErrSchemaMismatch = errors.New("upload retention schema is incompatible")
)

const (
	dueIndex     = table + "_due"
	entityIndex  = table + "_entity"
	locatorIndex = table + "_locator"
)

// The companion has no foreign-key cascade, mutable state, or client
// credentials. Its unique entity/locator reservations are intentionally
// independent of deleting a business row or expiring a cache key.
const fieldsSQL = ` (
	session_key VARCHAR(64) NOT NULL PRIMARY KEY,
	binding_key VARCHAR(64) NOT NULL,
	locator_key VARCHAR(64) NOT NULL,
	owner_id BIGINT NOT NULL,
	file_id BIGINT NOT NULL,
	entity_id BIGINT NOT NULL,
	policy_id BIGINT NOT NULL,
	expires_unix BIGINT NOT NULL,
	total_bytes BIGINT NOT NULL,
	chunk_bytes BIGINT NOT NULL
`

// DDL returns only the additive statements for this versioned companion.
// SQLite's table and index are separate; MariaDB creates all indexes in
// the same InnoDB statement with raw byte comparisons for opaque hashes.
func DDL(dialect Dialect) ([]string, error) {
	create := "CREATE TABLE IF NOT EXISTS " + table
	switch dialect {
	case SQLite:
		return []string{
			create + fieldsSQL + ", UNIQUE (entity_id), UNIQUE (locator_key))",
			"CREATE INDEX IF NOT EXISTS " + dueIndex + " ON " + table + " (expires_unix, session_key)",
		}, nil
	case MariaDB:
		return []string{create + strings.ReplaceAll(fieldsSQL, "VARCHAR(", "VARBINARY(") +
			", UNIQUE KEY " + entityIndex + " (entity_id), UNIQUE KEY " + locatorIndex + " (locator_key), KEY " +
			dueIndex + " (expires_unix, session_key)) ENGINE=InnoDB"}, nil
	default:
		return nil, ErrDialect
	}
}

type catalog struct{ table, due bool }

// VerifySchema is a read-only structural check, not proof of data integrity,
// engine durability settings, or global catalog visibility. The application
// must control its connection pool, disallow concurrent DDL and prohibit
// temporary names shadowing either journal while using the pool.
func VerifySchema(ctx context.Context, db Queryer, dialect Dialect) error {
	ddl, err := DDL(dialect)
	if err != nil {
		return err
	}
	c, err := inspectSchema(ctx, db, dialect, ddl)
	if err != nil {
		return err
	}
	if !c.table || !c.due {
		return ErrSchemaMissing
	}
	return nil
}

// ProvisionSchema is only for explicit migration under exclusive schema
// ownership, never a fallback from a request. It does not query or modify
// v1 rows or other objects. It refuses incompatible existing schema. A
// prior partial SQLite install can add its missing index after validation.
func ProvisionSchema(ctx context.Context, db Database, dialect Dialect) error {
	ddl, err := DDL(dialect)
	if err != nil {
		return err
	}
	c, err := inspectSchema(ctx, db, dialect, ddl)
	if err != nil {
		return err
	}
	if c.table && c.due {
		return nil
	}
	if !c.table {
		if _, err := db.ExecContext(ctx, ddl[0]); err != nil {
			return fmt.Errorf("create upload retention table: %w", err)
		}
	}
	if dialect == SQLite && !c.due {
		if _, err := db.ExecContext(ctx, ddl[1]); err != nil {
			return fmt.Errorf("create upload retention due index: %w", err)
		}
	}
	return VerifySchema(ctx, db, dialect)
}

func inspectSchema(ctx context.Context, db Queryer, dialect Dialect, ddl []string) (catalog, error) {
	if ctx == nil || nilCapability(db) {
		return catalog{}, ErrCapability
	}
	var c catalog
	var err error
	if dialect == SQLite {
		c, err = inspectSQLite(ctx, db, ddl)
	} else {
		c, err = inspectMaria(ctx, db)
	}
	if err != nil {
		return catalog{}, fmt.Errorf("inspect upload retention schema: %w", err)
	}
	return c, nil
}

func eachRow(ctx context.Context, db Queryer, query string, args []any, visit func(*sql.Rows) error) error {
	rows, err := db.QueryContext(ctx, query, args...)
	if err != nil {
		return err
	}
	if rows == nil {
		return ErrSchemaMismatch
	}
	defer rows.Close()
	for rows.Next() {
		if err := visit(rows); err != nil {
			return err
		}
	}
	return rows.Err()
}

func oneRow(ctx context.Context, db Queryer, query string, args []any, dest ...any) error {
	seen := false
	err := eachRow(ctx, db, query, args, func(rows *sql.Rows) error {
		if seen {
			return ErrSchemaMismatch
		}
		seen = true
		return rows.Scan(dest...)
	})
	if err == nil && !seen {
		return sql.ErrNoRows
	}
	return err
}

func normalizedSQLiteDDL(s string) string {
	return strings.Replace(strings.ToUpper(strings.Join(strings.Fields(s), " ")), " IF NOT EXISTS ", " ", 1)
}

func inspectSQLite(ctx context.Context, db Queryer, ddl []string) (catalog, error) {
	return inspectSQLiteNamed(ctx, db, ddl, table, dueIndex)
}

func inspectSQLiteNamed(ctx context.Context, db Queryer, ddl []string, tableName, indexName string) (catalog, error) {
	names := []any{tableName, indexName, tableName}
	var shadows int
	err := oneRow(ctx, db, "SELECT COUNT(*) FROM temp.sqlite_schema WHERE name=? COLLATE NOCASE OR name=? COLLATE NOCASE OR tbl_name=? COLLATE NOCASE", names, &shadows)
	if err != nil || shadows != 0 {
		return catalog{}, errors.Join(err, ErrSchemaMismatch)
	}
	var c catalog
	implicit := 0
	err = eachRow(ctx, db, "SELECT type,name,tbl_name,sql FROM main.sqlite_schema WHERE name=? COLLATE NOCASE OR name=? COLLATE NOCASE OR tbl_name=? COLLATE NOCASE",
		names, func(rows *sql.Rows) error {
			var kind, name, owner string
			var create sql.NullString
			if err := rows.Scan(&kind, &name, &owner, &create); err != nil {
				return err
			}
			switch {
			case kind == "table" && name == tableName && owner == tableName && create.Valid && !c.table &&
				normalizedSQLiteDDL(create.String) == normalizedSQLiteDDL(ddl[0]):
				c.table = true
			case kind == "index" && name == indexName && owner == tableName && create.Valid && !c.due &&
				normalizedSQLiteDDL(create.String) == normalizedSQLiteDDL(ddl[1]):
				c.due = true
			case kind == "index" && owner == tableName && !create.Valid && strings.HasPrefix(name, "sqlite_autoindex_"+tableName+"_"):
				implicit++
			default:
				return ErrSchemaMismatch
			}
			return nil
		})
	if err != nil {
		return catalog{}, err
	}
	if c.table && implicit != 3 || !c.table && (c.due || implicit != 0) {
		return catalog{}, ErrSchemaMismatch
	}
	return c, nil
}

func inspectMaria(ctx context.Context, db Queryer) (catalog, error) {
	return inspectMariaNamed(ctx, db, table, registrationFields, map[indexPart]bool{
		{"PRIMARY", "session_key", 0, 1}:    true,
		{entityIndex, "entity_id", 0, 1}:    true,
		{locatorIndex, "locator_key", 0, 1}: true,
		{dueIndex, "expires_unix", 1, 1}:    true,
		{dueIndex, "session_key", 1, 2}:     true,
	})
}

func inspectMariaNamed(ctx context.Context, db Queryer, tableName, fields string, indexes map[indexPart]bool) (catalog, error) {
	var database sql.NullString
	if err := oneRow(ctx, db, "SELECT DATABASE()", nil, &database); err != nil {
		return catalog{}, err
	}
	if !database.Valid || database.String == "" {
		return catalog{}, ErrCapability
	}
	args := []any{database.String, tableName}
	filter := " WHERE BINARY TABLE_SCHEMA=? AND BINARY TABLE_NAME=?"
	var name, kind string
	var engine sql.NullString
	err := oneRow(ctx, db, "SELECT TABLE_NAME,TABLE_TYPE,ENGINE FROM information_schema.TABLES"+filter, args, &name, &kind, &engine)
	if errors.Is(err, sql.ErrNoRows) {
		return catalog{}, nil
	}
	if err != nil {
		return catalog{}, err
	}
	if name != tableName || kind != "BASE TABLE" || !engine.Valid || !strings.EqualFold(engine.String, "InnoDB") {
		return catalog{}, ErrSchemaMismatch
	}
	var create string
	if err := oneRow(ctx, db, "SHOW CREATE TABLE "+tableName, nil, &name, &create); err != nil {
		return catalog{}, err
	}
	if name != tableName || !strings.HasPrefix(strings.ToUpper(create), "CREATE TABLE ") {
		return catalog{}, ErrSchemaMismatch
	}
	if err := inspectMariaColumns(ctx, db, filter, args, fields); err != nil {
		return catalog{}, err
	}
	if err := inspectMariaIndexes(ctx, db, filter, args, indexes); err != nil {
		return catalog{}, err
	}
	var otherConstraints, triggers int
	err = oneRow(ctx, db,
		"SELECT (SELECT COUNT(*) FROM information_schema.TABLE_CONSTRAINTS"+filter+
			" AND CONSTRAINT_TYPE NOT IN ('PRIMARY KEY','UNIQUE')), "+
			"(SELECT COUNT(*) FROM information_schema.TRIGGERS WHERE BINARY EVENT_OBJECT_SCHEMA=? AND BINARY EVENT_OBJECT_TABLE=?)",
		[]any{args[0], args[1], args[0], args[1]}, &otherConstraints, &triggers)
	if err != nil || otherConstraints != 0 || triggers != 0 {
		return catalog{}, errors.Join(err, ErrSchemaMismatch)
	}
	return catalog{true, true}, nil
}

func inspectMariaColumns(ctx context.Context, db Queryer, filter string, args []any, fields string) error {
	wantNames := strings.Split(fields, ",")
	i := 0
	err := eachRow(ctx, db, "SELECT COLUMN_NAME,COLUMN_TYPE,IS_NULLABLE,COLUMN_DEFAULT,EXTRA,COLLATION_NAME FROM information_schema.COLUMNS"+
		filter+" ORDER BY ORDINAL_POSITION", args, func(rows *sql.Rows) error {
		var name, kind, nullable, extra string
		var defaultValue, collation sql.NullString
		if err := rows.Scan(&name, &kind, &nullable, &defaultValue, &extra, &collation); err != nil {
			return err
		}
		kind = strings.ToLower(kind)
		byteString := i < 3 || name == "epoch_key" || name == "physical_identity_key"
		compatibleType := byteString && kind == "varbinary(64)" || !byteString && (kind == "bigint" || kind == "bigint(20)")
		compatibleNull := name == "done_unix" && nullable == "YES" && (!defaultValue.Valid || defaultValue.String == "NULL") ||
			name != "done_unix" && nullable == "NO" && !defaultValue.Valid
		if i >= len(wantNames) || name != wantNames[i] || !compatibleType || !compatibleNull || extra != "" || collation.Valid {
			return ErrSchemaMismatch
		}
		i++
		return nil
	})
	if err != nil {
		return err
	}
	if i != len(wantNames) {
		return ErrSchemaMismatch
	}
	return nil
}

type indexPart struct {
	name, column        string
	nonUnique, position int
}

func inspectMariaIndexes(ctx context.Context, db Queryer, filter string, args []any, want map[indexPart]bool) error {
	err := eachRow(ctx, db, "SELECT INDEX_NAME,COLUMN_NAME,NON_UNIQUE,SEQ_IN_INDEX,SUB_PART FROM information_schema.STATISTICS"+filter,
		args, func(rows *sql.Rows) error {
			var p indexPart
			var prefix sql.NullInt64
			if err := rows.Scan(&p.name, &p.column, &p.nonUnique, &p.position, &prefix); err != nil {
				return err
			}
			if !want[p] || prefix.Valid {
				return ErrSchemaMismatch
			}
			delete(want, p)
			return nil
		})
	if err != nil {
		return err
	}
	if len(want) != 0 {
		return ErrSchemaMismatch
	}
	return nil
}
