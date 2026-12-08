package reloadretention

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

func sample() Registration {
	return Registration{
		SessionKey: strings.Repeat("a", 64), BindingKey: strings.Repeat("b", 64), LocatorKey: strings.Repeat("c", 64),
		OwnerID: 1, FileID: 2, EntityID: 3, PolicyID: 4, ExpiresUnix: 100, TotalBytes: 11, ChunkBytes: 4,
	}
}

type insertion struct {
	query  string
	args   []any
	result sql.Result
	err    error
}

func (i *insertion) ExecContext(_ context.Context, query string, args ...any) (sql.Result, error) {
	i.query, i.args = query, args
	return i.result, i.err
}

func TestRegistrationOnlyInsertsAnExactImmutableTuple(t *testing.T) {
	ctx := context.Background()
	executor := &insertion{result: driver.RowsAffected(1)}
	item := sample()
	if err := InsertRegistrationOn(ctx, executor, item); err != nil {
		t.Fatal(err)
	}
	if executor.query != "INSERT INTO upload_reload_retention_v1 (session_key,binding_key,locator_key,owner_id,file_id,entity_id,policy_id,expires_unix,total_bytes,chunk_bytes) VALUES (?,?,?,?,?,?,?,?,?,?)" ||
		!reflect.DeepEqual(executor.args, []any{item.SessionKey, item.BindingKey, item.LocatorKey, int64(1), int64(2), int64(3), int64(4), int64(100), int64(11), int64(4)}) {
		t.Fatal("insertion did not use only exact companion placeholders and immutable metadata")
	}
	for _, result := range []sql.Result{nil, driver.RowsAffected(0), driver.RowsAffected(2)} {
		if err := InsertRegistrationOn(ctx, &insertion{result: result}, item); !errors.Is(err, ErrRegistration) {
			t.Fatalf("did not refuse non-single insert: %v", err)
		}
	}
	duplicate := errors.New("synthetic duplicate")
	if err := InsertRegistrationOn(ctx, &insertion{err: duplicate}, item); !errors.Is(err, duplicate) {
		t.Fatalf("duplicate did not propagate: %v", err)
	}
	var unavailable *insertion
	if err := InsertRegistrationOn(ctx, unavailable, item); !errors.Is(err, ErrCapability) {
		t.Fatalf("nil outer capability did not refuse: %v", err)
	}
}

func TestRegistrationRejectsRawIdentifiersAndInvalidGeometry(t *testing.T) {
	for _, change := range []func(*Registration){
		func(r *Registration) { r.SessionKey = "00000000-0000-8000-8000-000000000000" },
		func(r *Registration) { r.BindingKey = strings.Repeat("0", 64) },
		func(r *Registration) { r.LocatorKey = "../example/content" },
		func(r *Registration) { r.LocatorKey = r.SessionKey },
		func(r *Registration) { r.SessionKey = strings.Repeat("A", 64) },
		func(r *Registration) { r.BindingKey += "\n" },
		func(r *Registration) { r.OwnerID = 0 },
		func(r *Registration) { r.FileID = -1 },
		func(r *Registration) { r.EntityID = 0 },
		func(r *Registration) { r.PolicyID = -1 },
		func(r *Registration) { r.ExpiresUnix = 0 },
		func(r *Registration) { r.TotalBytes = (1 << 53) },
		func(r *Registration) { r.ChunkBytes = 0 },
		func(r *Registration) { r.ChunkBytes = r.TotalBytes },
	} {
		item := sample()
		change(&item)
		executor := &insertion{result: driver.RowsAffected(1)}
		if err := InsertRegistrationOn(context.Background(), executor, item); !errors.Is(err, ErrRegistration) || executor.query != "" {
			t.Fatalf("invalid registration reached SQL: %v", err)
		}
	}
}

// A scripted database/sql driver checks SQL/transaction boundaries without
// connecting to a server or exercising real SQLite/MariaDB locking.
type step struct {
	query  string
	args   []driver.Value
	width  int
	rows   [][]driver.Value
	isExec bool
	err    error
}

type script struct {
	calls []step
	at    int
}

type connection struct{ script *script }

func (s *script) Connect(context.Context) (driver.Conn, error) { return &connection{s}, nil }
func (s *script) Driver() driver.Driver                        { return &connection{s} }
func (*connection) Open(string) (driver.Conn, error)           { return nil, errors.New("connector only") }
func (*connection) Prepare(string) (driver.Stmt, error)        { return nil, errors.New("no prepare") }
func (*connection) Begin() (driver.Tx, error)                  { return nil, errors.New("no transaction") }
func (*connection) Close() error                               { return nil }

func (c *connection) match(query string, args []driver.NamedValue, exec bool) (step, error) {
	if c.script.at >= len(c.script.calls) {
		return step{}, errors.New("unexpected SQL")
	}
	want := c.script.calls[c.script.at]
	c.script.at++
	if want.query != query || want.isExec != exec || len(args) != len(want.args) {
		return step{}, fmt.Errorf("wrong SQL shape: %s", query)
	}
	for i, value := range args {
		if value.Value != want.args[i] {
			return step{}, errors.New("unexpected SQL argument")
		}
	}
	return want, want.err
}

func (c *connection) ExecContext(_ context.Context, q string, args []driver.NamedValue) (driver.Result, error) {
	_, err := c.match(q, args, true)
	return driver.RowsAffected(0), err
}

func (c *connection) QueryContext(_ context.Context, q string, args []driver.NamedValue) (driver.Rows, error) {
	m, err := c.match(q, args, false)
	if err != nil {
		return nil, err
	}
	return &resultRows{make([]string, m.width), m.rows}, nil
}

