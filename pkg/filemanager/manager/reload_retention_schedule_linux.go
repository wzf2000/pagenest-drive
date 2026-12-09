//go:build linux && go1.24

package manager

import (
	"context"
	"database/sql"
	"errors"
	"sync/atomic"
	"time"

	"github.com/wzf2000/pagenest-drive/internal/reloadretention"
	"github.com/wzf2000/pagenest-drive/inventory"
)

var (
	ErrReloadRetentionSchedule = errors.New("reload retention schedule is not admitted")
	ErrReloadRetentionTickBusy = errors.New("reload retention tick already active")
)

type ReloadRetentionExpire func(context.Context, reloadretention.Ready, int64) error

// ReloadRetentionTickLimits independently cap indexed slots, attempted work,
// and a single owner's share of the tick. TimeLimit spans the whole tick;
// ItemTimeout also caps an individual discovery call or attempted item.
// The trusted expiry callback and the runtime SQL/I/O layers must honor their
// contexts; we never dispatch background work to simulate a timeout.
type ReloadRetentionTickLimits struct {
	MaxItems, MaxScans, MaxPerOwner int
	TimeLimit, ItemTimeout, Grace   time.Duration
}

type ReloadRetentionLane string

const (
	ReloadRetentionDue              ReloadRetentionLane = "due"
	ReloadRetentionCanceledCleanup  ReloadRetentionLane = "canceled-cleanup"
	ReloadRetentionCommitDiscovery  ReloadRetentionLane = "committed-discovery"
	ReloadRetentionCommittedCleanup ReloadRetentionLane = "committed-cleanup"
)

var reloadRetentionLaneOrder = [...]ReloadRetentionLane{
	ReloadRetentionDue, ReloadRetentionCanceledCleanup, ReloadRetentionCommitDiscovery, ReloadRetentionCommittedCleanup,
}

// Reports contain only bounded counters, never SQL text, owner IDs, cursors,
// locator hashes, credential-bearing errors, or physical paths.
type ReloadRetentionLaneReport struct {
	Lane                         ReloadRetentionLane
	Scans, Observed, Empty       int
	Invalid, Blocked, Ineligible int
	OwnerSkipped, Attempts       int
	Completed, Stale, Failed     int
}

type ReloadRetentionTickReport struct {
	Scans, Attempts int
	Stop            string
	Lanes           [4]ReloadRetentionLaneReport
}

type reloadScheduleCursor struct {
	at  int64
	key string
}

func (o reloadScheduleCursor) before(n reloadScheduleCursor) bool {
	if n == (reloadScheduleCursor{}) {
		return false
	}
	// The zero cursor is an explicit sentinel, not a SQL position.
	return o == (reloadScheduleCursor{}) || o.at < n.at || o.at == n.at && o.key < n.key
}

type reloadScheduleSlot struct {
	next  reloadScheduleCursor
	end   bool
	owner int64
	run   func(context.Context) error
}

type reloadScheduleScan func(ctx context.Context, cutoffUnix int64, after reloadScheduleCursor) (reloadScheduleSlot, error)

// ReloadRetentionSchedule owns the in-memory round-robin and lane keysets.
// Keep one instance per worker/cadence. It does not launch a goroutine,
// install startup behavior, or persist any cursors/credentials to disk.
// Rebuilding it safely restarts each lane from its first indexed slot.
type ReloadRetentionSchedule struct {
	active      func(context.Context) error
	closeWorker func() error
	scans       [4]reloadScheduleScan
	busy        atomic.Bool
	closed      bool // guarded by busy
	next        int
	cursor      [4]reloadScheduleCursor
}

