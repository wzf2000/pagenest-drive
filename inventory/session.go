package inventory

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"

	"entgo.io/ent/dialect"
	"github.com/ua-parser/uap-go/uaparser"
	"github.com/wzf2000/pagenest-drive/ent"
	"github.com/wzf2000/pagenest-drive/pkg/cache"
	"github.com/wzf2000/pagenest-drive/pkg/logging"
)

var (
	// ErrSessionNotFound indicates a user_sessions record does not exist.
	ErrSessionNotFound = errors.New("session not found")
)

// UserSessionRecord persists an active or revoked login session tied to a JWT root_token_id.
type UserSessionRecord struct {
	ID          string `json:"id"`
	RootTokenID string `json:"root_token_id"`
	UserID      int    `json:"user_id"`
	UserEmail   string `json:"user_email,omitempty"`
	UserNick    string `json:"user_nick,omitempty"`
	IP          string `json:"ip"`
	UserAgent   string `json:"user_agent"`
	DeviceLabel string `json:"device_label"`
	LoginMethod string `json:"login_method"`
	CreatedAt   int64  `json:"created_at"`
	LastSeenAt  int64  `json:"last_seen_at"`
	ExpiresAt   int64  `json:"expires_at"`
	RevokedAt   int64  `json:"revoked_at"`
}

// SessionListFilter defines query constraints for admin session listing.
type SessionListFilter struct {
	UserID         *int
	Query          string
	IP             string
	IncludeRevoked bool
	Page           int
	PageSize       int
	NowUnix        int64
}

// SessionStore provides SQLite/MySQL/PostgreSQL-compatible persistence for user_sessions.
type SessionStore struct {
	client *ent.Client
}

// NewSessionStore constructs a SessionStore backed by the shared ent.Client.
func NewSessionStore(client *ent.Client) *SessionStore {
	return &SessionStore{client: client}
}

// EnsureSessionSchemaExtensions idempotently creates the user_sessions table and indexes
// across SQLite, MySQL/MariaDB, and PostgreSQL.
func EnsureSessionSchemaExtensions(ctx context.Context, _ logging.Logger, client *ent.Client) error {
	if client == nil {
		return errors.New("nil database client")
	}

	var stmts []string
	switch client.Dialect() {
	case dialect.MySQL:
		stmts = []string{
			`CREATE TABLE IF NOT EXISTS user_sessions (
				id VARCHAR(64) NOT NULL,
				root_token_id VARCHAR(64) NOT NULL,
				user_id BIGINT NOT NULL,
				ip VARCHAR(128) NOT NULL DEFAULT '',
				user_agent VARCHAR(512) NOT NULL DEFAULT '',
				device_label VARCHAR(255) NOT NULL DEFAULT '',
				login_method VARCHAR(32) NOT NULL DEFAULT 'password',
				created_at BIGINT NOT NULL,
				last_seen_at BIGINT NOT NULL,
				expires_at BIGINT NOT NULL,
				revoked_at BIGINT NOT NULL DEFAULT 0,
				PRIMARY KEY (id),
				UNIQUE INDEX idx_user_sessions_root_token_id (root_token_id),
				INDEX idx_user_sessions_user_id (user_id, revoked_at, last_seen_at),
				INDEX idx_user_sessions_expires_at (expires_at)
			) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_unicode_ci`,
		}
	case dialect.Postgres:
		stmts = []string{
			`CREATE TABLE IF NOT EXISTS user_sessions (
				id VARCHAR(64) PRIMARY KEY,
				root_token_id VARCHAR(64) NOT NULL,
				user_id BIGINT NOT NULL,
				ip VARCHAR(128) NOT NULL DEFAULT '',
				user_agent VARCHAR(512) NOT NULL DEFAULT '',
				device_label VARCHAR(255) NOT NULL DEFAULT '',
				login_method VARCHAR(32) NOT NULL DEFAULT 'password',
				created_at BIGINT NOT NULL,
				last_seen_at BIGINT NOT NULL,
				expires_at BIGINT NOT NULL,
				revoked_at BIGINT NOT NULL DEFAULT 0
			)`,
			`CREATE UNIQUE INDEX IF NOT EXISTS idx_user_sessions_root_token_id ON user_sessions (root_token_id)`,
			`CREATE INDEX IF NOT EXISTS idx_user_sessions_user_id ON user_sessions (user_id, revoked_at, last_seen_at)`,
			`CREATE INDEX IF NOT EXISTS idx_user_sessions_expires_at ON user_sessions (expires_at)`,
		}
	default:
		// SQLite
		stmts = []string{
			`CREATE TABLE IF NOT EXISTS user_sessions (
				id TEXT PRIMARY KEY,
				root_token_id TEXT NOT NULL,
				user_id INTEGER NOT NULL,
				ip TEXT NOT NULL DEFAULT '',
				user_agent TEXT NOT NULL DEFAULT '',
				device_label TEXT NOT NULL DEFAULT '',
				login_method TEXT NOT NULL DEFAULT 'password',
				created_at INTEGER NOT NULL,
				last_seen_at INTEGER NOT NULL,
				expires_at INTEGER NOT NULL,
				revoked_at INTEGER NOT NULL DEFAULT 0
			)`,
			`CREATE UNIQUE INDEX IF NOT EXISTS idx_user_sessions_root_token_id ON user_sessions (root_token_id)`,
			`CREATE INDEX IF NOT EXISTS idx_user_sessions_user_id ON user_sessions (user_id, revoked_at, last_seen_at)`,
			`CREATE INDEX IF NOT EXISTS idx_user_sessions_expires_at ON user_sessions (expires_at)`,
		}
	}

	for _, stmt := range stmts {
		if _, err := client.ExecContext(ctx, stmt); err != nil {
			return fmt.Errorf("apply user_sessions schema statement: %w", err)
		}
	}
	return nil
}

