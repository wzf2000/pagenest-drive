package reloadretention

import (
	"context"
	"database/sql/driver"
	"errors"
	"strings"
	"testing"
)

func TestReadCommittedRegistrationRequiresCompleteExactFence(t *testing.T) {
	ctx := context.Background()
	p := sample() // 11 bytes by four = three accepted chunks including the final short chunk.
	epoch := strings.Repeat("e", 64)
	peer := p
	peer.EntityID++
	full := append(reservationRowMock(p), epoch, int64(3), "committed", "")
	const exact = "SELECT r.session_key,r.binding_key,r.locator_key,r.owner_id,r.file_id,r.entity_id,r.policy_id," +
		"r.expires_unix,r.total_bytes,r.chunk_bytes,f.epoch_key,f.next_index,f.fence_state,f.operation_key" +
		" FROM upload_reload_retention_v1 AS r INNER JOIN upload_reload_fence_v1 AS f" +
		" ON f.session_key=r.session_key AND f.binding_key=r.binding_key" +
		" WHERE r.session_key=? AND f.fence_state=? AND f.operation_key=? LIMIT 2"
	for _, tc := range []struct {
		rows [][]driver.Value
		want error
	}{
		{[][]driver.Value{full}, nil},
		{nil, ErrCleanupStale},
		{[][]driver.Value{full, full}, ErrSchemaMismatch},
		{[][]driver.Value{append(reservationRowMock(peer), epoch, int64(3), "committed", "")}, ErrCleanupStale},
		{[][]driver.Value{append(reservationRowMock(p), epoch, int64(2), "committed", "")}, ErrCleanupStale},
		{[][]driver.Value{append(reservationRowMock(p), epoch, int64(3), "committed", epoch)}, ErrCleanupStale},
		{[][]driver.Value{append(reservationRowMock(p), epoch, int64(3), "writing", "")}, ErrCleanupStale},
		{[][]driver.Value{append(reservationRowMock(p), "bad", int64(3), "committed", "")}, ErrRegistration},
	} {
		db := mockDB(t, step{query: exact, args: []driver.Value{p.SessionKey, "committed", ""}, width: 14, rows: tc.rows})
		if err := ReadCommittedRegistration(ctx, db, p); !errors.Is(err, tc.want) {
			t.Fatalf("wrong result from exact committed registration check: %v", err)
		}
	}
	p.BindingKey = "raw"
	if err := ReadCommittedRegistration(ctx, mockDB(t), p); !errors.Is(err, ErrRegistration) {
		t.Fatal("invalid expected authority reached SQL")
	}
}
