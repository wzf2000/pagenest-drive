package inventory

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"strings"
	"time"

	"entgo.io/ent/dialect"
	"github.com/wzf2000/pagenest-drive/ent"
	"github.com/wzf2000/pagenest-drive/pkg/logging"
)

var (
	// ErrReadingAnnotationNotFound indicates an annotation does not exist or is not owned by the actor.
	ErrReadingAnnotationNotFound = errors.New("reading annotation not found")
)

// ReadingProgressRecord stores cross-device reading or media playback progress for one user and file.
type ReadingProgressRecord struct {
	UserID      int    `json:"-"`
	FileKey     string `json:"file_id"`
	FileName    string `json:"file_name,omitempty"`
	FileURI     string `json:"file_uri,omitempty"`
	Kind        string `json:"kind"`
	Percent     int    `json:"percent"`
	PayloadJSON string `json:"-"`
	UpdatedAt   int64  `json:"updated_at"`
}

// ReadingAnnotationRecord stores a user's bookmark, highlight, or margin note anchored inside a document.
type ReadingAnnotationRecord struct {
	ID             string `json:"id"`
	UserID         int    `json:"-"`
	FileKey        string `json:"file_id"`
	FileName       string `json:"file_name,omitempty"`
	FileURI        string `json:"file_uri,omitempty"`
	Kind           string `json:"kind"`
	AnnotationType string `json:"type"`
	AnchorJSON     string `json:"-"`
	Quote          string `json:"quote,omitempty"`
	Note           string `json:"note,omitempty"`
	Color          string `json:"color"`
	CreatedAt      int64  `json:"created_at"`
	UpdatedAt      int64  `json:"updated_at"`
}

// ReadingHubStats aggregates cross-document reading progress and annotation counts for one user.
type ReadingHubStats struct {
	TotalProgressItems int
	InProgressItems    int
	TotalAnnotations   int
	HighlightCount     int
	BookmarkCount      int
	NoteCount          int
	AnnotatedDocCount  int
}

// ReadingAnnotationFilter specifies multi-dimensional filters and pagination for cross-document annotation queries.
type ReadingAnnotationFilter struct {
	UserID   int
	FileKey  string
	Keyword  string
	Type     string
	Color    string
	Kind     string
	Page     int
	PageSize int
	Limit    int
}

// ReadingStore provides dialect-safe persistence for reading progress and annotations.
type ReadingStore struct {
	client *ent.Client
}

// NewReadingStore constructs a ReadingStore backed by the shared ent.Client connection pool.
func NewReadingStore(client *ent.Client) *ReadingStore {
	return &ReadingStore{client: client}
}

