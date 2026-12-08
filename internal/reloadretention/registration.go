// Package reloadretention stores and discovers durable, credential-free
// metadata for local-upload reclamation. Discovery is never a lease. The
// caller owns inventory mutations, transaction commit and physical cleanup.
package reloadretention

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"reflect"
)

const (
	table               = "upload_reload_retention_v1"
	fenceTable          = "upload_reload_fence_v1"
	MaxDuePage          = 128
	maxExactBytes int64 = 1<<53 - 1
)

var (
	ErrRegistration = errors.New("invalid upload retention registration")
	ErrCapability   = errors.New("upload retention SQL capability unavailable")
	ErrDuePage      = errors.New("invalid upload retention due page")
)

type Executor interface {
	ExecContext(context.Context, string, ...any) (sql.Result, error)
}

type Queryer interface {
	QueryContext(context.Context, string, ...any) (*sql.Rows, error)
}

type Database interface {
	Executor
	Queryer
}

func nilCapability(v any) bool {
	if v == nil {
		return true
	}
	value := reflect.ValueOf(v)
	switch value.Kind() {
	case reflect.Pointer, reflect.Interface, reflect.Func, reflect.Map, reflect.Slice, reflect.Chan:
		return value.IsNil()
	default:
		return false
	}
}

// Registration is a value snapshot, inserted once with the existing v1
// journal and fresh placeholder in the same outer transaction. The hashes
// must be computed from the application's validated authority, never from
// directly supplied client paths or IDs. LocatorKey is a domain-separated
// digest of the server-owned, reserved physical locator. SessionKey and
// BindingKey must equal the hashes already used in the v1 journal.
// No raw UUID, epoch, path, account token, or lock token belongs here.
type Registration struct {
	SessionKey, BindingKey, LocatorKey  string
	OwnerID, FileID, EntityID, PolicyID int64
	ExpiresUnix, TotalBytes, ChunkBytes int64
}

func digestKey(s string) bool {
	if len(s) != 64 {
		return false
	}
	nonzero := false
	for i := range len(s) {
		c := s[i]
		if !(c >= '0' && c <= '9' || c >= 'a' && c <= 'f') {
			return false
		}
		nonzero = nonzero || c != '0'
	}
	return nonzero
}

func (r Registration) Validate() error {
	if !digestKey(r.SessionKey) || !digestKey(r.BindingKey) || !digestKey(r.LocatorKey) ||
		r.SessionKey == r.BindingKey || r.SessionKey == r.LocatorKey || r.BindingKey == r.LocatorKey ||
		r.OwnerID <= 0 || r.FileID <= 0 || r.EntityID <= 0 || r.PolicyID <= 0 ||
		r.ExpiresUnix <= 0 || r.TotalBytes <= 0 || r.TotalBytes > maxExactBytes ||
		r.ChunkBytes <= 0 || r.ChunkBytes >= r.TotalBytes {
		return ErrRegistration
	}
	return nil
}

const registrationFields = "session_key,binding_key,locator_key,owner_id,file_id,entity_id,policy_id,expires_unix,total_bytes,chunk_bytes"

// InsertRegistrationOn does not open or commit a transaction. Integration
// must pass the live executor obtained from the same outer inventory
// transaction that owns the v1 journal insert, file, entity, and quota;
// passing a root/autocommit capability would forfeit that atomicity.
// Duplicate session/entity/locator ownership is refused by the schema.
func InsertRegistrationOn(ctx context.Context, txExecutor Executor, r Registration) error {
	if ctx == nil || nilCapability(txExecutor) {
		return ErrCapability
	}
	if err := r.Validate(); err != nil {
		return err
	}
	result, err := txExecutor.ExecContext(ctx,
		"INSERT INTO "+table+" ("+registrationFields+") VALUES (?,?,?,?,?,?,?,?,?,?)",
		r.SessionKey, r.BindingKey, r.LocatorKey, r.OwnerID, r.FileID, r.EntityID, r.PolicyID,
		r.ExpiresUnix, r.TotalBytes, r.ChunkBytes)
	if err != nil {
		return fmt.Errorf("insert upload retention registration: %w", err)
	}
	if nilCapability(result) {
		return ErrRegistration
	}
	n, err := result.RowsAffected()
	if err != nil {
		return fmt.Errorf("verify upload retention registration insert: %w", err)
	}
	if n != 1 {
		return ErrRegistration
	}
	return nil
}

