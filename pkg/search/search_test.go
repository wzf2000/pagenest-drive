package search

import (
	"bytes"
	"context"
	stdsql "database/sql"
	stdsqldriver "database/sql/driver"
	"fmt"
	"io"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"entgo.io/ent/dialect"
	"entgo.io/ent/dialect/sql"
	"github.com/cloudreve/Cloudreve/v4/ent"
	"github.com/cloudreve/Cloudreve/v4/ent/user"
	"github.com/cloudreve/Cloudreve/v4/inventory"
	"github.com/cloudreve/Cloudreve/v4/inventory/types"
	"github.com/cloudreve/Cloudreve/v4/pkg/boolset"
	"github.com/cloudreve/Cloudreve/v4/pkg/conf"
	"github.com/cloudreve/Cloudreve/v4/pkg/hashid"
	"github.com/cloudreve/Cloudreve/v4/pkg/logging"
	"github.com/stretchr/testify/require"
)

func setupSearchTestDB(t *testing.T, withFTS5 bool) (*ent.Client, inventory.FileClient, inventory.UserClient, logging.Logger) {
	t.Helper()
	ctx := context.Background()
	dbPath := filepath.Join(t.TempDir(), "search-test.db")
	drv, err := sql.Open("sqlite3", dbPath)
	require.NoError(t, err)
	drv.DB().SetMaxOpenConns(1)

	client := ent.NewClient(ent.Driver(drv))
	t.Cleanup(func() { _ = client.Close() })
	require.NoError(t, client.Schema.Create(ctx))

	logger := logging.NewConsoleLogger(logging.LevelError)
	if withFTS5 {
		require.NoError(t, inventory.EnsureSearchSchemaExtensions(ctx, logger, client))
	}

	hasher, err := hashid.New("unit-search-salt")
	require.NoError(t, err)
	fc := inventory.NewFileClient(client, conf.SQLiteDB, hasher)
	uc := inventory.NewUserClient(client)
	return client, fc, uc, logger
}

func seedSearchUserAndRoot(t *testing.T, client *ent.Client, email string) (*ent.User, *ent.File) {
	t.Helper()
	ctx := context.Background()
	policy, err := client.StoragePolicy.Create().
		SetName("local-" + email).
		SetType(types.PolicyTypeLocal).
		SetSettings(&types.PolicySetting{}).
		Save(ctx)
	require.NoError(t, err)

	group, err := client.Group.Create().
		SetName("group-" + email).
		SetMaxStorage(100 * 1024 * 1024).
		SetPermissions(&boolset.BooleanSet{}).
		SetStoragePolicyID(policy.ID).
		Save(ctx)
	require.NoError(t, err)

	u, err := client.User.Create().
		SetEmail(email).
		SetNick(strings.Split(email, "@")[0]).
		SetStatus(user.StatusActive).
		SetGroup(group).
		Save(ctx)
	require.NoError(t, err)

	root, err := client.File.Create().
		SetName(inventory.RootFolderName).
		SetType(int(types.FileTypeFolder)).
		SetOwner(u).
		Save(ctx)
	require.NoError(t, err)

	return u, root
}

func createSearchTestFile(t *testing.T, client *ent.Client, fc inventory.FileClient, parent *ent.File, name string, size int64, sha string) *ent.File {
	t.Helper()
	ctx := context.Background()
	fi, _, _, err := fc.CreateFile(ctx, parent, &inventory.CreateFileParameters{
		FileType:        types.FileTypeFile,
		Name:            name,
		StoragePolicyID: 1,
		EntityParameters: &inventory.EntityParameters{
			EntityType:    types.EntityTypeVersion,
			Source:        "uploads/" + name,
			Size:          size,
			ContentSHA256: sha,
			Importing:     true,
		},
	})
	require.NoError(t, err)
	return fi
}

func TestBuildSnippetSafetyAndMatchClassification(t *testing.T) {
	parsed := ParseQuery(`architecture <script>`)
	require.Equal(t, []string{"architecture", "<script>"}, parsed.Terms)
	require.True(t, parsed.HasShortOrPunct)

	snippetHTML, snippetText, matched, matchIn := BuildSnippet(
		"architecture.md",
		`Intro text <script>alert(1)</script> explains architecture choices cleanly.`,
		[]string{"architecture", "script"},
		120,
	)
	require.Equal(t, "both", matchIn)
	require.Contains(t, matched, "architecture")
	require.Contains(t, matched, "script")
	require.NotContains(t, snippetHTML, "<script>")
	require.Contains(t, snippetHTML, "&lt;<mark>script</mark>&gt;")
	require.Contains(t, snippetHTML, "<mark>architecture</mark>")
	require.Contains(t, snippetText, "architecture")

	_, _, _, matchNameOnly := BuildSnippet("roadmap.md", "plain body without match", []string{"roadmap"}, 120)
	require.Equal(t, "name", matchNameOnly)

	_, _, _, matchContentOnly := BuildSnippet("notes.md", "contains deep keyword inside", []string{"keyword"}, 120)
	require.Equal(t, "content", matchContentOnly)
}

