package reloadretention

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
)

const (
	committedOrphanTable   = "upload_reload_committed_orphan_v1"
	MaxCommittedOrphanPage = 128
	committedState         = "committed"
)

var (
	ErrCommittedOrphanProof = errors.New("invalid committed upload orphan evidence")
	ErrCommittedOrphanStale = errors.New("exact committed upload orphan state changed")
	ErrCommittedOrphanPage  = errors.New("invalid committed upload orphan page")
)

// CommittedOrphanTx is the application witness, not a database pool. It must
// verify the current, complete owned entity and reserved locator, match the
// anchored physical observation, and exclude ALL file references (including
// deleted files, version edges and scalar primary IDs). Return the query and
// write capability of that exact live outer inventory transaction under its
// writer exclusion. Discovery or a bare count made before the Tx is not proof.
type CommittedOrphanTx interface {
	ProveCommittedOrphanOn(context.Context, Registration, PhysicalDisposition) (Database, error)
}

// CommittedOrphan is durable handoff evidence for a fully committed object,
// not an upload cancellation. It contains no raw session ID, epoch, path,
// or credential. Its Physical.ExpectedBytes is the entire object's size, not
// a number of prefix bytes. Enqueue's return value has not witnessed commit.
type CommittedOrphan struct {
	Registration
	EpochKey     string
	NextIndex    int64
	OrphanedUnix int64
	Physical     PhysicalDisposition
}

type CommittedOrphanCursor struct {
	OrphanedUnix int64
	SessionKey   string
}

func (p CommittedOrphan) Cursor() CommittedOrphanCursor {
	return CommittedOrphanCursor{p.OrphanedUnix, p.SessionKey}
}

func (p CommittedOrphan) Validate() error {
	if p.Registration.Validate() != nil || !digestKey(p.EpochKey) || p.OrphanedUnix <= 0 ||
		p.NextIndex != committedCount(p.Registration) || !validCommittedPhysical(p.Registration, p.Physical) ||
		p.Physical.IdentityKey == p.EpochKey {
		return ErrCommittedOrphanProof
	}
	return nil
}

func validCommittedPhysical(r Registration, physical PhysicalDisposition) bool {
	// A committed object must be observed present, at its exact full extent.
	// Only post-handoff replay may accept already-absent at the exact locator.
	return physical.Present && physical.ExpectedBytes == r.TotalBytes && digestKey(physical.IdentityKey) &&
		physical.IdentityKey != r.SessionKey && physical.IdentityKey != r.BindingKey && physical.IdentityKey != r.LocatorKey
}

func committedCount(r Registration) int64 { return 1 + (r.TotalBytes-1)/r.ChunkBytes }

func (c CommittedOrphanCursor) earlier(next CommittedOrphanCursor) bool {
	return c.OrphanedUnix < next.OrphanedUnix || c.OrphanedUnix == next.OrphanedUnix && c.SessionKey < next.SessionKey
}

const committedOrphanFields = registrationFields + ",epoch_key,next_index,orphaned_unix,physical_identity_key,expected_bytes"

var (
	committedFenceJoin = " INNER JOIN " + fenceTable + " AS f ON f.session_key=r.session_key AND f.binding_key=r.binding_key"
	committedGuard     = "f.fence_state=? AND f.operation_key=? AND f.next_index=?"
	committedOnLookup  = "SELECT f.epoch_key,f.next_index FROM " + table + " AS r" + committedFenceJoin +
		" WHERE " + equalsArgs("r.", registrationFields) + " AND " + committedGuard + " LIMIT 2"
	committedOnInsert = "INSERT INTO " + committedOrphanTable + " (" + committedOrphanFields + ") SELECT " +
		qualifyFields("r.", registrationFields) + ",f.epoch_key,f.next_index,?,?,? FROM " + table + " AS r" + committedFenceJoin +
		" WHERE " + equalsArgs("r.", registrationFields) + " AND " + committedGuard + " AND f.epoch_key=?"
	committedPending = "SELECT " + qualifyFields("o.", committedOrphanFields) + ",o.done_unix,f.fence_state,f.operation_key FROM " +
		committedOrphanTable + " AS o INNER JOIN " + table + " AS r ON " + equalsColumns("r.", "o.", registrationFields) +
		" INNER JOIN " + fenceTable + " AS f ON " + equalsColumns("f.", "o.", "session_key,binding_key,epoch_key,next_index") +
		" WHERE o.done_unix IS NULL AND f.fence_state=? AND f.operation_key=?"
	committedOnAck = "UPDATE " + committedOrphanTable + " SET done_unix=? WHERE done_unix IS NULL AND " +
		equalsArgs("", committedOrphanFields) + " AND EXISTS (SELECT 1 FROM " + table + " AS r WHERE " +
		equalsArgs("r.", registrationFields) + ") AND EXISTS (SELECT 1 FROM " + fenceTable + " AS f WHERE " +
		"f.session_key=? AND f.binding_key=? AND f.epoch_key=? AND " + committedGuard + ")"
)

