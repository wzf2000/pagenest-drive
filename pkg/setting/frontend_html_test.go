package setting

import (
	"context"
	"reflect"
	"slices"
	"testing"

	"github.com/cloudreve/Cloudreve/v4/pkg/logging"
)

func frontendHTMLTestKV() *publicSiteTestKV {
	kv := newPublicSiteTestKV()
	for key, value := range map[string]string{
		"siteName": "站点 <Example> & name", "siteDes": "Description & 中文",
		"siteScript":     `<script>window.synthetic="<raw>&";</script>`,
		"pwa_small_icon": "/small.svg?x=1&y=2", "pwa_medium_icon": "/medium.svg",
		"defaultTheme": "#123abc", "siteTitle": "unused title", "pwa_large_icon": "/unused.svg",
		"pwa_display": "standalone", "pwa_theme_color": "unused-color", "pwa_background_color": "unused-background",
	} {
		kv.values[KvSettingPrefix+key] = value
	}
	return kv
}

func frontendHTMLLegacy(p Provider, ctx context.Context) *FrontendHTML {
	site, pwa, theme := p.SiteBasic(ctx), p.PWA(ctx), p.Theme(ctx)
	return &FrontendHTML{Name: site.Name, Description: site.Description, Script: site.Script,
		SmallIcon: pwa.SmallIcon, MediumIcon: pwa.MediumIcon, DefaultTheme: theme.DefaultTheme}
}

func assertFrontendHTMLLegacyParity(t *testing.T, p Provider, got *FrontendHTML) {
	t.Helper()
	if want := frontendHTMLLegacy(p, context.Background()); !reflect.DeepEqual(got, want) {
		t.Errorf("FrontendHTML() = %+v; legacy rendered fields = %+v", got, want)
	}
}

func frontendHTMLNames() []string {
	return []string{"defaultTheme", "pwa_medium_icon", "pwa_small_icon", "siteDes", "siteName", "siteScript"}
}

func TestFrontendHTMLWarmBatchUsesOnlyRenderedKeys(t *testing.T) {
	kv, db := frontendHTMLTestKV(), &publicSiteTestDB{}
	p := publicSiteTestProvider(kv, db)
	got := p.FrontendHTML(context.Background())
	if len(kv.batches) != 1 || len(kv.gets) != 0 || len(kv.sets) != 0 || len(db.gets) != 0 {
		t.Fatalf("warm read: batches=%d GET=%d SET=%d DB=%d", len(kv.batches), len(kv.gets), len(kv.sets), len(db.gets))
	}
	names := slices.Clone(kv.batches[0])
	slices.Sort(names)
	if kv.prefixes[0] != KvSettingPrefix || !slices.Equal(names, frontendHTMLNames()) {
		t.Fatalf("batch = prefix %q keys %q", kv.prefixes[0], names)
	}
	if got.Name == "" || got.Script == "" || got.SmallIcon == "" || got.MediumIcon == "" {
		t.Fatal("fixture must exercise every rendered field")
	}
	assertFrontendHTMLLegacyParity(t, p, got)
}

func TestFrontendHTMLFreshProjectionDoesNotShareReturnedState(t *testing.T) {
	kv := frontendHTMLTestKV()
	p := publicSiteTestProvider(kv, &publicSiteTestDB{})
	first := p.FrontendHTML(context.Background())
	first.Name = "caller mutation"
	kv.values[KvSettingPrefix+"siteName"] = "new cached name"
	second := p.FrontendHTML(context.Background())
	if second.Name != "new cached name" || first == second || len(kv.batches) != 2 || len(kv.gets) != 0 {
		t.Fatal("HTML values must be read afresh and returned without shared mutable response state")
	}
	assertFrontendHTMLLegacyParity(t, p, second)
}

