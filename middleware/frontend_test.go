package middleware

import (
	"context"
	"html"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"github.com/cloudreve/Cloudreve/v4/application/dependency"
	"github.com/cloudreve/Cloudreve/v4/application/statics"
	"github.com/cloudreve/Cloudreve/v4/pkg/logging"
	"github.com/cloudreve/Cloudreve/v4/pkg/setting"
	"github.com/cloudreve/Cloudreve/v4/pkg/util"
	"github.com/gin-contrib/static"
	"github.com/gin-gonic/gin"
)

const frontendTestIndex = `<html><head><title>{siteName}</title><meta name="description" content="{siteDes}"><link href="{pwa_small_icon}"><link href="{pwa_medium_icon}"><style>body{color:var(--defaultThemeColor)}</style></head><body>{siteScript}</body></html>`

type frontendTestSettings struct {
	setting.Provider
	values setting.FrontendHTML
	calls  int
}

func (s *frontendTestSettings) FrontendHTML(context.Context) *setting.FrontendHTML {
	s.calls++
	value := s.values
	return &value
}

type frontendTestDep struct {
	dependency.Dep
	files    static.ServeFileSystem
	settings setting.Provider
}

func (d *frontendTestDep) ServerStaticFS() static.ServeFileSystem { return d.files }
func (d *frontendTestDep) SettingProvider() setting.Provider      { return d.settings }
func (d *frontendTestDep) Logger() logging.Logger {
	return logging.NewConsoleLogger(logging.LevelError)
}

func frontendTestFS() static.ServeFileSystem {
	return &statics.GinFS{FS: http.FS(fstest.MapFS{
		"index.html":      &fstest.MapFile{Data: []byte(frontendTestIndex)},
		"assets/app.js":   &fstest.MapFile{Data: []byte("synthetic asset bytes")},
		"locales/en.json": &fstest.MapFile{Data: []byte(`{"title":"synthetic"}`)},
		"sw.js":           &fstest.MapFile{Data: []byte("synthetic service worker")},
		"existing.txt":    &fstest.MapFile{Data: []byte("existing static file")},
	})}
}

func frontendTestValues() setting.FrontendHTML {
	return setting.FrontendHTML{
		Name: "测试 <Site> & 100%", Description: `Raw "description" & 中文`,
		Script:    `<script>window.synthetic="<raw>&";</script>`,
		SmallIcon: "/small.svg?x=1&y=2", MediumIcon: "/medium.svg", DefaultTheme: "#123abc",
	}
}

func frontendTestLegacyHTML(values setting.FrontendHTML) string {
	// Keep the legacy projection while escaping the favicon link attribute.
	return util.Replace(map[string]string{
		"{siteName}": values.Name, "{siteDes}": values.Description, "{siteScript}": values.Script,
		"{pwa_small_icon}": html.EscapeString(values.SmallIcon), "{pwa_medium_icon}": values.MediumIcon,
		"var(--defaultThemeColor)": values.DefaultTheme,
	}, frontendTestIndex)
}

func TestFrontendBrandIconAliasesServeImagesAndRevalidate(t *testing.T) {
	stamp := time.Date(2026, time.November, 15, 12, 0, 0, 0, time.UTC)
	routerFor := func(icon string) *gin.Engine {
		files := &statics.GinFS{FS: http.FS(fstest.MapFS{
			"index.html":             &fstest.MapFile{Data: []byte(frontendTestIndex)},
			"static/img/favicon.ico": &fstest.MapFile{Data: []byte(icon), ModTime: stamp},
			"static/img/logo192.png": &fstest.MapFile{Data: []byte("touch-icon"), ModTime: stamp},
		})}
		router, _ := frontendTestRouter(files, &frontendTestSettings{values: frontendTestValues()})
		return router
	}
	old, updated := routerFor("legacy-icon"), routerFor("current-icon")
	legacy := httptest.NewRecorder()
	old.ServeHTTP(legacy, httptest.NewRequest(http.MethodGet, "/favicon.ico", nil))
	for _, path := range []string{"/favicon.ico", "/static/img/favicon.ico", "/static/img/pagenest-drive/favicon.ico"} {
		request := httptest.NewRequest(http.MethodGet, path, nil)
		request.Header.Set("If-None-Match", legacy.Header().Get("ETag"))
		request.Header.Set("If-Modified-Since", stamp.Format(http.TimeFormat))
		response := httptest.NewRecorder()
		updated.ServeHTTP(response, request)
		if response.Code != http.StatusOK || response.Body.String() != "current-icon" ||
			response.Header().Get("Content-Type") != "image/x-icon" ||
			response.Header().Get("Cache-Control") != "public, no-cache" ||
			response.Header().Get("ETag") == legacy.Header().Get("ETag") {
			t.Fatalf("favicon alias %q did not return the replacement image: %d %v", path, response.Code, response.Header())
		}
	}
	for _, path := range []string{"/apple-touch-icon.png", "/apple-touch-icon-precomposed.png"} {
		response := httptest.NewRecorder()
		updated.ServeHTTP(response, httptest.NewRequest(http.MethodGet, path, nil))
		if response.Code != http.StatusOK || response.Body.String() != "touch-icon" || response.Header().Get("Content-Type") != "image/png" {
			t.Fatalf("Apple touch icon alias %q did not return the image", path)
		}
	}
}

