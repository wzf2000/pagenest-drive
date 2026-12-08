package reloadretention

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strconv"
	"strings"
)

var (
	// ErrMalformedSlot means that only this record's ordering position
	// could be proved. Advance past it, but never use the zero work value.
	ErrMalformedSlot = errors.New("invalid upload retention scheduler record")
	// ErrIneligibleSlot advances a valid position whose record currently
	// has no matching authority or is not in the state needed for work.
	ErrIneligibleSlot = errors.New("upload retention scheduler record is not eligible")
	// ErrSlotPosition means no safe next position was established.
	ErrSlotPosition = errors.New("invalid upload retention scheduler position")
)

type slotPosition struct {
	stamp int64
	key   string
}

// Ordinary work requires a canonical nonzero lowercase digest. The scheduler
// may skip a broken digest only when its position is an exact SQL-comparable
// 64-byte hex string. Never export an arbitrary damaged value as a cursor.
func slotKeyComparable(key string) bool {
	if len(key) != 64 {
		return false
	}
	for i := range len(key) {
		c := key[i]
		if !(c >= '0' && c <= '9' || c >= 'a' && c <= 'f' || c >= 'A' && c <= 'F') {
			return false
		}
	}
	return true
}

func (p slotPosition) valid() bool {
	return p.stamp > 0 && slotKeyComparable(p.key)
}

func (p slotPosition) earlier(q slotPosition) bool {
	return p.stamp < q.stamp || p.stamp == q.stamp && p.key < q.key
}

type slotLayout struct {
	key, stamp              string
	payloadWidth, timeIndex int
}

var (
	dueSlotLayout       = slotLayout{"r.session_key", "r.expires_unix", 14, 7}
	canceledSlotLayout  = slotLayout{"o.session_key", "o.retired_unix", 22, 12}
	committedSlotLayout = slotLayout{"o.session_key", "o.orphaned_unix", 21, 12}
)

type slotSeek struct {
	table, stamp, scope string
}

var (
	dueSeek       = slotSeek{table, "expires_unix", "expires_unix<=?"}
	canceledSeek  = slotSeek{cleanupTable, "retired_unix", "done_unix IS NULL"}
	committedSeek = slotSeek{committedOrphanTable, "orphaned_unix", "done_unix IS NULL"}
)

func (s slotSeek) rangeQuery(extra string) string {
	return "SELECT " + s.stamp + ",session_key FROM " + s.table + " WHERE " + s.scope + extra +
		" ORDER BY " + s.stamp + ",session_key LIMIT 1"
}

func (s slotSeek) selectKey(after slotPosition, scopeArgs []any) (string, []any) {
	if after == (slotPosition{}) {
		return s.rangeQuery(""), scopeArgs
	}
	// Seek the composite index in two disjoint bounded ranges. This
	// avoids row-value/OR plans that scan the earlier index prefix before
	// applying the cursor. Each branch chooses only a covered key, then
	// one of at most two keys proceeds to any payload or authority join.
	tie := s.rangeQuery(" AND " + s.stamp + "=? AND session_key>?")
	rest := s.rangeQuery(" AND " + s.stamp + ">?")
	tuple := s.stamp + ",session_key"
	q := "SELECT " + tuple + " FROM (" + tie + ") AS same_stamp UNION ALL SELECT " +
		tuple + " FROM (" + rest + ") AS later_stamp ORDER BY " + tuple + " LIMIT 1"
	args := append(append([]any(nil), scopeArgs...), after.stamp, after.key)
	args = append(args, scopeArgs...)
	return q, append(args, after.stamp)
}

func (s slotSeek) payload(selection, prefix string) string {
	return " FROM (" + selection + ") AS k INNER JOIN " + s.table + " AS " + prefix +
		" ON " + prefix + ".session_key=k.session_key AND " + prefix + "." + s.stamp + "=k." + s.stamp
}

const slotFenceFields = ",f.epoch_key,f.next_index,f.fence_state,f.operation_key"

