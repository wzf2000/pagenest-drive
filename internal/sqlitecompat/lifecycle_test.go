package sqlite

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"errors"
	"fmt"
	"path/filepath"
	"runtime"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	sqlite3 "modernc.org/sqlite/lib"
)

var (
	_ driver.ConnBeginTx        = (*conn)(nil)
	_ driver.ConnPrepareContext = (*conn)(nil)
	_ driver.ExecerContext      = (*conn)(nil)
	_ driver.QueryerContext     = (*conn)(nil)
	_ driver.Pinger             = (*conn)(nil)
	_ driver.Validator          = (*conn)(nil)
	_ driver.StmtExecContext    = (*stmt)(nil)
	_ driver.StmtQueryContext   = (*stmt)(nil)
)

type extCancelState struct {
	c        driver.ExecerContext
	cancel   context.CancelFunc
	observed atomic.Bool
}

var extCancelGate atomic.Pointer[extCancelState]
var extCancelRegister sync.Once
var extCancelRegisterErr error

func extRegisterCancelGate() error {
	extCancelRegister.Do(func() {
		extCancelRegisterErr = RegisterScalarFunction("ext_cancel_rows_gate", 0, func(_ *FunctionContext, _ []driver.Value) (driver.Value, error) {
			state := extCancelGate.Load()
			if state == nil {
				return nil, errors.New("missing synthetic cancellation state")
			}
			state.cancel()
			// Observe the actual driver's cancellation interrupt without a
			// timing-based sleep. This is test-only reentrancy into a trivial
			// SELECT while the outer function/statement remains active.
			deadline := time.Now().Add(3 * time.Second)
			for time.Now().Before(deadline) {
				_, err := state.c.ExecContext(context.Background(), "SELECT 1", nil)
				var coded interface{ Code() int }
				if errors.As(err, &coded) && coded.Code()&255 == sqlite3.SQLITE_INTERRUPT {
					state.observed.Store(true)
					return int64(1), nil
				}
				runtime.Gosched()
			}
			return nil, errors.New("driver did not observe synthetic cancellation interrupt")
		})
	})
	return extCancelRegisterErr
}

func TestEXTSQLiteCancelledSingleSelectClosesUnreturnedRows(t *testing.T) {
	if err := extRegisterCancelGate(); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 20; i++ {
		path := filepath.Join(t.TempDir(), "cancel.db")
		raw, err := newDriver().Open(path + "?_pragma=busy_timeout(0)&_pragma=journal_mode(DELETE)")
		if err != nil {
			t.Fatal(err)
		}
		c := raw.(*conn)
		if _, err := c.ExecContext(context.Background(), "CREATE TABLE sample(id INTEGER PRIMARY KEY,value TEXT); INSERT INTO sample VALUES(1,'before')", nil); err != nil {
			_ = c.Close()
			t.Fatal(err)
		}
		ctx, cancel := context.WithCancel(context.Background())
		state := &extCancelState{c: c, cancel: cancel}
		extCancelGate.Store(state)
		rows, queryErr := c.QueryContext(ctx, "SELECT value,ext_cancel_rows_gate() FROM sample WHERE id=1", nil)
		extCancelGate.Store(nil)
		cancel()
		if rows != nil {
			_ = rows.Close()
		}
		if !state.observed.Load() || rows != nil || !errors.Is(queryErr, context.Canceled) {
			_ = c.Close()
			t.Fatalf("did not enter actual cancelled SELECT: observed=%v rows=%v err=%v", state.observed.Load(), rows != nil, queryErr)
		}
		if sqlite3.Xsqlite3_next_stmt(c.tls, c.db, 0) != 0 {
			_ = c.Close()
			t.Fatal("cancelled query lost an unfinalized statement")
		}
		if err := c.Close(); err != nil {
			t.Fatal(err)
		}
		writer, err := newDriver().Open(path + "?_pragma=busy_timeout(0)")
		if err != nil {
			t.Fatal(err)
		}
		_, writeErr := writer.(driver.ExecerContext).ExecContext(context.Background(), "UPDATE sample SET value='after' WHERE id=1", nil)
		_ = writer.Close()
		if writeErr != nil {
			t.Fatalf("closed cancelled reader left a zombie lock on iteration %d: %v", i, writeErr)
		}
	}
}

func extOpenLifecycleDB(t *testing.T, path string) *sql.DB {
	t.Helper()
	db, err := sql.Open(driverName, path+"?_pragma=busy_timeout(0)&_pragma=journal_mode(DELETE)")
	if err != nil {
		t.Fatal(err)
	}
	db.SetMaxOpenConns(1)
	db.SetMaxIdleConns(1)
	t.Cleanup(func() { _ = db.Close() })
	return db
}

