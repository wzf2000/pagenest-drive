package inventory

import (
	"context"
	stdsql "database/sql"
	"database/sql/driver"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"modernc.org/sqlite"
)

// This guard is a test-only prototype, not a product driver change. It runs
// rollback at the raw driver boundary, before database/sql loses access to
// the already-done *sql.Tx after a failed Commit.
type extLifecycleGuardDriver struct{ driver.Driver }
type extLifecycleGuardConn struct {
	driver.Conn
	invalid atomic.Bool
}
type extLifecycleGuardTx struct {
	driver.Tx
	conn *extLifecycleGuardConn
}

// This test-only driver controls the exact ownership handoff corresponding to
// modernc v1.30.0 stmt.query's cancellation defer: a stepped Rows exists, then
// cancellation makes QueryContext return nil/error instead of exposing it to
// database/sql. It is a mechanism injection, not a claim that a particular live
// request hit that timing window.
type extLifecycleDropRowsDriver struct {
	driver.Driver
	closeBeforeDrop bool
}
type extLifecycleDropRowsConn struct {
	driver.Conn
	closeBeforeDrop bool
}
type extLifecycleCancelKey struct{}

func (d extLifecycleDropRowsDriver) Open(name string) (driver.Conn, error) {
	c, err := d.Driver.Open(name)
	if err != nil {
		return nil, err
	}
	return &extLifecycleDropRowsConn{Conn: c, closeBeforeDrop: d.closeBeforeDrop}, nil
}
func (c *extLifecycleDropRowsConn) ExecContext(ctx context.Context, query string, args []driver.NamedValue) (driver.Result, error) {
	return c.Conn.(driver.ExecerContext).ExecContext(ctx, query, args)
}
func (c *extLifecycleDropRowsConn) QueryContext(ctx context.Context, query string, args []driver.NamedValue) (driver.Rows, error) {
	r, err := c.Conn.(driver.QueryerContext).QueryContext(ctx, query, args)
	if err != nil {
		return r, err
	}
	if cancel, ok := ctx.Value(extLifecycleCancelKey{}).(context.CancelFunc); ok {
		cancel()
		if c.closeBeforeDrop {
			_ = r.Close()
		}
		return nil, ctx.Err()
	}
	return r, nil
}

func (d extLifecycleGuardDriver) Open(name string) (driver.Conn, error) {
	c, err := d.Driver.Open(name)
	if err != nil {
		return nil, err
	}
	return &extLifecycleGuardConn{Conn: c}, nil
}
func (c *extLifecycleGuardConn) Begin() (driver.Tx, error) {
	tx, err := c.Conn.Begin()
	if err != nil {
		return nil, err
	}
	return &extLifecycleGuardTx{Tx: tx, conn: c}, nil
}
func (c *extLifecycleGuardConn) BeginTx(ctx context.Context, opts driver.TxOptions) (driver.Tx, error) {
	tx, err := c.Conn.(driver.ConnBeginTx).BeginTx(ctx, opts)
	if err != nil {
		return nil, err
	}
	return &extLifecycleGuardTx{Tx: tx, conn: c}, nil
}
func (c *extLifecycleGuardConn) ExecContext(ctx context.Context, query string, args []driver.NamedValue) (driver.Result, error) {
	return c.Conn.(driver.ExecerContext).ExecContext(ctx, query, args)
}
func (c *extLifecycleGuardConn) QueryContext(ctx context.Context, query string, args []driver.NamedValue) (driver.Rows, error) {
	return c.Conn.(driver.QueryerContext).QueryContext(ctx, query, args)
}
func (c *extLifecycleGuardConn) IsValid() bool { return !c.invalid.Load() }
func (tx *extLifecycleGuardTx) Commit() error {
	err := tx.Tx.Commit()
	if err != nil {
		if rollbackErr := tx.Tx.Rollback(); rollbackErr != nil {
			tx.conn.invalid.Store(true)
		}
	}
	return err // Never convert a failed commit to success or auto-replay it.
}

