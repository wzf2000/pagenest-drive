package uploadfence

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"errors"
	"fmt"
	"io"
	"reflect"
	"strings"
	"testing"
)

// MariaDB's catalog and DDL contract is checked without a server. This is
// not evidence of a MariaDB startup, transaction, or a production migration.
type fenceSchemaStep struct {
	prefix  string
	args    []driver.Value
	columns []string
	rows    [][]driver.Value
	exec    bool
	err     error
}

type fenceSchemaConnector struct {
	steps []fenceSchemaStep
	next  int
}

func (c *fenceSchemaConnector) Connect(context.Context) (driver.Conn, error) {
	return &fenceSchemaConn{c}, nil
}

func (c *fenceSchemaConnector) Driver() driver.Driver { return &fenceSchemaConn{c} }

type fenceSchemaConn struct{ script *fenceSchemaConnector }

func (*fenceSchemaConn) Open(string) (driver.Conn, error) { return nil, errors.New("connect only") }
func (*fenceSchemaConn) Prepare(string) (driver.Stmt, error) {
	return nil, errors.New("unexpected prepare")
}
func (*fenceSchemaConn) Begin() (driver.Tx, error) { return nil, errors.New("unexpected begin") }
func (*fenceSchemaConn) Close() error              { return nil }

func (c *fenceSchemaConn) step(query string, args []driver.NamedValue, exec bool) (fenceSchemaStep, error) {
	if c.script.next >= len(c.script.steps) {
		return fenceSchemaStep{}, fmt.Errorf("unexpected schema query or write: %s", query)
	}
	want := c.script.steps[c.script.next]
	c.script.next++
	if want.exec != exec || !strings.HasPrefix(query, want.prefix) || len(args) != len(want.args) {
		return fenceSchemaStep{}, fmt.Errorf("wrong schema operation: %s", query)
	}
	for i := range args {
		if !reflect.DeepEqual(args[i].Value, want.args[i]) {
			return fenceSchemaStep{}, errors.New("wrong bound schema arguments")
		}
	}
	return want, want.err
}

func (c *fenceSchemaConn) QueryContext(_ context.Context, query string, args []driver.NamedValue) (driver.Rows, error) {
	step, err := c.step(query, args, false)
	if err != nil {
		return nil, err
	}
	return &fenceSchemaRows{columns: step.columns, values: step.rows}, nil
}

func (c *fenceSchemaConn) ExecContext(_ context.Context, query string, args []driver.NamedValue) (driver.Result, error) {
	_, err := c.step(query, args, true)
	return driver.RowsAffected(0), err
}

type fenceSchemaRows struct {
	columns []string
	values  [][]driver.Value
}

func (r *fenceSchemaRows) Columns() []string { return r.columns }
func (r *fenceSchemaRows) Close() error      { return nil }
func (r *fenceSchemaRows) Next(dest []driver.Value) error {
	if len(r.values) == 0 {
		return io.EOF
	}
	copy(dest, r.values[0])
	r.values = r.values[1:]
	return nil
}

func fenceSchemaDB(t *testing.T, steps []fenceSchemaStep) *sql.DB {
	t.Helper()
	connector := &fenceSchemaConnector{steps: steps}
	db := sql.OpenDB(connector)
	db.SetMaxOpenConns(1)
	t.Cleanup(func() {
		_ = db.Close()
		if connector.next != len(steps) {
			t.Errorf("consumed %d of %d expected schema operations", connector.next, len(steps))
		}
	})
	return db
}

