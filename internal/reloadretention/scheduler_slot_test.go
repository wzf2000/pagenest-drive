package reloadretention

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"errors"
	"strconv"
	"strings"
	"testing"
)

func witnessedSlot(proof driver.Value, payload []driver.Value) []driver.Value {
	return append([]driver.Value{proof}, payload...)
}

func slotDueStep(after slotPosition, cutoff int64, rows ...[]driver.Value) step {
	q, args := dueSlotQuery(after, cutoff)
	return step{query: dueSlotLayout.query(q), args: committedDriverArgs(args), width: 15, rows: rows}
}

func slotPendingStep(after slotPosition, rows ...[]driver.Value) step {
	q, args := outboxSlotQuery(canceledSeek, outboxFields, after)
	return step{query: canceledSlotLayout.query(q), args: committedDriverArgs(args), width: 23, rows: rows}
}

func slotCommittedStep(after slotPosition, rows ...[]driver.Value) step {
	q, args := outboxSlotQuery(committedSeek, committedOrphanFields, after)
	return step{query: committedSlotLayout.query(q), args: committedDriverArgs(args), width: 22, rows: rows}
}

func slotPendingRow(p PendingCleanup) []driver.Value {
	return append(committedDriverArgs(cleanupArgs(p)), nil, p.SessionKey, p.EpochKey, p.NextIndex, "canceled", "")
}

func slotCommittedRow(p CommittedOrphan) []driver.Value {
	return append(committedDriverArgs(committedRecordArgs(p)), nil, p.SessionKey, p.EpochKey, p.NextIndex, "committed", "")
}

func TestSchedulerDueSlotSkipsMalformedRowAtProvedPosition(t *testing.T) {
	ctx := context.Background()
	r := sample()
	bad := r
	bad.SessionKey = strings.Repeat("A", 64)
	c := Cursor{bad.ExpiresUnix, bad.SessionKey}
	first := dueRow(bad, 2)
	first[4] = "non-numeric privately stored value"
	next := dueRow(r, 2)
	db := mockDB(t,
		slotDueStep(slotPosition{}, r.ExpiresUnix, witnessedSlot(int64(1), first)),
		slotDueStep(slotPosition{c.ExpiresUnix, c.SessionKey}, r.ExpiresUnix, witnessedSlot(int64(1), next)),
		slotDueStep(slotPosition{r.ExpiresUnix, r.SessionKey}, r.ExpiresUnix),
	)
	item, after, end, err := ScanDueReadySlot(ctx, db, r.ExpiresUnix, Cursor{})
	if err != ErrMalformedSlot || item != (Ready{}) || end || after != c {
		t.Fatalf("malformed due row leaked or lost its validated cursor (%v)", err)
	}
	item, after, end, err = ScanDueReadySlot(ctx, db, r.ExpiresUnix, after)
	if err != nil || item.Registration != r || item.NextIndex != 2 || end || after != item.Cursor() {
		t.Fatalf("due traversal did not advance by the exact indexed position (%v)", err)
	}
	item, after, end, err = ScanDueReadySlot(ctx, db, r.ExpiresUnix, after)
	if err != nil || item != (Ready{}) || !end || after != (Cursor{}) {
		t.Fatalf("empty slot did not mark clean exhaustion (%v)", err)
	}
}

