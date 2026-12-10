package riskcontrol

import (
	"context"
	"encoding/json"
	"errors"
	"hash/fnv"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/wzf2000/pagenest-drive/ent"
	entsetting "github.com/wzf2000/pagenest-drive/ent/setting"
	"github.com/wzf2000/pagenest-drive/inventory"
	"github.com/wzf2000/pagenest-drive/pkg/cache"
)

const (
	// SettingKeyRiskControl stores the JSON security risk-control configuration in settings.
	SettingKeyRiskControl = "ext_security_risk_control"

	bulkWindowCachePrefix   = "risk_dl_win_"
	bulkCooldownCachePrefix = "risk_dl_cd_"
	maxSamplesPerWindow     = 2048
)

var (
	// ErrHotlinkBlocked indicates a direct-link or public-share request failed Referer/UA policy.
	ErrHotlinkBlocked = errors.New("hotlink protection blocked request")
	// ErrBulkDownloadThrottled indicates a download exceeded the sliding-window threshold in throttle mode.
	ErrBulkDownloadThrottled = errors.New("bulk download rate limit exceeded")
)

type BulkAction string

const (
	BulkActionAlertOnly BulkAction = "alert_only"
	BulkActionThrottle  BulkAction = "throttle"
)

// Config defines anti-hotlink and bulk-download risk-control policy.
type Config struct {
	HotlinkEnabled       bool       `json:"hotlink_enabled"`
	AllowEmptyReferer    bool       `json:"allow_empty_referer"`
	RefererAllowlist     []string   `json:"referer_allowlist"`
	RefererDenylist      []string   `json:"referer_denylist"`
	UADenylist           []string   `json:"ua_denylist"`
	BulkDownloadEnabled  bool       `json:"bulk_download_enabled"`
	BulkWindowSeconds    int        `json:"bulk_window_seconds"`
	BulkMaxDownloads     int        `json:"bulk_max_downloads"`
	BulkMaxBytesMB       int        `json:"bulk_max_bytes_mb"`
	BulkAction           BulkAction `json:"bulk_action"`
	AlertCooldownSeconds int        `json:"alert_cooldown_seconds"`
}

// HotlinkDecision captures the outcome of evaluating a request against anti-hotlink rules.
type HotlinkDecision struct {
	Allowed     bool   `json:"allowed"`
	MatchedRule string `json:"matched_rule,omitempty"`
	Reason      string `json:"reason"`
	RefererHost string `json:"referer_host,omitempty"`
}

// BulkDecision captures the outcome of evaluating a download against the sliding window.
type BulkDecision struct {
	Exceeded       bool   `json:"exceeded"`
	ShouldThrottle bool   `json:"should_throttle"`
	ShouldAlert    bool   `json:"should_alert"`
	RetryAfterSec  int    `json:"retry_after_seconds,omitempty"`
	WindowCount    int    `json:"window_count"`
	WindowBytes    int64  `json:"window_bytes"`
	Trigger        string `json:"trigger,omitempty"`
}

// DefaultConfig returns a zero-noise, disabled-by-default risk-control configuration.
func DefaultConfig() Config {
	return Config{
		HotlinkEnabled:       false,
		AllowEmptyReferer:    true,
		RefererAllowlist:     []string{},
		RefererDenylist:      []string{},
		UADenylist:           []string{},
		BulkDownloadEnabled:  false,
		BulkWindowSeconds:    300,
		BulkMaxDownloads:     50,
		BulkMaxBytesMB:       2048,
		BulkAction:           BulkActionAlertOnly,
		AlertCooldownSeconds: 600,
	}
}

// NormalizeConfig clamps numerical thresholds and cleans up allowlist/denylist entries.
func NormalizeConfig(cfg Config) Config {
	cfg.RefererAllowlist = normalizeDomainList(cfg.RefererAllowlist)
	cfg.RefererDenylist = normalizeDomainList(cfg.RefererDenylist)
	cfg.UADenylist = normalizeStringList(cfg.UADenylist)

	if cfg.BulkWindowSeconds <= 0 {
		cfg.BulkWindowSeconds = 300
	} else if cfg.BulkWindowSeconds < 10 {
		cfg.BulkWindowSeconds = 10
	} else if cfg.BulkWindowSeconds > 86400 {
		cfg.BulkWindowSeconds = 86400
	}

	if cfg.BulkMaxDownloads <= 0 {
		cfg.BulkMaxDownloads = 50
	} else if cfg.BulkMaxDownloads > 100000 {
		cfg.BulkMaxDownloads = 100000
	}

	if cfg.BulkMaxBytesMB <= 0 {
		cfg.BulkMaxBytesMB = 2048
	} else if cfg.BulkMaxBytesMB > 1048576 {
		cfg.BulkMaxBytesMB = 1048576
	}

	if cfg.AlertCooldownSeconds <= 0 {
		cfg.AlertCooldownSeconds = 600
	} else if cfg.AlertCooldownSeconds < 10 {
		cfg.AlertCooldownSeconds = 10
	} else if cfg.AlertCooldownSeconds > 86400 {
		cfg.AlertCooldownSeconds = 86400
	}

	switch BulkAction(strings.ToLower(strings.TrimSpace(string(cfg.BulkAction)))) {
	case BulkActionThrottle:
		cfg.BulkAction = BulkActionThrottle
	default:
		cfg.BulkAction = BulkActionAlertOnly
	}

	return cfg
}

