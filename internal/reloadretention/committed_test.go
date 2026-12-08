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

type committedWitness func(context.Context, Registration, PhysicalDisposition) (Database, error)

func (w committedWitness) ProveCommittedOrphanOn(ctx context.Context, r Registration, physical PhysicalDisposition) (Database, error) {
	return w(ctx, r, physical)
}

type committedMockTx struct {
	Queryer
	*fakeOuterWrite
}

func committedSample(t *testing.T) CommittedOrphan {
	t.Helper()
	r := sample()
	key, err := PhysicalIdentityKey(r.LocatorKey, 19, 23, r.TotalBytes)
	if err != nil {
		t.Fatal(err)
	}
	return CommittedOrphan{Registration: r, EpochKey: strings.Repeat("d", 64), NextIndex: 3, OrphanedUnix: r.ExpiresUnix - 1,
		Physical: PhysicalDisposition{Present: true, IdentityKey: key, ExpectedBytes: r.TotalBytes}}
}

func committedDriverArgs(input []any) []driver.Value {
	result := make([]driver.Value, 0, len(input))
	for _, v := range input {
		result = append(result, v)
	}
	return result
}

func committedRecordArgs(p CommittedOrphan) []any {
	return append(registrationArgs(p.Registration), p.EpochKey, p.NextIndex, p.OrphanedUnix,
		p.Physical.IdentityKey, p.Physical.ExpectedBytes)
}

func TestCommittedOrphanEnqueueUsesFullCurrentFenceOnly(t *testing.T) {
	ctx := context.Background()
	p := committedSample(t)
	where := append(registrationArgs(p.Registration), "committed", "", int64(3))
	read := step{query: committedOnLookup, args: committedDriverArgs(where), width: 2, rows: [][]driver.Value{{p.EpochKey, int64(3)}}}
	writes := &fakeOuterWrite{planned: []writespecific{{result: driver.RowsAffected(1)}}}
	db := &committedMockTx{Queryer: mockDB(t, read), fakeOuterWrite: writes}
	witness := committedWitness(func(c context.Context, r Registration, d PhysicalDisposition) (Database, error) {
		if c != ctx || r != p.Registration || d != p.Physical {
			t.Fatal("in-transaction witness received changed authority")
		}
		return db, nil
	})
	got, err := EnqueueCommittedOrphanOn(ctx, witness, p.Registration, p.OrphanedUnix, p.Physical)
	if err != nil || got != p || len(writes.got) != 1 {
		t.Fatalf("exact committed handoff failed: %v", err)
	}
	call := writes.got[0]
	want := append([]any{p.OrphanedUnix, p.Physical.IdentityKey, int64(11)}, where...)
	want = append(want, p.EpochKey)
	if !strings.HasPrefix(call.query, "INSERT INTO upload_reload_committed_orphan_v1 ") ||
		!strings.Contains(call.query, "f.fence_state=? AND f.operation_key=? AND f.next_index=? AND f.epoch_key=?") ||
		strings.Contains(call.query, "UPDATE ") || !reflect.DeepEqual(call.args, want) {
		t.Fatal("handoff attempted to mutate v1 or accepted a prefix/unguarded insertion")
	}
}

