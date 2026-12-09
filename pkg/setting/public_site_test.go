package setting

import (
	"context"
	"errors"
	"reflect"
	"slices"
	"testing"

	"github.com/wzf2000/pagenest-drive/inventory"
	"github.com/wzf2000/pagenest-drive/pkg/cache"
	"github.com/wzf2000/pagenest-drive/pkg/logging"
)

func TestPublicSiteWarmBatchesOnlySerializedSettings(t *testing.T) {
	ctx := context.Background()
	kv := newPublicSiteTestKV()
	db := &publicSiteTestDB{}
	p := publicSiteTestProvider(kv, db)

	got := p.PublicSite(ctx)
	if len(kv.batches) != 1 || len(kv.gets) != 0 || len(kv.sets) != 0 || len(db.gets) != 0 {
		t.Fatalf("warm read: got %d bulk reads, %d single reads, %d cache writes and %d DB reads", len(kv.batches), len(kv.gets), len(kv.sets), len(db.gets))
	}
	wantNames := []string{
		"siteID", "siteName", "theme_options", "defaultTheme", "site_logo", "site_logo_light",
		"captcha_type", "captcha_turnstile_site_key", "captcha_ReCaptchaKey",
		"captcha_cap_instance_url", "captcha_cap_site_key", "captcha_cap_asset_server",
		"show_app_promotion", "custom_nav_items", "headless_footer_html", "headless_bottom_html", "sidebar_bottom_html",
	}
	slices.Sort(wantNames)
	names := slices.Clone(kv.batches[0])
	slices.Sort(names)
	if kv.prefixes[0] != KvSettingPrefix || !slices.Equal(names, wantNames) {
		t.Fatalf("public batch = prefix %q, names %q; want prefix %q, names %q", kv.prefixes[0], names, KvSettingPrefix, wantNames)
	}
	assertPublicSiteLegacyParity(t, p, got)
	if got.Logo != "" || !got.AppPromotion || len(got.CustomNavItems) != 1 || got.CustomNavItems[0].Name != "Help" {
		t.Fatalf("expected explicit empty logo, enabled promotion and parsed navigation: %+v", got)
	}
}

func TestPublicSiteColdFallsBackOnlyForMissesAndObservesUpdates(t *testing.T) {
	ctx := context.Background()
	kv := newPublicSiteTestKV()
	db := &publicSiteTestDB{values: map[string]string{"siteName": "updated name", "custom_nav_items": "["}}
	p := publicSiteTestProvider(kv, db)
	initial := p.PublicSite(ctx)
	// An admin update changes DB settings and invalidates just the affected KV keys.
	if err := kv.Delete(KvSettingPrefix, "siteName", "custom_nav_items", "captcha_cap_asset_server"); err != nil {
		t.Fatal(err)
	}
	kv.batches = nil
	got := p.PublicSite(ctx)
	if got.Name != "updated name" || initial.Name != "Example" || got.CapAssetServer != "jsdelivr" || got.CustomNavItems == nil || len(got.CustomNavItems) != 0 {
		t.Fatalf("update, missing default or malformed navigation not preserved: initial=%+v, updated=%+v", initial, got)
	}
	if len(kv.batches) != 1 {
		t.Fatalf("after invalidation: got %d bulk reads, want 1", len(kv.batches))
	}
	wantMisses := []string{"captcha_cap_asset_server", "custom_nav_items", "siteName"}
	wantKV := []string{KvSettingPrefix + wantMisses[0], KvSettingPrefix + wantMisses[1], KvSettingPrefix + wantMisses[2]}
	for _, call := range []struct {
		name      string
		got, want []string
	}{{"cache Get", kv.gets, wantKV}, {"cache Set", kv.sets, wantKV}, {"DB Get", db.gets, wantMisses}} {
		keys := slices.Clone(call.got)
		slices.Sort(keys)
		if !slices.Equal(keys, call.want) {
			t.Errorf("%s keys = %q, want %q", call.name, keys, call.want)
		}
	}
	assertPublicSiteLegacyParity(t, p, got)
}

func TestPublicSiteHonorsOverridesAndLegacyDefaults(t *testing.T) {
	ctx := context.Background()
	for _, tc := range []struct {
		name, nav string
	}{
		{name: "malformed", nav: "["},
		{name: "null", nav: "null"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv(EnvSettingOverwritePrefix+"siteName", "env name")
			t.Setenv(EnvSettingOverwritePrefix+"site_logo", "")
			t.Setenv(EnvSettingOverwritePrefix+"custom_nav_items", tc.nav)
			t.Setenv(EnvSettingOverwritePrefix+"show_app_promotion", "0")
			kv := &publicSiteTestKV{values: map[string]any{
				KvSettingPrefix + "siteName":           "cached name",
				KvSettingPrefix + "site_logo":          "/cached.svg",
				KvSettingPrefix + "custom_nav_items":   `[{"name":"Cached"}]`,
				KvSettingPrefix + "show_app_promotion": true,
			}}
			db := &publicSiteTestDB{}
			p := NewProvider(NewEnvOverrideStore(NewKvSettingStore(kv, NewDbSettingStore(db, nil)), logging.NewConsoleLogger(logging.LevelError)))
			got := p.PublicSite(ctx)
			if got.Name != "env name" || got.Logo != "" || got.AppPromotion || got.Themes != "{}" || got.LogoLight != "/static/img/pagenest-drive/v2/wordmark-dark.png" || got.CaptchaType != CaptchaNormal || got.CapAssetServer != "jsdelivr" {
				t.Fatalf("wrong overrides or defaults: %+v", got)
			}
			if len(got.CustomNavItems) != 0 || (got.CustomNavItems == nil) != (tc.nav == "null") {
				t.Fatalf("unexpected navigation for override %q: %#v", tc.nav, got.CustomNavItems)
			}
			if len(kv.batches) != 1 {
				t.Fatalf("with overrides: got %d batch reads, want 1", len(kv.batches))
			}
			for _, name := range []string{"siteName", "site_logo", "custom_nav_items", "show_app_promotion"} {
				if slices.Contains(kv.batches[0], name) || slices.Contains(kv.gets, KvSettingPrefix+name) || slices.Contains(db.gets, name) {
					t.Errorf("overridden %q should not read through to lower stores", name)
				}
			}
			assertPublicSiteLegacyParity(t, p, got)
		})
	}
}

