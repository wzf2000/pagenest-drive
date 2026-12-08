//go:build ext_upload_fence_sqlite

package uploadfence

import (
	"bytes"
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/cloudreve/Cloudreve/v4/internal/reloadfingerprint"
	_ "github.com/cloudreve/Cloudreve/v4/internal/sqlitecompat"
)

// Each test uses an actual file and two independent SQLite connections; an
// in-memory database, or two calls on a single pool, would not test the CAS.
func fenceSQLiteOpen(t *testing.T, ctx context.Context, path string) *sql.DB {
	t.Helper()
	uri := url.URL{Scheme: "file", Path: path}
	uri.RawQuery = url.Values{"_pragma": {"busy_timeout(5000)", "synchronous(FULL)"}}.Encode()
	db, err := sql.Open("ext_sqlite", uri.String())
	if err != nil {
		t.Fatal(err)
	}
	db.SetMaxOpenConns(1)
	db.SetMaxIdleConns(1)
	t.Cleanup(func() { _ = db.Close() })
	if err := db.PingContext(ctx); err != nil {
		t.Fatal(err)
	}
	return db
}

type fenceSQLiteFixture struct {
	ctx          context.Context
	path         string
	writer, peer *sql.DB
	left, right  *Store
	now          time.Time
	binding      Binding
}

func fenceTestSHA(body []byte) string {
	h := sha256.Sum256(body)
	return hex.EncodeToString(h[:])
}

func newFenceSQLiteFixture(t *testing.T, withSchema bool) *fenceSQLiteFixture {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 35*time.Second)
	t.Cleanup(cancel)
	path := filepath.Join(t.TempDir(), "fence.db")
	writer := fenceSQLiteOpen(t, ctx, path)
	var mode string
	if err := writer.QueryRowContext(ctx, "PRAGMA journal_mode=WAL").Scan(&mode); err != nil || mode != "wal" {
		t.Fatalf("initialize WAL: mode=%q, err=%v", mode, err)
	}
	if withSchema {
		if _, err := writer.ExecContext(ctx, Schema); err != nil {
			t.Fatalf("execute journal schema: %v", err)
		}
	}
	peer := fenceSQLiteOpen(t, ctx, path)
	left, right := New(writer), New(peer)
	now := time.Unix(1_710_000_000, 0)
	left.now = func() time.Time { return now }
	right.now = func() time.Time { return now }
	session, err := NewSessionID()
	if err != nil || !NegotiatedSessionID(session) {
		t.Fatalf("create a negotiated session: %v", err)
	}
	return &fenceSQLiteFixture{ctx: ctx, path: path, writer: writer, peer: peer, left: left, right: right, now: now, binding: Binding{
		SessionID: session, TargetHash: fenceTestSHA([]byte("resolved synthetic target")),
		PolicyHash: fenceTestSHA([]byte("resolved synthetic local policy")),
		OwnerID:    11, FileID: 12, EntityID: 13, PolicyID: 14,
		TotalBytes: 11, ChunkBytes: 4, ExpiresUnix: now.Add(24 * time.Hour).Unix(),
	}}
}

func fenceRegister(t *testing.T, f *fenceSQLiteFixture) string {
	t.Helper()
	epoch, err := f.left.Register(f.ctx, f.binding)
	if err != nil || len(epoch) != 64 {
		t.Fatalf("register negotiated fixture: %v", err)
	}
	return epoch
}

func fenceStartChunk(t *testing.T, f *fenceSQLiteFixture, epoch string, index int64) Claim {
	t.Helper()
	claim, err := f.left.StartChunk(f.ctx, f.binding, epoch, index)
	if err != nil {
		t.Fatalf("initial chunk claim %d: %v", index, err)
	}
	return claim
}

func fenceFinish(t *testing.T, ctx context.Context, store *Store, claim Claim) {
	t.Helper()
	if err := store.Finish(ctx, claim); err != nil {
		t.Fatalf("settle a known operation: %v", err)
	}
}

