//go:build linux && ext_upload_reload_lifecycle_sql && ext_upload_reload_reference_indexes

package reloadretentionverify

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"sort"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/cloudreve/Cloudreve/v4/internal/reloadfence"
	"github.com/cloudreve/Cloudreve/v4/internal/reloadretention"
	"github.com/cloudreve/Cloudreve/v4/inventory"
)

const (
	mariaPrimaryIndex = "ext_reload_retention_file_primary_v1"
	mariaEdgeIndex    = "ext_reload_retention_entity_edge_v1"
	mariaSourceIndex  = "ext_reload_retention_source_v1"
)

func TestUploadReloadLifecycleMariaDBReferenceIndexes(t *testing.T) {
	ctx, writer, peer := openPrivateMariaLifecycleFixture(t)
	if !t.Run("additive-provision-and-unforced-index-searches", func(t *testing.T) {
		verifyMariaReloadReferenceIndexes(t, ctx, writer, peer)
	}) {
		return
	}
	t.Run("due-ready-scanner-cursor", func(t *testing.T) {
		verifyMariaReloadDueScanner(t, ctx, writer, peer)
	})
}

type mariaReloadReferenceTerm struct {
	table, index, column, method, direction, ignored string
	sequence, prefix                                 int
}

func mariaReloadReferenceCatalog(t *testing.T, ctx context.Context, db *sql.DB) []mariaReloadReferenceTerm {
	t.Helper()
	rows, err := db.QueryContext(ctx, `SELECT TABLE_NAME,INDEX_NAME,COLUMN_NAME,INDEX_TYPE,COLLATION,IGNORED,SEQ_IN_INDEX,COALESCE(SUB_PART,0)
		FROM information_schema.STATISTICS WHERE TABLE_SCHEMA=DATABASE() AND TABLE_NAME IN ('files','file_entities','entities')
		ORDER BY BINARY TABLE_NAME,BINARY INDEX_NAME,SEQ_IN_INDEX`)
	requireOK(t, err)
	defer rows.Close()
	var catalog []mariaReloadReferenceTerm
	for rows.Next() {
		var r mariaReloadReferenceTerm
		requireOK(t, rows.Scan(&r.table, &r.index, &r.column, &r.method, &r.direction, &r.ignored, &r.sequence, &r.prefix))
		catalog = append(catalog, r)
	}
	requireOK(t, rows.Err())
	return catalog
}