type resultRows struct {
	columns []string
	values  [][]driver.Value
}

func (r *resultRows) Columns() []string { return r.columns }
func (*resultRows) Close() error        { return nil }
func (r *resultRows) Next(v []driver.Value) error {
	if len(r.values) == 0 {
		return io.EOF
	}
	copy(v, r.values[0])
	r.values = r.values[1:]
	return nil
}

func mockDB(t *testing.T, calls ...step) *sql.DB {
	t.Helper()
	s := &script{calls: calls}
	db := sql.OpenDB(s)
	t.Cleanup(func() {
		_ = db.Close()
		if s.at != len(s.calls) {
			t.Errorf("used %d of %d scripted calls", s.at, len(s.calls))
		}
	})
	return db
}

func TestDueDiscoveryUsesExactJoinBoundedOrderAndCursor(t *testing.T) {
	for _, requirement := range []string{
		"INNER JOIN upload_reload_fence_v1", "f.session_key=r.session_key AND f.binding_key=r.binding_key",
		"r.expires_unix<=?", "f.fence_state=?", "f.operation_key=?", "f.next_index>=0",
	} {
		if !strings.Contains(dueBase, requirement) {
			t.Fatalf("missing due filter %s", requirement)
		}
	}
	if !strings.Contains(dueAfter, "r.expires_unix=? AND r.session_key>?") ||
		dueOrder != " ORDER BY r.expires_unix,r.session_key LIMIT ?" {
		t.Fatal("missing deterministic bounded paging")
	}
	item := sample()
	second := item
	second.SessionKey = strings.Repeat("d", 64)
	second.LocatorKey = strings.Repeat("e", 64)
	second.FileID, second.EntityID = 5, 6
	db := mockDB(t,
		step{query: dueBase + dueOrder, args: []driver.Value{int64(100), "ready", "", int64(1)}, width: 14, rows: [][]driver.Value{dueRow(item, 2)}},
		step{query: dueBase + dueAfter + dueOrder,
			args:  []driver.Value{int64(100), "ready", "", int64(100), int64(100), item.SessionKey, int64(5)},
			width: 14, rows: [][]driver.Value{dueRow(second, 0)}},
		step{query: dueBase + dueOrder, args: []driver.Value{int64(99), "ready", "", int64(1)}, width: 14},
	)
	ctx := context.Background()
	firstPage, err := FindDueReady(ctx, db, 100, Cursor{}, 1)
	if err != nil || len(firstPage) != 1 || firstPage[0].Registration != item || firstPage[0].NextIndex != 2 {
		t.Fatalf("first due page: %#v %v", firstPage, err)
	}
	page, err := FindDueReady(ctx, db, 100, firstPage[0].Cursor(), 5)
	if err != nil || len(page) != 1 || page[0].Registration != second || page[0].NextIndex != 0 {
		t.Fatalf("tied-time cursor page: %#v %v", page, err)
	}
	empty, err := FindDueReady(ctx, db, 99, Cursor{}, 1)
	if err != nil || len(empty) != 0 {
		t.Fatalf("empty join page: %#v %v", empty, err)
	}
}

func dueRow(r Registration, next int64) []driver.Value {
	return []driver.Value{r.SessionKey, r.BindingKey, r.LocatorKey, r.OwnerID, r.FileID, r.EntityID, r.PolicyID,
		r.ExpiresUnix, r.TotalBytes, r.ChunkBytes, strings.Repeat("f", 64), next, "ready", ""}
}

func TestDueDiscoveryRefusesInvalidPagesAndAnyMalformedMatch(t *testing.T) {
	ctx := context.Background()
	item := sample()
	if out, err := FindDueReady(ctx, mockDB(t), 100, Cursor{}, MaxDuePage+1); out != nil || !errors.Is(err, ErrDuePage) {
		t.Fatalf("page limit was not refused: %#v %v", out, err)
	}
	if out, err := FindDueReady(ctx, mockDB(t), 100, Cursor{101, item.SessionKey}, 1); out != nil || !errors.Is(err, ErrDuePage) {
		t.Fatalf("cursor beyond cutoff was not refused: %#v %v", out, err)
	}
	for _, change := range []func([]driver.Value){
		func(row []driver.Value) { row[7] = int64(101) },
		func(row []driver.Value) { row[9] = int64(0) },
		func(row []driver.Value) { row[10] = "invalid epoch" },
		func(row []driver.Value) { row[11] = int64(-1) },
		func(row []driver.Value) { row[11] = int64(3) }, // already full, not a Ready prefix
		func(row []driver.Value) { row[12] = "writing" },
		func(row []driver.Value) { row[13] = " " }, // a nonempty operation must never match
	} {
		bad := dueRow(item, 2)
		change(bad)
		db := mockDB(t, step{query: dueBase + dueOrder, args: []driver.Value{int64(100), "ready", "", int64(1)}, width: 14, rows: [][]driver.Value{bad}})
		if out, err := FindDueReady(ctx, db, 100, Cursor{}, 1); out != nil || !errors.Is(err, ErrDuePage) {
			t.Fatalf("malformed row was admitted: %#v %v", out, err)
		}
	}
	duplicate := dueRow(sample(), 0)
	db := mockDB(t, step{query: dueBase + dueOrder, args: []driver.Value{int64(100), "ready", "", int64(3)}, width: 14,
		rows: [][]driver.Value{duplicate, duplicate}})
	if out, err := FindDueReady(ctx, db, 100, Cursor{}, 3); out != nil || !errors.Is(err, ErrDuePage) {
		t.Fatalf("duplicate joined row did not invalidate whole page: %#v %v", out, err)
	}
}
