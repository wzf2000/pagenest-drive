// Package uploadfence implements a persistent, fail-closed writer gate for
// negotiated local upload recovery. It does not identify or authorize a file.
// The application must bind the current authenticated owner and already
// resolved entity/policy before using this package. No legacy path uses it.
package uploadfence

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"database/sql"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"regexp"
	"time"
)

// Execute explicitly during an additive schema migration, not on requests.
// Plain SQL and binary-domain hashes permit both SQLite and MariaDB. Missing
// schema is a v2 error, never an instruction to use the legacy writer.
const Schema = `CREATE TABLE IF NOT EXISTS upload_reload_fence_v1 (
	session_key VARCHAR(64) PRIMARY KEY NOT NULL,
	binding_key VARCHAR(64) NOT NULL,
	epoch_key VARCHAR(64) NOT NULL,
	operation_key VARCHAR(64) NOT NULL,
	fence_state VARCHAR(12) NOT NULL,
	next_index BIGINT NOT NULL
)`

var (
	ErrRefused        = errors.New("upload recovery state is not eligible")
	ErrPrefixMismatch = errors.New("uploaded prefix does not match the selected file")
	errAffected       = errors.New("upload recovery journal changed multiple rows")
	sessionPattern    = regexp.MustCompile(`^[0-9a-f]{8}-[0-9a-f]{4}-8[0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12}$`)
	hashPattern       = regexp.MustCompile(`^[0-9a-f]{64}$`)
)

const maxExactBytes = 1<<53 - 1

type State string

const (
	Ready     State = "ready"
	Writing   State = "writing"
	Checking  State = "checking"
	Canceling State = "canceling"
	Ambiguous State = "ambiguous"
	Committed State = "committed"
	Canceled  State = "canceled"
)

// Binding is immutable for one negotiated session. TargetHash fingerprints
// the canonical target after authorization and resolution (not raw input).
// PolicyHash identifies the admitted local policy's version/settings.
type Binding struct {
	SessionID                           string
	TargetHash, PolicyHash              string
	OwnerID, FileID, EntityID, PolicyID int64
	TotalBytes, ChunkBytes, ExpiresUnix int64
}

func NegotiatedSessionID(value string) bool {
	return len(value) == 36 && value[14] == '8' && sessionPattern.MatchString(value)
}

func NewSessionID() (string, error) {
	var raw [16]byte
	if _, err := rand.Read(raw[:]); err != nil {
		return "", err
	}
	raw[6] = (raw[6] & 15) | 0x80
	raw[8] = (raw[8] & 63) | 0x80
	h := hex.EncodeToString(raw[:])
	return h[:8] + "-" + h[8:12] + "-" + h[12:16] + "-" + h[16:20] + "-" + h[20:], nil
}

func digest(v string) string {
	sum := sha256.Sum256([]byte(v))
	return hex.EncodeToString(sum[:])
}

func nonce() (string, error) {
	var raw [32]byte
	if _, err := rand.Read(raw[:]); err != nil {
		return "", err
	}
	return hex.EncodeToString(raw[:]), nil
}

type keys struct{ session, binding string }

func (b Binding) keys() (keys, error) {
	if !NegotiatedSessionID(b.SessionID) || !hashPattern.MatchString(b.TargetHash) || !hashPattern.MatchString(b.PolicyHash) ||
		b.OwnerID <= 0 || b.FileID <= 0 || b.EntityID <= 0 || b.PolicyID <= 0 || b.ExpiresUnix <= 0 ||
		b.TotalBytes <= 0 || b.TotalBytes > maxExactBytes || b.ChunkBytes <= 0 || b.ChunkBytes >= b.TotalBytes {
		return keys{}, ErrRefused
	}
	// The fields have fixed lengths in this format. Bind all authority
	// and geometry even though only an application-resolved entity can use it.
	framed := []byte("ext-local-upload-fence-v1\x00" + b.SessionID + b.TargetHash + b.PolicyHash)
	for _, n := range []int64{b.OwnerID, b.FileID, b.EntityID, b.PolicyID, b.TotalBytes, b.ChunkBytes, b.ExpiresUnix} {
		framed = binary.BigEndian.AppendUint64(framed, uint64(n))
	}
	return keys{session: digest(b.SessionID), binding: digest(string(framed))}, nil
}