const (
	sessionSeenCachePrefix   = "session_seen_"
	sessionSeenThrottleSec   = 300
	sessionRevokeCachePrefix = "jwt_revoke_"
)

var (
	defaultUAParserOnce sync.Once
	defaultUAParserInst *uaparser.Parser
)

// DefaultUAParser returns a lazily initialized singleton uap-go parser.
func DefaultUAParser() *uaparser.Parser {
	defaultUAParserOnce.Do(func() {
		defaultUAParserInst = uaparser.NewFromSaved()
	})
	return defaultUAParserInst
}

// FormatDeviceLabel parses a User-Agent string with uap-go into a concise human-readable label.
func FormatDeviceLabel(parser *uaparser.Parser, ua string) string {
	trimmed := strings.TrimSpace(ua)
	if trimmed == "" {
		return "Unknown device"
	}
	if parser == nil {
		parser = DefaultUAParser()
	}
	client := parser.Parse(trimmed)
	browser := ""
	if client != nil && client.UserAgent != nil {
		fam := strings.TrimSpace(client.UserAgent.Family)
		if fam != "" && !strings.EqualFold(fam, "Other") {
			maj := strings.TrimSpace(client.UserAgent.Major)
			if maj != "" {
				browser = fam + " " + maj
			} else {
				browser = fam
			}
		}
	}

	osLabel := ""
	if client != nil && client.Os != nil {
		osFam := strings.TrimSpace(client.Os.Family)
		if osFam != "" && !strings.EqualFold(osFam, "Other") {
			if strings.EqualFold(osFam, "Mac OS X") {
				osFam = "macOS"
			}
			osLabel = osFam
		}
	}

	label := ""
	switch {
	case browser != "" && osLabel != "":
		label = browser + " · " + osLabel
	case browser != "":
		label = browser
	case osLabel != "":
		label = osLabel
	default:
		if len(trimmed) > 48 {
			label = trimmed[:48]
		} else {
			label = trimmed
		}
	}
	if len(label) > 240 {
		return label[:240]
	}
	return label
}