// EnsureReadingSchemaExtensions idempotently provisions reading_progress and reading_annotations
// tables and composite indexes across SQLite, MySQL/MariaDB, and PostgreSQL.
func EnsureReadingSchemaExtensions(ctx context.Context, _ logging.Logger, client *ent.Client) error {
	if client == nil {
		return errors.New("nil database client")
	}

	var stmts []string
	switch client.Dialect() {
	case dialect.MySQL:
		stmts = []string{
			`CREATE TABLE IF NOT EXISTS reading_progress (
				user_id BIGINT NOT NULL,
				file_key VARCHAR(191) NOT NULL,
				file_name VARCHAR(255) NOT NULL DEFAULT '',
				file_uri VARCHAR(1024) NOT NULL DEFAULT '',
				kind VARCHAR(32) NOT NULL,
				percent INT NOT NULL DEFAULT 0,
				payload_json TEXT NOT NULL,
				updated_at BIGINT NOT NULL,
				PRIMARY KEY (user_id, file_key),
				INDEX idx_reading_progress_user_updated (user_id, updated_at)
			) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_unicode_ci`,
			`CREATE TABLE IF NOT EXISTS reading_annotations (
				id VARCHAR(64) NOT NULL,
				user_id BIGINT NOT NULL,
				file_key VARCHAR(191) NOT NULL,
				file_name VARCHAR(255) NOT NULL DEFAULT '',
				file_uri VARCHAR(1024) NOT NULL DEFAULT '',
				kind VARCHAR(32) NOT NULL,
				annotation_type VARCHAR(32) NOT NULL,
				anchor_json TEXT NOT NULL,
				quote TEXT NOT NULL,
				note TEXT NOT NULL,
				color VARCHAR(32) NOT NULL DEFAULT 'sage',
				created_at BIGINT NOT NULL,
				updated_at BIGINT NOT NULL,
				PRIMARY KEY (id),
				INDEX idx_reading_annotations_user_file (user_id, file_key, created_at),
				INDEX idx_reading_annotations_user_updated (user_id, updated_at)
			) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_unicode_ci`,
		}
	case dialect.Postgres:
		stmts = []string{
			`CREATE TABLE IF NOT EXISTS reading_progress (
				user_id BIGINT NOT NULL,
				file_key VARCHAR(191) NOT NULL,
				file_name VARCHAR(255) NOT NULL DEFAULT '',
				file_uri VARCHAR(1024) NOT NULL DEFAULT '',
				kind VARCHAR(32) NOT NULL,
				percent INT NOT NULL DEFAULT 0,
				payload_json TEXT NOT NULL,
				updated_at BIGINT NOT NULL,
				PRIMARY KEY (user_id, file_key)
			)`,
			`CREATE INDEX IF NOT EXISTS idx_reading_progress_user_updated ON reading_progress (user_id, updated_at DESC)`,
			`CREATE TABLE IF NOT EXISTS reading_annotations (
				id VARCHAR(64) PRIMARY KEY,
				user_id BIGINT NOT NULL,
				file_key VARCHAR(191) NOT NULL,
				file_name VARCHAR(255) NOT NULL DEFAULT '',
				file_uri VARCHAR(1024) NOT NULL DEFAULT '',
				kind VARCHAR(32) NOT NULL,
				annotation_type VARCHAR(32) NOT NULL,
				anchor_json TEXT NOT NULL,
				quote TEXT NOT NULL,
				note TEXT NOT NULL,
				color VARCHAR(32) NOT NULL DEFAULT 'sage',
				created_at BIGINT NOT NULL,
				updated_at BIGINT NOT NULL
			)`,
			`CREATE INDEX IF NOT EXISTS idx_reading_annotations_user_file ON reading_annotations (user_id, file_key, created_at)`,
			`CREATE INDEX IF NOT EXISTS idx_reading_annotations_user_updated ON reading_annotations (user_id, updated_at DESC)`,
		}
	default:
		// SQLite
		stmts = []string{
			`CREATE TABLE IF NOT EXISTS reading_progress (
				user_id INTEGER NOT NULL,
				file_key TEXT NOT NULL,
				file_name TEXT NOT NULL DEFAULT '',
				file_uri TEXT NOT NULL DEFAULT '',
				kind TEXT NOT NULL,
				percent INTEGER NOT NULL DEFAULT 0,
				payload_json TEXT NOT NULL,
				updated_at INTEGER NOT NULL,
				PRIMARY KEY (user_id, file_key)
			)`,
			`CREATE INDEX IF NOT EXISTS idx_reading_progress_user_updated ON reading_progress (user_id, updated_at DESC)`,
			`CREATE TABLE IF NOT EXISTS reading_annotations (
				id TEXT PRIMARY KEY,
				user_id INTEGER NOT NULL,
				file_key TEXT NOT NULL,
				file_name TEXT NOT NULL DEFAULT '',
				file_uri TEXT NOT NULL DEFAULT '',
				kind TEXT NOT NULL,
				annotation_type TEXT NOT NULL,
				anchor_json TEXT NOT NULL,
				quote TEXT NOT NULL,
				note TEXT NOT NULL,
				color TEXT NOT NULL DEFAULT 'sage',
				created_at INTEGER NOT NULL,
				updated_at INTEGER NOT NULL
			)`,
			`CREATE INDEX IF NOT EXISTS idx_reading_annotations_user_file ON reading_annotations (user_id, file_key, created_at)`,
			`CREATE INDEX IF NOT EXISTS idx_reading_annotations_user_updated ON reading_annotations (user_id, updated_at DESC)`,
		}
	}

	for _, stmt := range stmts {
		if _, err := client.ExecContext(ctx, stmt); err != nil {
			return fmt.Errorf("apply reading schema statement: %w", err)
		}
	}
	return nil
}

func (s *ReadingStore) bindQuery(query string) string {
	if s.client.Dialect() != dialect.Postgres {
		return query
	}
	var out strings.Builder
	out.Grow(len(query) + 16)
	idx := 1
	for i := 0; i < len(query); i++ {
		if query[i] == '?' {
			fmt.Fprintf(&out, "$%d", idx)
			idx++
		} else {
			out.WriteByte(query[i])
		}
	}
	return out.String()
}