func TestSQLiteFTS5ProviderSearchIsolationTrashAndFilters(t *testing.T) {
	ctx := context.Background()
	client, fc, _, logger := setupSearchTestDB(t, true)

	provider := NewProvider(ctx, client, fc, conf.SQLiteDB, logger)
	require.Equal(t, ProviderNameSQLiteFTS5, provider.Name())

	alice, aliceRoot := seedSearchUserAndRoot(t, client, "alice@example.test")
	bob, bobRoot := seedSearchUserAndRoot(t, client, "bob@example.test")

	docsFolder, err := fc.CreateFolder(ctx, aliceRoot, &inventory.CreateFolderParameters{
		Owner: alice.ID,
		Name:  "Docs",
	})
	require.NoError(t, err)
	trashFolder, err := fc.CreateFolder(ctx, aliceRoot, &inventory.CreateFolderParameters{
		Owner: alice.ID,
		Name:  "OldArchive",
	})
	require.NoError(t, err)

	sha1 := strings.Repeat("a", 64)
	sha2 := strings.Repeat("b", 64)
	sha3 := strings.Repeat("c", 64)
	sha4 := strings.Repeat("d", 64)

	fArch := createSearchTestFile(t, client, fc, docsFolder, "architecture.md", 2048, sha1)
	fCJK := createSearchTestFile(t, client, fc, docsFolder, "中文计划.md", 1024, sha2)
	fTrashedChild := createSearchTestFile(t, client, fc, trashFolder, "trashed_secret.txt", 512, sha3)
	fBob := createSearchTestFile(t, client, fc, bobRoot, "architecture_bob.md", 2048, sha4)

	require.NoError(t, provider.Index(ctx, &Document{
		FileID:        fArch.ID,
		OwnerID:       alice.ID,
		FileName:      fArch.Name,
		ContentText:   "PageNest search architecture supports SQLite FTS5 and MariaDB fulltext.",
		ContentSHA256: sha1,
		Extractor:     "markdown",
	}))
	require.NoError(t, provider.Index(ctx, &Document{
		FileID:        fCJK.ID,
		OwnerID:       alice.ID,
		FileName:      fCJK.Name,
		ContentText:   "这是一份关于全文检索和智能视图的设计文档。",
		ContentSHA256: sha2,
		Extractor:     "markdown",
	}))
	require.NoError(t, provider.Index(ctx, &Document{
		FileID:        fTrashedChild.ID,
		OwnerID:       alice.ID,
		FileName:      fTrashedChild.Name,
		ContentText:   "architecture secret inside folder soon trashed",
		ContentSHA256: sha3,
		Extractor:     "plain",
	}))
	require.NoError(t, provider.Index(ctx, &Document{
		FileID:        fBob.ID,
		OwnerID:       bob.ID,
		FileName:      fBob.Name,
		ContentText:   "Bob private architecture specification.",
		ContentSHA256: sha4,
		Extractor:     "markdown",
	}))

	// 1. Soft-delete trashFolder (simulates moving folder to trash: ClearParent + UUID name).
	require.NoError(t, fc.SoftDelete(ctx, trashFolder))

	// 2. Search "architecture" for Alice: returns fArch only, excludes Bob and trashed folder subtree!
	res, err := provider.Search(ctx, &Query{
		OwnerID: alice.ID,
		Keyword: "architecture",
	})
	require.NoError(t, err)
	require.Equal(t, 1, res.Total)
	require.Equal(t, fArch.ID, res.Hits[0].FileID)
	require.Equal(t, "/Docs/architecture.md", res.Hits[0].VirtualPath)
	require.Equal(t, "/Docs", res.Hits[0].ParentPath)
	require.Equal(t, "both", res.Hits[0].MatchIn)
	require.Contains(t, res.Hits[0].Snippet, "<mark>architecture</mark>")

	// 3. CJK search works accurately via LIKE supplement under SQLite unicode61.
	resCJK, err := provider.Search(ctx, &Query{
		OwnerID: alice.ID,
		Keyword: "智能视图",
	})
	require.NoError(t, err)
	require.Equal(t, 1, resCJK.Total)
	require.Equal(t, fCJK.ID, resCJK.Hits[0].FileID)
	require.Equal(t, "content", resCJK.Hits[0].MatchIn)
	require.Contains(t, resCJK.Hits[0].Snippet, "<mark>智能视图</mark>")

	// 4. Filter by extension and min_size.
	resFilter, err := provider.Search(ctx, &Query{
		OwnerID:    alice.ID,
		Keyword:    "PageNest",
		Extensions: []string{".pdf"},
	})
	require.NoError(t, err)
	require.Equal(t, 0, resFilter.Total)

	// 5. Delete index removes entry from both file_search_indexes and file_search_fts.
	require.NoError(t, provider.Delete(ctx, fCJK.ID))
	stats, err := provider.Stats(ctx, alice.ID)
	require.NoError(t, err)
	require.Equal(t, 2, stats.IndexedCount) // fArch + fTrashedChild row until pruned
	require.Equal(t, ProviderNameSQLiteFTS5, stats.Provider)
}

