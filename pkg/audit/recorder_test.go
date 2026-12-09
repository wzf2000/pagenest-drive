package audit

import (
	"context"
	stdsql "database/sql"
	"sync"
	"testing"
	"time"

	"entgo.io/ent/dialect/sql"
	"github.com/wzf2000/pagenest-drive/ent"
	"github.com/wzf2000/pagenest-drive/ent/auditlog"
	"github.com/wzf2000/pagenest-drive/inventory"
	"github.com/wzf2000/pagenest-drive/pkg/auth/requestinfo"
	"github.com/wzf2000/pagenest-drive/pkg/logging"
	"github.com/stretchr/testify/require"
)

func openAuditTestClient(t *testing.T) *ent.Client {
	t.Helper()
	db, err := stdsql.Open("sqlite3", ":memory:")
	require.NoError(t, err)
	db.SetMaxOpenConns(1)
	t.Cleanup(func() { _ = db.Close() })

	client := ent.NewClient(ent.Driver(sql.OpenDB("sqlite3", db)))
	require.NoError(t, client.Schema.Create(context.Background()))
	return client
}

func TestAsyncAuditRecorderFlushAndContextEnrichment(t *testing.T) {
	client := openAuditTestClient(t)
	auditClient := inventory.NewAuditLogClient(client)
	rec := NewRecorder(auditClient, logging.NewConsoleLogger(logging.LevelError), 128)

	u := &ent.User{ID: 7, Email: "alice@example.test"}
	ctx := context.WithValue(context.Background(), inventory.UserCtx{}, u)
	ctx = context.WithValue(ctx, requestinfo.RequestInfoCtx{}, &requestinfo.RequestInfo{
		IP:        "198.51.100.12",
		UserAgent: "PageNest-Test/1.0",
	})

	var wg sync.WaitGroup
	for i := 0; i < 20; i++ {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			rec.Record(ctx, Entry{
				Category:   "share",
				Action:     "share.create",
				TargetType: "share",
				TargetID:   "shr_1",
				TargetName: "notes.md",
				Details:    map[string]any{"idx": idx},
			})
		}(i)
	}
	wg.Wait()

	require.NoError(t, rec.Flush(context.Background()))
	require.Equal(t, uint64(0), rec.Dropped())

	items, page, err := auditClient.List(context.Background(), &inventory.ListAuditLogArgs{
		Category: "share",
		Page:     1,
		PageSize: 50,
	})
	require.NoError(t, err)
	require.Equal(t, 20, page.TotalItems)
	require.Len(t, items, 20)
	require.NotNil(t, items[0].ActorUserID)
	require.Equal(t, 7, *items[0].ActorUserID)
	require.Equal(t, "alice@example.test", items[0].ActorEmail)
	require.Equal(t, "198.51.100.12", items[0].IPAddress)
	require.Equal(t, auditlog.OutcomeSuccess, items[0].Outcome)

	shutdownCtx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	rec.Shutdown(shutdownCtx)
	// Recording after shutdown must remain a safe no-op.
	rec.Record(ctx, Entry{Category: "auth", Action: "auth.login"})
}
