package reloadretention

import (
	"context"
	"database/sql/driver"
	"errors"
	"fmt"
	"strings"
	"testing"
)

func TestCompanionDDLIsVersionedAndDoesNotTouchV1(t *testing.T) {
	sqlite, err := DDL(SQLite)
	if err != nil || len(sqlite) != 2 {
		t.Fatalf("SQLite DDL: %q %v", sqlite, err)
	}
	maria, err := DDL(MariaDB)
	if err != nil || len(maria) != 1 {
		t.Fatalf("MariaDB DDL: %q %v", maria, err)
	}
	for _, ddl := range append(sqlite, maria...) {
		upper := strings.ToUpper(ddl)
		for _, forbidden := range []string{strings.ToUpper(fenceTable), "ALTER TABLE", "DROP ", "DELETE ", "UPDATE ", "FOREIGN KEY"} {
			if strings.Contains(upper, forbidden) {
				t.Fatalf("not exclusively additive companion DDL: %s", forbidden)
			}
		}
	}
	if !strings.Contains(sqlite[0], "UNIQUE (entity_id), UNIQUE (locator_key)") ||
		!strings.Contains(sqlite[1], " (expires_unix, session_key)") ||
		strings.Count(maria[0], "VARBINARY(64)") != 3 ||
		!strings.HasSuffix(maria[0], " ENGINE=InnoDB") ||
		!strings.Contains(maria[0], "UNIQUE KEY "+entityIndex) ||
		!strings.Contains(maria[0], "UNIQUE KEY "+locatorIndex) {
		t.Fatal("missing exact unique reservations or durable paging contract")
	}
}

func sqliteCatalog(ddl []string, installed, indexed bool) []step {
	names := []driver.Value{table, dueIndex, table}
	result := []step{
		{query: "SELECT COUNT(*) FROM temp.sqlite_schema WHERE name=? COLLATE NOCASE OR name=? COLLATE NOCASE OR tbl_name=? COLLATE NOCASE",
			args: names, width: 1, rows: [][]driver.Value{{int64(0)}}},
		{query: "SELECT type,name,tbl_name,sql FROM main.sqlite_schema WHERE name=? COLLATE NOCASE OR name=? COLLATE NOCASE OR tbl_name=? COLLATE NOCASE",
			args: names, width: 4},
	}
	if !installed {
		return result
	}
	result[1].rows = [][]driver.Value{{"table", table, table, strings.Replace(ddl[0], " IF NOT EXISTS ", " ", 1)}}
	for i := 1; i <= 3; i++ {
		result[1].rows = append(result[1].rows, []driver.Value{"index", fmt.Sprintf("sqlite_autoindex_%s_%d", table, i), table, nil})
	}
	if indexed {
		result[1].rows = append(result[1].rows, []driver.Value{"index", dueIndex, table, strings.Replace(ddl[1], " IF NOT EXISTS ", " ", 1)})
	}
	return result
}

func TestCompanionSQLiteExplicitProvisionAndIndexOnlyRepair(t *testing.T) {
	ddl, err := DDL(SQLite)
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	if err := VerifySchema(ctx, mockDB(t, sqliteCatalog(ddl, false, false)...), SQLite); !errors.Is(err, ErrSchemaMissing) {
		t.Fatalf("verification must not provision: %v", err)
	}
	steps := append(sqliteCatalog(ddl, false, false), step{query: ddl[0], isExec: true}, step{query: ddl[1], isExec: true})
	steps = append(steps, sqliteCatalog(ddl, true, true)...)
	if err := ProvisionSchema(ctx, mockDB(t, steps...), SQLite); err != nil {
		t.Fatalf("fresh provision: %v", err)
	}
	steps = append(sqliteCatalog(ddl, true, false), step{query: ddl[1], isExec: true})
	steps = append(steps, sqliteCatalog(ddl, true, true)...)
	if err := ProvisionSchema(ctx, mockDB(t, steps...), SQLite); err != nil {
		t.Fatalf("verified partial install: %v", err)
	}
	if err := ProvisionSchema(ctx, mockDB(t, sqliteCatalog(ddl, true, true)...), SQLite); err != nil {
		t.Fatalf("existing no-op: %v", err)
	}
	changed := sqliteCatalog(ddl, true, true)
	changed[1].rows = append(changed[1].rows, []driver.Value{"trigger", "unexpected", table, "CREATE TRIGGER ..."})
	if err := ProvisionSchema(ctx, mockDB(t, changed...), SQLite); !errors.Is(err, ErrSchemaMismatch) {
		t.Fatalf("wrong shape should never rewrite an existing companion: %v", err)
	}
}