func init() {
	stdsql.Register("ext-lifecycle-guard-repro", extLifecycleGuardDriver{Driver: &sqlite.Driver{}})
	stdsql.Register("ext-lifecycle-drop-rows-repro", extLifecycleDropRowsDriver{Driver: &sqlite.Driver{}})
	stdsql.Register("ext-lifecycle-drop-rows-commit-guard-repro", extLifecycleDropRowsDriver{Driver: extLifecycleGuardDriver{Driver: &sqlite.Driver{}}})
	stdsql.Register("ext-lifecycle-close-dropped-rows-repro", extLifecycleDropRowsDriver{Driver: &sqlite.Driver{}, closeBeforeDrop: true})
}

func extLifecycleOpen(t *testing.T, driverName, path string) *stdsql.DB {
	t.Helper()
	db, err := stdsql.Open(driverName, path+"?_pragma=busy_timeout(0)&_pragma=journal_mode(DELETE)")
	if err != nil {
		t.Fatal(err)
	}
	db.SetMaxOpenConns(1)
	db.SetMaxIdleConns(1)
	t.Cleanup(func() { _ = db.Close() })
	return db
}

// Leave the tested writer's raw transaction open after COMMIT returns BUSY.
// All application Rows are consumed and closed; the outside read transaction
// is the deliberate cause of COMMIT contention, not a leaked cursor.
func extLifecycleCommitBusy(t *testing.T, writer, reader *stdsql.DB) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	r, err := reader.BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer r.Rollback()
	var before string
	if err := r.QueryRowContext(ctx, "SELECT value FROM sample WHERE id=1").Scan(&before); err != nil {
		t.Fatal(err)
	}
	w, err := writer.BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := w.ExecContext(ctx, "UPDATE sample SET value='uncommitted' WHERE id=1"); err != nil {
		t.Fatal(err)
	}
	err = w.Commit()
	var coded interface{ Code() int }
	if !errors.As(err, &coded) || coded.Code()&255 != 5 {
		t.Fatalf("expected real commit SQLITE_BUSY, got %v", err)
	}
	if err := w.Rollback(); !errors.Is(err, stdsql.ErrTxDone) {
		t.Fatalf("public Rollback after failed Commit = %v", err)
	}
	if err := r.Rollback(); err != nil {
		t.Fatal(err)
	}
	if stats := writer.Stats(); stats.InUse != 0 || stats.OpenConnections != 1 {
		t.Fatalf("failed commit did not return one connection to idle pool: %+v", stats)
	}
}

func extLifecycleSeed(t *testing.T, db *stdsql.DB) {
	t.Helper()
	if _, err := db.Exec("CREATE TABLE sample(id INTEGER PRIMARY KEY,value TEXT NOT NULL); INSERT INTO sample VALUES(1,'original')"); err != nil {
		t.Fatal(err)
	}
}