func fenceApplicationTable(t *testing.T, f *fenceSQLiteFixture) {
	t.Helper()
	if _, err := f.writer.ExecContext(f.ctx, "CREATE TABLE fence_test_application_operations (operation TEXT PRIMARY KEY)"); err != nil {
		t.Fatal(err)
	}
}

func fenceRecordOperation(ctx context.Context, tx *sql.Tx, operation string) error {
	_, err := tx.ExecContext(ctx, "INSERT INTO fence_test_application_operations (operation) VALUES (?)", operation)
	return err
}

func fenceOperationCount(t *testing.T, f *fenceSQLiteFixture, operation string, want int) {
	t.Helper()
	var found int
	err := f.peer.QueryRowContext(f.ctx, "SELECT COUNT(*) FROM fence_test_application_operations WHERE operation = ?", operation).Scan(&found)
	if err != nil || found != want {
		t.Fatalf("application mutation for %s: got %d (err %v), want %d", operation, found, err, want)
	}
}

func fenceRejectTerminal(t *testing.T, ctx context.Context, store *Store, claim Claim) {
	t.Helper()
	called := false
	err := store.FinishTerminal(ctx, claim, func(context.Context, *sql.Tx) error {
		called = true
		return errors.New("unexpected terminal callback")
	})
	fenceExpectRefused(t, "terminal settlement of stale/foreign claim", err)
	if called {
		t.Fatal("terminal callback invoked without its exact live claim")
	}
}

func fenceCheckProgress(t *testing.T, ctx context.Context, store *Store, b Binding, epoch string, want Progress) {
	t.Helper()
	got, err := store.Read(ctx, b, epoch)
	if err != nil || got != want {
		t.Fatalf("progress got=%+v err=%v; want %+v", got, err, want)
	}
}

func fenceExpectRefused(t *testing.T, name string, err error) {
	t.Helper()
	if !errors.Is(err, ErrRefused) {
		t.Fatalf("%s: expected exact refusal, got %v", name, err)
	}
}

func fenceExpectNoEpoch(t *testing.T, name, epoch string, err error) {
	t.Helper()
	if epoch != "" || err == nil {
		t.Fatalf("%s: refusal issued an epoch or lacked an error (empty=%v, err=%v)", name, epoch == "", err)
	}
}

func TestSQLiteFenceConcurrentTwoPoolsOneWinner(t *testing.T) {
	f := newFenceSQLiteFixture(t, true)
	type result struct {
		store *Store
		claim Claim
		err   error
	}
	// Repeat on distinct rows so a single result cannot hide stale state.
	for i := 0; i < 8; i++ {
		session, err := NewSessionID()
		if err != nil {
			t.Fatal(err)
		}
		f.binding.SessionID = session
		epoch := fenceRegister(t, f)
		fenceCheckProgress(t, f.ctx, f.right, f.binding, epoch, Progress{State: Ready})
		b := f.binding
		announce, start, done := make(chan struct{}, 2), make(chan struct{}), make(chan result, 2)
		for _, store := range []*Store{f.left, f.right} {
			go func(store *Store) {
				announce <- struct{}{}
				<-start
				claim, err := store.StartChunk(f.ctx, b, epoch, 0)
				done <- result{store, claim, err}
			}(store)
		}
		for j := 0; j < 2; j++ {
			select {
			case <-announce:
			case <-f.ctx.Done():
				close(start)
				t.Fatalf("waiting for racers to arrive: %v", f.ctx.Err())
			}
		}
		close(start)
		var winner result
		winners, refusals := 0, 0
		for j := 0; j < 2; j++ {
			select {
			case row := <-done:
				switch {
				case row.err == nil:
					winner, winners = row, winners+1
				case errors.Is(row.err, ErrRefused):
					refusals++
				default:
					t.Fatalf("race %d got driver failure rather than a classified CAS refusal: %v", i, row.err)
				}
			case <-f.ctx.Done():
				t.Fatalf("waiting for race %d: %v", i, f.ctx.Err())
			}
		}
		if winners != 1 || refusals != 1 {
			t.Fatalf("race %d: winners=%d refusals=%d", i, winners, refusals)
		}
		fenceCheckProgress(t, f.ctx, f.left, b, epoch, Progress{State: Writing})
		fenceCheckProgress(t, f.ctx, f.right, b, epoch, Progress{State: Writing})
		other := f.right
		if winner.store == f.right {
			other = f.left
		}
		fenceExpectRefused(t, "settlement by non-owner store", other.Finish(f.ctx, winner.claim))
		fenceFinish(t, f.ctx, winner.store, winner.claim)
		fenceCheckProgress(t, f.ctx, other, b, epoch, Progress{State: Ready, NextIndex: 1, AcknowledgedBytes: 4})
	}
}