// GetProgress fetches a single progress record for userID and fileKey (returns nil, nil if absent).
func (s *ReadingStore) GetProgress(ctx context.Context, userID int, fileKey string) (*ReadingProgressRecord, error) {
	q := s.bindQuery(`SELECT user_id, file_key, file_name, file_uri, kind, percent, payload_json, updated_at
		FROM reading_progress WHERE user_id = ? AND file_key = ?`)
	rows, err := s.client.QueryContext(ctx, q, userID, fileKey)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	if !rows.Next() {
		return nil, rows.Err()
	}
	var rec ReadingProgressRecord
	if err := rows.Scan(&rec.UserID, &rec.FileKey, &rec.FileName, &rec.FileURI, &rec.Kind, &rec.Percent, &rec.PayloadJSON, &rec.UpdatedAt); err != nil {
		return nil, err
	}
	return &rec, rows.Err()
}

// ListProgressByKeys returns progress records for a batch of file keys belonging to userID.
func (s *ReadingStore) ListProgressByKeys(ctx context.Context, userID int, fileKeys []string) ([]*ReadingProgressRecord, error) {
	if len(fileKeys) == 0 {
		return []*ReadingProgressRecord{}, nil
	}
	placeholders := make([]string, len(fileKeys))
	args := make([]any, 0, len(fileKeys)+1)
	args = append(args, userID)
	for i, key := range fileKeys {
		placeholders[i] = "?"
		args = append(args, key)
	}
	q := s.bindQuery(`SELECT user_id, file_key, file_name, file_uri, kind, percent, payload_json, updated_at
		FROM reading_progress WHERE user_id = ? AND file_key IN (` + strings.Join(placeholders, ",") + `)
		ORDER BY updated_at DESC`)
	return s.scanProgressRows(ctx, q, args...)
}

// ListRecentProgress returns the most recently read/played items for userID.
func (s *ReadingStore) ListRecentProgress(ctx context.Context, userID int, limit int) ([]*ReadingProgressRecord, error) {
	if limit <= 0 || limit > 100 {
		limit = 20
	}
	q := s.bindQuery(`SELECT user_id, file_key, file_name, file_uri, kind, percent, payload_json, updated_at
		FROM reading_progress WHERE user_id = ? ORDER BY updated_at DESC LIMIT ?`)
	return s.scanProgressRows(ctx, q, userID, limit)
}

func (s *ReadingStore) scanProgressRows(ctx context.Context, q string, args ...any) ([]*ReadingProgressRecord, error) {
	rows, err := s.client.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	items := make([]*ReadingProgressRecord, 0)
	for rows.Next() {
		var rec ReadingProgressRecord
		if err := rows.Scan(&rec.UserID, &rec.FileKey, &rec.FileName, &rec.FileURI, &rec.Kind, &rec.Percent, &rec.PayloadJSON, &rec.UpdatedAt); err != nil {
			return nil, err
		}
		items = append(items, &rec)
	}
	return items, rows.Err()
}

// UpsertProgress stores progress using last-write-wins (updated_at) semantics and returns the winning record.
func (s *ReadingStore) UpsertProgress(ctx context.Context, rec *ReadingProgressRecord) (*ReadingProgressRecord, error) {
	if rec.UpdatedAt <= 0 {
		rec.UpdatedAt = time.Now().UnixMilli()
	}
	existing, err := s.GetProgress(ctx, rec.UserID, rec.FileKey)
	if err != nil {
		return nil, err
	}
	if existing != nil {
		// Stale device update: preserve newer canonical state.
		if rec.UpdatedAt < existing.UpdatedAt {
			return existing, nil
		}
		fileName := rec.FileName
		if fileName == "" {
			fileName = existing.FileName
		}
		fileURI := rec.FileURI
		if fileURI == "" {
			fileURI = existing.FileURI
		}
		q := s.bindQuery(`UPDATE reading_progress
			SET file_name = ?, file_uri = ?, kind = ?, percent = ?, payload_json = ?, updated_at = ?
			WHERE user_id = ? AND file_key = ? AND updated_at <= ?`)
		if _, err := s.client.ExecContext(ctx, q,
			fileName, fileURI, rec.Kind, rec.Percent, rec.PayloadJSON, rec.UpdatedAt,
			rec.UserID, rec.FileKey, rec.UpdatedAt,
		); err != nil {
			return nil, err
		}
		return s.GetProgress(ctx, rec.UserID, rec.FileKey)
	}

	q := s.bindQuery(`INSERT INTO reading_progress
		(user_id, file_key, file_name, file_uri, kind, percent, payload_json, updated_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?)`)
	if _, err := s.client.ExecContext(ctx, q,
		rec.UserID, rec.FileKey, rec.FileName, rec.FileURI, rec.Kind, rec.Percent, rec.PayloadJSON, rec.UpdatedAt,
	); err != nil {
		// Concurrent first-insert race: re-read and converge via update.
		cur, readErr := s.GetProgress(ctx, rec.UserID, rec.FileKey)
		if readErr != nil || cur == nil {
			return nil, err
		}
		if rec.UpdatedAt < cur.UpdatedAt {
			return cur, nil
		}
		uq := s.bindQuery(`UPDATE reading_progress
			SET file_name = ?, file_uri = ?, kind = ?, percent = ?, payload_json = ?, updated_at = ?
			WHERE user_id = ? AND file_key = ? AND updated_at <= ?`)
		if _, uErr := s.client.ExecContext(ctx, uq,
			rec.FileName, rec.FileURI, rec.Kind, rec.Percent, rec.PayloadJSON, rec.UpdatedAt,
			rec.UserID, rec.FileKey, rec.UpdatedAt,
		); uErr != nil {
			return nil, uErr
		}
		return s.GetProgress(ctx, rec.UserID, rec.FileKey)
	}
	return rec, nil
}

