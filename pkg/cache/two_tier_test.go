package cache

import (
	"context"
	"errors"
	"fmt"
	"io"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/gomodule/redigo/redis"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type blockingL2Driver struct {
	Driver
	onGetEnter chan struct{}
	releaseGet chan struct{}
	blockOnce  atomic.Bool
}

func (b *blockingL2Driver) Get(key string) (any, bool) {
	val, ok := b.Driver.Get(key)
	if b.blockOnce.CompareAndSwap(true, false) {
		close(b.onGetEnter)
		<-b.releaseGet
	}
	return val, ok
}

func TestTwoTierStoreBoundedLRUAndTTL(t *testing.T) {
	now := time.Unix(1700000000, 0)
	var mu sync.Mutex
	clock := func() time.Time {
		mu.Lock()
		defer mu.Unlock()
		return now
	}
	advance := func(d time.Duration) {
		mu.Lock()
		now = now.Add(d)
		mu.Unlock()
	}

	l2 := NewMemoStore("", nil)
	require.NoError(t, l2.Set("setting_a", "va", -1))
	require.NoError(t, l2.Set("setting_b", "vb", -1))
	require.NoError(t, l2.Set("setting_c", "vc", -1))

	store := NewTwoTierStore(
		l2,
		WithL1MaxEntries(2),
		WithL1TTL(10*time.Second),
		WithAllowedPrefixes("setting_"),
		WithL1NowFunc(clock),
	)
	defer store.Close()

	// Misses populate L1; setting_a becomes LRU, then MRU on re-read.
	v, ok := store.Get("setting_a")
	require.True(t, ok)
	assert.Equal(t, "va", v)
	v, ok = store.Get("setting_b")
	require.True(t, ok)
	assert.Equal(t, "vb", v)
	v, ok = store.Get("setting_a") // L1 hit -> setting_b is now LRU.
	require.True(t, ok)
	assert.Equal(t, "va", v)

	// Reading setting_c evicts setting_b due to maxEntries=2.
	v, ok = store.Get("setting_c")
	require.True(t, ok)
	assert.Equal(t, "vc", v)

	stats := store.Stats()
	assert.Equal(t, 2, stats.Len)
	assert.Equal(t, uint64(1), stats.Hits)
	assert.Equal(t, uint64(3), stats.Misses)
	assert.Equal(t, uint64(1), stats.Evictions)

	// Mutate L2 backing directly without going through store.Set only to verify
	// setting_b was evicted (while expired entries expire by TTL).
	require.NoError(t, store.Set("setting_short", "short_1", 2))
	v, ok = store.Get("setting_short")
	require.True(t, ok)
	assert.Equal(t, "short_1", v)

	// Advance past short L1 TTL (clamped to 2s) and confirm re-fetch from L2.
	advance(3 * time.Second)
	_, ok = store.Get("setting_short")
	require.True(t, ok)

	// Non-allowlisted prefix bypasses L1 completely.
	require.NoError(t, l2.Set("session_1", "tok", -1))
	beforeBypass := store.Stats().Bypassed
	v, ok = store.Get("session_1")
	require.True(t, ok)
	assert.Equal(t, "tok", v)
	assert.Equal(t, beforeBypass+1, store.Stats().Bypassed)

	// Zero capacity disables L1.
	disabled := NewTwoTierStore(l2, WithL1MaxEntries(0))
	defer disabled.Close()
	assert.False(t, disabled.Stats().L1Enabled)
	v, ok = disabled.Get("setting_a")
	require.True(t, ok)
	assert.Equal(t, "va", v)
	assert.Equal(t, uint64(1), disabled.Stats().Bypassed)

	// ConsumeOnce remains strictly atomic through TwoTierStore.
	require.NoError(t, l2.Set("setting_once", "secret", -1))
	_, _ = store.Get("setting_once")
	consumed, ok, err := ConsumeOnce(store, "setting_once")
	require.NoError(t, err)
	require.True(t, ok)
	assert.Equal(t, "secret", consumed)
	_, ok = store.Get("setting_once")
	assert.False(t, ok)
}

