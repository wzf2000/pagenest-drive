package inventory

import (
	"context"
	stdsql "database/sql"
	"errors"
	"fmt"
	"net/url"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"entgo.io/ent/dialect"
	"entgo.io/ent/dialect/sql"
	"github.com/wzf2000/pagenest-drive/pkg/conf"
	"github.com/wzf2000/pagenest-drive/pkg/logging"
	"github.com/wzf2000/pagenest-drive/pkg/util"
)

const (
	defaultSQLiteBusyTimeoutMs = "5000"
	defaultSQLiteMmapSizeBytes = "268435456"
)

type sqliteDSNPlan struct {
	writerDSN  string
	readerDSN  string
	isMemory   bool
	isReadOnly bool
	splitPools bool
}

func openSQLiteDialectDriver(l logging.Logger, dbConfig *conf.Database) (dialect.Driver, error) {
	rawTarget := dbConfig.DatabaseURL
	if rawTarget != "" {
		l.Info("Connect to database with connection string %q.", rawTarget)
	} else {
		trimmedFile := strings.TrimSpace(dbConfig.DBFile)
		if strings.EqualFold(trimmedFile, ":memory:") {
			rawTarget = ":memory:"
		} else {
			rawTarget = util.RelativePath(dbConfig.DBFile)
		}
		l.Info("Connect to SQLite database %q.", rawTarget)
	}

	plan, err := buildSQLiteDSNPlan(rawTarget)
	if err != nil {
		return nil, err
	}

	writer, err := sql.Open("sqlite3", plan.writerDSN)
	if err != nil {
		return nil, fmt.Errorf("failed to open sqlite database: %w", err)
	}

	writerDB := writer.DB()
	if plan.isReadOnly {
		readerConns := sqliteReaderPoolSize()
		writerDB.SetMaxIdleConns(readerConns)
		writerDB.SetMaxOpenConns(readerConns)
		writerDB.SetConnMaxLifetime(5 * time.Minute)
		return writer, nil
	}

	if plan.isMemory || !plan.splitPools {
		writerDB.SetMaxIdleConns(1)
		writerDB.SetMaxOpenConns(1)
		if plan.isMemory {
			writerDB.SetConnMaxLifetime(0)
		} else {
			writerDB.SetConnMaxLifetime(5 * time.Minute)
		}
		return writer, nil
	}

	writerDB.SetMaxIdleConns(1)
	writerDB.SetMaxOpenConns(1)
	writerDB.SetConnMaxLifetime(0)

	reader, err := sql.Open("sqlite3", plan.readerDSN)
	if err != nil {
		_ = writer.Close()
		return nil, fmt.Errorf("failed to open sqlite reader pool: %w", err)
	}

	readerConns := sqliteReaderPoolSize()
	readerDB := reader.DB()
	readerDB.SetMaxIdleConns(readerConns)
	readerDB.SetMaxOpenConns(readerConns)
	readerDB.SetConnMaxLifetime(5 * time.Minute)

	return &sqliteSplitDriver{
		writer: writer,
		reader: reader,
	}, nil
}

func sqliteReaderPoolSize() int {
	n := runtime.NumCPU()
	if n < 4 {
		return 4
	}
	return n
}

