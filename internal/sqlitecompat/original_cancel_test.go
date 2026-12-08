package sqlite

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"testing"
	"time"

	original "modernc.org/sqlite"
)

func TestEXTSQLiteOriginalSingleSelectCancellationHasZombieBaseline(t *testing.T) {
	// This is the same single SELECT/UDF cancellation as the fork test, run
	// against the original pinned driver. Its deliberately leaked reader is
	// contained in a child process, not left alive in the test runner.
	cmd := exec.Command(os.Args[0], "-test.run=^TestEXTSQLiteOriginalSingleSelectCancellationChild$", "-test.v")
	cmd.Env = append(os.Environ(), "EXT_SQLITE_ORIGINAL_CANCEL_CHILD=1")
	output, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("original-driver single SELECT baseline failed: %v\n%s", err, output)
	}
	t.Logf("isolated original-driver evidence:\n%s", output)
}

func TestEXTSQLiteOriginalSingleSelectCancellationChild(t *testing.T) {
	if os.Getenv("EXT_SQLITE_ORIGINAL_CANCEL_CHILD") != "1" {
		t.Skip("only the parent baseline test runs this deliberately leaking original driver")
	}
	var state *extCancelState
	if err := original.RegisterScalarFunction("ext_original_cancel_rows_gate", 0, func(_ *original.FunctionContext, _ []driver.Value) (driver.Value, error) {
		state.cancel()
		deadline := time.Now().Add(3 * time.Second)
		for time.Now().Before(deadline) {
			_, err := state.c.ExecContext(context.Background(), "SELECT 1", nil)
			var coded interface{ Code() int }
			if errors.As(err, &coded) && coded.Code()&255 == 9 {
				state.observed.Store(true)
				return int64(1), nil
			}
			runtime.Gosched()
		}
		return nil, errors.New("original driver did not observe cancellation interrupt")
	}); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "original-cancel.db")
	db, err := sql.Open("sqlite", path+"?_pragma=busy_timeout(0)&_pragma=journal_mode(DELETE)")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	db.SetMaxOpenConns(1)
	if _, err := db.Exec("CREATE TABLE sample(id INTEGER PRIMARY KEY,value TEXT); INSERT INTO sample VALUES(1,'before')"); err != nil {
		t.Fatal(err)
	}
	owned, err := db.Conn(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	err = owned.Raw(func(raw any) error {
		state = &extCancelState{c: raw.(driver.ExecerContext), cancel: cancel}
		rows, err := raw.(driver.QueryerContext).QueryContext(ctx, "SELECT value,ext_original_cancel_rows_gate() FROM sample WHERE id=1", nil)
		if rows != nil {
			_ = rows.Close()
		}
		if !state.observed.Load() || rows != nil || !errors.Is(err, context.Canceled) {
			t.Fatalf("original query did not hit actual cancellation: observed=%v rows=%v err=%v", state.observed.Load(), rows != nil, err)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := owned.Close(); err != nil {
		t.Fatal(err)
	}
	db.SetConnMaxLifetime(time.Nanosecond)
	for i := 0; i < 3; i++ {
		_, err := db.Exec("UPDATE sample SET value='after' WHERE id=1")
		var coded interface{ Code() int }
		if !errors.As(err, &coded) || coded.Code()&255 != 5 {
			t.Fatalf("actual original single SELECT cancellation did not leave zombie BUSY at attempt %d: %v", i, err)
		}
	}
	t.Log("actual original modernc v1.30.0 single SELECT cancellation loses Rows; after lifetime rotation three fresh-connection atomic writes return SQLITE_BUSY")
}