func frontendTestRouter(files static.ServeFileSystem, settings setting.Provider) (*gin.Engine, *int) {
	gin.SetMode(gin.TestMode)
	router := gin.New()
	next := new(int)
	router.Use(FrontendFileHandler(&frontendTestDep{files: files, settings: settings}))
	router.NoRoute(func(c *gin.Context) {
		*next = *next + 1
		c.Header("X-Synthetic-Next", "true")
		c.String(http.StatusTeapot, "synthetic next handler")
	})
	return router, next
}

func TestFrontendHTMLShellMatchesLegacyAndRemainsUnauthenticated(t *testing.T) {
	settings := &frontendTestSettings{values: frontendTestValues()}
	router, next := frontendTestRouter(frontendTestFS(), settings)
	for _, path := range []string{"/", "/index.html", "/nested/spa/page"} {
		for _, host := range []string{"primary.example.test", "alias.example.test:8443", "unlisted.example.test"} {
			t.Run(path+"/"+host, func(t *testing.T) {
				before := settings.calls
				request := httptest.NewRequest(http.MethodGet, "http://"+host+path, nil)
				request.Header.Set("Authorization", "Bearer synthetic-invalid-jwt")
				request.Header.Set("Cookie", "cloudreve-session=synthetic-invalid-cookie")
				request.Header.Set("X-Forwarded-Host", "different.example.test")
				response := httptest.NewRecorder()
				router.ServeHTTP(response, request)
				if response.Code != http.StatusOK || response.Body.String() != frontendTestLegacyHTML(settings.values) {
					t.Fatalf("HTML/status changed: status=%d body=%q", response.Code, response.Body.String())
				}
				if response.Header().Get("Content-Type") != "text/html" || response.Header().Get("Cache-Control") != "public, no-cache" || response.Header().Get("X-Synthetic-Next") != "" {
					t.Fatalf("shell headers changed: %v", response.Header())
				}
				if settings.calls != before+1 || *next != 0 {
					t.Fatal("one fresh HTML projection must serve the shell without entering later middleware")
				}
			})
		}
	}
}

func TestFrontendHTMLChangesAppearOnTheNextRequest(t *testing.T) {
	settings := &frontendTestSettings{values: frontendTestValues()}
	router, next := frontendTestRouter(frontendTestFS(), settings)
	for _, name := range []string{"first name", "updated name", ""} {
		settings.values.Name, settings.values.Script = name, ""
		response := httptest.NewRecorder()
		router.ServeHTTP(response, httptest.NewRequest(http.MethodGet, "/", nil))
		if response.Code != http.StatusOK || response.Body.String() != frontendTestLegacyHTML(settings.values) {
			t.Fatal("rendered HTML must not be cached across requests or discard explicit empty settings")
		}
	}
	if settings.calls != 3 || *next != 0 {
		t.Fatal("each shell response must request its fresh projection")
	}
}

func TestFrontendHTMLKeepsBackendRouteExclusions(t *testing.T) {
	settings := &frontendTestSettings{values: frontendTestValues()}
	router, next := frontendTestRouter(frontendTestFS(), settings)
	paths := []string{"/api/v4/site/config/basic", "/api-unknown", "/dav", "/dav-unknown", "/f/synthetic/file", "/s/synthetic", "/manifest.json"}
	for _, path := range paths {
		response := httptest.NewRecorder()
		router.ServeHTTP(response, httptest.NewRequest(http.MethodGet, path, nil))
		if response.Code != http.StatusTeapot || response.Header().Get("X-Synthetic-Next") != "true" {
			t.Fatalf("backend route %q was intercepted by the HTML projection", path)
		}
	}
	if settings.calls != 0 || *next != len(paths) {
		t.Fatal("backend routes must not read the HTML projection")
	}
}

func TestFrontendHTMLKeepsExistingStaticBytesAndCacheHeaders(t *testing.T) {
	settings := &frontendTestSettings{values: frontendTestValues()}
	router, next := frontendTestRouter(frontendTestFS(), settings)
	for _, item := range []struct{ path, body, cache string }{
		{"/assets/app.js", "synthetic asset bytes", "public, max-age=31536000"},
		{"/locales/en.json", `{"title":"synthetic"}`, "public, no-cache"},
		{"/sw.js", "synthetic service worker", "public, no-cache"},
		{"/existing.txt", "existing static file", ""},
	} {
		response := httptest.NewRecorder()
		router.ServeHTTP(response, httptest.NewRequest(http.MethodGet, item.path, nil))
		if response.Code != http.StatusOK || response.Body.String() != item.body || response.Header().Get("Cache-Control") != item.cache {
			t.Fatalf("static file %q changed: status=%d body=%q cache=%q", item.path, response.Code, response.Body.String(), response.Header().Get("Cache-Control"))
		}
	}
	if settings.calls != 0 || *next != 0 {
		t.Fatal("existing static files must remain on their original file server path")
	}
}

