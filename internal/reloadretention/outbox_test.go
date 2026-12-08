package reloadretention

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"errors"
	"reflect"
	"strings"
	"testing"
)

type writespecific struct {
	query  string
	args   []any
	result sql.Result
	err    error
}

type fakeOuterWrite struct {
	planned []writespecific
	got     []writespecific
}

func (w *fakeOuterWrite) ExecContext(_ context.Context, q string, args ...any) (sql.Result, error) {
	i := len(w.got)
	w.got = append(w.got, writespecific{query: q, args: args})
	if i >= len(w.planned) {
		return nil, errors.New("unexpected additional write")
	}
	return w.planned[i].result, w.planned[i].err
}

func cleanupSample(t *testing.T) PendingCleanup {
	t.Helper()
	r := sample()
	key, err := PhysicalIdentityKey(r.LocatorKey, 5, 7, 8)
	if err != nil {
		t.Fatal(err)
	}
	return PendingCleanup{
		Ready:       Ready{Registration: r, EpochKey: strings.Repeat("d", 64), NextIndex: 2},
		RetiredUnix: 104,
		Physical:    PhysicalDisposition{Present: true, IdentityKey: key, ExpectedBytes: 8},
	}
}

func TestRetireReadyExactCASBeforeOutbox(t *testing.T) {
	ctx := context.Background()
	pending := cleanupSample(t)
	outer := &fakeOuterWrite{planned: []writespecific{{result: driver.RowsAffected(1)}, {result: driver.RowsAffected(1)}}}
	p, err := RetireReadyOn(ctx, outer, pending.Ready, 102, pending.RetiredUnix, pending.Physical)
	if err != nil || p != pending || len(outer.got) != 2 {
		t.Fatalf("retirement returned %v (%d writes)", err, len(outer.got))
	}
	first := outer.got[0]
	second := outer.got[1]
	want := []any{"canceled", p.SessionKey, p.BindingKey, p.EpochKey, "ready", "", int64(2),
		p.SessionKey, p.BindingKey, p.LocatorKey, int64(1), int64(2), int64(3), int64(4),
		int64(100), int64(11), int64(4), int64(102)}
	if !reflect.DeepEqual(first.args, want) {
		t.Fatal("CAS did not bind immutable registration, ready fence, and cutoff")
	}
	for _, predicate := range []string{
		"UPDATE upload_reload_fence_v1 SET fence_state=? WHERE session_key=? AND binding_key=? AND epoch_key=?",
		"AND fence_state=? AND operation_key=? AND next_index=? AND EXISTS (SELECT 1 FROM upload_reload_retention_v1",
		"r.session_key=? AND r.binding_key=? AND r.locator_key=? AND r.owner_id=?",
		"r.file_id=? AND r.entity_id=? AND r.policy_id=? AND r.expires_unix=?",
		"r.total_bytes=? AND r.chunk_bytes=? AND r.expires_unix<=?",
	} {
		if !strings.Contains(first.query, predicate) {
			t.Fatalf("missing CAS guard: %s", predicate)
		}
	}
	wantOutbox := []any{p.SessionKey, p.BindingKey, p.LocatorKey, int64(1), int64(2), int64(3), int64(4),
		int64(100), int64(11), int64(4), p.EpochKey, int64(2), int64(104), int64(1), p.Physical.IdentityKey, int64(8)}
	if !strings.HasPrefix(second.query, "INSERT INTO upload_reload_cleanup_v1 ") || !reflect.DeepEqual(second.args, wantOutbox) {
		t.Fatal("outbox did not retain the exact opaque physical disposition")
	}
}