func TestSQLiteFenceStickyAfterHandlesCloseAndClockAdvances(t *testing.T) {
	f := newFenceSQLiteFixture(t, true)
	epoch := fenceRegister(t, f)
	fenceFinish(t, f.ctx, f.left, fenceStartChunk(t, f, epoch, 0))
	old := fenceStartChunk(t, f, epoch, 1)
	// Simulate a process which never reached acknowledgement: both DB
	// connections disappear, then a different Store opens the same database.
	if err := f.writer.Close(); err != nil {
		t.Fatal(err)
	}
	if err := f.peer.Close(); err != nil {
		t.Fatal(err)
	}
	reopened := New(fenceSQLiteOpen(t, f.ctx, f.path))
	reopened.now = func() time.Time { return f.now.Add(12 * time.Hour) }
	fenceCheckProgress(t, f.ctx, reopened, f.binding, epoch, Progress{Writing, 1, 4})
	_, err := reopened.StartChunk(f.ctx, f.binding, epoch, 1)
	fenceExpectRefused(t, "new store takes sticky writer", err)
	_, err = reopened.StartCancel(f.ctx, f.binding, epoch, 1)
	fenceExpectRefused(t, "cancellation over sticky writer", err)
	called := false
	next, err := reopened.Recover(f.ctx, f.binding, epoch, 4, fenceTestSHA([]byte("abcd")), func(context.Context, Binding, int64) (string, error) {
		called = true
		return "", nil
	})
	fenceExpectNoEpoch(t, "recovery over sticky writer", next, err)
	fenceExpectRefused(t, "recovery over sticky writer", err)
	if called {
		t.Fatal("prefix verifier ran without a Checking claim")
	}
	fenceExpectRefused(t, "new store settles old process claim", reopened.Finish(f.ctx, old))
	fenceExpectRefused(t, "new store blocks old process claim", reopened.Block(f.ctx, old))
	next, err = reopened.Register(f.ctx, f.binding)
	fenceExpectNoEpoch(t, "duplicate registration", next, err)
	fenceCheckProgress(t, f.ctx, reopened, f.binding, epoch, Progress{Writing, 1, 4})
	expired := New(fenceSQLiteOpen(t, f.ctx, f.path))
	expired.now = func() time.Time { return time.Unix(f.binding.ExpiresUnix, 0) }
	if got, err := expired.Read(f.ctx, f.binding, epoch); got != (Progress{}) || !errors.Is(err, ErrRefused) {
		t.Fatalf("expiry did not refuse checkpoint access: got %+v err %v", got, err)
	}
	_, err = expired.StartChunk(f.ctx, f.binding, epoch, 1)
	fenceExpectRefused(t, "expiry does not reset the writer", err)
	fenceCheckProgress(t, f.ctx, reopened, f.binding, epoch, Progress{Writing, 1, 4})
}

