package reloadretention

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
)

var committedRegistrationPoint = "SELECT " + qualifyFields("r.", registrationFields) +
	",f.epoch_key,f.next_index,f.fence_state,f.operation_key FROM " + table +
	" AS r INNER JOIN " + fenceTable + " AS f ON f.session_key=r.session_key AND f.binding_key=r.binding_key" +
	" WHERE r.session_key=? AND f.fence_state=? AND f.operation_key=? LIMIT 2"

// ReadCommittedRegistration strictly attests the indexed immutable
// registration and exact empty-operation, fully committed v1 fence.
// This does not establish that the entity is orphaned or that its
// physical object can be retired; those need separate proof. Use a
// fresh independent committed reader for post-commit physical checks.
func ReadCommittedRegistration(ctx context.Context, db Queryer, expected Registration) error {
	if ctx == nil || nilCapability(db) {
		return ErrCapability
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := expected.Validate(); err != nil {
		return err
	}
	var got Registration
	var epoch, state, operation string
	var next int64
	dest := append(registrationDest(&got), &epoch, &next, &state, &operation)
	err := oneRow(ctx, db, committedRegistrationPoint, []any{expected.SessionKey, "committed", ""}, dest...)
	if errors.Is(err, sql.ErrNoRows) {
		return ErrCleanupStale
	}
	if err != nil {
		return fmt.Errorf("read committed upload retention registration: %w", err)
	}
	if got.Validate() != nil || !digestKey(epoch) {
		return ErrRegistration
	}
	if got != expected || state != "committed" || operation != "" || next != 1+(expected.TotalBytes-1)/expected.ChunkBytes {
		return ErrCleanupStale
	}
	return nil
}
