package cache

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func testCacheDrivers() []struct {
	name string
	new  func() Driver
} {
	return []struct {
		name string
		new  func() Driver
	}{
		{
			name: "MemoStore",
			new:  func() Driver { return NewMemoStore("", nil) },
		},
		{
			name: "TwoTierStore(MemoStore)",
			new:  func() Driver { return NewTwoTierStore(NewMemoStore("", nil)) },
		},
	}
}

func TestDriverSetAndGet(t *testing.T) {
	for _, tc := range testCacheDrivers() {
		t.Run(tc.name, func(t *testing.T) {
			asserts := assert.New(t)
			store := tc.new()

			asserts.NoError(store.Set("123", "321", -1))

			value, ok := store.Get("123")
			asserts.True(ok)
			asserts.Equal("321", value)

			value, ok = store.Get("not_exist")
			asserts.False(ok)
			asserts.Nil(value)
		})
	}
}

func TestDriverDeleteAndGets(t *testing.T) {
	for _, tc := range testCacheDrivers() {
		t.Run(tc.name, func(t *testing.T) {
			asserts := assert.New(t)
			store := tc.new()

			require.NoError(t, store.Sets(map[string]any{
				"1": "1",
				"3": "3",
				"4": "4",
			}, "test_"))

			values, missed := store.Gets([]string{"1", "2", "3"}, "test_")
			asserts.Equal(map[string]any{"1": "1", "3": "3"}, values)
			asserts.Equal([]string{"2"}, missed)

			require.NoError(t, store.Delete("test_", "1"))
			_, exist := store.Get("test_1")
			asserts.False(exist)
			val3, exist3 := store.Get("test_3")
			asserts.True(exist3)
			asserts.Equal("3", val3)

			// Deleting with empty key list removes all entries under prefix.
			require.NoError(t, store.Delete("test_"))
			_, exist3 = store.Get("test_3")
			asserts.False(exist3)
			_, exist4 := store.Get("test_4")
			asserts.False(exist4)
		})
	}
}