func TestEXTSQLiteFailedCommitPoisonsPoolButRawRollbackGuardRestoresIt(t *testing.T) {
	for _, guarded := range []bool{false, true} {
		name, driverName := "plain-modernc", "sqlite"
		if guarded {
			name, driverName = "test-only-raw-rollback-guard", "ext-lifecycle-guard-repro"
		}
		t.Run(name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "lifecycle.db")
			writer := extLifecycleOpen(t, driverName, path)
			extLifecycleSeed(t, writer)
			reader := extLifecycleOpen(t, "sqlite3", path)
			extLifecycleCommitBusy(t, writer, reader)
			ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
			defer cancel()
			probe, err := writer.BeginTx(ctx, nil)
			if !guarded {
				if err == nil || !strings.Contains(err.Error(), "within a transaction") {
					if probe != nil {
						_ = probe.Rollback()
					}
					t.Fatalf("expected pooled raw transaction to remain active, got %v", err)
				}
				// A root-client 'atomic' UPDATE can silently join this dirty
				// transaction and return nil without making anything durable.
				if _, err := writer.ExecContext(ctx, "UPDATE sample SET value='ambient-write' WHERE id=1"); err != nil {
					t.Fatal(err)
				}
				var persisted string
				var busy interface{ Code() int }
				if err := reader.QueryRowContext(ctx, "SELECT value FROM sample WHERE id=1").Scan(&persisted); !errors.As(err, &busy) || busy.Code()&255 != 5 {
					t.Fatalf("failed commit did not preserve the lock against another connection: %q / %v", persisted, err)
				}
				if _, err := writer.ExecContext(ctx, "ROLLBACK"); err != nil {
					t.Fatal(err)
				} // Test-owned recovery only.
				if err := reader.QueryRowContext(ctx, "SELECT value FROM sample WHERE id=1").Scan(&persisted); err != nil || persisted != "original" {
					t.Fatalf("failed commit unexpectedly durable after explicit rollback: %q / %v", persisted, err)
				}
				t.Log("unprotected COMMIT-BUSY: public Tx done, idle pool poisoned, another connection blocked, ambient UPDATE not durable")
			} else {
				if err != nil {
					t.Fatalf("raw rollback guard did not restore a usable connection: %v", err)
				}
				if err := probe.Rollback(); err != nil {
					t.Fatal(err)
				}
				if _, err := writer.ExecContext(ctx, "UPDATE sample SET value='durable' WHERE id=1"); err != nil {
					t.Fatal(err)
				}
				var persisted string
				if err := reader.QueryRowContext(ctx, "SELECT value FROM sample WHERE id=1").Scan(&persisted); err != nil || persisted != "durable" {
					t.Fatalf("guarded pool update not durable: %q / %v", persisted, err)
				}
				t.Log("test-only raw Commit-error rollback guard preserves original error and restores pool usability")
			}
		})
	}
}

func TestEXTSQLiteLifetimeRotationWithoutLeakedRowsReleasesDirtyTransaction(t *testing.T) {
	path := filepath.Join(t.TempDir(), "lifetime.db")
	writer := extLifecycleOpen(t, "sqlite", path)
	extLifecycleSeed(t, writer)
	reader := extLifecycleOpen(t, "sqlite3", path)
	extLifecycleCommitBusy(t, writer, reader)
	// Force expiration without a timing-based sleep. No Rows/Stmt are left
	// open by this test, so Close_v2 should release the dirty transaction.
	writer.SetConnMaxLifetime(time.Nanosecond)
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	if _, err := writer.ExecContext(ctx, "UPDATE sample SET value='after-rotation' WHERE id=1"); err != nil {
		t.Fatalf("plain COMMIT poisoning alone left a permanent lock after lifetime rotation: %v", err)
	}
	var observed string
	if err := reader.QueryRowContext(ctx, "SELECT value FROM sample WHERE id=1").Scan(&observed); err != nil || observed != "after-rotation" {
		t.Fatalf("new connection update not durable: %q / %v", observed, err)
	}
	if writer.Stats().MaxLifetimeClosed == 0 {
		t.Fatal("test did not actually rotate the old connection")
	}
	t.Log("no leaked cursor: lifetime rotation removes plain failed-COMMIT poisoning; this alone does not reproduce the live long SHARED lock")
}

func TestEXTSQLiteCancelledRowsHandoffCanLeaveZombieReaderAcrossLifetime(t *testing.T) {
	// Deliberately orphaning a raw Rows leaves an unreachable SQLite statement.
	// Contain each bad/control case in a subprocess so the operating system
	// reclaims every fd/lock at child exit, even for the intentionally leaked
	// baseline. No test database or lock can reach the running site.
	for _, name := range []string{"drop-rows", "drop-rows-with-commit-guard", "close-before-drop"} {
		t.Run(name, func(t *testing.T) {
			cmd := exec.Command(os.Args[0], "-test.run=^TestEXTSQLiteCancelledRowsHandoffChild$", "-test.v")
			cmd.Env = append(os.Environ(), "EXT_SQLITE_LIFECYCLE_CHILD="+name)
			out, err := cmd.CombinedOutput()
			if err != nil {
				t.Fatalf("isolated handoff mechanism case failed: %v\n%s", err, out)
			}
			t.Logf("isolated child evidence:\n%s", out)
		})
	}
}

