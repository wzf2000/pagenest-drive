package cache

import (
	"errors"
	"fmt"
	"reflect"
	"testing"
	"time"

	"github.com/gomodule/redigo/redis"
	"github.com/stretchr/testify/assert"
	"github.com/wzf2000/pagenest-drive/pkg/conf"
	"github.com/wzf2000/pagenest-drive/pkg/logging"
)

type mockAnyArg struct{}

type mockRedisExpectation struct {
	command string
	args    []any
	reply   any
	err     error
	calls   int
}

func (e *mockRedisExpectation) Expect(reply any) *mockRedisExpectation {
	e.reply = reply
	e.err = nil
	return e
}

func (e *mockRedisExpectation) ExpectSlice(items ...any) *mockRedisExpectation {
	e.reply = items
	e.err = nil
	return e
}

func (e *mockRedisExpectation) ExpectError(err error) *mockRedisExpectation {
	e.err = err
	return e
}

type mockRedisConn struct {
	expectations []*mockRedisExpectation
}

func newMockRedisConn() *mockRedisConn {
	return &mockRedisConn{}
}

func (m *mockRedisConn) Clear() {
	m.expectations = nil
}

func (m *mockRedisConn) Command(command string, args ...any) *mockRedisExpectation {
	exp := &mockRedisExpectation{command: command, args: args}
	m.expectations = append(m.expectations, exp)
	return exp
}

func (m *mockRedisConn) Stats(exp *mockRedisExpectation) int {
	if exp == nil {
		return 0
	}
	return exp.calls
}

func (m *mockRedisConn) Close() error { return nil }
func (m *mockRedisConn) Err() error   { return nil }
func (m *mockRedisConn) Flush() error { return nil }
func (m *mockRedisConn) Receive() (any, error) {
	return nil, errors.New("unexpected Receive")
}
func (m *mockRedisConn) Send(commandName string, args ...any) error {
	_, err := m.Do(commandName, args...)
	return err
}

func (m *mockRedisConn) Do(commandName string, args ...any) (any, error) {
	for _, exp := range m.expectations {
		if exp.command != commandName || len(exp.args) != len(args) {
			continue
		}
		matched := true
		for i := range exp.args {
			if _, ok := exp.args[i].(mockAnyArg); ok {
				continue
			}
			if !reflect.DeepEqual(exp.args[i], args[i]) {
				matched = false
				break
			}
		}
		if matched {
			exp.calls++
			return exp.reply, exp.err
		}
	}
	return nil, fmt.Errorf("unexpected redis command %s %v", commandName, args)
}

func TestNewRedisStore(t *testing.T) {
	asserts := assert.New(t)

	logger := logging.NewConsoleLogger(logging.LevelError)
	store := NewRedisStore(logger, 10, &conf.Redis{
		Network: "tcp",
		Server:  "",
		DB:      "invalid",
	})
	asserts.NotNil(store)

	conn, err := store.pool.Dial()
	asserts.Nil(conn)
	asserts.Error(err)

	testConn := newMockRedisConn()
	cmd := testConn.Command("PING").Expect("PONG")
	err = store.pool.TestOnBorrow(testConn, time.Now())
	asserts.Equal(1, testConn.Stats(cmd))
	asserts.NoError(err)
}

func TestRedisStore_Set(t *testing.T) {
	asserts := assert.New(t)
	conn := newMockRedisConn()
	pool := &redis.Pool{
		Dial:    func() (redis.Conn, error) { return conn, nil },
		MaxIdle: 10,
	}
	store := &RedisStore{pool: pool}

	// Normal write without TTL
	{
		cmd := conn.Command("SET", "test", mockAnyArg{}).Expect("OK")
		err := store.Set("test", "test val", -1)
		asserts.NoError(err)
		asserts.Equal(1, conn.Stats(cmd))
	}

	// Write with TTL
	{
		conn.Clear()
		cmd := conn.Command("SETEX", "test", 10, mockAnyArg{}).Expect("OK")
		err := store.Set("test", "test val", 10)
		asserts.NoError(err)
		asserts.Equal(1, conn.Stats(cmd))
	}

	// Serialization failure
	{
		value := struct {
			Key string
		}{
			Key: "123",
		}
		err := store.Set("test", value, -1)
		asserts.Error(err)
	}

	// Command failure
	{
		conn.Clear()
		cmd := conn.Command("SET", "test", mockAnyArg{}).ExpectError(errors.New("error"))
		err := store.Set("test", "test val", -1)
		asserts.Error(err)
		asserts.Equal(1, conn.Stats(cmd))
	}

	// Dial failure
	{
		store.pool = &redis.Pool{
			Dial:    func() (redis.Conn, error) { return nil, errors.New("error") },
			MaxIdle: 10,
		}
		err := store.Set("test", "123", -1)
		asserts.Error(err)
	}
}

func TestRedisStore_Get(t *testing.T) {
	asserts := assert.New(t)
	conn := newMockRedisConn()
	pool := &redis.Pool{
		Dial:    func() (redis.Conn, error) { return conn, nil },
		MaxIdle: 10,
	}
	store := &RedisStore{pool: pool}

	// Cache hit
	{
		expectVal, _ := serializer("test val")
		cmd := conn.Command("GET", "test").Expect(expectVal)
		val, ok := store.Get("test")
		asserts.Equal(1, conn.Stats(cmd))
		asserts.True(ok)
		asserts.Equal("test val", val.(string))
	}

	// Cache miss
	{
		conn.Clear()
		cmd := conn.Command("GET", "test").Expect(nil)
		val, ok := store.Get("test")
		asserts.Equal(1, conn.Stats(cmd))
		asserts.False(ok)
		asserts.Nil(val)
	}

	// Decode failure
	{
		conn.Clear()
		cmd := conn.Command("GET", "test").Expect([]byte{0x20})
		val, ok := store.Get("test")
		asserts.Equal(1, conn.Stats(cmd))
		asserts.False(ok)
		asserts.Nil(val)
	}

	// Dial failure
	{
		store.pool = &redis.Pool{
			Dial:    func() (redis.Conn, error) { return nil, errors.New("error") },
			MaxIdle: 10,
		}
		val, ok := store.Get("test")
		asserts.False(ok)
		asserts.Nil(val)
	}
}