// LoadConfig reads the persisted JSON policy from settings, falling back to DefaultConfig().
func LoadConfig(ctx context.Context, sc inventory.SettingClient, db *ent.Client) Config {
	def := DefaultConfig()
	raw := ""
	if sc != nil {
		if vals, err := sc.Gets(ctx, []string{SettingKeyRiskControl}); err == nil {
			raw = strings.TrimSpace(vals[SettingKeyRiskControl])
		}
	} else if db != nil {
		if s, err := db.Setting.Query().Where(entsetting.Name(SettingKeyRiskControl)).Only(ctx); err == nil && s != nil {
			raw = strings.TrimSpace(s.Value)
		}
	}
	if raw == "" {
		return def
	}

	out := def
	if err := json.Unmarshal([]byte(raw), &out); err != nil {
		return def
	}
	return NormalizeConfig(out)
}

// SaveConfig validates, normalizes, and persists the risk-control configuration in settings.
func SaveConfig(ctx context.Context, sc inventory.SettingClient, db *ent.Client, cfg Config) (Config, error) {
	norm := NormalizeConfig(cfg)
	encoded, err := json.Marshal(norm)
	if err != nil {
		return norm, err
	}
	if db == nil && sc != nil {
		db = sc.GetClient()
	}
	if db == nil {
		if sc != nil {
			if err := sc.Set(ctx, map[string]string{SettingKeyRiskControl: string(encoded)}); err != nil {
				return norm, err
			}
			return norm, nil
		}
		return norm, errors.New("no settings store available")
	}

	existing, err := db.Setting.Query().Where(entsetting.Name(SettingKeyRiskControl)).Only(ctx)
	if err != nil {
		if ent.IsNotFound(err) {
			if err := db.Setting.Create().
				SetName(SettingKeyRiskControl).
				SetValue(string(encoded)).
				Exec(ctx); err != nil {
				return norm, err
			}
			return norm, nil
		}
		return norm, err
	}
	if sc != nil {
		if err := sc.Set(ctx, map[string]string{SettingKeyRiskControl: string(encoded)}); err != nil {
			return norm, err
		}
		return norm, nil
	}
	if err := db.Setting.UpdateOneID(existing.ID).SetValue(string(encoded)).Exec(ctx); err != nil {
		return norm, err
	}
	return norm, nil
}

// EvaluateHotlink evaluates Referer and User-Agent rules against cfg.
func EvaluateHotlink(cfg Config, referer string, userAgent string, siteHost string) HotlinkDecision {
	if !cfg.HotlinkEnabled {
		return HotlinkDecision{Allowed: true, Reason: "hotlink_disabled"}
	}

	ua := strings.TrimSpace(userAgent)
	for _, pat := range cfg.UADenylist {
		if matchUAPattern(ua, pat) {
			return HotlinkDecision{
				Allowed:     false,
				MatchedRule: "ua_denylist:" + pat,
				Reason:      "ua_blocked",
			}
		}
	}

	trimmedRef := strings.TrimSpace(referer)
	if trimmedRef == "" {
		if cfg.AllowEmptyReferer {
			return HotlinkDecision{Allowed: true, Reason: "empty_referer_allowed"}
		}
		return HotlinkDecision{
			Allowed:     false,
			MatchedRule: "allow_empty_referer:false",
			Reason:      "empty_referer_blocked",
		}
	}

	refHost, ok := extractRefererHost(trimmedRef)
	if !ok || refHost == "" {
		return HotlinkDecision{
			Allowed:     false,
			MatchedRule: "referer_invalid",
			Reason:      "referer_invalid",
		}
	}

	for _, pat := range cfg.RefererDenylist {
		if matchDomainPattern(refHost, pat) {
			return HotlinkDecision{
				Allowed:     false,
				MatchedRule: "referer_denylist:" + pat,
				Reason:      "referer_denied",
				RefererHost: refHost,
			}
		}
	}

	if len(cfg.RefererAllowlist) > 0 {
		cleanSite := normalizeDomainPattern(siteHost)
		if cleanSite != "" && refHost == cleanSite {
			return HotlinkDecision{
				Allowed:     true,
				MatchedRule: "same_origin",
				Reason:      "same_origin",
				RefererHost: refHost,
			}
		}
		for _, pat := range cfg.RefererAllowlist {
			if matchDomainPattern(refHost, pat) {
				return HotlinkDecision{
					Allowed:     true,
					MatchedRule: "referer_allowlist:" + pat,
					Reason:      "referer_allowed",
					RefererHost: refHost,
				}
			}
		}
		return HotlinkDecision{
			Allowed:     false,
			MatchedRule: "referer_allowlist:miss",
			Reason:      "referer_not_in_allowlist",
			RefererHost: refHost,
		}
	}

	return HotlinkDecision{
		Allowed:     true,
		Reason:      "no_allowlist_restriction",
		RefererHost: refHost,
	}
}

