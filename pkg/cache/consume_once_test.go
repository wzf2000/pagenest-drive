package cache

import (
	"errors"
	"reflect"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/gomodule/redigo/redis"
)

type consumeOnceRedisReply struct {
	command string
	args    []any
	result  any
	err     error
}

// This fake sits below the real redigo pool and script helper. Expect an
// exact command sequence so an extra retry cannot hide behind an error result.
type consumeOnceRedisConn struct {
	t       *testing.T
	replies []consumeOnceRedisReply
	drains  int
}

var _ redis.Conn = (*consumeOnceRedisConn)(nil)

func (c *consumeOnceRedisConn) Close() error { return nil }
func (c *consumeOnceRedisConn) Err() error   { return nil }

func (c *consumeOnceRedisConn) Do(command string, args ...any) (any, error) {
	c.t.Helper()
	if command == "" && len(args) == 0 {
		// redigo activeConn.Close drains pending replies via Do("") without
		// sending a command. Count it separately from the Redis operations.
		c.drains++
		return nil, nil
	}
	if len(c.replies) == 0 || c.drains != 0 {
		c.t.Fatalf("unexpected extra Redis command %q", command)
		return nil, errConsumeOnce
	}
	next := c.replies[0]
	c.replies = c.replies[1:]
	if command != next.command || !reflect.DeepEqual(args, next.args) {
		c.t.Fatalf("unexpected Redis command or arguments: %q %#v (want %q %#v)", command, args, next.command, next.args)
	}
	return next.result, next.err
}

func (c *consumeOnceRedisConn) Send(string, ...any) error {
	c.t.Fatal("consume must not queue another Redis command")
	return errConsumeOnce
}

func (c *consumeOnceRedisConn) Flush() error {
	c.t.Fatal("consume must not flush unsupported Redis commands")
	return errConsumeOnce
}

func (c *consumeOnceRedisConn) Receive() (any, error) {
	c.t.Fatal("consume must not fetch separate Redis replies")
	return nil, errConsumeOnce
}

func consumeOnceRedisFixture(t *testing.T, replies ...consumeOnceRedisReply) *RedisStore {
	t.Helper()
	conn := &consumeOnceRedisConn{t: t, replies: replies}
	dials := 0
	pool := &redis.Pool{Dial: func() (redis.Conn, error) {
		dials++
		return conn, nil
	}}
	t.Cleanup(func() {
		if err := pool.Close(); err != nil {
			t.Error(err)
		}
		if dials != 1 || conn.drains != 1 || len(conn.replies) != 0 {
			t.Errorf("expected one Redis pool checkout and completed command sequence, dials=%d drains=%d pending=%d",
				dials, conn.drains, len(conn.replies))
		}
	})
	return &RedisStore{pool: pool}
}

func TestConsumeOnceMemo(t *testing.T) {
	store := NewMemoStore("", nil)
	if err := store.Set("one", "data", 60); err != nil {
		t.Fatal(err)
	}
	if err := store.Set("unrelated", "kept", 60); err != nil {
		t.Fatal(err)
	}
	var claimed atomic.Int32
	var done sync.WaitGroup
	for n := 0; n < 32; n++ {
		done.Add(1)
		go func() {
			defer done.Done()
			value, found, err := ConsumeOnce(store, "one")
			if err != nil || (found && value != "data") || (!found && value != nil) {
				t.Error("invalid atomic consume result")
			}
			if found {
				claimed.Add(1)
			}
		}()
	}
	done.Wait()
	if claimed.Load() != 1 {
		t.Fatal("a cache value must be claimed exactly once")
	}
	if value, found := store.Get("unrelated"); !found || value != "kept" {
		t.Fatal("atomic consumption touched an unrelated entry")
	}

	store.Store.Store("expired", itemWithTTL{Expires: time.Now().Unix() - 60, Value: "expired"})
	if value, ok, err := ConsumeOnce(store, "expired"); value != nil || ok || err != nil {
		t.Fatal("expired values must not be reused")
	}
}

func TestConsumeOnceRedis(t *testing.T) {
	serialized, err := serializer("fixture")
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name    string
		result  any
		err     error
		ok      bool
		wantErr bool
	}{
		{name: "claim", result: serialized, ok: true},
		{name: "absent"},
		{name: "corrupt", result: []byte{1, 2}, wantErr: true},
		{name: "uncertain transport", err: errors.New("unexpected socket failure"), wantErr: true},
		{name: "denied", err: redis.Error("NOPERM operation denied"), wantErr: true},
		{name: "different unknown command", err: redis.Error("ERR unknown command 'OTHER', with args beginning with:"), wantErr: true},
		{name: "untrusted unknown-command text", err: errors.New("ERR unknown command 'GETDEL', with args beginning with:"), wantErr: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			store := consumeOnceRedisFixture(t, consumeOnceRedisReply{command: "GETDEL", args: []any{"one"}, result: tc.result, err: tc.err})
			value, found, err := ConsumeOnce(store, "one")
			if found != tc.ok || (err != nil) != tc.wantErr || (tc.ok && value != "fixture") || (!tc.ok && value != nil) {
				t.Fatal("unexpected atomic consume result")
			}
		})
	}
	if value, found, err := ConsumeOnce(nil, "one"); value != nil || found || err == nil {
		t.Fatal("unsupported cache must fail closed")
	}
}

func TestConsumeOnceRedisLegacyUsesOneAtomicScript(t *testing.T) {
	serialized, err := serializer("fixture")
	if err != nil {
		t.Fatal(err)
	}
	store := consumeOnceRedisFixture(t,
		consumeOnceRedisReply{command: "GETDEL", args: []any{"one"}, err: redis.Error("ERR unknown command 'GETDEL', with args beginning with:")},
		consumeOnceRedisReply{command: "EVALSHA", args: []any{consumeOnceLegacy.Hash(), 1, "one"}, result: serialized},
	)
	value, found, err := ConsumeOnce(store, "one")
	if err != nil || !found || value != "fixture" {
		t.Fatal("legacy Redis must consume in one atomic script")
	}
}
