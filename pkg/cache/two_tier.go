package cache

import (
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/hashicorp/golang-lru/v2/simplelru"
)

const (
	defaultL1MaxEntries = 1024
	defaultL1TTL        = 30 * time.Second
)

// InvalidationEvent describes a cache mutation that invalidates L1 entries.
type InvalidationEvent struct {
	Origin string   `json:"origin,omitempty"`
	Prefix string   `json:"prefix,omitempty"`
	Keys   []string `json:"keys,omitempty"`
	All    bool     `json:"all,omitempty"`
	IsSet  bool     `json:"is_set,omitempty"`
}

type invalidationObservable interface {
	addInvalidationListener(fn func(InvalidationEvent)) uint64
	removeInvalidationListener(id uint64)
}

type coherenceChecker interface {
	IsCacheCoherent() bool
}

type invalidationHub struct {
	mu     sync.RWMutex
	nextID uint64
	subs   map[uint64]func(InvalidationEvent)
}

func (h *invalidationHub) add(fn func(InvalidationEvent)) uint64 {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.subs == nil {
		h.subs = make(map[uint64]func(InvalidationEvent))
	}
	h.nextID++
	id := h.nextID
	h.subs[id] = fn
	return id
}

func (h *invalidationHub) remove(id uint64) {
	h.mu.Lock()
	defer h.mu.Unlock()
	delete(h.subs, id)
}

func (h *invalidationHub) notify(ev InvalidationEvent) {
	h.mu.RLock()
	if len(h.subs) == 0 {
		h.mu.RUnlock()
		return
	}
	callbacks := make([]func(InvalidationEvent), 0, len(h.subs))
	for _, fn := range h.subs {
		callbacks = append(callbacks, fn)
	}
	h.mu.RUnlock()

	for _, fn := range callbacks {
		fn(ev)
	}
}

type l1Entry struct {
	value     any
	expiresAt time.Time
}

// TwoTierOption configures a TwoTierStore.
type TwoTierOption func(*twoTierConfig)

type twoTierConfig struct {
	maxEntries      int
	ttl             time.Duration
	allowedPrefixes []string
	coherenceCheck  func() bool
	nowFunc         func() time.Time
}

// WithL1MaxEntries sets the bounded capacity of the in-process L1 LRU cache.
// A non-positive value disables L1 caching and passes all operations to L2.
func WithL1MaxEntries(n int) TwoTierOption {
	return func(c *twoTierConfig) {
		c.maxEntries = n
	}
}

// WithL1TTL sets the short TTL for entries in the in-process L1 cache.
func WithL1TTL(d time.Duration) TwoTierOption {
	return func(c *twoTierConfig) {
		c.ttl = d
	}
}

// WithAllowedPrefixes restricts L1 caching to keys matching at least one prefix.
// Keys outside the allowlist are always served directly from L2.
func WithAllowedPrefixes(prefixes ...string) TwoTierOption {
	return func(c *twoTierConfig) {
		c.allowedPrefixes = slices.Clone(prefixes)
	}
}

// WithCoherenceCheck overrides the coherence check deciding when L1 reads are safe.
// When it returns false, reads bypass L1 directly to L2 to avoid stale data.
func WithCoherenceCheck(fn func() bool) TwoTierOption {
	return func(c *twoTierConfig) {
		c.coherenceCheck = fn
	}
}

// WithL1NowFunc overrides the clock used for L1 TTL expiration checks (testing).
func WithL1NowFunc(now func() time.Time) TwoTierOption {
	return func(c *twoTierConfig) {
		c.nowFunc = now
	}
}

// TwoTierStats captures L1 cache operational counters.
type TwoTierStats struct {
	Hits          uint64
	Misses        uint64
	Bypassed      uint64
	Evictions     uint64
	Invalidations uint64
	Len           int
	MaxEntries    int
	L1Enabled     bool
	Coherent      bool
}