// EnqueueCommittedOrphanOn records the complete object in the same outer
// transaction as the application's no-reference decision. The transaction
// retains the physical entity row for exact later recovery. Roll back the
// whole Tx on error; do not start physical work on this return value.
// A normal last-reference deletion need not wait for the old upload expiry.
// No update of the registration, v1 fence or canceled queue is done here.
func EnqueueCommittedOrphanOn(ctx context.Context, tx CommittedOrphanTx, r Registration, orphanedUnix int64, physical PhysicalDisposition) (CommittedOrphan, error) {
	if ctx == nil || nilCapability(tx) {
		return CommittedOrphan{}, ErrCapability
	}
	if err := ctx.Err(); err != nil {
		return CommittedOrphan{}, err
	}
	if r.Validate() != nil || orphanedUnix <= 0 || !validCommittedPhysical(r, physical) {
		return CommittedOrphan{}, ErrCommittedOrphanProof
	}
	db, err := tx.ProveCommittedOrphanOn(ctx, r, physical)
	if err != nil {
		return CommittedOrphan{}, err
	}
	if !txCapability(db) {
		return CommittedOrphan{}, ErrCapability
	}
	pending := CommittedOrphan{Registration: r, OrphanedUnix: orphanedUnix, Physical: physical}
	where := append(registrationArgs(r), committedState, "", committedCount(r))
	if err := oneRow(ctx, db, committedOnLookup, where, &pending.EpochKey, &pending.NextIndex); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return CommittedOrphan{}, ErrCommittedOrphanStale
		}
		return CommittedOrphan{}, fmt.Errorf("read exact committed upload fence: %w", err)
	}
	if err := pending.Validate(); err != nil {
		return CommittedOrphan{}, err
	}
	args := append([]any{pending.OrphanedUnix, physical.IdentityKey, physical.ExpectedBytes}, where...)
	args = append(args, pending.EpochKey)
	if err := committedWriteOne(ctx, db, committedOnInsert, args); err != nil {
		return CommittedOrphan{}, fmt.Errorf("record exact committed upload orphan: %w", err)
	}
	return pending, nil
}

func committedScan(p *CommittedOrphan) ([]any, func() error) {
	var done sql.NullInt64
	var state, operation string
	p.Physical.Present = true
	d := append(registrationDest(&p.Registration), &p.EpochKey, &p.NextIndex, &p.OrphanedUnix,
		&p.Physical.IdentityKey, &p.Physical.ExpectedBytes, &done, &state, &operation)
	return d, func() error {
		if done.Valid || state != committedState || operation != "" {
			return ErrCommittedOrphanStale
		}
		return p.Validate()
	}
}

func independentCommittedReader(db Queryer) bool {
	// A plain *sql.Tx is demonstrably not a committed reader. An adapter
	// still has to enforce this property when supplying its opaque client.
	_, transaction := db.(*sql.Tx)
	return !nilCapability(db) && !transaction
}