// NewReloadRetentionSchedule uses the worker's independently proven Ent
// pool. The expiry callback must acquire the same retained locator lease as
// upload, reads and cleanup, and repeat exact due/authority checks inside
// its own transaction; a discovered row is not retirement authorization.
func NewReloadRetentionSchedule(worker *ReloadRetentionWorker, expire ReloadRetentionExpire) (*ReloadRetentionSchedule, error) {
	if worker == nil || worker.db == nil || worker.storage == nil || expire == nil {
		return nil, ErrReloadRetentionSchedule
	}
	s := &ReloadRetentionSchedule{active: worker.allowed, closeWorker: worker.Close}
	s.scans[0] = func(ctx context.Context, cutoff int64, base reloadScheduleCursor) (reloadScheduleSlot, error) {
		value, next, end, err := reloadretention.ScanDueReadySlot(ctx, worker.db, cutoff, reloadretention.Cursor{
			ExpiresUnix: base.at, SessionKey: base.key,
		})
		slot := reloadScheduleSlot{next: reloadScheduleCursor{next.ExpiresUnix, next.SessionKey}, end: end}
		if err == nil && !end {
			slot.owner = value.OwnerID
			slot.run = func(ctx context.Context) error { return expire(ctx, value, cutoff) }
		}
		return slot, err
	}
	s.scans[1] = func(ctx context.Context, _ int64, base reloadScheduleCursor) (reloadScheduleSlot, error) {
		value, next, end, err := reloadretention.ScanPendingCleanupSlot(ctx, worker.db, reloadretention.CleanupCursor{
			RetiredUnix: base.at, SessionKey: base.key,
		})
		slot := reloadScheduleSlot{next: reloadScheduleCursor{next.RetiredUnix, next.SessionKey}, end: end}
		if err == nil && !end {
			slot.owner = value.OwnerID
			slot.run = func(ctx context.Context) error { return worker.RunCanceled(ctx, value) }
		}
		return slot, err
	}
	s.scans[2] = worker.scanReloadCommittedCandidate
	s.scans[3] = func(ctx context.Context, _ int64, base reloadScheduleCursor) (reloadScheduleSlot, error) {
		value, next, end, err := reloadretention.ScanCommittedOrphanSlot(ctx, worker.db, reloadretention.CommittedOrphanCursor{
			OrphanedUnix: base.at, SessionKey: base.key,
		})
		slot := reloadScheduleSlot{next: reloadScheduleCursor{next.OrphanedUnix, next.SessionKey}, end: end}
		if err == nil && !end {
			slot.owner = value.OwnerID
			slot.run = func(ctx context.Context) error { return worker.RunCommittedOrphan(ctx, value) }
		}
		return slot, err
	}
	return s, nil
}

// Close owns the successfully composed worker's descriptors. Stop and join
// the cadence first; a concurrent Tick is rejected without closing the
// worker under a callback. Repeated Close after successful admission is safe.
func (s *ReloadRetentionSchedule) Close() error {
	if s == nil || s.closeWorker == nil {
		return ErrReloadRetentionSchedule
	}
	if !s.busy.CompareAndSwap(false, true) {
		return ErrReloadRetentionTickBusy
	}
	defer s.busy.Store(false)
	if s.closed {
		return nil
	}
	s.closed = true
	return s.closeWorker()
}

func (l ReloadRetentionTickLimits) valid() bool {
	return l.MaxItems > 0 && l.MaxItems <= 128 && l.MaxScans > 0 && l.MaxScans <= 512 &&
		l.MaxPerOwner > 0 && l.MaxPerOwner <= l.MaxItems &&
		l.TimeLimit > 0 && l.TimeLimit <= time.Minute && l.ItemTimeout > 0 && l.ItemTimeout <= l.TimeLimit &&
		l.Grace >= 0 && l.Grace <= 30*24*time.Hour
}

func reloadRetentionStale(err error) bool {
	return errors.Is(err, reloadretention.ErrCleanupStale) || errors.Is(err, reloadretention.ErrCommittedOrphanStale) ||
		errors.Is(err, inventory.ErrReloadCommittedOrphan) || errors.Is(err, sql.ErrNoRows)
}

