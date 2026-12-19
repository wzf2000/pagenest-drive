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
	// ErrCommentNotFound indicates a file_comments record does not exist or is soft-deleted.
	ErrCommentNotFound = errors.New("file comment not found")
	// ErrSharePickNotFound indicates a share_picks record does not exist.
	ErrSharePickNotFound = errors.New("share pick not found")
)

const (
	SpaceActivityUpload       = "upload"
	SpaceActivityEdit         = "edit"
	SpaceActivityRename       = "rename"
	SpaceActivityMove         = "move"
	SpaceActivityDelete       = "delete"
	SpaceActivityMemberChange = "member_change"
	SpaceActivityComment      = "comment"
	SpaceActivityFolderCreate = "folder_create"
	SpaceActivitySpaceUpdate  = "space_update"
)

// FileCommentRecord persists a threaded discussion comment anchored to a regular file or public share.
// Zero-knowledge vault items are stored in zk_vault_items and MUST NEVER reference this table.
type FileCommentRecord struct {
	ID           string   `json:"id"`
	FileID       int      `json:"file_id"`
	SpaceID      int      `json:"space_id"`
	ShareID      int      `json:"share_id"`
	ParentID     string   `json:"parent_id"`
	AuthorID     int      `json:"author_id"`
	AuthorName   string   `json:"author_name"`
	GuestName    string   `json:"guest_name"`
	Body         string   `json:"body"`
	TimestampSec *float64 `json:"timestamp_sec,omitempty"`
	AnchorX      *float64 `json:"anchor_x,omitempty"`
	AnchorY      *float64 `json:"anchor_y,omitempty"`
	ResolvedAt   int64    `json:"resolved_at"`
	ResolvedBy   int      `json:"resolved_by"`
	CreatedAt    int64    `json:"created_at"`
	UpdatedAt    int64    `json:"updated_at"`
	DeletedAt    int64    `json:"deleted_at"`
}

// SpaceActivityRecord persists an audit-style collaboration timeline event for a shared space.
type SpaceActivityRecord struct {
	ID           string `json:"id"`
	SpaceID      int    `json:"space_id"`
	ActorID      int    `json:"actor_id"`
	ActorName    string `json:"actor_name"`
	Action       string `json:"action"`
	TargetName   string `json:"target_name"`
	TargetPath   string `json:"target_path"`
	MetadataJSON string `json:"metadata_json"`
	CreatedAt    int64  `json:"created_at"`
}

// SharePickRecord persists a visitor's pick/favorite selection on a file inside a review-enabled share.
type SharePickRecord struct {
	ID        string `json:"id"`
	ShareID   int    `json:"share_id"`
	FileID    int    `json:"file_id"`
	FileName  string `json:"file_name"`
	GuestKey  string `json:"guest_key"`
	GuestName string `json:"guest_name"`
	Note      string `json:"note"`
	CreatedAt int64  `json:"created_at"`
	UpdatedAt int64  `json:"updated_at"`
}

// CollaborationStore provides SQLite/MySQL/PostgreSQL-compatible persistence for Milestone 10A tables.
type CollaborationStore struct {
	client *ent.Client
}

// NewCollaborationStore constructs a CollaborationStore backed by the shared ent.Client.
func NewCollaborationStore(client *ent.Client) *CollaborationStore {
	return &CollaborationStore{client: client}
}