func TestFrontendWorkerRevalidatesByContentAcrossSameTimestampReleases(t *testing.T) {
	stamp := time.Date(2025, time.July, 15, 6, 11, 42, 0, time.UTC)
	oldBody, newBody := "self.version = 'A';", "self.version = 'B';"
	routerFor := func(body string) *gin.Engine {
		files := &statics.GinFS{FS: http.FS(fstest.MapFS{
			"index.html":    &fstest.MapFile{Data: []byte(frontendTestIndex)},
			"sw.js":         &fstest.MapFile{Data: []byte(body), ModTime: stamp},
			"assets/app.js": &fstest.MapFile{Data: []byte("ordinary asset"), ModTime: stamp},
		})}
		router, _ := frontendTestRouter(files, &frontendTestSettings{values: frontendTestValues()})
		return router
	}
	get := func(router *gin.Engine, method, path, tag string, withOldTimestamp bool) *httptest.ResponseRecorder {
		req := httptest.NewRequest(method, path, nil)
		if withOldTimestamp {
			req.Header.Set("If-Modified-Since", stamp.Format(http.TimeFormat))
		}
		if tag != "" {
			req.Header.Set("If-None-Match", tag)
		}
		res := httptest.NewRecorder()
		router.ServeHTTP(res, req)
		return res
	}

	old := get(routerFor(oldBody), http.MethodGet, "/sw.js", "", false)
	successor := routerFor(newBody)
	oldTag := old.Header().Get("ETag")
	conditional := get(successor, http.MethodGet, "/sw.js", "", true)
	newTag := conditional.Header().Get("ETag")
	if old.Code != http.StatusOK || old.Body.String() != oldBody || !strings.HasPrefix(oldTag, `W/"sha256-`) ||
		!strings.HasPrefix(newTag, `W/"sha256-`) || oldTag == newTag || conditional.Code != http.StatusOK ||
		conditional.Body.String() != newBody || conditional.Header().Get("Last-Modified") != "" ||
		conditional.Header().Get("Cache-Control") != "public, no-cache" {
		t.Fatal("same build time cannot suppress a changed worker")
	}
	stale := get(successor, http.MethodGet, "/sw.js", oldTag, true)
	if stale.Code != http.StatusOK || stale.Body.String() != newBody || stale.Header().Get("ETag") != newTag {
		t.Fatal("stale worker ETag must receive current bytes")
	}
	for _, method := range []string{http.MethodGet, http.MethodHead} {
		current := get(successor, method, "/sw.js", newTag, false)
		if current.Code != http.StatusNotModified || current.Body.Len() != 0 || current.Header().Get("ETag") != newTag {
			t.Fatal("unchanged worker must revalidate with 304 and no body")
		}
	}
	asset := get(successor, http.MethodGet, "/assets/app.js", "", true)
	if asset.Code != http.StatusNotModified || asset.Header().Get("Last-Modified") != stamp.Format(http.TimeFormat) ||
		asset.Header().Get("Cache-Control") != "public, max-age=31536000" {
		t.Fatal("ordinary asset cache validators changed")
	}
}

func TestFrontendWorkerLargeOverrideKeepsBytesWithoutTimestamp(t *testing.T) {
	data := strings.Repeat("a", frontendValidatorMaxBytes+1)
	files := &statics.GinFS{FS: http.FS(fstest.MapFS{
		"index.html": &fstest.MapFile{Data: []byte(frontendTestIndex)},
		"sw.js":      &fstest.MapFile{Data: []byte(data), ModTime: time.Unix(1000, 0)},
	})}
	router, _ := frontendTestRouter(files, &frontendTestSettings{values: frontendTestValues()})
	request := httptest.NewRequest(http.MethodGet, "/sw.js", nil)
	request.Header.Set("If-Modified-Since", time.Unix(1000, 0).UTC().Format(http.TimeFormat))
	response := httptest.NewRecorder()
	router.ServeHTTP(response, request)
	if response.Code != http.StatusOK || response.Body.String() != data || response.Header().Get("Last-Modified") != "" ||
		response.Header().Get("ETag") != "" || response.Header().Get("Cache-Control") != "public, no-cache" {
		t.Fatal("oversize local worker must stream without an obsolete timestamp")
	}
}

func TestFrontendHTMLUnavailableStaticFSStillContinues(t *testing.T) {
	for _, files := range []static.ServeFileSystem{nil, &statics.GinFS{FS: http.FS(fstest.MapFS{})}} {
		settings := &frontendTestSettings{values: frontendTestValues()}
		router, next := frontendTestRouter(files, settings)
		response := httptest.NewRecorder()
		router.ServeHTTP(response, httptest.NewRequest(http.MethodGet, "/", nil))
		if response.Code != http.StatusTeapot || *next != 1 || settings.calls != 0 {
			t.Fatal("missing static filesystem/index must retain the existing continue behavior")
		}
	}
}
