package lock

import (
	"bytes"
	"container/heap"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"sort"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/cloudreve/Cloudreve/v4/inventory/types"
	"github.com/cloudreve/Cloudreve/v4/pkg/util"
)

const checkpointVersion = 1

// These limits bound decoding of a damaged checkpoint before allocating its
// lock index. They do not limit the live lock system or extend any lock TTL.
const maxCheckpointBytes = 16 * 1024 * 1024
const maxCheckpointLocks = 100000

type checkpoint struct {
	Version int              `json:"version"`
	Locks   []checkpointLock `json:"locks"`
}

type checkpointLock struct {
	Token     string      `json:"token"`
	Details   LockDetails `json:"details"`
	ExpiresAt *time.Time  `json:"expires_at"`
}

// Snapshot serializes a quiescent in-memory lock system. The caller must stop
// requests and background writers before pairing this with its session-store
// checkpoint; the mutex alone cannot make two independently saved stores
// consistent. Held locks make the operation fail rather than lose active work.
// This is not a distributed-lock or ungraceful-crash recovery mechanism.
func Snapshot(ls LockSystem, now time.Time) ([]byte, error) {
	m, ok := ls.(*memLS)
	if !ok || m == nil {
		return nil, errors.New("memlock: unsupported checkpoint implementation")
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, n := range m.byToken {
		if n.held {
			return nil, errors.New("memlock: cannot checkpoint active lock confirmations")
		}
	}
	m.collectExpiredNodes(now)
	if len(m.byToken) > maxCheckpointLocks {
		return nil, errors.New("memlock: checkpoint lock count exceeds safety limit")
	}
	state := checkpoint{Version: checkpointVersion, Locks: make([]checkpointLock, 0, len(m.byToken))}
	for token, n := range m.byToken {
		saved := checkpointLock{Token: token, Details: n.details}
		if n.details.Duration >= 0 {
			expiry := n.expiry
			saved.ExpiresAt = &expiry
		}
		if err := validateCheckpointLock(saved); err != nil {
			return nil, fmt.Errorf("memlock: invalid live lock metadata: %w", err)
		}
		state.Locks = append(state.Locks, saved)
	}
	// Stable output aids audit and tests without exposing tokens in logs.
	sort.Slice(state.Locks, func(i, j int) bool {
		if state.Locks[i].Details.Ns != state.Locks[j].Details.Ns {
			return state.Locks[i].Details.Ns < state.Locks[j].Details.Ns
		}
		return state.Locks[i].Details.Root < state.Locks[j].Details.Root
	})
	data, err := json.Marshal(state)
	if err != nil {
		return nil, fmt.Errorf("memlock: encode checkpoint: %w", err)
	}
	if len(data) > maxCheckpointBytes {
		return nil, errors.New("memlock: checkpoint bytes exceed safety limit")
	}
	return data, nil
}

// Restore imports an entire checkpoint into an empty in-memory lock system.
// It retains the original tokens and absolute deadlines: downtime consumes TTL.
// Invalid, duplicate or conflicting entries fail the whole import without any
// partial mutation. Legitimately expired entries are validated but not restored.
func Restore(ls LockSystem, now time.Time, data []byte) error {
	m, ok := ls.(*memLS)
	if !ok || m == nil {
		return errors.New("memlock: unsupported checkpoint implementation")
	}
	if len(data) == 0 || len(data) > maxCheckpointBytes || !utf8.Valid(data) {
		return errors.New("memlock: invalid checkpoint size or encoding")
	}
	if err := rejectDuplicateJSONFields(data); err != nil {
		return fmt.Errorf("memlock: invalid checkpoint JSON: %w", err)
	}
	var state checkpoint
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&state); err != nil {
		return fmt.Errorf("memlock: decode checkpoint: %w", err)
	}
	if err := decoder.Decode(new(any)); err != io.EOF {
		return errors.New("memlock: checkpoint must contain one JSON value")
	}
	if state.Version != checkpointVersion || state.Locks == nil || len(state.Locks) > maxCheckpointLocks {
		return errors.New("memlock: invalid checkpoint schema or lock count")
	}

	m.mu.Lock()
	defer m.mu.Unlock()
	if len(m.byToken) != 0 || len(m.byExpiry) != 0 {
		return errors.New("memlock: checkpoint destination must be empty")
	}
	for _, nodes := range m.byName {
		if len(nodes) != 0 {
			return errors.New("memlock: checkpoint destination must be empty")
		}
	}
	staged := NewMemLS(m.hasher, m.l).(*memLS)
	validated := NewMemLS(m.hasher, m.l).(*memLS)
	seenTokens := make(map[string]struct{}, len(state.Locks))
	seenRoots := make(map[string]map[string]struct{})
	for index, saved := range state.Locks {
		if err := validateCheckpointLock(saved); err != nil {
			return fmt.Errorf("memlock: invalid checkpoint lock %d: %w", index, err)
		}
		if _, exists := seenTokens[saved.Token]; exists {
			return errors.New("memlock: duplicate checkpoint token")
		}
		seenTokens[saved.Token] = struct{}{}
		detail := saved.Details
		if seenRoots[detail.Ns] == nil {
			seenRoots[detail.Ns] = make(map[string]struct{})
		}
		if _, exists := seenRoots[detail.Ns][detail.Root]; exists {
			return errors.New("memlock: duplicate checkpoint resource")
		}
		seenRoots[detail.Ns][detail.Root] = struct{}{}
		// Even expired records must represent a structurally valid snapshot;
		// skipping their conflict validation would accept a damaged checkpoint.
		if conflicts := validated.canCreate(index, detail.Ns, detail.Root, detail.ZeroDepth); len(conflicts) > 0 {
			return errors.New("memlock: conflicting checkpoint resources")
		}
		validatedNode := validated.create(detail.Ns, detail.Root, saved.Token)
		validatedNode.details = detail
		validated.byToken[saved.Token] = validatedNode
		if saved.ExpiresAt != nil && !now.Before(*saved.ExpiresAt) {
			continue
		}
		if conflicts := staged.canCreate(index, detail.Ns, detail.Root, detail.ZeroDepth); len(conflicts) > 0 {
			return errors.New("memlock: conflicting checkpoint resources")
		}
		n := staged.create(detail.Ns, detail.Root, saved.Token)
		n.details = detail
		staged.byToken[saved.Token] = n
		if saved.ExpiresAt != nil {
			n.expiry = *saved.ExpiresAt
			heap.Push(&staged.byExpiry, n)
		}
	}
	m.byName, m.byToken, m.byExpiry = staged.byName, staged.byToken, staged.byExpiry
	return nil
}

