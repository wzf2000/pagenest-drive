package reloadretention

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"strings"
)

const (
	cleanupTable   = "upload_reload_cleanup_v1"
	MaxCleanupPage = 128
)

var (
	ErrCleanupProof = errors.New("invalid upload retention cleanup evidence")
	ErrCleanupStale = errors.New("exact upload retention cleanup state changed")
	ErrCleanupPage  = errors.New("invalid upload retention cleanup page")
)

// PhysicalIdentityKey binds an observed inode to a reserved logical locator.
// The SQL outbox stores only the digest, never a raw path or process-local
// descriptor. Only the caller's anchored filesystem observer can attest to
// these values. A known-absent object uses the zero PhysicalDisposition.
func PhysicalIdentityKey(locatorKey string, device, inode uint64, size int64) (string, error) {
	if !digestKey(locatorKey) || device == 0 || inode == 0 || size < 0 || size > maxExactBytes {
		return "", ErrCleanupProof
	}
	b := []byte("ext-upload-reload-physical-v1\x00" + locatorKey)
	for _, value := range []uint64{device, inode, uint64(size)} {
		b = binary.BigEndian.AppendUint64(b, value)
	}
	digest := sha256.Sum256(b)
	return hex.EncodeToString(digest[:]), nil
}

type PhysicalDisposition struct {
	Present       bool
	IdentityKey   string
	ExpectedBytes int64
}

// PendingCleanup identifies a durable physical disposition after logical
// detachment. A value built locally or returned by RetireReadyOn has not
// witnessed commit. Read the committed tuple from an independent connection
// before using it for physical cleanup.
type PendingCleanup struct {
	Ready
	Physical    PhysicalDisposition
	RetiredUnix int64
}

type CleanupCursor struct {
	RetiredUnix int64
	SessionKey  string
}

func (p PendingCleanup) Cursor() CleanupCursor { return CleanupCursor{p.RetiredUnix, p.SessionKey} }

func (c CleanupCursor) earlier(d CleanupCursor) bool {
	return c.RetiredUnix < d.RetiredUnix || c.RetiredUnix == d.RetiredUnix && c.SessionKey < d.SessionKey
}

// CleanupProof is a result of trusted, anchored I/O with the exact owned
// locator. IdentityKey must match the pending observation when a file was
// initially present, or remain empty when it was initially absent.
type CleanupProof struct {
	LocatorKey, IdentityKey string
	ConfirmedAbsent         bool
	ObservedUnix            int64
}

func (p PendingCleanup) validate() error {
	if p.Ready.Validate() != nil || !digestKey(p.EpochKey) || p.NextIndex < 0 ||
		p.NextIndex > (p.TotalBytes-1)/p.ChunkBytes || p.RetiredUnix <= 0 {
		return ErrCleanupProof
	}
	expect := p.NextIndex * p.ChunkBytes
	if p.Physical.ExpectedBytes != expect {
		return ErrCleanupProof
	}
	if !p.Physical.Present {
		if expect != 0 || p.Physical.IdentityKey != "" {
			return ErrCleanupProof
		}
		return nil
	}
	if expect <= 0 || !digestKey(p.Physical.IdentityKey) ||
		p.Physical.IdentityKey == p.LocatorKey || p.Physical.IdentityKey == p.EpochKey ||
		p.Physical.IdentityKey == p.SessionKey || p.Physical.IdentityKey == p.BindingKey {
		return ErrCleanupProof
	}
	return nil
}

func txCapability(executor Executor) bool {
	if nilCapability(executor) {
		return false
	}
	// Reject obvious pool/connection misuse as defense in depth. The app
	// still owns the proof that a wrapper is bound to its live outer Tx.
	switch executor.(type) {
	case *sql.DB, *sql.Conn:
		return false
	default:
		return true
	}
}

const physicalFields = "epoch_key,next_index,retired_unix,physical_present,physical_identity_key,expected_bytes"
const outboxFields = registrationFields + "," + physicalFields

func equalsArgs(alias, fields string) string {
	names := strings.Split(fields, ",")
	for i := range names {
		names[i] = alias + names[i] + "=?"
	}
	return strings.Join(names, " AND ")
}