func verifyMariaReloadReferenceIndexes(t *testing.T, ctx context.Context, writer, peer *sql.DB) {
	t.Helper()
	// A synthetic subset of the stock key columns. No Ent or existing app
	// tables are imported. Deliberately avoid redundant secondary key paths
	// so normal EXPLAIN must identify the added reverse-edge lookup itself.
	execSQL(t, ctx, writer, `CREATE TABLE files (id BIGINT NOT NULL PRIMARY KEY, primary_entity BIGINT) ENGINE=InnoDB`)
	execSQL(t, ctx, writer, `CREATE TABLE file_entities (file_id BIGINT NOT NULL, entity_id BIGINT NOT NULL,
		PRIMARY KEY(file_id,entity_id)) ENGINE=InnoDB`)
	execSQL(t, ctx, writer, `CREATE TABLE entities (id BIGINT NOT NULL PRIMARY KEY, source TEXT NOT NULL)
		ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin`)
	execSQL(t, ctx, writer, `CREATE INDEX fixture_short_source ON entities(source(190))`)
	// The private account has INDEX, not ALTER. Create the synthetic
	// decoy with its final visibility without expanding its grants.
	execSQL(t, ctx, writer, `CREATE INDEX fixture_ignored_source ON entities(source(191)) IGNORED`)
	// The numerical indexes are created first so source is the only missing
	// capability when both competing prefixes are present.
	execSQL(t, ctx, writer, `CREATE INDEX fixture_primary ON files(primary_entity)`)
	execSQL(t, ctx, writer, `CREATE INDEX fixture_edges ON file_entities(entity_id,file_id)`)
	before := mariaReloadReferenceCatalog(t, ctx, peer)
	if err := inventory.VerifyReloadRetentionReferenceIndexes(ctx, peer, reloadretention.MariaDB); !errors.Is(err, inventory.ErrReloadRetentionReferenceIndexesMissing) {
		t.Fatalf("190-character and ignored prefixes unexpectedly admitted: %v", err)
	}
	same(t, mariaReloadReferenceCatalog(t, ctx, peer), before)
	execSQL(t, ctx, writer, `DROP INDEX fixture_primary ON files`)
	execSQL(t, ctx, writer, `DROP INDEX fixture_edges ON file_entities`)
	before = mariaReloadReferenceCatalog(t, ctx, peer)
	requireOK(t, inventory.ProvisionReloadRetentionReferenceIndexes(ctx, writer, reloadretention.MariaDB))
	requireOK(t, inventory.VerifyReloadRetentionReferenceIndexes(ctx, peer, reloadretention.MariaDB))
	installed := mariaReloadReferenceCatalog(t, ctx, peer)
	var added, unchanged []mariaReloadReferenceTerm
	for _, term := range installed {
		switch term.index {
		case mariaPrimaryIndex, mariaEdgeIndex, mariaSourceIndex:
			added = append(added, term)
		default:
			unchanged = append(unchanged, term)
		}
	}
	same(t, unchanged, before)
	same(t, added, []mariaReloadReferenceTerm{
		{"entities", mariaSourceIndex, "source", "BTREE", "A", "NO", 1, 191},
		{"file_entities", mariaEdgeIndex, "entity_id", "BTREE", "A", "NO", 1, 0},
		{"file_entities", mariaEdgeIndex, "file_id", "BTREE", "A", "NO", 2, 0},
		{"files", mariaPrimaryIndex, "primary_entity", "BTREE", "A", "NO", 1, 0},
	})
	requireOK(t, inventory.ProvisionReloadRetentionReferenceIndexes(ctx, writer, reloadretention.MariaDB))
	same(t, mariaReloadReferenceCatalog(t, ctx, peer), installed)

	// Retire only the deliberately short decoy to isolate ordinary selection.
	// A real prefix key can still share a candidate with a longer value; SQL
	// must perform residual full-value comparison on the independent reader.
	execSQL(t, ctx, writer, `DROP INDEX fixture_short_source ON entities`)
	const total, target = 4096, 1537
	const prefix = "/reserved/"
	newSource := func(id int) string {
		return prefix + strings.Repeat("界", inventory.ReloadRetentionMariaSourcePrefixChars-len(prefix)-16) + fmt.Sprintf("%016x", id)
	}
	source := newSource(target)
	if !utf8.ValidString(source) || utf8.RuneCountInString(source) != 191 || len(source) <= 191 {
		t.Fatal("fixture source does not exercise the 191-character Unicode endpoint")
	}
	const batch = 128
	placeholders := strings.TrimSuffix(strings.Repeat("(?,?),", batch), ",")
	for start := 1; start <= total; start += batch {
		args := make([]any, 0, batch*2)
		for id := start; id < start+batch; id++ {
			args = append(args, id, newSource(id))
		}
		execSQL(t, ctx, writer, `INSERT INTO entities(id,source) VALUES `+placeholders, args...)
	}
	execSQL(t, ctx, writer, `INSERT INTO files(id,primary_entity) SELECT id+10000,id FROM entities`)
	execSQL(t, ctx, writer, `INSERT INTO file_entities(file_id,entity_id) SELECT id,primary_entity FROM files`)
	execSQL(t, ctx, writer, `INSERT INTO entities(id,source) VALUES (?,?)`, total+1, source+"/longer")
	execSQL(t, ctx, writer, `ANALYZE TABLE files, file_entities, entities`)

	for _, q := range []struct {
		statement, table, index string
		arg                     any
		id                      int
	}{
		{`SELECT id FROM files WHERE primary_entity=? LIMIT 1`, "files", mariaPrimaryIndex, target, target + 10000},
		{`SELECT file_id FROM file_entities WHERE entity_id=? ORDER BY file_id LIMIT 1`, "file_entities", mariaEdgeIndex, target, target + 10000},
		{`SELECT id FROM entities WHERE source=? LIMIT 2`, "entities", mariaSourceIndex, source, target},
	} {
		checkMariaReloadReferencePlan(t, ctx, peer, q.statement, q.table, q.index, q.arg)
		rows, err := peer.QueryContext(ctx, q.statement, q.arg)
		requireOK(t, err)
		var ids []int
		for rows.Next() {
			var id int
			if err := rows.Scan(&id); err != nil {
				_ = rows.Close()
				t.Fatal(err)
			}
			ids = append(ids, id)
		}
		requireOK(t, errors.Join(rows.Err(), rows.Close()))
		same(t, ids, []int{q.id})
	}

	// A canonical conflict must not be concealed by a newly visible,
	// otherwise completely valid equivalent prefix.
	execSQL(t, ctx, writer, `CREATE INDEX fixture_visible_source ON entities(source(191))`)
	execSQL(t, ctx, writer, `DROP INDEX `+mariaSourceIndex+` ON entities`)
	execSQL(t, ctx, writer, `CREATE INDEX `+mariaSourceIndex+` ON entities(source(191)) IGNORED`)
	conflicting := mariaReloadReferenceCatalog(t, ctx, peer)
	if err := inventory.VerifyReloadRetentionReferenceIndexes(ctx, peer, reloadretention.MariaDB); !errors.Is(err, inventory.ErrReloadRetentionReferenceIndexConflict) {
		t.Fatalf("ignored canonical prefix concealed by usable equivalent: %v", err)
	}
	if err := inventory.ProvisionReloadRetentionReferenceIndexes(ctx, writer, reloadretention.MariaDB); !errors.Is(err, inventory.ErrReloadRetentionReferenceIndexConflict) {
		t.Fatalf("provision did not fail closed on ignored canonical prefix: %v", err)
	}
	same(t, mariaReloadReferenceCatalog(t, ctx, peer), conflicting)
}