func dueSlotQuery(after slotPosition, cutoff int64) (string, []any) {
	key, args := dueSeek.selectKey(after, []any{cutoff})
	return "SELECT " + qualifyFields("r.", registrationFields) + slotFenceFields + dueSeek.payload(key, "r") + " LEFT JOIN " +
		fenceTable + " AS f ON f.session_key=r.session_key AND f.binding_key=r.binding_key", args
}

func outboxSlotQuery(seek slotSeek, fields string, after slotPosition) (string, []any) {
	key, args := seek.selectKey(after, nil)
	return "SELECT " + qualifyFields("o.", fields) + ",o.done_unix,r.session_key" + slotFenceFields +
		seek.payload(key, "o") + " LEFT JOIN " + table + " AS r ON " + equalsColumns("r.", "o.", registrationFields) +
		" LEFT JOIN " + fenceTable + " AS f ON " + equalsColumns("f.", "o.", "session_key,binding_key,epoch_key,next_index"), args
}

type slotFence struct {
	epoch, state, operation sql.NullString
	next                    sql.NullInt64
}

func (f *slotFence) appendDest(dest []any) []any {
	return append(dest, &f.epoch, &f.next, &f.state, &f.operation)
}

func (f slotFence) eligible(r Registration, desired string) error {
	if !f.epoch.Valid && !f.next.Valid && !f.state.Valid && !f.operation.Valid {
		return ErrIneligibleSlot
	}
	if !f.epoch.Valid || !f.next.Valid || !f.state.Valid || !f.operation.Valid ||
		!digestKey(f.epoch.String) || f.next.Int64 < 0 {
		return ErrMalformedSlot
	}
	count := 1 + (r.TotalBytes-1)/r.ChunkBytes
	switch f.state.String {
	case "ready", "ambiguous", "canceled":
		if f.operation.String != "" || f.next.Int64 >= count {
			return ErrMalformedSlot
		}
	case "writing", "checking", "canceling":
		if !digestKey(f.operation.String) || f.next.Int64 >= count {
			return ErrMalformedSlot
		}
	case "committed":
		if f.operation.String != "" || f.next.Int64 != count {
			return ErrMalformedSlot
		}
	default:
		return ErrMalformedSlot
	}
	if f.state.String != desired {
		return ErrIneligibleSlot
	}
	return nil
}

func (s slotLayout) query(q string) string {
	// This is a projection only; the indexed WHERE and ORDER BY stay
	// unchanged. SQLite's manifestly typed columns can contain BLOBs
	// which Scan would quietly coerce to comparable-looking values, but
	// which do not occupy the string/integer position bound in keyset SQL.
	// MariaDB VARBINARY and BIGINT compare exactly with these casts for
	// the bounded ASCII and positive integer values admitted below.
	return "SELECT CASE WHEN " + s.key + "=CAST(" + s.key + " AS CHAR) AND " +
		s.stamp + "=CAST(" + s.stamp + " AS SIGNED) THEN 1 ELSE 0 END," +
		strings.TrimPrefix(q, "SELECT ")
}

type slotDiscard struct{}

func (slotDiscard) Scan(any) error { return nil }

func (s slotLayout) position(rows *sql.Rows) (slotPosition, bool) {
	var witness int64
	var rawKey, rawStamp any
	dest := make([]any, s.payloadWidth+1)
	for i := range dest {
		dest[i] = slotDiscard{}
	}
	dest[0], dest[1], dest[1+s.timeIndex] = &witness, &rawKey, &rawStamp
	if rows.Scan(dest...) != nil || witness != 1 {
		return slotPosition{}, false
	}
	var p slotPosition
	switch v := rawKey.(type) {
	case string:
		p.key = v
	case []byte:
		if len(v) == 64 {
			p.key = string(v)
		}
	}
	switch v := rawStamp.(type) {
	case int64:
		p.stamp = v
	case []byte:
		// MySQL's text protocol returns BIGINT as canonical decimal bytes
		// rather than the binary protocol's int64. The SQL equality proof
		// above already excludes SQLite's ambiguously ordered BLOBs.
		if len(v) > 0 && len(v) < 20 {
			n, err := strconv.ParseInt(string(v), 10, 64)
			if err == nil && strconv.FormatInt(n, 10) == string(v) {
				p.stamp = n
			}
		}
	}
	return p, p.valid()
}

