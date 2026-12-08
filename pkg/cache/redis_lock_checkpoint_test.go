package cache

import (
	"bytes"
	"context"
	"errors"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/cloudreve/Cloudreve/v4/pkg/conf"
	"github.com/gomodule/redigo/redis"
)

const checkpointTestKey = redisLockCheckpointPrefix + "private_env-1"
const checkpointTestEpoch = "0123456789abcdef0123456789abcdef01234567"
const syntheticRedisPrivateError = "fake private credential and raw fixture message"

func checkpointInfo(epoch string) []byte {
	return []byte("# Server\r\nredis_version:7.4.7\r\nrun_id:" + epoch + "\r\n")
}

type checkpointRedisReply struct {
	cmd   string
	args  []interface{}
	value interface{}
	err   error
}

type checkpointMockConn struct {
	t       *testing.T
	ctx     context.Context
	replies []checkpointRedisReply
	seen    int
	closed  int
}

var _ redis.ConnWithContext = (*checkpointMockConn)(nil)

func (c *checkpointMockConn) Close() error {
	c.closed++
	return nil
}
func (c *checkpointMockConn) Err() error { return nil }
func (c *checkpointMockConn) Do(string, ...interface{}) (interface{}, error) {
	c.t.Fatal("checkpoint operation must use a context-aware command")
	return nil, errLockCheckpointTransport
}
func (c *checkpointMockConn) Send(string, ...interface{}) error {
	c.t.Fatal("checkpoint must not queue arbitrary commands")
	return errLockCheckpointTransport
}
func (c *checkpointMockConn) Flush() error {
	c.t.Fatal("checkpoint must not flush arbitrary commands")
	return errLockCheckpointTransport
}
func (c *checkpointMockConn) Receive() (interface{}, error) {
	c.t.Fatal("checkpoint must not receive arbitrary replies")
	return nil, errLockCheckpointTransport
}
func (c *checkpointMockConn) ReceiveContext(context.Context) (interface{}, error) {
	c.t.Fatal("checkpoint must not receive arbitrary replies")
	return nil, errLockCheckpointTransport
}
func (c *checkpointMockConn) DoContext(ctx context.Context, cmd string, args ...interface{}) (interface{}, error) {
	c.t.Helper()
	if ctx != c.ctx || c.closed != 0 || c.seen >= len(c.replies) {
		c.t.Fatalf("unexpected connection, deadline context, or extra %s command", cmd)
	}
	reply := c.replies[c.seen]
	c.seen++
	if cmd != reply.cmd || !reflect.DeepEqual(args, reply.args) {
		c.t.Fatalf("unexpected command/argument shape: command=%s want=%s", cmd, reply.cmd)
	}
	return reply.value, reply.err
}

func checkpointWithReplies(t *testing.T, replies ...checkpointRedisReply) *RedisStore {
	t.Helper()
	conn := &checkpointMockConn{t: t, replies: replies}
	dials := 0
	t.Cleanup(func() {
		if dials != 1 || conn.seen != len(replies) || conn.closed != 1 {
			t.Errorf("want one scoped connection from INFO through response, dials=%d commands=%d/%d closes=%d", dials, conn.seen, len(replies), conn.closed)
		}
	})
	return &RedisStore{lockCheckpointDial: func(ctx context.Context) (redis.Conn, error) {
		dials++
		deadline, ok := ctx.Deadline()
		if !ok || time.Until(deadline) > redisLockCheckpointTimeout {
			t.Fatal("missing bounded checkpoint deadline")
		}
		conn.ctx = ctx
		return conn, nil
	}}
}

func checkpointEpochReply(value interface{}) checkpointRedisReply {
	return checkpointRedisReply{cmd: "INFO", args: []interface{}{"server"}, value: value}
}

func checkpointReadReply(value interface{}, err error) checkpointRedisReply {
	return checkpointRedisReply{
		cmd: "EVAL", args: []interface{}{redisLockCheckpointReadLua, 1, checkpointTestKey, redisLockCheckpointMaxBytes}, value: value, err: err,
	}
}