func TestRetireReadyMissOrInsertErrorDoNotReturnAuthority(t *testing.T) {
	ctx := context.Background()
	p := cleanupSample(t)
	insertErr := errors.New("injected outbox insert error")
	for _, tc := range []struct {
		calls []writespecific
		err   error
	}{
		{[]writespecific{{result: driver.RowsAffected(0)}}, ErrCleanupStale},
		{[]writespecific{{result: driver.RowsAffected(2)}}, ErrCleanupStale},
		{[]writespecific{{result: driver.RowsAffected(1)}, {err: insertErr}}, insertErr},
		{[]writespecific{{result: driver.RowsAffected(1)}, {result: driver.RowsAffected(0)}}, ErrCleanupStale},
	} {
		outer := &fakeOuterWrite{planned: tc.calls}
		got, err := RetireReadyOn(ctx, outer, p.Ready, p.ExpiresUnix, p.RetiredUnix, p.Physical)
		if !errors.Is(err, tc.err) || got != (PendingCleanup{}) || len(outer.got) != len(tc.calls) {
			t.Fatalf("failed retirement disclosed authority or wrote again: %v (%d writes)", err, len(outer.got))
		}
	}
}

func TestRetireReadyRejectsUnknownPhysicalStateAndAutocommit(t *testing.T) {
	ctx := context.Background()
	outer := &fakeOuterWrite{}
	p := cleanupSample(t)
	for _, tc := range []struct {
		cutoff int64
		change func(*PendingCleanup)
	}{
		{0, func(*PendingCleanup) {}},
		{99, func(*PendingCleanup) {}},
		{105, func(*PendingCleanup) {}},
		{102, func(p *PendingCleanup) { p.EpochKey = "raw-lease" }},
		{102, func(p *PendingCleanup) { p.NextIndex = 3 }},
		{102, func(p *PendingCleanup) { p.Physical = PhysicalDisposition{} }},
		{102, func(p *PendingCleanup) { p.Physical.ExpectedBytes++ }},
		{102, func(p *PendingCleanup) { p.Physical.IdentityKey = p.LocatorKey }},
		{102, func(p *PendingCleanup) { p.NextIndex = 0; p.Physical.ExpectedBytes = 0 }},
	} {
		bad := p
		tc.change(&bad)
		if _, err := RetireReadyOn(ctx, outer, bad.Ready, tc.cutoff, bad.RetiredUnix, bad.Physical); !errors.Is(err, ErrCleanupProof) {
			t.Fatalf("unsafe observation/cutoff not refused: %v", err)
		}
	}
	if len(outer.got) != 0 {
		t.Fatal("unsafe input reached SQL")
	}
	db := mockDB(t)
	if _, err := RetireReadyOn(ctx, db, p.Ready, p.ExpiresUnix, p.RetiredUnix, p.Physical); !errors.Is(err, ErrCapability) {
		t.Fatalf("pool was incorrectly accepted as outer write transaction: %v", err)
	}
	if err := AcknowledgeCleanupOn(ctx, db, p, absenceSample(p)); !errors.Is(err, ErrCapability) {
		t.Fatalf("ack unexpectedly accepted autocommit: %v", err)
	}
	p.NextIndex, p.Physical = 0, PhysicalDisposition{}
	outer.planned = []writespecific{{result: driver.RowsAffected(1)}, {result: driver.RowsAffected(1)}}
	if want, err := RetireReadyOn(ctx, outer, p.Ready, p.ExpiresUnix, p.RetiredUnix, p.Physical); err != nil || want != p {
		t.Fatalf("exact zero-prefix/absent observation was refused: %v", err)
	}
}

func TestPhysicalIdentityBindsLocatorInodeDeviceAndSize(t *testing.T) {
	r := sample()
	first, err := PhysicalIdentityKey(r.LocatorKey, 5, 7, 8)
	if err != nil || !digestKey(first) {
		t.Fatal("missing physical digest")
	}
	for _, tc := range []struct {
		locator string
		device  uint64
		inode   uint64
		size    int64
	}{
		{r.SessionKey, 5, 7, 8}, {r.LocatorKey, 6, 7, 8}, {r.LocatorKey, 5, 8, 8}, {r.LocatorKey, 5, 7, 9},
	} {
		got, err := PhysicalIdentityKey(tc.locator, tc.device, tc.inode, tc.size)
		if err != nil || got == first {
			t.Fatal("the digest did not bind all physical identity fields")
		}
	}
	if _, err := PhysicalIdentityKey(r.LocatorKey, 5, 0, 8); !errors.Is(err, ErrCleanupProof) {
		t.Fatal("invalid zero inode was accepted")
	}
}