func buildSQLiteDSNPlan(rawTarget string) (*sqliteDSNPlan, error) {
	trimmed := strings.TrimSpace(rawTarget)
	lower := strings.ToLower(trimmed)

	if strings.EqualFold(trimmed, ":memory:") || strings.Contains(lower, ":memory:") {
		return &sqliteDSNPlan{
			writerDSN: rawTarget,
			isMemory:  true,
		}, nil
	}

	parsed, err := parseSQLiteURI(rawTarget)
	if err != nil {
		return &sqliteDSNPlan{
			writerDSN:  rawTarget,
			splitPools: false,
		}, nil
	}

	query := parsed.Query()
	if strings.EqualFold(query.Get("mode"), "memory") {
		return &sqliteDSNPlan{
			writerDSN: rawTarget,
			isMemory:  true,
		}, nil
	}
	if strings.EqualFold(query.Get("mode"), "ro") {
		return &sqliteDSNPlan{
			writerDSN:  rawTarget,
			isReadOnly: true,
		}, nil
	}

	existingPragmas := extractSQLitePragmaMap(query["_pragma"])
	explicitJournalMode, hasJournalMode := existingPragmas["journal_mode"]
	splitPools := !hasJournalMode || strings.EqualFold(explicitJournalMode, "wal")

	writerQuery := cloneValues(query)
	appendDefaultPragma(writerQuery, existingPragmas, "journal_mode", "WAL")
	appendDefaultPragma(writerQuery, existingPragmas, "synchronous", "NORMAL")
	appendDefaultPragma(writerQuery, existingPragmas, "busy_timeout", defaultSQLiteBusyTimeoutMs)
	appendDefaultPragma(writerQuery, existingPragmas, "mmap_size", defaultSQLiteMmapSizeBytes)
	if writerQuery.Get("_txlock") == "" {
		writerQuery.Set("_txlock", "immediate")
	}

	writerURL := *parsed
	writerURL.RawQuery = writerQuery.Encode()

	readerQuery := cloneValues(query)
	appendDefaultPragma(readerQuery, existingPragmas, "journal_mode", "WAL")
	appendDefaultPragma(readerQuery, existingPragmas, "synchronous", "NORMAL")
	appendDefaultPragma(readerQuery, existingPragmas, "busy_timeout", defaultSQLiteBusyTimeoutMs)
	appendDefaultPragma(readerQuery, existingPragmas, "mmap_size", defaultSQLiteMmapSizeBytes)
	appendDefaultPragma(readerQuery, existingPragmas, "query_only", "ON")

	readerURL := *parsed
	readerURL.RawQuery = readerQuery.Encode()

	return &sqliteDSNPlan{
		writerDSN:  writerURL.String(),
		readerDSN:  readerURL.String(),
		splitPools: splitPools,
	}, nil
}

func parseSQLiteURI(rawTarget string) (*url.URL, error) {
	lower := strings.ToLower(rawTarget)
	if strings.HasPrefix(lower, "file:") {
		return url.Parse(rawTarget)
	}
	pathPart := rawTarget
	rawQuery := ""
	if idx := strings.IndexByte(rawTarget, '?'); idx >= 0 {
		pathPart = rawTarget[:idx]
		rawQuery = rawTarget[idx+1:]
	}
	slashPath := filepath.ToSlash(pathPart)
	escapedOpaque := escapeSQLiteOpaquePath(slashPath)
	return &url.URL{
		Scheme:   "file",
		Opaque:   escapedOpaque,
		RawQuery: rawQuery,
	}, nil
}

func escapeSQLiteOpaquePath(p string) string {
	r := strings.NewReplacer(
		"%", "%25",
		"?", "%3F",
		"#", "%23",
	)
	return r.Replace(p)
}

func extractSQLitePragmaMap(values []string) map[string]string {
	res := make(map[string]string, len(values))
	for _, entry := range values {
		name, val := parsePragmaNameValue(entry)
		if name != "" {
			res[name] = val
		}
	}
	return res
}

func parsePragmaNameValue(entry string) (string, string) {
	s := strings.TrimSpace(entry)
	if s == "" {
		return "", ""
	}
	if idx := strings.IndexByte(s, '('); idx > 0 && strings.HasSuffix(s, ")") {
		name := strings.ToLower(strings.TrimSpace(s[:idx]))
		val := strings.TrimSpace(s[idx+1 : len(s)-1])
		return name, val
	}
	if idx := strings.IndexByte(s, '='); idx > 0 {
		name := strings.ToLower(strings.TrimSpace(s[:idx]))
		val := strings.TrimSpace(s[idx+1:])
		return name, val
	}
	return strings.ToLower(s), ""
}

