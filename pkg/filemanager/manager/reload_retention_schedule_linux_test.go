//go:build linux && go1.24

package manager

import (
	"context"
	"errors"
	"reflect"
	"testing"
	"time"

	"github.com/wzf2000/pagenest-drive/internal/reloadretention"
)

type reloadScheduleTestRow struct {
	pos   reloadScheduleCursor
	owner int64
	run   func(context.Context) error
	err   error
}

func reloadScheduleTestLimits() ReloadRetentionTickLimits {
	return ReloadRetentionTickLimits{MaxItems: 12, MaxScans: 32, MaxPerOwner: 12,
		TimeLimit: time.Second, ItemTimeout: 250 * time.Millisecond, Grace: time.Minute}
}

func fakeReloadSchedule(data [4][]reloadScheduleTestRow) *ReloadRetentionSchedule {
	s := &ReloadRetentionSchedule{active: func(ctx context.Context) error { return ctx.Err() },
		closeWorker: func() error { return nil }}
	for index, slots := range data {
		s.scans[index] = func(ctx context.Context, _ int64, after reloadScheduleCursor) (reloadScheduleSlot, error) {
			if err := ctx.Err(); err != nil {
				return reloadScheduleSlot{}, err
			}
			for _, row := range slots {
				if after.before(row.pos) {
					return reloadScheduleSlot{next: row.pos, owner: row.owner, run: row.run}, row.err
				}
			}
			return reloadScheduleSlot{end: true}, nil
		}
	}
	return s
}

func TestReloadRetentionScheduleRotatesBudgetsAndWrapsWithoutSpin(t *testing.T) {
	ctx := context.Background()
	var visited []int
	var inputs [4][]reloadScheduleTestRow
	for lane := range inputs {
		inputs[lane] = []reloadScheduleTestRow{{pos: reloadScheduleCursor{1, "a"}, owner: int64(lane + 1),
			run: func(context.Context) error { visited = append(visited, lane); return nil }}}
	}
	s := fakeReloadSchedule(inputs)
	budget := reloadScheduleTestLimits()
	budget.MaxItems, budget.MaxPerOwner = 2, 2
	for turn := 0; turn < 2; turn++ {
		report, err := s.Tick(ctx, budget)
		if err != nil || report.Stop != "item-budget" || report.Attempts != 2 || report.Scans != 2 {
			t.Fatalf("tick %d did not honor item/round-robin limits: %#v %v", turn, report, err)
		}
	}
	if !reflect.DeepEqual(visited, []int{0, 1, 2, 3}) {
		t.Fatalf("lanes were not resumed in order: %v", visited)
	}
	report, err := s.Tick(ctx, budget)
	if err != nil || report.Stop != "sweep-paused" || report.Attempts != 0 || report.Scans != 4 {
		t.Fatalf("EOF rescan or same-tick busy-spin: %#v %v", report, err)
	}
	for _, lane := range report.Lanes {
		if lane.Empty != 1 {
			t.Fatalf("expected one EOF per lane: %#v", lane)
		}
	}
	report, err = s.Tick(ctx, budget)
	if err != nil || report.Attempts != 2 || visited[4] != 1 {
		t.Fatalf("next sweep did not wrap/rotate starting lane: %#v %v visited=%v", report, err, visited)
	}
}

func TestReloadRetentionScheduleSkipsOnlyWitnessedMalformedSlots(t *testing.T) {
	ctx := context.Background()
	unsafe := errors.New("unknown private source at secret path")
	complete := func(context.Context) error { return nil }
	stale := func(context.Context) error { return reloadretention.ErrCleanupStale }
	mustNotRun := func(context.Context) error { t.Fatal("unproved slot dispatched"); return nil }
	s := fakeReloadSchedule([4][]reloadScheduleTestRow{
		{{pos: reloadScheduleCursor{1, "A"}, err: reloadretention.ErrMalformedSlot},
			{pos: reloadScheduleCursor{1, "B"}, err: reloadretention.ErrIneligibleSlot},
			{pos: reloadScheduleCursor{1, "b"}, owner: 1, run: complete},
			{pos: reloadScheduleCursor{2, "c"}, owner: 2, run: stale}},
		{{pos: reloadScheduleCursor{1, "a"}, owner: 3, run: mustNotRun, err: unsafe}},
		{{pos: reloadScheduleCursor{3, ""}}},
		{{pos: reloadScheduleCursor{3, "d"}, owner: 4, run: complete}},
	})
	report, err := s.Tick(ctx, reloadScheduleTestLimits())
	if err != nil || report.Attempts != 3 || report.Lanes[0].Invalid != 1 || report.Lanes[0].Ineligible != 1 ||
		report.Lanes[0].Completed != 1 || report.Lanes[0].Stale != 1 ||
		report.Lanes[1].Blocked != 1 || report.Lanes[1].Scans != 1 ||
		report.Lanes[2].Ineligible != 1 || report.Lanes[3].Completed != 1 {
		t.Fatalf("wrong malformed/stale/isolation summary: %#v %v", report, err)
	}
	if s.cursor[1] != (reloadScheduleCursor{}) {
		t.Fatal("unknown SQL position advanced the raw keyset")
	}
}

