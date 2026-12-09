package inventory

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"reflect"
	"strings"

	"github.com/wzf2000/pagenest-drive/internal/reloadretention"
)

var (
	ErrReloadRetentionReferenceIndexesMissing  = errors.New("upload retention reference indexes are not installed")
	ErrReloadRetentionReferenceIndexConflict   = errors.New("upload retention reference index catalog is incompatible")
	ErrReloadRetentionReferenceIndexCapability = errors.New("upload retention reference index SQL capability unavailable")
)

const maxReloadReferenceMetadataRows = 8192

// ReloadRetentionMariaSourcePrefixChars must also bound the full retained
// UTF-8 source path after normalization, counting Unicode characters. The
// operator/runtime path gate supplies that guarantee; this verifier only
// attests to the index and does not read production paths or settings.
const ReloadRetentionMariaSourcePrefixChars = 191

type reloadReferenceIndexSpec struct {
	table, canonical string
	leading          []string
	mariaSource      bool
}

var reloadReferenceIndexes = [...]reloadReferenceIndexSpec{
	{"files", "ext_reload_retention_file_primary_v1", []string{"primary_entity"}, false},
	{"file_entities", "ext_reload_retention_entity_edge_v1", []string{"entity_id", "file_id"}, false},
	{"entities", "ext_reload_retention_source_v1", []string{"source"}, true},
}

// ReloadRetentionReferenceIndexDDL returns only the three explicit additive
// statements, without IF NOT EXISTS or any drop/replace behavior. Use the
// provisioner to avoid adding a named index if a correct equivalent exists.
func ReloadRetentionReferenceIndexDDL(dialect reloadretention.Dialect) ([]string, error) {
	if dialect != reloadretention.SQLite && dialect != reloadretention.MariaDB {
		return nil, reloadretention.ErrDialect
	}
	stmts := make([]string, 0, len(reloadReferenceIndexes))
	for _, spec := range reloadReferenceIndexes {
		keys := strings.Join(spec.leading, ", ")
		name := spec.canonical
		if dialect == reloadretention.SQLite {
			// SQLite binds the indexed table to the index's schema. Qualify
			// it so even a different pooled connection cannot target temp.
			name = "main." + name
		}
		if spec.mariaSource && dialect == reloadretention.MariaDB {
			keys = fmt.Sprintf("source(%d)", ReloadRetentionMariaSourcePrefixChars)
		}
		stmts = append(stmts, "CREATE INDEX "+name+" ON "+spec.table+" ("+keys+")")
	}
	return stmts, nil
}

// VerifyReloadRetentionReferenceIndexes is read-only, including on missing
// schema or catalog denial. For readiness use the worker's actual database
// and pool configuration. As with the other lifecycle catalog checks, the
// application must prohibit temporary shadows throughout the pool and
// serialize operator DDL; this is a bounded structural check, not a lease.
func VerifyReloadRetentionReferenceIndexes(ctx context.Context, db reloadretention.Queryer, dialect reloadretention.Dialect) error {
	missing, err := reloadReferenceIndexesMissing(ctx, db, dialect)
	if err != nil {
		return err
	}
	if len(missing) != 0 {
		return ErrReloadRetentionReferenceIndexesMissing
	}
	return nil
}

// ProvisionReloadRetentionReferenceIndexes is an operator action under
// exclusive schema control, not a startup fallback. MariaDB DDL implicitly
// commits, so do not pass an outer business transaction. No automatic repair
// of a conflicting canonical name is allowed. A retry checks partial progress.
func ProvisionReloadRetentionReferenceIndexes(ctx context.Context, db reloadretention.Database, dialect reloadretention.Dialect) error {
	if _, tx := db.(*sql.Tx); tx {
		return ErrReloadRetentionReferenceIndexCapability
	}
	missing, err := reloadReferenceIndexesMissing(ctx, db, dialect)
	if err != nil || len(missing) == 0 {
		return err
	}
	ddl, err := ReloadRetentionReferenceIndexDDL(dialect)
	if err != nil {
		return err
	}
	for _, i := range missing {
		if _, err := db.ExecContext(ctx, ddl[i]); err != nil {
			return fmt.Errorf("create upload retention reference index on %s: %w", reloadReferenceIndexes[i].table, err)
		}
	}
	return VerifyReloadRetentionReferenceIndexes(ctx, db, dialect)
}

type reloadReferenceIndexTerm struct {
	column string
	usable bool
}

type reloadReferenceIndexMetadata struct {
	terms   []reloadReferenceIndexTerm
	partial bool // SQLite only; Maria checks visible BTREE at each term.
}

func (m reloadReferenceIndexMetadata) leads(columns []string) bool {
	if m.partial || len(m.terms) < len(columns) {
		return false
	}
	for i, column := range columns {
		if !m.terms[i].usable || m.terms[i].column != column {
			return false
		}
	}
	return true
}

