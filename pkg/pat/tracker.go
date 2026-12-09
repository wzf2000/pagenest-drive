package pat

import (
	"context"
	"sync"
	"time"
)

const (
	defaultTrackerBuffer = 512
	defaultWriteTimeout  = 5 * time.Second
)

// LastUsedUpdater persists throttled token last_used_at / last_used_ip updates.
type LastUsedUpdater interface {
	TouchLastUsed(ctx context.Context, id int, usedAt time.Time, ip string) error
}

type usageEvent struct {
	tokenID int
	usedAt  time.Time
	ip      string
	flushCh chan struct{}
}

// UsageTracker asynchronously persists PAT last_used_at / last_used_ip with per-token throttling.
type UsageTracker struct {
	updater  LastUsedUpdater
	interval time.Duration
	ch       chan usageEvent
	done     chan struct{}

	mu       sync.Mutex
	closed   bool
	lastSent map[int]time.Time
}

// NewUsageTracker starts an asynchronous throttled usage tracker.
func NewUsageTracker(updater LastUsedUpdater, interval time.Duration) *UsageTracker {
	if interval <= 0 {
		interval = LastUsedThrottle
	}
	t := &UsageTracker{
		updater:  updater,
		interval: interval,
		ch:       make(chan usageEvent, defaultTrackerBuffer),
		done:     make(chan struct{}),
		lastSent: make(map[int]time.Time),
	}
	go t.run()
	return t
}

// Touch schedules a last-used update if the token has not been updated within the throttle interval.
func (t *UsageTracker) Touch(tokenID int, existingLastUsed *time.Time, ip string, now time.Time) bool {
	if t == nil || t.updater == nil || tokenID <= 0 {
		return false
	}
	if now.IsZero() {
		now = time.Now().UTC()
	}

	t.mu.Lock()
	if t.closed {
		t.mu.Unlock()
		return false
	}
	last, ok := t.lastSent[tokenID]
	if !ok && existingLastUsed != nil {
		last = *existingLastUsed
		ok = true
	}
	if ok && now.Sub(last) < t.interval {
		t.mu.Unlock()
		return false
	}
	t.lastSent[tokenID] = now
	select {
	case t.ch <- usageEvent{tokenID: tokenID, usedAt: now, ip: ip}:
		t.mu.Unlock()
		return true
	default:
		t.mu.Unlock()
		return false
	}
}

// Flush waits until all previously queued usage updates are processed.
func (t *UsageTracker) Flush(ctx context.Context) error {
	if t == nil {
		return nil
	}
	if ctx == nil {
		ctx = context.Background()
	}
	ack := make(chan struct{})
	t.mu.Lock()
	if t.closed {
		t.mu.Unlock()
		select {
		case <-t.done:
			return nil
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	select {
	case t.ch <- usageEvent{flushCh: ack}:
		t.mu.Unlock()
	case <-ctx.Done():
		t.mu.Unlock()
		return ctx.Err()
	}

	select {
	case <-ack:
		return nil
	case <-t.done:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

// Shutdown drains queued usage updates and stops the background goroutine.
func (t *UsageTracker) Shutdown(ctx context.Context) {
	if t == nil {
		return
	}
	t.mu.Lock()
	if !t.closed {
		t.closed = true
		close(t.ch)
	}
	t.mu.Unlock()

	if ctx == nil {
		<-t.done
		return
	}
	select {
	case <-t.done:
	case <-ctx.Done():
	}
}

func (t *UsageTracker) run() {
	defer close(t.done)
	for ev := range t.ch {
		if ev.flushCh != nil {
			close(ev.flushCh)
			continue
		}
		if t.updater == nil {
			continue
		}
		ctx, cancel := context.WithTimeout(context.Background(), defaultWriteTimeout)
		_ = t.updater.TouchLastUsed(ctx, ev.tokenID, ev.usedAt, ev.ip)
		cancel()
	}
}