// CreateAnnotation inserts a new bookmark, highlight, or margin note for userID.
func (s *ReadingStore) CreateAnnotation(ctx context.Context, rec *ReadingAnnotationRecord) (*ReadingAnnotationRecord, error) {
	now := time.Now().UnixMilli()
	if rec.ID == "" {
		id, err := newAnnotationID()
		if err != nil {
			return nil, err
		}
		rec.ID = id
	}
	if rec.CreatedAt <= 0 {
		rec.CreatedAt = now
	}
	if rec.UpdatedAt <= 0 {
		rec.UpdatedAt = now
	}
	if rec.Color == "" {
		rec.Color = "sage"
	}

	q := s.bindQuery(`INSERT INTO reading_annotations
		(id, user_id, file_key, file_name, file_uri, kind, annotation_type, anchor_json, quote, note, color, created_at, updated_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`)
	if _, err := s.client.ExecContext(ctx, q,
		rec.ID, rec.UserID, rec.FileKey, rec.FileName, rec.FileURI,
		rec.Kind, rec.AnnotationType, rec.AnchorJSON, rec.Quote, rec.Note, rec.Color,
		rec.CreatedAt, rec.UpdatedAt,
	); err != nil {
		return nil, err
	}
	return rec, nil
}

// GetAnnotation fetches a single annotation owned by userID.
func (s *ReadingStore) GetAnnotation(ctx context.Context, userID int, id string) (*ReadingAnnotationRecord, error) {
	q := s.bindQuery(`SELECT id, user_id, file_key, file_name, file_uri, kind, annotation_type, anchor_json, quote, note, color, created_at, updated_at
		FROM reading_annotations WHERE id = ? AND user_id = ?`)
	rows, err := s.client.QueryContext(ctx, q, id, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	if !rows.Next() {
		if err := rows.Err(); err != nil {
			return nil, err
		}
		return nil, ErrReadingAnnotationNotFound
	}
	var rec ReadingAnnotationRecord
	if err := rows.Scan(
		&rec.ID, &rec.UserID, &rec.FileKey, &rec.FileName, &rec.FileURI,
		&rec.Kind, &rec.AnnotationType, &rec.AnchorJSON, &rec.Quote, &rec.Note, &rec.Color,
		&rec.CreatedAt, &rec.UpdatedAt,
	); err != nil {
		return nil, err
	}
	return &rec, rows.Err()
}

// UpdateAnnotation modifies quote, note, color, or anchor_json on an annotation owned by userID.
func (s *ReadingStore) UpdateAnnotation(ctx context.Context, userID int, id string, quote, note, color, anchorJSON *string) (*ReadingAnnotationRecord, error) {
	existing, err := s.GetAnnotation(ctx, userID, id)
	if err != nil {
		return nil, err
	}
	if quote != nil {
		existing.Quote = *quote
	}
	if note != nil {
		existing.Note = *note
	}
	if color != nil && *color != "" {
		existing.Color = *color
	}
	if anchorJSON != nil && *anchorJSON != "" {
		existing.AnchorJSON = *anchorJSON
	}
	existing.UpdatedAt = time.Now().UnixMilli()

	q := s.bindQuery(`UPDATE reading_annotations
		SET quote = ?, note = ?, color = ?, anchor_json = ?, updated_at = ?
		WHERE id = ? AND user_id = ?`)
	res, err := s.client.ExecContext(ctx, q,
		existing.Quote, existing.Note, existing.Color, existing.AnchorJSON, existing.UpdatedAt,
		id, userID,
	)
	if err != nil {
		return nil, err
	}
	if affected, aErr := res.RowsAffected(); aErr == nil && affected == 0 {
		return nil, ErrReadingAnnotationNotFound
	}
	return existing, nil
}

// DeleteAnnotation removes an annotation owned by userID.
func (s *ReadingStore) DeleteAnnotation(ctx context.Context, userID int, id string) error {
	q := s.bindQuery(`DELETE FROM reading_annotations WHERE id = ? AND user_id = ?`)
	res, err := s.client.ExecContext(ctx, q, id, userID)
	if err != nil {
		return err
	}
	affected, err := res.RowsAffected()
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	if affected == 0 {
		return ErrReadingAnnotationNotFound
	}
	return nil
}

// ListAnnotations returns annotations owned by userID, optionally filtered by fileKey and/or keyword q.
func (s *ReadingStore) ListAnnotations(ctx context.Context, userID int, fileKey string, keyword string, limit int) ([]*ReadingAnnotationRecord, error) {
	if limit <= 0 || limit > 200 {
		limit = 100
	}
	var where []string
	args := make([]any, 0, 6)
	where = append(where, "user_id = ?")
	args = append(args, userID)

	if strings.TrimSpace(fileKey) != "" {
		where = append(where, "file_key = ?")
		args = append(args, strings.TrimSpace(fileKey))
	}
	if kw := strings.TrimSpace(keyword); kw != "" {
		like := "%" + strings.ToLower(kw) + "%"
		where = append(where, "(LOWER(quote) LIKE ? OR LOWER(note) LIKE ? OR LOWER(file_name) LIKE ?)")
		args = append(args, like, like, like)
	}

	orderBy := "updated_at DESC"
	if strings.TrimSpace(fileKey) != "" {
		orderBy = "created_at ASC"
	}
	args = append(args, limit)
	q := s.bindQuery(`SELECT id, user_id, file_key, file_name, file_uri, kind, annotation_type, anchor_json, quote, note, color, created_at, updated_at
		FROM reading_annotations WHERE ` + strings.Join(where, " AND ") + ` ORDER BY ` + orderBy + ` LIMIT ?`)

	rows, err := s.client.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	items := make([]*ReadingAnnotationRecord, 0)
	for rows.Next() {
		var rec ReadingAnnotationRecord
		if err := rows.Scan(
			&rec.ID, &rec.UserID, &rec.FileKey, &rec.FileName, &rec.FileURI,
			&rec.Kind, &rec.AnnotationType, &rec.AnchorJSON, &rec.Quote, &rec.Note, &rec.Color,
			&rec.CreatedAt, &rec.UpdatedAt,
		); err != nil {
			return nil, err
		}
		items = append(items, &rec)
	}
	return items, rows.Err()
}

func newAnnotationID() (string, error) {
	var b [12]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", err
	}
	return "ann_" + hex.EncodeToString(b[:]), nil
}