func TestFrontendHTMLColdDefaultsAndInvalidationMatchLegacy(t *testing.T) {
	ctx := context.Background()
	kv := frontendHTMLTestKV()
	db := &publicSiteTestDB{values: map[string]string{"siteName": "updated name", "siteScript": "", "pwa_small_icon": "/new-small.svg"}}
	p := publicSiteTestProvider(kv, db)
	initial := p.FrontendHTML(ctx)
	// Match admin update semantics: only the changed/missing keys leave KV.
	misses := []string{"pwa_medium_icon", "pwa_small_icon", "siteName", "siteScript"}
	if err := kv.Delete(KvSettingPrefix, misses...); err != nil {
		t.Fatal(err)
	}
	kv.batches, kv.prefixes = nil, nil
	got := p.FrontendHTML(ctx)
	if got.Name != "updated name" || initial.Name == got.Name || got.Script != "" || got.SmallIcon != "/new-small.svg" || got.MediumIcon != "" {
		t.Fatalf("update/empty/default semantics changed: initial=%+v got=%+v", initial, got)
	}
	if len(kv.batches) != 1 {
		t.Fatalf("after invalidation: batches=%d", len(kv.batches))
	}
	wantKV := make([]string, len(misses))
	for i, key := range misses {
		wantKV[i] = KvSettingPrefix + key
	}
	for _, call := range []struct {
		name      string
		got, want []string
	}{{"GET", kv.gets, wantKV}, {"SET", kv.sets, wantKV}, {"DB", db.gets, misses}} {
		keys := slices.Clone(call.got)
		slices.Sort(keys)
		if !slices.Equal(keys, call.want) {
			t.Errorf("%s keys=%q want=%q", call.name, keys, call.want)
		}
	}
	assertFrontendHTMLLegacyParity(t, p, got)

	// A later invalidation is visible on the very next request, not after an
	// independent HTML cache TTL. The previously returned object stays intact.
	db.values["siteName"] = "second update"
	if err := kv.Delete(KvSettingPrefix, "siteName"); err != nil {
		t.Fatal(err)
	}
	newest := p.FrontendHTML(ctx)
	if newest.Name != "second update" || got.Name != "updated name" {
		t.Fatalf("fresh invalidation or response independence changed: old=%+v new=%+v", got, newest)
	}
	assertFrontendHTMLLegacyParity(t, p, newest)
}

func TestFrontendHTMLAbsentSettingsUseExactLegacyDefaults(t *testing.T) {
	kv := &publicSiteTestKV{values: map[string]any{}}
	db := &publicSiteTestDB{}
	p := publicSiteTestProvider(kv, db)
	got := p.FrontendHTML(context.Background())
	if !reflect.DeepEqual(got, &FrontendHTML{}) || len(kv.batches) != 1 || len(kv.gets) != 6 || len(kv.sets) != 6 || len(db.gets) != 6 {
		t.Fatalf("absent defaults or per-key fallback changed: got=%+v batch=%d GET=%d SET=%d DB=%d", got, len(kv.batches), len(kv.gets), len(kv.sets), len(db.gets))
	}
	assertFrontendHTMLLegacyParity(t, p, got)
}

func TestFrontendHTMLHonorsEnvironmentBeforeKVAndDB(t *testing.T) {
	t.Setenv(EnvSettingOverwritePrefix+"siteName", "environment name")
	t.Setenv(EnvSettingOverwritePrefix+"siteScript", "")
	t.Setenv(EnvSettingOverwritePrefix+"pwa_small_icon", "/environment.svg")
	kv := frontendHTMLTestKV()
	db := &publicSiteTestDB{values: map[string]string{"siteName": "DB name", "siteScript": "DB script"}}
	p := NewProvider(NewEnvOverrideStore(NewKvSettingStore(kv, NewDbSettingStore(db, nil)), logging.NewConsoleLogger(logging.LevelError)))
	got := p.FrontendHTML(context.Background())
	if got.Name != "environment name" || got.Script != "" || got.SmallIcon != "/environment.svg" || len(kv.batches) != 1 {
		t.Fatalf("environment projection changed: %+v", got)
	}
	if !slices.Equal(kv.batches[0], []string{"defaultTheme", "pwa_medium_icon", "siteDes"}) || len(kv.gets) != 0 || len(kv.sets) != 0 || len(db.gets) != 0 {
		t.Fatalf("overrides must not reach lower stores: batch=%q GET=%q SET=%q DB=%q", kv.batches, kv.gets, kv.sets, db.gets)
	}
	assertFrontendHTMLLegacyParity(t, p, got)
}