func checkMariaReloadReferencePlan(t *testing.T, ctx context.Context, db *sql.DB, statement, table, index string, arg any) {
	t.Helper()
	rows, err := db.QueryContext(ctx, "EXPLAIN "+statement, arg)
	requireOK(t, err)
	defer rows.Close()
	columns, err := rows.Columns()
	requireOK(t, err)
	if !rows.Next() {
		t.Fatalf("missing MariaDB plan for %s: %v", table, rows.Err())
	}
	values := make([]sql.NullString, len(columns))
	dest := make([]any, len(values))
	for i := range values {
		dest[i] = &values[i]
	}
	requireOK(t, rows.Scan(dest...))
	if rows.Next() {
		t.Fatalf("plan for %s has unexpected extra operators", table)
	}
	requireOK(t, rows.Err())
	plan := make(map[string]string, len(columns))
	for i, col := range columns {
		plan[strings.ToLower(col)] = values[i].String
	}
	access := strings.ToLower(plan["type"])
	if plan["table"] != table || plan["key"] != index || (access != "ref" && access != "range") ||
		table == "file_entities" && strings.Contains(strings.ToLower(plan["extra"]), "filesort") {
		t.Fatalf("ordinary MariaDB plan on %s did not perform the expected bounded lookup: key=%q, access=%q, extra=%q",
			table, plan["key"], access, plan["extra"])
	}
	t.Logf("ordinary MariaDB plan: table=%s key=%s access=%s", table, index, access)
}

func verifyMariaReloadDueScanner(t *testing.T, ctx context.Context, writer, peer *sql.DB) {
	t.Helper()
	requireOK(t, uploadfence.ProvisionSchema(ctx, writer, uploadfence.SchemaMariaDB))
	requireOK(t, reloadretention.ProvisionSchema(ctx, writer, reloadretention.MariaDB))
	store := uploadfence.New(writer)
	const cutoff = int64(2000000000)
	var want []reloadretention.Ready
	for i, expiry := range []int64{cutoff - 1, cutoff - 1, cutoff, cutoff + 1} {
		r := item(t, int64(i+71), expiry)
		tx := begin(t, ctx, writer)
		epoch, err := store.RegisterOn(ctx, r.binding, outerTx{tx})
		requireOK(t, err)
		requireOK(t, reloadretention.InsertRegistrationOn(ctx, tx, r.meta))
		requireOK(t, tx.Commit())
		if expiry <= cutoff {
			want = append(want, reloadretention.Ready{Registration: r.meta, EpochKey: ident(epoch), NextIndex: 0})
		}
	}
	sort.Slice(want, func(i, j int) bool {
		a, b := want[i], want[j]
		return a.ExpiresUnix < b.ExpiresUnix || a.ExpiresUnix == b.ExpiresUnix && a.SessionKey < b.SessionKey
	})
	var after reloadretention.Cursor
	for _, expected := range want {
		got, next, end, err := reloadretention.ScanDueReadySlot(ctx, peer, cutoff, after)
		requireOK(t, err)
		if end || got != expected || next != expected.Cursor() {
			t.Fatal("due scanner did not return the next expected registered ready slot")
		}
		after = next
	}
	got, next, end, err := reloadretention.ScanDueReadySlot(ctx, peer, cutoff, after)
	requireOK(t, err)
	if !end || got != (reloadretention.Ready{}) || next != (reloadretention.Cursor{}) {
		t.Fatal("due scanner did not exhaust cleanly or admitted a future record")
	}
}