func reloadReferenceIndexesMissing(ctx context.Context, db reloadretention.Queryer, dialect reloadretention.Dialect) ([]int, error) {
	if dialect != reloadretention.SQLite && dialect != reloadretention.MariaDB {
		return nil, reloadretention.ErrDialect
	}
	if ctx == nil || db == nil || reflect.ValueOf(db).Kind() == reflect.Ptr && reflect.ValueOf(db).IsNil() {
		return nil, ErrReloadRetentionReferenceIndexCapability
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	var selected sql.NullString
	if dialect == reloadretention.MariaDB {
		if err := reloadReferenceIndexRow(ctx, db, "SELECT DATABASE()", nil, &selected); err != nil {
			return nil, fmt.Errorf("read upload retention reference index database: %w", err)
		}
		if !selected.Valid || selected.String == "" {
			return nil, ErrReloadRetentionReferenceIndexCapability
		}
	}
	var missing []int
	for i, spec := range reloadReferenceIndexes {
		var metadata map[string]reloadReferenceIndexMetadata
		var err error
		if dialect == reloadretention.SQLite {
			metadata, err = readReloadSQLiteReferenceIndexes(ctx, db, spec)
		} else {
			metadata, err = readReloadMariaReferenceIndexes(ctx, db, selected.String, spec)
		}
		if err != nil {
			return nil, fmt.Errorf("inspect upload retention reference indexes on %s: %w", spec.table, err)
		}
		match := false
		for name, index := range metadata {
			usable := index.leads(spec.leading)
			// A reserved name that is malformed is a collision, even if an
			// unrelated equivalent index elsewhere could serve the query.
			if strings.EqualFold(name, spec.canonical) && (name != spec.canonical || !usable) {
				return nil, ErrReloadRetentionReferenceIndexConflict
			}
			match = match || usable
		}
		if !match {
			missing = append(missing, i)
		}
	}
	return missing, nil
}

const reloadSQLiteReferenceIndexTerms = `SELECT i.name,i.partial,x.seqno,x.cid,x.name,x."desc",x.coll,x."key"
	FROM pragma_index_list(?, 'main') AS i JOIN pragma_index_xinfo(i.name, 'main') AS x
	ORDER BY i.name,x.seqno LIMIT ?`

func readReloadSQLiteReferenceIndexes(ctx context.Context, db reloadretention.Queryer, spec reloadReferenceIndexSpec) (map[string]reloadReferenceIndexMetadata, error) {
	var shadows int
	if err := reloadReferenceIndexRow(ctx, db, `SELECT COUNT(*) FROM temp.sqlite_schema WHERE name COLLATE NOCASE IN (?,?)`,
		[]any{spec.table, spec.canonical}, &shadows); err != nil {
		return nil, err
	}
	if shadows != 0 {
		return nil, ErrReloadRetentionReferenceIndexConflict
	}
	var name, kind, table string
	var definition sql.NullString
	metaSQL := `SELECT name,type,tbl_name,sql FROM main.sqlite_schema WHERE name=? COLLATE NOCASE LIMIT 2`
	if err := reloadReferenceIndexRow(ctx, db, metaSQL, []any{spec.table}, &name, &kind, &table, &definition); err != nil {
		return nil, err
	}
	if name != spec.table || kind != "table" || table != spec.table || !reloadReferenceBaseDDL(definition) {
		return nil, ErrReloadRetentionReferenceIndexConflict
	}
	err := reloadReferenceIndexRow(ctx, db, metaSQL, []any{spec.canonical}, &name, &kind, &table, &definition)
	canonicalPresent := err == nil
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return nil, err
	}
	if canonicalPresent && (name != spec.canonical || kind != "index" || table != spec.table || !definition.Valid) {
		return nil, ErrReloadRetentionReferenceIndexConflict
	}
	data := make(map[string]reloadReferenceIndexMetadata)
	err = reloadReferenceIndexRows(ctx, db, reloadSQLiteReferenceIndexTerms, []any{spec.table, maxReloadReferenceMetadataRows + 1}, func(rows *sql.Rows) error {
		var index string
		var partial, seq, cid, descend, key int
		var column, collation sql.NullString
		if err := rows.Scan(&index, &partial, &seq, &cid, &column, &descend, &collation, &key); err != nil {
			return err
		}
		r := data[index]
		if index == "" || seq != len(r.terms) || (partial != 0 && partial != 1) ||
			key < 0 || key > 1 || descend < 0 || descend > 1 || len(r.terms) != 0 && r.partial != (partial == 1) {
			return ErrReloadRetentionReferenceIndexConflict
		}
		r.partial = partial == 1
		// PK/rowid auxiliary columns and expressions are not admitted as
		// explicit leading keys. BINARY avoids an incompatible collated key.
		r.terms = append(r.terms, reloadReferenceIndexTerm{column.String,
			key == 1 && cid >= 0 && column.Valid && collation.Valid && strings.EqualFold(collation.String, "BINARY")})
		data[index] = r
		return nil
	})
	if err != nil {
		return nil, err
	}
	if _, found := data[spec.canonical]; found != canonicalPresent {
		return nil, ErrReloadRetentionReferenceIndexConflict
	}
	return data, nil
}

