package search

import (
	"context"
	stdsql "database/sql"
	"fmt"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"entgo.io/ent/dialect"
	"entgo.io/ent/dialect/sql"
	"github.com/wzf2000/pagenest-drive/ent"
	"github.com/wzf2000/pagenest-drive/ent/file"
	"github.com/wzf2000/pagenest-drive/ent/filesearchindex"
	"github.com/wzf2000/pagenest-drive/ent/metadata"
	"github.com/wzf2000/pagenest-drive/inventory"
	"github.com/wzf2000/pagenest-drive/inventory/types"
	"github.com/wzf2000/pagenest-drive/pkg/conf"
	"github.com/wzf2000/pagenest-drive/pkg/logging"
	"github.com/wzf2000/pagenest-drive/pkg/pat"
	"github.com/samber/lo"
)

const (
	ProviderNameSQLiteFTS5    = "sqlite-fts5"
	ProviderNameMySQLFullText = "mysql-fulltext"
	ProviderNameSQLFallback   = "sql-fallback"

	maxCandidateLimit = 500
	defaultPageSize   = 20
	maxPageSize       = 100
)

type indexCandidate struct {
	FileID      int
	FileName    string
	ContentText string
	Extractor   string
	Score       float64
}

type baseSQLProvider struct {
	client      *ent.Client
	indexClient inventory.FileSearchIndexClient
	fileClient  inventory.FileClient
	logger      logging.Logger
	maxSQLParam int
}

func newBaseSQLProvider(client *ent.Client, fileClient inventory.FileClient, dbType conf.DBType, logger logging.Logger) baseSQLProvider {
	maxParam := 32000
	if dbType == conf.PostgresDB {
		maxParam = 34000
	}
	return baseSQLProvider{
		client:      client,
		indexClient: inventory.NewFileSearchIndexClient(client, dbType),
		fileClient:  fileClient,
		logger:      logger,
		maxSQLParam: maxParam,
	}
}

// NewProvider auto-detects the best SearchProvider supported by the active database connection.
func NewProvider(ctx context.Context, client *ent.Client, fileClient inventory.FileClient, dbType conf.DBType, logger logging.Logger) SearchProvider {
	base := newBaseSQLProvider(client, fileClient, dbType, logger)
	switch client.Dialect() {
	case dialect.SQLite:
		if sqliteFTS5Available(ctx, client) {
			return &sqliteFTS5Provider{baseSQLProvider: base}
		}
		return &sqlFallbackProvider{baseSQLProvider: base}
	case dialect.MySQL:
		if mysqlFullTextAvailable(ctx, client) {
			return &mysqlFullTextProvider{baseSQLProvider: base}
		}
		return &sqlFallbackProvider{baseSQLProvider: base}
	default:
		return &sqlFallbackProvider{baseSQLProvider: base}
	}
}

// NewSQLiteFTS5Provider explicitly constructs the SQLite FTS5 search provider.
func NewSQLiteFTS5Provider(client *ent.Client, fileClient inventory.FileClient, logger logging.Logger) SearchProvider {
	return &sqliteFTS5Provider{
		baseSQLProvider: newBaseSQLProvider(client, fileClient, conf.SQLiteDB, logger),
	}
}

// NewMySQLFullTextProvider explicitly constructs the MariaDB/MySQL FULLTEXT search provider.
func NewMySQLFullTextProvider(client *ent.Client, fileClient inventory.FileClient, logger logging.Logger) SearchProvider {
	return &mysqlFullTextProvider{
		baseSQLProvider: newBaseSQLProvider(client, fileClient, conf.MySqlDB, logger),
	}
}

// NewSQLFallbackProvider constructs a dialect-neutral SQL LIKE search provider.
func NewSQLFallbackProvider(client *ent.Client, fileClient inventory.FileClient, dbType conf.DBType, logger logging.Logger) SearchProvider {
	return &sqlFallbackProvider{
		baseSQLProvider: newBaseSQLProvider(client, fileClient, dbType, logger),
	}
}

func sqliteFTS5Available(ctx context.Context, client *ent.Client) bool {
	rows, err := client.QueryContext(ctx, `SELECT 1 FROM `+inventory.SQLiteFTS5TableName+` LIMIT 0`)
	if err != nil {
		return false
	}
	_ = rows.Close()
	return true
}

