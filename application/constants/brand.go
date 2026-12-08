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
}

// DisplayBrandSetting projects previous defaults while preserving saved custom values.
func DisplayBrandSetting(key, value string) string {
	if replacement, ok := legacyBrandDefaults[key]; ok && (value == replacement.upstream || value == replacement.previous) {
		return replacement.current
	}
	return value
}