func TestRedisLockCheckpointReadDistinguishesMissingExactBytesAndDamage(t *testing.T) {
	payload := []byte{0x00, 0x61, 0xff, '\r', '\n'}
	for _, tc := range []struct {
		name     string
		value    interface{}
		redisErr error
		want     []byte
		exists   bool
		wantErr  error
	}{
		{name: "absent-RESP-nil"},
		{name: "binary-value", value: payload, want: payload, exists: true},
		{name: "empty-corrupt", value: []byte{}, wantErr: errLockCheckpointCorrupt},
		{name: "Lua-corruption-sentinel", value: int64(-1), wantErr: errLockCheckpointCorrupt},
		{name: "wrong-reply-type", value: "simple-string-not-a-bulk", wantErr: errLockCheckpointCorrupt},
		{name: "oversized", value: make([]byte, redisLockCheckpointMaxBytes+1), wantErr: errLockCheckpointCorrupt},
		{name: "sanitized-command-error", redisErr: redis.Error(syntheticRedisPrivateError), wantErr: errLockCheckpointTransport},
	} {
		t.Run(tc.name, func(t *testing.T) {
			store := checkpointWithReplies(t, checkpointEpochReply(checkpointInfo(checkpointTestEpoch)), checkpointReadReply(tc.value, tc.redisErr))
			epoch, value, exists, err := store.ReadLockCheckpoint(context.Background(), checkpointTestKey)
			if !errors.Is(err, tc.wantErr) || exists != tc.exists || !bytes.Equal(value, tc.want) {
				t.Fatalf("unexpected read result: exists=%t bytes=%d error=%v", exists, len(value), err)
			}
			if err != nil {
				if epoch != "" || strings.Contains(err.Error(), syntheticRedisPrivateError) {
					t.Fatal("failure must not expose Redis data")
				}
			} else if epoch != checkpointTestEpoch {
				t.Fatal("expected the exact current run_id")
			}
		})
	}
}

func TestRedisLockCheckpointRejectsInvalidEpochReplyBeforeTouchingValue(t *testing.T) {
	for _, info := range []interface{}{
		"# Server\r\nrun_id:" + checkpointTestEpoch + "\r\n", // Simple string rather than bulk.
		checkpointInfo(strings.ToUpper(checkpointTestEpoch)),
		checkpointInfo(checkpointTestEpoch[:39]),
		checkpointInfo(checkpointTestEpoch + "0"),
		[]byte("# Server\r\nrun_id:" + checkpointTestEpoch + "\r\nrun_id:" + checkpointTestEpoch + "\r\n"),
		[]byte("# Server\r\nredis_version:7.4.7\r\n"),
		[]byte("# Server\nrun_id:" + checkpointTestEpoch + "\n"),
	} {
		store := checkpointWithReplies(t, checkpointEpochReply(info))
		if _, _, exists, err := store.ReadLockCheckpoint(context.Background(), checkpointTestKey); exists || !errors.Is(err, errLockCheckpointIdentity) {
			t.Fatalf("invalid epoch was not rejected: %v", err)
		}
	}
}

func TestRedisLockCheckpointCASStrictEpochAndCommands(t *testing.T) {
	prev, next := []byte{0xff, 0x00}, []byte{0x00, 0xff}
	ctx := context.Background()
	t.Run("wrong-server-before-CAS", func(t *testing.T) {
		store := checkpointWithReplies(t, checkpointEpochReply(checkpointInfo(strings.Repeat("c", 40))))
		if wrote, err := store.CompareAndSwapLockCheckpoint(ctx, checkpointTestKey, checkpointTestEpoch, nil, next); wrote || !errors.Is(err, errLockCheckpointEpochChanged) {
			t.Fatalf("stale epoch must reject before any writes: %v", err)
		}
	})
	for _, tc := range []struct {
		name     string
		previous []byte
		reply    checkpointRedisReply
		want     bool
		wantErr  error
	}{
		{name: "absent-NX-written", reply: checkpointRedisReply{cmd: "SET", args: []interface{}{checkpointTestKey, next, "NX"}, value: "OK"}, want: true},
		{name: "absent-NX-conflict", reply: checkpointRedisReply{cmd: "SET", args: []interface{}{checkpointTestKey, next, "NX"}}},
		{name: "absent-NX-bad-reply", reply: checkpointRedisReply{cmd: "SET", args: []interface{}{checkpointTestKey, next, "NX"}, value: []byte("OK")}, wantErr: errLockCheckpointCorrupt},
		{name: "binary-replacement", previous: prev, reply: checkpointRedisReply{cmd: "EVAL", args: []interface{}{redisLockCheckpointCASLua, 1, checkpointTestKey, prev, next, redisLockCheckpointMaxBytes}, value: int64(1)}, want: true},
		{name: "replacement-contended", previous: prev, reply: checkpointRedisReply{cmd: "EVAL", args: []interface{}{redisLockCheckpointCASLua, 1, checkpointTestKey, prev, next, redisLockCheckpointMaxBytes}, value: int64(0)}},
		{name: "replacement-corrupt", previous: prev, reply: checkpointRedisReply{cmd: "EVAL", args: []interface{}{redisLockCheckpointCASLua, 1, checkpointTestKey, prev, next, redisLockCheckpointMaxBytes}, value: int64(-1)}, wantErr: errLockCheckpointCorrupt},
		{name: "replacement-not-retried-on-error", previous: prev, reply: checkpointRedisReply{cmd: "EVAL", args: []interface{}{redisLockCheckpointCASLua, 1, checkpointTestKey, prev, next, redisLockCheckpointMaxBytes}, err: redis.Error(syntheticRedisPrivateError)}, wantErr: errLockCheckpointTransport},
	} {
		t.Run(tc.name, func(t *testing.T) {
			store := checkpointWithReplies(t, checkpointEpochReply(checkpointInfo(checkpointTestEpoch)), tc.reply)
			wrote, err := store.CompareAndSwapLockCheckpoint(ctx, checkpointTestKey, checkpointTestEpoch, tc.previous, next)
			if wrote != tc.want || !errors.Is(err, tc.wantErr) || (err != nil && strings.Contains(err.Error(), syntheticRedisPrivateError)) {
				t.Fatalf("unexpected sanitized CAS result: wrote=%t error=%v", wrote, err)
			}
		})
	}
}