func assertPublicSiteLegacyParity(t *testing.T, p Provider, got *PublicSite) {
	t.Helper()
	ctx := context.Background()
	site, theme, logo := p.SiteBasic(ctx), p.Theme(ctx), p.Logo(ctx)
	cap := p.CapCaptcha(ctx)
	want := &PublicSite{
		ID: site.ID, Name: site.Name, Themes: theme.Themes, DefaultTheme: theme.DefaultTheme,
		Logo: logo.Normal, LogoLight: logo.Light, CaptchaType: p.CaptchaType(ctx),
		TurnstileSiteID: p.TurnstileCaptcha(ctx).Key, ReCaptchaKey: p.ReCaptcha(ctx).Key,
		CapInstanceURL: cap.InstanceURL, CapSiteKey: cap.SiteKey, CapAssetServer: cap.AssetServer,
		AppPromotion: p.AppSetting(ctx).Promotion, CustomNavItems: p.CustomNavItems(ctx), CustomHTML: p.CustomHTML(ctx),
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("PublicSite() = %+v; legacy getters = %+v", got, want)
	}
}

type publicSiteTestKV struct {
	cache.Driver
	values               map[string]any
	batches              [][]string
	prefixes, gets, sets []string
}

func newPublicSiteTestKV() *publicSiteTestKV {
	values := map[string]any{
		"siteID": "test-instance", "siteName": "Example", "theme_options": `{"custom":{}}`, "defaultTheme": "custom",
		"site_logo": "", "site_logo_light": "/bright.svg", "captcha_type": "cap",
		"captcha_turnstile_site_key": "turnstile-public", "captcha_ReCaptchaKey": "recaptcha-public",
		"captcha_cap_instance_url": "https://cap.example.invalid", "captcha_cap_site_key": "cap-public", "captcha_cap_asset_server": "self-hosted",
		"show_app_promotion": "1", "custom_nav_items": `[{"icon":"info","name":"Help","url":"/help"}]`,
		"headless_footer_html": "<footer>Example</footer>", "headless_bottom_html": "<b>Bottom</b>", "sidebar_bottom_html": "<p>Sidebar</p>",
		"captcha_turnstile_site_secret": "test-not-a-real-secret", "captcha_ReCaptchaSecret": "test-not-a-real-secret", "captcha_cap_secret_key": "test-not-a-real-secret",
		"siteDes": "legacy getter loads this but it was never public here",
	}
	d := &publicSiteTestKV{values: make(map[string]any, len(values))}
	for name, value := range values {
		d.values[KvSettingPrefix+name] = value
	}
	return d
}

func (d *publicSiteTestKV) Gets(keys []string, prefix string) (map[string]any, []string) {
	d.batches = append(d.batches, slices.Clone(keys))
	d.prefixes = append(d.prefixes, prefix)
	hits := make(map[string]any, len(keys))
	var misses []string
	for _, name := range keys {
		if value, ok := d.values[prefix+name]; ok {
			hits[name] = value
		} else {
			misses = append(misses, name)
		}
	}
	return hits, misses
}

func (d *publicSiteTestKV) Get(key string) (any, bool) {
	d.gets = append(d.gets, key)
	value, ok := d.values[key]
	return value, ok
}

func (d *publicSiteTestKV) Set(key string, value any, _ int) error {
	d.sets = append(d.sets, key)
	d.values[key] = value
	return nil
}

func (d *publicSiteTestKV) Delete(prefix string, keys ...string) error {
	for _, key := range keys {
		delete(d.values, prefix+key)
	}
	return nil
}

type publicSiteTestDB struct {
	inventory.SettingClient
	values map[string]string
	gets   []string
}

func (d *publicSiteTestDB) Get(_ context.Context, key string) (string, error) {
	d.gets = append(d.gets, key)
	if value, ok := d.values[key]; ok {
		return value, nil
	}
	return "", errors.New("setting does not exist")
}

func publicSiteTestProvider(kv *publicSiteTestKV, db *publicSiteTestDB) Provider {
	return NewProvider(NewKvSettingStore(kv, NewDbSettingStore(db, nil)))
}