func TestSQLiteFenceRejectsWrongImmutableBinding(t *testing.T) {
	f := newFenceSQLiteFixture(t, true)
	epoch := fenceRegister(t, f)
	fenceFinish(t, f.ctx, f.left, fenceStartChunk(t, f, epoch, 0))
	for _, row := range []struct {
		name   string
		change func(*Binding)
	}{
		{"session", func(b *Binding) {
			first := "0"
			if b.SessionID[0] == '0' {
				first = "1"
			}
			b.SessionID = first + b.SessionID[1:]
		}},
		{"owner", func(b *Binding) { b.OwnerID++ }},
		{"file", func(b *Binding) { b.FileID++ }},
		{"entity", func(b *Binding) { b.EntityID++ }},
		{"policy", func(b *Binding) { b.PolicyID++ }},
		{"target fingerprint", func(b *Binding) { b.TargetHash = fenceTestSHA([]byte("other target")) }},
		{"policy fingerprint", func(b *Binding) { b.PolicyHash = fenceTestSHA([]byte("other policy")) }},
		{"total bytes", func(b *Binding) { b.TotalBytes++ }},
		{"chunk geometry", func(b *Binding) { b.ChunkBytes = 2 }},
		{"expiry", func(b *Binding) { b.ExpiresUnix++ }},
	} {
		t.Run(row.name, func(t *testing.T) {
			changed := f.binding
			row.change(&changed)
			got, err := f.right.Read(f.ctx, changed, epoch)
			fenceExpectRefused(t, "read with wrong binding", err)
			if got != (Progress{}) {
				t.Fatalf("wrong binding leaked progress: %+v", got)
			}
			_, err = f.right.StartChunk(f.ctx, changed, epoch, 1)
			fenceExpectRefused(t, "write with wrong binding", err)
			_, err = f.right.StartCancel(f.ctx, changed, epoch, 1)
			fenceExpectRefused(t, "cancel with wrong binding", err)
			called := false
			// Use the same logical fence index so a geometry mutation does
			// not get rejected just because of a misaligned prefix.
			next, err := f.right.Recover(f.ctx, changed, epoch, changed.ChunkBytes, fenceTestSHA([]byte("declared prefix")), func(context.Context, Binding, int64) (string, error) {
				called = true
				return "", nil
			})
			fenceExpectRefused(t, "recover with wrong binding", err)
			fenceExpectNoEpoch(t, "recover with wrong binding", next, err)
			if called {
				t.Fatal("wrong binding invoked the content verifier")
			}
			fenceCheckProgress(t, f.ctx, f.right, f.binding, epoch, Progress{Ready, 1, 4})
		})
	}
}

func fenceReadSyntheticPrefix(ctx context.Context, path string, expected, observed Binding, n int64) (string, error) {
	if expected != observed || n != expected.ChunkBytes || n != 4 {
		return "", errors.New("wrong resolved object or prefix length")
	}
	if err := ctx.Err(); err != nil {
		return "", err
	}
	file, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer file.Close()
	return reloadfingerprint.Prefix(ctx, file, observed.TotalBytes, n)
}