func TestTwoTierStoreSyncInvalidationAndRaceFreeEpoch(t *testing.T) {
	l2 := NewMemoStore("", nil)
	require.NoError(t, l2.Set("setting_site", "v1", -1))
	require.NoError(t, l2.Set("group_1", "g1", -1))
	require.NoError(t, l2.Set("group_2", "g2", -1))

	storeA := NewTwoTierStore(l2, WithAllowedPrefixes("setting_", "group_"))
	storeB := NewTwoTierStore(l2, WithAllowedPrefixes("setting_", "group_"))
	defer storeA.Close()
	defer storeB.Close()

	// Warm both L1s.
	v, ok := storeA.Get("setting_site")
	require.True(t, ok)
	assert.Equal(t, "v1", v)
	v, ok = storeB.Get("setting_site")
	require.True(t, ok)
	assert.Equal(t, "v1", v)

	// Direct L2 mutation invalidates both stores synchronously.
	require.NoError(t, l2.Set("setting_site", "v2", -1))
	v, ok = storeA.Get("setting_site")
	require.True(t, ok)
	assert.Equal(t, "v2", v)
	v, ok = storeB.Get("setting_site")
	require.True(t, ok)
	assert.Equal(t, "v2", v)

	// Prefix delete clears all matching keys across L1s.
	_, _ = storeA.Gets([]string{"1", "2"}, "group_")
	require.NoError(t, l2.Delete("group_"))
	_, ok = storeA.Get("group_1")
	assert.False(t, ok)
	_, ok = storeA.Get("group_2")
	assert.False(t, ok)

	// Test concurrent Get-miss vs Delete linearizability (stale Get must not poison L1).
	wrapper := &blockingL2Driver{
		Driver:     l2,
		onGetEnter: make(chan struct{}),
		releaseGet: make(chan struct{}),
	}
	require.NoError(t, l2.Set("setting_race", "stale", -1))
	raceStore := NewTwoTierStore(wrapper, WithAllowedPrefixes("setting_"))
	defer raceStore.Close()
	listenerID := l2.addInvalidationListener(raceStore.handleInvalidationEvent)
	defer l2.removeInvalidationListener(listenerID)

	wrapper.blockOnce.Store(true)
	readDone := make(chan any, 1)
	go func() {
		val, _ := raceStore.Get("setting_race")
		readDone <- val
	}()

	<-wrapper.onGetEnter
	require.NoError(t, raceStore.Delete("setting_", "race"))
	close(wrapper.releaseGet)
	<-readDone

	// L1 must NOT contain "stale" after Delete intervened before L1 populate.
	_, ok = raceStore.Get("setting_race")
	assert.False(t, ok)

	// Parallel -race stress across multiple stores.
	var wg sync.WaitGroup
	for g := 0; g < 8; g++ {
		wg.Add(1)
		go func(id int) {
			defer wg.Done()
			for i := 0; i < 100; i++ {
				k := fmt.Sprintf("setting_%d", i%10)
				switch (id + i) % 4 {
				case 0:
					_ = storeA.Set(k, fmt.Sprintf("val-%d-%d", id, i), 5)
				case 1:
					_, _ = storeB.Get(k)
				case 2:
					_, _ = storeA.Gets([]string{"0", "1", "2"}, "setting_")
				case 3:
					_ = storeB.Delete("setting_", fmt.Sprintf("%d", i%10))
				}
				_ = storeA.Stats()
			}
		}(g)
	}
	wg.Wait()
}

// --- In-memory Redis cluster + Pub/Sub broker for deterministic L1/L2 tests ---

type memRedisBackend struct {
	mu          sync.RWMutex
	kv          map[string][]byte
	subsMu      sync.Mutex
	subscribers map[string][]*memPubSubConn
}

func newMemRedisBackend() *memRedisBackend {
	return &memRedisBackend{
		kv:          make(map[string][]byte),
		subscribers: make(map[string][]*memPubSubConn),
	}
}

func (b *memRedisBackend) publish(channel string, payload []byte) int64 {
	b.subsMu.Lock()
	conns := append([]*memPubSubConn(nil), b.subscribers[channel]...)
	b.subsMu.Unlock()

	for _, c := range conns {
		c.enqueue([]any{[]byte("message"), []byte(channel), append([]byte(nil), payload...)})
	}
	return int64(len(conns))
}