func TestEXTSQLiteFailedCommitRollsBackBeforeReturningConnection(t *testing.T) {
	path := filepath.Join(t.TempDir(), "commit.db")
	writer, reader := extOpenLifecycleDB(t, path), extOpenLifecycleDB(t, path)
	if _, err := writer.Exec("CREATE TABLE sample(id INTEGER PRIMARY KEY,value TEXT); INSERT INTO sample VALUES(1,'before')"); err != nil {
		t.Fatal(err)
	}
	r, err := reader.Begin()
	if err != nil {
		t.Fatal(err)
	}
	defer r.Rollback()
	var value string
	if err := r.QueryRow("SELECT value FROM sample WHERE id=1").Scan(&value); err != nil {
		t.Fatal(err)
	}
	w, err := writer.Begin()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := w.Exec("UPDATE sample SET value='never-committed' WHERE id=1"); err != nil {
		t.Fatal(err)
	}
	var coded interface{ Code() int }
	if err := w.Commit(); !errors.As(err, &coded) || coded.Code()&255 != sqlite3.SQLITE_BUSY {
		t.Fatalf("must preserve real COMMIT BUSY, got %v", err)
	}
	if err := w.Rollback(); !errors.Is(err, sql.ErrTxDone) {
		t.Fatalf("public Tx state differs from database/sql contract: %v", err)
	}
	if err := r.Rollback(); err != nil {
		t.Fatal(err)
	}
	probe, err := writer.Begin()
	if err != nil {
		t.Fatalf("failed Commit poisoned the idle connection: %v", err)
	}
	if err := probe.Rollback(); err != nil {
		t.Fatal(err)
	}
	if err := reader.QueryRow("SELECT value FROM sample WHERE id=1").Scan(&value); err != nil || value != "before" {
		t.Fatalf("failed Commit became visible: %q / %v", value, err)
	}
	if _, err := writer.Exec("UPDATE sample SET value='durable' WHERE id=1"); err != nil {
		t.Fatal(err)
	}
	if err := reader.QueryRow("SELECT value FROM sample WHERE id=1").Scan(&value); err != nil || value != "durable" {
		t.Fatalf("next root write is not durable: %q / %v", value, err)
	}
}

func TestEXTSQLiteRollbackFailureDiscardsConnectionWithoutReplay(t *testing.T) {
	db := extOpenLifecycleDB(t, filepath.Join(t.TempDir(), "rollback.db"))
	tx, err := db.Begin()
	if err != nil {
		t.Fatal(err)
	}
	// End only this test-owned raw transaction to inject a real driver
	// ROLLBACK failure; database/sql still considers its *sql.Tx active.
	if _, err := tx.Exec("ROLLBACK"); err != nil {
		t.Fatal(err)
	}
	if err := tx.Rollback(); err == nil || errors.Is(err, driver.ErrBadConn) {
		t.Fatalf("must surface original rollback error, not permit replay: %v", err)
	}
	if stats := db.Stats(); stats.OpenConnections != 0 || stats.InUse != 0 {
		t.Fatalf("invalid rollback connection was returned to pool: %+v", stats)
	}
	if err := db.PingContext(context.Background()); err != nil {
		t.Fatalf("clean replacement connection unavailable: %v", err)
	}
}

func TestEXTSQLiteNamedPreparedBlobAndContextInterfacesRemainCompatible(t *testing.T) {
	db := extOpenLifecycleDB(t, filepath.Join(t.TempDir(), "interfaces.db"))
	if err := db.PingContext(context.Background()); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec("CREATE TABLE sample(id INTEGER PRIMARY KEY, payload BLOB)"); err != nil {
		t.Fatal(err)
	}
	stmt, err := db.PrepareContext(context.Background(), "INSERT INTO sample(id,payload) VALUES(:id,:payload)")
	if err != nil {
		t.Fatal(err)
	}
	defer stmt.Close()
	for i, payload := range [][]byte{nil, {}, {0, 1, 255}} {
		if _, err := stmt.ExecContext(context.Background(), sql.Named("id", i+1), sql.Named("payload", payload)); err != nil {
			t.Fatal(err)
		}
	}
	rows, err := db.QueryContext(context.Background(), "SELECT id,length(payload) FROM sample ORDER BY id")
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	count := 0
	for rows.Next() {
		var id int
		var length sql.NullInt64
		if err := rows.Scan(&id, &length); err != nil {
			t.Fatal(err)
		}
		if id != count+1 || (id == 3 && (!length.Valid || length.Int64 != 3)) {
			t.Fatal(fmt.Sprintf("unexpected prepared named/blob round trip: id=%d length=%v", id, length))
		}
		count++
	}
	if err := rows.Err(); err != nil || count != 3 {
		t.Fatalf("query did not finish: count=%d err=%v", count, err)
	}
}