// EnsureCollaborationSchemaExtensions idempotently creates file_comments, space_activities,
// and share_picks tables and indexes across SQLite, MySQL/MariaDB, and PostgreSQL.
func EnsureCollaborationSchemaExtensions(ctx context.Context, _ logging.Logger, client *ent.Client) error {
	if client == nil {
		return errors.New("nil database client")
	}

	var stmts []string
	switch client.Dialect() {
	case dialect.MySQL:
		stmts = []string{
			`CREATE TABLE IF NOT EXISTS file_comments (
				id VARCHAR(64) NOT NULL,
				file_id BIGINT NOT NULL,
				space_id BIGINT NOT NULL DEFAULT 0,
				share_id BIGINT NOT NULL DEFAULT 0,
				parent_id VARCHAR(64) NOT NULL DEFAULT '',
				author_id BIGINT NOT NULL DEFAULT 0,
				author_name VARCHAR(128) NOT NULL DEFAULT '',
				guest_name VARCHAR(128) NOT NULL DEFAULT '',
				body TEXT NOT NULL,
				timestamp_sec DOUBLE NULL,
				anchor_x DOUBLE NULL,
				anchor_y DOUBLE NULL,
				resolved_at BIGINT NOT NULL DEFAULT 0,
				resolved_by BIGINT NOT NULL DEFAULT 0,
				created_at BIGINT NOT NULL,
				updated_at BIGINT NOT NULL,
				deleted_at BIGINT NOT NULL DEFAULT 0,
				PRIMARY KEY (id),
				INDEX idx_file_comments_file_created (file_id, deleted_at, created_at),
				INDEX idx_file_comments_share_created (share_id, deleted_at, created_at),
				INDEX idx_file_comments_parent (parent_id)
			) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_unicode_ci`,
			`CREATE TABLE IF NOT EXISTS space_activities (
				id VARCHAR(64) NOT NULL,
				space_id BIGINT NOT NULL,
				actor_id BIGINT NOT NULL DEFAULT 0,
				actor_name VARCHAR(128) NOT NULL DEFAULT '',
				action VARCHAR(32) NOT NULL,
				target_name VARCHAR(255) NOT NULL DEFAULT '',
				target_path VARCHAR(1024) NOT NULL DEFAULT '',
				metadata_json TEXT NOT NULL,
				created_at BIGINT NOT NULL,
				PRIMARY KEY (id),
				INDEX idx_space_activities_space_created (space_id, created_at),
				INDEX idx_space_activities_space_action (space_id, action, created_at)
			) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_unicode_ci`,
			`CREATE TABLE IF NOT EXISTS share_picks (
				id VARCHAR(64) NOT NULL,
				share_id BIGINT NOT NULL,
				file_id BIGINT NOT NULL,
				file_name VARCHAR(255) NOT NULL DEFAULT '',
				guest_key VARCHAR(64) NOT NULL,
				guest_name VARCHAR(128) NOT NULL DEFAULT '',
				note TEXT NOT NULL,
				created_at BIGINT NOT NULL,
				updated_at BIGINT NOT NULL,
				PRIMARY KEY (id),
				UNIQUE INDEX idx_share_picks_unique (share_id, file_id, guest_key),
				INDEX idx_share_picks_share_created (share_id, created_at)
			) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_unicode_ci`,
		}
	case dialect.Postgres:
		stmts = []string{
			`CREATE TABLE IF NOT EXISTS file_comments (
				id VARCHAR(64) PRIMARY KEY,
				file_id BIGINT NOT NULL,
				space_id BIGINT NOT NULL DEFAULT 0,
				share_id BIGINT NOT NULL DEFAULT 0,
				parent_id VARCHAR(64) NOT NULL DEFAULT '',
				author_id BIGINT NOT NULL DEFAULT 0,
				author_name VARCHAR(128) NOT NULL DEFAULT '',
				guest_name VARCHAR(128) NOT NULL DEFAULT '',
				body TEXT NOT NULL,
				timestamp_sec DOUBLE PRECISION NULL,
				anchor_x DOUBLE PRECISION NULL,
				anchor_y DOUBLE PRECISION NULL,
				resolved_at BIGINT NOT NULL DEFAULT 0,
				resolved_by BIGINT NOT NULL DEFAULT 0,
				created_at BIGINT NOT NULL,
				updated_at BIGINT NOT NULL,
				deleted_at BIGINT NOT NULL DEFAULT 0
			)`,
			`CREATE INDEX IF NOT EXISTS idx_file_comments_file_created ON file_comments (file_id, deleted_at, created_at)`,
			`CREATE INDEX IF NOT EXISTS idx_file_comments_share_created ON file_comments (share_id, deleted_at, created_at)`,
			`CREATE INDEX IF NOT EXISTS idx_file_comments_parent ON file_comments (parent_id)`,
			`CREATE TABLE IF NOT EXISTS space_activities (
				id VARCHAR(64) PRIMARY KEY,
				space_id BIGINT NOT NULL,
				actor_id BIGINT NOT NULL DEFAULT 0,
				actor_name VARCHAR(128) NOT NULL DEFAULT '',
				action VARCHAR(32) NOT NULL,
				target_name VARCHAR(255) NOT NULL DEFAULT '',
				target_path VARCHAR(1024) NOT NULL DEFAULT '',
				metadata_json TEXT NOT NULL DEFAULT '{}',
				created_at BIGINT NOT NULL
			)`,
			`CREATE INDEX IF NOT EXISTS idx_space_activities_space_created ON space_activities (space_id, created_at)`,
			`CREATE INDEX IF NOT EXISTS idx_space_activities_space_action ON space_activities (space_id, action, created_at)`,
			`CREATE TABLE IF NOT EXISTS share_picks (
				id VARCHAR(64) PRIMARY KEY,
				share_id BIGINT NOT NULL,
				file_id BIGINT NOT NULL,
				file_name VARCHAR(255) NOT NULL DEFAULT '',
				guest_key VARCHAR(64) NOT NULL,
				guest_name VARCHAR(128) NOT NULL DEFAULT '',
				note TEXT NOT NULL DEFAULT '',
				created_at BIGINT NOT NULL,
				updated_at BIGINT NOT NULL
			)`,
			`CREATE UNIQUE INDEX IF NOT EXISTS idx_share_picks_unique ON share_picks (share_id, file_id, guest_key)`,
			`CREATE INDEX IF NOT EXISTS idx_share_picks_share_created ON share_picks (share_id, created_at)`,
		}
	default:
		// SQLite
		stmts = []string{
			`CREATE TABLE IF NOT EXISTS file_comments (
				id TEXT PRIMARY KEY,
				file_id INTEGER NOT NULL,
				space_id INTEGER NOT NULL DEFAULT 0,
				share_id INTEGER NOT NULL DEFAULT 0,
				parent_id TEXT NOT NULL DEFAULT '',
				author_id INTEGER NOT NULL DEFAULT 0,
				author_name TEXT NOT NULL DEFAULT '',
				guest_name TEXT NOT NULL DEFAULT '',
				body TEXT NOT NULL,
				timestamp_sec REAL NULL,
				anchor_x REAL NULL,
				anchor_y REAL NULL,
				resolved_at INTEGER NOT NULL DEFAULT 0,
				resolved_by INTEGER NOT NULL DEFAULT 0,
				created_at INTEGER NOT NULL,
				updated_at INTEGER NOT NULL,
				deleted_at INTEGER NOT NULL DEFAULT 0
			)`,
			`CREATE INDEX IF NOT EXISTS idx_file_comments_file_created ON file_comments (file_id, deleted_at, created_at)`,
			`CREATE INDEX IF NOT EXISTS idx_file_comments_share_created ON file_comments (share_id, deleted_at, created_at)`,
			`CREATE INDEX IF NOT EXISTS idx_file_comments_parent ON file_comments (parent_id)`,
			`CREATE TABLE IF NOT EXISTS space_activities (
				id TEXT PRIMARY KEY,
				space_id INTEGER NOT NULL,
				actor_id INTEGER NOT NULL DEFAULT 0,
				actor_name TEXT NOT NULL DEFAULT '',
				action TEXT NOT NULL,
				target_name TEXT NOT NULL DEFAULT '',
				target_path TEXT NOT NULL DEFAULT '',
				metadata_json TEXT NOT NULL DEFAULT '{}',
				created_at INTEGER NOT NULL
			)`,
			`CREATE INDEX IF NOT EXISTS idx_space_activities_space_created ON space_activities (space_id, created_at)`,
			`CREATE INDEX IF NOT EXISTS idx_space_activities_space_action ON space_activities (space_id, action, created_at)`,
			`CREATE TABLE IF NOT EXISTS share_picks (
				id TEXT PRIMARY KEY,
				share_id INTEGER NOT NULL,
				file_id INTEGER NOT NULL,
				file_name TEXT NOT NULL DEFAULT '',
				guest_key TEXT NOT NULL,
				guest_name TEXT NOT NULL DEFAULT '',
				note TEXT NOT NULL DEFAULT '',
				created_at INTEGER NOT NULL,
				updated_at INTEGER NOT NULL
			)`,
			`CREATE UNIQUE INDEX IF NOT EXISTS idx_share_picks_unique ON share_picks (share_id, file_id, guest_key)`,
			`CREATE INDEX IF NOT EXISTS idx_share_picks_share_created ON share_picks (share_id, created_at)`,
		}
	}

	for _, stmt := range stmts {
		if _, err := client.ExecContext(ctx, stmt); err != nil {
			return fmt.Errorf("apply collaboration schema statement: %w", err)
		}
	}
	return nil
}