// FindCommittedOrphans is bounded, read-only discovery over committed rows
// bound to the still-exact registration and full v1 fence. Use an independent
// committed reader. A page is never a writer lease or authorization to unlink.
func FindCommittedOrphans(ctx context.Context, db Queryer, after CommittedOrphanCursor, limit int) ([]CommittedOrphan, error) {
	if ctx == nil || !independentCommittedReader(db) {
		return nil, ErrCapability
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if limit < 1 || limit > MaxCommittedOrphanPage ||
		after != (CommittedOrphanCursor{}) && (after.OrphanedUnix <= 0 || !digestKey(after.SessionKey)) {
		return nil, ErrCommittedOrphanPage
	}
	q, args := committedPending, []any{committedState, ""}
	if after != (CommittedOrphanCursor{}) {
		q += " AND (o.orphaned_unix>? OR (o.orphaned_unix=? AND o.session_key>?))"
		args = append(args, after.OrphanedUnix, after.OrphanedUnix, after.SessionKey)
	}
	args = append(args, limit)
	found := make([]CommittedOrphan, 0, limit)
	err := eachRow(ctx, db, q+" ORDER BY o.orphaned_unix,o.session_key LIMIT ?", args, func(rows *sql.Rows) error {
		var p CommittedOrphan
		dest, validate := committedScan(&p)
		if err := rows.Scan(dest...); err != nil {
			return err
		}
		if len(found) == limit || !after.earlier(p.Cursor()) {
			return ErrCommittedOrphanPage
		}
		if err := validate(); err != nil {
			return err
		}
		found = append(found, p)
		after = p.Cursor()
		return nil
	})
	if err != nil {
		return nil, fmt.Errorf("read committed upload orphan page: %w", err)
	}
	return found, nil
}

// ReadCommittedOrphanExact must observe the exact pending handoff on an
// independent committed connection immediately before anchored physical work
// under application writer exclusion. It never sees this caller's tentative
// enqueue as proof; callers must not substitute their uncommitted Tx here.
func ReadCommittedOrphanExact(ctx context.Context, db Queryer, expected CommittedOrphan) (CommittedOrphan, error) {
	if ctx == nil || !independentCommittedReader(db) {
		return CommittedOrphan{}, ErrCapability
	}
	if err := ctx.Err(); err != nil {
		return CommittedOrphan{}, err
	}
	if err := expected.Validate(); err != nil {
		return CommittedOrphan{}, err
	}
	var observed CommittedOrphan
	dest, validate := committedScan(&observed)
	if err := oneRow(ctx, db, committedPending+" AND o.session_key=? LIMIT 2", []any{committedState, "", expected.SessionKey}, dest...); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return CommittedOrphan{}, ErrCommittedOrphanStale
		}
		return CommittedOrphan{}, fmt.Errorf("reread committed upload orphan: %w", err)
	}
	if err := validate(); err != nil {
		return CommittedOrphan{}, err
	}
	if observed != expected {
		return CommittedOrphan{}, ErrCommittedOrphanStale
	}
	return observed, nil
}

// AcknowledgeCommittedOrphanOn records only a matched absence observation
// for the full physical object. Enlist it in the same Tx as any independently
// guarded final entity delete, and roll back on error. Keep both the committed
// fence and completed tombstone to prevent reuse and authority confusion.
func AcknowledgeCommittedOrphanOn(ctx context.Context, txExecutor Executor, pending CommittedOrphan, proof CleanupProof) error {
	if ctx == nil || !txCapability(txExecutor) {
		return ErrCapability
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if pending.Validate() != nil || !proof.ConfirmedAbsent || proof.ObservedUnix < pending.OrphanedUnix ||
		proof.LocatorKey != pending.LocatorKey || proof.IdentityKey != pending.Physical.IdentityKey {
		return ErrCommittedOrphanProof
	}
	r := registrationArgs(pending.Registration)
	args := append([]any{proof.ObservedUnix}, r...)
	args = append(args, pending.EpochKey, pending.NextIndex, pending.OrphanedUnix, pending.Physical.IdentityKey, pending.Physical.ExpectedBytes)
	args = append(args, r...)
	args = append(args, pending.SessionKey, pending.BindingKey, pending.EpochKey, committedState, "", pending.NextIndex)
	if err := committedWriteOne(ctx, txExecutor, committedOnAck, args); err != nil {
		return fmt.Errorf("acknowledge exact committed upload orphan: %w", err)
	}
	return nil
}

func committedWriteOne(ctx context.Context, executor Executor, q string, args []any) error {
	err := cleanupOne(ctx, executor, q, args...)
	if errors.Is(err, ErrCleanupStale) {
		return ErrCommittedOrphanStale
	}
	return err
}
