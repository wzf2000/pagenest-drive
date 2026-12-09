package reloadretention

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"database/sql/driver"
	"encoding/hex"
	"errors"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/wzf2000/pagenest-drive/internal/reloadfence"
)

type manualTestAppTx struct {
	executor uploadfence.Executor
	err      error
}

func (m manualTestAppTx) UploadFenceExecutor() (uploadfence.Executor, error) {
	return m.executor, m.err
}

type manualTestDB struct {
	Queryer
	*fakeOuterWrite
}

func testManualDigest(raw string) string {
	sum := sha256.Sum256([]byte(raw))
	return hex.EncodeToString(sum[:])
}

type manualTestFixture struct {
	binding    uploadfence.Binding
	generation string
	pending    PendingCleanup
	operation  string
	start      *fakeOuterWrite
	store      *uploadfence.Store
	settle     func(context.Context, uploadfence.ApplicationTx) error
}

func newManualTestFixture(t *testing.T) manualTestFixture {
	t.Helper()
	r := sample()
	r.ExpiresUnix = time.Now().Add(time.Hour).Unix()
	b := uploadfence.Binding{SessionID: "01234567-89ab-8def-8012-3456789abcde",
		TargetHash: strings.Repeat("a", 64), PolicyHash: strings.Repeat("b", 64),
		OwnerID: r.OwnerID, FileID: r.FileID, EntityID: r.EntityID, PolicyID: r.PolicyID,
		TotalBytes: r.TotalBytes, ChunkBytes: r.ChunkBytes, ExpiresUnix: r.ExpiresUnix}
	bindingKey, err := b.IdentityHash()
	if err != nil {
		t.Fatal(err)
	}
	r.SessionKey, r.BindingKey = testManualDigest(b.SessionID), bindingKey
	const next = 2
	generation := strings.Repeat("d", 64)
	start := &fakeOuterWrite{planned: []writespecific{{result: driver.RowsAffected(1)}, {result: driver.RowsAffected(1)}}}
	store := uploadfence.New(&manualTestDB{fakeOuterWrite: start})
	claim, err := store.StartCancel(context.Background(), b, generation, next)
	if err != nil {
		t.Fatal(err)
	}
	operation := start.got[0].args[1].(string)
	physical, err := PhysicalIdentityKey(r.LocatorKey, 101, 202, int64(next)*r.ChunkBytes)
	if err != nil {
		t.Fatal(err)
	}
	p := PendingCleanup{
		Ready:       Ready{Registration: r, EpochKey: testManualDigest(generation), NextIndex: next},
		RetiredUnix: r.ExpiresUnix - 60,
		Physical:    PhysicalDisposition{Present: true, IdentityKey: physical, ExpectedBytes: int64(next) * r.ChunkBytes},
	}
	return manualTestFixture{binding: b, generation: generation, pending: p, operation: operation, start: start, store: store,
		settle: func(ctx context.Context, tx uploadfence.ApplicationTx) error {
			return store.FinishTerminalOn(ctx, claim, tx)
		}}
}

func (f manualTestFixture) selectClaim(rows ...[]driver.Value) step {
	p := f.pending
	args := append(registrationArgs(p.Registration), p.EpochKey, p.NextIndex, "canceling", "")
	driverArgs := make([]driver.Value, 0, len(args))
	for _, arg := range args {
		driverArgs = append(driverArgs, arg)
	}
	return step{query: manualCancelClaimed, args: driverArgs, width: 1, rows: rows}
}

func (f manualTestFixture) admit(ctx context.Context, db Queryer, outer *fakeOuterWrite,
	settle func(context.Context, uploadfence.ApplicationTx) error) (PendingCleanup, error) {
	p := f.pending
	return CancelClaimedOn(ctx, manualTestAppTx{executor: &manualTestDB{Queryer: db, fakeOuterWrite: outer}},
		p.Registration, f.generation, p.NextIndex, p.RetiredUnix, p.Physical, settle)
}