func TestReloadRetentionScheduleOwnerCapRotatesFailingFirstAttempt(t *testing.T) {
	ctx := context.Background()
	visited := []int{}
	var inputs [4][]reloadScheduleTestRow
	for lane := range inputs {
		inputs[lane] = []reloadScheduleTestRow{{pos: reloadScheduleCursor{1, "a"}, owner: 71,
			run: func(context.Context) error { visited = append(visited, lane); return errors.New("deferred") }}}
	}
	s := fakeReloadSchedule(inputs)
	limits := reloadScheduleTestLimits()
	limits.MaxPerOwner = 1
	for i := 0; i < 4; i++ {
		report, err := s.Tick(ctx, limits)
		skips := 0
		for _, lane := range report.Lanes {
			skips += lane.OwnerSkipped
		}
		if err != nil || report.Attempts != 1 || skips != 3 || report.Scans != 8 {
			t.Fatalf("owner cap or full sweep wrong: %#v %v", report, err)
		}
	}
	if !reflect.DeepEqual(visited, []int{0, 1, 2, 3}) {
		t.Fatalf("failed head monopolized owner budget: %v", visited)
	}
}

func TestReloadRetentionScheduleScanLimitAndRolledBackClock(t *testing.T) {
	ctx := context.Background()
	var order []int
	s := fakeReloadSchedule([4][]reloadScheduleTestRow{})
	for lane := range s.scans {
		s.scans[lane] = func(_ context.Context, cutoff int64, after reloadScheduleCursor) (reloadScheduleSlot, error) {
			order = append(order, lane)
			if lane == 0 && (after != (reloadScheduleCursor{}) || cutoff > time.Now().Unix()) {
				t.Fatalf("stale due cutoff/cursor reused: %v %d", after, cutoff)
			}
			return reloadScheduleSlot{end: true}, nil
		}
	}
	s.cursor[0] = reloadScheduleCursor{time.Now().Add(time.Hour).Unix(), "future"}
	budget := reloadScheduleTestLimits()
	budget.MaxScans = 1
	for i := 0; i < 4; i++ {
		report, err := s.Tick(ctx, budget)
		if err != nil || report.Scans != 1 || report.Stop != "scan-budget" {
			t.Fatalf("scan budget not exact: %#v %v", report, err)
		}
	}
	if !reflect.DeepEqual(order, []int{0, 1, 2, 3}) {
		t.Fatalf("scan budget starved lanes: %v", order)
	}
}

func TestReloadRetentionScheduleCancellationNoOverlapAndClose(t *testing.T) {
	s := fakeReloadSchedule([4][]reloadScheduleTestRow{})
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	enter := make(chan struct{})
	s.scans[0] = func(ctx context.Context, _ int64, _ reloadScheduleCursor) (reloadScheduleSlot, error) {
		close(enter)
		<-ctx.Done()
		return reloadScheduleSlot{}, ctx.Err()
	}
	budget := reloadScheduleTestLimits()
	budget.ItemTimeout = budget.TimeLimit
	done := make(chan error, 1)
	go func() {
		_, err := s.Tick(ctx, budget)
		done <- err
	}()
	<-enter
	if report, err := s.Tick(context.Background(), budget); !errors.Is(err, ErrReloadRetentionTickBusy) || report.Scans != 0 {
		t.Fatalf("concurrent tick was admitted: %#v %v", report, err)
	}
	if err := s.Close(); !errors.Is(err, ErrReloadRetentionTickBusy) {
		t.Fatalf("closed worker under in-progress callback: %v", err)
	}
	cancel()
	if err := <-done; !errors.Is(err, context.Canceled) {
		t.Fatalf("caller cancellation was not returned: %v", err)
	}
	closes := 0
	s.closeWorker = func() error { closes++; return nil }
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	if err := s.Close(); err != nil || closes != 1 {
		t.Fatalf("double close, closes=%d err=%v", closes, err)
	}
	if report, err := s.Tick(context.Background(), budget); !errors.Is(err, ErrReloadRetentionSchedule) || report.Scans != 0 {
		t.Fatalf("closed scheduler scanned again: %#v %v", report, err)
	}
}

func TestReloadRetentionScheduleItemTimeoutDoesNotBusyRetry(t *testing.T) {
	ctx := context.Background()
	var runs int
	s := fakeReloadSchedule([4][]reloadScheduleTestRow{{
		{pos: reloadScheduleCursor{1, "a"}, owner: 1, run: func(item context.Context) error {
			runs++
			<-item.Done()
			return item.Err()
		}},
	}, {
		{pos: reloadScheduleCursor{2, "a"}, owner: 2, run: func(context.Context) error { runs++; return nil }},
	}})
	budget := reloadScheduleTestLimits()
	budget.ItemTimeout = 15 * time.Millisecond
	got, err := s.Tick(ctx, budget)
	if err != nil || got.Lanes[0].Failed != 1 || got.Lanes[1].Completed != 1 || runs != 2 {
		t.Fatalf("per-item timeout blocked next owner/lane or retried: %#v %v runs=%d", got, err, runs)
	}
}