func scanSlot[V any](ctx context.Context, db Queryer, query string, args []any, layout slotLayout,
	after slotPosition, cutoff int64, decode func(*sql.Rows) (V, error)) (V, slotPosition, bool, error) {
	var zero, value V
	var next slotPosition
	var seen bool
	var classify error
	err := eachRow(ctx, db, layout.query(query), args, func(rows *sql.Rows) error {
		if seen {
			return ErrSlotPosition
		}
		seen = true
		p, ok := layout.position(rows)
		if !ok || !after.earlier(p) || cutoff > 0 && p.stamp > cutoff {
			return ErrSlotPosition
		}
		next = p
		value, classify = decode(rows)
		return nil
	})
	if err != nil {
		// In particular a stream error after a malformed row revokes the
		// cursor; it is not a successful single-row read.
		return zero, slotPosition{}, false, fmt.Errorf("read upload retention scheduler slot: %w", err)
	}
	if !seen {
		return zero, slotPosition{}, true, nil
	}
	if classify == ErrIneligibleSlot {
		return zero, next, false, ErrIneligibleSlot
	}
	if classify != nil {
		// Payload conversion errors can include a damaged bound value;
		// expose only this generic sentinel, never the underlying text.
		return zero, next, false, ErrMalformedSlot
	}
	return value, next, false, nil
}

// ScanDueReadySlot reads one indexed discovery record. Only a successful
// result carries work, and that work still needs a separate transactional
// proof. ErrMalformedSlot and ErrIneligibleSlot carry a position but no
// work; all other errors carry neither. Clean exhaustion has end=true.
func ScanDueReadySlot(ctx context.Context, db Queryer, cutoffUnix int64, after Cursor) (Ready, Cursor, bool, error) {
	if ctx == nil || !independentCommittedReader(db) {
		return Ready{}, Cursor{}, false, ErrCapability
	}
	if err := ctx.Err(); err != nil {
		return Ready{}, Cursor{}, false, err
	}
	pos := slotPosition{after.ExpiresUnix, after.SessionKey}
	if cutoffUnix <= 0 || pos != (slotPosition{}) && (!pos.valid() || pos.stamp > cutoffUnix) {
		return Ready{}, Cursor{}, false, ErrSlotPosition
	}
	q, args := dueSlotQuery(pos, cutoffUnix)
	got, next, end, err := scanSlot(ctx, db, q, args, dueSlotLayout, pos, cutoffUnix, func(rows *sql.Rows) (Ready, error) {
		var r Ready
		var f slotFence
		dest := append([]any{slotDiscard{}}, registrationDest(&r.Registration)...)
		if rows.Scan(f.appendDest(dest)...) != nil || r.Validate() != nil {
			return Ready{}, ErrMalformedSlot
		}
		if err := f.eligible(r.Registration, "ready"); err != nil {
			return Ready{}, err
		}
		r.EpochKey, r.NextIndex = f.epoch.String, f.next.Int64
		return r, nil
	})
	return got, Cursor{next.stamp, next.key}, end, err
}