func fenceMariaCatalog() []fenceSchemaStep {
	args := []driver.Value{"owner_fixture", "upload_reload_fence_v1"}
	return []fenceSchemaStep{
		{prefix: "SELECT DATABASE()", columns: []string{"db"}, rows: [][]driver.Value{{"owner_fixture"}}},
		{prefix: "SELECT TABLE_NAME, TABLE_TYPE, ENGINE FROM information_schema.TABLES", args: args, columns: []string{"name", "type", "engine"},
			rows: [][]driver.Value{{"upload_reload_fence_v1", "BASE TABLE", "InnoDB"}}},
		{prefix: "SHOW CREATE TABLE upload_reload_fence_v1", columns: []string{"name", "ddl"},
			rows: [][]driver.Value{{"upload_reload_fence_v1", "CREATE TABLE `upload_reload_fence_v1` ... ENGINE=InnoDB"}}},
		{prefix: "SELECT COLUMN_NAME, COLUMN_TYPE, IS_NULLABLE, COLUMN_DEFAULT, EXTRA, COLLATION_NAME FROM information_schema.COLUMNS",
			args: args, columns: []string{"name", "type", "nullable", "default", "extra", "collation"}, rows: [][]driver.Value{
				{"session_key", []byte("varbinary(64)"), "NO", nil, "", nil},
				{"binding_key", []byte("varbinary(64)"), "NO", nil, "", nil},
				{"epoch_key", []byte("varbinary(64)"), "NO", nil, "", nil},
				{"operation_key", []byte("varbinary(64)"), "NO", nil, "", nil},
				{"fence_state", []byte("varbinary(12)"), "NO", nil, "", nil},
				{"next_index", []byte("bigint(20)"), "NO", nil, "", nil},
			}},
		{prefix: "SELECT INDEX_NAME, NON_UNIQUE, SEQ_IN_INDEX, COLUMN_NAME, SUB_PART FROM information_schema.STATISTICS",
			args: args, columns: []string{"name", "non_unique", "pos", "column", "prefix"},
			rows: [][]driver.Value{{"PRIMARY", int64(0), int64(1), "session_key", nil}}},
		{prefix: "SELECT (SELECT COUNT(*) FROM information_schema.TABLE_CONSTRAINTS",
			args: append(append([]driver.Value{}, args...), args...), columns: []string{"constraints", "triggers"},
			rows: [][]driver.Value{{int64(0), int64(0)}}},
	}
}

func TestFenceSchemaDefaultOffDoesNotOpenDatabase(t *testing.T) {
	db := fenceSchemaDB(t, nil)
	ctx := context.Background()
	if err := VerifySchemaAtStartup(ctx, db, SchemaDialect("unsupported"), false); err != nil {
		t.Fatal(err)
	}
	if count := db.Stats().OpenConnections; count != 0 {
		t.Fatalf("default-off opened %d SQL connections", count)
	}
	if err := VerifySchemaAtStartup(ctx, db, "other", true); !errors.Is(err, ErrSchemaDialect) {
		t.Fatalf("unknown dialect: %v", err)
	}
	var missing *sql.DB
	if err := VerifySchemaAtStartup(ctx, missing, SchemaSQLite, true); !errors.Is(err, ErrSchemaUnavailable) {
		t.Fatalf("missing DB capability: %v", err)
	}
}

func TestFenceSchemaMariaReadOnlyAndExplicitInstall(t *testing.T) {
	ctx := context.Background()
	if err := VerifySchemaAtStartup(ctx, fenceSchemaDB(t, fenceMariaCatalog()), SchemaMariaDB, true); err != nil {
		t.Fatalf("enabled startup validation: %v", err)
	}
	if err := ProvisionSchema(ctx, fenceSchemaDB(t, fenceMariaCatalog()), SchemaMariaDB); err != nil {
		t.Fatalf("idempotent verified no-op: %v", err)
	}
	missing := fenceMariaCatalog()[:2]
	missing[1].rows = nil
	if err := VerifySchemaAtStartup(ctx, fenceSchemaDB(t, missing), SchemaMariaDB, true); !errors.Is(err, ErrSchemaMissing) {
		t.Fatalf("missing table must not be provisioned at startup: %v", err)
	}
	ddl, err := schemaSQL(SchemaMariaDB)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasSuffix(ddl, " ENGINE=InnoDB") || strings.Count(ddl, "VARBINARY(64)") != 4 ||
		strings.Count(ddl, "VARBINARY(12)") != 1 || strings.Contains(ddl, "VARCHAR(") ||
		strings.Contains(ddl, ";") || !strings.Contains(ddl, "next_index BIGINT NOT NULL") {
		t.Fatalf("not an exact binary-comparison InnoDB definition: %s", ddl)
	}
	steps := append(missing, fenceSchemaStep{prefix: ddl, exec: true})
	steps = append(steps, fenceMariaCatalog()...)
	if err := ProvisionSchema(ctx, fenceSchemaDB(t, steps), SchemaMariaDB); err != nil {
		t.Fatalf("explicit install and reverify: %v", err)
	}
}