// TwoTierStore wraps an L2 cache.Driver with a bounded in-process L1 LRU cache.
// L1 automatically bypasses to L2 whenever coherence cannot be guaranteed (such
// as when Redis Pub/Sub invalidation is unavailable or disconnected).
type TwoTierStore struct {
	l2              Driver
	maxEntries      int
	ttl             time.Duration
	allowedPrefixes []string
	coherenceCheck  func() bool
	now             func() time.Time

	mu            sync.Mutex
	lru           *simplelru.LRU[string, l1Entry]
	epoch         uint64
	deleteEpoch   uint64
	writeSeq      uint64
	listenerID    uint64
	observable    invalidationObservable
	evictions     atomic.Uint64
	hits          atomic.Uint64
	misses        atomic.Uint64
	bypassed      atomic.Uint64
	invalidations atomic.Uint64
}

var _ Driver = (*TwoTierStore)(nil)

// NewTwoTierStore creates a two-tier cache wrapping l2 with a bounded L1 LRU.
func NewTwoTierStore(l2 Driver, opts ...TwoTierOption) *TwoTierStore {
	cfg := twoTierConfig{
		maxEntries: defaultL1MaxEntries,
		ttl:        defaultL1TTL,
		nowFunc:    time.Now,
	}
	for _, opt := range opts {
		if opt != nil {
			opt(&cfg)
		}
	}
	if cfg.ttl <= 0 {
		cfg.ttl = defaultL1TTL
	}
	if cfg.nowFunc == nil {
		cfg.nowFunc = time.Now
	}

	store := &TwoTierStore{
		l2:              l2,
		maxEntries:      cfg.maxEntries,
		ttl:             cfg.ttl,
		allowedPrefixes: cfg.allowedPrefixes,
		coherenceCheck:  cfg.coherenceCheck,
		now:             cfg.nowFunc,
	}
	if store.coherenceCheck == nil {
		if checker, ok := l2.(coherenceChecker); ok {
			store.coherenceCheck = checker.IsCacheCoherent
		}
	}

	if store.maxEntries > 0 {
		lruCache, err := simplelru.NewLRU[string, l1Entry](store.maxEntries, func(string, l1Entry) {
			store.evictions.Add(1)
		})
		if err == nil {
			store.lru = lruCache
		}
	}

	if obs, ok := l2.(invalidationObservable); ok {
		store.observable = obs
		store.listenerID = obs.addInvalidationListener(store.handleInvalidationEvent)
	}

	return store
}

// Close detaches the L1 invalidation listener from L2 and clears L1.
func (t *TwoTierStore) Close() {
	if t.observable != nil && t.listenerID != 0 {
		t.observable.removeInvalidationListener(t.listenerID)
		t.listenerID = 0
	}
	t.Purge()
}

// L2 returns the underlying L2 cache driver.
func (t *TwoTierStore) L2() Driver {
	return t.l2
}

// Stats returns a point-in-time snapshot of L1 cache counters and state.
func (t *TwoTierStore) Stats() TwoTierStats {
	t.mu.Lock()
	length := 0
	if t.lru != nil {
		length = t.lru.Len()
	}
	t.mu.Unlock()

	coherent := t.isCoherent()
	return TwoTierStats{
		Hits:          t.hits.Load(),
		Misses:        t.misses.Load(),
		Bypassed:      t.bypassed.Load(),
		Evictions:     t.evictions.Load(),
		Invalidations: t.invalidations.Load(),
		Len:           length,
		MaxEntries:    t.maxEntries,
		L1Enabled:     t.lru != nil,
		Coherent:      coherent,
	}
}

func (t *TwoTierStore) isCoherent() bool {
	if t.coherenceCheck == nil {
		return true
	}
	return t.coherenceCheck()
}

func (t *TwoTierStore) isL1Active() bool {
	return t.lru != nil && t.isCoherent()
}

