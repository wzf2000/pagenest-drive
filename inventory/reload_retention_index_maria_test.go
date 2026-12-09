package inventory

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"errors"
	"fmt"
	"io"
	"reflect"
	"testing"

	"github.com/wzf2000/pagenest-drive/internal/reloadretention"
)

const reloadMariaIndexFixture = "ext_reload_retention_isolated"

type reloadMariaIndexTestStep struct {
	query   string
	args    []driver.Value
	columns []string
	rows    [][]driver.Value
	err     error
}

type reloadMariaIndexTestCatalog struct {
	steps []reloadMariaIndexTestStep
	pos   int
	write bool
}

func (m *reloadMariaIndexTestCatalog) Connect(context.Context) (driver.Conn, error) { return m, nil }
func (m *reloadMariaIndexTestCatalog) Driver() driver.Driver                        { return m }
func (m *reloadMariaIndexTestCatalog) Open(string) (driver.Conn, error)             { return m, nil }
func (m *reloadMariaIndexTestCatalog) Close() error                                 { return nil }
func (m *reloadMariaIndexTestCatalog) Begin() (driver.Tx, error) {
	return nil, errors.New("unexpected catalog transaction")
}
func (m *reloadMariaIndexTestCatalog) Prepare(string) (driver.Stmt, error) {
	return nil, errors.New("unexpected prepared catalog operation")
}
func (m *reloadMariaIndexTestCatalog) ExecContext(context.Context, string, []driver.NamedValue) (driver.Result, error) {
	m.write = true
	return nil, errors.New("unexpected catalog write")
}
func (m *reloadMariaIndexTestCatalog) QueryContext(_ context.Context, query string, args []driver.NamedValue) (driver.Rows, error) {
	if m.pos >= len(m.steps) {
		return nil, fmt.Errorf("unexpected extra query %q", query)
	}
	step := m.steps[m.pos]
	m.pos++
	var values []driver.Value
	for _, arg := range args {
		values = append(values, arg.Value)
	}
	if query != step.query || !reflect.DeepEqual(values, step.args) {
		return nil, fmt.Errorf("catalog query #%d: got %q %v, want %q %v", m.pos, query, values, step.query, step.args)
	}
	if step.err != nil {
		return nil, step.err
	}
	return &reloadMariaIndexTestRows{step.columns, step.rows}, nil
}

type reloadMariaIndexTestRows struct {
	columns []string
	rows    [][]driver.Value
}

func (r *reloadMariaIndexTestRows) Columns() []string { return r.columns }
func (r *reloadMariaIndexTestRows) Close() error      { return nil }
func (r *reloadMariaIndexTestRows) Next(dest []driver.Value) error {
	if len(r.rows) == 0 {
		return io.EOF
	}
	copy(dest, r.rows[0])
	r.rows = r.rows[1:]
	return nil
}

func reloadMariaIndexTestSteps() []reloadMariaIndexTestStep {
	steps := []reloadMariaIndexTestStep{{query: "SELECT DATABASE()", columns: []string{"DATABASE()"}, rows: [][]driver.Value{{reloadMariaIndexFixture}}}}
	for _, spec := range reloadReferenceIndexes {
		var terms [][]driver.Value
		for i, column := range spec.leading {
			var prefix driver.Value
			if spec.mariaSource {
				prefix = int64(ReloadRetentionMariaSourcePrefixChars)
			}
			terms = append(terms, []driver.Value{"equivalent_" + spec.table, int64(i + 1), column, "BTREE", "A", prefix, "NO"})
		}
		steps = append(steps,
			reloadMariaIndexTestStep{
				query:   `SELECT TABLE_NAME,TABLE_TYPE,ENGINE FROM information_schema.TABLES WHERE BINARY TABLE_SCHEMA=? AND BINARY TABLE_NAME=? LIMIT 2`,
				args:    []driver.Value{reloadMariaIndexFixture, spec.table},
				columns: []string{"TABLE_NAME", "TABLE_TYPE", "ENGINE"},
				rows:    [][]driver.Value{{spec.table, "BASE TABLE", "InnoDB"}},
			},
			reloadMariaIndexTestStep{
				query:   "SHOW CREATE TABLE " + spec.table,
				columns: []string{"Table", "Create Table"},
				rows:    [][]driver.Value{{spec.table, "CREATE TABLE `" + spec.table + "` (...)"}},
			},
			reloadMariaIndexTestStep{
				query:   reloadMariaReferenceIndexTerms,
				args:    []driver.Value{reloadMariaIndexFixture, spec.table, int64(maxReloadReferenceMetadataRows + 1)},
				columns: []string{"INDEX_NAME", "SEQ_IN_INDEX", "COLUMN_NAME", "INDEX_TYPE", "COLLATION", "SUB_PART", "IGNORED"},
				rows:    terms,
			})
	}
	return steps
}

