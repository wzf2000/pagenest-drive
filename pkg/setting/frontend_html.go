package setting

import (
	"context"

	"github.com/cloudreve/Cloudreve/v4/application/constants"
)

// FrontendHTML is the fixed, site-wide projection rendered into index.html.
// It contains neither user state nor settings used only by the PWA manifest.
type FrontendHTML struct {
	Name, Description, Script           string
	SmallIcon, MediumIcon, DefaultTheme string
}

// Use the same defaults as SiteBasic, PWA and Theme.
// Do not cache the rendered HTML or broaden this projection to private keys.
var frontendHTMLDefaults = map[string]any{
	"siteName":        "",
	"siteDes":         "",
	"siteScript":      "",
	"pwa_small_icon":  "",
	"pwa_medium_icon": "",
	"defaultTheme":    "",
}

func (s *settingProvider) FrontendHTML(ctx context.Context) *FrontendHTML {
	values := getManySettings(ctx, s.adapterChain, frontendHTMLDefaults)
	// Keep getString's type assertion semantics. Invalid stored types must not
	// silently become empty strings merely because this read uses a batch.
	value := func(key string) string {
		return constants.DisplayBrandSetting(key, values[key].(string))
	}
	return &FrontendHTML{
		Name: value("siteName"), Description: value("siteDes"),
		Script: value("siteScript"), SmallIcon: value("pwa_small_icon"),
		MediumIcon: value("pwa_medium_icon"), DefaultTheme: value("defaultTheme"),
	}
}
