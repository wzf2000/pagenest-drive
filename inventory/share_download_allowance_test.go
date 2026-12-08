package inventory

import (
	"context"
	"errors"
	"testing"
	"time"
)

func TestEXTShareDownloadAllowanceRecordsAtMostTheLimit(t *testing.T) {
	const allowed = 2
	const requests = 6
	ctx := context.Background()
	f := newEXTAccessFixture(t)
	created := f.create(t, nil)
	observed, err := f.client.Share.UpdateOneID(created.ID).SetRemainDownloads(allowed).Save(ctx)
	if err != nil {
		t.Fatal(err)
	}
	start, results := make(chan struct{}), make(chan error, requests)
	for range requests {
		go func() {
			<-start
			results <- f.shares.Downloaded(ctx, observed)
		}()
	}
	close(start)
	accepted, expired := 0, 0
	for range requests {
		switch err := <-results; {
		case err == nil:
			accepted++
		case errors.Is(err, ErrShareLinkExpired):
			expired++
		default:
			t.Errorf("unexpected download result: %v", err)
		}
	}
	if accepted != allowed || expired != requests-allowed {
		t.Fatalf("accepted %d, exhausted %d", accepted, expired)
	}
	current := f.reload(t, created.ID)
	if current.Downloads != allowed || current.RemainDownloads == nil || *current.RemainDownloads != 0 {
		t.Fatal("stored allowance did not match recorded downloads")
	}
}

func TestEXTShareDownloadAllowanceKeepsUnlimitedDownloads(t *testing.T) {
	ctx := context.Background()
	f := newEXTAccessFixture(t)
	created := f.create(t, nil)
	for range 2 {
		if err := f.shares.Downloaded(ctx, created); err != nil {
			t.Fatal(err)
		}
	}
	current := f.reload(t, created.ID)
	if current.Downloads != 2 || current.RemainDownloads != nil {
		t.Fatal("unlimited share acquired a finite allowance")
	}
}

func TestEXTShareDownloadAllowanceHonorsStoredChanges(t *testing.T) {
	ctx := context.Background()
	f := newEXTAccessFixture(t)
	previouslyUnlimited := f.create(t, nil)
	limited, err := f.client.Share.UpdateOneID(previouslyUnlimited.ID).SetRemainDownloads(1).Save(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if err := f.shares.Downloaded(ctx, previouslyUnlimited); !errors.Is(err, ErrShareLinkExpired) {
		t.Fatalf("stale allowance mode returned %v", err)
	}
	if err := f.shares.Downloaded(ctx, limited); err != nil {
		t.Fatal(err)
	}
	unlimited, err := f.client.Share.UpdateOneID(limited.ID).ClearRemainDownloads().Save(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if err := f.shares.Downloaded(ctx, limited); !errors.Is(err, ErrShareLinkExpired) {
		t.Fatalf("stale limited observation returned %v", err)
	}
	if err := f.client.Share.UpdateOneID(limited.ID).SetExpires(time.Now().Add(-time.Minute)).Exec(ctx); err != nil {
		t.Fatal(err)
	}
	if err := f.shares.Downloaded(ctx, unlimited); !errors.Is(err, ErrShareLinkExpired) {
		t.Fatalf("expired share returned %v", err)
	}
	current := f.reload(t, limited.ID)
	if current.Downloads != 1 || current.RemainDownloads != nil {
		t.Fatal("unavailable share changed its stored counts")
	}
}

func TestEXTShareDownloadAllowanceRejectsRemovedRow(t *testing.T) {
	ctx := context.Background()
	f := newEXTAccessFixture(t)
	created := f.create(t, nil)
	if err := f.shares.Delete(ctx, created.ID); err != nil {
		t.Fatal(err)
	}
	if err := f.shares.Downloaded(ctx, created); !errors.Is(err, ErrShareLinkExpired) {
		t.Fatalf("removed share returned %v", err)
	}
}