func normalizeStringList(items []string) []string {
	out := make([]string, 0, len(items))
	seen := make(map[string]struct{}, len(items))
	for _, raw := range items {
		trimmed := strings.TrimSpace(raw)
		if trimmed == "" {
			continue
		}
		key := strings.ToLower(trimmed)
		if _, exists := seen[key]; exists {
			continue
		}
		seen[key] = struct{}{}
		out = append(out, trimmed)
	}
	return out
}

func normalizeDomainList(items []string) []string {
	out := make([]string, 0, len(items))
	seen := make(map[string]struct{}, len(items))
	for _, raw := range items {
		norm := normalizeDomainPattern(raw)
		if norm == "" {
			continue
		}
		if _, exists := seen[norm]; exists {
			continue
		}
		seen[norm] = struct{}{}
		out = append(out, norm)
	}
	return out
}

func normalizeDomainPattern(raw string) string {
	s := strings.ToLower(strings.TrimSpace(raw))
	if s == "" {
		return ""
	}
	if strings.Contains(s, "://") {
		if parsed, err := url.Parse(s); err == nil && parsed.Hostname() != "" {
			s = strings.ToLower(parsed.Hostname())
		}
	}
	if idx := strings.IndexByte(s, '/'); idx >= 0 {
		s = s[:idx]
	}
	if strings.HasPrefix(s, "*.") {
		rest := stripPort(strings.TrimPrefix(s, "*."))
		if rest == "" {
			return ""
		}
		return "*." + rest
	}
	return stripPort(s)
}

func stripPort(host string) string {
	host = strings.TrimSpace(host)
	if host == "" {
		return ""
	}
	if strings.HasPrefix(host, "[") {
		if end := strings.IndexByte(host, ']'); end > 0 {
			return host[1:end]
		}
	}
	if colon := strings.LastIndexByte(host, ':'); colon > 0 && !strings.Contains(host[:colon], ":") {
		return host[:colon]
	}
	return host
}

func extractRefererHost(raw string) (string, bool) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return "", false
	}
	candidate := trimmed
	if !strings.Contains(candidate, "://") {
		candidate = "https://" + candidate
	}
	parsed, err := url.Parse(candidate)
	if err != nil {
		return "", false
	}
	if parsed.Scheme != "http" && parsed.Scheme != "https" {
		return "", false
	}
	h := strings.ToLower(strings.TrimSpace(parsed.Hostname()))
	if h == "" || strings.ContainsAny(h, " \t\r\n") {
		return "", false
	}
	return h, true
}

func matchDomainPattern(host string, pattern string) bool {
	if host == "" || pattern == "" {
		return false
	}
	if strings.HasPrefix(pattern, "*.") {
		base := strings.TrimPrefix(pattern, "*.")
		return base != "" && strings.HasSuffix(host, "."+base) && len(host) > len(base)+1
	}
	return host == pattern
}

func matchUAPattern(ua string, pattern string) bool {
	if ua == "" || pattern == "" {
		return false
	}
	uaLower := strings.ToLower(ua)
	patLower := strings.ToLower(strings.TrimSpace(pattern))
	if patLower == "" {
		return false
	}
	if strings.Contains(patLower, "*") {
		return wildcardMatch(patLower, uaLower)
	}
	return strings.Contains(uaLower, patLower)
}

