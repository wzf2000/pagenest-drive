package reloadretention

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
)

const MaxReservationBatch = 128

var ErrReservationLookup = errors.New("invalid upload retention reservation lookup")

const (
	registrationLookup = "SELECT " + registrationFields + " FROM " + table
	reservationEntity  = registrationLookup + " WHERE entity_id=? LIMIT 2"
	reservationLocator = registrationLookup + " WHERE locator_key=? LIMIT 2"
	reservationBatch   = registrationLookup + " WHERE entity_id IN ("
)

func registrationDest(r *Registration) []any {
	return []any{&r.SessionKey, &r.BindingKey, &r.LocatorKey, &r.OwnerID, &r.FileID, &r.EntityID,
		&r.PolicyID, &r.ExpiresUnix, &r.TotalBytes, &r.ChunkBytes}
}

// LookupRegistrationByEntity reads the immutable entity-ID reservation.
// sql.ErrNoRows means only that no matching registration exists on this
// index. Completed/retired registrations continue to reserve their IDs.
// Mutating application paths should use their current inventory Tx.
func LookupRegistrationByEntity(ctx context.Context, db Queryer, entityID int64) (Registration, error) {
	if entityID <= 0 {
		return Registration{}, ErrReservationLookup
	}
	return lookupRegistration(ctx, db, reservationEntity, entityID, func(r Registration) bool {
		return r.EntityID == entityID
	})
}

// LookupRegistrationByLocator probes the separate unique binary locator
// index. The caller supplies a canonical server-derived digest, never an
// arbitrary source string. Absence on this index does not disprove entity
// ownership; a caller that knows both identities must check each.
func LookupRegistrationByLocator(ctx context.Context, db Queryer, locatorKey string) (Registration, error) {
	if !digestKey(locatorKey) {
		return Registration{}, ErrReservationLookup
	}
	return lookupRegistration(ctx, db, reservationLocator, locatorKey, func(r Registration) bool {
		return r.LocatorKey == locatorKey
	})
}

func lookupRegistration(ctx context.Context, db Queryer, query string, key any, exact func(Registration) bool) (Registration, error) {
	if ctx == nil || nilCapability(db) {
		return Registration{}, ErrCapability
	}
	if err := ctx.Err(); err != nil {
		return Registration{}, err
	}
	var r Registration
	var found bool
	err := eachRow(ctx, db, query, []any{key}, func(rows *sql.Rows) error {
		if found {
			return ErrSchemaMismatch
		}
		found = true
		return rows.Scan(registrationDest(&r)...)
	})
	if errors.Is(err, sql.ErrNoRows) {
		// A driver/query/iteration error is not a successfully examined
		// empty result. Do not leak an absence signal to destructive callers.
		return Registration{}, fmt.Errorf("invalid empty-result signal from upload retention query: %w", ErrReservationLookup)
	}
	if err != nil {
		return Registration{}, fmt.Errorf("read upload retention reservation: %w", err)
	}
	if !found {
		return Registration{}, sql.ErrNoRows
	}
	if !exact(r) || r.Validate() != nil {
		return Registration{}, ErrRegistration
	}
	return r, nil
}

// FindReservedEntities gives the exact immutable registrations matching
// up to MaxReservationBatch distinct positive entity IDs. Use the same
// current inventory Tx when excluding registered entities from a mutable
// set. A missing map key means only no match on the entity index, not on
// the independent locator index. Errors return no partially checked map.
func FindReservedEntities(ctx context.Context, db Queryer, entityIDs []int64) (map[int64]Registration, error) {
	if ctx == nil || nilCapability(db) {
		return nil, ErrCapability
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if len(entityIDs) > MaxReservationBatch {
		return nil, ErrReservationLookup
	}
	checked := make(map[int64]Registration, len(entityIDs))
	if len(entityIDs) == 0 {
		return checked, nil
	}
	requested := make(map[int64]bool, len(entityIDs))
	args := make([]any, 0, len(entityIDs)+1)
	for _, id := range entityIDs {
		if id <= 0 || requested[id] {
			return nil, ErrReservationLookup
		}
		requested[id] = true
		args = append(args, id)
	}
	args = append(args, len(entityIDs)+1)
	q := reservationBatch + strings.Repeat("?,", len(entityIDs)-1) + "?) LIMIT ?"
	sessions, locators := make(map[string]bool, len(entityIDs)), make(map[string]bool, len(entityIDs))
	err := eachRow(ctx, db, q, args, func(rows *sql.Rows) error {
		var r Registration
		if err := rows.Scan(registrationDest(&r)...); err != nil {
			return err
		}
		if r.Validate() != nil || !requested[r.EntityID] || sessions[r.SessionKey] || locators[r.LocatorKey] {
			return ErrRegistration
		}
		if _, found := checked[r.EntityID]; found {
			return ErrRegistration
		}
		sessions[r.SessionKey], locators[r.LocatorKey] = true, true
		checked[r.EntityID] = r
		return nil
	})
	if errors.Is(err, sql.ErrNoRows) {
		return nil, fmt.Errorf("invalid empty-result signal from upload retention batch query: %w", ErrReservationLookup)
	}
	if err != nil {
		return nil, fmt.Errorf("read upload retention reservation batch: %w", err)
	}
	return checked, nil
}

const pendingPointFilter = " AND o.session_key=? LIMIT 2"

// ReadPendingCleanupExact rereads a candidate by its session primary key.
// The canceled fence, exact immutable registration, and full disposition
// must still match. Use an independent committed reader immediately before
// physical replay, under the application's separate writer exclusion.
// A successful result is not a lock. Missing, changed, or completed
// authority returns ErrCleanupStale; invalid input or corrupt rows fail.
func ReadPendingCleanupExact(ctx context.Context, db Queryer, expected PendingCleanup) (PendingCleanup, error) {
	if ctx == nil || nilCapability(db) {
		return PendingCleanup{}, ErrCapability
	}
	if err := ctx.Err(); err != nil {
		return PendingCleanup{}, err
	}
	if err := expected.validate(); err != nil {
		return PendingCleanup{}, err
	}
	var got PendingCleanup
	var present int64
	var done sql.NullInt64
	var state, operation string
	dest := append(registrationDest(&got.Registration), &got.EpochKey, &got.NextIndex, &got.RetiredUnix, &present,
		&got.Physical.IdentityKey, &got.Physical.ExpectedBytes, &done, &state, &operation)
	if err := oneRow(ctx, db, pendingBase+pendingPointFilter, []any{"canceled", "", expected.SessionKey}, dest...); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return PendingCleanup{}, ErrCleanupStale
		}
		return PendingCleanup{}, fmt.Errorf("reread exact upload cleanup outbox: %w", err)
	}
	got.Physical.Present = present == 1
	if present < 0 || present > 1 || got.validate() != nil {
		return PendingCleanup{}, ErrCleanupProof
	}
	if done.Valid || state != "canceled" || operation != "" || got != expected {
		return PendingCleanup{}, ErrCleanupStale
	}
	return got, nil
}
