package application

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/cloudreve/Cloudreve/v4/pkg/filemanager/lock"
)

const redisLockCheckpointPrefix = "ext:redis-lock-checkpoint:v1:"
const redisLockCheckpointVersion = 1
const redisLockCheckpointMaxBytes = 24 * 1024 * 1024
const redisLockAnchorMaxBytes = 4096

var redisLockCheckpointID = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{0,63}$`)
var redisLockCheckpointHex = regexp.MustCompile(`^[0-9a-f]{64}$`)
var redisLockCheckpointEpoch = regexp.MustCompile(`^[0-9a-f]{40}$`)

// This is a deliberately narrow, strict interface. cache.Driver.Get cannot be
// used here: it merges a missing key, corrupt data and transport failure.
type redisLockCheckpointBackend interface {
	ReadLockCheckpoint(context.Context, string) (string, []byte, bool, error)
	CompareAndSwapLockCheckpoint(context.Context, string, string, []byte, []byte) (bool, error)
}

type redisLockAnchor struct {
	Version int    `json:"version"`
	ID      string `json:"id"`
	Binding string `json:"binding"`
	Owner   string `json:"owner"`
}

type redisLockRecord struct {
	Version    int    `json:"version"`
	ID         string `json:"id"`
	Binding    string `json:"binding"`
	Owner      string `json:"owner"`
	Epoch      string `json:"redis_run_id"`
	State      string `json:"state"`
	Generation string `json:"generation"`
	Locks      []byte `json:"locks,omitempty"`
}

type redisLockAnchorFile struct {
	path  string
	info  os.FileInfo
	data  []byte
	value redisLockAnchor
}

// A running marker has no TTL and is never taken over automatically. A crash,
// uncertain CAS, missing Redis data or changed Redis epoch needs explicit
// operator recovery rather than reviving potentially stale lock authority.
type redisLockCheckpoint struct {
	mu       sync.Mutex
	backend  redisLockCheckpointBackend
	key      string
	epoch    string
	running  []byte
	anchor   *redisLockAnchorFile
	record   redisLockRecord
	pending  []byte
	restored bool
	saved    bool
}

func openRedisLockCheckpoint(ctx context.Context, backend redisLockCheckpointBackend, ls lock.LockSystem, id, anchorPath, binding string) (*redisLockCheckpoint, error) {
	checkpoint, err := claimRedisLockCheckpoint(ctx, backend, id, anchorPath, binding)
	if err != nil {
		return nil, err
	}
	if err := checkpoint.restore(ls); err != nil {
		return nil, err
	}
	return checkpoint, nil
}

// claim performs no DB or lock-system initialization. Ownership must be claimed
// before constructing lazy dependencies that may bootstrap or modify the DB.
func claimRedisLockCheckpoint(ctx context.Context, backend redisLockCheckpointBackend, id, anchorPath, binding string) (*redisLockCheckpoint, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if backend == nil || !redisLockCheckpointID.MatchString(id) || !redisLockCheckpointHex.MatchString(binding) {
		return nil, errors.New("invalid Redis lock checkpoint backend, deployment ID or binding")
	}
	if err := redisAnchorPathGuard(anchorPath); err != nil {
		return nil, err
	}
	anchor, present, err := readRedisLockAnchor(anchorPath, id, binding)
	if err != nil {
		return nil, err
	}
	key := redisLockCheckpointPrefix + id
	epoch, previous, exists, err := backend.ReadLockCheckpoint(ctx, key)
	if err != nil {
		return nil, fmt.Errorf("read Redis lock checkpoint: %w", err)
	}
	if !redisLockCheckpointEpoch.MatchString(epoch) || (!exists && len(previous) != 0) {
		return nil, errors.New("invalid Redis checkpoint epoch or absence response")
	}
	if !exists {
		previous = nil
	}
	var prior redisLockRecord
	if present {
		if !exists {
			return nil, errors.New("existing Redis lock anchor has no matching Redis checkpoint; automatic recovery refused")
		}
		prior, err = decodeRedisLockRecord(previous)
		if err != nil {
			return nil, err
		}
		if prior.ID != id || prior.Binding != binding || prior.Owner != anchor.value.Owner || prior.Epoch != epoch {
			return nil, errors.New("Redis lock checkpoint deployment, owner or Redis epoch changed")
		}
		if prior.State != "clean" {
			return nil, errors.New("Redis lock checkpoint is running or was not gracefully closed; automatic takeover refused")
		}
	} else {
		if exists {
			return nil, errors.New("Redis checkpoint exists without this deployment's local anchor; automatic adoption refused")
		}
		// Read Redis before creating the anchor so an initial transport failure
		// leaves no new local recovery material. O_EXCL closes bootstrap races.
		anchor, err = createRedisLockAnchor(anchorPath, id, binding)
		if err != nil {
			return nil, err
		}
	}
	generation, err := redisCheckpointRandom()
	if err != nil {
		return nil, err
	}
	record := redisLockRecord{Version: redisLockCheckpointVersion, ID: id, Binding: binding, Owner: anchor.value.Owner, Epoch: epoch, State: "running", Generation: generation}
	running, err := encodeRedisLockRecord(record)
	if err != nil {
		return nil, err
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	ok, err := backend.CompareAndSwapLockCheckpoint(ctx, key, epoch, previous, running)
	if err != nil {
		return nil, fmt.Errorf("Redis lock ownership transition was not confirmed: %w", err)
	}
	if !ok {
		return nil, errors.New("Redis lock checkpoint ownership changed during startup")
	}
	return &redisLockCheckpoint{backend: backend, key: key, epoch: epoch, running: running, anchor: anchor, record: record, pending: prior.Locks}, nil
}

// restore runs after DB preflight but before writers. An unsuccessful restore
// retains its pending bytes for diagnosis; the running marker is not rolled back
// into a clean generation, because preflight may already have changed DB state.
func (c *redisLockCheckpoint) restore(ls lock.LockSystem) error {
	if c == nil {
		return errors.New("missing Redis lock checkpoint owner")
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.restored {
		return errors.New("Redis file-lock checkpoint already restored")
	}
	data := c.pending
	if len(data) == 0 {
		data = []byte(`{"version":1,"locks":[]}`)
	}
	if err := lock.Restore(ls, time.Now(), data); err != nil {
		return fmt.Errorf("invalid Redis file-lock snapshot or nonempty lock system: %w", err)
	}
	c.pending = nil
	c.restored = true
	return nil
}

// save is only legal after HTTP/cron/jobs and the database have drained/closed.
// It preserves original tokens and absolute expiry; no TTL is renewed here.
func (c *redisLockCheckpoint) save(ctx context.Context, ls lock.LockSystem) error {
	if c == nil {
		return errors.New("missing Redis lock checkpoint owner")
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if err := ctx.Err(); err != nil {
		return err
	}
	if c.saved {
		return errors.New("Redis lock checkpoint already published")
	}
	if !c.restored {
		return errors.New("Redis file-lock checkpoint was not validated before shutdown")
	}
	anchor, present, err := readRedisLockAnchor(c.anchor.path, c.record.ID, c.record.Binding)
	if err != nil {
		return err
	}
	if !present || !os.SameFile(c.anchor.info, anchor.info) || !bytes.Equal(c.anchor.data, anchor.data) {
		return errors.New("Redis lock anchor identity or contents changed while running")
	}
	snapshot, err := lock.Snapshot(ls, time.Now())
	if err != nil {
		return fmt.Errorf("refusing inconsistent Redis file-lock checkpoint: %w", err)
	}
	clean := c.record
	clean.State, clean.Locks = "clean", snapshot
	data, err := encodeRedisLockRecord(clean)
	if err != nil {
		return err
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	ok, err := c.backend.CompareAndSwapLockCheckpoint(ctx, c.key, c.epoch, c.running, data)
	if err != nil {
		return fmt.Errorf("Redis clean checkpoint publication was not confirmed: %w", err)
	}
	if !ok {
		return errors.New("Redis lock checkpoint ownership or epoch changed before shutdown")
	}
	c.saved = true
	return nil
}

func redisCheckpointRandom() (string, error) {
	data := make([]byte, 32)
	if _, err := rand.Read(data); err != nil {
		return "", fmt.Errorf("generate Redis checkpoint nonce: %w", err)
	}
	return hex.EncodeToString(data), nil
}

func redisAnchorPathGuard(path string) error {
	if path == "" || !filepath.IsAbs(path) || filepath.Clean(path) != path || filepath.Dir(path) == path {
		return errors.New("Redis lock anchor path must be canonical and absolute")
	}
	dir := filepath.Dir(path)
	resolved, err := filepath.EvalSymlinks(dir)
	if err != nil || resolved != dir {
		return errors.New("Redis lock anchor directory must be canonical without symlinks")
	}
	info, err := os.Lstat(dir)
	if err != nil {
		return fmt.Errorf("inspect Redis lock anchor directory: %w", err)
	}
	return redisAnchorDirectoryGuard(info)
}

func readRedisLockAnchor(path, id, binding string) (*redisLockAnchorFile, bool, error) {
	if err := redisAnchorPathGuard(path); err != nil {
		return nil, false, err
	}
	pathInfo, err := os.Lstat(path)
	if os.IsNotExist(err) {
		return nil, false, nil
	}
	if err != nil {
		return nil, false, fmt.Errorf("inspect Redis lock anchor: %w", err)
	}
	if err := redisAnchorFileGuard(pathInfo); err != nil {
		return nil, false, err
	}
	f, err := redisAnchorOpen(path, os.O_RDONLY)
	if err != nil {
		return nil, false, fmt.Errorf("open Redis lock anchor: %w", err)
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil || !os.SameFile(pathInfo, info) {
		return nil, false, errors.New("Redis lock anchor identity changed before reading")
	}
	if err := redisAnchorFileGuard(info); err != nil {
		return nil, false, err
	}
	if info.Size() < 1 || info.Size() > redisLockAnchorMaxBytes {
		return nil, false, errors.New("Redis lock anchor has invalid size")
	}
	data, err := io.ReadAll(io.LimitReader(f, redisLockAnchorMaxBytes+1))
	if err != nil {
		return nil, false, fmt.Errorf("read Redis lock anchor: %w", err)
	}
	var value redisLockAnchor
	if _, err := strictRedisCheckpointJSON(data, redisLockAnchorMaxBytes, []string{"version", "id", "binding", "owner"}, &value); err != nil {
		return nil, false, fmt.Errorf("invalid Redis lock anchor: %w", err)
	}
	if value.Version != redisLockCheckpointVersion || value.ID != id || value.Binding != binding || !redisLockCheckpointHex.MatchString(value.Owner) {
		return nil, false, errors.New("Redis lock anchor identity or version does not match this deployment")
	}
	current, err := os.Lstat(path)
	if err != nil || !os.SameFile(info, current) {
		return nil, false, errors.New("Redis lock anchor identity changed while reading")
	}
	if err := redisAnchorFileGuard(current); err != nil {
		return nil, false, err
	}
	return &redisLockAnchorFile{path: path, info: info, data: data, value: value}, true, nil
}

func createRedisLockAnchor(path, id, binding string) (*redisLockAnchorFile, error) {
	owner, err := redisCheckpointRandom()
	if err != nil {
		return nil, err
	}
	value := redisLockAnchor{Version: redisLockCheckpointVersion, ID: id, Binding: binding, Owner: owner}
	data, err := json.Marshal(value)
	if err != nil {
		return nil, err
	}
	f, err := redisAnchorOpen(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL)
	if err != nil {
		return nil, fmt.Errorf("exclusively create Redis lock anchor: %w", err)
	}
	defer f.Close()
	// Once a local anchor exists it is never silently deleted. An uncertain
	// write/CAS requires explicit recovery rather than changing the owner nonce.
	if err := f.Chmod(0600); err != nil {
		return nil, fmt.Errorf("restrict Redis lock anchor permissions: %w", err)
	}
	if _, err := f.Write(data); err != nil {
		return nil, fmt.Errorf("write Redis lock anchor: %w", err)
	}
	if err := f.Sync(); err != nil {
		return nil, fmt.Errorf("sync Redis lock anchor: %w", err)
	}
	if err := f.Close(); err != nil {
		return nil, fmt.Errorf("close Redis lock anchor: %w", err)
	}
	dir, err := os.Open(filepath.Dir(path))
	if err != nil {
		return nil, fmt.Errorf("open Redis anchor directory for sync: %w", err)
	}
	syncErr, closeErr := dir.Sync(), dir.Close()
	if err := errors.Join(syncErr, closeErr); err != nil {
		return nil, fmt.Errorf("sync Redis anchor directory: %w", err)
	}
	anchor, present, err := readRedisLockAnchor(path, id, binding)
	if err != nil {
		return nil, err
	}
	if !present || !bytes.Equal(anchor.data, data) {
		return nil, errors.New("new Redis lock anchor changed before bootstrap")
	}
	return anchor, nil
}

func encodeRedisLockRecord(value redisLockRecord) ([]byte, error) {
	data, err := json.Marshal(value)
	if err != nil {
		return nil, err
	}
	if _, err := decodeRedisLockRecord(data); err != nil {
		return nil, err
	}
	return data, nil
}

func decodeRedisLockRecord(data []byte) (redisLockRecord, error) {
	var value redisLockRecord
	fields, err := strictRedisCheckpointJSON(data, redisLockCheckpointMaxBytes, []string{"version", "id", "binding", "owner", "redis_run_id", "state", "generation", "locks"}, &value)
	if err != nil {
		return value, fmt.Errorf("invalid Redis lock checkpoint: %w", err)
	}
	if value.Version != redisLockCheckpointVersion || !redisLockCheckpointID.MatchString(value.ID) || !redisLockCheckpointHex.MatchString(value.Binding) || !redisLockCheckpointHex.MatchString(value.Owner) || !redisLockCheckpointHex.MatchString(value.Generation) || !redisLockCheckpointEpoch.MatchString(value.Epoch) {
		return value, errors.New("invalid Redis lock checkpoint identity or version")
	}
	_, hasLocks := fields["locks"]
	switch value.State {
	case "running":
		if hasLocks {
			return value, errors.New("running Redis checkpoint must not contain a lock snapshot")
		}
	case "clean":
		if !hasLocks || len(value.Locks) == 0 || len(value.Locks) > 16*1024*1024 || len(fields["locks"]) == 0 || fields["locks"][0] != '"' {
			return value, errors.New("clean Redis checkpoint requires an encoded lock snapshot")
		}
	default:
		return value, errors.New("invalid Redis lock checkpoint lifecycle state")
	}
	return value, nil
}

// All accepted fields are exact, lower-case JSON names. Decoding a struct alone
// would silently accept duplicate or case-insensitively matched identity fields.
func strictRedisCheckpointJSON(data []byte, limit int, allowed []string, destination any) (map[string]json.RawMessage, error) {
	if len(data) == 0 || len(data) > limit || !utf8.Valid(data) {
		return nil, errors.New("invalid checkpoint size or UTF-8")
	}
	known := make(map[string]bool, len(allowed))
	for _, key := range allowed {
		known[key] = true
	}
	decoder := json.NewDecoder(bytes.NewReader(data))
	token, err := decoder.Token()
	if err != nil || token != json.Delim('{') {
		return nil, errors.New("checkpoint must be a JSON object")
	}
	fields := make(map[string]json.RawMessage)
	for decoder.More() {
		token, err := decoder.Token()
		if err != nil {
			return nil, errors.New("invalid checkpoint object key")
		}
		key, ok := token.(string)
		if !ok || !known[key] {
			return nil, errors.New("unknown checkpoint field")
		}
		if _, duplicate := fields[key]; duplicate {
			return nil, errors.New("duplicate checkpoint field")
		}
		var raw json.RawMessage
		if err := decoder.Decode(&raw); err != nil {
			return nil, errors.New("invalid checkpoint field value")
		}
		fields[key] = raw
	}
	if token, err := decoder.Token(); err != nil || token != json.Delim('}') {
		return nil, errors.New("invalid checkpoint object ending")
	}
	if err := decoder.Decode(new(any)); err != io.EOF {
		return nil, errors.New("checkpoint must contain one JSON value")
	}
	if err := json.Unmarshal(data, destination); err != nil {
		return nil, errors.New("invalid checkpoint field types")
	}
	return fields, nil
}