func TestRedisLockCheckpointInputAndCancellationBeforeDial(t *testing.T) {
	store := &RedisStore{lockCheckpointDial: func(context.Context) (redis.Conn, error) {
		t.Fatal("invalid or canceled request must not dial")
		return nil, errLockCheckpointTransport
	}}
	ctx := context.Background()
	for _, key := range []string{"ordinary-key", redisLockCheckpointPrefix, redisLockCheckpointPrefix + "_a", redisLockCheckpointPrefix + "a/b", redisLockCheckpointPrefix + "a:b", redisLockCheckpointPrefix + "A", redisLockCheckpointPrefix + "a\n", redisLockCheckpointPrefix + strings.Repeat("a", 65)} {
		if _, _, _, err := store.ReadLockCheckpoint(ctx, key); !errors.Is(err, errLockCheckpointInput) {
			t.Fatalf("invalid key was not rejected: %v", err)
		}
	}
	if !validRedisLockCheckpointKey(redisLockCheckpointPrefix+strings.Repeat("a", 64)) || !validRedisLockCheckpointBlob(make([]byte, redisLockCheckpointMaxBytes)) {
		t.Fatal("exact accepted limit rejected")
	}
	for _, pair := range [][2][]byte{{nil, nil}, {[]byte{}, []byte("next")}, {nil, make([]byte, redisLockCheckpointMaxBytes+1)}} {
		if _, err := store.CompareAndSwapLockCheckpoint(ctx, checkpointTestKey, checkpointTestEpoch, pair[0], pair[1]); !errors.Is(err, errLockCheckpointInput) {
			t.Fatalf("invalid bytes were not rejected: %v", err)
		}
	}
	canceled, cancel := context.WithCancel(ctx)
	cancel()
	if _, _, _, err := store.ReadLockCheckpoint(canceled, checkpointTestKey); !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled before dialing: %v", err)
	}
}

func TestRedisLockCheckpointDialErrorSanitizedAndConfigCopied(t *testing.T) {
	store := &RedisStore{lockCheckpointDial: func(context.Context) (redis.Conn, error) {
		return nil, errors.New(syntheticRedisPrivateError)
	}}
	if _, _, _, err := store.ReadLockCheckpoint(context.Background(), checkpointTestKey); !errors.Is(err, errLockCheckpointTransport) || strings.Contains(err.Error(), syntheticRedisPrivateError) {
		t.Fatalf("dial leaked raw details: %v", err)
	}
	cfg := &conf.Redis{DB: syntheticRedisPrivateError}
	dial := newRedisLockCheckpointDial(cfg)
	// The retained invalid DB causes a local rejection; there is no live dial.
	cfg.DB = "0"
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	if conn, err := dial(ctx); conn != nil || !errors.Is(err, errLockCheckpointTransport) {
		t.Fatalf("checkpoint dial did not retain the exact configuration: %v", err)
	}
}