// Cursor is the last scanned pair in the stable (expiry,session-key) order.
// It is internal scheduler state, not a token accepted from a user.
type Cursor struct {
	ExpiresUnix int64
	SessionKey  string
}

// Ready is an unclaimed snapshot of a matched, quiescent v1 journal. EpochKey
// is already hashed. Separately recheck authority, expiry, exact tuple and
// expected filesystem identity under the application's eventual write lock.
type Ready struct {
	Registration
	EpochKey  string
	NextIndex int64
}

func (r Ready) Cursor() Cursor { return Cursor{r.ExpiresUnix, r.SessionKey} }

func (c Cursor) earlier(d Cursor) bool {
	return c.ExpiresUnix < d.ExpiresUnix || c.ExpiresUnix == d.ExpiresUnix && c.SessionKey < d.SessionKey
}

const dueBase = "SELECT r.session_key,r.binding_key,r.locator_key,r.owner_id,r.file_id,r.entity_id,r.policy_id," +
	"r.expires_unix,r.total_bytes,r.chunk_bytes,f.epoch_key,f.next_index,f.fence_state,f.operation_key " +
	"FROM " + table + " AS r INNER JOIN " + fenceTable + " AS f ON f.session_key=r.session_key AND f.binding_key=r.binding_key " +
	"WHERE r.expires_unix<=? AND f.fence_state=? AND f.operation_key=? AND f.next_index>=0"
const dueAfter = " AND (r.expires_unix>? OR (r.expires_unix=? AND r.session_key>?))"
const dueOrder = " ORDER BY r.expires_unix,r.session_key LIMIT ?"

// FindDueReady is bounded read-only discovery. Use a trusted cutoff already
// adjusted by the operator's grace period, not a user-supplied time. An absent
// companion or mismatched v1 binding never enters the result. Invalid matched
// records fail the entire page closed rather than authorizing partial work.
func FindDueReady(ctx context.Context, db Queryer, cutoffUnix int64, after Cursor, limit int) ([]Ready, error) {
	if ctx == nil || nilCapability(db) {
		return nil, ErrCapability
	}
	if cutoffUnix <= 0 || limit < 1 || limit > MaxDuePage ||
		(after != (Cursor{}) && (after.ExpiresUnix <= 0 || after.ExpiresUnix > cutoffUnix || !digestKey(after.SessionKey))) {
		return nil, ErrDuePage
	}
	query := dueBase
	args := []any{cutoffUnix, "ready", ""}
	if after != (Cursor{}) {
		query += dueAfter
		args = append(args, after.ExpiresUnix, after.ExpiresUnix, after.SessionKey)
	}
	args = append(args, limit)
	rows, err := db.QueryContext(ctx, query+dueOrder, args...)
	if err != nil {
		return nil, fmt.Errorf("read upload retention due page: %w", err)
	}
	if rows == nil {
		return nil, ErrDuePage
	}
	defer rows.Close()
	found := make([]Ready, 0, limit)
	for rows.Next() {
		var r Ready
		var state, operation string
		if err := rows.Scan(&r.SessionKey, &r.BindingKey, &r.LocatorKey, &r.OwnerID, &r.FileID, &r.EntityID, &r.PolicyID,
			&r.ExpiresUnix, &r.TotalBytes, &r.ChunkBytes, &r.EpochKey, &r.NextIndex, &state, &operation); err != nil {
			return nil, fmt.Errorf("decode upload retention due row: %w", err)
		}
		if len(found) == limit || r.Validate() != nil || r.ExpiresUnix > cutoffUnix || !after.earlier(r.Cursor()) ||
			state != "ready" || operation != "" || !digestKey(r.EpochKey) || r.NextIndex < 0 ||
			r.NextIndex > (r.TotalBytes-1)/r.ChunkBytes {
			return nil, ErrDuePage
		}
		found = append(found, r)
		after = r.Cursor()
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("complete upload retention due page: %w", err)
	}
	return found, nil
}