func (s *CollaborationStore) bindQuery(query string) string {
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

func newCollabID(prefix string) (string, error) {
	var b [12]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", err
	}
	return prefix + "_" + hex.EncodeToString(b[:]), nil
}

func truncateCollabRunes(s string, maxRunes int) string {
	s = strings.TrimSpace(s)
	runes := []rune(s)
	if len(runes) <= maxRunes {
		return s
	}
	return string(runes[:maxRunes])
}

func nullableFloatArg(v *float64) any {
	if v == nil {
		return nil
	}
	return *v
}

func scanCommentRow(rows *sql.Rows) (*FileCommentRecord, error) {
	var rec FileCommentRecord
	var ts, ax, ay sql.NullFloat64
	if err := rows.Scan(
		&rec.ID,
		&rec.FileID,
		&rec.SpaceID,
		&rec.ShareID,
		&rec.ParentID,
		&rec.AuthorID,
		&rec.AuthorName,
		&rec.GuestName,
		&rec.Body,
		&ts,
		&ax,
		&ay,
		&rec.ResolvedAt,
		&rec.ResolvedBy,
		&rec.CreatedAt,
		&rec.UpdatedAt,
		&rec.DeletedAt,
	); err != nil {
		return nil, err
	}
	if ts.Valid {
		v := ts.Float64
		rec.TimestampSec = &v
	}
	if ax.Valid {
		v := ax.Float64
		rec.AnchorX = &v
	}
	if ay.Valid {
		v := ay.Float64
		rec.AnchorY = &v
	}
	return &rec, nil
}