func TestCommittedOrphanEnqueueRefusesMissingAuthorityAndPrefix(t *testing.T) {
	ctx := context.Background()
	p := committedSample(t)
	called := 0
	witnessErr := errors.New("surviving hidden file reference")
	witness := committedWitness(func(context.Context, Registration, PhysicalDisposition) (Database, error) {
		called++
		return nil, witnessErr
	})
	for _, bad := range []PhysicalDisposition{{}, {Present: true, IdentityKey: p.Physical.IdentityKey, ExpectedBytes: 8},
		{Present: true, IdentityKey: p.LocatorKey, ExpectedBytes: 11}} {
		if got, err := EnqueueCommittedOrphanOn(ctx, witness, p.Registration, p.OrphanedUnix, bad); got != (CommittedOrphan{}) || !errors.Is(err, ErrCommittedOrphanProof) {
			t.Fatalf("non-full physical proof bypass: %v", err)
		}
	}
	if called != 0 {
		t.Fatal("invalid physical input reached application Tx")
	}
	if got, err := EnqueueCommittedOrphanOn(ctx, witness, p.Registration, p.OrphanedUnix, p.Physical); got != (CommittedOrphan{}) || !errors.Is(err, witnessErr) {
		t.Fatalf("application refusal was masked: %v", err)
	}
	pool := mockDB(t)
	if _, err := EnqueueCommittedOrphanOn(ctx, committedWitness(func(context.Context, Registration, PhysicalDisposition) (Database, error) {
		return pool, nil
	}), p.Registration, p.OrphanedUnix, p.Physical); !errors.Is(err, ErrCapability) {
		t.Fatalf("autocommit pool was not rejected: %v", err)
	}
	for _, tt := range []struct {
		queryRows [][]driver.Value
		want      error
	}{
		{nil, ErrCommittedOrphanStale},
		{[][]driver.Value{{p.EpochKey, int64(2)}}, ErrCommittedOrphanProof},
		{[][]driver.Value{{p.EpochKey, int64(3)}, {p.EpochKey, int64(3)}}, ErrSchemaMismatch},
	} {
		where := committedDriverArgs(append(registrationArgs(p.Registration), "committed", "", int64(3)))
		tx := &committedMockTx{Queryer: mockDB(t, step{query: committedOnLookup, args: where, width: 2, rows: tt.queryRows}), fakeOuterWrite: &fakeOuterWrite{}}
		got, err := EnqueueCommittedOrphanOn(ctx, committedWitness(func(context.Context, Registration, PhysicalDisposition) (Database, error) {
			return tx, nil
		}), p.Registration, p.OrphanedUnix, p.Physical)
		if !errors.Is(err, tt.want) || got != (CommittedOrphan{}) || len(tx.got) != 0 {
			t.Fatalf("unmatched or malformed fence gained write authority: %v", err)
		}
	}
}