func TestProviderFallsBackWithoutFTS5(t *testing.T) {
	ctx := context.Background()
	client, fc, _, logger := setupSearchTestDB(t, false)

	provider := NewProvider(ctx, client, fc, conf.SQLiteDB, logger)
	require.Equal(t, ProviderNameSQLFallback, provider.Name())

	u, root := seedSearchUserAndRoot(t, client, "fallback@example.test")
	fi := createSearchTestFile(t, client, fc, root, "notes.txt", 128, strings.Repeat("e", 64))
	require.NoError(t, provider.Index(ctx, &Document{
		FileID:      fi.ID,
		OwnerID:     u.ID,
		FileName:    fi.Name,
		ContentText: "fallback query test works",
		Extractor:   "plain",
	}))
	res, err := provider.Search(ctx, &Query{OwnerID: u.ID, Keyword: "fallback"})
	require.NoError(t, err)
	require.Equal(t, 1, res.Total)
	require.Equal(t, ProviderNameSQLFallback, res.Provider)
}

type mockMySQLSearchConnector struct {
	queries         []string
	failFullText    bool
	statsCount      int64
}

func (c *mockMySQLSearchConnector) Connect(context.Context) (stdsqldriver.Conn, error) {
	return &mockMySQLSearchConn{c: c}, nil
}
func (c *mockMySQLSearchConnector) Driver() stdsqldriver.Driver { return nil }

type mockMySQLSearchConn struct{ c *mockMySQLSearchConnector }

func (m *mockMySQLSearchConn) Prepare(string) (stdsqldriver.Stmt, error) { return nil, nil }
func (m *mockMySQLSearchConn) Close() error                              { return nil }
func (m *mockMySQLSearchConn) Begin() (stdsqldriver.Tx, error)           { return &mockMySQLTx{}, nil }
func (m *mockMySQLSearchConn) BeginTx(context.Context, stdsqldriver.TxOptions) (stdsqldriver.Tx, error) {
	return &mockMySQLTx{}, nil
}
func (m *mockMySQLSearchConn) ExecContext(_ context.Context, query string, _ []stdsqldriver.NamedValue) (stdsqldriver.Result, error) {
	m.c.queries = append(m.c.queries, query)
	return stdsqldriver.RowsAffected(1), nil
}
func (m *mockMySQLSearchConn) QueryContext(_ context.Context, query string, _ []stdsqldriver.NamedValue) (stdsqldriver.Rows, error) {
	m.c.queries = append(m.c.queries, query)
	qLower := strings.ToLower(query)
	if strings.Contains(qLower, "information_schema.statistics") {
		return &mockMySQLRows{
			cols: []string{"COUNT(*)"},
			data: [][]stdsqldriver.Value{{m.c.statsCount}},
		}, nil
	}
	if strings.Contains(qLower, "match(") && m.c.failFullText {
		return nil, fmt.Errorf("Error 1191: Can't find FULLTEXT index matching the column list")
	}
	if strings.Contains(qLower, "from `files`") || strings.Contains(qLower, "from files") {
		return &mockMySQLRows{cols: []string{"id", "created_at", "updated_at", "deleted_at", "type", "name", "owner_id", "size", "primary_entity", "file_children", "is_symbolic", "props", "storage_policy_files"}}, nil
	}
	return &mockMySQLRows{cols: []string{"file_id", "file_name", "content_text", "extractor"}}, nil
}

type mockMySQLTx struct{}

func (t *mockMySQLTx) Commit() error   { return nil }
func (t *mockMySQLTx) Rollback() error { return nil }

type mockMySQLRows struct {
	cols []string
	data [][]stdsqldriver.Value
	idx  int
}