func validateCheckpointLock(saved checkpointLock) error {
	detail := saved.Details
	if saved.Token == "" || !utf8.ValidString(saved.Token) || strings.ContainsRune(saved.Token, '\x00') {
		return errors.New("invalid token")
	}
	if detail.Token != "" && detail.Token != saved.Token {
		return errors.New("token metadata mismatch")
	}
	if detail.Ns == "" || !utf8.ValidString(detail.Ns) || strings.ContainsRune(detail.Ns, '\x00') {
		return errors.New("invalid namespace")
	}
	if detail.Root == "" || !utf8.ValidString(detail.Root) || strings.ContainsRune(detail.Root, '\x00') || detail.Root != util.SlashClean(detail.Root) {
		return errors.New("resource path must be canonical and absolute")
	}
	if detail.Type != types.FileTypeFile && detail.Type != types.FileTypeFolder {
		return errors.New("invalid file type")
	}
	if (detail.Duration >= 0) != (saved.ExpiresAt != nil) {
		return errors.New("deadline must match finite lock lifetime")
	}
	if saved.ExpiresAt != nil && saved.ExpiresAt.IsZero() {
		return errors.New("finite lock is missing an absolute deadline")
	}
	return nil
}

// encoding/json normally accepts duplicate object fields. Reject them before
// schema decoding so a checkpoint cannot have ambiguous tokens or deadlines.
func rejectDuplicateJSONFields(data []byte) error {
	decoder := json.NewDecoder(bytes.NewReader(data))
	var value func(int) error
	value = func(depth int) error {
		if depth > 32 {
			return errors.New("JSON nesting exceeds safety limit")
		}
		token, err := decoder.Token()
		if err != nil {
			return err
		}
		delimiter, composite := token.(json.Delim)
		if !composite {
			return nil
		}
		switch delimiter {
		case '{':
			seen := make(map[string]struct{})
			for decoder.More() {
				key, err := decoder.Token()
				if err != nil {
					return err
				}
				name, ok := key.(string)
				if !ok {
					return errors.New("object key is not a string")
				}
				// encoding/json field matching is case-insensitive too.
				name = strings.ToLower(name)
				if _, duplicate := seen[name]; duplicate {
					return errors.New("duplicate object field")
				}
				seen[name] = struct{}{}
				if err := value(depth + 1); err != nil {
					return err
				}
			}
		case '[':
			for decoder.More() {
				if err := value(depth + 1); err != nil {
					return err
				}
			}
		default:
			return errors.New("unexpected JSON delimiter")
		}
		_, err = decoder.Token()
		return err
	}
	if err := value(0); err != nil {
		return err
	}
	if _, err := decoder.Token(); err != io.EOF {
		return errors.New("JSON contains trailing data")
	}
	return nil
}
