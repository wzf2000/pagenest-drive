package inventory

import (
	"context"
	stdsql "database/sql"
	"fmt"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/cloudreve/Cloudreve/v4/ent/group"
	"github.com/cloudreve/Cloudreve/v4/ent/user"
	"github.com/cloudreve/Cloudreve/v4/pkg/cache"
	"github.com/cloudreve/Cloudreve/v4/pkg/conf"
	"github.com/cloudreve/Cloudreve/v4/pkg/logging"
	"github.com/stretchr/testify/require"
)

func TestFileSQLiteDefaultWALPragmasAndSplitPools(t *testing.T) {
	ctx := context.Background()
	dbPath := filepath.Join(t.TempDir(), "wal-concurrent.db")
	logger := logging.NewConsoleLogger(logging.LevelError)
	cfg := extSQLiteConfig{database: conf.Database{Type: conf.SQLiteDB, DBFile: dbPath}}

	client, err := NewRawEntClient(logger, cfg)
	require.NoError(t, err)
	defer client.Close()

	kv := cache.NewMemoStore("", nil)
	client, err = InitializeDBClient(logger, client, kv, "4.3.0")
	require.NoError(t, err)

	var journalMode string
	require.NoError(t, scanSingleString(ctx, client, `PRAGMA journal_mode`, &journalMode))
	require.Equal(t, "wal", strings.ToLower(journalMode))

	var syncMode int
	require.NoError(t, scanSingleInt(ctx, client, `PRAGMA synchronous`, &syncMode))
	require.Equal(t, 1, syncMode) // 1 == NORMAL

	var busyTimeout int
	require.NoError(t, scanSingleInt(ctx, client, `PRAGMA busy_timeout`, &busyTimeout))
	require.Equal(t, 5000, busyTimeout)

	var mmapSize int64
	require.NoError(t, scanSingleInt64(ctx, client, `PRAGMA mmap_size`, &mmapSize))
	require.Equal(t, int64(268435456), mmapSize)

	var fkEnabled int
	require.NoError(t, scanSingleInt(ctx, client, `PRAGMA foreign_keys`, &fkEnabled))
	require.Equal(t, 1, fkEnabled)

	// Verify split writer/reader pool configuration.
	drv, err := openSQLiteDialectDriver(logger, cfg.Database())
	require.NoError(t, err)
	defer drv.Close()
	splitDrv, ok := drv.(*sqliteSplitDriver)
	require.True(t, ok, "file-backed RW SQLite should use split read/write driver")
	require.Equal(t, 1, splitDrv.WriterDB().Stats().MaxOpenConnections)
	require.GreaterOrEqual(t, splitDrv.ReaderDB().Stats().MaxOpenConnections, 4)

	// Reader connections must enforce query_only=ON.
	_, err = splitDrv.ReaderDB().ExecContext(ctx, `CREATE TABLE should_fail_ro (id INT)`)
	require.Error(t, err)

	// Concurrent readers + sequential writers without SQLITE_BUSY.
	g, err := client.Group.Query().First(ctx)
	require.NoError(t, err)

	const numWriters = 12
	const numReaders = 8
	var wg sync.WaitGroup
	errCh := make(chan error, 64)

	for r := 0; r < numReaders; r++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := 0; i < 30; i++ {
				if _, err := client.User.Query().Where(user.DeletedAtIsNil()).Count(ctx); err != nil {
					errCh <- fmt.Errorf("concurrent reader error: %w", err)
					return
				}
			}
		}()
	}

	for w := 0; w < numWriters; w++ {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			tx, err := client.Tx(ctx)
			if err != nil {
				errCh <- fmt.Errorf("tx begin error: %w", err)
				return
			}
			_, err = tx.User.Create().
				SetEmail(fmt.Sprintf("concurrent-%d@example.com", idx)).
				SetNick(fmt.Sprintf("user-%d", idx)).
				SetPassword("hash").
				SetStatus(user.StatusActive).
				SetGroupID(g.ID).
				Save(ctx)
			if err != nil {
				_ = tx.Rollback()
				errCh <- fmt.Errorf("tx insert error: %w", err)
				return
			}
			if err := tx.Commit(); err != nil {
				errCh <- fmt.Errorf("tx commit error: %w", err)
			}
		}(w)
	}

	wg.Wait()
	close(errCh)
	for e := range errCh {
		require.NoError(t, e)
	}

	totalUsers, err := client.User.Query().Where(user.EmailHasPrefix("concurrent-")).Count(ctx)
	require.NoError(t, err)
	require.Equal(t, numWriters, totalUsers)
}