func truncateSessionStr(s string, maxLen int) string {
	s = strings.TrimSpace(s)
	if len(s) <= maxLen {
		return s
	}
	return s[:maxLen]
}

func newSessionRecordID() (string, error) {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", err
	}
	return "sess_" + hex.EncodeToString(b[:]), nil
}

func (s *SessionStore) bindQuery(query string) string {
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

// Upsert inserts a new user session or updates an existing active session matching root_token_id.
func (s *SessionStore) Upsert(ctx context.Context, rec *UserSessionRecord) (*UserSessionRecord, error) {
	if s == nil || s.client == nil {
		return nil, errors.New("nil session store")
	}
	if rec.RootTokenID == "" || rec.UserID <= 0 {
		return nil, errors.New("root_token_id and user_id are required")
	}

	now := time.Now().Unix()
	if rec.CreatedAt <= 0 {
		rec.CreatedAt = now
	}
	if rec.LastSeenAt <= 0 {
		rec.LastSeenAt = now
	}
	if rec.ExpiresAt <= 0 {
		rec.ExpiresAt = now + 86400
	}
	if strings.TrimSpace(rec.LoginMethod) == "" {
		rec.LoginMethod = "password"
	}
	rec.IP = truncateSessionStr(rec.IP, 120)
	rec.UserAgent = truncateSessionStr(rec.UserAgent, 500)
	rec.DeviceLabel = truncateSessionStr(rec.DeviceLabel, 240)
	rec.LoginMethod = truncateSessionStr(rec.LoginMethod, 32)

	existing, err := s.GetByRootTokenID(ctx, rec.RootTokenID)
	if err == nil && existing != nil {
		q := s.bindQuery(`UPDATE user_sessions
			SET ip = ?, user_agent = ?, device_label = ?, last_seen_at = ?, expires_at = ?
			WHERE root_token_id = ?`)
		if _, err := s.client.ExecContext(ctx, q,
			rec.IP, rec.UserAgent, rec.DeviceLabel, rec.LastSeenAt, rec.ExpiresAt, rec.RootTokenID,
		); err != nil {
			return nil, err
		}
		rec.ID = existing.ID
		rec.CreatedAt = existing.CreatedAt
		rec.RevokedAt = existing.RevokedAt
		return rec, nil
	}
	if err != nil && !errors.Is(err, ErrSessionNotFound) {
		return nil, err
	}

	if rec.ID == "" {
		id, err := newSessionRecordID()
		if err != nil {
			return nil, err
		}
		rec.ID = id
	}

	q := s.bindQuery(`INSERT INTO user_sessions
		(id, root_token_id, user_id, ip, user_agent, device_label, login_method, created_at, last_seen_at, expires_at, revoked_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`)
	if _, err := s.client.ExecContext(ctx, q,
		rec.ID, rec.RootTokenID, rec.UserID, rec.IP, rec.UserAgent, rec.DeviceLabel, rec.LoginMethod,
		rec.CreatedAt, rec.LastSeenAt, rec.ExpiresAt, rec.RevokedAt,
	); err != nil {
		return nil, err
	}
	return rec, nil
}

// TouchLastSeen updates last_seen_at (and latest IP/UA if provided) for an active session.
func (s *SessionStore) TouchLastSeen(ctx context.Context, rootTokenID, ip, ua, deviceLabel string, nowUnix int64) error {
	if s == nil || s.client == nil || rootTokenID == "" {
		return nil
	}
	if nowUnix <= 0 {
		nowUnix = time.Now().Unix()
	}
	ip = truncateSessionStr(ip, 120)
	ua = truncateSessionStr(ua, 500)
	deviceLabel = truncateSessionStr(deviceLabel, 240)
	if ip != "" || ua != "" {
		q := s.bindQuery(`UPDATE user_sessions
			SET last_seen_at = ?,
				ip = CASE WHEN ? <> '' THEN ? ELSE ip END,
				user_agent = CASE WHEN ? <> '' THEN ? ELSE user_agent END,
				device_label = CASE WHEN ? <> '' THEN ? ELSE device_label END
			WHERE root_token_id = ? AND revoked_at = 0`)
		_, err := s.client.ExecContext(ctx, q, nowUnix, ip, ip, ua, ua, deviceLabel, deviceLabel, rootTokenID)
		return err
	}
	q := s.bindQuery(`UPDATE user_sessions SET last_seen_at = ? WHERE root_token_id = ? AND revoked_at = 0`)
	_, err := s.client.ExecContext(ctx, q, nowUnix, rootTokenID)
	return err
}

// ExtendExpiry extends expires_at and refreshes metadata when a refresh token rotates.
func (s *SessionStore) ExtendExpiry(ctx context.Context, rootTokenID, ip, ua, deviceLabel string, expiresAtUnix, nowUnix int64) error {
	if s == nil || s.client == nil || rootTokenID == "" {
		return nil
	}
	if nowUnix <= 0 {
		nowUnix = time.Now().Unix()
	}
	ip = truncateSessionStr(ip, 120)
	ua = truncateSessionStr(ua, 500)
	deviceLabel = truncateSessionStr(deviceLabel, 240)
	q := s.bindQuery(`UPDATE user_sessions
		SET last_seen_at = ?,
			expires_at = ?,
			ip = CASE WHEN ? <> '' THEN ? ELSE ip END,
			user_agent = CASE WHEN ? <> '' THEN ? ELSE user_agent END,
			device_label = CASE WHEN ? <> '' THEN ? ELSE device_label END
		WHERE root_token_id = ? AND revoked_at = 0`)
	_, err := s.client.ExecContext(ctx, q, nowUnix, expiresAtUnix, ip, ip, ua, ua, deviceLabel, deviceLabel, rootTokenID)
	return err
}

// GetByID fetches a session record by its primary ID.
func (s *SessionStore) GetByID(ctx context.Context, id string) (*UserSessionRecord, error) {
	q := s.bindQuery(`SELECT s.id, s.root_token_id, s.user_id, COALESCE(u.email, ''), COALESCE(u.nick, ''),
		s.ip, s.user_agent, s.device_label, s.login_method, s.created_at, s.last_seen_at, s.expires_at, s.revoked_at
		FROM user_sessions s
		LEFT JOIN users u ON u.id = s.user_id
		WHERE s.id = ?`)
	return s.queryOne(ctx, q, id)
}

// GetByRootTokenID fetches a session record by its JWT root_token_id.
func (s *SessionStore) GetByRootTokenID(ctx context.Context, rootTokenID string) (*UserSessionRecord, error) {
	q := s.bindQuery(`SELECT s.id, s.root_token_id, s.user_id, COALESCE(u.email, ''), COALESCE(u.nick, ''),
		s.ip, s.user_agent, s.device_label, s.login_method, s.created_at, s.last_seen_at, s.expires_at, s.revoked_at
		FROM user_sessions s
		LEFT JOIN users u ON u.id = s.user_id
		WHERE s.root_token_id = ?`)
	return s.queryOne(ctx, q, rootTokenID)
}

func (s *SessionStore) queryOne(ctx context.Context, query string, args ...any) (*UserSessionRecord, error) {
	rows, err := s.client.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	if !rows.Next() {
		if err := rows.Err(); err != nil {
			return nil, err
		}
		return nil, ErrSessionNotFound
	}
	rec, err := scanSessionRow(rows)
	if err != nil {
		return nil, err
	}
	return rec, rows.Err()
}

// ListActiveByUser returns non-revoked, non-expired sessions for a user.
func (s *SessionStore) ListActiveByUser(ctx context.Context, userID int, nowUnix int64) ([]*UserSessionRecord, error) {
	if nowUnix <= 0 {
		nowUnix = time.Now().Unix()
	}
	q := s.bindQuery(`SELECT s.id, s.root_token_id, s.user_id, '', '',
		s.ip, s.user_agent, s.device_label, s.login_method, s.created_at, s.last_seen_at, s.expires_at, s.revoked_at
		FROM user_sessions s
		WHERE s.user_id = ? AND s.revoked_at = 0 AND s.expires_at > ?
		ORDER BY s.last_seen_at DESC, s.created_at DESC`)
	rows, err := s.client.QueryContext(ctx, q, userID, nowUnix)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := make([]*UserSessionRecord, 0)
	for rows.Next() {
		rec, err := scanSessionRow(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, rec)
	}
	return out, rows.Err()
}

// ListAdmin returns paginated sessions across users matching optional filters.
func (s *SessionStore) ListAdmin(ctx context.Context, filter SessionListFilter) ([]*UserSessionRecord, *PaginationResults, error) {
	nowUnix := filter.NowUnix
	if nowUnix <= 0 {
		nowUnix = time.Now().Unix()
	}
	page := filter.Page
	if page < 1 {
		page = 1
	}
	pageSize := filter.PageSize
	if pageSize <= 0 {
		pageSize = 20
	}
	if pageSize > 100 {
		pageSize = 100
	}

	var conds []string
	var args []any

	if !filter.IncludeRevoked {
		conds = append(conds, "s.revoked_at = 0 AND s.expires_at > ?")
		args = append(args, nowUnix)
	}
	if filter.UserID != nil && *filter.UserID > 0 {
		conds = append(conds, "s.user_id = ?")
		args = append(args, *filter.UserID)
	}
	if ip := strings.TrimSpace(filter.IP); ip != "" {
		conds = append(conds, "LOWER(s.ip) LIKE ?")
		args = append(args, "%"+strings.ToLower(ip)+"%")
	}
	if q := strings.TrimSpace(filter.Query); q != "" {
		like := "%" + strings.ToLower(q) + "%"
		conds = append(conds, "(LOWER(COALESCE(u.email, '')) LIKE ? OR LOWER(COALESCE(u.nick, '')) LIKE ? OR LOWER(s.ip) LIKE ? OR LOWER(s.device_label) LIKE ? OR LOWER(s.login_method) LIKE ?)")
		args = append(args, like, like, like, like, like)
	}

	whereClause := ""
	if len(conds) > 0 {
		whereClause = "WHERE " + strings.Join(conds, " AND ")
	}

	countQ := s.bindQuery(fmt.Sprintf(`SELECT COUNT(*) FROM user_sessions s LEFT JOIN users u ON u.id = s.user_id %s`, whereClause))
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
	listQ := s.bindQuery(fmt.Sprintf(`SELECT s.id, s.root_token_id, s.user_id, COALESCE(u.email, ''), COALESCE(u.nick, ''),
		s.ip, s.user_agent, s.device_label, s.login_method, s.created_at, s.last_seen_at, s.expires_at, s.revoked_at
		FROM user_sessions s
		LEFT JOIN users u ON u.id = s.user_id
		%s
		ORDER BY s.last_seen_at DESC, s.created_at DESC
		LIMIT ? OFFSET ?`, whereClause))
	listArgs := append(append([]any(nil), args...), pageSize, offset)

	rows, err := s.client.QueryContext(ctx, listQ, listArgs...)
	if err != nil {
		return nil, nil, err
	}
	defer rows.Close()

	out := make([]*UserSessionRecord, 0, pageSize)
	for rows.Next() {
		rec, err := scanSessionRow(rows)
		if err != nil {
			return nil, nil, err
		}
		out = append(out, rec)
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

// RevokeByID marks a session revoked in the database.
func (s *SessionStore) RevokeByID(ctx context.Context, id string, revokedAtUnix int64) error {
	if revokedAtUnix <= 0 {
		revokedAtUnix = time.Now().Unix()
	}
	q := s.bindQuery(`UPDATE user_sessions SET revoked_at = ? WHERE id = ? AND revoked_at = 0`)
	_, err := s.client.ExecContext(ctx, q, revokedAtUnix, id)
	return err
}

// RevokeByRootTokenID marks a session revoked by root_token_id.
func (s *SessionStore) RevokeByRootTokenID(ctx context.Context, rootTokenID string, revokedAtUnix int64) error {
	if rootTokenID == "" {
		return nil
	}
	if revokedAtUnix <= 0 {
		revokedAtUnix = time.Now().Unix()
	}
	q := s.bindQuery(`UPDATE user_sessions SET revoked_at = ? WHERE root_token_id = ? AND revoked_at = 0`)
	_, err := s.client.ExecContext(ctx, q, revokedAtUnix, rootTokenID)
	return err
}

// RevokeOthersForUser marks all active sessions for userID except keepRootTokenID as revoked,
// and returns the revoked session records so the caller can publish KV revocation markers.
func (s *SessionStore) RevokeOthersForUser(ctx context.Context, userID int, keepRootTokenID string, revokedAtUnix int64) ([]*UserSessionRecord, error) {
	if revokedAtUnix <= 0 {
		revokedAtUnix = time.Now().Unix()
	}
	selectQ := s.bindQuery(`SELECT s.id, s.root_token_id, s.user_id, '', '',
		s.ip, s.user_agent, s.device_label, s.login_method, s.created_at, s.last_seen_at, s.expires_at, s.revoked_at
		FROM user_sessions s
		WHERE s.user_id = ? AND s.revoked_at = 0 AND s.root_token_id <> ?`)
	rows, err := s.client.QueryContext(ctx, selectQ, userID, keepRootTokenID)
	if err != nil {
		return nil, err
	}
	targets := make([]*UserSessionRecord, 0)
	for rows.Next() {
		rec, scanErr := scanSessionRow(rows)
		if scanErr != nil {
			_ = rows.Close()
			return nil, scanErr
		}
		targets = append(targets, rec)
	}
	if err := rows.Close(); err != nil {
		return nil, err
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	if len(targets) == 0 {
		return targets, nil
	}

	updQ := s.bindQuery(`UPDATE user_sessions SET revoked_at = ? WHERE user_id = ? AND revoked_at = 0 AND root_token_id <> ?`)
	if _, err := s.client.ExecContext(ctx, updQ, revokedAtUnix, userID, keepRootTokenID); err != nil {
		return nil, err
	}
	return targets, nil
}

// RevokeAllForUser marks all active sessions for userID revoked and returns the affected records.
func (s *SessionStore) RevokeAllForUser(ctx context.Context, userID int, revokedAtUnix int64) ([]*UserSessionRecord, error) {
	if revokedAtUnix <= 0 {
		revokedAtUnix = time.Now().Unix()
	}
	selectQ := s.bindQuery(`SELECT s.id, s.root_token_id, s.user_id, '', '',
		s.ip, s.user_agent, s.device_label, s.login_method, s.created_at, s.last_seen_at, s.expires_at, s.revoked_at
		FROM user_sessions s
		WHERE s.user_id = ? AND s.revoked_at = 0`)
	rows, err := s.client.QueryContext(ctx, selectQ, userID)
	if err != nil {
		return nil, err
	}
	targets := make([]*UserSessionRecord, 0)
	for rows.Next() {
		rec, scanErr := scanSessionRow(rows)
		if scanErr != nil {
			_ = rows.Close()
			return nil, scanErr
		}
		targets = append(targets, rec)
	}
	if err := rows.Close(); err != nil {
		return nil, err
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	if len(targets) == 0 {
		return targets, nil
	}

	updQ := s.bindQuery(`UPDATE user_sessions SET revoked_at = ? WHERE user_id = ? AND revoked_at = 0`)
	if _, err := s.client.ExecContext(ctx, updQ, revokedAtUnix, userID); err != nil {
		return nil, err
	}
	return targets, nil
}

func scanSessionRow(rows *sql.Rows) (*UserSessionRecord, error) {
	var rec UserSessionRecord
	if err := rows.Scan(
		&rec.ID,
		&rec.RootTokenID,
		&rec.UserID,
		&rec.UserEmail,
		&rec.UserNick,
		&rec.IP,
		&rec.UserAgent,
		&rec.DeviceLabel,
		&rec.LoginMethod,
		&rec.CreatedAt,
		&rec.LastSeenAt,
		&rec.ExpiresAt,
		&rec.RevokedAt,
	); err != nil {
		return nil, err
	}
	return &rec, nil
}

// RecordSession persists a newly issued login session into user_sessions and seeds
// the 5-minute activity throttle key so immediate follow-up requests avoid redundant DB writes.
func RecordSession(
	ctx context.Context,
	db *ent.Client,
	kv cache.Driver,
	parser *uaparser.Parser,
	userID int,
	rootTokenID string,
	ip string,
	userAgent string,
	loginMethod string,
	expiresAtUnix int64,
) {
	if db == nil || userID <= 0 || rootTokenID == "" {
		return
	}
	now := time.Now().Unix()
	label := FormatDeviceLabel(parser, userAgent)
	_, _ = NewSessionStore(db).Upsert(ctx, &UserSessionRecord{
		RootTokenID: rootTokenID,
		UserID:      userID,
		IP:          ip,
		UserAgent:   userAgent,
		DeviceLabel: label,
		LoginMethod: loginMethod,
		CreatedAt:   now,
		LastSeenAt:  now,
		ExpiresAt:   expiresAtUnix,
	})
	if kv != nil {
		_ = kv.Set(sessionSeenCachePrefix+rootTokenID, now, sessionSeenThrottleSec)
	}
}

// TouchSessionThrottled updates last_seen_at at most once every 5 minutes per session.
func TouchSessionThrottled(
	ctx context.Context,
	db *ent.Client,
	kv cache.Driver,
	parser *uaparser.Parser,
	rootTokenID string,
	ip string,
	userAgent string,
) {
	if db == nil || rootTokenID == "" {
		return
	}
	if kv != nil {
		key := sessionSeenCachePrefix + rootTokenID
		if _, seen := kv.Get(key); seen {
			return
		}
		_ = kv.Set(key, time.Now().Unix(), sessionSeenThrottleSec)
	}
	label := FormatDeviceLabel(parser, userAgent)
	_ = NewSessionStore(db).TouchLastSeen(ctx, rootTokenID, ip, userAgent, label, time.Now().Unix())
}

// ExtendSession updates expires_at and last_seen_at when a refresh token rotates.
func ExtendSession(
	ctx context.Context,
	db *ent.Client,
	kv cache.Driver,
	parser *uaparser.Parser,
	rootTokenID string,
	ip string,
	userAgent string,
	expiresAtUnix int64,
) {
	if db == nil || rootTokenID == "" {
		return
	}
	now := time.Now().Unix()
	label := FormatDeviceLabel(parser, userAgent)
	_ = NewSessionStore(db).ExtendExpiry(ctx, rootTokenID, ip, userAgent, label, expiresAtUnix, now)
	if kv != nil {
		_ = kv.Set(sessionSeenCachePrefix+rootTokenID, now, sessionSeenThrottleSec)
	}
}

// RevokeSessionToken writes the KV revocation marker for immediate AccessToken invalidation
// and records revoked_at in user_sessions.
func RevokeSessionToken(
	ctx context.Context,
	db *ent.Client,
	kv cache.Driver,
	rootTokenID string,
	expiresAtUnix int64,
	nowUnix int64,
) error {
	if rootTokenID == "" {
		return nil
	}
	if nowUnix <= 0 {
		nowUnix = time.Now().Unix()
	}
	ttl := int(expiresAtUnix - nowUnix + 60)
	if ttl < 300 {
		ttl = 300
	}
	if kv != nil {
		if err := kv.Set(sessionRevokeCachePrefix+rootTokenID, true, ttl); err != nil {
			return err
		}
	}
	if db != nil {
		return NewSessionStore(db).RevokeByRootTokenID(ctx, rootTokenID, nowUnix)
	}
	return nil
}