func (t *TwoTierStore) keyAllowed(key string) bool {
	if len(t.allowedPrefixes) == 0 {
		return true
	}
	for _, prefix := range t.allowedPrefixes {
		if strings.HasPrefix(key, prefix) {
			return true
		}
	}
	return false
}

func (t *TwoTierStore) entryTTL(ttlSeconds int) time.Duration {
	if ttlSeconds > 0 {
		requested := time.Duration(ttlSeconds) * time.Second
		if requested < t.ttl {
			return requested
		}
	}
	return t.ttl
}

// Purge removes all entries from L1 immediately.
func (t *TwoTierStore) Purge() {
	t.handleInvalidationEvent(InvalidationEvent{All: true})
}

func (t *TwoTierStore) handleInvalidationEvent(ev InvalidationEvent) {
	if t.lru == nil {
		return
	}
	t.invalidations.Add(1)
	t.mu.Lock()
	defer t.mu.Unlock()
	t.epoch++
	if !ev.IsSet {
		t.deleteEpoch++
	}
	if ev.All {
		t.lru.Purge()
		return
	}
	if len(ev.Keys) == 0 {
		if ev.Prefix == "" {
			t.lru.Purge()
			return
		}
		for _, k := range t.lru.Keys() {
			if strings.HasPrefix(k, ev.Prefix) {
				t.lru.Remove(k)
			}
		}
		return
	}
	for _, k := range ev.Keys {
		t.lru.Remove(ev.Prefix + k)
	}
}

func (t *TwoTierStore) getFromL1Locked(key string, now time.Time) (any, bool) {
	entry, ok := t.lru.Get(key)
	if !ok {
		return nil, false
	}
	if !now.Before(entry.expiresAt) {
		t.lru.Remove(key)
		return nil, false
	}
	return entry.value, true
}

// Get retrieves key from L1 if active and valid, falling back to L2 on miss or bypass.
func (t *TwoTierStore) Get(key string) (any, bool) {
	if !t.keyAllowed(key) || !t.isL1Active() {
		t.bypassed.Add(1)
		return t.l2.Get(key)
	}

	now := t.now()
	t.mu.Lock()
	if val, ok := t.getFromL1Locked(key, now); ok {
		t.mu.Unlock()
		t.hits.Add(1)
		return val, true
	}
	loadEpoch := t.epoch
	t.mu.Unlock()

	t.misses.Add(1)
	val, ok := t.l2.Get(key)
	if !ok || !t.isL1Active() {
		return val, ok
	}

	t.mu.Lock()
	if t.epoch == loadEpoch && t.isCoherent() {
		t.lru.Add(key, l1Entry{
			value:     val,
			expiresAt: t.now().Add(t.ttl),
		})
	}
	t.mu.Unlock()
	return val, true
}

// Gets retrieves multiple keys with prefix, satisfying coherent L1 hits locally and querying L2 for misses.
func (t *TwoTierStore) Gets(keys []string, prefix string) (map[string]any, []string) {
	if len(keys) == 0 {
		return map[string]any{}, nil
	}
	if !t.isL1Active() {
		t.bypassed.Add(uint64(len(keys)))
		return t.l2.Gets(keys, prefix)
	}

	now := t.now()
	res := make(map[string]any, len(keys))
	l2Keys := make([]string, 0, len(keys))

	t.mu.Lock()
	loadEpoch := t.epoch
	for _, k := range keys {
		fullKey := prefix + k
		if !t.keyAllowed(fullKey) {
			t.bypassed.Add(1)
			l2Keys = append(l2Keys, k)
			continue
		}
		if val, ok := t.getFromL1Locked(fullKey, now); ok {
			t.hits.Add(1)
			res[k] = val
		} else {
			t.misses.Add(1)
			l2Keys = append(l2Keys, k)
		}
	}
	t.mu.Unlock()

	if len(l2Keys) == 0 {
		return res, nil
	}

	l2Res, missed := t.l2.Gets(l2Keys, prefix)
	if len(l2Res) > 0 && t.isL1Active() {
		expiresAt := t.now().Add(t.ttl)
		t.mu.Lock()
		if t.epoch == loadEpoch && t.isCoherent() {
			for k, v := range l2Res {
				fullKey := prefix + k
				if t.keyAllowed(fullKey) {
					t.lru.Add(fullKey, l1Entry{value: v, expiresAt: expiresAt})
				}
			}
		}
		t.mu.Unlock()
	}

	for k, v := range l2Res {
		res[k] = v
	}
	return res, missed
}