func TestSQLiteFencePrefixCheckSerializesRecoveryAndRotatesGeneration(t *testing.T) {
	f := newFenceSQLiteFixture(t, true)
	epoch := fenceRegister(t, f)
	first := fenceStartChunk(t, f, epoch, 0)
	payload := []byte("abcdefghijk")
	path := filepath.Join(t.TempDir(), "synthetic-resolved-prefix.bin")
	if err := os.WriteFile(path, payload[:f.binding.ChunkBytes], 0o600); err != nil {
		t.Fatal(err)
	}
	fenceFinish(t, f.ctx, f.left, first)
	prefix, err := reloadfingerprint.Prefix(f.ctx, bytes.NewReader(payload), f.binding.TotalBytes, f.binding.ChunkBytes)
	if err != nil {
		t.Fatal(err)
	}
	mismatchCalls := 0
	next, err := f.left.Recover(f.ctx, f.binding, epoch, 4, fenceTestSHA([]byte("wxyz")), func(ctx context.Context, b Binding, n int64) (string, error) {
		mismatchCalls++
		got, err := f.right.Read(ctx, b, epoch)
		if err != nil || got != (Progress{Checking, 1, 4}) {
			return "", fmt.Errorf("read-only verifier lacked an exclusive Checking state: %+v, %v", got, err)
		}
		return fenceReadSyntheticPrefix(ctx, path, f.binding, b, n)
	})
	if mismatchCalls != 1 || !errors.Is(err, ErrPrefixMismatch) {
		t.Fatalf("expected actual prefix mismatch once: calls=%d err=%v", mismatchCalls, err)
	}
	fenceExpectNoEpoch(t, "mismatch cannot rotate", next, err)
	fenceCheckProgress(t, f.ctx, f.right, f.binding, epoch, Progress{Ready, 1, 4})

	type recovered struct {
		epoch string
		err   error
	}
	entered, release, done := make(chan struct{}, 1), make(chan struct{}), make(chan recovered, 1)
	var once sync.Once
	unblock := func() { once.Do(func() { close(release) }) }
	defer unblock()
	go func() {
		next, err := f.left.Recover(f.ctx, f.binding, epoch, 4, prefix, func(ctx context.Context, b Binding, n int64) (string, error) {
			entered <- struct{}{}
			select {
			case <-release:
				return fenceReadSyntheticPrefix(ctx, path, f.binding, b, n)
			case <-ctx.Done():
				return "", ctx.Err()
			}
		})
		done <- recovered{next, err}
	}()
	select {
	case <-entered:
	case row := <-done:
		t.Fatalf("recovery exited before checking prefix: %v", row.err)
	case <-f.ctx.Done():
		t.Fatal(f.ctx.Err())
	}
	fenceCheckProgress(t, f.ctx, f.right, f.binding, epoch, Progress{Checking, 1, 4})
	_, err = f.right.StartChunk(f.ctx, f.binding, epoch, 1)
	fenceExpectRefused(t, "write while real prefix read is held", err)
	_, err = f.right.StartCancel(f.ctx, f.binding, epoch, 1)
	fenceExpectRefused(t, "cancel while real prefix read is held", err)
	secondCalled := false
	next, err = f.right.Recover(f.ctx, f.binding, epoch, 4, prefix, func(context.Context, Binding, int64) (string, error) {
		secondCalled = true
		return prefix, nil
	})
	fenceExpectRefused(t, "competing recovery while read is held", err)
	fenceExpectNoEpoch(t, "competing recovery while read is held", next, err)
	if secondCalled {
		t.Fatal("second verifier entered the exclusive read")
	}
	select {
	case <-done:
		t.Fatal("recovery returned before the fenced verifier read")
	default:
	}
	unblock()
	var final recovered
	select {
	case final = <-done:
	case <-f.ctx.Done():
		t.Fatal(f.ctx.Err())
	}
	if final.err != nil || len(final.epoch) != 64 || final.epoch == epoch {
		t.Fatalf("matching fenced prefix did not rotate: %v", final.err)
	}
	fenceCheckProgress(t, f.ctx, f.right, f.binding, final.epoch, Progress{Ready, 1, 4})
	_, err = f.right.Read(f.ctx, f.binding, epoch)
	fenceExpectRefused(t, "stale generation read", err)
	_, err = f.right.StartChunk(f.ctx, f.binding, epoch, 1)
	fenceExpectRefused(t, "stale generation write", err)
	_, err = f.right.StartCancel(f.ctx, f.binding, epoch, 1)
	fenceExpectRefused(t, "stale generation cancel", err)
	next, err = f.right.Recover(f.ctx, f.binding, epoch, 4, prefix, func(context.Context, Binding, int64) (string, error) {
		secondCalled = true
		return prefix, nil
	})
	fenceExpectRefused(t, "stale generation recover", err)
	fenceExpectNoEpoch(t, "stale generation recover", next, err)
	if secondCalled {
		t.Fatal("stale generation entered the verifier")
	}
	fenceExpectRefused(t, "old claim replay after rotation", f.left.Finish(f.ctx, first))
	second, err := f.right.StartChunk(f.ctx, f.binding, final.epoch, 1)
	if err != nil {
		t.Fatalf("new generation could not claim the exact next chunk: %v", err)
	}
	fenceFinish(t, f.ctx, f.right, second)
	fenceCheckProgress(t, f.ctx, f.left, f.binding, final.epoch, Progress{Ready, 2, 8})
}