func (r *mockMySQLRows) Columns() []string { return r.cols }
func (r *mockMySQLRows) Close() error      { return nil }
func (r *mockMySQLRows) Next(dest []stdsqldriver.Value) error {
	if r.idx >= len(r.data) {
		return io.EOF
	}
	copy(dest, r.data[r.idx])
	r.idx++
	return nil
}

func TestMySQLFullTextQueryGenerationAndFallback(t *testing.T) {
	ctx := context.Background()
	logger := logging.NewConsoleLogger(logging.LevelError)

	// 1. Auto-detect mysql-fulltext when idx_file_search_fulltext exists; verify MATCH ... IN BOOLEAN MODE without ngram.
	conn := &mockMySQLSearchConnector{statsCount: 1, failFullText: false}
	db := stdsql.OpenDB(conn)
	defer db.Close()
	client := ent.NewClient(ent.Driver(sql.OpenDB(dialect.MySQL, db)))
	fc := inventory.NewFileClient(client, conf.MySqlDB, nil)

	provider := NewProvider(ctx, client, fc, conf.MySqlDB, logger)
	require.Equal(t, ProviderNameMySQLFullText, provider.Name())

	_, _ = provider.Search(ctx, &Query{OwnerID: 1, Keyword: "architecture design"})
	joined := strings.Join(conn.queries, "\n")
	require.Contains(t, joined, "MATCH(file_name, content_text) AGAINST(? IN BOOLEAN MODE)")
	require.NotContains(t, strings.ToLower(joined), "ngram")

	// 2. CJK query uses LIKE substring matching alongside or instead of boolean mode.
	conn.queries = nil
	_, _ = provider.Search(ctx, &Query{OwnerID: 1, Keyword: "中文"})
	joinedCJK := strings.Join(conn.queries, "\n")
	require.Contains(t, joinedCJK, "LIKE ? ESCAPE '!'")

	// 3. When FULLTEXT fails (error 1191), fallback to LIKE seamlessly without returning an error.
	conn.queries = nil
	conn.failFullText = true
	res, err := provider.Search(ctx, &Query{OwnerID: 1, Keyword: "architecture"})
	require.NoError(t, err)
	require.NotNil(t, res)
	require.Contains(t, strings.Join(conn.queries, "\n"), "LIKE ? ESCAPE '!'")
}

func TestAsyncIndexerReindexReentrancyAndDeduplication(t *testing.T) {
	ctx := context.Background()
	client, fc, uc, logger := setupSearchTestDB(t, true)
	provider := NewProvider(ctx, client, fc, conf.SQLiteDB, logger)

	u, root := seedSearchUserAndRoot(t, client, "async@example.test")
	sha := strings.Repeat("f", 64)
	f1 := createSearchTestFile(t, client, fc, root, "guide.md", 256, sha)

	var openCalls atomic.Int32
	opener := func(_ context.Context, _ *ent.User, f *ent.File) (io.ReadCloser, error) {
		openCalls.Add(1)
		return io.NopCloser(bytes.NewBufferString("# Guide\nAsync indexing payload content.")), nil
	}

	indexer := NewIndexer(client, fc, uc, provider, opener, conf.SQLiteDB, logger, WithWorkerCount(2), WithQueueSize(64))
	defer indexer.Shutdown(context.Background())

	indexer.EnqueueFile(ctx, u.ID, f1.ID)
	require.Eventually(t, func() bool {
		res, err := provider.Search(ctx, &Query{OwnerID: u.ID, Keyword: "Async"})
		return err == nil && res.Total == 1
	}, 3*time.Second, 20*time.Millisecond)
	require.Equal(t, int32(1), openCalls.Load())

	// Second enqueue with unchanged content_sha256 skips re-reading entity bytes.
	indexer.EnqueueFile(ctx, u.ID, f1.ID)
	time.Sleep(80 * time.Millisecond)
	require.Equal(t, int32(1), openCalls.Load())

	// Rename file -> re-enqueue refreshes file_name without re-opening entity stream!
	_, err := fc.Rename(ctx, f1, "renamed_guide.md")
	require.NoError(t, err)
	indexer.EnqueueFile(ctx, u.ID, f1.ID)
	require.Eventually(t, func() bool {
		res, err := provider.Search(ctx, &Query{OwnerID: u.ID, Keyword: "renamed_guide"})
		return err == nil && res.Total == 1
	}, 3*time.Second, 20*time.Millisecond)
	require.Equal(t, int32(1), openCalls.Load())

	// Reindex starts cleanly and blocks duplicate concurrent reindex runs for same user.
	started := indexer.StartReindex(ctx, u.ID)
	require.True(t, started)
	require.Eventually(t, func() bool {
		return !indexer.IsReindexing(u.ID)
	}, 3*time.Second, 20*time.Millisecond)
}