// Set writes key to L2 and keeps L1 linearizable.
func (t *TwoTierStore) Set(key string, value any, ttl int) error {
	var (
		preDeleteEpoch uint64
		myWriteSeq     uint64
	)
	allowed := t.keyAllowed(key)
	if t.lru != nil && allowed {
		t.mu.Lock()
		t.epoch++
		t.writeSeq++
		t.lru.Remove(key)
		preDeleteEpoch = t.deleteEpoch
		myWriteSeq = t.writeSeq
		t.mu.Unlock()
	}

	err := t.l2.Set(key, value, ttl)
	if err != nil || t.lru == nil || !allowed || !t.isL1Active() {
		return err
	}

	t.mu.Lock()
	if t.deleteEpoch == preDeleteEpoch && t.writeSeq == myWriteSeq && t.isCoherent() {
		t.lru.Add(key, l1Entry{
			value:     value,
			expiresAt: t.now().Add(t.entryTTL(ttl)),
		})
	}
	t.mu.Unlock()
	return nil
}

// Sets batch-writes prefixed values to L2 and keeps L1 linearizable.
func (t *TwoTierStore) Sets(values map[string]any, prefix string) error {
	var (
		preDeleteEpoch uint64
		myWriteSeq     uint64
	)
	if t.lru != nil && len(values) > 0 {
		t.mu.Lock()
		t.epoch++
		t.writeSeq++
		for k := range values {
			t.lru.Remove(prefix + k)
		}
		preDeleteEpoch = t.deleteEpoch
		myWriteSeq = t.writeSeq
		t.mu.Unlock()
	}

	err := t.l2.Sets(values, prefix)
	if err != nil || t.lru == nil || len(values) == 0 || !t.isL1Active() {
		return err
	}

	expiresAt := t.now().Add(t.ttl)
	t.mu.Lock()
	if t.deleteEpoch == preDeleteEpoch && t.writeSeq == myWriteSeq && t.isCoherent() {
		for k, v := range values {
			fullKey := prefix + k
			if t.keyAllowed(fullKey) {
				t.lru.Add(fullKey, l1Entry{value: v, expiresAt: expiresAt})
			}
		}
	}
	t.mu.Unlock()
	return nil
}

// Delete removes keys (or all keys matching prefix when keys is empty) from L1 and L2.
func (t *TwoTierStore) Delete(prefix string, keys ...string) error {
	t.handleInvalidationEvent(InvalidationEvent{Prefix: prefix, Keys: keys})
	err := t.l2.Delete(prefix, keys...)
	t.handleInvalidationEvent(InvalidationEvent{Prefix: prefix, Keys: keys})
	return err
}

// Persist delegates persistence to L2.
func (t *TwoTierStore) Persist(path string) error {
	return t.l2.Persist(path)
}

// Restore delegates restore to L2 and purges L1.
func (t *TwoTierStore) Restore(path string) error {
	err := t.l2.Restore(path)
	t.Purge()
	return err
}

// DeleteAll clears L1 and L2.
func (t *TwoTierStore) DeleteAll() error {
	t.Purge()
	err := t.l2.DeleteAll()
	t.Purge()
	return err
}

func (t *TwoTierStore) consumeOnce(key string) (any, bool, error) {
	t.handleInvalidationEvent(InvalidationEvent{Keys: []string{key}})
	return ConsumeOnce(t.l2, key)
}
