package inventory

import (
	"context"
	"database/sql"
	"errors"
	"reflect"
	"strings"
	"testing"

	"github.com/cloudreve/Cloudreve/v4/internal/reloadretention"
)

const (
	retentionIndexTestPrimary = "ext_reload_retention_file_primary_v1"
	retentionIndexTestEdge    = "ext_reload_retention_entity_edge_v1"
	retentionIndexTestSource  = "ext_reload_retention_source_v1"
)

type retentionIndexTestEntry struct {
	name, table string
	ddl         sql.NullString
}

func retentionIndexTestCatalog(t *testing.T, ctx context.Context, db reloadretention.Queryer) []retentionIndexTestEntry {
	t.Helper()
	rows, err := db.QueryContext(ctx, "SELECT name, tbl_name, sql FROM main.sqlite_schema WHERE type='index' ORDER BY name")
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var indexes []retentionIndexTestEntry
	for rows.Next() {
		var entry retentionIndexTestEntry
		if err := rows.Scan(&entry.name, &entry.table, &entry.ddl); err != nil {
			t.Fatal(err)
		}
		indexes = append(indexes, entry)
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	return indexes
}

func retentionIndexTestExec(t *testing.T, ctx context.Context, db reloadretention.Database, statements ...string) {
	t.Helper()
	for _, statement := range statements {
		if _, err := db.ExecContext(ctx, statement); err != nil {
			t.Fatal(err)
		}
	}
}

func retentionIndexTestPlan(t *testing.T, ctx context.Context, db reloadretention.Queryer, query string, value any) string {
	t.Helper()
	rows, err := db.QueryContext(ctx, "EXPLAIN QUERY PLAN "+query, value)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var details []string
	for rows.Next() {
		var ordinal, parent, unused int
		var detail string
		if err := rows.Scan(&ordinal, &parent, &unused, &detail); err != nil {
			t.Fatal(err)
		}
		details = append(details, strings.ToLower(detail))
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	return strings.Join(details, "\n")
}

func TestReloadRetentionReferenceIndexSQLiteProvisionAndPlan(t *testing.T) {
	f := entityLiveFixture(t)
	ctx := context.Background()
	before := retentionIndexTestCatalog(t, ctx, f.client)
	if err := VerifyReloadRetentionReferenceIndexes(ctx, f.client, reloadretention.SQLite); !errors.Is(err, ErrReloadRetentionReferenceIndexesMissing) {
		t.Fatalf("unprovisioned SQLite catalog admitted: %v", err)
	}
	if after := retentionIndexTestCatalog(t, ctx, f.client); !reflect.DeepEqual(before, after) {
		t.Fatal("verification wrote indexes")
	}
	if err := ProvisionReloadRetentionReferenceIndexes(ctx, f.client, reloadretention.SQLite); err != nil {
		t.Fatal(err)
	}
	if err := VerifyReloadRetentionReferenceIndexes(ctx, f.client, reloadretention.SQLite); err != nil {
		t.Fatal(err)
	}
	installed := retentionIndexTestCatalog(t, ctx, f.client)
	if len(installed) != len(before)+3 {
		t.Fatalf("operator provisioning did not add exactly three indexes: %v", installed)
	}
	if err := ProvisionReloadRetentionReferenceIndexes(ctx, f.client, reloadretention.SQLite); err != nil {
		t.Fatal(err)
	}
	if after := retentionIndexTestCatalog(t, ctx, f.client); !reflect.DeepEqual(installed, after) {
		t.Fatal("a second provisioning changed the catalog")
	}

	// These are the two independent reference predicates of the guarded
	// entity proof. A primary ID need not have an M2M edge and vice versa.
	plan := retentionIndexTestPlan(t, ctx, f.client, `SELECT e.id FROM entities AS e WHERE e.id = ?
		AND NOT EXISTS (SELECT 1 FROM files AS f WHERE f.primary_entity = e.id)
		AND NOT EXISTS (SELECT 1 FROM file_entities AS fe WHERE fe.entity_id = e.id)`, f.object.ID)
	if !strings.Contains(plan, "search f using covering index "+retentionIndexTestPrimary+" (primary_entity=?)") ||
		!strings.Contains(plan, "search fe using covering index "+retentionIndexTestEdge+" (entity_id=?)") {
		t.Fatalf("orphan proof did not use two indexed equality lookups:\n%s", plan)
	}
	plan = retentionIndexTestPlan(t, ctx, f.client, `SELECT file_id FROM file_entities WHERE entity_id = ? ORDER BY file_id LIMIT 1`, f.object.ID)
	if !strings.Contains(plan, "using covering index "+retentionIndexTestEdge+" (entity_id=?)") || strings.Contains(plan, "temp b-tree") {
		t.Fatalf("reverse edge proof uses an unbounded scan or temporary sort:\n%s", plan)
	}
	plan = retentionIndexTestPlan(t, ctx, f.client, `SELECT id FROM entities WHERE source = ? LIMIT 1`, f.object.Source)
	if !strings.Contains(plan, "search entities using covering index "+retentionIndexTestSource+" (source=?)") {
		t.Fatalf("source proof did not use an indexed equality lookup:\n%s", plan)
	}
}

func TestReloadRetentionReferenceIndexSQLiteRejectsPartialAndWrongPrefix(t *testing.T) {
	for _, tc := range []struct {
		name       string
		statements []string
	}{
		{"primary", []string{
			`CREATE INDEX test_partial_primary ON files(primary_entity) WHERE primary_entity > 0`,
			`CREATE INDEX test_wrong_leading_primary ON files(id, primary_entity)`,
			`CREATE INDEX test_usable_edge ON file_entities(entity_id, file_id)`,
			`CREATE INDEX test_usable_source ON entities(source)`,
		}},
		{"edge", []string{
			`CREATE INDEX test_usable_primary ON files(primary_entity)`,
			`CREATE INDEX test_short_edge ON file_entities(entity_id)`,
			`CREATE INDEX test_wrong_leading_edge ON file_entities(file_id, entity_id)`,
			`CREATE INDEX test_partial_edge ON file_entities(entity_id, file_id) WHERE entity_id > 0`,
			`CREATE INDEX test_usable_source ON entities(source)`,
		}},
		{"source", []string{
			`CREATE INDEX test_usable_primary ON files(primary_entity)`,
			`CREATE INDEX test_usable_edge ON file_entities(entity_id, file_id)`,
			`CREATE INDEX test_partial_source ON entities(source) WHERE source <> ''`,
			`CREATE INDEX test_wrong_leading_source ON entities(id, source)`,
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := entityLiveFixture(t)
			ctx := context.Background()
			retentionIndexTestExec(t, ctx, f.client, tc.statements...)
			before := retentionIndexTestCatalog(t, ctx, f.client)
			if err := VerifyReloadRetentionReferenceIndexes(ctx, f.client, reloadretention.SQLite); !errors.Is(err, ErrReloadRetentionReferenceIndexesMissing) {
				t.Fatalf("partial or unsuitable index accepted: %v", err)
			}
			if after := retentionIndexTestCatalog(t, ctx, f.client); !reflect.DeepEqual(before, after) {
				t.Fatal("verification repaired an unsuitable index")
			}
		})
	}
}

func TestReloadRetentionReferenceIndexSQLiteUsesExistingLeadingEquivalent(t *testing.T) {
	f := entityLiveFixture(t)
	ctx := context.Background()
	retentionIndexTestExec(t, ctx, f.client,
		`CREATE INDEX test_usable_primary ON files(primary_entity, id)`,
		`CREATE INDEX test_usable_edge ON file_entities(entity_id, file_id)`,
	)
	withoutSource := retentionIndexTestCatalog(t, ctx, f.client)
	if err := VerifyReloadRetentionReferenceIndexes(ctx, f.client, reloadretention.SQLite); !errors.Is(err, ErrReloadRetentionReferenceIndexesMissing) {
		t.Fatalf("catalog without usable source index was admitted: %v", err)
	}
	if after := retentionIndexTestCatalog(t, ctx, f.client); !reflect.DeepEqual(withoutSource, after) {
		t.Fatal("verification added a missing source index")
	}
	retentionIndexTestExec(t, ctx, f.client, `CREATE INDEX test_usable_source ON entities(source, id)`)
	before := retentionIndexTestCatalog(t, ctx, f.client)
	if err := VerifyReloadRetentionReferenceIndexes(ctx, f.client, reloadretention.SQLite); err != nil {
		t.Fatalf("existing usable leading indexes rejected: %v", err)
	}
	if err := ProvisionReloadRetentionReferenceIndexes(ctx, f.client, reloadretention.SQLite); err != nil {
		t.Fatal(err)
	}
	if after := retentionIndexTestCatalog(t, ctx, f.client); !reflect.DeepEqual(before, after) {
		t.Fatal("provisioning added redundant canonical indexes")
	}
}

func TestReloadRetentionReferenceIndexSQLiteCollisionDoesNotPartiallyProvision(t *testing.T) {
	for _, statement := range []string{
		`CREATE INDEX ` + retentionIndexTestEdge + ` ON file_entities(file_id, entity_id)`,
		`CREATE INDEX ` + retentionIndexTestEdge + ` ON files(id)`,
		`CREATE INDEX ` + retentionIndexTestSource + ` ON entities(id, source)`,
		`CREATE INDEX ` + retentionIndexTestSource + ` ON files(id)`,
	} {
		t.Run(statement, func(t *testing.T) {
			f := entityLiveFixture(t)
			ctx := context.Background()
			retentionIndexTestExec(t, ctx, f.client, statement)
			before := retentionIndexTestCatalog(t, ctx, f.client)
			if err := ProvisionReloadRetentionReferenceIndexes(ctx, f.client, reloadretention.SQLite); !errors.Is(err, ErrReloadRetentionReferenceIndexConflict) {
				t.Fatalf("canonical name collision was not refused: %v", err)
			}
			if after := retentionIndexTestCatalog(t, ctx, f.client); !reflect.DeepEqual(before, after) {
				t.Fatal("collision allowed a partial create or overwrote an existing index")
			}
		})
	}
}

func TestReloadRetentionReferenceIndexSQLiteRejectsTemporaryShadow(t *testing.T) {
	f := entityLiveFixture(t)
	ctx := context.Background()
	if err := ProvisionReloadRetentionReferenceIndexes(ctx, f.client, reloadretention.SQLite); err != nil {
		t.Fatal(err)
	}
	// Hold one SQL connection: temporary tables are not shared by the pool.
	conn, err := f.driver.DB().Conn(ctx)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = conn.Close() })
	retentionIndexTestExec(t, ctx, conn, `CREATE TEMP TABLE files (id INTEGER PRIMARY KEY, primary_entity INTEGER)`)
	before := retentionIndexTestCatalog(t, ctx, conn)
	if err := VerifyReloadRetentionReferenceIndexes(ctx, conn, reloadretention.SQLite); err == nil {
		t.Fatal("a temporary table shadow hid the indexed main table")
	}
	if err := ProvisionReloadRetentionReferenceIndexes(ctx, conn, reloadretention.SQLite); err == nil {
		t.Fatal("provisioning accepted a shadowed table")
	}
	if after := retentionIndexTestCatalog(t, ctx, conn); !reflect.DeepEqual(before, after) {
		t.Fatal("temporary shadow caused persistent index changes")
	}
}

