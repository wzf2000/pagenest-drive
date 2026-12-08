package cache

import (
	"errors"
	"strings"

	"github.com/gomodule/redigo/redis"
)

var errConsumeOnce = errors.New("cache entry could not be consumed atomically")

// ConsumeOnce atomically returns and removes one complete cache entry. A store
// which cannot prove atomic consumption must fail, not emulate it using Get
// and Delete. A failed or uncertain command never returns a usable value.
func ConsumeOnce(store Driver, key string) (any, bool, error) {
	oneTime, ok := store.(interface {
		consumeOnce(string) (any, bool, error)
	})
	if !ok || key == "" {
		return nil, false, errConsumeOnce
	}
	return oneTime.consumeOnce(key)
}

func (store *MemoStore) consumeOnce(key string) (any, bool, error) {
	if store == nil || store.Store == nil {
		return nil, false, errConsumeOnce
	}
	value, found := getValue(store.Store.LoadAndDelete(key))
	if found {
		store.hub.notify(InvalidationEvent{Keys: []string{key}})
	}
	return value, found, nil
}

var consumeOnceLegacy = redis.NewScript(1, `
local value = redis.call("GET", KEYS[1])
if value then redis.call("DEL", KEYS[1]) end
return value
`)

func (store *RedisStore) consumeOnce(key string) (any, bool, error) {
	if store == nil || store.pool == nil {
		return nil, false, errConsumeOnce
	}
	conn := store.pool.Get()
	defer conn.Close()
	if conn.Err() != nil {
		return nil, false, errConsumeOnce
	}

	reply, err := conn.Do("GETDEL", key)
	// Before Redis 6.2 the atomic single-key Lua script is the only fallback.
	// A denied or uncertain operation must not be retried as another command.
	if serverErr, ok := err.(redis.Error); ok && strings.HasPrefix(strings.ToLower(string(serverErr)), "err unknown command 'getdel',") {
		reply, err = consumeOnceLegacy.Do(conn, key)
	}
	raw, err := redis.Bytes(reply, err)
	if errors.Is(err, redis.ErrNil) {
		return nil, false, nil
	}
	if err != nil {
		return nil, false, errConsumeOnce
	}
	value, err := deserializer(raw)
	if err != nil || value == nil {
		return nil, false, errConsumeOnce
	}
	store.notifyAndPublish(InvalidationEvent{Keys: []string{key}})
	return value, true, nil
}