func mysqlFullTextAvailable(ctx context.Context, client *ent.Client) bool {
	rows, err := client.QueryContext(
		ctx,
		`SELECT COUNT(*) FROM information_schema.STATISTICS WHERE TABLE_SCHEMA = DATABASE() AND TABLE_NAME = 'file_search_indexes' AND INDEX_NAME = ?`,
		inventory.MySQLFullTextIndexName,
	)
	if err != nil {
		return false
	}
	defer rows.Close()
	if !rows.Next() {
		return false
	}
	var count int
	if err := rows.Scan(&count); err != nil {
		return false
	}
	return count > 0
}

// ==================== SQLite FTS5 Provider ====================

type sqliteFTS5Provider struct {
	baseSQLProvider
}

func (p *sqliteFTS5Provider) Name() string {
	return ProviderNameSQLiteFTS5
}

func (p *sqliteFTS5Provider) Index(ctx context.Context, doc *Document) error {
	if doc == nil || doc.FileID <= 0 || doc.OwnerID <= 0 {
		return fmt.Errorf("invalid search document")
	}
	if err := p.indexClient.Upsert(ctx, &inventory.UpsertFileSearchIndexParams{
		FileID:        doc.FileID,
		OwnerID:       doc.OwnerID,
		FileName:      doc.FileName,
		ContentText:   doc.ContentText,
		ContentSHA256: doc.ContentSHA256,
		Extractor:     doc.Extractor,
		IndexedAt:     doc.IndexedAt,
	}); err != nil {
		return err
	}

	if _, err := p.client.ExecContext(ctx, `DELETE FROM file_search_fts WHERE file_id = ?`, doc.FileID); err != nil {
		if p.logger != nil {
			p.logger.Warning("Search: failed to clean fts5 row for file %d: %s", doc.FileID, err)
		}
		return nil
	}
	if _, err := p.client.ExecContext(
		ctx,
		`INSERT INTO file_search_fts (file_id, owner_id, file_name, content_text) VALUES (?, ?, ?, ?)`,
		doc.FileID, doc.OwnerID, doc.FileName, doc.ContentText,
	); err != nil && p.logger != nil {
		p.logger.Warning("Search: failed to insert fts5 row for file %d: %s", doc.FileID, err)
	}
	return nil
}

func (p *sqliteFTS5Provider) Delete(ctx context.Context, fileID int) error {
	if fileID <= 0 {
		return nil
	}
	if err := p.indexClient.DeleteByFileIDs(ctx, fileID); err != nil {
		return err
	}
	if _, err := p.client.ExecContext(ctx, `DELETE FROM file_search_fts WHERE file_id = ?`, fileID); err != nil && p.logger != nil {
		p.logger.Warning("Search: failed to delete fts5 row for file %d: %s", fileID, err)
	}
	return nil
}

func (p *sqliteFTS5Provider) Stats(ctx context.Context, ownerID int) (*Stats, error) {
	return p.baseStats(ctx, ownerID, p.Name())
}

func (p *sqliteFTS5Provider) Search(ctx context.Context, query *Query) (*Result, error) {
	return p.executeSearch(ctx, query, p.Name(), func(ctx context.Context, ownerID int, parsed ParsedQuery) ([]indexCandidate, error) {
		if !parsed.HasCJK && !parsed.HasShortOrPunct && len(parsed.FTSSafeTokens) > 0 {
			ftsExpr := buildSQLiteFTS5Query(parsed.FTSSafeTokens)
			cands, err := p.querySQLiteFTS5(ctx, ownerID, ftsExpr)
			if err == nil && len(cands) > 0 {
				return cands, nil
			}
			if err != nil && p.logger != nil {
				p.logger.Debug("Search: sqlite fts5 query fallback to LIKE: %s", err)
			}
		}
		return p.queryIndexTableLike(ctx, ownerID, parsed.Terms)
	})
}

func buildSQLiteFTS5Query(tokens []string) string {
	quoted := make([]string, 0, len(tokens))
	for _, tok := range tokens {
		safe := strings.ReplaceAll(tok, `"`, `""`)
		quoted = append(quoted, `"`+safe+`"*`)
	}
	return strings.Join(quoted, " ")
}