func TestEXTSQLiteCancelledRowsHandoffChild(t *testing.T) {
	mode := os.Getenv("EXT_SQLITE_LIFECYCLE_CHILD")
	if mode == "" {
		t.Skip("subprocess-only mechanism injection; parent runs all three cases")
	}
	driverName := map[string]string{
		"drop-rows":                   "ext-lifecycle-drop-rows-repro",
		"drop-rows-with-commit-guard": "ext-lifecycle-drop-rows-commit-guard-repro",
		"close-before-drop":           "ext-lifecycle-close-dropped-rows-repro",
	}[mode]
	if driverName == "" {
		t.Fatal("unknown subprocess mechanism mode")
	}
	path := filepath.Join(t.TempDir(), "cancelled-handoff.db")
	db := extLifecycleOpen(t, driverName, path)
	extLifecycleSeed(t, db)
	beforeFDs := extLifecycleTargetFDs(path)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	ctx = context.WithValue(ctx, extLifecycleCancelKey{}, context.CancelFunc(cancel))
	r, err := db.QueryContext(ctx, "SELECT value FROM sample WHERE id=1")
	if r != nil || !errors.Is(err, context.Canceled) {
		if r != nil {
			_ = r.Close()
		}
		t.Fatalf("did not inject the cancelled ownership handoff: rows=%v err=%v", r != nil, err)
	}
	if stats := db.Stats(); stats.InUse != 0 || stats.OpenConnections != 1 {
		t.Fatalf("database/sql must see no active Rows before rotation: %+v", stats)
	}
	db.SetConnMaxLifetime(time.Nanosecond)
	for i := 0; i < 3; i++ {
		_, err := db.ExecContext(context.Background(), "UPDATE sample SET value='after-rotation' WHERE id=1")
		if mode == "close-before-drop" {
			if err != nil {
				t.Fatalf("closing unreturned Rows did not release reader before rotation: %v", err)
			}
		} else {
			var coded interface{ Code() int }
			if !errors.As(err, &coded) || coded.Code()&255 != 5 {
				t.Fatalf("expected zombie reader to block a fresh connection on attempt %d, got %v", i, err)
			}
		}
	}
	if db.Stats().MaxLifetimeClosed == 0 {
		t.Fatal("test did not rotate the connection which owned the hidden reader")
	}
	if beforeFDs >= 0 {
		t.Logf("test-only SQLite inode descriptor footprint: initial=%d after-lifetime-writes=%d; sqlDB open=%d inUse=%d", beforeFDs, extLifecycleTargetFDs(path), db.Stats().OpenConnections, db.Stats().InUse)
	}
	if mode == "close-before-drop" {
		var value string
		if err := db.QueryRowContext(context.Background(), "SELECT value FROM sample WHERE id=1").Scan(&value); err != nil || value != "after-rotation" {
			t.Fatalf("control UPDATE not durable: %q / %v", value, err)
		}
		t.Log("closing cancelled, unreturned Rows before losing ownership: lifetime rotation and durable UPDATE recover")
	} else {
		t.Log("mechanism injection only: hidden stepped Rows + close_v2 lifetime rotation => repeated SQLITE_BUSY on fresh connections, even with Commit rollback guard")
	}
}

func extLifecycleTargetFDs(path string) int {
	entries, err := os.ReadDir("/proc/self/fd")
	if err != nil {
		return -1 // This extra footprint evidence is Linux-specific.
	}
	count := 0
	for _, entry := range entries {
		if target, err := os.Readlink("/proc/self/fd/" + entry.Name()); err == nil && target == path {
			count++
		}
	}
	return count
}
