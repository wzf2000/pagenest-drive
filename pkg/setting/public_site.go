package setting

import (
	"context"

	"github.com/cloudreve/Cloudreve/v4/application/constants"
)

// PublicSite is the site-wide portion of the basic configuration response.
// The caller still builds the current-user portion for each request.
type PublicSite struct {
	ID, Name, Themes, DefaultTheme             string
	Logo, LogoLight                            string
	CaptchaType                                CaptchaType
	TurnstileSiteID, ReCaptchaKey              string
	CapInstanceURL, CapSiteKey, CapAssetServer string
	AppPromotion                               bool
	CustomNavItems                             []CustomNavItem
	CustomHTML                                 *CustomHTML
}

// The explicit projection avoids reading private captcha credentials and site
// settings used only for HTML bootstrapping. Values are read afresh per request.
var publicSiteDefaults = map[string]any{
	"siteID":                     "",
	"siteName":                   "",
	"theme_options":              "{}",
	"defaultTheme":               "",
	"site_logo":                  constants.BrandWordmark,
	"site_logo_light":            constants.BrandWordmarkDark,
	"captcha_type":               string(CaptchaNormal),
	"captcha_turnstile_site_key": "",
	"captcha_ReCaptchaKey":       "",
	"captcha_cap_instance_url":   "",
	"captcha_cap_site_key":       "",
	"captcha_cap_asset_server":   "jsdelivr",
	"show_app_promotion":         false,
	"custom_nav_items":           "[]",
	"headless_footer_html":       "",
	"headless_bottom_html":       "",
	"sidebar_bottom_html":        "",
}

func (s *settingProvider) PublicSite(ctx context.Context) *PublicSite {
	values := getManySettings(ctx, s.adapterChain, publicSiteDefaults)
	value := func(key string) string {
		if text, ok := values[key].(string); ok {
			return constants.DisplayBrandSetting(key, text)
		}
		return publicSiteDefaults[key].(string)
	}
	var promotion bool
	switch v := values["show_app_promotion"].(type) {
	case bool:
		promotion = v
	case string:
		promotion = IsTrueValue(v)
	}
	return &PublicSite{
		ID: value("siteID"), Name: value("siteName"),
		Themes: value("theme_options"), DefaultTheme: value("defaultTheme"),
		Logo: value("site_logo"), LogoLight: value("site_logo_light"),
		CaptchaType: CaptchaType(value("captcha_type")), TurnstileSiteID: value("captcha_turnstile_site_key"),
		ReCaptchaKey: value("captcha_ReCaptchaKey"), CapInstanceURL: value("captcha_cap_instance_url"),
		CapSiteKey: value("captcha_cap_site_key"), CapAssetServer: value("captcha_cap_asset_server"),
		AppPromotion: promotion, CustomNavItems: decodeCustomNavItems(value("custom_nav_items")),
		CustomHTML: &CustomHTML{
			HeadlessFooter: value("headless_footer_html"),
			HeadlessBody:   value("headless_bottom_html"), SidebarBottom: value("sidebar_bottom_html"),
		},
	}
}