// GetHubStats returns aggregate reading progress and annotation counts for userID.
func (s *ReadingStore) GetHubStats(ctx context.Context, userID int) (*ReadingHubStats, error) {
	stats := &ReadingHubStats{}

	pq := s.bindQuery(`SELECT COUNT(*), SUM(CASE WHEN percent < 100 THEN 1 ELSE 0 END)
		FROM reading_progress WHERE user_id = ?`)
	rows, err := s.client.QueryContext(ctx, pq, userID)
	if err != nil {
		return nil, err
	}
	if rows.Next() {
		var inProg sql.NullInt64
		if err := rows.Scan(&stats.TotalProgressItems, &inProg); err != nil {
			rows.Close()
			return nil, err
		}
		if inProg.Valid {
			stats.InProgressItems = int(inProg.Int64)
		}
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return nil, err
	}
	rows.Close()

	aq := s.bindQuery(`SELECT annotation_type, COUNT(*) FROM reading_annotations WHERE user_id = ? GROUP BY annotation_type`)
	arows, err := s.client.QueryContext(ctx, aq, userID)
	if err != nil {
		return nil, err
	}
	for arows.Next() {
		var annType string
		var cnt int
		if err := arows.Scan(&annType, &cnt); err != nil {
			arows.Close()
			return nil, err
		}
		stats.TotalAnnotations += cnt
		switch annType {
		case "highlight":
			stats.HighlightCount = cnt
		case "bookmark":
			stats.BookmarkCount = cnt
		case "note":
			stats.NoteCount = cnt
		}
	}
	if err := arows.Err(); err != nil {
		arows.Close()
		return nil, err
	}
	arows.Close()

	dq := s.bindQuery(`SELECT COUNT(DISTINCT file_key) FROM reading_annotations WHERE user_id = ?`)
	drows, err := s.client.QueryContext(ctx, dq, userID)
	if err != nil {
		return nil, err
	}
	if drows.Next() {
		if err := drows.Scan(&stats.AnnotatedDocCount); err != nil {
			drows.Close()
			return nil, err
		}
	}
	if err := drows.Err(); err != nil {
		drows.Close()
		return nil, err
	}
	drows.Close()

	return stats, nil
}