func TestSchedulerSlotUnprovedPositionAndDatabaseFailureNeverAdvance(t *testing.T) {
	ctx := context.Background()
	p := cleanupSample(t)
	key := []byte(p.SessionKey)
	noPosition := slotPendingRow(p)
	noPosition[0] = key
	secretKey := slotPendingRow(p)
	secretKey[0] = "unrelated stored data"
	badTimestamp := slotPendingRow(p)
	badTimestamp[12] = float64(p.RetiredUnix)
	valid := witnessedSlot(int64(1), slotPendingRow(p))
	unknown := errors.New("read interrupted")
	for _, tc := range []struct {
		rows  [][]driver.Value
		dbErr error
		want  error
	}{
		{[][]driver.Value{witnessedSlot(int64(0), noPosition)}, nil, ErrSlotPosition},
		{[][]driver.Value{witnessedSlot(int64(1), secretKey)}, nil, ErrSlotPosition},
		{[][]driver.Value{witnessedSlot(int64(1), badTimestamp)}, nil, ErrSlotPosition},
		{[][]driver.Value{valid, valid}, nil, ErrSlotPosition},
		{nil, unknown, unknown},
	} {
		s := slotPendingStep(slotPosition{}, tc.rows...)
		s.err = tc.dbErr
		db := mockDB(t, s)
		item, after, end, err := ScanPendingCleanupSlot(ctx, db, CleanupCursor{})
		if !errors.Is(err, tc.want) || item != (PendingCleanup{}) || after != (CleanupCursor{}) || end {
			t.Fatalf("unproved position gained cursor or work (%v)", err)
		}
	}
	db := mockDB(t, slotPendingStep(slotPosition{p.RetiredUnix, p.SessionKey}, valid))
	if _, after, _, err := ScanPendingCleanupSlot(ctx, db, p.Cursor()); !errors.Is(err, ErrSlotPosition) || after != (CleanupCursor{}) {
		t.Fatalf("non-advancing database result was accepted (%v)", err)
	}
}

func TestSchedulerPendingAndCommittedSlotsRequireValidFullPayload(t *testing.T) {
	ctx := context.Background()
	p := cleanupSample(t)
	pRow := slotPendingRow(p)
	pRow[0] = []byte(p.SessionKey)
	pRow[12] = []byte(strconv.FormatInt(p.RetiredUnix, 10))
	badP := slotPendingRow(p)
	badP[13] = int64(2)
	o := committedSample(t)
	oRow := slotCommittedRow(o)
	badO := append([]driver.Value(nil), oRow...)
	badO[14] = o.ChunkBytes
	db := mockDB(t,
		slotPendingStep(slotPosition{}, witnessedSlot([]byte("1"), pRow)),
		slotPendingStep(slotPosition{}, witnessedSlot(int64(1), badP)),
		slotCommittedStep(slotPosition{}, witnessedSlot(int64(1), oRow)),
		slotCommittedStep(slotPosition{}, witnessedSlot(int64(1), badO)),
	)
	gotP, afterP, end, err := ScanPendingCleanupSlot(ctx, db, CleanupCursor{})
	if err != nil || gotP != p || afterP != p.Cursor() || end {
		t.Fatalf("portable canceled outbox position lost its valid payload (%v)", err)
	}
	gotP, afterP, end, err = ScanPendingCleanupSlot(ctx, db, CleanupCursor{})
	if err != ErrMalformedSlot || gotP != (PendingCleanup{}) || afterP != p.Cursor() || end {
		t.Fatalf("malformed physical observation escaped (%v)", err)
	}
	gotO, afterO, end, err := ScanCommittedOrphanSlot(ctx, db, CommittedOrphanCursor{})
	if err != nil || gotO != o || afterO != o.Cursor() || end {
		t.Fatalf("committed slot lost its valid full payload (%v)", err)
	}
	gotO, afterO, end, err = ScanCommittedOrphanSlot(ctx, db, CommittedOrphanCursor{})
	if err != ErrMalformedSlot || gotO != (CommittedOrphan{}) || afterO != o.Cursor() || end {
		t.Fatalf("untrustworthy committed size escaped (%v)", err)
	}
	if _, _, _, err := ScanCommittedOrphanSlot(ctx, new(sql.Tx), CommittedOrphanCursor{}); !errors.Is(err, ErrCapability) {
		t.Fatal("accepted a transaction as an independent scheduler reader")
	}
}

