package reloadretention

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"reflect"
	"strings"
	"sync"

	"github.com/wzf2000/pagenest-drive/internal/reloadfence"
)

const manualCancelStockSettle = "UPDATE " + fenceTable + " SET fence_state=?,epoch_key=?,operation_key=?,next_index=?" +
	" WHERE session_key=? AND binding_key=? AND epoch_key=? AND fence_state=? AND operation_key=? AND next_index=?"

var (
	manualCancelJoin = " FROM " + table + " AS r INNER JOIN " + fenceTable +
		" AS f ON f.session_key=r.session_key AND f.binding_key=r.binding_key WHERE " + equalsArgs("r.", registrationFields) +
		" AND f.epoch_key=? AND f.next_index=? AND f.fence_state=?"
	manualCancelClaimed = "SELECT f.operation_key" + manualCancelJoin + " AND f.operation_key<>? LIMIT 2"
	manualCancelRecord  = "INSERT INTO " + cleanupTable + " (" + outboxFields + ") SELECT " +
		qualifyFields("r.", registrationFields) + ",f.epoch_key,f.next_index,?,?,?,?" + manualCancelJoin + " AND f.operation_key=?"
)

// CancelClaimedOn hands an already-claimed authenticated manual cancel to
// the normal pending-cleanup outbox, before the surrounding inventory Tx
// commits. reg must come from the current resolved application authority,
// including the stock Binding.IdentityHash and reserved locator. Pass the
// original Flow.Cancel terminal callback; that callback owns the unique
// in-process v1 claim and receives only this operation's guarded executor.
// The generation is hashed before SQL and never stored in the outbox.
//
// The caller owns application metadata, quota, transaction commit and
// context. Roll back the whole Tx on ANY error, even if v1 settlement
// succeeded before an outbox error. Before acting on physical storage
// independently reread the committed disposition.
func CancelClaimedOn(ctx context.Context, tx uploadfence.ApplicationTx, reg Registration, generation string,
	next, retiredUnix int64, physical PhysicalDisposition,
	settle func(context.Context, uploadfence.ApplicationTx) error) (PendingCleanup, error) {
	if ctx == nil || nilCapability(tx) || settle == nil {
		return PendingCleanup{}, ErrCapability
	}
	if err := ctx.Err(); err != nil {
		return PendingCleanup{}, err
	}
	if !digestKey(generation) {
		return PendingCleanup{}, ErrCleanupProof
	}
	sum := sha256.Sum256([]byte(generation))
	p := PendingCleanup{
		Ready:       Ready{Registration: reg, EpochKey: hex.EncodeToString(sum[:]), NextIndex: next},
		RetiredUnix: retiredUnix,
		Physical:    physical,
	}
	if err := p.validate(); err != nil {
		return PendingCleanup{}, err
	}
	exec, err := tx.UploadFenceExecutor()
	if err != nil {
		return PendingCleanup{}, err
	}
	db, ok := exec.(Database)
	if !ok || !txCapability(db) {
		return PendingCleanup{}, ErrCapability
	}

	where := append(registrationArgs(reg), p.EpochKey, p.NextIndex)
	var operation string
	if err := oneRow(ctx, db, manualCancelClaimed, append(where, "canceling", ""), &operation); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return PendingCleanup{}, ErrCleanupStale
		}
		return PendingCleanup{}, fmt.Errorf("read exact manual upload cancel claim: %w", err)
	}
	if !digestKey(operation) {
		return PendingCleanup{}, ErrCleanupProof
	}
	settlement := &manualCancelSettlement{
		db: db,
		args: []any{uploadfence.Canceled, p.EpochKey, "", p.NextIndex, p.SessionKey, p.BindingKey,
			p.EpochKey, uploadfence.Canceling, operation, p.NextIndex},
	}
	defer settlement.seal()
	err = settle(ctx, settlement)
	witnessed := settlement.seal()
	if err != nil {
		return PendingCleanup{}, err
	}
	if !witnessed {
		return PendingCleanup{}, ErrCleanupStale
	}
	var present int64
	if physical.Present {
		present = 1
	}
	args := []any{retiredUnix, present, physical.IdentityKey, physical.ExpectedBytes}
	args = append(args, where...)
	args = append(args, "canceled", "")
	if err := cleanupOne(ctx, db, manualCancelRecord, args...); err != nil {
		return PendingCleanup{}, fmt.Errorf("record exact manual upload cancel: %w", err)
	}
	return p, nil
}

// The stock Claim keeps the operation key private. Proxy only its exact
// settlement SQL over the same caller-owned Tx; don't infer permission
// from a canceled row or expose the SQL operation key outside this helper.
// A different claim, an extra call, or a future SQL contract change refuses
// rather than allowing the callback to mutate a different row.
type manualCancelSettlement struct {
	mu                      sync.Mutex
	db                      Database
	args                    []any
	issued, used, witnessed bool
	invalid, sealed         bool
}

func (s *manualCancelSettlement) UploadFenceExecutor() (uploadfence.Executor, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.sealed || s.issued {
		s.invalid = true
		return nil, ErrCleanupStale
	}
	s.issued = true
	return s, nil
}

func (s *manualCancelSettlement) ExecContext(ctx context.Context, q string, args ...any) (sql.Result, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.sealed || !s.issued || s.used || ctx == nil || !reflect.DeepEqual(args, s.args) ||
		strings.Join(strings.Fields(q), " ") != manualCancelStockSettle {
		s.invalid = true
		return nil, ErrCleanupStale
	}
	s.used = true
	if err := cleanupOne(ctx, s.db, q, args...); err != nil {
		return nil, err
	}
	s.witnessed = true
	return manualCancelSettledOne{}, nil
}

func (s *manualCancelSettlement) seal() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.sealed = true
	// Do not leave operation hashes available through a retained proxy.
	s.args, s.db = nil, nil
	return s.witnessed && !s.invalid
}

type manualCancelSettledOne struct{}

func (manualCancelSettledOne) RowsAffected() (int64, error) { return 1, nil }
func (manualCancelSettledOne) LastInsertId() (int64, error) {
	return 0, errors.New("manual cancel settlement does not insert a row")
}