func TestMemoryAndExplicitPragmaSQLitePreserved(t *testing.T) {
	ctx := context.Background()
	logger := logging.NewConsoleLogger(logging.LevelError)

	// In-memory SQLite must remain single-pool and functional across schema + tx.
	memCfg := extSQLiteConfig{database: conf.Database{Type: conf.SQLiteDB, DBFile: ":memory:"}}
	memClient, err := NewRawEntClient(logger, memCfg)
	require.NoError(t, err)
	defer memClient.Close()

	memDrv, err := openSQLiteDialectDriver(logger, memCfg.Database())
	require.NoError(t, err)
	_, isSplit := memDrv.(*sqliteSplitDriver)
	require.False(t, isSplit, ":memory: SQLite must not split writer/reader pools")
	require.NoError(t, memDrv.Close())

	memClient, err = InitializeDBClient(logger, memClient, cache.NewMemoStore("", nil), "4.3.0")
	require.NoError(t, err)

	g, err := memClient.Group.Query().Order(group.ByID()).First(ctx)
	require.NoError(t, err)
	u, err := memClient.User.Create().
		SetEmail("memory@example.test").
		SetNick("memory-user").
		SetPassword("hash").
		SetStatus(user.StatusActive).
		SetGroupID(g.ID).
		Save(ctx)
	require.NoError(t, err)
	require.Equal(t, "memory@example.test", u.Email)

	// Explicit journal_mode(DELETE) & busy_timeout(0) in DatabaseURL must not be overwritten.
	explicitPath := filepath.Join(t.TempDir(), "explicit-delete.db")
	urlCfg := extSQLiteConfig{
		database: conf.Database{
			Type:        conf.SQLiteDB,
			DatabaseURL: "file:" + explicitPath + "?_pragma=journal_mode(DELETE)&_pragma=busy_timeout(0)",
		},
	}
	explicitClient, err := NewRawEntClient(logger, urlCfg)
	require.NoError(t, err)
	defer explicitClient.Close()

	explicitDrv, err := openSQLiteDialectDriver(logger, urlCfg.Database())
	require.NoError(t, err)
	_, isSplit = explicitDrv.(*sqliteSplitDriver)
	require.False(t, isSplit, "non-WAL explicit journal_mode should keep single pool")
	require.NoError(t, explicitDrv.Close())

	var jm string
	require.NoError(t, scanSingleString(ctx, explicitClient, `PRAGMA journal_mode`, &jm))
	require.Equal(t, "delete", strings.ToLower(jm))

	var bt int
	require.NoError(t, scanSingleInt(ctx, explicitClient, `PRAGMA busy_timeout`, &bt))
	require.Equal(t, 0, bt)
}

func scanSingleInt(ctx context.Context, client interface {
	QueryContext(context.Context, string, ...any) (*stdsql.Rows, error)
}, query string, dst *int, args ...any) error {
	rows, err := client.QueryContext(ctx, query, args...)
	if err != nil {
		return err
	}
	defer rows.Close()
	if !rows.Next() {
		return stdsql.ErrNoRows
	}
	return rows.Scan(dst)
}

func scanSingleInt64(ctx context.Context, client interface {
	QueryContext(context.Context, string, ...any) (*stdsql.Rows, error)
}, query string, dst *int64, args ...any) error {
	rows, err := client.QueryContext(ctx, query, args...)
	if err != nil {
		return err
	}
	defer rows.Close()
	if !rows.Next() {
		return stdsql.ErrNoRows
	}
	return rows.Scan(dst)
}
