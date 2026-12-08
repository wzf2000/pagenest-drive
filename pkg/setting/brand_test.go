package setting

import (
	"context"
	"testing"

	"github.com/cloudreve/Cloudreve/v4/application/constants"
)

func TestBrandingForExistingSettings(t *testing.T) {
	settings := map[string]any{
		"siteID": "existing-site", "siteName": "Cloudreve", "siteDes": "Cloudreve", "fromName": "Cloudreve",
		"site_logo": "/static/img/logo.svg", "site_logo_light": "/static/img/logo_light.svg",
		"pwa_small_icon": "/static/img/favicon.ico", "pwa_medium_icon": "/static/img/logo192.png",
		"pwa_large_icon": "/static/img/logo512.png",
	}
	provider := NewProvider(&staticSettingStore{settings: settings})
	ctx := context.Background()
	public := provider.PublicSite(ctx)
	if public.Name != constants.BrandName || public.Logo != constants.BrandWordmark ||
		public.LogoLight != constants.BrandWordmarkDark || public.ID != "existing-site" {
		t.Fatalf("public brand or site identity differs: %+v", public)
	}
	shell := provider.FrontendHTML(ctx)
	pwa := provider.PWA(ctx)
	if shell.Name != constants.BrandName || shell.Description != constants.BrandDescription ||
		shell.SmallIcon != constants.BrandSmallIcon || shell.MediumIcon != constants.BrandMediumIcon ||
		pwa.LargeIcon != constants.BrandLargeIcon || provider.SMTP(ctx).FromName != constants.BrandName {
		t.Fatalf("inconsistent brand in HTML, manifest, or email: %+v %+v", shell, pwa)
	}
	if settings["siteName"] != "Cloudreve" {
		t.Fatal("reading the site changed its stored setting")
	}
	settings["siteName"], settings["site_logo"] = "自定义站点", "https://images.example/custom.svg"
	if provider.PublicSite(ctx).Logo != settings["site_logo"] || provider.SiteBasic(ctx).Name != settings["siteName"] {
		t.Fatal("an existing custom name or logo was altered")
	}
}

func TestBrandingForFirstPageNestRelease(t *testing.T) {
	saved := map[string]any{
		"siteName": "PageNest Drive", "siteDes": "PageNest Drive · File storage and sharing", "fromName": "PageNest Drive",
		"site_logo": "/static/img/pagenest-drive/wordmark.png", "site_logo_light": "/static/img/pagenest-drive/wordmark-dark.png",
		"pwa_small_icon": "/static/img/pagenest-drive/favicon.ico", "pwa_medium_icon": "/static/img/pagenest-drive/icon-192.png",
		"pwa_large_icon": "/static/img/pagenest-drive/icon-512.png",
	}
	provider := NewProvider(&staticSettingStore{settings: saved})
	ctx := context.Background()
	public, shell, pwa := provider.PublicSite(ctx), provider.FrontendHTML(ctx), provider.PWA(ctx)
	if public.Name != constants.BrandName || public.Logo != constants.BrandWordmark || public.LogoLight != constants.BrandWordmarkDark ||
		shell.Description != constants.BrandDescription || shell.SmallIcon != constants.BrandSmallIcon ||
		shell.MediumIcon != constants.BrandMediumIcon || pwa.LargeIcon != constants.BrandLargeIcon ||
		provider.SMTP(ctx).FromName != constants.BrandName || saved["siteName"] != "PageNest Drive" {
		t.Fatalf("previous PageNest defaults were not projected consistently: %+v %+v %+v", public, shell, pwa)
	}
}