func (b *memRedisBackend) registerSub(channel string, c *memPubSubConn) {
	b.subsMu.Lock()
	b.subscribers[channel] = append(b.subscribers[channel], c)
	b.subsMu.Unlock()
}

func (b *memRedisBackend) unregisterSub(c *memPubSubConn) {
	b.subsMu.Lock()
	defer b.subsMu.Unlock()
	for ch, list := range b.subscribers {
		kept := list[:0]
		for _, item := range list {
			if item != c {
				kept = append(kept, item)
			}
		}
		b.subscribers[ch] = kept
	}
}

func (b *memRedisBackend) newKVConn() redis.Conn {
	return &memKVConn{backend: b}
}

type memKVConn struct {
	backend *memRedisBackend
	closed  atomic.Bool
}

func (c *memKVConn) Close() error {
	c.closed.Store(true)
	return nil
}
func (c *memKVConn) Err() error { return nil }
func (c *memKVConn) Do(cmd string, args ...any) (any, error) {
	switch cmd {
	case "":
		return nil, nil
	case "PING":
		return "PONG", nil
	case "SET":
		key := fmt.Sprint(args[0])
		val := append([]byte(nil), args[1].([]byte)...)
		c.backend.mu.Lock()
		c.backend.kv[key] = val
		c.backend.mu.Unlock()
		return "OK", nil
	case "SETEX":
		key := fmt.Sprint(args[0])
		val := append([]byte(nil), args[2].([]byte)...)
		c.backend.mu.Lock()
		c.backend.kv[key] = val
		c.backend.mu.Unlock()
		return "OK", nil
	case "MSET":
		c.backend.mu.Lock()
		for i := 0; i+1 < len(args); i += 2 {
			key := fmt.Sprint(args[i])
			val := append([]byte(nil), args[i+1].([]byte)...)
			c.backend.kv[key] = val
		}
		c.backend.mu.Unlock()
		return "OK", nil
	case "GET":
		key := fmt.Sprint(args[0])
		c.backend.mu.RLock()
		val, ok := c.backend.kv[key]
		c.backend.mu.RUnlock()
		if !ok {
			return nil, nil
		}
		return append([]byte(nil), val...), nil
	case "MGET":
		out := make([]any, len(args))
		c.backend.mu.RLock()
		for i, a := range args {
			if val, ok := c.backend.kv[fmt.Sprint(a)]; ok {
				out[i] = append([]byte(nil), val...)
			} else {
				out[i] = nil
			}
		}
		c.backend.mu.RUnlock()
		return out, nil
	case "KEYS":
		pat := fmt.Sprint(args[0])
		prefix := pat
		if len(pat) > 0 && pat[len(pat)-1] == '*' {
			prefix = pat[:len(pat)-1]
		}
		c.backend.mu.RLock()
		var out []any
		for k := range c.backend.kv {
			if len(prefix) == 0 || (len(k) >= len(prefix) && k[:len(prefix)] == prefix) {
				out = append(out, []byte(k))
			}
		}
		c.backend.mu.RUnlock()
		return out, nil
	case "DEL":
		var deleted int64
		c.backend.mu.Lock()
		for _, a := range args {
			key := fmt.Sprint(a)
			if _, ok := c.backend.kv[key]; ok {
				delete(c.backend.kv, key)
				deleted++
			}
		}
		c.backend.mu.Unlock()
		return deleted, nil
	case "FLUSHDB":
		c.backend.mu.Lock()
		clear(c.backend.kv)
		c.backend.mu.Unlock()
		return "OK", nil
	case "PUBLISH":
		ch := fmt.Sprint(args[0])
		var payload []byte
		switch p := args[1].(type) {
		case []byte:
			payload = p
		case string:
			payload = []byte(p)
		}
		return c.backend.publish(ch, payload), nil
	default:
		return nil, fmt.Errorf("unsupported command %q", cmd)
	}
}
func (c *memKVConn) Send(string, ...any) error { return nil }
func (c *memKVConn) Flush() error              { return nil }
func (c *memKVConn) Receive() (any, error)     { return nil, io.EOF }

type memTimeoutError struct{}

func (memTimeoutError) Error() string   { return "i/o timeout" }
func (memTimeoutError) Timeout() bool   { return true }
func (memTimeoutError) Temporary() bool { return true }