const reloadMariaReferenceIndexTerms = `SELECT INDEX_NAME,SEQ_IN_INDEX,COLUMN_NAME,INDEX_TYPE,COLLATION,SUB_PART,IGNORED
	FROM information_schema.STATISTICS WHERE BINARY TABLE_SCHEMA=? AND BINARY TABLE_NAME=?
	ORDER BY BINARY INDEX_NAME,SEQ_IN_INDEX LIMIT ?`

func readReloadMariaReferenceIndexes(ctx context.Context, db reloadretention.Queryer, database string, spec reloadReferenceIndexSpec) (map[string]reloadReferenceIndexMetadata, error) {
	var name, kind string
	var engine, ddl sql.NullString
	if err := reloadReferenceIndexRow(ctx, db,
		`SELECT TABLE_NAME,TABLE_TYPE,ENGINE FROM information_schema.TABLES WHERE BINARY TABLE_SCHEMA=? AND BINARY TABLE_NAME=? LIMIT 2`,
		[]any{database, spec.table}, &name, &kind, &engine); err != nil {
		return nil, err
	}
	if name != spec.table || kind != "BASE TABLE" || !engine.Valid || !strings.EqualFold(engine.String, "InnoDB") {
		return nil, ErrReloadRetentionReferenceIndexConflict
	}
	// Confirm live unqualified resolution too: the permanent catalog can
	// hide a different connection-local temporary table of the same name.
	if err := reloadReferenceIndexRow(ctx, db, "SHOW CREATE TABLE "+spec.table, nil, &name, &ddl); err != nil {
		return nil, err
	}
	if name != spec.table || !reloadReferenceBaseDDL(ddl) {
		return nil, ErrReloadRetentionReferenceIndexConflict
	}
	data := make(map[string]reloadReferenceIndexMetadata)
	err := reloadReferenceIndexRows(ctx, db, reloadMariaReferenceIndexTerms,
		[]any{database, spec.table, maxReloadReferenceMetadataRows + 1}, func(rows *sql.Rows) error {
			var name, method, ignored string
			var seq int
			var column, order sql.NullString
			var prefix sql.NullInt64
			if err := rows.Scan(&name, &seq, &column, &method, &order, &prefix, &ignored); err != nil {
				return err
			}
			r := data[name]
			if name == "" || seq != len(r.terms)+1 || (ignored != "NO" && ignored != "YES") {
				return ErrReloadRetentionReferenceIndexConflict
			}
			// MariaDB's IGNORED column is required. Numeric keys must be
			// full. Only the leading ascending source key may be a prefix,
			// and that prefix has to cover the separately bounded path.
			prefixOK := !prefix.Valid || spec.mariaSource && seq == 1 && column.String == "source" &&
				prefix.Int64 >= ReloadRetentionMariaSourcePrefixChars
			orderOK := order.Valid && (order.String == "A" || !spec.mariaSource && order.String == "D")
			r.terms = append(r.terms, reloadReferenceIndexTerm{column.String,
				ignored == "NO" && method == "BTREE" && column.Valid && prefixOK && orderOK})
			data[name] = r
			return nil
		})
	if err != nil {
		return nil, err
	}
	return data, nil
}

func reloadReferenceBaseDDL(ddl sql.NullString) bool {
	return ddl.Valid && strings.HasPrefix(strings.ToUpper(strings.Join(strings.Fields(ddl.String), " ")), "CREATE TABLE ")
}

func reloadReferenceIndexRows(ctx context.Context, db reloadretention.Queryer, statement string, args []any, visit func(*sql.Rows) error) error {
	rows, err := db.QueryContext(ctx, statement, args...)
	if err != nil {
		return err
	}
	if rows == nil {
		return ErrReloadRetentionReferenceIndexCapability
	}
	defer rows.Close()
	n := 0
	for rows.Next() {
		n++
		if n > maxReloadReferenceMetadataRows {
			return ErrReloadRetentionReferenceIndexConflict
		}
		if err := visit(rows); err != nil {
			return err
		}
	}
	if err := rows.Err(); err != nil {
		return err
	}
	return rows.Close()
}

func reloadReferenceIndexRow(ctx context.Context, db reloadretention.Queryer, statement string, args []any, target ...any) error {
	found := false
	err := reloadReferenceIndexRows(ctx, db, statement, args, func(rows *sql.Rows) error {
		if found {
			return ErrReloadRetentionReferenceIndexConflict
		}
		found = true
		return rows.Scan(target...)
	})
	if err != nil || found {
		return err
	}
	return sql.ErrNoRows
}