func TestSQLiteFenceDirtyCancelAndFinalStayNonReady(t *testing.T) {
	for _, kind := range []string{"cancel", "final"} {
		t.Run(kind, func(t *testing.T) {
			f := newFenceSQLiteFixture(t, true)
			fenceApplicationTable(t, f)
			epoch := fenceRegister(t, f)
			fenceFinish(t, f.ctx, f.left, fenceStartChunk(t, f, epoch, 0))
			var claim Claim
			var err error
			next, mode := int64(1), Canceling
			if kind == "cancel" {
				claim, err = f.left.StartCancel(f.ctx, f.binding, epoch, next)
			} else {
				fenceFinish(t, f.ctx, f.left, fenceStartChunk(t, f, epoch, 1))
				next, mode = 2, Writing
				claim, err = f.left.StartChunk(f.ctx, f.binding, epoch, next)
			}
			if err != nil {
				t.Fatalf("claim the tested %s operation: %v", kind, err)
			}
			fenceCheckProgress(t, f.ctx, f.right, f.binding, epoch, Progress{mode, next, next * 4})
			_, err = f.right.StartChunk(f.ctx, f.binding, epoch, next)
			fenceExpectRefused(t, "retry during dirty operation", err)
			_, err = f.right.StartCancel(f.ctx, f.binding, epoch, next)
			fenceExpectRefused(t, "cancel during dirty operation", err)
			fenceExpectRefused(t, "terminal operation must not bypass the application transaction", f.left.Finish(f.ctx, claim))
			fenceRejectTerminal(t, f.ctx, f.right, claim)
			marker := errors.New("test application rollback")
			calls := 0
			err = f.left.FinishTerminal(f.ctx, claim, func(ctx context.Context, tx *sql.Tx) error {
				calls++
				if err := fenceRecordOperation(ctx, tx, kind); err != nil {
					return err
				}
				return marker
			})
			if calls != 1 || !errors.Is(err, marker) {
				t.Fatalf("terminal callback error did not propagate: calls=%d err=%v", calls, err)
			}
			fenceOperationCount(t, f, kind, 0)
			fenceCheckProgress(t, f.ctx, f.right, f.binding, epoch, Progress{mode, next, next * 4})
			_, err = f.right.StartChunk(f.ctx, f.binding, epoch, next)
			fenceExpectRefused(t, "rolled-back terminal callback must not return Ready", err)
			if err := f.left.Block(f.ctx, claim); err != nil {
				t.Fatalf("mark exact uncertain %s operation: %v", kind, err)
			}
			fenceRejectTerminal(t, f.ctx, f.left, claim)
			if err := f.writer.Close(); err != nil {
				t.Fatal(err)
			}
			reopened := New(fenceSQLiteOpen(t, f.ctx, f.path))
			reopened.now = func() time.Time { return f.now.Add(6 * time.Hour) }
			fenceCheckProgress(t, f.ctx, reopened, f.binding, epoch, Progress{Ambiguous, next, next * 4})
			_, err = reopened.StartChunk(f.ctx, f.binding, epoch, next)
			fenceExpectRefused(t, "retry after uncertain operation", err)
			_, err = reopened.StartCancel(f.ctx, f.binding, epoch, next)
			fenceExpectRefused(t, "cancel after uncertain operation", err)
			called := false
			e, err := reopened.Recover(f.ctx, f.binding, epoch, next*4, fenceTestSHA([]byte("supplied prefix")), func(context.Context, Binding, int64) (string, error) {
				called = true
				return "", nil
			})
			fenceExpectRefused(t, "recovery after uncertain operation", err)
			fenceExpectNoEpoch(t, "recovery after uncertain operation", e, err)
			if called {
				t.Fatal("an ambiguous operation permitted a prefix check")
			}
		})
	}
}

