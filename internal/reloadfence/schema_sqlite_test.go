//go:build ext_upload_fence_sqlite

package uploadfence

import (
	"database/sql"
	"errors"
	"strings"
	"testing"
)

func TestFenceSchemaSQLiteExplicitInstallAndIdempotentStartup(t *testing.T) {
	f := newFenceSQLiteFixture(t, false)
	if _, err := f.writer.ExecContext(f.ctx, "CREATE TABLE unrelated (value TEXT NOT NULL)"); err != nil {
		t.Fatal(err)
	}
	if _, err := f.writer.ExecContext(f.ctx, "INSERT INTO unrelated(value) VALUES (?)", "unrelated fixture untouched"); err != nil {
		t.Fatal(err)
	}
	if err := VerifySchemaAtStartup(f.ctx, f.writer, SchemaSQLite, false); err != nil {
		t.Fatal(err)
	}
	if err := VerifySchemaAtStartup(f.ctx, f.writer, SchemaSQLite, true); !errors.Is(err, ErrSchemaMissing) {
		t.Fatalf("enabled startup must observe rather than create the schema: %v", err)
	}
	var before int
	if err := f.peer.QueryRowContext(f.ctx, "SELECT COUNT(*) FROM main.sqlite_schema WHERE type='table'").Scan(&before); err != nil || before != 1 {
		t.Fatalf("startup modified the database: tables=%d, err=%v", before, err)
	}
	if err := ProvisionSchema(f.ctx, f.writer, SchemaSQLite); err != nil {
		t.Fatalf("explicit provision: %v", err)
	}
	if err := VerifySchemaAtStartup(f.ctx, f.peer, SchemaSQLite, true); err != nil {
		t.Fatalf("separate handle cannot verify committed schema: %v", err)
	}
	epoch := fenceRegister(t, f)
	fenceFinish(t, f.ctx, f.left, fenceStartChunk(t, f, epoch, 0))
	var version int
	if err := f.peer.QueryRowContext(f.ctx, "PRAGMA main.schema_version").Scan(&version); err != nil {
		t.Fatal(err)
	}
	if err := ProvisionSchema(f.ctx, f.writer, SchemaSQLite); err != nil {
		t.Fatalf("second provision: %v", err)
	}
	var current int
	if err := f.peer.QueryRowContext(f.ctx, "PRAGMA main.schema_version").Scan(&current); err != nil || version != current {
		t.Fatalf("second provision changed schema version: before=%d after=%d, err=%v", version, current, err)
	}
	var sentinel string
	if err := f.peer.QueryRowContext(f.ctx, "SELECT value FROM unrelated").Scan(&sentinel); err != nil || sentinel != "unrelated fixture untouched" {
		t.Fatalf("unrelated fixture changed: %v", err)
	}
	fenceCheckProgress(t, f.ctx, f.right, f.binding, epoch, Progress{Ready, 1, 4})
}

func TestFenceSchemaSQLiteRejectsModifiedCatalogWithoutRepair(t *testing.T) {
	for _, tc := range []struct {
		name       string
		existing   bool
		incompat   string
		connection string
	}{
		{name: "view", incompat: "CREATE VIEW upload_reload_fence_v1 AS SELECT 1 AS bogus"},
		{name: "missing non-null constraint", incompat: strings.Replace(Schema, "operation_key VARCHAR(64) NOT NULL", "operation_key VARCHAR(64)", 1)},
		{name: "dangerous collation", incompat: strings.Replace(Schema, "operation_key VARCHAR(64)", "operation_key VARCHAR(64) COLLATE RTRIM", 1)},
		{name: "unexpected secondary index", existing: true, incompat: "CREATE INDEX upload_fence_unexpected_index ON upload_reload_fence_v1 (next_index)"},
		{name: "main trigger", existing: true, incompat: "CREATE TRIGGER upload_fence_unexpected_trigger AFTER INSERT ON upload_reload_fence_v1 BEGIN SELECT 1; END"},
		{name: "temporary table shadow", existing: true, incompat: "CREATE TEMP TABLE upload_reload_fence_v1 (bogus INT)", connection: "temp"},
		{name: "temporary trigger", existing: true, incompat: "CREATE TEMP TRIGGER upload_fence_temp_trigger AFTER INSERT ON main.upload_reload_fence_v1 BEGIN SELECT 1; END", connection: "temp"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newFenceSQLiteFixture(t, tc.existing)
			if _, err := f.writer.ExecContext(f.ctx, tc.incompat); err != nil {
				t.Fatalf("test schema setup: %v", err)
			}
			var before, after int
			receiver := f.peer
			if tc.connection == "temp" {
				// Only writer's connection holds the temporary object. The app
				// owns a single SQLite connection; a multi-connection user
				// must not create same-name temporary objects on any handle.
				receiver = f.writer
			}
			if err := receiver.QueryRowContext(f.ctx, "PRAGMA main.schema_version").Scan(&before); err != nil {
				t.Fatal(err)
			}
			if err := VerifySchema(f.ctx, receiver, SchemaSQLite); !errors.Is(err, ErrSchemaMismatch) {
				t.Fatalf("read-only verify accepted modified catalog: %v", err)
			}
			if err := ProvisionSchema(f.ctx, receiver, SchemaSQLite); !errors.Is(err, ErrSchemaMismatch) {
				t.Fatalf("explicit install attempted to repair modified catalog: %v", err)
			}
			if err := receiver.QueryRowContext(f.ctx, "PRAGMA main.schema_version").Scan(&after); err != nil || before != after {
				t.Fatalf("rejection changed schema: before=%d after=%d err=%v", before, after, err)
			}
		})
	}
}

func TestFenceSchemaSQLiteMissingCatalogWithClosedCapabilityIsNotEligible(t *testing.T) {
	f := newFenceSQLiteFixture(t, false)
	if err := f.writer.Close(); err != nil {
		t.Fatal(err)
	}
	err := ProvisionSchema(f.ctx, f.writer, SchemaSQLite)
	if err == nil || errors.Is(err, ErrSchemaMissing) || errors.Is(err, sql.ErrNoRows) {
		t.Fatalf("closed database mistaken for installable schema: %v", err)
	}
	if err := VerifySchema(f.ctx, f.peer, SchemaSQLite); !errors.Is(err, ErrSchemaMissing) {
		t.Fatalf("unowned catalog would have observed a write: %v", err)
	}
}