func TestReloadRetentionReferenceIndexDDLOnlyAddsRequiredIndexes(t *testing.T) {
	for _, dialect := range []reloadretention.Dialect{reloadretention.SQLite, reloadretention.MariaDB} {
		ddl, err := ReloadRetentionReferenceIndexDDL(dialect)
		if err != nil || len(ddl) != 3 {
			t.Fatalf("%s DDL did not describe exactly three index creates: %v", dialect, err)
		}
		source := "source"
		if dialect == reloadretention.MariaDB {
			source = "source(191)"
		}
		want := map[string]bool{
			"createindex" + retentionIndexTestPrimary + "onfiles(primary_entity)":         true,
			"createindex" + retentionIndexTestEdge + "onfile_entities(entity_id,file_id)": true,
			"createindex" + retentionIndexTestSource + "onentities(" + source + ")":       true,
		}
		for _, statement := range ddl {
			plain := strings.NewReplacer("`", "", `"`, "").Replace(strings.ToLower(statement))
			plain = strings.TrimSuffix(strings.Join(strings.Fields(plain), ""), ";")
			if dialect == reloadretention.SQLite {
				plain = strings.ReplaceAll(plain, "main.", "")
			}
			if !want[plain] {
				t.Fatalf("%s DDL repeated an index or included a non-additive or unrelated change: %s", dialect, statement)
			}
			delete(want, plain)
		}
	}
	if _, err := ReloadRetentionReferenceIndexDDL(reloadretention.Dialect("other")); err == nil {
		t.Fatal("unsupported dialect was given index DDL")
	}
}