type memPubSubConn struct {
	backend *memRedisBackend
	queue   chan any
	closed  chan struct{}
	once    sync.Once
}

var _ redis.ConnWithTimeout = (*memPubSubConn)(nil)

func newMemPubSubConn(backend *memRedisBackend) *memPubSubConn {
	return &memPubSubConn{
		backend: backend,
		queue:   make(chan any, 64),
		closed:  make(chan struct{}),
	}
}

func (c *memPubSubConn) enqueue(msg any) {
	select {
	case <-c.closed:
		return
	default:
	}
	select {
	case c.queue <- msg:
	case <-c.closed:
	}
}

func (c *memPubSubConn) dropWithError() {
	c.once.Do(func() {
		c.backend.unregisterSub(c)
		close(c.closed)
	})
}

func (c *memPubSubConn) Close() error {
	c.dropWithError()
	return nil
}
func (c *memPubSubConn) Err() error {
	select {
	case <-c.closed:
		return io.EOF
	default:
		return nil
	}
}
func (c *memPubSubConn) Do(string, ...any) (any, error) { return nil, errors.New("not supported") }
func (c *memPubSubConn) DoWithTimeout(time.Duration, string, ...any) (any, error) {
	return nil, errors.New("not supported")
}
func (c *memPubSubConn) Send(cmd string, args ...any) error {
	select {
	case <-c.closed:
		return io.EOF
	default:
	}
	switch cmd {
	case "SUBSCRIBE":
		for i, a := range args {
			ch := fmt.Sprint(a)
			c.backend.registerSub(ch, c)
			c.enqueue([]any{[]byte("subscribe"), []byte(ch), int64(i + 1)})
		}
	case "PING":
		var data string
		if len(args) > 0 {
			data = fmt.Sprint(args[0])
		}
		c.enqueue([]any{[]byte("pong"), []byte(data)})
	}
	return nil
}
func (c *memPubSubConn) Flush() error { return nil }
func (c *memPubSubConn) Receive() (any, error) {
	return c.ReceiveWithTimeout(0)
}
func (c *memPubSubConn) ReceiveWithTimeout(timeout time.Duration) (any, error) {
	if timeout <= 0 {
		select {
		case msg := <-c.queue:
			return msg, nil
		case <-c.closed:
			return nil, io.EOF
		}
	}
	timer := time.NewTimer(timeout)
	defer timer.Stop()
	select {
	case msg := <-c.queue:
		return msg, nil
	case <-c.closed:
		return nil, io.EOF
	case <-timer.C:
		return nil, memTimeoutError{}
	}
}

func newTestRedisNode(backend *memRedisBackend) *RedisStore {
	return &RedisStore{
		pool: &redis.Pool{
			MaxIdle: 4,
			Dial: func() (redis.Conn, error) {
				return backend.newKVConn(), nil
			},
		},
	}
}

