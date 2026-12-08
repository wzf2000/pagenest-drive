package constants

const (
	BrandName                = "PageNest"
	BrandDescription         = "PageNest · File storage and sharing"
	previousBrandName        = "PageNest Drive"
	previousBrandDescription = "PageNest Drive · File storage and sharing"
	previousBrandAssetPath   = "/static/img/pagenest-drive/"
	brandAssetPath           = previousBrandAssetPath + "v2/"
	BrandWordmark            = brandAssetPath + "wordmark.png"
	BrandWordmarkDark        = brandAssetPath + "wordmark-dark.png"
	BrandSmallIcon           = brandAssetPath + "favicon.ico"
	BrandMediumIcon          = brandAssetPath + "icon-192.png"
	BrandLargeIcon           = brandAssetPath + "icon-512.png"
	BrandDefaultTheme        = "#355848"
	BrandThemeOptions        = `{"#355848":{"light":{"palette":{"primary":{"main":"#355848","light":"#4B7562","dark":"#254034","contrastText":"#FFFFFF"},"secondary":{"main":"#7A6348","light":"#988063","dark":"#5A4732"}}},"dark":{"palette":{"primary":{"main":"#7CB096","light":"#9BC7B0","dark":"#588B72","contrastText":"#101613"},"secondary":{"main":"#C4A77D","light":"#D7BFA0","dark":"#9E825B"}}}},"#7A6348":{"light":{"palette":{"primary":{"main":"#7A6348","light":"#988063","dark":"#5A4732","contrastText":"#FFFFFF"},"secondary":{"main":"#355848","light":"#4B7562","dark":"#254034"}}},"dark":{"palette":{"primary":{"main":"#C4A77D","light":"#D7BFA0","dark":"#9E825B","contrastText":"#141816"},"secondary":{"main":"#7CB096","light":"#9BC7B0","dark":"#588B72"}}}},"#34627A":{"light":{"palette":{"primary":{"main":"#34627A","light":"#4E8099","dark":"#234659","contrastText":"#FFFFFF"},"secondary":{"main":"#7A6348","light":"#988063","dark":"#5A4732"}}},"dark":{"palette":{"primary":{"main":"#73A9C6","light":"#9AC3DA","dark":"#5286A3","contrastText":"#101613"},"secondary":{"main":"#C4A77D","light":"#D7BFA0","dark":"#9E825B"}}}}}`
	upstreamThemeOptions     = `{"#1976d2":{"light":{"palette":{"primary":{"main":"#1976d2","light":"#42a5f5","dark":"#1565c0"},"secondary":{"main":"#9c27b0","light":"#ba68c8","dark":"#7b1fa2"}}},"dark":{"palette":{"primary":{"main":"#90caf9","light":"#e3f2fd","dark":"#42a5f5"},"secondary":{"main":"#ce93d8","light":"#f3e5f5","dark":"#ab47bc"}}}},"#3f51b5":{"light":{"palette":{"primary":{"main":"#3f51b5"},"secondary":{"main":"#f50057"}}},"dark":{"palette":{"primary":{"main":"#9fa8da"},"secondary":{"main":"#ff4081"}}}}}`
)

var legacyBrandDefaults = map[string]struct{ upstream, previous, current string }{
	"siteName":        {"Cloudreve", previousBrandName, BrandName},
	"siteDes":         {"Cloudreve", previousBrandDescription, BrandDescription},
	"siteTitle":       {"Cloud storage for everyone", previousBrandDescription, BrandDescription},
	"fromName":        {"Cloudreve", previousBrandName, BrandName},
	"site_logo":       {"/static/img/logo.svg", previousBrandAssetPath + "wordmark.png", BrandWordmark},
	"site_logo_light": {"/static/img/logo_light.svg", previousBrandAssetPath + "wordmark-dark.png", BrandWordmarkDark},
	"pwa_small_icon":  {"/static/img/favicon.ico", previousBrandAssetPath + "favicon.ico", BrandSmallIcon},
	"pwa_medium_icon": {"/static/img/logo192.png", previousBrandAssetPath + "icon-192.png", BrandMediumIcon},
	"pwa_large_icon":  {"/static/img/logo512.png", previousBrandAssetPath + "icon-512.png", BrandLargeIcon},
	"defaultTheme":    {"#1976d2", "#1976d2", BrandDefaultTheme},
	"theme_options":   {upstreamThemeOptions, upstreamThemeOptions, BrandThemeOptions},
}

// DisplayBrandSetting projects previous defaults while preserving saved custom values.
func DisplayBrandSetting(key, value string) string {
	if replacement, ok := legacyBrandDefaults[key]; ok && (value == replacement.upstream || value == replacement.previous) {
		return replacement.current
	}
	return value
}