func equalsColumns(left, right, fields string) string {
	names := strings.Split(fields, ",")
	for i, name := range names {
		names[i] = left + name + "=" + right + name
	}
	return strings.Join(names, " AND ")
}

func qualifyFields(alias, fields string) string {
	return alias + strings.ReplaceAll(fields, ",", ","+alias)
}

var (
	retireReadySQL = "UPDATE " + fenceTable + " SET fence_state=? WHERE session_key=? AND binding_key=? AND epoch_key=?" +
		" AND fence_state=? AND operation_key=? AND next_index=? AND EXISTS (SELECT 1 FROM " + table + " AS r WHERE " +
		equalsArgs("r.", registrationFields) + " AND r.expires_unix<=?)"
	insertCleanupSQL = "INSERT INTO " + cleanupTable + " (" + outboxFields + ") VALUES (?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)"
	pendingBase      = "SELECT " + qualifyFields("o.", outboxFields) + ",o.done_unix,f.fence_state,f.operation_key" +
		" FROM " + cleanupTable + " AS o INNER JOIN " + table + " AS r ON " + equalsColumns("r.", "o.", registrationFields) +
		" INNER JOIN " + fenceTable + " AS f ON " + equalsColumns("f.", "o.", "session_key,binding_key,epoch_key,next_index") +
		" WHERE o.done_unix IS NULL AND f.fence_state=? AND f.operation_key=?"
	ackCleanupSQL = "UPDATE " + cleanupTable + " SET done_unix=? WHERE done_unix IS NULL AND " + equalsArgs("", outboxFields) +
		" AND EXISTS (SELECT 1 FROM " + table + " AS r WHERE " + equalsArgs("r.", registrationFields) + ")" +
		" AND EXISTS (SELECT 1 FROM " + fenceTable + " AS f WHERE f.session_key=? AND f.binding_key=? AND f.epoch_key=?" +
		" AND f.next_index=? AND f.fence_state=? AND f.operation_key=?)"
)

func registrationArgs(r Registration) []any {
	return []any{r.SessionKey, r.BindingKey, r.LocatorKey, r.OwnerID, r.FileID, r.EntityID, r.PolicyID,
		r.ExpiresUnix, r.TotalBytes, r.ChunkBytes}
}

func cleanupArgs(p PendingCleanup) []any {
	var present int64
	if p.Physical.Present {
		present = 1
	}
	return append(registrationArgs(p.Registration), p.EpochKey, p.NextIndex, p.RetiredUnix,
		present, p.Physical.IdentityKey, p.Physical.ExpectedBytes)
}

func cleanupOne(ctx context.Context, executor Executor, query string, args ...any) error {
	res, err := executor.ExecContext(ctx, query, args...)
	if err != nil {
		return err
	}
	if nilCapability(res) {
		return ErrCleanupStale
	}
	n, err := res.RowsAffected()
	if err != nil {
		return err
	}
	if n != 1 {
		return ErrCleanupStale
	}
	return nil
}

// RetireReadyOn CASes exactly an expired Ready, empty-operation v1 row and
// persists its physical disposition. Use the same live outer inventory
// Tx as the exact placeholder detach and quota adjustment. This method
// does not commit, begin, or retry a transaction. On ANY returned error
// the caller must roll back that whole Tx, including a successful CAS if
// the later outbox insert failed. Never unlink on this return value alone.
func RetireReadyOn(ctx context.Context, txExecutor Executor, ready Ready, cutoffUnix, retiredUnix int64, physical PhysicalDisposition) (PendingCleanup, error) {
	if ctx == nil || !txCapability(txExecutor) {
		return PendingCleanup{}, ErrCapability
	}
	if err := ctx.Err(); err != nil {
		return PendingCleanup{}, err
	}
	pending := PendingCleanup{Ready: ready, RetiredUnix: retiredUnix, Physical: physical}
	if pending.validate() != nil || cutoffUnix <= 0 || cutoffUnix > retiredUnix || ready.ExpiresUnix > cutoffUnix {
		return PendingCleanup{}, ErrCleanupProof
	}
	args := append([]any{"canceled", ready.SessionKey, ready.BindingKey, ready.EpochKey, "ready", "", ready.NextIndex},
		registrationArgs(ready.Registration)...)
	args = append(args, cutoffUnix)
	if err := cleanupOne(ctx, txExecutor, retireReadySQL, args...); err != nil {
		return PendingCleanup{}, fmt.Errorf("compare-and-retire upload: %w", err)
	}
	if err := cleanupOne(ctx, txExecutor, insertCleanupSQL, cleanupArgs(pending)...); err != nil {
		return PendingCleanup{}, fmt.Errorf("record upload cleanup outbox: %w", err)
	}
	return pending, nil
}