// ScanPendingCleanupSlot reads exactly one indexed canceled outbox record.
// See ScanDueReadySlot for cursor semantics. Before physical replay, always
// independently re-read the exact work via ReadPendingCleanupExact.
func ScanPendingCleanupSlot(ctx context.Context, db Queryer, after CleanupCursor) (PendingCleanup, CleanupCursor, bool, error) {
	if ctx == nil || !independentCommittedReader(db) {
		return PendingCleanup{}, CleanupCursor{}, false, ErrCapability
	}
	if err := ctx.Err(); err != nil {
		return PendingCleanup{}, CleanupCursor{}, false, err
	}
	pos := slotPosition{after.RetiredUnix, after.SessionKey}
	if pos != (slotPosition{}) && !pos.valid() {
		return PendingCleanup{}, CleanupCursor{}, false, ErrSlotPosition
	}
	q, args := outboxSlotQuery(canceledSeek, outboxFields, pos)
	got, next, end, err := scanSlot(ctx, db, q, args, canceledSlotLayout, pos, 0, func(rows *sql.Rows) (PendingCleanup, error) {
		var p PendingCleanup
		var present int64
		var done sql.NullInt64
		var exactReg sql.NullString
		var f slotFence
		dest := append([]any{slotDiscard{}}, registrationDest(&p.Registration)...)
		dest = append(dest, &p.EpochKey, &p.NextIndex, &p.RetiredUnix, &present, &p.Physical.IdentityKey,
			&p.Physical.ExpectedBytes, &done, &exactReg)
		if rows.Scan(f.appendDest(dest)...) != nil || present < 0 || present > 1 || done.Valid {
			return PendingCleanup{}, ErrMalformedSlot
		}
		p.Physical.Present = present == 1
		if p.validate() != nil || exactReg.Valid && exactReg.String != p.SessionKey {
			return PendingCleanup{}, ErrMalformedSlot
		}
		if !exactReg.Valid {
			return PendingCleanup{}, ErrIneligibleSlot
		}
		if err := f.eligible(p.Registration, "canceled"); err != nil {
			return PendingCleanup{}, err
		}
		if f.epoch.String != p.EpochKey || f.next.Int64 != p.NextIndex {
			return PendingCleanup{}, ErrIneligibleSlot
		}
		return p, nil
	})
	return got, CleanupCursor{next.stamp, next.key}, end, err
}

// ScanCommittedOrphanSlot reads exactly one indexed committed-orphan outbox
// record. See ScanDueReadySlot for cursor semantics. ReadCommittedOrphanExact
// is still required when attesting physical replay.
func ScanCommittedOrphanSlot(ctx context.Context, db Queryer, after CommittedOrphanCursor) (CommittedOrphan, CommittedOrphanCursor, bool, error) {
	if ctx == nil || !independentCommittedReader(db) {
		return CommittedOrphan{}, CommittedOrphanCursor{}, false, ErrCapability
	}
	if err := ctx.Err(); err != nil {
		return CommittedOrphan{}, CommittedOrphanCursor{}, false, err
	}
	pos := slotPosition{after.OrphanedUnix, after.SessionKey}
	if pos != (slotPosition{}) && !pos.valid() {
		return CommittedOrphan{}, CommittedOrphanCursor{}, false, ErrSlotPosition
	}
	q, args := outboxSlotQuery(committedSeek, committedOrphanFields, pos)
	got, next, end, err := scanSlot(ctx, db, q, args, committedSlotLayout, pos, 0,
		func(rows *sql.Rows) (CommittedOrphan, error) {
			var p CommittedOrphan
			var done sql.NullInt64
			var exactReg sql.NullString
			var f slotFence
			p.Physical.Present = true
			dest := append([]any{slotDiscard{}}, registrationDest(&p.Registration)...)
			dest = append(dest, &p.EpochKey, &p.NextIndex, &p.OrphanedUnix, &p.Physical.IdentityKey,
				&p.Physical.ExpectedBytes, &done, &exactReg)
			if rows.Scan(f.appendDest(dest)...) != nil || done.Valid || p.Validate() != nil ||
				exactReg.Valid && exactReg.String != p.SessionKey {
				return CommittedOrphan{}, ErrMalformedSlot
			}
			if !exactReg.Valid {
				return CommittedOrphan{}, ErrIneligibleSlot
			}
			if err := f.eligible(p.Registration, committedState); err != nil {
				return CommittedOrphan{}, err
			}
			if f.epoch.String != p.EpochKey || f.next.Int64 != p.NextIndex {
				return CommittedOrphan{}, ErrIneligibleSlot
			}
			return p, nil
		})
	return got, CommittedOrphanCursor{next.stamp, next.key}, end, err
}