func TestManualCancelClaimsExactlyOneStockOperationAndOutboxBeforeExpiry(t *testing.T) {
	ctx := context.Background()
	f := newManualTestFixture(t)
	db := mockDB(t, f.selectClaim([]driver.Value{f.operation}))
	outer := &fakeOuterWrite{planned: []writespecific{{result: driver.RowsAffected(1)}, {result: driver.RowsAffected(1)}}}
	p, err := f.admit(ctx, db, outer, f.settle)
	if err != nil || p != f.pending || len(outer.got) != 2 {
		t.Fatalf("manual cancellation did not settle+enqueue once: %v", err)
	}
	wantSettle := []any{uploadfence.Canceled, p.EpochKey, "", p.NextIndex, p.SessionKey, p.BindingKey, p.EpochKey,
		uploadfence.Canceling, f.operation, p.NextIndex}
	if !reflect.DeepEqual(outer.got[0].args, wantSettle) {
		t.Fatal("proxied stock claim was not bound to the observed operation")
	}
	wantRecord := append([]any{p.RetiredUnix, int64(1), p.Physical.IdentityKey, p.Physical.ExpectedBytes},
		append(registrationArgs(p.Registration), p.EpochKey, p.NextIndex, "canceled", "")...)
	o := outer.got[1]
	if p.RetiredUnix >= p.ExpiresUnix || !reflect.DeepEqual(o.args, wantRecord) ||
		!strings.Contains(o.query, "INSERT INTO upload_reload_cleanup_v1") ||
		!strings.Contains(o.query, "f.epoch_key=? AND f.next_index=? AND f.fence_state=? AND f.operation_key=?") ||
		!strings.Contains(o.query, "r.locator_key=? AND r.owner_id=? AND r.file_id=? AND r.entity_id=? AND r.policy_id=?") {
		t.Fatal("outbox did not use real pre-expiry timing and exact canceled authority")
	}
	for _, a := range o.args {
		if a == f.generation || a == f.operation || a == f.binding.SessionID {
			t.Fatal("operation hash or raw session value escaped to the outbox")
		}
	}
	// The existing scanner and absence ack accept exactly this early event.
	reader := mockDB(t, step{query: pendingBase + pendingOrder, args: []driver.Value{"canceled", "", int64(1)}, width: 19,
		rows: [][]driver.Value{pendingRowMock(p)}})
	page, err := FindPendingCleanup(ctx, reader, CleanupCursor{}, 1)
	if err != nil || !reflect.DeepEqual(page, []PendingCleanup{p}) {
		t.Fatalf("ordinary outbox cannot replay a committed early event: %v", err)
	}
	mark := &fakeOuterWrite{planned: []writespecific{{result: driver.RowsAffected(1)}}}
	if err := AcknowledgeCleanupOn(ctx, mark, p, absenceSample(p)); err != nil {
		t.Fatalf("ordinary outbox cannot acknowledge an early manual event: %v", err)
	}
	expiry := &fakeOuterWrite{}
	if _, err := RetireReadyOn(ctx, expiry, p.Ready, p.RetiredUnix, p.RetiredUnix, p.Physical); !errors.Is(err, ErrCleanupProof) ||
		len(expiry.got) != 0 {
		t.Fatal("the automatic expiry producer incorrectly admitted an early upload")
	}
}

func TestManualCancelRejectsMissingMalformedOrDuplicateClaimBeforeSettlement(t *testing.T) {
	f := newManualTestFixture(t)
	for _, tc := range []struct {
		rows [][]driver.Value
		want error
	}{
		{nil, ErrCleanupStale},
		{[][]driver.Value{{""}}, ErrCleanupProof},
		{[][]driver.Value{{"raw-not-a-digest"}}, ErrCleanupProof},
		{[][]driver.Value{{f.operation}, {f.operation}}, ErrSchemaMismatch},
	} {
		outer := &fakeOuterWrite{}
		db := mockDB(t, f.selectClaim(tc.rows...))
		p, err := f.admit(context.Background(), db, outer, func(context.Context, uploadfence.ApplicationTx) error {
			t.Fatal("invalid current claim reached callback")
			return nil
		})
		if !errors.Is(err, tc.want) || p != (PendingCleanup{}) || len(outer.got) != 0 {
			t.Fatalf("invalid claim admitted: %v", err)
		}
	}
}