func TestSQLiteFenceMissingSchemaAndRowFailClosed(t *testing.T) {
	f := newFenceSQLiteFixture(t, false)
	epoch := fenceTestSHA([]byte("unissued epoch"))
	got, err := f.left.Read(f.ctx, f.binding, epoch)
	if err == nil || got != (Progress{}) {
		t.Fatalf("missing schema yielded usable progress: %+v, %v", got, err)
	}
	if _, err := f.left.StartChunk(f.ctx, f.binding, epoch, 0); err == nil {
		t.Fatal("missing schema allowed a writer")
	}
	if _, err := f.left.StartCancel(f.ctx, f.binding, epoch, 0); err == nil {
		t.Fatal("missing schema allowed cancellation")
	}
	called := false
	check := func(context.Context, Binding, int64) (string, error) {
		called = true
		return epoch, nil
	}
	next, err := f.left.Recover(f.ctx, f.binding, epoch, 4, epoch, check)
	fenceExpectNoEpoch(t, "missing schema recovery", next, err)
	next, err = f.left.Register(f.ctx, f.binding)
	fenceExpectNoEpoch(t, "missing schema registration", next, err)
	var tables int
	if err := f.peer.QueryRowContext(f.ctx, "SELECT COUNT(*) FROM sqlite_master WHERE type='table'").Scan(&tables); err != nil || tables != 0 {
		t.Fatalf("requests must not bootstrap schema: got %d, err %v", tables, err)
	}
	if _, err := f.writer.ExecContext(f.ctx, Schema); err != nil {
		t.Fatal(err)
	}
	got, err = f.right.Read(f.ctx, f.binding, epoch)
	fenceExpectRefused(t, "missing row read", err)
	if got != (Progress{}) {
		t.Fatalf("missing row appeared to expose progress: %+v", got)
	}
	_, err = f.right.StartChunk(f.ctx, f.binding, epoch, 0)
	fenceExpectRefused(t, "missing row write", err)
	_, err = f.right.StartCancel(f.ctx, f.binding, epoch, 0)
	fenceExpectRefused(t, "missing row cancel", err)
	next, err = f.right.Recover(f.ctx, f.binding, epoch, 4, epoch, check)
	fenceExpectRefused(t, "missing row recovery", err)
	fenceExpectNoEpoch(t, "missing row recovery", next, err)
	if called {
		t.Fatal("missing schema or row invoked a prefix verifier")
	}
}