func (b Binding) count() int64 { return 1 + (b.TotalBytes-1)/b.ChunkBytes }

// IdentityHash is the opaque identifier a client can keep with the resume
// record instead of raw database IDs or policy settings.
func (b Binding) IdentityHash() (string, error) {
	k, err := b.keys()
	return k.binding, err
}

type Store struct {
	db  Database
	now func() time.Time
}

// Executor and Database match both the SQL pool and the Ent application
// client. The latter does not expose its underlying *sql.DB or QueryRow API.
type Executor interface {
	ExecContext(context.Context, string, ...any) (sql.Result, error)
}

type Database interface {
	Executor
	QueryContext(context.Context, string, ...any) (*sql.Rows, error)
}

// ApplicationTx is implemented only by the inventory's live outer transaction
// adapter. Passing a normal database client cannot settle a terminal claim.
// Its executor must be the exact connection that changes the entity and quota.
type ApplicationTx interface {
	UploadFenceExecutor() (Executor, error)
}

func New(db Database) *Store { return &Store{db: db, now: time.Now} }

func (s *Store) active(b Binding) (keys, error) {
	k, err := b.keys()
	if err != nil || s == nil || s.db == nil || s.now().Unix() >= b.ExpiresUnix {
		return keys{}, ErrRefused
	}
	return k, nil
}

func one(row sql.Result, err error) error {
	if err != nil {
		return err
	}
	n, err := row.RowsAffected()
	if err != nil {
		return err
	}
	if n == 0 {
		return ErrRefused
	}
	if n != 1 {
		return errAffected
	}
	return nil
}

// Register reserves a new v2 session. Re-registering never resets its state.
// Store the negotiated ID separately from legacy credentials, and do not
// publish the client credential until both stores are ready.
func (s *Store) Register(ctx context.Context, b Binding) (string, error) {
	if s == nil {
		return "", ErrRefused
	}
	return s.register(ctx, b, s.db)
}

// RegisterOn reserves the row in the same outer transaction as the new file,
// entity and quota. The generation remains private until that transaction and
// the separate session cache publication have both succeeded.
func (s *Store) RegisterOn(ctx context.Context, b Binding, tx ApplicationTx) (string, error) {
	if tx == nil {
		return "", ErrRefused
	}
	executor, err := tx.UploadFenceExecutor()
	if err != nil {
		return "", err
	}
	return s.register(ctx, b, executor)
}

func (s *Store) register(ctx context.Context, b Binding, executor Executor) (string, error) {
	k, err := s.active(b)
	if err != nil {
		return "", err
	}
	if executor == nil {
		return "", ErrRefused
	}
	epoch, err := nonce()
	if err != nil {
		return "", err
	}
	err = one(executor.ExecContext(ctx, `INSERT INTO upload_reload_fence_v1
		(session_key,binding_key,epoch_key,operation_key,fence_state,next_index) VALUES (?,?,?,?,?,0)`,
		k.session, k.binding, digest(epoch), "", Ready))
	if err != nil {
		return "", err
	}
	return epoch, nil
}

type Progress struct {
	State             State
	NextIndex         int64
	AcknowledgedBytes int64
}

// Read does not grant a lease. A ready snapshot can become stale immediately.
func (s *Store) Read(ctx context.Context, b Binding, epoch string) (Progress, error) {
	k, err := s.active(b)
	if err != nil || !hashPattern.MatchString(epoch) {
		return Progress{}, ErrRefused
	}
	var p Progress
	rows, err := s.db.QueryContext(ctx, `SELECT fence_state,next_index FROM upload_reload_fence_v1
		WHERE session_key=? AND binding_key=? AND epoch_key=?`, k.session, k.binding, digest(epoch))
	if err != nil {
		return Progress{}, err
	}
	defer rows.Close()
	if !rows.Next() {
		if err := rows.Err(); err != nil {
			return Progress{}, err
		}
		return Progress{}, ErrRefused
	}
	if err := rows.Scan(&p.State, &p.NextIndex); err != nil {
		return Progress{}, err
	}
	if rows.Next() {
		return Progress{}, errAffected
	}
	if err := rows.Err(); err != nil {
		return Progress{}, err
	}
	switch {
	case p.State == Committed && p.NextIndex == b.count():
		p.AcknowledgedBytes = b.TotalBytes
	case p.State != Committed && p.NextIndex >= 0 && p.NextIndex < b.count():
		switch p.State {
		case Ready, Writing, Checking, Canceling, Ambiguous, Canceled:
			p.AcknowledgedBytes = p.NextIndex * b.ChunkBytes
		default:
			return Progress{}, ErrRefused
		}
	default:
		return Progress{}, ErrRefused
	}
	return p, nil
}