// Tick attempts at most one slot of each runnable lane before returning to
// it. On clean EOF a lane wraps for the *next* tick. A malformed or
// ineligible row with a verified key advances without work; unknown
// SQL/cursor errors park the lane for this tick without fabricating progress.
// Failed/stale/owner-capped rows are revisited on the next sweep rather
// than busy-retrying.
func (s *ReloadRetentionSchedule) Tick(ctx context.Context, limits ReloadRetentionTickLimits) (r ReloadRetentionTickReport, err error) {
	for i, lane := range reloadRetentionLaneOrder {
		r.Lanes[i].Lane = lane
	}
	if s == nil || ctx == nil || s.active == nil || !limits.valid() {
		return r, ErrReloadRetentionSchedule
	}
	for _, scan := range s.scans {
		if scan == nil {
			return r, ErrReloadRetentionSchedule
		}
	}
	if !s.busy.CompareAndSwap(false, true) {
		r.Stop = "busy"
		return r, ErrReloadRetentionTickBusy
	}
	defer s.busy.Store(false)
	if s.closed {
		r.Stop = "inactive"
		return r, ErrReloadRetentionSchedule
	}
	if err := ctx.Err(); err != nil {
		r.Stop = "canceled"
		return r, err
	}
	if err := s.active(ctx); err != nil {
		r.Stop = "inactive"
		return r, ErrReloadRetentionSchedule
	}
	cutoff := time.Now().Add(-limits.Grace).Unix()
	if cutoff <= 0 {
		return r, ErrReloadRetentionSchedule
	}
	if s.cursor[0].at > cutoff {
		// The operator changed grace or the wall clock moved backwards.
		s.cursor[0] = reloadScheduleCursor{}
	}
	tick, cancel := context.WithTimeout(ctx, limits.TimeLimit)
	defer cancel()
	startLane := s.next
	defer func() {
		// A symmetric full sweep can otherwise always start at lane 0,
		// allowing a repeatedly failing first task for one owner to
		// consume that owner's cap ahead of other lanes every tick.
		if r.Scans != 0 && s.next == startLane {
			s.next = (startLane + 1) % len(s.scans)
		}
	}()
	owners := make(map[int64]int, limits.MaxItems)
	parked := [4]bool{}
	remaining := len(parked)
	for remaining != 0 && r.Scans < limits.MaxScans && r.Attempts < limits.MaxItems {
		if tick.Err() != nil {
			break
		}
		if err := s.active(tick); err != nil {
			if tick.Err() != nil {
				break
			}
			r.Stop = "inactive"
			return r, ErrReloadRetentionSchedule
		}
		index := s.next
		s.next = (index + 1) % len(parked)
		if parked[index] {
			continue
		}
		counts := &r.Lanes[index]
		counts.Scans++
		r.Scans++
		current := s.cursor[index]
		query, release := context.WithTimeout(tick, limits.ItemTimeout)
		slot, scanErr := s.scans[index](query, cutoff, current)
		queryErr := query.Err()
		release()
		if queryErr != nil && scanErr == nil {
			scanErr = queryErr
		}
		park := func() { parked[index] = true; remaining-- }
		if scanErr == nil && slot.end && slot.next == (reloadScheduleCursor{}) && slot.run == nil {
			counts.Empty++
			s.cursor[index] = reloadScheduleCursor{}
			park()
			continue
		}
		advanced := !slot.end && current.before(slot.next) && (index != 0 || slot.next.at <= cutoff)
		malformed := errors.Is(scanErr, reloadretention.ErrMalformedSlot)
		ineligible := errors.Is(scanErr, reloadretention.ErrIneligibleSlot)
		if malformed != ineligible && queryErr == nil && advanced && slot.run == nil {
			s.cursor[index] = slot.next
			counts.Observed++
			if malformed {
				counts.Invalid++
			} else {
				counts.Ineligible++
			}
			continue
		}
		if scanErr != nil || !advanced {
			counts.Blocked++
			park()
			continue
		}
		counts.Observed++
		if slot.run == nil {
			s.cursor[index] = slot.next
			counts.Ineligible++
			continue
		}
		if slot.owner <= 0 {
			s.cursor[index] = slot.next
			counts.Invalid++
			continue
		}
		if owners[slot.owner] >= limits.MaxPerOwner {
			s.cursor[index] = slot.next
			counts.OwnerSkipped++
			continue
		}
		if tick.Err() != nil {
			// No work attempted: leave this key for the next tick.
			break
		}
		if err := s.active(tick); err != nil {
			if tick.Err() != nil {
				break
			}
			r.Stop = "inactive"
			return r, ErrReloadRetentionSchedule
		}
		s.cursor[index] = slot.next
		owners[slot.owner]++
		r.Attempts++
		counts.Attempts++
		item, release := context.WithTimeout(tick, limits.ItemTimeout)
		runErr := slot.run(item)
		itemErr := item.Err()
		release()
		switch {
		case runErr == nil && itemErr == nil:
			counts.Completed++
		case reloadRetentionStale(runErr):
			counts.Stale++
		default:
			counts.Failed++
		}
	}
	switch {
	case ctx.Err() != nil:
		r.Stop = "canceled"
		return r, ctx.Err()
	case tick.Err() != nil:
		r.Stop = "time-budget"
	case r.Attempts >= limits.MaxItems:
		r.Stop = "item-budget"
	case r.Scans >= limits.MaxScans:
		r.Stop = "scan-budget"
	default:
		r.Stop = "sweep-paused"
	}
	return r, nil
}