func TestRedisPubSubInvalidationAndDegradation(t *testing.T) {
	backend := newMemRedisBackend()
	nodeA := newTestRedisNode(backend)
	nodeB := newTestRedisNode(backend)

	tierA := NewTwoTierStore(nodeA, WithAllowedPrefixes("setting_", "group_"))
	tierB := NewTwoTierStore(nodeB, WithAllowedPrefixes("setting_", "group_"))
	defer tierA.Close()
	defer tierB.Close()

	// Before StartPubSub, L1 must automatically bypass to L2 to prevent stale reads.
	require.NoError(t, nodeA.Set("setting_siteName", "initial", -1))
	assert.False(t, nodeA.IsCacheCoherent())
	val, ok := tierB.Get("setting_siteName")
	require.True(t, ok)
	assert.Equal(t, "initial", val)
	assert.Zero(t, tierB.Stats().Hits)
	assert.Positive(t, tierB.Stats().Bypassed)

	// Start Pub/Sub on both nodes. Notice memKVConn intentionally does NOT
	// implement redis.ConnWithTimeout so notifyAndPublish also verifies the
	// fallback path when pooled connections omit ConnWithTimeout.
	var (
		mu      sync.Mutex
		connsA  []*memPubSubConn
		allowA  atomic.Bool
		allowB  atomic.Bool
	)
	allowA.Store(true)
	allowB.Store(true)

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	nodeA.StartPubSub(
		ctx,
		WithPubSubChannel("test:invalidate"),
		WithPubSubReconnectInterval(15*time.Millisecond, 50*time.Millisecond),
		WithPubSubPingInterval(50*time.Millisecond),
		WithPubSubDialer(func(context.Context) (redis.Conn, error) {
			if !allowA.Load() {
				return nil, errors.New("dial blocked")
			}
			c := newMemPubSubConn(backend)
			mu.Lock()
			connsA = append(connsA, c)
			mu.Unlock()
			return c, nil
		}),
	)
	nodeB.StartPubSub(
		ctx,
		WithPubSubChannel("test:invalidate"),
		WithPubSubReconnectInterval(15*time.Millisecond, 50*time.Millisecond),
		WithPubSubPingInterval(50*time.Millisecond),
		WithPubSubDialer(func(context.Context) (redis.Conn, error) {
			if !allowB.Load() {
				return nil, errors.New("dial blocked")
			}
			return newMemPubSubConn(backend), nil
		}),
	)
	defer nodeA.StopPubSub()
	defer nodeB.StopPubSub()

	require.Eventually(t, func() bool {
		return nodeA.IsPubSubHealthy() && nodeB.IsPubSubHealthy()
	}, 2*time.Second, 10*time.Millisecond)

	// Populate tierB L1 -> second read is an L1 hit.
	val, ok = tierB.Get("setting_siteName")
	require.True(t, ok)
	assert.Equal(t, "initial", val)
	hitsBefore := tierB.Stats().Hits
	val, ok = tierB.Get("setting_siteName")
	require.True(t, ok)
	assert.Equal(t, "initial", val)
	assert.Equal(t, hitsBefore+1, tierB.Stats().Hits)

	// Write on nodeA -> broadcasts Pub/Sub invalidation -> nodeB L1 invalidates and reads fresh v2.
	require.NoError(t, nodeA.Set("setting_siteName", "updated-from-A", -1))
	require.Eventually(t, func() bool {
		got, exists := tierB.Get("setting_siteName")
		return exists && got == "updated-from-A"
	}, 2*time.Second, 10*time.Millisecond)

	// Delete prefix on nodeA -> nodeB invalidates group_* keys immediately.
	require.NoError(t, nodeA.Sets(map[string]any{"1": "alpha", "2": "beta"}, "group_"))
	got1, ok := tierB.Get("group_1")
	require.True(t, ok)
	assert.Equal(t, "alpha", got1)
	require.NoError(t, nodeA.Delete("group_"))
	require.Eventually(t, func() bool {
		_, exists := tierB.Get("group_1")
		return !exists
	}, 2*time.Second, 10*time.Millisecond)

	// Populate tierA L1, then simulate Pub/Sub disconnect on nodeA:
	// nodeA must flip unhealthy, purge L1, and serve subsequent L2 updates with zero stale reads.
	_, ok = tierA.Get("setting_siteName")
	require.True(t, ok)
	allowA.Store(false)
	mu.Lock()
	for _, c := range connsA {
		c.dropWithError()
	}
	mu.Unlock()

	require.Eventually(t, func() bool {
		return !nodeA.IsPubSubHealthy() && tierA.Stats().Len == 0
	}, 2*time.Second, 10*time.Millisecond)

	require.NoError(t, nodeB.Set("setting_siteName", "written-while-A-disconnected", -1))
	gotA, ok := tierA.Get("setting_siteName")
	require.True(t, ok)
	assert.Equal(t, "written-while-A-disconnected", gotA)

	// Allow nodeA to reconnect -> health recovers and L1 hits resume cleanly.
	allowA.Store(true)
	require.Eventually(t, nodeA.IsPubSubHealthy, 2*time.Second, 10*time.Millisecond)

	_, ok = tierA.Get("setting_siteName")
	require.True(t, ok)
	hitsA := tierA.Stats().Hits
	gotA, ok = tierA.Get("setting_siteName")
	require.True(t, ok)
	assert.Equal(t, "written-while-A-disconnected", gotA)
	assert.Equal(t, hitsA+1, tierA.Stats().Hits)

	nodeA.StopPubSub()
	assert.False(t, nodeA.IsPubSubHealthy())
}