const (
	pendingAfter = " AND (o.retired_unix>? OR (o.retired_unix=? AND o.session_key>?))"
	pendingOrder = " ORDER BY o.retired_unix,o.session_key LIMIT ?"
)

// FindPendingCleanup discovers bounded committed outbox records only when
// the exact immutable registration and canceled v1 authority still agree.
// Lost or changed authorities stay stored for review; they never authorize
// physical disposal. For physical work use a fresh, independent SQL reader,
// not the currently uncommitted inventory transaction.
func FindPendingCleanup(ctx context.Context, db Queryer, after CleanupCursor, limit int) ([]PendingCleanup, error) {
	if ctx == nil || nilCapability(db) {
		return nil, ErrCapability
	}
	if limit < 1 || limit > MaxCleanupPage || after != (CleanupCursor{}) && (after.RetiredUnix <= 0 || !digestKey(after.SessionKey)) {
		return nil, ErrCleanupPage
	}
	q, args := pendingBase, []any{"canceled", ""}
	if after != (CleanupCursor{}) {
		q += pendingAfter
		args = append(args, after.RetiredUnix, after.RetiredUnix, after.SessionKey)
	}
	args = append(args, limit)
	found := make([]PendingCleanup, 0, limit)
	err := eachRow(ctx, db, q+pendingOrder, args, func(rows *sql.Rows) error {
		var p PendingCleanup
		var present int64
		var done sql.NullInt64
		var state, operation string
		if err := rows.Scan(&p.SessionKey, &p.BindingKey, &p.LocatorKey, &p.OwnerID, &p.FileID, &p.EntityID, &p.PolicyID,
			&p.ExpiresUnix, &p.TotalBytes, &p.ChunkBytes, &p.EpochKey, &p.NextIndex, &p.RetiredUnix, &present,
			&p.Physical.IdentityKey, &p.Physical.ExpectedBytes, &done, &state, &operation); err != nil {
			return err
		}
		p.Physical.Present = present == 1
		if len(found) == limit || present < 0 || present > 1 || done.Valid || state != "canceled" || operation != "" ||
			p.validate() != nil || !after.earlier(p.Cursor()) {
			return ErrCleanupPage
		}
		found = append(found, p)
		after = p.Cursor()
		return nil
	})
	if err != nil {
		return nil, fmt.Errorf("read upload cleanup outbox: %w", err)
	}
	return found, nil
}

// AcknowledgeCleanupOn marks the exact pending row done. An invalid or
// ambiguous physical observation, repeated acknowledgement, or changed
// tuple/authority cannot complete another row. The done row is retained.
func AcknowledgeCleanupOn(ctx context.Context, txExecutor Executor, pending PendingCleanup, proof CleanupProof) error {
	if ctx == nil || !txCapability(txExecutor) {
		return ErrCapability
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if pending.validate() != nil || !proof.ConfirmedAbsent || proof.ObservedUnix < pending.RetiredUnix ||
		proof.LocatorKey != pending.LocatorKey || proof.IdentityKey != pending.Physical.IdentityKey {
		return ErrCleanupProof
	}
	args := append([]any{proof.ObservedUnix}, cleanupArgs(pending)...)
	args = append(args, registrationArgs(pending.Registration)...)
	args = append(args, pending.SessionKey, pending.BindingKey, pending.EpochKey, pending.NextIndex, "canceled", "")
	if err := cleanupOne(ctx, txExecutor, ackCleanupSQL, args...); err != nil {
		return fmt.Errorf("acknowledge upload cleanup: %w", err)
	}
	return nil
}
