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

func reservationRowMock(r Registration) []driver.Value {
	return []driver.Value{r.SessionKey, r.BindingKey, r.LocatorKey, r.OwnerID, r.FileID, r.EntityID,
		r.PolicyID, r.ExpiresUnix, r.TotalBytes, r.ChunkBytes}
}

func TestReservationLookupUsesIndependentUniqueKeys(t *testing.T) {
	ctx := context.Background()
	r := sample()
	locMiss := strings.Repeat("e", 64)
	const selectFields = "SELECT session_key,binding_key,locator_key,owner_id,file_id,entity_id,policy_id,expires_unix,total_bytes,chunk_bytes"
	const byEntity = selectFields + " FROM upload_reload_retention_v1 WHERE entity_id=? LIMIT 2"
	const byLocator = selectFields + " FROM upload_reload_retention_v1 WHERE locator_key=? LIMIT 2"
	rdb := mockDB(t,
		step{query: byEntity, args: []driver.Value{r.EntityID}, width: 10, rows: [][]driver.Value{reservationRowMock(r)}},
		step{query: byLocator, args: []driver.Value{r.LocatorKey}, width: 10, rows: [][]driver.Value{reservationRowMock(r)}},
		step{query: byEntity, args: []driver.Value{r.EntityID + 1}, width: 10},
		step{query: byLocator, args: []driver.Value{locMiss}, width: 10},
	)
	if got, err := LookupRegistrationByEntity(ctx, rdb, r.EntityID); err != nil || got != r {
		t.Fatalf("entity lookup failed: %v", err)
	}
	if got, err := LookupRegistrationByLocator(ctx, rdb, r.LocatorKey); err != nil || got != r {
		t.Fatalf("locator lookup failed: %v", err)
	}
	if got, err := LookupRegistrationByEntity(ctx, rdb, r.EntityID+1); !errors.Is(err, sql.ErrNoRows) || got != (Registration{}) {
		t.Fatalf("entity absence not proved: %v", err)
	}
	if got, err := LookupRegistrationByLocator(ctx, rdb, locMiss); !errors.Is(err, sql.ErrNoRows) || got != (Registration{}) {
		t.Fatalf("locator absence not proved: %v", err)
	}
}

func TestReservationLookupRejectsCorruptDuplicateWrongKeyAndUnavailability(t *testing.T) {
	ctx := context.Background()
	r := sample()
	malformed := r
	malformed.ChunkBytes = 0
	wrongEntity := r
	wrongEntity.EntityID++
	closed := errors.New("scripted closed SQL")
	for _, tc := range []struct {
		which []Registration
		err   error
		want  error
	}{
		{[]Registration{malformed}, nil, ErrRegistration},
		{[]Registration{wrongEntity}, nil, ErrRegistration},
		{[]Registration{r, r}, nil, ErrSchemaMismatch},
		{nil, closed, closed},
		{nil, sql.ErrNoRows, ErrReservationLookup},
	} {
		rows := make([][]driver.Value, 0, len(tc.which))
		for _, v := range tc.which {
			rows = append(rows, reservationRowMock(v))
		}
		rdb := mockDB(t, step{query: reservationEntity, args: []driver.Value{r.EntityID}, width: 10, rows: rows, err: tc.err})
		got, err := LookupRegistrationByEntity(ctx, rdb, r.EntityID)
		if !errors.Is(err, tc.want) || got != (Registration{}) || errors.Is(err, sql.ErrNoRows) {
			t.Fatalf("bad entity data or unreadable index became allowed absence: %v", err)
		}
	}
	wrongLocator := r
	wrongLocator.LocatorKey = strings.Repeat("e", 64)
	rdb := mockDB(t, step{query: reservationLocator, args: []driver.Value{r.LocatorKey}, width: 10,
		rows: [][]driver.Value{reservationRowMock(wrongLocator)}})
	if got, err := LookupRegistrationByLocator(ctx, rdb, r.LocatorKey); !errors.Is(err, ErrRegistration) || got != (Registration{}) {
		t.Fatalf("inexact locator row should fail: %v", err)
	}
	noSQL := mockDB(t)
	if _, err := LookupRegistrationByLocator(ctx, noSQL, "../../not-a-locator"); !errors.Is(err, ErrReservationLookup) {
		t.Fatal("raw source string was not rejected")
	}
	if _, err := LookupRegistrationByEntity(ctx, noSQL, 0); !errors.Is(err, ErrReservationLookup) {
		t.Fatal("invalid entity was not rejected")
	}
}