func TestFrontendHTMLAllEnvironmentValuesNeedNoLowerStore(t *testing.T) {
	for _, key := range frontendHTMLNames() {
		t.Setenv(EnvSettingOverwritePrefix+key, "")
	}
	kv := frontendHTMLTestKV()
	db := &publicSiteTestDB{}
	p := NewProvider(NewEnvOverrideStore(NewKvSettingStore(kv, NewDbSettingStore(db, nil)), logging.NewConsoleLogger(logging.LevelError)))
	got := p.FrontendHTML(context.Background())
	if !reflect.DeepEqual(got, &FrontendHTML{}) || len(kv.batches) != 0 || len(kv.gets) != 0 || len(kv.sets) != 0 || len(db.gets) != 0 {
		t.Fatalf("all explicit empty environment values must win without lower reads: got=%+v", got)
	}
	assertFrontendHTMLLegacyParity(t, p, got)
}

func TestFrontendHTMLRejectsInvalidRenderedTypesLikeLegacy(t *testing.T) {
	for _, value := range []any{nil, true, 7} {
		kv := frontendHTMLTestKV()
		kv.values[KvSettingPrefix+"siteName"] = value
		p := publicSiteTestProvider(kv, &publicSiteTestDB{})
		for name, call := range map[string]func(){
			"batch":  func() { p.FrontendHTML(context.Background()) },
			"legacy": func() { frontendHTMLLegacy(p, context.Background()) },
		} {
			func() {
				defer func() {
					if recover() == nil {
						t.Errorf("%s accepted invalid rendered setting type %T", name, value)
					}
				}()
				call()
			}()
		}
	}
}

type frontendHTMLGetOnlyStore struct {
	values map[string]any
	gets   []string
}

func (s *frontendHTMLGetOnlyStore) Get(_ context.Context, key string, fallback any) any {
	s.gets = append(s.gets, key)
	if value, ok := s.values[key]; ok {
		return value
	}
	return fallback
}

func TestFrontendHTMLSupportsLegacyGetOnlyAdapters(t *testing.T) {
	store := &frontendHTMLGetOnlyStore{values: map[string]any{"siteName": "get-only", "siteScript": ""}}
	p := NewProvider(store)
	got := p.FrontendHTML(context.Background())
	names := slices.Clone(store.gets)
	slices.Sort(names)
	if !slices.Equal(names, frontendHTMLNames()) {
		t.Fatalf("get-only adapter read keys=%q", names)
	}
	assertFrontendHTMLLegacyParity(t, p, got)
}

type frontendHTMLUnavailableBatchKV struct {
	*publicSiteTestKV
}

func (s *frontendHTMLUnavailableBatchKV) Gets(keys []string, prefix string) (map[string]any, []string) {
	s.batches = append(s.batches, slices.Clone(keys))
	s.prefixes = append(s.prefixes, prefix)
	return nil, slices.Clone(keys)
}

func TestFrontendHTMLUnavailableBatchRetainsSingleKeyFallback(t *testing.T) {
	kv := &frontendHTMLUnavailableBatchKV{publicSiteTestKV: frontendHTMLTestKV()}
	db := &publicSiteTestDB{}
	p := NewProvider(NewKvSettingStore(kv, NewDbSettingStore(db, nil)))
	got := p.FrontendHTML(context.Background())
	if len(kv.batches) != 1 || len(kv.gets) != 6 || len(kv.sets) != 0 || len(db.gets) != 0 {
		t.Fatalf("unsupported batch must fall back to the existing warm Get path: batch=%d GET=%d SET=%d DB=%d", len(kv.batches), len(kv.gets), len(kv.sets), len(db.gets))
	}
	assertFrontendHTMLLegacyParity(t, p, got)
}