func (p *sqliteFTS5Provider) querySQLiteFTS5(ctx context.Context, ownerID int, matchExpr string) ([]indexCandidate, error) {
	rows, err := p.client.QueryContext(
		ctx,
		`SELECT file_id, bm25(file_search_fts, 2.0, 1.0) AS rank
		 FROM file_search_fts
		 WHERE owner_id = ? AND file_search_fts MATCH ?
		 ORDER BY rank ASC
		 LIMIT ?`,
		ownerID, matchExpr, maxCandidateLimit,
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	type rankEntry struct {
		fileID int
		score  float64
	}
	var ranked []rankEntry
	fileIDs := make([]int, 0)
	for rows.Next() {
		var fid int
		var bm25Rank float64
		if err := rows.Scan(&fid, &bm25Rank); err != nil {
			return nil, err
		}
		// SQLite bm25() returns negative scores where more negative = better match.
		ranked = append(ranked, rankEntry{fileID: fid, score: -bm25Rank})
		fileIDs = append(fileIDs, fid)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	if len(fileIDs) == 0 {
		return nil, nil
	}

	indexRows, err := p.loadIndexRowsByFileIDs(ctx, ownerID, fileIDs)
	if err != nil {
		return nil, err
	}

	out := make([]indexCandidate, 0, len(ranked))
	for _, r := range ranked {
		row, ok := indexRows[r.fileID]
		if !ok {
			continue
		}
		out = append(out, indexCandidate{
			FileID:      row.FileID,
			FileName:    row.FileName,
			ContentText: row.ContentText,
			Extractor:   row.Extractor,
			Score:       r.score,
		})
	}
	return out, nil
}

// ==================== MariaDB / MySQL FULLTEXT Provider ====================

type mysqlFullTextProvider struct {
	baseSQLProvider
}

func (p *mysqlFullTextProvider) Name() string {
	return ProviderNameMySQLFullText
}

func (p *mysqlFullTextProvider) Index(ctx context.Context, doc *Document) error {
	if doc == nil || doc.FileID <= 0 || doc.OwnerID <= 0 {
		return fmt.Errorf("invalid search document")
	}
	return p.indexClient.Upsert(ctx, &inventory.UpsertFileSearchIndexParams{
		FileID:        doc.FileID,
		OwnerID:       doc.OwnerID,
		FileName:      doc.FileName,
		ContentText:   doc.ContentText,
		ContentSHA256: doc.ContentSHA256,
		Extractor:     doc.Extractor,
		IndexedAt:     doc.IndexedAt,
	})
}

func (p *mysqlFullTextProvider) Delete(ctx context.Context, fileID int) error {
	if fileID <= 0 {
		return nil
	}
	return p.indexClient.DeleteByFileIDs(ctx, fileID)
}

func (p *mysqlFullTextProvider) Stats(ctx context.Context, ownerID int) (*Stats, error) {
	return p.baseStats(ctx, ownerID, p.Name())
}

func (p *mysqlFullTextProvider) Search(ctx context.Context, query *Query) (*Result, error) {
	return p.executeSearch(ctx, query, p.Name(), func(ctx context.Context, ownerID int, parsed ParsedQuery) ([]indexCandidate, error) {
		longLatin := make([]string, 0, len(parsed.FTSSafeTokens))
		for _, tok := range parsed.FTSSafeTokens {
			if len(tok) >= 3 {
				longLatin = append(longLatin, tok)
			}
		}

		// Use InnoDB FULLTEXT boolean mode for Latin words >= 3 chars; combine/fallback with LIKE
		// when CJK characters, short terms (<3 chars), punctuation, or stopword misses are involved.
		if !parsed.HasCJK && !parsed.HasShortOrPunct && len(longLatin) > 0 {
			booleanExpr := buildMySQLBooleanQuery(longLatin)
			cands, err := p.queryMySQLFullText(ctx, ownerID, booleanExpr, nil)
			if err == nil && len(cands) > 0 {
				return cands, nil
			}
			if err != nil && p.logger != nil {
				p.logger.Debug("Search: mysql fulltext query fallback to LIKE: %s", err)
			}
		}

		if len(longLatin) > 0 && (parsed.HasCJK || parsed.HasShortOrPunct) {
			booleanExpr := buildMySQLBooleanQuery(longLatin)
			cands, err := p.queryMySQLFullText(ctx, ownerID, booleanExpr, parsed.Terms)
			if err == nil && len(cands) > 0 {
				return cands, nil
			}
		}

		return p.queryIndexTableLike(ctx, ownerID, parsed.Terms)
	})
}

func buildMySQLBooleanQuery(tokens []string) string {
	out := make([]string, 0, len(tokens))
	for _, tok := range tokens {
		out = append(out, "+"+tok+"*")
	}
	return strings.Join(out, " ")
}

func (p *mysqlFullTextProvider) queryMySQLFullText(ctx context.Context, ownerID int, booleanExpr string, extraLikeTerms []string) ([]indexCandidate, error) {
	var args []any
	var sb strings.Builder
	sb.WriteString(`SELECT file_id, file_name, content_text, extractor, MATCH(file_name, content_text) AGAINST(? IN BOOLEAN MODE) AS score FROM file_search_indexes WHERE owner_id = ? AND deleted_at IS NULL AND MATCH(file_name, content_text) AGAINST(? IN BOOLEAN MODE)`)
	args = append(args, booleanExpr, ownerID, booleanExpr)

	for _, term := range extraLikeTerms {
		pattern := escapeLikePattern(term)
		sb.WriteString(` AND (LOWER(file_name) LIKE ? ESCAPE '!' OR LOWER(content_text) LIKE ? ESCAPE '!')`)
		args = append(args, pattern, pattern)
	}
	sb.WriteString(` ORDER BY score DESC, indexed_at DESC LIMIT ?`)
	args = append(args, maxCandidateLimit)

	rows, err := p.client.QueryContext(ctx, sb.String(), args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var out []indexCandidate
	for rows.Next() {
		var cand indexCandidate
		var content stdsql.NullString
		var extractor stdsql.NullString
		if err := rows.Scan(&cand.FileID, &cand.FileName, &content, &extractor, &cand.Score); err != nil {
			return nil, err
		}
		cand.ContentText = content.String
		cand.Extractor = extractor.String
		out = append(out, cand)
	}
	return out, rows.Err()
}

// ==================== SQL Fallback Provider ====================

type sqlFallbackProvider struct {
	baseSQLProvider
}

func (p *sqlFallbackProvider) Name() string {
	return ProviderNameSQLFallback
}

func (p *sqlFallbackProvider) Index(ctx context.Context, doc *Document) error {
	if doc == nil || doc.FileID <= 0 || doc.OwnerID <= 0 {
		return fmt.Errorf("invalid search document")
	}
	return p.indexClient.Upsert(ctx, &inventory.UpsertFileSearchIndexParams{
		FileID:        doc.FileID,
		OwnerID:       doc.OwnerID,
		FileName:      doc.FileName,
		ContentText:   doc.ContentText,
		ContentSHA256: doc.ContentSHA256,
		Extractor:     doc.Extractor,
		IndexedAt:     doc.IndexedAt,
	})
}

func (p *sqlFallbackProvider) Delete(ctx context.Context, fileID int) error {
	if fileID <= 0 {
		return nil
	}
	return p.indexClient.DeleteByFileIDs(ctx, fileID)
}

func (p *sqlFallbackProvider) Stats(ctx context.Context, ownerID int) (*Stats, error) {
	return p.baseStats(ctx, ownerID, p.Name())
}

func (p *sqlFallbackProvider) Search(ctx context.Context, query *Query) (*Result, error) {
	return p.executeSearch(ctx, query, p.Name(), func(ctx context.Context, ownerID int, parsed ParsedQuery) ([]indexCandidate, error) {
		return p.queryIndexTableLike(ctx, ownerID, parsed.Terms)
	})
}

// ==================== Shared Query & Resolution Helpers ====================

func (b *baseSQLProvider) baseStats(ctx context.Context, ownerID int, providerName string) (*Stats, error) {
	if ownerID <= 0 {
		return &Stats{Provider: providerName}, nil
	}
	count, lastAt, err := b.indexClient.StatsByOwner(ctx, ownerID)
	if err != nil {
		return nil, err
	}
	return &Stats{
		IndexedCount:  count,
		Provider:      providerName,
		LastIndexedAt: lastAt,
	}, nil
}

func (b *baseSQLProvider) loadIndexRowsByFileIDs(ctx context.Context, ownerID int, fileIDs []int) (map[int]*ent.FileSearchIndex, error) {
	res := make(map[int]*ent.FileSearchIndex, len(fileIDs))
	if len(fileIDs) == 0 {
		return res, nil
	}
	chunkSize := max(min(b.maxSQLParam/2, 500), 1)
	for _, chunk := range lo.Chunk(fileIDs, chunkSize) {
		rows, err := b.client.FileSearchIndex.Query().
			Where(filesearchindex.OwnerID(ownerID), filesearchindex.FileIDIn(chunk...)).
			All(ctx)
		if err != nil {
			return nil, err
		}
		for _, row := range rows {
			res[row.FileID] = row
		}
	}
	return res, nil
}

func (b *baseSQLProvider) queryIndexTableLike(ctx context.Context, ownerID int, terms []string) ([]indexCandidate, error) {
	if len(terms) == 0 {
		return nil, nil
	}
	var sb strings.Builder
	args := make([]any, 0, 2+len(terms)*2)
	sb.WriteString(`SELECT file_id, file_name, content_text, extractor FROM file_search_indexes WHERE owner_id = ? AND deleted_at IS NULL`)
	args = append(args, ownerID)
	for _, term := range terms {
		pat := escapeLikePattern(term)
		sb.WriteString(` AND (LOWER(file_name) LIKE ? ESCAPE '!' OR LOWER(content_text) LIKE ? ESCAPE '!')`)
		args = append(args, pat, pat)
	}
	sb.WriteString(` ORDER BY indexed_at DESC LIMIT ?`)
	args = append(args, maxCandidateLimit)

	rows, err := b.client.QueryContext(ctx, sb.String(), args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var out []indexCandidate
	for rows.Next() {
		var cand indexCandidate
		var content stdsql.NullString
		var extractor stdsql.NullString
		if err := rows.Scan(&cand.FileID, &cand.FileName, &content, &extractor); err != nil {
			return nil, err
		}
		cand.ContentText = content.String
		cand.Extractor = extractor.String
		out = append(out, cand)
	}
	return out, rows.Err()
}

type indexCandidateFn func(ctx context.Context, ownerID int, parsed ParsedQuery) ([]indexCandidate, error)

func (b *baseSQLProvider) executeSearch(ctx context.Context, query *Query, providerName string, lookup indexCandidateFn) (*Result, error) {
	if query == nil || query.OwnerID <= 0 {
		return nil, fmt.Errorf("invalid search query owner")
	}

	page := query.Page
	if page < 1 {
		page = 1
	}
	pageSize := query.PageSize
	if pageSize <= 0 {
		pageSize = defaultPageSize
	}
	if pageSize > maxPageSize {
		pageSize = maxPageSize
	}

	extSet := normalizeExtSet(query.Extensions)
	var modifiedAfter *time.Time
	if query.ModifiedDays > 0 {
		cutoff := time.Now().UTC().Add(-time.Duration(query.ModifiedDays) * 24 * time.Hour)
		modifiedAfter = &cutoff
	}
	if query.ModifiedAfter != nil {
		utcAfter := query.ModifiedAfter.UTC()
		if modifiedAfter == nil || utcAfter.After(*modifiedAfter) {
			modifiedAfter = &utcAfter
		}
	}
	var modifiedBefore *time.Time
	if query.ModifiedBefore != nil {
		utcBefore := query.ModifiedBefore.UTC()
		modifiedBefore = &utcBefore
	}

	effectiveMaxSize := query.MaxSize
	if query.MaxSizeZero {
		effectiveMaxSize = 0
	}

	trimmedKeyword := strings.TrimSpace(query.Keyword)
	hasFilters := len(extSet) > 0 ||
		query.MinSize > 0 ||
		effectiveMaxSize > 0 ||
		query.MaxSizeZero ||
		modifiedAfter != nil ||
		modifiedBefore != nil ||
		query.Starred != nil ||
		strings.TrimSpace(query.FilterPathPrefix) != ""
	if trimmedKeyword == "" && !hasFilters {
		return &Result{
			Hits:     []Hit{},
			Total:    0,
			Page:     page,
			PageSize: pageSize,
			Provider: providerName,
		}, nil
	}

	activeFolderPaths, err := b.fileClient.ActiveFolderVirtualPaths(ctx, query.OwnerID)
	if err != nil {
		return nil, err
	}

	var starredSet map[int]struct{}
	var starredIDs []int
	if query.Starred != nil {
		starredIDs, err = b.loadStarredFileIDs(ctx, query.OwnerID)
		if err != nil {
			return nil, err
		}
		if *query.Starred && len(starredIDs) == 0 {
			return &Result{
				Hits:     []Hit{},
				Total:    0,
				Page:     page,
				PageSize: pageSize,
				Provider: providerName,
			}, nil
		}
		starredSet = make(map[int]struct{}, len(starredIDs))
		for _, id := range starredIDs {
			starredSet[id] = struct{}{}
		}
	}

	var filterFolderIDs []int
	filterPrefix := strings.TrimSpace(query.FilterPathPrefix)
	if filterPrefix != "" {
		for fid, vpath := range activeFolderPaths {
			if matchesVirtualPathPrefix(vpath, filterPrefix) {
				filterFolderIDs = append(filterFolderIDs, fid)
			}
		}
		if len(filterFolderIDs) == 0 {
			return &Result{
				Hits:     []Hit{},
				Total:    0,
				Page:     page,
				PageSize: pageSize,
				Provider: providerName,
			}, nil
		}
	}

	filterOpts := activeFileFilter{
		minSize:        query.MinSize,
		maxSize:        effectiveMaxSize,
		maxSizeZero:    query.MaxSizeZero,
		modifiedAfter:  modifiedAfter,
		modifiedBefore: modifiedBefore,
		extSet:         extSet,
		starred:        query.Starred,
		starredIDs:     starredIDs,
		folderIDs:      filterFolderIDs,
	}

	var parsed ParsedQuery
	candByID := make(map[int]indexCandidate)

	if trimmedKeyword != "" {
		parsed = ParseQuery(trimmedKeyword)
		indexedCands, err := lookup(ctx, query.OwnerID, parsed)
		if err != nil {
			return nil, err
		}
		for _, c := range indexedCands {
			if allTermsPresent(c.FileName, c.ContentText, parsed.Terms) {
				candByID[c.FileID] = c
			}
		}

		// Also include active filename matches not yet indexed into file_search_indexes.
		nameFiles, err := b.queryActiveFilesByName(ctx, query.OwnerID, parsed.Terms, filterOpts)
		if err != nil {
			return nil, err
		}
		for _, fi := range nameFiles {
			if _, exists := candByID[fi.ID]; !exists {
				candByID[fi.ID] = indexCandidate{
					FileID:   fi.ID,
					FileName: fi.Name,
					Score:    1.0,
				}
			}
		}
	} else {
		// Filter-only query over active files.
		filteredFiles, err := b.queryActiveFilesFiltered(ctx, query.OwnerID, filterOpts)
		if err != nil {
			return nil, err
		}
		fileIDs := make([]int, 0, len(filteredFiles))
		for _, fi := range filteredFiles {
			fileIDs = append(fileIDs, fi.ID)
		}
		idxRows, err := b.loadIndexRowsByFileIDs(ctx, query.OwnerID, fileIDs)
		if err != nil {
			return nil, err
		}
		for _, fi := range filteredFiles {
			c := indexCandidate{FileID: fi.ID, FileName: fi.Name}
			if row, ok := idxRows[fi.ID]; ok {
				c.ContentText = row.ContentText
				c.Extractor = row.Extractor
			}
			candByID[fi.ID] = c
		}
	}

	if len(candByID) == 0 {
		return &Result{
			Hits:     []Hit{},
			Total:    0,
			Page:     page,
			PageSize: pageSize,
			Provider: providerName,
		}, nil
	}

	candidateIDs := make([]int, 0, len(candByID))
	for id := range candByID {
		candidateIDs = append(candidateIDs, id)
	}

	activeFiles, err := b.loadActiveFilesByIDs(ctx, query.OwnerID, candidateIDs, filterOpts)
	if err != nil {
		return nil, err
	}

	hits := make([]Hit, 0, len(activeFiles))
	for _, fi := range activeFiles {
		parentPath, active := activeFolderPaths[fi.FileChildren]
		if !active {
			continue
		}
		if query.Starred != nil {
			_, isStarred := starredSet[fi.ID]
			if *query.Starred != isStarred {
				continue
			}
		}
		ext := strings.TrimPrefix(strings.ToLower(filepath.Ext(fi.Name)), ".")
		if len(extSet) > 0 {
			if _, ok := extSet[ext]; !ok {
				continue
			}
		}

		cand := candByID[fi.ID]
		snippetHTML, snippetText, matchedTerms, matchIn := BuildSnippet(fi.Name, cand.ContentText, parsed.Terms, defaultSnippetMaxRunes)
		if trimmedKeyword != "" && len(matchedTerms) == 0 {
			continue
		}

		score := cand.Score
		switch matchIn {
		case "both":
			score += 20
		case "name":
			score += 10
		}

		virtualPath := joinVirtualPath(parentPath, fi.Name)
		if filterPrefix != "" && !matchesVirtualPathPrefix(virtualPath, filterPrefix) {
			continue
		}
		if query.PathPrefix != "" && !pat.IsPathAllowed(virtualPath, query.PathPrefix) {
			continue
		}
		hits = append(hits, Hit{
			FileID:          fi.ID,
			File:            fi,
			FileName:        fi.Name,
			VirtualPath:     virtualPath,
			ParentPath:      parentPath,
			Ext:             ext,
			Size:            fi.Size,
			CreatedAt:       fi.CreatedAt,
			UpdatedAt:       fi.UpdatedAt,
			PrimaryEntityID: fi.PrimaryEntity,
			Snippet:         snippetHTML,
			SnippetText:     snippetText,
			MatchedTerms:    matchedTerms,
			MatchIn:         matchIn,
			Extractor:       cand.Extractor,
			Score:           score,
		})
	}

	sort.Slice(hits, func(i, j int) bool {
		if hits[i].Score != hits[j].Score {
			return hits[i].Score > hits[j].Score
		}
		if !hits[i].UpdatedAt.Equal(hits[j].UpdatedAt) {
			return hits[i].UpdatedAt.After(hits[j].UpdatedAt)
		}
		return hits[i].FileID < hits[j].FileID
	})

	total := len(hits)
	start := (page - 1) * pageSize
	if start >= total {
		return &Result{
			Hits:     []Hit{},
			Total:    total,
			Page:     page,
			PageSize: pageSize,
			Provider: providerName,
		}, nil
	}
	end := min(start+pageSize, total)
	return &Result{
		Hits:     hits[start:end],
		Total:    total,
		Page:     page,
		PageSize: pageSize,
		Provider: providerName,
	}, nil
}

type activeFileFilter struct {
	minSize        int64
	maxSize        int64
	maxSizeZero    bool
	modifiedAfter  *time.Time
	modifiedBefore *time.Time
	extSet         map[string]struct{}
	starred        *bool
	starredIDs     []int
	folderIDs      []int
}

func (b *baseSQLProvider) loadStarredFileIDs(ctx context.Context, ownerID int) ([]int, error) {
	rows, err := b.client.Metadata.Query().
		Where(
			metadata.NameEQ("ext:starred"),
			metadata.ValueEQ("1"),
			metadata.IsPublic(true),
			metadata.DeletedAtIsNil(),
			metadata.HasFileWith(
				file.OwnerID(ownerID),
				file.Type(int(types.FileTypeFile)),
				file.IsSymbolic(false),
				file.FileChildrenNotNil(),
				file.DeletedAtIsNil(),
			),
		).
		Select(metadata.FieldFileID).
		All(ctx)
	if err != nil {
		return nil, err
	}
	seen := make(map[int]struct{}, len(rows))
	ids := make([]int, 0, len(rows))
	for _, r := range rows {
		if r.FileID > 0 {
			if _, ok := seen[r.FileID]; !ok {
				seen[r.FileID] = struct{}{}
				ids = append(ids, r.FileID)
			}
		}
	}
	return ids, nil
}

func (b *baseSQLProvider) queryActiveFilesByName(ctx context.Context, ownerID int, terms []string, filter activeFileFilter) ([]*ent.File, error) {
	q := b.baseActiveFileQuery(ownerID, filter)
	for _, term := range terms {
		pat := escapeLikePattern(term)
		q = q.Where(func(s *sql.Selector) {
			s.Where(sql.P(func(builder *sql.Builder) {
				builder.WriteString("LOWER(").Ident(file.FieldName).WriteString(") LIKE ").Arg(pat).WriteString(" ESCAPE '!'")
			}))
		})
	}
	return q.Order(file.ByUpdatedAt(sql.OrderDesc()), file.ByID(sql.OrderAsc())).
		Limit(200).
		All(ctx)
}

func (b *baseSQLProvider) queryActiveFilesFiltered(ctx context.Context, ownerID int, filter activeFileFilter) ([]*ent.File, error) {
	return b.baseActiveFileQuery(ownerID, filter).
		Order(file.ByUpdatedAt(sql.OrderDesc()), file.ByID(sql.OrderAsc())).
		Limit(maxCandidateLimit).
		All(ctx)
}

func (b *baseSQLProvider) loadActiveFilesByIDs(ctx context.Context, ownerID int, fileIDs []int, filter activeFileFilter) ([]*ent.File, error) {
	if len(fileIDs) == 0 {
		return nil, nil
	}
	chunkSize := max(min(b.maxSQLParam/2, 500), 1)
	var all []*ent.File
	for _, chunk := range lo.Chunk(fileIDs, chunkSize) {
		q := b.baseActiveFileQuery(ownerID, filter).
			Where(file.IDIn(chunk...)).
			WithEntities().
			WithMetadata(func(mq *ent.MetadataQuery) {
				mq.Where(func(s *sql.Selector) {
					s.Where(sql.EQ("is_public", true))
				})
			})
		rows, err := q.All(ctx)
		if err != nil {
			return nil, err
		}
		all = append(all, rows...)
	}
	return all, nil
}

func (b *baseSQLProvider) baseActiveFileQuery(ownerID int, filter activeFileFilter) *ent.FileQuery {
	q := b.client.File.Query().Where(
		file.OwnerID(ownerID),
		file.Type(int(types.FileTypeFile)),
		file.IsSymbolic(false),
		file.FileChildrenNotNil(),
		file.DeletedAtIsNil(),
	)
	if filter.minSize > 0 {
		q = q.Where(file.SizeGTE(filter.minSize))
	}
	if filter.maxSizeZero {
		q = q.Where(file.SizeEQ(0))
	} else if filter.maxSize > 0 {
		q = q.Where(file.SizeLTE(filter.maxSize))
	}
	if filter.modifiedAfter != nil {
		q = q.Where(file.UpdatedAtGTE(*filter.modifiedAfter))
	}
	if filter.modifiedBefore != nil {
		q = q.Where(file.UpdatedAtLTE(*filter.modifiedBefore))
	}
	if len(filter.folderIDs) > 0 && len(filter.folderIDs) <= max(b.maxSQLParam/4, 200) {
		q = q.Where(file.FileChildrenIn(filter.folderIDs...))
	}
	if filter.starred != nil && len(filter.starredIDs) > 0 && len(filter.starredIDs) <= max(b.maxSQLParam/4, 200) {
		if *filter.starred {
			q = q.Where(file.IDIn(filter.starredIDs...))
		} else {
			q = q.Where(file.IDNotIn(filter.starredIDs...))
		}
	}
	if len(filter.extSet) > 0 {
		exts := make([]string, 0, len(filter.extSet))
		for ext := range filter.extSet {
			exts = append(exts, ext)
		}
		sort.Strings(exts)
		q = q.Where(func(s *sql.Selector) {
			s.Where(sql.P(func(builder *sql.Builder) {
				builder.WriteByte('(')
				for i, ext := range exts {
					if i > 0 {
						builder.WriteString(" OR ")
					}
					pattern := "%." + strings.NewReplacer("!", "!!", "%", "!%", "_", "!_").Replace(ext)
					builder.WriteString("LOWER(").Ident(file.FieldName).WriteString(") LIKE ").Arg(pattern).WriteString(" ESCAPE '!'")
				}
				builder.WriteByte(')')
			}))
		})
	}
	return q
}

func matchesVirtualPathPrefix(virtualPath, filterPrefix string) bool {
	p := strings.TrimSpace(strings.ToLower(filterPrefix))
	if p == "" || p == "/" {
		return true
	}
	if !strings.HasPrefix(p, "/") {
		p = "/" + p
	}
	p = strings.TrimRight(p, "/")
	if p == "" {
		return true
	}
	vp := strings.ToLower(strings.TrimSpace(virtualPath))
	if !strings.HasPrefix(vp, "/") {
		vp = "/" + vp
	}
	return vp == p || strings.HasPrefix(vp, p+"/")
}

func normalizeExtSet(exts []string) map[string]struct{} {
	if len(exts) == 0 {
		return nil
	}
	out := make(map[string]struct{}, len(exts))
	for _, raw := range exts {
		for _, part := range strings.Split(raw, ",") {
			cleaned := strings.TrimPrefix(strings.TrimSpace(strings.ToLower(part)), ".")
			if cleaned != "" {
				out[cleaned] = struct{}{}
			}
		}
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

func allTermsPresent(fileName, content string, terms []string) bool {
	if len(terms) == 0 {
		return true
	}
	nameLower := strings.ToLower(fileName)
	contentLower := strings.ToLower(content)
	for _, term := range terms {
		tl := strings.ToLower(strings.TrimSpace(term))
		if tl == "" {
			continue
		}
		if !strings.Contains(nameLower, tl) && !strings.Contains(contentLower, tl) {
			return false
		}
	}
	return true
}

func escapeLikePattern(term string) string {
	r := strings.NewReplacer("!", "!!", "%", "!%", "_", "!_")
	return "%" + r.Replace(strings.ToLower(term)) + "%"
}

func joinVirtualPath(parentPath, name string) string {
	trimmed := strings.TrimRight(parentPath, "/")
	if trimmed == "" || trimmed == "/" {
		return "/" + name
	}
	if !strings.HasPrefix(trimmed, "/") {
		trimmed = "/" + trimmed
	}
	return trimmed + "/" + name
}