func TestSchedulerSlotsBoundKeySelectionBeforeAnyAuthorityJoin(t *testing.T) {
	r := sample()
	resume := slotPosition{r.ExpiresUnix, r.SessionKey}
	cutoff := r.ExpiresUnix + 20
	q, args := dueSlotQuery(resume, cutoff)
	if strings.Count(q, "LIMIT 1") != 3 || strings.Contains(q, " OR ") || strings.Contains(q, "f.fence_state=?") ||
		!strings.Contains(q, "WHERE expires_unix<=? AND expires_unix=? AND session_key>? ORDER BY expires_unix,session_key LIMIT 1") ||
		!strings.Contains(q, "WHERE expires_unix<=? AND expires_unix>? ORDER BY expires_unix,session_key LIMIT 1") ||
		!strings.Contains(q, "ORDER BY expires_unix,session_key LIMIT 1) AS k INNER JOIN") ||
		!strings.Contains(q, " LEFT JOIN "+fenceTable) ||
		len(args) != 5 || args[0] != cutoff || args[1] != resume.stamp || args[2] != resume.key ||
		args[3] != cutoff || args[4] != resume.stamp {
		t.Fatal("resume seek can visit the prior prefix or filter authority before limiting")
	}
	for _, tc := range []struct {
		seek   slotSeek
		fields string
	}{{canceledSeek, outboxFields}, {committedSeek, committedOrphanFields}} {
		q, args = outboxSlotQuery(tc.seek, tc.fields, resume)
		if strings.Count(q, "WHERE done_unix IS NULL") != 2 || strings.Count(q, "LIMIT 1") != 3 ||
			strings.Count(q, "LEFT JOIN") != 2 || strings.Contains(q, "f.fence_state=?") || len(args) != 3 {
			t.Fatal("outbox seek failed to bound pre-authority work by the pending index")
		}
	}
}

func TestSchedulerSlotsAdvanceAcrossIneligibleAuthority(t *testing.T) {
	ctx := context.Background()
	r := sample()
	full := dueRow(r, 3)
	full[12] = "committed"
	missing := dueRow(r, 2)
	missing[10], missing[11], missing[12], missing[13] = nil, nil, nil, nil
	badOp := dueRow(r, 2)
	badOp[12] = "writing"
	p := cleanupSample(t)
	pRow := slotPendingRow(p)
	pRow[17] = nil // current immutable registration no longer exactly matches.
	o := committedSample(t)
	oRow := slotCommittedRow(o)
	oRow[17], oRow[18], oRow[19], oRow[20] = nil, nil, nil, nil
	db := mockDB(t,
		slotDueStep(slotPosition{}, r.ExpiresUnix, witnessedSlot(int64(1), full)),
		slotDueStep(slotPosition{}, r.ExpiresUnix, witnessedSlot(int64(1), missing)),
		slotDueStep(slotPosition{}, r.ExpiresUnix, witnessedSlot(int64(1), badOp)),
		slotPendingStep(slotPosition{}, witnessedSlot(int64(1), pRow)),
		slotCommittedStep(slotPosition{}, witnessedSlot(int64(1), oRow)),
	)
	for _, want := range []error{ErrIneligibleSlot, ErrIneligibleSlot, ErrMalformedSlot} {
		item, next, end, err := ScanDueReadySlot(ctx, db, r.ExpiresUnix, Cursor{})
		if err != want || item != (Ready{}) || next != (Cursor{r.ExpiresUnix, r.SessionKey}) || end {
			t.Fatalf("failed to classify terminal, missing, or malformed due row (%v)", err)
		}
	}
	if item, next, end, err := ScanPendingCleanupSlot(ctx, db, CleanupCursor{}); err != ErrIneligibleSlot ||
		item != (PendingCleanup{}) || next != p.Cursor() || end {
		t.Fatalf("outbox without matching registration did not skip (%v)", err)
	}
	if item, next, end, err := ScanCommittedOrphanSlot(ctx, db, CommittedOrphanCursor{}); err != ErrIneligibleSlot ||
		item != (CommittedOrphan{}) || next != o.Cursor() || end {
		t.Fatalf("outbox without matching fence did not skip (%v)", err)
	}
}
