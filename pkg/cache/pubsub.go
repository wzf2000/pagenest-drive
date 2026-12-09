package cache

import (
	"context"
	"encoding/json"
	"errors"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/cloudreve/Cloudreve/v4/pkg/conf"
	"github.com/cloudreve/Cloudreve/v4/pkg/logging"
	"github.com/gomodule/redigo/redis"
	"github.com/google/uuid"
)

const (
	defaultPubSubChannel      = "cloudreve:cache:invalidate"
	defaultPubSubReconnectMin = 200 * time.Millisecond
	defaultPubSubReconnectMax = 5 * time.Second
	defaultPubSubPingInterval = 15 * time.Second
	defaultPubSubIOTimeout    = 2 * time.Second
)

// PubSubOption configures Redis Pub/Sub invalidation broadcasting and subscription.
type PubSubOption func(*pubSubConfig)

type pubSubConfig struct {
	channel      string
	dialer       func(ctx context.Context) (redis.Conn, error)
	publisher    func(channel string, payload []byte) error
	reconnectMin time.Duration
	reconnectMax time.Duration
	pingInterval time.Duration
	logger       logging.Logger
}

// WithPubSubChannel sets the Redis Pub/Sub channel name for cache invalidation.
func WithPubSubChannel(channel string) PubSubOption {
	return func(c *pubSubConfig) {
		if channel != "" {
			c.channel = channel
		}
	}
}

// WithPubSubDialer overrides how the Pub/Sub subscriber dials its dedicated Redis connection.
func WithPubSubDialer(dialer func(ctx context.Context) (redis.Conn, error)) PubSubOption {
	return func(c *pubSubConfig) {
		c.dialer = dialer
	}
}

// WithPubSubPublisher overrides how invalidation events are published to Redis Pub/Sub.
func WithPubSubPublisher(pub func(channel string, payload []byte) error) PubSubOption {
	return func(c *pubSubConfig) {
		c.publisher = pub
	}
}

// WithPubSubReconnectInterval sets the min/max backoff used when reconnecting Pub/Sub.
func WithPubSubReconnectInterval(min, max time.Duration) PubSubOption {
	return func(c *pubSubConfig) {
		if min > 0 {
			c.reconnectMin = min
		}
		if max >= min && max > 0 {
			c.reconnectMax = max
		}
	}
}

// WithPubSubPingInterval sets the keepalive/heartbeat interval for the Pub/Sub subscriber.
func WithPubSubPingInterval(d time.Duration) PubSubOption {
	return func(c *pubSubConfig) {
		if d > 0 {
			c.pingInterval = d
		}
	}
}

// WithPubSubLogger sets the logger used by Pub/Sub invalidation diagnostics.
func WithPubSubLogger(l logging.Logger) PubSubOption {
	return func(c *pubSubConfig) {
		c.logger = l
	}
}

type redisPubSubCoordinator struct {
	store        *RedisStore
	channel      string
	instanceID   string
	dialer       func(ctx context.Context) (redis.Conn, error)
	publisher    func(channel string, payload []byte) error
	reconnectMin time.Duration
	reconnectMax time.Duration
	pingInterval time.Duration
	logger       logging.Logger

	healthy atomic.Bool
	cancel  context.CancelFunc
	wg      sync.WaitGroup
}

// StartPubSub enables Redis Pub/Sub cache invalidation broadcasting and launches
// a background subscriber with automatic reconnect. Until the subscription is
// active, IsPubSubHealthy returns false so L1 caches automatically bypass to L2.
func (store *RedisStore) StartPubSub(ctx context.Context, opts ...PubSubOption) {
	if store == nil {
		return
	}
	if ctx == nil {
		ctx = context.Background()
	}

	cfg := pubSubConfig{
		channel:      defaultPubSubChannel,
		reconnectMin: defaultPubSubReconnectMin,
		reconnectMax: defaultPubSubReconnectMax,
		pingInterval: defaultPubSubPingInterval,
		logger:       store.logger,
	}
	for _, opt := range opts {
		if opt != nil {
			opt(&cfg)
		}
	}
	if cfg.dialer == nil {
		cfg.dialer = store.defaultPubSubDial
	}

	store.pubSubMu.Lock()
	if store.pubSub != nil {
		prev := store.pubSub
		store.pubSub = nil
		store.pubSubMu.Unlock()
		prev.stop()
		store.pubSubMu.Lock()
	}

	subCtx, cancel := context.WithCancel(ctx)
	coord := &redisPubSubCoordinator{
		store:        store,
		channel:      cfg.channel,
		instanceID:   uuid.NewString(),
		dialer:       cfg.dialer,
		publisher:    cfg.publisher,
		reconnectMin: cfg.reconnectMin,
		reconnectMax: cfg.reconnectMax,
		pingInterval: cfg.pingInterval,
		logger:       cfg.logger,
		cancel:       cancel,
	}
	store.pubSub = coord
	store.pubSubMu.Unlock()

	coord.wg.Add(1)
	go coord.run(subCtx)
}