func mariaCatalog() []step {
	args := []driver.Value{"isolated_database", table}
	filter := " WHERE BINARY TABLE_SCHEMA=? AND BINARY TABLE_NAME=?"
	result := []step{
		{query: "SELECT DATABASE()", width: 1, rows: [][]driver.Value{{args[0]}}},
		{query: "SELECT TABLE_NAME,TABLE_TYPE,ENGINE FROM information_schema.TABLES" + filter, args: args,
			width: 3, rows: [][]driver.Value{{table, "BASE TABLE", "InnoDB"}}},
		{query: "SHOW CREATE TABLE " + table, width: 2, rows: [][]driver.Value{{table, "CREATE TABLE " + table + " (...)"}}},
		{query: "SELECT COLUMN_NAME,COLUMN_TYPE,IS_NULLABLE,COLUMN_DEFAULT,EXTRA,COLLATION_NAME FROM information_schema.COLUMNS" + filter + " ORDER BY ORDINAL_POSITION",
			args: args, width: 6},
		{query: "SELECT INDEX_NAME,COLUMN_NAME,NON_UNIQUE,SEQ_IN_INDEX,SUB_PART FROM information_schema.STATISTICS" + filter, args: args,
			width: 5, rows: [][]driver.Value{
				{"PRIMARY", "session_key", int64(0), int64(1), nil},
				{entityIndex, "entity_id", int64(0), int64(1), nil},
				{locatorIndex, "locator_key", int64(0), int64(1), nil},
				{dueIndex, "expires_unix", int64(1), int64(1), nil},
				{dueIndex, "session_key", int64(1), int64(2), nil},
			}},
		{query: "SELECT (SELECT COUNT(*) FROM information_schema.TABLE_CONSTRAINTS" + filter +
			" AND CONSTRAINT_TYPE NOT IN ('PRIMARY KEY','UNIQUE')), " +
			"(SELECT COUNT(*) FROM information_schema.TRIGGERS WHERE BINARY EVENT_OBJECT_SCHEMA=? AND BINARY EVENT_OBJECT_TABLE=?)",
			args: []driver.Value{args[0], args[1], args[0], args[1]}, width: 2, rows: [][]driver.Value{{int64(0), int64(0)}}},
	}
	for i, name := range strings.Split(registrationFields, ",") {
		kind := "bigint(20)"
		if i < 3 {
			kind = "varbinary(64)"
		}
		result[3].rows = append(result[3].rows, []driver.Value{name, []byte(kind), "NO", nil, "", nil})
	}
	return result
}

func TestCompanionMariaRequiresEngineByteComparisonsAndExactIndexes(t *testing.T) {
	ctx := context.Background()
	ddl, err := DDL(MariaDB)
	if err != nil {
		t.Fatal(err)
	}
	missing := mariaCatalog()[:2]
	missing[1].rows = nil
	steps := append(missing, step{query: ddl[0], isExec: true})
	steps = append(steps, mariaCatalog()...)
	if err := ProvisionSchema(ctx, mockDB(t, steps...), MariaDB); err != nil {
		t.Fatalf("fresh explicit provision: %v", err)
	}
	for _, tc := range []struct {
		name  string
		index int
		alter func(*step)
	}{
		{"transaction engine", 1, func(s *step) { s.rows[0][2] = "MyISAM" }},
		{"temporary shadow", 2, func(s *step) { s.rows[0][1] = "CREATE TEMPORARY TABLE " + table + " (...)" }},
		{"byte comparisons", 3, func(s *step) { s.rows[0][1], s.rows[0][5] = "varchar(64)", "ascii_bin" }},
		{"incomplete locator uniqueness", 4, func(s *step) { s.rows[2][4] = int64(16) }},
		{"additional trigger", 5, func(s *step) { s.rows[0][1] = int64(1) }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			steps := mariaCatalog()[:tc.index+1]
			tc.alter(&steps[tc.index])
			if err := ProvisionSchema(ctx, mockDB(t, steps...), MariaDB); !errors.Is(err, ErrSchemaMismatch) {
				t.Fatalf("mismatched schema was not refused: %v", err)
			}
		})
	}
}