func TestReservationBatchReturnsOnlyExactRequestedRowsWithoutJournalState(t *testing.T) {
	ctx := context.Background()
	a := sample()
	b := a
	b.SessionKey, b.LocatorKey = strings.Repeat("d", 64), strings.Repeat("e", 64)
	b.EntityID += 2
	ids := []int64{a.EntityID, a.EntityID + 1, b.EntityID}
	const batch = "SELECT " + registrationFields + " FROM upload_reload_retention_v1 WHERE entity_id IN (?,?,?) LIMIT ?"
	db := mockDB(t, step{query: batch, args: []driver.Value{ids[0], ids[1], ids[2], int64(4)}, width: 10,
		rows: [][]driver.Value{reservationRowMock(b), reservationRowMock(a)}})
	want := map[int64]Registration{a.EntityID: a, b.EntityID: b}
	got, err := FindReservedEntities(ctx, db, ids)
	if err != nil || !reflect.DeepEqual(got, want) {
		t.Fatalf("reservation batch not exact: %v", err)
	}
	if got, err := FindReservedEntities(ctx, db, nil); err != nil || len(got) != 0 {
		t.Fatalf("empty batch should issue no SQL: %v", err)
	}
	for _, bad := range [][]int64{{a.EntityID, a.EntityID}, {a.EntityID, 0}, make([]int64, MaxReservationBatch+1)} {
		if got, err := FindReservedEntities(ctx, db, bad); !errors.Is(err, ErrReservationLookup) || got != nil {
			t.Fatalf("invalid batch accepted: %v", err)
		}
	}
}

func TestReservationBatchNeverReturnsPartialAuthority(t *testing.T) {
	a := sample()
	b := a
	b.SessionKey, b.LocatorKey = strings.Repeat("d", 64), strings.Repeat("e", 64)
	b.EntityID += 1
	foreign := b
	foreign.EntityID += 1
	alias := b
	alias.LocatorKey = a.LocatorKey
	duplicateSession := b
	duplicateSession.SessionKey = a.SessionKey
	noACL := b
	noACL.OwnerID = 0
	for _, bad := range []Registration{foreign, alias, duplicateSession, noACL, a} {
		db := mockDB(t, step{query: reservationBatch + "?,?) LIMIT ?", args: []driver.Value{a.EntityID, b.EntityID, int64(3)},
			width: 10, rows: [][]driver.Value{reservationRowMock(a), reservationRowMock(bad)}})
		got, err := FindReservedEntities(context.Background(), db, []int64{a.EntityID, b.EntityID})
		if !errors.Is(err, ErrRegistration) || got != nil {
			t.Fatalf("foreign, corrupt or aliased row produced partial authority: %v", err)
		}
	}
}

func TestReadPendingCleanupExactRequiresCommittedFullDisposition(t *testing.T) {
	p := cleanupSample(t)
	ctx := context.Background()
	const bySession = " AND o.session_key=? LIMIT 2"
	exact := pendingRowMock(p)
	bad := pendingRowMock(p)
	bad[13] = int64(2)
	otherDigest := p
	otherDigest.Physical.IdentityKey = strings.Repeat("e", 64)
	otherLocator := p
	otherLocator.LocatorKey = strings.Repeat("f", 64)
	done := pendingRowMock(p)
	done[16] = p.RetiredUnix + 1
	for _, tc := range []struct {
		name string
		rows [][]driver.Value
		want error
	}{
		{"exact", [][]driver.Value{exact}, nil},
		{"no matching committed row", nil, ErrCleanupStale},
		{"different physical identity", [][]driver.Value{pendingRowMock(otherDigest)}, ErrCleanupStale},
		{"different reserved locator", [][]driver.Value{pendingRowMock(otherLocator)}, ErrCleanupStale},
		{"acknowledged", [][]driver.Value{done}, ErrCleanupStale},
		{"invalid physical marker", [][]driver.Value{bad}, ErrCleanupProof},
		{"duplicate authority rows", [][]driver.Value{exact, exact}, ErrSchemaMismatch},
	} {
		t.Run(tc.name, func(t *testing.T) {
			db := mockDB(t, step{query: pendingBase + bySession, args: []driver.Value{"canceled", "", p.SessionKey},
				width: 19, rows: tc.rows})
			got, err := ReadPendingCleanupExact(ctx, db, p)
			if !errors.Is(err, tc.want) || tc.want == nil && got != p || tc.want != nil && got != (PendingCleanup{}) {
				t.Fatalf("reread did not preserve fresh exact authority: %v", err)
			}
		})
	}
	invalid := p
	invalid.EpochKey = "raw"
	if _, err := ReadPendingCleanupExact(ctx, mockDB(t), invalid); !errors.Is(err, ErrCleanupProof) {
		t.Fatal("invalid candidate was not rejected before SQL")
	}
}