// Witness exactly one immutable indexed entity ID before attempting its
// business proof. IDs of already-queued or definitively malformed entities
// still advance. This never scans the business table to seek a match.
const reloadScheduledCommittedPoint = "SELECT p.entity_id,o.entity_id FROM " +
	"(SELECT entity_id FROM upload_reload_retention_v1 WHERE entity_id>? ORDER BY entity_id LIMIT 1) AS p " +
	"LEFT JOIN upload_reload_committed_orphan_v1 AS o ON o.entity_id=p.entity_id"

func (w *ReloadRetentionWorker) scanReloadCommittedCandidate(ctx context.Context, _ int64, after reloadScheduleCursor) (reloadScheduleSlot, error) {
	if err := w.allowed(ctx); err != nil || after.at < 0 || after.key != "" {
		return reloadScheduleSlot{}, ErrReloadRetentionSchedule
	}
	rows, err := w.db.QueryContext(ctx, reloadScheduledCommittedPoint, after.at)
	if err != nil {
		return reloadScheduleSlot{}, err
	}
	if rows == nil {
		return reloadScheduleSlot{}, ErrReloadRetentionSchedule
	}
	defer rows.Close()
	if !rows.Next() {
		if err := errors.Join(rows.Err(), rows.Close()); err != nil {
			return reloadScheduleSlot{}, err
		}
		return reloadScheduleSlot{end: true}, nil
	}
	var id int64
	var linked sql.NullInt64
	if err := rows.Scan(&id, &linked); err != nil {
		return reloadScheduleSlot{}, err
	}
	if id <= after.at || rows.Next() {
		return reloadScheduleSlot{}, ErrReloadRetentionSchedule
	}
	if err := errors.Join(rows.Err(), rows.Close()); err != nil {
		return reloadScheduleSlot{}, err
	}
	slot := reloadScheduleSlot{next: reloadScheduleCursor{at: id}}
	if linked.Valid {
		if linked.Int64 != id {
			return slot, reloadretention.ErrMalformedSlot
		}
		return slot, nil
	}
	registration, err := reloadretention.LookupRegistrationByEntity(ctx, w.db, id)
	if errors.Is(err, reloadretention.ErrRegistration) {
		return slot, reloadretention.ErrMalformedSlot
	}
	if errors.Is(err, sql.ErrNoRows) {
		return slot, nil
	}
	if err != nil {
		return reloadScheduleSlot{}, err
	}
	entity, err := inventory.ReadReloadCommittedOrphanEntity(ctx, w.db, w.storagePath, registration)
	if reloadRetentionStale(err) {
		return slot, nil
	}
	if err != nil {
		return reloadScheduleSlot{}, err
	}
	if entity == nil || int64(entity.ID) != id {
		return slot, reloadretention.ErrMalformedSlot
	}
	slot.owner = registration.OwnerID
	slot.run = func(ctx context.Context) error {
		_, err := w.EnqueueCommittedCandidate(ctx, registration)
		return err
	}
	return slot, nil
}