func TestManualCancelRefusesWrongClaimEvenInSameStoreAndNoOp(t *testing.T) {
	ctx := context.Background()
	f := newManualTestFixture(t)
	other := f.binding
	other.SessionID = "11234567-89ab-8def-8012-3456789abcde"
	other.EntityID++
	misdirected, err := f.store.StartCancel(ctx, other, f.generation, f.pending.NextIndex)
	if err != nil {
		t.Fatal(err)
	}
	wrong := []func(context.Context, uploadfence.ApplicationTx) error{
		func(ctx context.Context, tx uploadfence.ApplicationTx) error {
			// Swallow the scoped executor's refusal. The wrapper must still block.
			_ = f.store.FinishTerminalOn(ctx, misdirected, tx)
			return nil
		},
		func(context.Context, uploadfence.ApplicationTx) error { return nil },
	}
	for _, callback := range wrong {
		outer := &fakeOuterWrite{}
		db := mockDB(t, f.selectClaim([]driver.Value{f.operation}))
		p, err := f.admit(ctx, db, outer, callback)
		if !errors.Is(err, ErrCleanupStale) || p != (PendingCleanup{}) || len(outer.got) != 0 {
			t.Fatalf("wrong or no-op claim touched the scoped database: %v", err)
		}
	}
	foreignOperation := testManualDigest(f.operation)
	outer := &fakeOuterWrite{}
	db := mockDB(t, f.selectClaim([]driver.Value{foreignOperation}))
	p, err := f.admit(ctx, db, outer, f.settle)
	if !errors.Is(err, ErrCleanupStale) || p != (PendingCleanup{}) || len(outer.got) != 0 {
		t.Fatalf("same session and generation but wrong operation was accepted: %v", err)
	}
}

func TestManualCancelFailClosedWithRepeatedSettlementAndOutboxFailure(t *testing.T) {
	ctx := context.Background()
	f := newManualTestFixture(t)
	for _, outerTest := range []struct {
		steps  []writespecific
		settle func(context.Context, uploadfence.ApplicationTx) error
	}{
		{[]writespecific{{result: driver.RowsAffected(1)}}, func(ctx context.Context, tx uploadfence.ApplicationTx) error {
			if err := f.settle(ctx, tx); err != nil {
				return err
			}
			_ = f.settle(ctx, tx)
			return nil
		}},
		{[]writespecific{{result: driver.RowsAffected(0)}}, f.settle},
		{[]writespecific{{result: driver.RowsAffected(1)}, {result: driver.RowsAffected(0)}}, f.settle},
	} {
		outer := &fakeOuterWrite{planned: outerTest.steps}
		db := mockDB(t, f.selectClaim([]driver.Value{f.operation}))
		p, err := f.admit(ctx, db, outer, outerTest.settle)
		if !errors.Is(err, ErrCleanupStale) || p != (PendingCleanup{}) || len(outer.got) != len(outerTest.steps) {
			t.Fatalf("failed settlement or insert was treated as cleanup permission: %v", err)
		}
	}
}

func TestManualCancelRejectsAutocommitAndInvalidGeneration(t *testing.T) {
	ctx := context.Background()
	f := newManualTestFixture(t)
	p := f.pending
	if _, err := CancelClaimedOn(ctx, manualTestAppTx{executor: mockDB(t)}, p.Registration, f.generation, p.NextIndex,
		p.RetiredUnix, p.Physical, f.settle); !errors.Is(err, ErrCapability) {
		t.Fatal("manual cancel accepted a root/autocommit database")
	}
	var emptyTx *sql.Tx
	if _, err := CancelClaimedOn(ctx, manualTestAppTx{executor: emptyTx}, p.Registration, f.generation, p.NextIndex,
		p.RetiredUnix, p.Physical, f.settle); !errors.Is(err, ErrCapability) {
		t.Fatal("manual cancel accepted a nil transaction")
	}
	for _, invalid := range []string{"", "raw", strings.Repeat("0", 64), strings.Repeat("A", 64)} {
		if _, err := CancelClaimedOn(ctx, manualTestAppTx{executor: mockDB(t)}, p.Registration, invalid, p.NextIndex,
			p.RetiredUnix, p.Physical, f.settle); !errors.Is(err, ErrCleanupProof) {
			t.Fatal("manual cancel accepted an invalid raw generation")
		}
	}
	if _, err := CancelClaimedOn(ctx, manualTestAppTx{executor: mockDB(t)}, p.Registration, f.generation, p.NextIndex,
		0, p.Physical, f.settle); !errors.Is(err, ErrCleanupProof) {
		t.Fatal("manual cancel accepted an invalid retirement time")
	}
}