func verifyReloadMariaIndexTestSteps(t *testing.T, steps []reloadMariaIndexTestStep, want error) {
	t.Helper()
	catalog := &reloadMariaIndexTestCatalog{steps: steps}
	db := sql.OpenDB(catalog)
	defer db.Close()
	got := VerifyReloadRetentionReferenceIndexes(context.Background(), db, reloadretention.MariaDB)
	if !errors.Is(got, want) {
		t.Fatalf("verify error = %v, want %v", got, want)
	}
	if catalog.write || catalog.pos != len(steps) {
		t.Fatalf("write = %t and consumed %d/%d queries", catalog.write, catalog.pos, len(steps))
	}
}

func TestReloadRetentionReferenceIndexMariaSourceMetadata(t *testing.T) {
	for _, tt := range []struct {
		name                 string
		order, kind, visible string
		prefix               driver.Value
		want                 error
	}{
		{"exact prefix", "A", "BTREE", "NO", int64(191), nil},
		{"longer prefix", "A", "BTREE", "NO", int64(192), nil},
		{"full", "A", "BTREE", "NO", nil, nil},
		{"short prefix", "A", "BTREE", "NO", int64(190), ErrReloadRetentionReferenceIndexesMissing},
		{"descending", "D", "BTREE", "NO", int64(191), ErrReloadRetentionReferenceIndexesMissing},
		{"hash", "A", "HASH", "NO", int64(191), ErrReloadRetentionReferenceIndexesMissing},
		{"ignored", "A", "BTREE", "YES", int64(191), ErrReloadRetentionReferenceIndexesMissing},
		{"ambiguous visibility", "A", "BTREE", "UNKNOWN", int64(191), ErrReloadRetentionReferenceIndexConflict},
	} {
		t.Run(tt.name, func(t *testing.T) {
			steps := reloadMariaIndexTestSteps()
			term := steps[len(steps)-1].rows[0]
			term[3], term[4], term[5], term[6] = tt.kind, tt.order, tt.prefix, tt.visible
			verifyReloadMariaIndexTestSteps(t, steps, tt.want)
		})
	}
}

func TestReloadRetentionReferenceIndexMariaCatalogFailures(t *testing.T) {
	denied := errors.New("fixture metadata unavailable")
	for _, tt := range []struct {
		name   string
		change func([]reloadMariaIndexTestStep) []reloadMariaIndexTestStep
		want   error
	}{
		{"numeric prefix", func(s []reloadMariaIndexTestStep) []reloadMariaIndexTestStep {
			s[3].rows[0][5] = int64(191)
			return s
		}, ErrReloadRetentionReferenceIndexesMissing},
		{"opposite edge", func(s []reloadMariaIndexTestStep) []reloadMariaIndexTestStep {
			s[6].rows[0][2], s[6].rows[1][2] = "file_id", "entity_id"
			return s
		}, ErrReloadRetentionReferenceIndexesMissing},
		{"not InnoDB", func(s []reloadMariaIndexTestStep) []reloadMariaIndexTestStep {
			s[1].rows[0][2] = "MyISAM"
			return s[:2]
		}, ErrReloadRetentionReferenceIndexConflict},
		{"temporary shadow", func(s []reloadMariaIndexTestStep) []reloadMariaIndexTestStep {
			s[2].rows[0][1] = "CREATE TEMPORARY TABLE `files` (...)"
			return s[:3]
		}, ErrReloadRetentionReferenceIndexConflict},
		{"no visibility metadata", func(s []reloadMariaIndexTestStep) []reloadMariaIndexTestStep {
			s[3].err = denied
			return s[:4]
		}, denied},
		{"canonical name cannot hide behind equivalent", func(s []reloadMariaIndexTestStep) []reloadMariaIndexTestStep {
			s[9].rows = append(s[9].rows, []driver.Value{reloadReferenceIndexes[2].canonical, int64(1), "source", "BTREE", "A", int64(190), "NO"})
			return s
		}, ErrReloadRetentionReferenceIndexConflict},
	} {
		t.Run(tt.name, func(t *testing.T) {
			verifyReloadMariaIndexTestSteps(t, tt.change(reloadMariaIndexTestSteps()), tt.want)
		})
	}
}