// CreateComment inserts a new file comment or reply.
func (s *CollaborationStore) CreateComment(ctx context.Context, rec *FileCommentRecord) (*FileCommentRecord, error) {
	if s == nil || s.client == nil {
		return nil, errors.New("nil collaboration store")
	}
	if rec == nil || rec.FileID <= 0 {
		return nil, errors.New("file_id is required")
	}
	if rec.ID == "" {
		id, err := newCollabID("cmt")
		if err != nil {
			return nil, err
		}
		rec.ID = id
	}
	now := time.Now().Unix()
	if rec.CreatedAt <= 0 {
		rec.CreatedAt = now
	}
	if rec.UpdatedAt <= 0 {
		rec.UpdatedAt = now
	}
	rec.AuthorName = truncateCollabRunes(rec.AuthorName, 120)
	rec.GuestName = truncateCollabRunes(rec.GuestName, 120)
	rec.Body = truncateCollabRunes(rec.Body, 2000)
	rec.ParentID = strings.TrimSpace(rec.ParentID)

	q := s.bindQuery(`INSERT INTO file_comments
		(id, file_id, space_id, share_id, parent_id, author_id, author_name, guest_name, body,
		 timestamp_sec, anchor_x, anchor_y, resolved_at, resolved_by, created_at, updated_at, deleted_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`)
	if _, err := s.client.ExecContext(ctx, q,
		rec.ID, rec.FileID, rec.SpaceID, rec.ShareID, rec.ParentID,
		rec.AuthorID, rec.AuthorName, rec.GuestName, rec.Body,
		nullableFloatArg(rec.TimestampSec), nullableFloatArg(rec.AnchorX), nullableFloatArg(rec.AnchorY),
		rec.ResolvedAt, rec.ResolvedBy, rec.CreatedAt, rec.UpdatedAt, 0,
	); err != nil {
		return nil, err
	}
	return rec, nil
}

// GetCommentByID returns a non-deleted file comment by ID.
func (s *CollaborationStore) GetCommentByID(ctx context.Context, id string) (*FileCommentRecord, error) {
	q := s.bindQuery(`SELECT id, file_id, space_id, share_id, parent_id, author_id, author_name, guest_name, body,
		timestamp_sec, anchor_x, anchor_y, resolved_at, resolved_by, created_at, updated_at, deleted_at
		FROM file_comments WHERE id = ? AND deleted_at = 0`)
	rows, err := s.client.QueryContext(ctx, q, strings.TrimSpace(id))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	if !rows.Next() {
		if err := rows.Err(); err != nil {
			return nil, err
		}
		return nil, ErrCommentNotFound
	}
	rec, err := scanCommentRow(rows)
	if err != nil {
		return nil, err
	}
	return rec, rows.Err()
}

