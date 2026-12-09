package setting

import (
	"context"
	"testing"
	"time"

	"github.com/wzf2000/pagenest-drive/pkg/cache"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestTwoTierKvSettingStoreInvalidationAndQueueWorkerNum(t *testing.T) {
	ctx := context.Background()
	l2 := cache.NewMemoStore("", nil)

	require.NoError(t, l2.Set(KvSettingPrefix+"siteName", "Site Alpha", -1))
	require.NoError(t, l2.Set(KvSettingPrefix+"queue_thumb_worker_num", "42", -1))

	tier := cache.NewTwoTierStore(
		l2,
		cache.WithAllowedPrefixes(KvSettingPrefix),
		cache.WithL1MaxEntries(64),
		cache.WithL1TTL(30*time.Second),
	)
	defer tier.Close()

	provider := NewProvider(NewTwoTierKvSettingStore(tier, &staticSettingStore{
		settings: map[string]any{"siteName": "Fallback Example"},
	}))

	// First read warms L1; second read hits L1 directly.
	assert.Equal(t, "Site Alpha", provider.SiteBasic(ctx).Name)
	hitsBefore := tier.Stats().Hits
	assert.Equal(t, "Site Alpha", provider.SiteBasic(ctx).Name)
	assert.Greater(t, tier.Stats().Hits, hitsBefore)

	// Queue worker_num must read "queue_thumb_worker_num" without the trailing-comma typo.
	qCfg := provider.Queue(ctx, QueueTypeThumb)
	assert.Equal(t, 42, qCfg.WorkerNum)

	// Direct L2 mutation (as performed by admin SetSetting) must invalidate L1 synchronously.
	require.NoError(t, l2.Delete(KvSettingPrefix, "siteName"))
	assert.Equal(t, "Fallback Example", provider.SiteBasic(ctx).Name)

	require.NoError(t, l2.Set(KvSettingPrefix+"siteName", "Site Beta", -1))
	assert.Equal(t, "Site Beta", provider.SiteBasic(ctx).Name)

	// Non-setting keys written via raw driver bypass L1 cleanly.
	require.NoError(t, l2.Set("other_key", "val", -1))
	v, ok := tier.Get("other_key")
	require.True(t, ok)
	assert.Equal(t, "val", v)
	assert.Positive(t, tier.Stats().Bypassed)

	// Verify standalone NewTwoTierKvSettingStore wraps raw MemoStore when passed directly.
	wrappedProvider := NewProvider(NewTwoTierKvSettingStore(l2, nil, cache.WithL1MaxEntries(16)))
	assert.Equal(t, "Site Beta", wrappedProvider.SiteBasic(ctx).Name)
}