// ListAnnotationsFiltered queries cross-document annotations with multi-dimensional filters and pagination,
// returning matching rows plus the total count across SQLite, MySQL/MariaDB, and PostgreSQL.
func (s *ReadingStore) ListAnnotationsFiltered(ctx context.Context, filter ReadingAnnotationFilter) ([]*ReadingAnnotationRecord, int, error) {
	where := []string{"user_id = ?"}
	args := make([]any, 0, 10)
	args = append(args, filter.UserID)

	if fk := strings.TrimSpace(filter.FileKey); fk != "" {
		where = append(where, "file_key = ?")
		args = append(args, fk)
	}
	if t := strings.ToLower(strings.TrimSpace(filter.Type)); t != "" {
		where = append(where, "annotation_type = ?")
		args = append(args, t)
	}
	if c := strings.ToLower(strings.TrimSpace(filter.Color)); c != "" {
		where = append(where, "color = ?")
		args = append(args, c)
	}
	if k := strings.ToLower(strings.TrimSpace(filter.Kind)); k != "" {
		where = append(where, "kind = ?")
		args = append(args, k)
	}
	if kw := strings.TrimSpace(filter.Keyword); kw != "" {
		like := "%" + strings.ToLower(kw) + "%"
		where = append(where, "(LOWER(quote) LIKE ? OR LOWER(note) LIKE ? OR LOWER(file_name) LIKE ?)")
		args = append(args, like, like, like)
	}

	whereSQL := strings.Join(where, " AND ")

	var total int
	cq := s.bindQuery(`SELECT COUNT(*) FROM reading_annotations WHERE ` + whereSQL)
	crows, err := s.client.QueryContext(ctx, cq, args...)
	if err != nil {
		return nil, 0, err
	}
	if crows.Next() {
		if err := crows.Scan(&total); err != nil {
			crows.Close()
			return nil, 0, err
		}
	}
	if err := crows.Err(); err != nil {
		crows.Close()
		return nil, 0, err
	}
	crows.Close()

	if total == 0 {
		return []*ReadingAnnotationRecord{}, 0, nil
	}

	limit := filter.Limit
	offset := 0
	if limit > 0 {
		if limit > 500 {
			limit = 500
		}
	} else {
		page := filter.Page
		if page <= 0 {
			page = 1
		}
		pageSize := filter.PageSize
		if pageSize <= 0 {
			pageSize = 30
		}
		if pageSize > 200 {
			pageSize = 200
		}
		limit = pageSize
		offset = (page - 1) * pageSize
	}

	dataArgs := append(append([]any(nil), args...), limit, offset)
	q := s.bindQuery(`SELECT id, user_id, file_key, file_name, file_uri, kind, annotation_type, anchor_json, quote, note, color, created_at, updated_at
		FROM reading_annotations WHERE ` + whereSQL + ` ORDER BY updated_at DESC, created_at DESC LIMIT ? OFFSET ?`)

	rows, err := s.client.QueryContext(ctx, q, dataArgs...)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()

	items := make([]*ReadingAnnotationRecord, 0)
	for rows.Next() {
		var rec ReadingAnnotationRecord
		if err := rows.Scan(
			&rec.ID, &rec.UserID, &rec.FileKey, &rec.FileName, &rec.FileURI,
			&rec.Kind, &rec.AnnotationType, &rec.AnchorJSON, &rec.Quote, &rec.Note, &rec.Color,
			&rec.CreatedAt, &rec.UpdatedAt,
		); err != nil {
			return nil, 0, err
		}
		items = append(items, &rec)
	}
	return items, total, rows.Err()
}