func wildcardMatch(pattern, text string) bool {
	parts := strings.Split(pattern, "*")
	pos := 0
	for i, part := range parts {
		if part == "" {
			continue
		}
		idx := strings.Index(text[pos:], part)
		if idx < 0 {
			return false
		}
		if i == 0 && idx != 0 {
			return false
		}
		pos += idx + len(part)
	}
	if last := parts[len(parts)-1]; last != "" && !strings.HasSuffix(text, last) {
		return false
	}
	return true
}

type dlSample struct {
	T int64 `json:"t"`
	B int64 `json:"b"`
}

type dlWindowState struct {
	Samples []dlSample `json:"s"`
}

var actorLocks [64]sync.Mutex

func lockActor(actorKey string) *sync.Mutex {
	h := fnv.New32a()
	_, _ = h.Write([]byte(actorKey))
	mu := &actorLocks[h.Sum32()%uint32(len(actorLocks))]
	mu.Lock()
	return mu
}

// EvaluateBulkDownload updates the sliding-window counter in kv for actorKey and checks
// count/byte thresholds plus cooldown-deduplicated alert triggering.
func EvaluateBulkDownload(
	cfg Config,
	kv cache.Driver,
	actorKey string,
	bytesDelta int64,
	nowUnix int64,
) BulkDecision {
	if !cfg.BulkDownloadEnabled || kv == nil || strings.TrimSpace(actorKey) == "" {
		return BulkDecision{}
	}
	if nowUnix <= 0 {
		nowUnix = time.Now().Unix()
	}
	if bytesDelta < 0 {
		bytesDelta = 0
	}

	norm := NormalizeConfig(cfg)
	winSec := int64(norm.BulkWindowSeconds)
	cutoff := nowUnix - winSec

	mu := lockActor(actorKey)
	defer mu.Unlock()

	winKey := bulkWindowCachePrefix + actorKey
	var state dlWindowState
	if raw, ok := kv.Get(winKey); ok {
		switch v := raw.(type) {
		case string:
			_ = json.Unmarshal([]byte(v), &state)
		case []byte:
			_ = json.Unmarshal(v, &state)
		}
	}

	active := make([]dlSample, 0, len(state.Samples)+1)
	var totalBytes int64
	for _, s := range state.Samples {
		if s.T > cutoff {
			active = append(active, s)
			totalBytes += s.B
		}
	}
	active = append(active, dlSample{T: nowUnix, B: bytesDelta})
	totalBytes += bytesDelta
	totalCount := len(active)

	if len(active) > maxSamplesPerWindow {
		active = active[len(active)-maxSamplesPerWindow:]
	}
	if encoded, err := json.Marshal(dlWindowState{Samples: active}); err == nil {
		_ = kv.Set(winKey, string(encoded), norm.BulkWindowSeconds+60)
	}

	maxBytes := int64(norm.BulkMaxBytesMB) * 1024 * 1024
	countExceeded := norm.BulkMaxDownloads > 0 && totalCount > norm.BulkMaxDownloads
	bytesExceeded := norm.BulkMaxBytesMB > 0 && totalBytes > maxBytes

	if !countExceeded && !bytesExceeded {
		return BulkDecision{
			Exceeded:    false,
			WindowCount: totalCount,
			WindowBytes: totalBytes,
		}
	}

	trigger := "count"
	if bytesExceeded && !countExceeded {
		trigger = "bytes"
	} else if bytesExceeded && countExceeded {
		trigger = "count_and_bytes"
	}

	cdKey := bulkCooldownCachePrefix + actorKey
	shouldAlert := true
	if rawCD, cooled := kv.Get(cdKey); cooled {
		switch ts := rawCD.(type) {
		case int64:
			if nowUnix-ts < int64(norm.AlertCooldownSeconds) {
				shouldAlert = false
			}
		case int:
			if nowUnix-int64(ts) < int64(norm.AlertCooldownSeconds) {
				shouldAlert = false
			}
		default:
			shouldAlert = false
		}
	}
	if shouldAlert {
		_ = kv.Set(cdKey, nowUnix, norm.AlertCooldownSeconds)
	}

	return BulkDecision{
		Exceeded:       true,
		ShouldThrottle: norm.BulkAction == BulkActionThrottle,
		ShouldAlert:    shouldAlert,
		RetryAfterSec:  norm.BulkWindowSeconds,
		WindowCount:    totalCount,
		WindowBytes:    totalBytes,
		Trigger:        trigger,
	}
}