func pendingRowMock(p PendingCleanup) []driver.Value {
	part := cleanupArgs(p)
	result := make([]driver.Value, 0, len(part)+3)
	for _, v := range part {
		result = append(result, v)
	}
	return append(result, nil, "canceled", "")
}

func TestFindPendingCleanupBoundedOrderedExactAuthority(t *testing.T) {
	p := cleanupSample(t)
	p2 := p
	p2.SessionKey = strings.Repeat("e", 64)
	for _, predicate := range []string{
		"FROM upload_reload_cleanup_v1 AS o INNER JOIN upload_reload_retention_v1 AS r",
		"r.session_key=o.session_key AND r.binding_key=o.binding_key AND r.locator_key=o.locator_key",
		"r.policy_id=o.policy_id AND r.expires_unix=o.expires_unix AND r.total_bytes=o.total_bytes AND r.chunk_bytes=o.chunk_bytes",
		"INNER JOIN upload_reload_fence_v1 AS f ON f.session_key=o.session_key AND f.binding_key=o.binding_key AND f.epoch_key=o.epoch_key AND f.next_index=o.next_index",
		"o.done_unix IS NULL AND f.fence_state=? AND f.operation_key=?",
	} {
		if !strings.Contains(pendingBase, predicate) {
			t.Fatalf("missing pending guard: %s", predicate)
		}
	}
	ctx := context.Background()
	db := mockDB(t,
		step{query: pendingBase + pendingOrder, args: []driver.Value{"canceled", "", int64(1)}, width: 19, rows: [][]driver.Value{pendingRowMock(p)}},
		step{query: pendingBase + pendingAfter + pendingOrder,
			args:  []driver.Value{"canceled", "", p.RetiredUnix, p.RetiredUnix, p.SessionKey, int64(2)},
			width: 19, rows: [][]driver.Value{pendingRowMock(p2)}},
	)
	page, err := FindPendingCleanup(ctx, db, CleanupCursor{}, 1)
	if err != nil || !reflect.DeepEqual(page, []PendingCleanup{p}) {
		t.Fatalf("incorrect first page: %v", err)
	}
	page, err = FindPendingCleanup(ctx, db, p.Cursor(), 2)
	if err != nil || !reflect.DeepEqual(page, []PendingCleanup{p2}) {
		t.Fatalf("same-time session tie was not paged correctly: %v", err)
	}
	for _, n := range []int{0, MaxCleanupPage + 1} {
		if _, err := FindPendingCleanup(ctx, db, CleanupCursor{}, n); !errors.Is(err, ErrCleanupPage) {
			t.Fatal("invalid page range reached SQL")
		}
	}
	bad := pendingRowMock(p2)
	bad[18] = strings.Repeat("f", 64)
	badDB := mockDB(t, step{query: pendingBase + pendingOrder, args: []driver.Value{"canceled", "", int64(2)},
		width: 19, rows: [][]driver.Value{pendingRowMock(p), bad}})
	if page, err := FindPendingCleanup(ctx, badDB, CleanupCursor{}, 2); !errors.Is(err, ErrCleanupPage) || page != nil {
		t.Fatal("a malformed authority returned a partial actionable page")
	}
	repeatedDB := mockDB(t, step{query: pendingBase + pendingOrder, args: []driver.Value{"canceled", "", int64(2)},
		width: 19, rows: [][]driver.Value{pendingRowMock(p), pendingRowMock(p)}})
	if page, err := FindPendingCleanup(ctx, repeatedDB, CleanupCursor{}, 2); !errors.Is(err, ErrCleanupPage) || page != nil {
		t.Fatal("duplicate pending cursor remained actionable")
	}
}

