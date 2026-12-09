package debug_test

import (
	"context"
	"database/sql"
	"fmt"
	"strings"
	"testing"

	"entgo.io/ent/dialect"
	entsql "entgo.io/ent/dialect/sql"
	"github.com/wzf2000/pagenest-drive/ent"
	_ "github.com/wzf2000/pagenest-drive/internal/sqlitecompat"
	"github.com/wzf2000/pagenest-drive/inventory/debug"
)

func TestQueryContextThroughDebugClient(t *testing.T) {
	db, err := sql.Open("ext_sqlite", ":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()

	var logs []string
	client := ent.NewClient(ent.Driver(debug.DebugWithContext(entsql.OpenDB(dialect.SQLite, db),
		func(_ context.Context, args ...any) { logs = append(logs, fmt.Sprint(args...)) })))
	ctx := context.Background()

	check := func(t *testing.T, ctx context.Context, client *ent.Client, logPrefix string, value int) {
		t.Helper()
		before := len(logs)
		rows, err := client.QueryContext(ctx, "SELECT ?", value)
		if err != nil {
			t.Fatalf("query through debug wrapper: %v", err)
		}
		defer rows.Close()
		if !rows.Next() {
			t.Fatalf("missing SQLite row: %v", rows.Err())
		}
		var got int
		if err := rows.Scan(&got); err != nil {
			t.Fatal(err)
		}
		if got != value || rows.Next() || rows.Err() != nil {
			t.Fatalf("unexpected SQLite result: value=%d, err=%v", got, rows.Err())
		}
		if logPrefix == "" {
			if len(logs) != before {
				t.Fatal("SkipDbLogging did not suppress the query log")
			}
		} else if len(logs) != before+1 || !strings.Contains(logs[before], logPrefix) {
			t.Fatalf("missing query log containing %q", logPrefix)
		}
	}

	t.Run("driver", func(t *testing.T) {
		check(t, ctx, client, "driver.QueryContext:", 29)
		check(t, context.WithValue(ctx, debug.SkipDbLogging{}, true), client, "", 30)
	})
	t.Run("transaction", func(t *testing.T) {
		tx, err := client.BeginTx(ctx, &sql.TxOptions{})
		if err != nil {
			t.Fatal(err)
		}
		defer tx.Rollback()
		check(t, ctx, tx.Client(), ").QueryContext:", 31)
		check(t, context.WithValue(ctx, debug.SkipDbLogging{}, true), tx.Client(), "", 32)
	})
}