func appendDefaultPragma(q url.Values, existing map[string]string, name, val string) {
	if _, ok := existing[strings.ToLower(name)]; ok {
		return
	}
	q.Add("_pragma", fmt.Sprintf("%s(%s)", name, val))
}

func cloneValues(src url.Values) url.Values {
	dst := make(url.Values, len(src))
	for k, vs := range src {
		cp := make([]string, len(vs))
		copy(cp, vs)
		dst[k] = cp
	}
	return dst
}

// sqliteSplitDriver routes write statements and read-write transactions to a
// single-connection writer pool while serving read-only SELECT queries from a
// concurrent WAL reader pool.
type sqliteSplitDriver struct {
	writer *sql.Driver
	reader *sql.Driver
}

func (d *sqliteSplitDriver) Dialect() string {
	return d.writer.Dialect()
}

func (d *sqliteSplitDriver) Exec(ctx context.Context, query string, args, v any) error {
	return d.writer.Exec(ctx, query, args, v)
}

func (d *sqliteSplitDriver) ExecContext(ctx context.Context, query string, args ...any) (stdsql.Result, error) {
	return d.writer.ExecContext(ctx, query, args...)
}

func (d *sqliteSplitDriver) Query(ctx context.Context, query string, args, v any) error {
	if isReadOnlySQLiteQuery(query) {
		return d.reader.Query(ctx, query, args, v)
	}
	// Ent executes INSERT/UPDATE/DELETE ... RETURNING through drv.Query; route any
	// non-SELECT statement (including write CTEs and PRAGMAs) to the writer pool.
	return d.writer.Query(ctx, query, args, v)
}

func (d *sqliteSplitDriver) QueryContext(ctx context.Context, query string, args ...any) (*stdsql.Rows, error) {
	if isReadOnlySQLiteQuery(query) {
		return d.reader.QueryContext(ctx, query, args...)
	}
	return d.writer.QueryContext(ctx, query, args...)
}

func (d *sqliteSplitDriver) Tx(ctx context.Context) (dialect.Tx, error) {
	return d.writer.Tx(ctx)
}

func (d *sqliteSplitDriver) BeginTx(ctx context.Context, opts *sql.TxOptions) (dialect.Tx, error) {
	if opts != nil && opts.ReadOnly {
		return d.reader.BeginTx(ctx, opts)
	}
	return d.writer.BeginTx(ctx, opts)
}

func (d *sqliteSplitDriver) Close() error {
	return errors.Join(d.reader.Close(), d.writer.Close())
}

func (d *sqliteSplitDriver) WriterDB() *stdsql.DB {
	return d.writer.DB()
}

func (d *sqliteSplitDriver) ReaderDB() *stdsql.DB {
	return d.reader.DB()
}

func isReadOnlySQLiteQuery(query string) bool {
	s := skipLeadingSQLComments(query)
	if len(s) == 0 {
		return false
	}
	upperPrefix := strings.ToUpper(s)
	if hasKeywordPrefix(upperPrefix, "SELECT") {
		return true
	}
	if hasKeywordPrefix(upperPrefix, "EXPLAIN") {
		return true
	}
	return false
}

func skipLeadingSQLComments(s string) string {
	for {
		s = strings.TrimSpace(s)
		switch {
		case strings.HasPrefix(s, "--"):
			if nl := strings.IndexByte(s, '\n'); nl >= 0 {
				s = s[nl+1:]
				continue
			}
			return ""
		case strings.HasPrefix(s, "/*"):
			if end := strings.Index(s, "*/"); end >= 0 {
				s = s[end+2:]
				continue
			}
			return ""
		default:
			return s
		}
	}
}

func hasKeywordPrefix(upper, keyword string) bool {
	if !strings.HasPrefix(upper, keyword) {
		return false
	}
	if len(upper) == len(keyword) {
		return true
	}
	next := upper[len(keyword)]
	return next == ' ' || next == '\t' || next == '\n' || next == '\r' || next == '(' || next == '*'
}