func absenceSample(p PendingCleanup) CleanupProof {
	return CleanupProof{ConfirmedAbsent: true, ObservedUnix: p.RetiredUnix + 1, LocatorKey: p.LocatorKey, IdentityKey: p.Physical.IdentityKey}
}

func TestAckRequiresExactAbsenceAndLeavesTombstone(t *testing.T) {
	ctx := context.Background()
	p := cleanupSample(t)
	outer := &fakeOuterWrite{planned: []writespecific{{result: driver.RowsAffected(1)}, {result: driver.RowsAffected(0)}}}
	for _, change := range []func(*CleanupProof){
		func(proof *CleanupProof) { proof.ConfirmedAbsent = false },
		func(proof *CleanupProof) { proof.ObservedUnix = p.RetiredUnix - 1 },
		func(proof *CleanupProof) { proof.LocatorKey = p.BindingKey },
		func(proof *CleanupProof) { proof.IdentityKey = "" },
	} {
		proof := absenceSample(p)
		change(&proof)
		if err := AcknowledgeCleanupOn(ctx, outer, p, proof); !errors.Is(err, ErrCleanupProof) || len(outer.got) != 0 {
			t.Fatal("unproved absence reached SQL")
		}
	}
	proof := absenceSample(p)
	if err := AcknowledgeCleanupOn(ctx, outer, p, proof); err != nil || len(outer.got) != 1 {
		t.Fatalf("exact acknowledgement failed: %v", err)
	}
	written := outer.got[0]
	for _, fragment := range []string{
		"UPDATE upload_reload_cleanup_v1 SET done_unix=? WHERE done_unix IS NULL",
		"next_index=? AND retired_unix=? AND physical_present=? AND physical_identity_key=? AND expected_bytes=?",
		"EXISTS (SELECT 1 FROM upload_reload_retention_v1",
		"EXISTS (SELECT 1 FROM upload_reload_fence_v1",
	} {
		if !strings.Contains(written.query, fragment) {
			t.Fatalf("ack omitted %s", fragment)
		}
	}
	if len(written.args) != 33 || written.args[0] != proof.ObservedUnix || written.args[15] != proof.IdentityKey ||
		written.args[29] != p.EpochKey || written.args[31] != "canceled" || written.args[32] != "" {
		t.Fatal("ack did not bind observation and canceled exact authority")
	}
	if err := AcknowledgeCleanupOn(ctx, outer, p, proof); !errors.Is(err, ErrCleanupStale) {
		t.Fatal("stale/replayed ack should not succeed")
	}
}

func TestOutboxDDLIsIsolatedAndIndexed(t *testing.T) {
	sqlite, err := OutboxDDL(SQLite)
	if err != nil || len(sqlite) != 2 {
		t.Fatalf("SQLite outbox DDL: %v", err)
	}
	maria, err := OutboxDDL(MariaDB)
	if err != nil || len(maria) != 1 {
		t.Fatalf("MariaDB outbox DDL: %v", err)
	}
	if !strings.HasPrefix(sqlite[0], "CREATE TABLE IF NOT EXISTS upload_reload_cleanup_v1 ") ||
		!strings.Contains(sqlite[1], "(done_unix, retired_unix, session_key)") ||
		!strings.Contains(maria[0], "(done_unix, retired_unix, session_key)) ENGINE=InnoDB") ||
		strings.Count(maria[0], "VARBINARY(64)") != 5 ||
		strings.Contains(strings.Join(append(sqlite, maria...), " "), "upload_reload_fence_v1") {
		t.Fatal("outbox DDL violated additive schema or required binary/index agreement")
	}
	if _, err := OutboxDDL("unrecognized"); !errors.Is(err, ErrDialect) {
		t.Fatal("unknown dialect should fail closed")
	}
}