func TestCommittedOrphanPointPageAndAckCompareExact(t *testing.T) {
	ctx := context.Background()
	p := committedSample(t)
	if _, err := ReadCommittedOrphanExact(ctx, new(sql.Tx), p); !errors.Is(err, ErrCapability) {
		t.Fatal("uncommitted transaction accepted as a committed witness")
	}
	if _, err := FindCommittedOrphans(ctx, new(sql.Tx), CommittedOrphanCursor{}, 1); !errors.Is(err, ErrCapability) {
		t.Fatal("uncommitted transaction accepted as an independent page reader")
	}
	row := append(committedDriverArgs(committedRecordArgs(p)), nil, "committed", "")
	point := committedPending + " AND o.session_key=? LIMIT 2"
	order := committedPending + " ORDER BY o.orphaned_unix,o.session_key LIMIT ?"
	changed := append([]driver.Value(nil), row...)
	changed[13] = strings.Repeat("e", 64)
	db := mockDB(t,
		step{query: point, args: []driver.Value{"committed", "", p.SessionKey}, width: len(row), rows: [][]driver.Value{row}},
		step{query: point, args: []driver.Value{"committed", "", p.SessionKey}, width: len(row), rows: [][]driver.Value{changed}},
		step{query: order, args: []driver.Value{"committed", "", int64(1)}, width: len(row), rows: [][]driver.Value{row}},
		step{query: order, args: []driver.Value{"committed", "", int64(2)}, width: len(row), rows: [][]driver.Value{row, row}},
	)
	if result, err := ReadCommittedOrphanExact(ctx, db, p); err != nil || result != p {
		t.Fatalf("point read failed: %v", err)
	}
	if result, err := ReadCommittedOrphanExact(ctx, db, p); !errors.Is(err, ErrCommittedOrphanStale) || result != (CommittedOrphan{}) {
		t.Fatal("changed physical handoff was admitted")
	}
	if page, err := FindCommittedOrphans(ctx, db, CommittedOrphanCursor{}, 1); err != nil || !reflect.DeepEqual(page, []CommittedOrphan{p}) {
		t.Fatalf("bounded page failed: %v", err)
	}
	if page, err := FindCommittedOrphans(ctx, db, CommittedOrphanCursor{}, 2); !errors.Is(err, ErrCommittedOrphanPage) || page != nil {
		t.Fatal("duplicate row escaped as part of a partially checked page")
	}
	if _, err := FindCommittedOrphans(ctx, db, CommittedOrphanCursor{}, MaxCommittedOrphanPage+1); !errors.Is(err, ErrCommittedOrphanPage) {
		t.Fatal("unbounded page was admitted")
	}
	proof := CleanupProof{ConfirmedAbsent: true, LocatorKey: p.LocatorKey, IdentityKey: p.Physical.IdentityKey, ObservedUnix: p.OrphanedUnix}
	writes := &fakeOuterWrite{planned: []writespecific{{result: driver.RowsAffected(1)}, {result: driver.RowsAffected(0)}}}
	badProof := proof
	badProof.IdentityKey = strings.Repeat("f", 64)
	if err := AcknowledgeCommittedOrphanOn(ctx, writes, p, badProof); !errors.Is(err, ErrCommittedOrphanProof) || len(writes.got) != 0 {
		t.Fatal("wrong absence identity reached SQL")
	}
	if err := AcknowledgeCommittedOrphanOn(ctx, writes, p, proof); err != nil {
		t.Fatalf("exact acknowledgement failed: %v", err)
	}
	if err := AcknowledgeCommittedOrphanOn(ctx, writes, p, proof); !errors.Is(err, ErrCommittedOrphanStale) {
		t.Fatal("already acknowledged handoff was admitted")
	}
	args := append([]any{proof.ObservedUnix}, committedRecordArgs(p)...)
	args = append(args, registrationArgs(p.Registration)...)
	args = append(args, p.SessionKey, p.BindingKey, p.EpochKey, "committed", "", p.NextIndex)
	if !strings.HasPrefix(writes.got[0].query, "UPDATE upload_reload_committed_orphan_v1 SET done_unix=? WHERE done_unix IS NULL") ||
		!reflect.DeepEqual(writes.got[0].args, args) {
		t.Fatal("ack failed to compare the exact full disposition and v1 terminal row")
	}
}

func TestCommittedOrphanSchemaContainsOnlyOwnObjectsAndIndexedPendingOrder(t *testing.T) {
	for _, dialect := range []Dialect{SQLite, MariaDB} {
		ddl, err := CommittedOrphanDDL(dialect)
		if err != nil {
			t.Fatal(err)
		}
		joined := strings.Join(ddl, "\n")
		if !strings.Contains(joined, "(done_unix, orphaned_unix, session_key)") || !strings.Contains(joined, "physical_identity_key") ||
			strings.Contains(joined, fenceTable) || strings.Contains(joined, cleanupTable) || strings.Contains(joined, table) {
			t.Fatal("DDL affected a different versioned table or has no bounded pending index")
		}
		if dialect == MariaDB && (!strings.Contains(joined, "ENGINE=InnoDB") || strings.Contains(joined, "VARCHAR(") ||
			strings.Count(joined, "VARBINARY(64)") != 5) {
			t.Fatal("MariaDB outbox must be transactional and byte-exact")
		}
	}
	if _, err := CommittedOrphanDDL("unknown"); !errors.Is(err, ErrDialect) {
		t.Fatal("unknown dialect was admitted")
	}
	if err := VerifyCommittedOrphanSchema(context.Background(), (*sql.DB)(nil), SQLite); !errors.Is(err, ErrCapability) {
		t.Fatal("nil schema reader accepted")
	}
}
