package riskcontrol

import (
	"testing"

	"github.com/stretchr/testify/require"
	"github.com/wzf2000/pagenest-drive/pkg/cache"
	"github.com/wzf2000/pagenest-drive/pkg/logging"
)

func TestEvaluateHotlinkMatrix(t *testing.T) {
	cfg := NormalizeConfig(Config{
		HotlinkEnabled:    true,
		AllowEmptyReferer: true,
		RefererAllowlist:  []string{"example.com", "*.trusted.org"},
		RefererDenylist:   []string{"evil.trusted.org", "scraper.net"},
		UADenylist:        []string{"Scrapy", "HTTrack", "BadBot/*"},
	})

	// 1. Disabled bypasses everything
	disabled := cfg
	disabled.HotlinkEnabled = false
	require.True(t, EvaluateHotlink(disabled, "https://scraper.net/page", "Scrapy/2.11", "pan.local").Allowed)

	// 2. Empty Referer allowed when AllowEmptyReferer=true, blocked when false
	require.True(t, EvaluateHotlink(cfg, "", "Mozilla/5.0", "pan.local").Allowed)
	strictEmpty := cfg
	strictEmpty.AllowEmptyReferer = false
	decEmpty := EvaluateHotlink(strictEmpty, "", "Mozilla/5.0", "pan.local")
	require.False(t, decEmpty.Allowed)
	require.Equal(t, "empty_referer_blocked", decEmpty.Reason)

	// 3. Exact & wildcard subdomain matching
	require.True(t, EvaluateHotlink(cfg, "https://example.com/blog", "Mozilla/5.0", "pan.local").Allowed)
	require.False(t, EvaluateHotlink(cfg, "https://sub.example.com/blog", "Mozilla/5.0", "pan.local").Allowed)
	require.True(t, EvaluateHotlink(cfg, "https://docs.trusted.org/read", "Mozilla/5.0", "pan.local").Allowed)
	require.False(t, EvaluateHotlink(cfg, "https://trusted.org/read", "Mozilla/5.0", "pan.local").Allowed)
	require.False(t, EvaluateHotlink(cfg, "https://badexample.com/", "Mozilla/5.0", "pan.local").Allowed)

	// 4. Denylist takes precedence over wildcard allowlist
	decDeny := EvaluateHotlink(cfg, "https://evil.trusted.org/embed", "Mozilla/5.0", "pan.local")
	require.False(t, decDeny.Allowed)
	require.Equal(t, "referer_denied", decDeny.Reason)

	// 5. Same-origin siteHost is allowed unless explicitly denied
	require.True(t, EvaluateHotlink(cfg, "https://pan.local/s/abc", "Mozilla/5.0", "pan.local").Allowed)

	// 6. UA denylist blocks regardless of good Referer
	decUA1 := EvaluateHotlink(cfg, "https://example.com/", "Scrapy/2.11 (+https://scrapy.org)", "pan.local")
	require.False(t, decUA1.Allowed)
	require.Equal(t, "ua_blocked", decUA1.Reason)

	decUA2 := EvaluateHotlink(cfg, "", "badbot/1.2", "pan.local")
	require.False(t, decUA2.Allowed)
	require.Equal(t, "ua_blocked", decUA2.Reason)
}

func TestEvaluateBulkDownloadSlidingWindowAndCooldown(t *testing.T) {
	logger := logging.NewConsoleLogger(logging.LevelError)
	kv := cache.NewMemoStore("", logger)

	cfg := NormalizeConfig(Config{
		BulkDownloadEnabled:  true,
		BulkWindowSeconds:    60,
		BulkMaxDownloads:     3,
		BulkMaxBytesMB:       10,
		BulkAction:           BulkActionAlertOnly,
		AlertCooldownSeconds: 300,
	})

	// Downloads 1, 2, 3 within window stay within limit.
	for i := 0; i < 3; i++ {
		d := EvaluateBulkDownload(cfg, kv, "ip:203.0.113.9", 1024, 1000+int64(i))
		require.False(t, d.Exceeded)
		require.False(t, d.ShouldThrottle)
		require.False(t, d.ShouldAlert)
	}

	// 4th download exceeds count threshold -> alert_only allows request & triggers alert once.
	d4 := EvaluateBulkDownload(cfg, kv, "ip:203.0.113.9", 1024, 1005)
	require.True(t, d4.Exceeded)
	require.False(t, d4.ShouldThrottle)
	require.True(t, d4.ShouldAlert)
	require.Equal(t, 4, d4.WindowCount)

	// 5th download inside cooldown window still flags Exceeded, but suppresses duplicate alert.
	d5 := EvaluateBulkDownload(cfg, kv, "ip:203.0.113.9", 1024, 1010)
	require.True(t, d5.Exceeded)
	require.False(t, d5.ShouldAlert)

	// After window slides past old samples, counter recovers cleanly.
	dAfterWindow := EvaluateBulkDownload(cfg, kv, "ip:203.0.113.9", 1024, 1075)
	require.False(t, dAfterWindow.Exceeded)
	require.Equal(t, 1, dAfterWindow.WindowCount)

	// Throttle mode + byte threshold triggers ShouldThrottle=true and ShouldAlert after cooldown expiry.
	cfgThrottle := cfg
	cfgThrottle.BulkAction = BulkActionThrottle
	dBig := EvaluateBulkDownload(cfgThrottle, kv, "ip:203.0.113.9", 12*1024*1024, 1400)
	require.True(t, dBig.Exceeded)
	require.True(t, dBig.ShouldThrottle)
	require.True(t, dBig.ShouldAlert)
	require.Equal(t, "bytes", dBig.Trigger)
	require.Equal(t, 60, dBig.RetryAfterSec)
}