// ListFileComments returns all non-deleted comments for a file ordered chronologically.
func (s *CollaborationStore) ListFileComments(ctx context.Context, fileID int) ([]*FileCommentRecord, error) {
	q := s.bindQuery(`SELECT id, file_id, space_id, share_id, parent_id, author_id, author_name, guest_name, body,
		timestamp_sec, anchor_x, anchor_y, resolved_at, resolved_by, created_at, updated_at, deleted_at
		FROM file_comments
		WHERE file_id = ? AND deleted_at = 0
		ORDER BY created_at ASC, id ASC`)
	rows, err := s.client.QueryContext(ctx, q, fileID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := make([]*FileCommentRecord, 0)
	for rows.Next() {
		rec, err := scanCommentRow(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, rec)
	}
	return out, rows.Err()
}

// ListShareComments returns all non-deleted comments created under a public share.
func (s *CollaborationStore) ListShareComments(ctx context.Context, shareID int) ([]*FileCommentRecord, error) {
	q := s.bindQuery(`SELECT id, file_id, space_id, share_id, parent_id, author_id, author_name, guest_name, body,
		timestamp_sec, anchor_x, anchor_y, resolved_at, resolved_by, created_at, updated_at, deleted_at
		FROM file_comments
		WHERE share_id = ? AND deleted_at = 0
		ORDER BY created_at ASC, id ASC`)
	rows, err := s.client.QueryContext(ctx, q, shareID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := make([]*FileCommentRecord, 0)
	for rows.Next() {
		rec, err := scanCommentRow(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, rec)
	}
	return out, rows.Err()
}

// SetCommentResolved marks a comment thread resolved or reopened.
func (s *CollaborationStore) SetCommentResolved(ctx context.Context, fileID int, commentID string, resolved bool, actorID int, nowUnix int64) (*FileCommentRecord, error) {
	if nowUnix <= 0 {
		nowUnix = time.Now().Unix()
	}
	resolvedAt := int64(0)
	resolvedBy := 0
	if resolved {
		resolvedAt = nowUnix
		resolvedBy = actorID
	}
	q := s.bindQuery(`UPDATE file_comments
		SET resolved_at = ?, resolved_by = ?, updated_at = ?
		WHERE id = ? AND file_id = ? AND deleted_at = 0`)
	res, err := s.client.ExecContext(ctx, q, resolvedAt, resolvedBy, nowUnix, strings.TrimSpace(commentID), fileID)
	if err != nil {
		return nil, err
	}
	affected, err := res.RowsAffected()
	if err == nil && affected == 0 {
		return nil, ErrCommentNotFound
	}
	return s.GetCommentByID(ctx, commentID)
}

// SoftDeleteComment marks a comment (and its direct replies) as deleted.
func (s *CollaborationStore) SoftDeleteComment(ctx context.Context, fileID int, commentID string, nowUnix int64) error {
	if nowUnix <= 0 {
		nowUnix = time.Now().Unix()
	}
	id := strings.TrimSpace(commentID)
	q := s.bindQuery(`UPDATE file_comments
		SET deleted_at = ?, updated_at = ?
		WHERE file_id = ? AND deleted_at = 0 AND (id = ? OR parent_id = ?)`)
	res, err := s.client.ExecContext(ctx, q, nowUnix, nowUnix, fileID, id, id)
	if err != nil {
		return err
	}
	affected, err := res.RowsAffected()
	if err == nil && affected == 0 {
		return ErrCommentNotFound
	}
	return nil
}

// RecordSpaceActivity inserts an activity record into space_activities.
func (s *CollaborationStore) RecordSpaceActivity(ctx context.Context, rec *SpaceActivityRecord) (*SpaceActivityRecord, error) {
	if s == nil || s.client == nil {
		return nil, errors.New("nil collaboration store")
	}
	if rec == nil || rec.SpaceID <= 0 || strings.TrimSpace(rec.Action) == "" {
		return nil, errors.New("space_id and action are required")
	}
	if rec.ID == "" {
		id, err := newCollabID("act")
		if err != nil {
			return nil, err
		}
		rec.ID = id
	}
	if rec.CreatedAt <= 0 {
		rec.CreatedAt = time.Now().Unix()
	}
	rec.ActorName = truncateCollabRunes(rec.ActorName, 120)
	rec.Action = truncateCollabRunes(rec.Action, 32)
	rec.TargetName = truncateCollabRunes(rec.TargetName, 250)
	rec.TargetPath = truncateCollabRunes(rec.TargetPath, 1000)
	if strings.TrimSpace(rec.MetadataJSON) == "" {
		rec.MetadataJSON = "{}"
	}

	q := s.bindQuery(`INSERT INTO space_activities
		(id, space_id, actor_id, actor_name, action, target_name, target_path, metadata_json, created_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)`)
	if _, err := s.client.ExecContext(ctx, q,
		rec.ID, rec.SpaceID, rec.ActorID, rec.ActorName, rec.Action,
		rec.TargetName, rec.TargetPath, rec.MetadataJSON, rec.CreatedAt,
	); err != nil {
		return nil, err
	}
	return rec, nil
}

// ListSpaceActivities returns paginated space activities ordered newest first.
func (s *CollaborationStore) ListSpaceActivities(ctx context.Context, spaceID int, actionFilter string, page, pageSize int) ([]*SpaceActivityRecord, *PaginationResults, error) {
	if page < 1 {
		page = 1
	}
	if pageSize <= 0 {
		pageSize = 30
	}
	if pageSize > 100 {
		pageSize = 100
	}

	var conds = []string{"space_id = ?"}
	var args = []any{spaceID}
	if af := strings.TrimSpace(actionFilter); af != "" && af != "all" {
		conds = append(conds, "action = ?")
		args = append(args, af)
	}
	whereClause := "WHERE " + strings.Join(conds, " AND ")

	countQ := s.bindQuery(fmt.Sprintf(`SELECT COUNT(*) FROM space_activities %s`, whereClause))
	countRows, err := s.client.QueryContext(ctx, countQ, args...)
	if err != nil {
		return nil, nil, err
	}
	var total int
	if countRows.Next() {
		if err := countRows.Scan(&total); err != nil {
			_ = countRows.Close()
			return nil, nil, err
		}
	}
	if err := countRows.Close(); err != nil {
		return nil, nil, err
	}

	offset := (page - 1) * pageSize
	listQ := s.bindQuery(fmt.Sprintf(`SELECT id, space_id, actor_id, actor_name, action, target_name, target_path, metadata_json, created_at
		FROM space_activities
		%s
		ORDER BY created_at DESC, id DESC
		LIMIT ? OFFSET ?`, whereClause))
	listArgs := append(append([]any(nil), args...), pageSize, offset)

	rows, err := s.client.QueryContext(ctx, listQ, listArgs...)
	if err != nil {
		return nil, nil, err
	}
	defer rows.Close()

	out := make([]*SpaceActivityRecord, 0, pageSize)
	for rows.Next() {
		var rec SpaceActivityRecord
		if err := rows.Scan(
			&rec.ID,
			&rec.SpaceID,
			&rec.ActorID,
			&rec.ActorName,
			&rec.Action,
			&rec.TargetName,
			&rec.TargetPath,
			&rec.MetadataJSON,
			&rec.CreatedAt,
		); err != nil {
			return nil, nil, err
		}
		out = append(out, &rec)
	}
	if err := rows.Err(); err != nil {
		return nil, nil, err
	}

	return out, &PaginationResults{
		Page:       page - 1,
		PageSize:   pageSize,
		TotalItems: total,
	}, nil
}

// UpsertSharePick idempotently inserts or updates a visitor's pick for (share_id, file_id, guest_key).
func (s *CollaborationStore) UpsertSharePick(ctx context.Context, rec *SharePickRecord) (*SharePickRecord, error) {
	if s == nil || s.client == nil {
		return nil, errors.New("nil collaboration store")
	}
	if rec == nil || rec.ShareID <= 0 || rec.FileID <= 0 || strings.TrimSpace(rec.GuestKey) == "" {
		return nil, errors.New("share_id, file_id, and guest_key are required")
	}
	now := time.Now().Unix()
	rec.FileName = truncateCollabRunes(rec.FileName, 250)
	rec.GuestKey = truncateCollabRunes(rec.GuestKey, 64)
	rec.GuestName = truncateCollabRunes(rec.GuestName, 120)
	rec.Note = truncateCollabRunes(rec.Note, 500)

	existing, err := s.getSharePick(ctx, rec.ShareID, rec.FileID, rec.GuestKey)
	if err == nil && existing != nil {
		q := s.bindQuery(`UPDATE share_picks
			SET file_name = ?, guest_name = ?, note = ?, updated_at = ?
			WHERE id = ?`)
		if _, err := s.client.ExecContext(ctx, q, rec.FileName, rec.GuestName, rec.Note, now, existing.ID); err != nil {
			return nil, err
		}
		existing.FileName = rec.FileName
		existing.GuestName = rec.GuestName
		existing.Note = rec.Note
		existing.UpdatedAt = now
		return existing, nil
	}
	if err != nil && !errors.Is(err, ErrSharePickNotFound) {
		return nil, err
	}

	if rec.ID == "" {
		id, err := newCollabID("pck")
		if err != nil {
			return nil, err
		}
		rec.ID = id
	}
	if rec.CreatedAt <= 0 {
		rec.CreatedAt = now
	}
	rec.UpdatedAt = now

	q := s.bindQuery(`INSERT INTO share_picks
		(id, share_id, file_id, file_name, guest_key, guest_name, note, created_at, updated_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)`)
	if _, err := s.client.ExecContext(ctx, q,
		rec.ID, rec.ShareID, rec.FileID, rec.FileName, rec.GuestKey, rec.GuestName, rec.Note, rec.CreatedAt, rec.UpdatedAt,
	); err != nil {
		// Handle concurrent unique insert gracefully by updating the winning row.
		if retryExisting, retryErr := s.getSharePick(ctx, rec.ShareID, rec.FileID, rec.GuestKey); retryErr == nil && retryExisting != nil {
			uq := s.bindQuery(`UPDATE share_picks
				SET file_name = ?, guest_name = ?, note = ?, updated_at = ?
				WHERE id = ?`)
			if _, uErr := s.client.ExecContext(ctx, uq, rec.FileName, rec.GuestName, rec.Note, now, retryExisting.ID); uErr != nil {
				return nil, uErr
			}
			retryExisting.FileName = rec.FileName
			retryExisting.GuestName = rec.GuestName
			retryExisting.Note = rec.Note
			retryExisting.UpdatedAt = now
			return retryExisting, nil
		}
		return nil, err
	}
	return rec, nil
}

func (s *CollaborationStore) getSharePick(ctx context.Context, shareID, fileID int, guestKey string) (*SharePickRecord, error) {
	q := s.bindQuery(`SELECT id, share_id, file_id, file_name, guest_key, guest_name, note, created_at, updated_at
		FROM share_picks WHERE share_id = ? AND file_id = ? AND guest_key = ?`)
	rows, err := s.client.QueryContext(ctx, q, shareID, fileID, guestKey)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	if !rows.Next() {
		if err := rows.Err(); err != nil {
			return nil, err
		}
		return nil, ErrSharePickNotFound
	}
	var rec SharePickRecord
	if err := rows.Scan(&rec.ID, &rec.ShareID, &rec.FileID, &rec.FileName, &rec.GuestKey, &rec.GuestName, &rec.Note, &rec.CreatedAt, &rec.UpdatedAt); err != nil {
		return nil, err
	}
	return &rec, rows.Err()
}

// DeleteSharePick removes a visitor's pick for (share_id, file_id, guest_key).
func (s *CollaborationStore) DeleteSharePick(ctx context.Context, shareID, fileID int, guestKey string) error {
	q := s.bindQuery(`DELETE FROM share_picks WHERE share_id = ? AND file_id = ? AND guest_key = ?`)
	_, err := s.client.ExecContext(ctx, q, shareID, fileID, strings.TrimSpace(guestKey))
	return err
}

// ListSharePicks returns all picks for a share ordered by creation time.
func (s *CollaborationStore) ListSharePicks(ctx context.Context, shareID int) ([]*SharePickRecord, error) {
	q := s.bindQuery(`SELECT id, share_id, file_id, file_name, guest_key, guest_name, note, created_at, updated_at
		FROM share_picks WHERE share_id = ?
		ORDER BY created_at DESC, id DESC`)
	rows, err := s.client.QueryContext(ctx, q, shareID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := make([]*SharePickRecord, 0)
	for rows.Next() {
		var rec SharePickRecord
		if err := rows.Scan(&rec.ID, &rec.ShareID, &rec.FileID, &rec.FileName, &rec.GuestKey, &rec.GuestName, &rec.Note, &rec.CreatedAt, &rec.UpdatedAt); err != nil {
			return nil, err
		}
		out = append(out, &rec)
	}
	return out, rows.Err()
}