func TestSQLiteFenceKnownSequenceExposesExactProgressAndTerminalStates(t *testing.T) {
	f := newFenceSQLiteFixture(t, true)
	fenceApplicationTable(t, f)
	epoch := fenceRegister(t, f)
	fenceCheckProgress(t, f.ctx, f.right, f.binding, epoch, Progress{State: Ready})
	_, err := f.right.StartChunk(f.ctx, f.binding, epoch, 1)
	fenceExpectRefused(t, "out of order first chunk", err)
	want := []Progress{{Ready, 1, 4}, {Ready, 2, 8}, {Committed, 3, 11}}
	for i, after := range want {
		index := int64(i)
		claim := fenceStartChunk(t, f, epoch, index)
		fenceCheckProgress(t, f.ctx, f.right, f.binding, epoch, Progress{Writing, index, index * 4})
		if after.State == Committed {
			fenceExpectRefused(t, "final chunk requires atomic completion", f.left.Finish(f.ctx, claim))
			calls := 0
			if err := f.left.FinishTerminal(f.ctx, claim, func(ctx context.Context, tx *sql.Tx) error {
				calls++
				return fenceRecordOperation(ctx, tx, "commit")
			}); err != nil || calls != 1 {
				t.Fatalf("final chunk transaction: calls=%d err=%v", calls, err)
			}
			fenceOperationCount(t, f, "commit", 1)
			fenceRejectTerminal(t, f.ctx, f.left, claim)
		} else {
			fenceRejectTerminal(t, f.ctx, f.left, claim)
			fenceFinish(t, f.ctx, f.left, claim)
		}
		fenceCheckProgress(t, f.ctx, f.right, f.binding, epoch, after)
		fenceExpectRefused(t, "duplicate settlement", f.left.Finish(f.ctx, claim))
	}
	_, err = f.right.StartChunk(f.ctx, f.binding, epoch, 2)
	fenceExpectRefused(t, "final chunk replay after commit", err)
	_, err = f.right.StartCancel(f.ctx, f.binding, epoch, 2)
	fenceExpectRefused(t, "cancel committed entity", err)
	next, err := f.left.Register(f.ctx, f.binding)
	fenceExpectNoEpoch(t, "reregister committed session", next, err)
	fenceCheckProgress(t, f.ctx, f.right, f.binding, epoch, Progress{Committed, 3, 11})
	// A separate owned fixture may cancel a known, settled prefix; cancel
	// completion is terminal but does not claim the entire file was written.
	session, err := NewSessionID()
	if err != nil {
		t.Fatal(err)
	}
	f.binding.SessionID = session
	epoch = fenceRegister(t, f)
	fenceFinish(t, f.ctx, f.left, fenceStartChunk(t, f, epoch, 0))
	cancel, err := f.right.StartCancel(f.ctx, f.binding, epoch, 1)
	if err != nil {
		t.Fatal(err)
	}
	fenceCheckProgress(t, f.ctx, f.left, f.binding, epoch, Progress{Canceling, 1, 4})
	fenceExpectRefused(t, "cancel requires atomic completion", f.right.Finish(f.ctx, cancel))
	calls := 0
	if err := f.right.FinishTerminal(f.ctx, cancel, func(ctx context.Context, tx *sql.Tx) error {
		calls++
		return fenceRecordOperation(ctx, tx, "cancel")
	}); err != nil || calls != 1 {
		t.Fatalf("cancel transaction: calls=%d err=%v", calls, err)
	}
	fenceCheckProgress(t, f.ctx, f.left, f.binding, epoch, Progress{Canceled, 1, 4})
	fenceOperationCount(t, f, "cancel", 1)
	fenceRejectTerminal(t, f.ctx, f.right, cancel)
	_, err = f.left.StartChunk(f.ctx, f.binding, epoch, 1)
	fenceExpectRefused(t, "restart terminal cancellation", err)
}

func TestSQLiteFenceCommitAndApplicationUpdateBecomeVisibleTogether(t *testing.T) {
	f := newFenceSQLiteFixture(t, true)
	fenceApplicationTable(t, f)
	epoch := fenceRegister(t, f)
	for i := int64(0); i < 2; i++ {
		fenceFinish(t, f.ctx, f.left, fenceStartChunk(t, f, epoch, i))
	}
	last := fenceStartChunk(t, f, epoch, 2)
	wrote, release, done := make(chan struct{}, 1), make(chan struct{}), make(chan error, 1)
	var once sync.Once
	unblock := func() { once.Do(func() { close(release) }) }
	defer unblock()
	go func() {
		done <- f.left.FinishTerminal(f.ctx, last, func(ctx context.Context, tx *sql.Tx) error {
			if err := fenceRecordOperation(ctx, tx, "commit"); err != nil {
				return err
			}
			wrote <- struct{}{}
			select {
			case <-release:
				return nil
			case <-ctx.Done():
				return ctx.Err()
			}
		})
	}()
	select {
	case <-wrote:
	case err := <-done:
		t.Fatalf("settlement returned before callback's test-side SQL write: %v", err)
	case <-f.ctx.Done():
		t.Fatal(f.ctx.Err())
	}
	// WAL lets a separate reader see the last durable state while the
	// transaction holds both its journal CAS and the application mutation.
	fenceCheckProgress(t, f.ctx, f.right, f.binding, epoch, Progress{Writing, 2, 8})
	fenceOperationCount(t, f, "commit", 0)
	unblock()
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("terminal commit: %v", err)
		}
	case <-f.ctx.Done():
		t.Fatal(f.ctx.Err())
	}
	fenceCheckProgress(t, f.ctx, f.right, f.binding, epoch, Progress{Committed, 3, 11})
	fenceOperationCount(t, f, "commit", 1)
}