// Claim is an in-process authority returned only after the durable CAS. Never
// accept it in an HTTP payload. No time-to-live or process-death path resets
// it: a crashed writer leaves a durable non-Ready row.
type Claim struct {
	store       *Store
	keys        keys
	epochKey    string
	operation   string
	mode        State
	next, total int64
}

func (s *Store) begin(ctx context.Context, b Binding, epoch string, next int64, mode State) (Claim, error) {
	k, err := s.active(b)
	if err != nil || !hashPattern.MatchString(epoch) || next < 0 || next >= b.count() {
		return Claim{}, ErrRefused
	}
	operation, err := nonce()
	if err != nil {
		return Claim{}, err
	}
	claim := Claim{s, k, digest(epoch), digest(operation), mode, next, b.count()}
	err = one(s.db.ExecContext(ctx, `UPDATE upload_reload_fence_v1 SET fence_state=?,operation_key=?
		WHERE session_key=? AND binding_key=? AND epoch_key=? AND fence_state=? AND operation_key=? AND next_index=?`,
		mode, claim.operation, k.session, k.binding, claim.epochKey, Ready, "", next))
	if err != nil {
		return Claim{}, err
	}
	return claim, nil
}

func (s *Store) StartChunk(ctx context.Context, b Binding, epoch string, index int64) (Claim, error) {
	return s.begin(ctx, b, epoch, index, Writing)
}

func (s *Store) StartCancel(ctx context.Context, b Binding, epoch string, next int64) (Claim, error) {
	return s.begin(ctx, b, epoch, next, Canceling)
}

func (s *Store) settleOn(ctx context.Context, db Executor, c Claim, mode State, epochKey string, next int64) error {
	if s == nil || c.store != s || c.operation == "" {
		return ErrRefused
	}
	return one(db.ExecContext(ctx, `UPDATE upload_reload_fence_v1 SET fence_state=?,epoch_key=?,operation_key=?,next_index=?
		WHERE session_key=? AND binding_key=? AND epoch_key=? AND fence_state=? AND operation_key=? AND next_index=?`,
		mode, epochKey, "", next, c.keys.session, c.keys.binding, c.epochKey, c.mode, c.operation, c.next))
}

func (s *Store) settle(ctx context.Context, c Claim, mode State, epochKey string, next int64) error {
	if s == nil {
		return ErrRefused
	}
	return s.settleOn(ctx, s.db, c, mode, epochKey, next)
}

// Finish acknowledges only a nonfinal chunk, after verification of the
// full body and durable content write. Unknown/partial writes stay blocked.
func (s *Store) Finish(ctx context.Context, c Claim) error {
	if c.mode != Writing || c.next+1 >= c.total {
		return ErrRefused
	}
	return s.settle(ctx, c, Ready, c.epochKey, c.next+1)
}

// FinishTerminal pairs the journal's terminal state with the application's
// entity/quota DB updates in one transaction. The callback uses only the
// supplied tx, with no filesystem/network side effects or explicit commit.
// The caller must already have verified the final body or the exact owned
// cancellation plan. Errors, panics and uncertain commits never reopen it.
func (s *Store) terminalState(c Claim) (State, int64, error) {
	if s == nil || s.db == nil || c.store != s || c.operation == "" {
		return "", 0, ErrRefused
	}
	next := c.next
	switch c.mode {
	case Writing:
		next++
		if next != c.total {
			return "", 0, ErrRefused
		}
		return Committed, next, nil
	case Canceling:
		return Canceled, next, nil
	default:
		return "", 0, ErrRefused
	}
}