// StopPubSub stops the Pub/Sub subscriber and degrades L1 coherence cleanly.
func (store *RedisStore) StopPubSub() {
	if store == nil {
		return
	}
	store.pubSubMu.Lock()
	coord := store.pubSub
	store.pubSub = nil
	store.pubSubMu.Unlock()
	if coord != nil {
		coord.stop()
	}
}

// IsPubSubHealthy reports whether the Pub/Sub invalidation stream is currently active.
func (store *RedisStore) IsPubSubHealthy() bool {
	if store == nil {
		return false
	}
	store.pubSubMu.Lock()
	coord := store.pubSub
	store.pubSubMu.Unlock()
	return coord != nil && coord.healthy.Load()
}

// IsCacheCoherent implements coherenceChecker for TwoTierStore auto-degradation.
func (store *RedisStore) IsCacheCoherent() bool {
	return store.IsPubSubHealthy()
}

func (store *RedisStore) defaultPubSubDial(ctx context.Context) (redis.Conn, error) {
	if store.config == nil || store.config.Server == "" {
		return nil, errors.New("redis server config is unavailable for pubsub")
	}
	return dialRedisWithConfig(ctx, store.config)
}

func dialRedisWithConfig(ctx context.Context, redisConfig *conf.Redis) (redis.Conn, error) {
	db, err := strconv.Atoi(redisConfig.DB)
	if err != nil {
		return nil, err
	}
	return redis.DialContext(
		ctx,
		redisConfig.Network,
		redisConfig.Server,
		redis.DialDatabase(db),
		redis.DialPassword(redisConfig.Password),
		redis.DialUsername(redisConfig.User),
		redis.DialUseTLS(redisConfig.UseTLS),
		redis.DialTLSSkipVerify(redisConfig.TLSSkipVerify),
		redis.DialConnectTimeout(defaultPubSubIOTimeout),
		redis.DialWriteTimeout(defaultPubSubIOTimeout),
	)
}

func (c *redisPubSubCoordinator) stop() {
	c.healthy.Store(false)
	c.store.hub.notify(InvalidationEvent{All: true})
	if c.cancel != nil {
		c.cancel()
	}
	c.wg.Wait()
}

func (c *redisPubSubCoordinator) run(ctx context.Context) {
	defer c.wg.Done()
	defer func() {
		c.healthy.Store(false)
		c.store.hub.notify(InvalidationEvent{All: true})
	}()

	backoff := c.reconnectMin
	for {
		if ctx.Err() != nil {
			return
		}

		connected := c.subscribeOnce(ctx)
		c.healthy.Store(false)
		c.store.hub.notify(InvalidationEvent{All: true})
		if ctx.Err() != nil {
			return
		}

		if connected {
			backoff = c.reconnectMin
		} else if backoff < c.reconnectMax {
			backoff *= 2
			if backoff > c.reconnectMax {
				backoff = c.reconnectMax
			}
		}

		timer := time.NewTimer(backoff)
		select {
		case <-ctx.Done():
			timer.Stop()
			return
		case <-timer.C:
		}
	}
}

