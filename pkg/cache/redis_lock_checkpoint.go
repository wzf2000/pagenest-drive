package cache

import (
	"bytes"
	"context"
	"errors"
	"net"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/cloudreve/Cloudreve/v4/pkg/conf"
	"github.com/gomodule/redigo/redis"
)

const redisLockCheckpointPrefix = "ext:redis-lock-checkpoint:v1:"

// The application envelope base64-encodes the existing <=16 MiB lock
// snapshot. This is an upper bound on that complete serialized envelope.
const redisLockCheckpointMaxBytes = 24 * 1024 * 1024
const redisLockCheckpointMaxInfoBytes = 64 * 1024
const redisLockCheckpointTimeout = 5 * time.Second

var (
	redisLockCheckpointID         = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{0,63}$`)
	redisLockCheckpointEpoch      = regexp.MustCompile(`^[a-f0-9]{40}$`)
	errLockCheckpointInput        = errors.New("redis lock checkpoint: invalid scope or byte length")
	errLockCheckpointTransport    = errors.New("redis lock checkpoint: connection or command failed")
	errLockCheckpointIdentity     = errors.New("redis lock checkpoint: invalid server epoch reply")
	errLockCheckpointEpochChanged = errors.New("redis lock checkpoint: server epoch changed")
	errLockCheckpointCorrupt      = errors.New("redis lock checkpoint: invalid stored value or reply")
)

// Read atomically checks the Redis string length before returning it as a bulk
// reply; a corrupt oversized key cannot induce a correspondingly huge client
// allocation.  RESP nil is distinct from a present empty/corrupt string.
const redisLockCheckpointReadLua = `
local kind = redis.call('TYPE', KEYS[1]).ok
if kind == 'none' then return false end
if kind ~= 'string' then return -1 end
local size = redis.call('STRLEN', KEYS[1])
if size < 1 or size > tonumber(ARGV[1]) then return -1 end
return redis.call('GET', KEYS[1])
`

// The only mutation is SET of this same key when exact binary strings match.
// Check length before fetching into Lua. No TTL, delete or recreation of an
// unexpectedly missing key occurs on this replacement path.
const redisLockCheckpointCASLua = `
local kind = redis.call('TYPE', KEYS[1]).ok
if kind == 'none' then return 0 end
if kind ~= 'string' then return -1 end
local size = redis.call('STRLEN', KEYS[1])
if size < 1 or size > tonumber(ARGV[3]) then return -1 end
if size ~= #ARGV[1] or redis.call('GET', KEYS[1]) ~= ARGV[1] then return 0 end
redis.call('SET', KEYS[1], ARGV[2])
return 1
`

// The legacy pool's Dial/TestOnBorrow can block or log raw errors. Strict
// checkpoint calls instead dial once with a copied configuration, no logger,
// and the same bounded context for both epoch and storage commands.
type redisLockCheckpointDial func(context.Context) (redis.Conn, error)

func newRedisLockCheckpointDial(cfg *conf.Redis) redisLockCheckpointDial {
	if cfg == nil {
		return nil
	}
	config := *cfg
	return func(ctx context.Context) (redis.Conn, error) {
		db, err := strconv.Atoi(config.DB)
		if err != nil || db < 0 {
			return nil, errLockCheckpointTransport
		}
		deadline, ok := ctx.Deadline()
		remaining := time.Until(deadline)
		if !ok || remaining <= 0 {
			return nil, context.DeadlineExceeded
		}
		var dialer net.Dialer
		return redis.DialContext(ctx, config.Network, config.Server,
			redis.DialContextFunc(func(dialCtx context.Context, network, address string) (net.Conn, error) {
				conn, err := dialer.DialContext(dialCtx, network, address)
				if err != nil {
					return nil, err
				}
				// Redigo's TLS handshake isn't itself passed a context. The
				// underlying socket enforces the original absolute deadline.
				if err := conn.SetDeadline(deadline); err != nil {
					_ = conn.Close()
					return nil, err
				}
				return conn, nil
			}),
			redis.DialReadTimeout(remaining), redis.DialWriteTimeout(remaining),
			redis.DialTLSHandshakeTimeout(remaining), redis.DialDatabase(db),
			redis.DialUsername(config.User), redis.DialPassword(config.Password),
			redis.DialUseTLS(config.UseTLS), redis.DialTLSSkipVerify(config.TLSSkipVerify),
		)
	}
}

func validRedisLockCheckpointKey(key string) bool {
	suffix, ok := strings.CutPrefix(key, redisLockCheckpointPrefix)
	return ok && len(suffix) <= 64 && redisLockCheckpointID.MatchString(suffix)
}

func validRedisLockCheckpointBlob(blob []byte) bool {
	return len(blob) > 0 && len(blob) <= redisLockCheckpointMaxBytes
}

func safeRedisLockCheckpointError(ctx context.Context) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	return errLockCheckpointTransport
}

func (store *RedisStore) openLockCheckpointConn(ctx context.Context) (redis.Conn, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if store == nil || store.lockCheckpointDial == nil {
		return nil, errLockCheckpointTransport
	}
	conn, err := store.lockCheckpointDial(ctx)
	if err != nil || conn == nil || conn.Err() != nil {
		if conn != nil {
			_ = conn.Close()
		}
		return nil, safeRedisLockCheckpointError(ctx)
	}
	return conn, nil
}

func readRedisLockCheckpointEpoch(ctx context.Context, conn redis.Conn) (string, error) {
	reply, err := redis.DoContext(conn, ctx, "INFO", "server")
	if err != nil {
		return "", safeRedisLockCheckpointError(ctx)
	}
	info, ok := reply.([]byte)
	if !ok || len(info) > redisLockCheckpointMaxInfoBytes || !bytes.HasPrefix(info, []byte("# Server\r\n")) || !bytes.HasSuffix(info, []byte("\r\n")) {
		return "", errLockCheckpointIdentity
	}
	var epoch string
	for _, line := range bytes.Split(info, []byte("\r\n")) {
		if bytes.ContainsAny(line, "\r\n") {
			return "", errLockCheckpointIdentity
		}
		if raw, ok := bytes.CutPrefix(line, []byte("run_id:")); ok {
			if epoch != "" || len(raw) != 40 || !redisLockCheckpointEpoch.Match(raw) {
				return "", errLockCheckpointIdentity
			}
			epoch = string(raw)
		}
	}
	if epoch == "" {
		return "", errLockCheckpointIdentity
	}
	return epoch, nil
}

// ReadLockCheckpoint returns one server epoch and the exact stored bytes.
// A missing key is (epoch, nil, false, nil), not an error or an empty value.
func (store *RedisStore) ReadLockCheckpoint(ctx context.Context, key string) (epoch string, value []byte, exists bool, err error) {
	if ctx == nil || !validRedisLockCheckpointKey(key) {
		return "", nil, false, errLockCheckpointInput
	}
	ctx, cancel := context.WithTimeout(ctx, redisLockCheckpointTimeout)
	defer cancel()
	conn, err := store.openLockCheckpointConn(ctx)
	if err != nil {
		return "", nil, false, err
	}
	defer conn.Close()
	epoch, err = readRedisLockCheckpointEpoch(ctx, conn)
	if err != nil {
		return "", nil, false, err
	}
	if err := ctx.Err(); err != nil {
		return "", nil, false, err
	}
	reply, err := redis.DoContext(conn, ctx, "EVAL", redisLockCheckpointReadLua, 1, key, redisLockCheckpointMaxBytes)
	if err != nil {
		return "", nil, false, safeRedisLockCheckpointError(ctx)
	}
	if reply == nil {
		return epoch, nil, false, nil
	}
	value, ok := reply.([]byte)
	if !ok || !validRedisLockCheckpointBlob(value) {
		return "", nil, false, errLockCheckpointCorrupt
	}
	return epoch, value, true, nil
}

// CompareAndSwapLockCheckpoint writes a nonempty checkpoint with no TTL and
// never deletes a key. Only a nil previous value means absence (SET NX).
// A wrong epoch is an error; ordinary same-epoch contention is (false, nil).
// A transport error is potentially ambiguous and must not be retried blindly.
func (store *RedisStore) CompareAndSwapLockCheckpoint(ctx context.Context, key, epoch string, previous, next []byte) (bool, error) {
	if ctx == nil || !validRedisLockCheckpointKey(key) || len(epoch) != 40 || !redisLockCheckpointEpoch.MatchString(epoch) ||
		!validRedisLockCheckpointBlob(next) || (previous != nil && !validRedisLockCheckpointBlob(previous)) {
		return false, errLockCheckpointInput
	}
	ctx, cancel := context.WithTimeout(ctx, redisLockCheckpointTimeout)
	defer cancel()
	conn, err := store.openLockCheckpointConn(ctx)
	if err != nil {
		return false, err
	}
	defer conn.Close()
	currentEpoch, err := readRedisLockCheckpointEpoch(ctx, conn)
	if err != nil {
		return false, err
	}
	if currentEpoch != epoch {
		return false, errLockCheckpointEpochChanged
	}
	if err := ctx.Err(); err != nil {
		return false, err
	}
	if previous == nil {
		reply, err := redis.DoContext(conn, ctx, "SET", key, next, "NX")
		if err != nil {
			return false, safeRedisLockCheckpointError(ctx)
		}
		switch reply {
		case nil:
			return false, nil
		case "OK":
			return true, nil
		default:
			return false, errLockCheckpointCorrupt
		}
	}
	reply, err := redis.DoContext(conn, ctx, "EVAL", redisLockCheckpointCASLua, 1, key, previous, next, redisLockCheckpointMaxBytes)
	if err != nil {
		return false, safeRedisLockCheckpointError(ctx)
	}
	switch reply {
	case int64(0):
		return false, nil
	case int64(1):
		return true, nil
	default:
		return false, errLockCheckpointCorrupt
	}
}