func TestRedisStore_Gets(t *testing.T) {
	asserts := assert.New(t)
	conn := newMockRedisConn()
	pool := &redis.Pool{
		Dial:    func() (redis.Conn, error) { return conn, nil },
		MaxIdle: 10,
	}
	store := &RedisStore{pool: pool}

	// All hit
	{
		conn.Clear()
		value1, _ := serializer("1")
		value2, _ := serializer("2")
		cmd := conn.Command("MGET", "test_1", "test_2").ExpectSlice(value1, value2)
		res, missed := store.Gets([]string{"1", "2"}, "test_")
		asserts.Equal(1, conn.Stats(cmd))
		asserts.Len(missed, 0)
		asserts.Len(res, 2)
		asserts.Equal("1", res["1"].(string))
		asserts.Equal("2", res["2"].(string))
	}

	// Partial hit
	{
		conn.Clear()
		value2, _ := serializer("2")
		cmd := conn.Command("MGET", "test_1", "test_2").ExpectSlice(nil, value2)
		res, missed := store.Gets([]string{"1", "2"}, "test_")
		asserts.Equal(1, conn.Stats(cmd))
		asserts.Len(missed, 1)
		asserts.Len(res, 1)
		asserts.Equal("1", missed[0])
		asserts.Equal("2", res["2"].(string))
	}

	// Command failure
	{
		conn.Clear()
		cmd := conn.Command("MGET", "test_1", "test_2").ExpectError(errors.New("error"))
		res, missed := store.Gets([]string{"1", "2"}, "test_")
		asserts.Equal(1, conn.Stats(cmd))
		asserts.Len(missed, 2)
		asserts.Len(res, 0)
	}

	// Dial failure
	{
		conn.Clear()
		store.pool = &redis.Pool{
			Dial:    func() (redis.Conn, error) { return nil, errors.New("error") },
			MaxIdle: 10,
		}
		res, missed := store.Gets([]string{"1", "2"}, "test_")
		asserts.Len(missed, 2)
		asserts.Len(res, 0)
	}
}

func TestRedisStore_Sets(t *testing.T) {
	asserts := assert.New(t)
	conn := newMockRedisConn()
	pool := &redis.Pool{
		Dial:    func() (redis.Conn, error) { return conn, nil },
		MaxIdle: 10,
	}
	store := &RedisStore{pool: pool}

	// Normal batch set
	{
		cmd := conn.Command("MSET", mockAnyArg{}, mockAnyArg{}, mockAnyArg{}, mockAnyArg{}).Expect("OK")
		err := store.Sets(map[string]any{"1": "1", "2": "2"}, "test_")
		asserts.NoError(err)
		asserts.Equal(1, conn.Stats(cmd))
	}

	// Serialization failure
	{
		conn.Clear()
		value := struct {
			Key string
		}{
			Key: "123",
		}
		err := store.Sets(map[string]any{"1": value, "2": "2"}, "test_")
		asserts.Error(err)
	}

	// Command failure
	{
		conn.Clear()
		cmd := conn.Command("MSET", mockAnyArg{}, mockAnyArg{}, mockAnyArg{}, mockAnyArg{}).ExpectError(errors.New("error"))
		err := store.Sets(map[string]any{"1": "1", "2": "2"}, "test_")
		asserts.Error(err)
		asserts.Equal(1, conn.Stats(cmd))
	}

	// Dial failure
	{
		conn.Clear()
		store.pool = &redis.Pool{
			Dial:    func() (redis.Conn, error) { return nil, errors.New("error") },
			MaxIdle: 10,
		}
		err := store.Sets(map[string]any{"1": "1", "2": "2"}, "test_")
		asserts.Error(err)
	}
}

func TestRedisStore_Delete(t *testing.T) {
	asserts := assert.New(t)
	conn := newMockRedisConn()
	pool := &redis.Pool{
		Dial:    func() (redis.Conn, error) { return conn, nil },
		MaxIdle: 10,
	}
	store := &RedisStore{pool: pool}

	// Normal delete
	{
		cmd := conn.Command("DEL", "test_1", "test_2", "test_3", "test_4").Expect(int64(4))
		err := store.Delete("test_", "1", "2", "3", "4")
		asserts.NoError(err)
		asserts.Equal(1, conn.Stats(cmd))
	}

	// Command failure
	{
		conn.Clear()
		cmd := conn.Command("DEL", "test_1", "test_2", "test_3", "test_4").ExpectError(errors.New("error"))
		err := store.Delete("test_", "1", "2", "3", "4")
		asserts.Error(err)
		asserts.Equal(1, conn.Stats(cmd))
	}

	// Dial failure
	{
		conn.Clear()
		store.pool = &redis.Pool{
			Dial:    func() (redis.Conn, error) { return nil, errors.New("error") },
			MaxIdle: 10,
		}
		err := store.Delete("test_", "1", "2", "3", "4")
		asserts.Error(err)
	}
}
