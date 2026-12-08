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
		"defaultTheme": "#1976d2",
		"theme_options": `{"#1976d2":{"light":{"palette":{"primary":{"main":"#1976d2","light":"#42a5f5","dark":"#1565c0"},"secondary":{"main":"#9c27b0","light":"#ba68c8","dark":"#7b1fa2"}}},"dark":{"palette":{"primary":{"main":"#90caf9","light":"#e3f2fd","dark":"#42a5f5"},"secondary":{"main":"#ce93d8","light":"#f3e5f5","dark":"#ab47bc"}}}},"#3f51b5":{"light":{"palette":{"primary":{"main":"#3f51b5"},"secondary":{"main":"#f50057"}}},"dark":{"palette":{"primary":{"main":"#9fa8da"},"secondary":{"main":"#ff4081"}}}}}`,
	}
	provider := NewProvider(&staticSettingStore{settings: settings})
	ctx := context.Background()
	public := provider.PublicSite(ctx)
	if public.Name != constants.BrandName || public.Logo != constants.BrandWordmark ||
		public.LogoLight != constants.BrandWordmarkDark || public.ID != "existing-site" ||
		public.DefaultTheme != constants.BrandDefaultTheme || public.Themes != constants.BrandThemeOptions {
		t.Fatalf("public brand or site identity differs: %+v", public)
	}
	shell := provider.FrontendHTML(ctx)
	pwa := provider.PWA(ctx)
	theme := provider.Theme(ctx)
	if shell.Name != constants.BrandName || shell.Description != constants.BrandDescription ||
		shell.SmallIcon != constants.BrandSmallIcon || shell.MediumIcon != constants.BrandMediumIcon ||
		shell.DefaultTheme != constants.BrandDefaultTheme ||
		theme.DefaultTheme != constants.BrandDefaultTheme || theme.Themes != constants.BrandThemeOptions ||
		pwa.LargeIcon != constants.BrandLargeIcon || provider.SMTP(ctx).FromName != constants.BrandName {
		t.Fatalf("inconsistent brand in HTML, manifest, theme, or email: %+v %+v %+v", shell, pwa, theme)
	}
	if settings["siteName"] != "Cloudreve" || settings["defaultTheme"] != "#1976d2" {
		t.Fatal("reading the site changed its stored setting")
	}
	settings["siteName"], settings["site_logo"], settings["defaultTheme"] = "自定义站点", "https://images.example/custom.svg", "#123456"
	if provider.PublicSite(ctx).Logo != settings["site_logo"] || provider.SiteBasic(ctx).Name != settings["siteName"] ||
		provider.PublicSite(ctx).DefaultTheme != "#123456" || provider.Theme(ctx).DefaultTheme != "#123456" {
		t.Fatal("an existing custom name, logo, or theme was altered")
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