// FinishTerminalOn settles a terminal state inside an already started
// inventory transaction. Its caller must roll back on any subsequent error
// and handle storage/lock side effects only after a successful commit.
func (s *Store) FinishTerminalOn(ctx context.Context, c Claim, tx ApplicationTx) error {
	state, next, err := s.terminalState(c)
	if err != nil || tx == nil {
		return ErrRefused
	}
	executor, err := tx.UploadFenceExecutor()
	if err != nil {
		return err
	}
	if executor == nil {
		return ErrRefused
	}
	return s.settleOn(ctx, executor, c, state, c.epochKey, next)
}

// FinishTerminal with a raw SQL pool is useful for isolated provisioning and
// tests. An Ent-backed application must use its existing transaction via
// FinishTerminalOn; it cannot nest a separately opened transaction here.
func (s *Store) FinishTerminal(ctx context.Context, c Claim, finalize func(context.Context, *sql.Tx) error) error {
	state, next, err := s.terminalState(c)
	if err != nil || finalize == nil {
		return ErrRefused
	}
	pool, ok := s.db.(interface {
		BeginTx(context.Context, *sql.TxOptions) (*sql.Tx, error)
	})
	if !ok {
		return ErrRefused
	}
	tx, err := pool.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err := s.settleOn(ctx, tx, c, state, c.epochKey, next); err != nil {
		return err
	}
	if err := finalize(ctx, tx); err != nil {
		return err
	}
	return tx.Commit()
}

// Block marks an exact failed write or cancellation. If DB availability is
// lost before this update, Writing/Canceling is also unsafe and stays blocked.
func (s *Store) Block(ctx context.Context, c Claim) error {
	if c.mode != Writing && c.mode != Canceling {
		return ErrRefused
	}
	return s.settle(ctx, c, Ambiguous, c.epochKey, c.next)
}

// PrefixVerifier must open the resolved, authorized object read-only and
// recheck its identity against b while the Checking claim excludes writers.
// HTTP callers must not supply this function or choose a filesystem path.
type PrefixVerifier func(context.Context, Binding, int64) (string, error)

// Recover requires a live, exact, quiescent checkpoint, a browser confirmed
// prefix, and a freshly verified server copy. Successful rotation makes the
// entire older epoch stale. No callback is invoked without the Checking CAS.
func (s *Store) Recover(ctx context.Context, b Binding, epoch string, acknowledgedBytes int64, browserPrefix string, verify PrefixVerifier) (string, error) {
	if _, err := b.keys(); err != nil || verify == nil || !hashPattern.MatchString(browserPrefix) ||
		acknowledgedBytes <= 0 || acknowledgedBytes >= b.TotalBytes || acknowledgedBytes%b.ChunkBytes != 0 {
		return "", ErrRefused
	}
	next := acknowledgedBytes / b.ChunkBytes
	c, err := s.begin(ctx, b, epoch, next, Checking)
	if err != nil {
		return "", err
	}
	observed, failed := verify(ctx, b, acknowledgedBytes)
	if failed == nil {
		failed = ctx.Err()
	}
	if failed == nil && (!hashPattern.MatchString(observed) ||
		subtle.ConstantTimeCompare([]byte(observed), []byte(browserPrefix)) != 1) {
		failed = ErrPrefixMismatch
	}
	if failed == nil && s.now().Unix() >= b.ExpiresUnix {
		failed = ErrRefused
	}
	var newEpoch string
	if failed == nil {
		newEpoch, failed = nonce()
	}
	if failed != nil {
		// This exact operation was read-only. Release only its own claim,
		// never an older Writing/Canceling row or an unknown SQL rotation.
		release, cancel := context.WithTimeout(context.WithoutCancel(ctx), 2*time.Second)
		defer cancel()
		if err := s.settle(release, c, Ready, c.epochKey, c.next); err != nil {
			return "", errors.Join(failed, err)
		}
		return "", failed
	}
	if err := s.settle(ctx, c, Ready, digest(newEpoch), c.next); err != nil {
		return "", err
	}
	return newEpoch, nil
}