func (c *redisPubSubCoordinator) subscribeOnce(ctx context.Context) bool {
	dialCtx, dialCancel := context.WithTimeout(ctx, defaultPubSubIOTimeout)
	conn, err := c.dialer(dialCtx)
	dialCancel()
	if err != nil {
		if c.logger != nil && ctx.Err() == nil {
			c.logger.Warning("Redis Pub/Sub invalidation connect failed (degrading L1 to L2): %s", err)
		}
		return false
	}

	stopClose := context.AfterFunc(ctx, func() {
		_ = conn.Close()
	})
	defer func() {
		stopClose()
		_ = conn.Close()
	}()

	psc := redis.PubSubConn{Conn: conn}
	if err := psc.Subscribe(c.channel); err != nil {
		if c.logger != nil && ctx.Err() == nil {
			c.logger.Warning("Redis Pub/Sub subscribe failed (degrading L1 to L2): %s", err)
		}
		return false
	}

	_, supportsTimeout := conn.(redis.ConnWithTimeout)
	subscribed := false
	pingStop := make(chan struct{})
	var pingWG sync.WaitGroup
	var pingStarted bool
	stopPinger := func() {
		if !pingStarted {
			return
		}
		close(pingStop)
		pingWG.Wait()
		pingStarted = false
	}
	defer stopPinger()

	receiveTimeout := c.pingInterval*2 + defaultPubSubIOTimeout
	if c.pingInterval > 0 && receiveTimeout < c.pingInterval*2 {
		receiveTimeout = c.pingInterval * 2
	}

	for {
		if ctx.Err() != nil {
			return subscribed
		}

		var msg any
		if supportsTimeout && c.pingInterval > 0 {
			msg = psc.ReceiveWithTimeout(receiveTimeout)
		} else {
			msg = psc.Receive()
		}

		switch v := msg.(type) {
		case redis.Subscription:
			if v.Count > 0 && !subscribed {
				subscribed = true
				// Purge any stale entries loaded before subscription completed before activating L1.
				c.store.hub.notify(InvalidationEvent{All: true})
				c.healthy.Store(true)
				if c.pingInterval > 0 && !pingStarted {
					pingStarted = true
					pingWG.Add(1)
					go func() {
						defer pingWG.Done()
						ticker := time.NewTicker(c.pingInterval)
						defer ticker.Stop()
						for {
							select {
							case <-pingStop:
								return
							case <-ctx.Done():
								return
							case <-ticker.C:
								if err := psc.Ping(""); err != nil {
									if c.logger != nil && ctx.Err() == nil {
										c.logger.Warning("Redis Pub/Sub heartbeat failed (degrading L1 to L2): %s", err)
									}
									_ = conn.Close()
									return
								}
							}
						}
					}()
				}
			} else if v.Count == 0 {
				return subscribed
			}
		case redis.Message:
			var ev InvalidationEvent
			if err := json.Unmarshal(v.Data, &ev); err != nil {
				c.store.hub.notify(InvalidationEvent{All: true})
				continue
			}
			if ev.Origin != "" && ev.Origin == c.instanceID {
				// Origin node already invalidated synchronously on write/delete.
				continue
			}
			// Remote writes (even Set/Sets) must behave as strict invalidations locally.
			ev.IsSet = false
			c.store.hub.notify(ev)
		case redis.Pong:
			// Heartbeat acknowledged; connection remains healthy.
		case error:
			if c.logger != nil && ctx.Err() == nil {
				c.logger.Warning("Redis Pub/Sub stream disconnected (degrading L1 to L2): %s", v)
			}
			return subscribed
		}
	}
}

func (store *RedisStore) notifyAndPublish(ev InvalidationEvent) {
	store.hub.notify(ev)

	store.pubSubMu.Lock()
	coord := store.pubSub
	store.pubSubMu.Unlock()
	if coord == nil {
		return
	}

	ev.Origin = coord.instanceID
	ev.IsSet = false
	payload, err := json.Marshal(ev)
	if err != nil {
		return
	}

	if coord.publisher != nil {
		if err := coord.publisher(coord.channel, payload); err != nil && coord.logger != nil {
			coord.logger.Warning("Redis Pub/Sub invalidation publish failed: %s", err)
		}
		return
	}

	if store.pool == nil {
		return
	}
	rc := store.pool.Get()
	defer rc.Close()
	if rc.Err() != nil {
		if coord.logger != nil {
			coord.logger.Warning("Redis Pub/Sub invalidation publish skipped: %s", rc.Err())
		}
		return
	}
	_, pubErr := redis.DoWithTimeout(rc, defaultPubSubIOTimeout, "PUBLISH", coord.channel, payload)
	if pubErr != nil && strings.Contains(pubErr.Error(), "ConnWithTimeout") {
		_, pubErr = rc.Do("PUBLISH", coord.channel, payload)
	}
	if pubErr != nil && coord.logger != nil {
		coord.logger.Warning("Redis Pub/Sub invalidation publish failed: %s", pubErr)
	}
}