func TestFenceSchemaMariaIncompatibleCatalogNeverAlters(t *testing.T) {
	for _, tc := range []struct {
		name   string
		step   int
		mutate func(*fenceSchemaStep)
	}{
		{"nontransactional engine", 1, func(s *fenceSchemaStep) { s.rows[0][2] = "MyISAM" }},
		{"view in place of journal", 1, func(s *fenceSchemaStep) { s.rows[0][1], s.rows[0][2] = "VIEW", nil }},
		{"ambiguous table catalog", 1, func(s *fenceSchemaStep) { s.rows = append(s.rows, s.rows[0]) }},
		{"temporary name shadow", 2, func(s *fenceSchemaStep) { s.rows[0][1] = "CREATE TEMPORARY TABLE upload_reload_fence_v1 ..." }},
		{"character semantics", 3, func(s *fenceSchemaStep) { s.rows[3][1], s.rows[3][5] = "varchar(64)", "ascii_bin" }},
		{"nullable operation", 3, func(s *fenceSchemaStep) { s.rows[3][2] = "YES" }},
		{"hidden generated column", 3, func(s *fenceSchemaStep) {
			s.rows = append(s.rows, []driver.Value{"shadow", "varbinary(64)", "NO", nil, "STORED GENERATED", nil})
		}},
		{"operation default", 3, func(s *fenceSchemaStep) { s.rows[3][3] = "''" }},
		{"missing epoch column", 3, func(s *fenceSchemaStep) { s.rows = append(s.rows[:2], s.rows[3:]...) }},
		{"primary index prefix", 4, func(s *fenceSchemaStep) { s.rows[0][4] = int64(24) }},
		{"unexpected secondary index", 4, func(s *fenceSchemaStep) {
			s.rows = append(s.rows, []driver.Value{"other", int64(1), int64(1), "entity_key", nil})
		}},
		{"wrong uniqueness", 4, func(s *fenceSchemaStep) { s.rows[0][1] = int64(1) }},
		{"foreign constraint", 5, func(s *fenceSchemaStep) { s.rows[0][0] = int64(1) }},
		{"trigger", 5, func(s *fenceSchemaStep) { s.rows[0][1] = int64(1) }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			steps := fenceMariaCatalog()[:tc.step+1]
			tc.mutate(&steps[tc.step])
			if err := ProvisionSchema(context.Background(), fenceSchemaDB(t, steps), SchemaMariaDB); !errors.Is(err, ErrSchemaMismatch) {
				t.Fatalf("invalid schema did not return mismatch: %v", err)
			}
		})
	}
}

func TestFenceSchemaMariaMissingDatabaseAndMetadataFaultFailClosed(t *testing.T) {
	ctx := context.Background()
	steps := fenceMariaCatalog()[:1]
	steps[0].rows[0][0] = nil
	if err := VerifySchema(ctx, fenceSchemaDB(t, steps), SchemaMariaDB); !errors.Is(err, ErrSchemaUnavailable) {
		t.Fatalf("no selected database: %v", err)
	}
	incomplete := fenceMariaCatalog()[:2]
	metadataErr := errors.New("metadata read unavailable")
	incomplete[1].err = metadataErr
	if err := ProvisionSchema(ctx, fenceSchemaDB(t, incomplete), SchemaMariaDB); !errors.Is(err, metadataErr) {
		t.Fatalf("metadata error must not imply a missing table: %v", err)
	}
}
