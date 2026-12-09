package middleware

import (
	"bytes"
	"crypto/sha256"
	"fmt"
	"html"
	"io"
	"net/http"
	"os"
	"strings"
	"time"

	"github.com/cloudreve/Cloudreve/v4/application/dependency"
	"github.com/cloudreve/Cloudreve/v4/pkg/util"
	"github.com/gin-gonic/gin"
)

const frontendValidatorMaxBytes = 512 * 1024

// Successive frontend ZIPs can have identical timestamps. Revalidate the
// resources with stable URLs by their contents.
func serveRevalidatingFrontendAsset(w http.ResponseWriter, r *http.Request, fs http.FileSystem, path, contentType string) {
	f, err := fs.Open(path)
	if err != nil {
		if os.IsNotExist(err) {
			http.NotFound(w, r)
		} else {
			http.Error(w, "cannot open frontend asset", http.StatusInternalServerError)
		}
		return
	}
	defer f.Close()

	w.Header().Set("Cache-Control", "public, no-cache")
	w.Header().Del("Last-Modified")
	if contentType != "" {
		w.Header().Set("Content-Type", contentType)
	}
	data, err := io.ReadAll(io.LimitReader(f, frontendValidatorMaxBytes+1))
	if err != nil {
		http.Error(w, "cannot read frontend asset", http.StatusInternalServerError)
		return
	}
	if len(data) <= frontendValidatorMaxBytes {
		w.Header().Set("ETag", fmt.Sprintf(`W/"sha256-%x"`, sha256.Sum256(data)))
		http.ServeContent(w, r, path, time.Time{}, bytes.NewReader(data))
		return
	}
	// A larger local override still works without buffering it in memory.
	if _, err := f.Seek(0, io.SeekStart); err != nil {
		http.Error(w, "cannot read frontend asset", http.StatusInternalServerError)
		return
	}
	http.ServeContent(w, r, path, time.Time{}, f)
}

func revalidatingFrontendAsset(path string) (file, contentType string) {
	switch path {
	case "/favicon.ico", "/static/img/favicon.ico", "/static/img/pagenest-drive/favicon.ico":
		return "/static/img/favicon.ico", "image/x-icon"
	case "/apple-touch-icon.png", "/apple-touch-icon-precomposed.png", "/static/img/logo192.png":
		return "/static/img/logo192.png", "image/png"
	case "/sw.js", "/static/img/logo512.png", "/static/img/logo.svg", "/static/img/logo_light.svg", "/static/img/cloudreve.svg",
		"/static/img/pagenest-drive/icon-192.png", "/static/img/pagenest-drive/icon-512.png",
		"/static/img/pagenest-drive/mark.png", "/static/img/pagenest-drive/wordmark.png", "/static/img/pagenest-drive/wordmark-dark.png":
		return path, ""
	default:
		return "", ""
	}
}

// FrontendFileHandler 前端静态文件处理
func FrontendFileHandler(dep dependency.Dep) gin.HandlerFunc {
	fs := dep.ServerStaticFS()
	l := dep.Logger()

	ignoreFunc := func(c *gin.Context) {
		c.Next()
	}

	if fs == nil {
		return ignoreFunc
	}

	// 读取index.html
	file, err := fs.Open("/index.html")
	if err != nil {
		l.Warning("Static file \"index.html\" does not exist, it might affect the display of the homepage.")
		return ignoreFunc
	}
	defer file.Close()

	fileContentBytes, err := io.ReadAll(file)
	if err != nil {
		l.Warning("Cannot read static file \"index.html\", it might affect the display of the homepage.")
		return ignoreFunc
	}
	fileContent := string(fileContentBytes)

	fileServer := http.FileServer(fs)
	return func(c *gin.Context) {
		path := c.Request.URL.Path

		// Skipping routers handled by backend
		if strings.HasPrefix(path, "/api") ||
			strings.HasPrefix(path, "/dav") ||
			strings.HasPrefix(path, "/f/") ||
			strings.HasPrefix(path, "/s/") ||
			path == "/manifest.json" ||
			path == "/metrics" {
			c.Next()
			return
		}

		if file, contentType := revalidatingFrontendAsset(path); file != "" {
			serveRevalidatingFrontendAsset(c.Writer, c.Request, fs, file, contentType)
			c.Abort()
			return
		}

		// 不存在的路径和index.html均返回index.html
		if (path == "/index.html") || (path == "/") || !fs.Exists("/", path) {
			// 读取、替换站点设置
			settingClient := dep.SettingProvider()
			settings := settingClient.FrontendHTML(c)
			finalHTML := util.Replace(map[string]string{
				"{siteName}":               settings.Name,
				"{siteDes}":                settings.Description,
				"{siteScript}":             settings.Script,
				"{pwa_small_icon}":         html.EscapeString(settings.SmallIcon),
				"{pwa_medium_icon}":        settings.MediumIcon,
				"{apple_touch_icon}":       html.EscapeString(settings.MediumIcon),
				"{apple_app_title}":        html.EscapeString(settings.Name),
				"var(--defaultThemeColor)": settings.DefaultTheme,
			}, fileContent)

			c.Header("Content-Type", "text/html")
			c.Header("Cache-Control", "public, no-cache")
			c.String(200, finalHTML)
			c.Abort()
			return
		}

		if strings.HasPrefix(path, "/locales/") {
			c.Header("Cache-Control", "public, no-cache")
		} else if strings.HasPrefix(path, "/assets/") {
			c.Header("Cache-Control", "public, max-age=31536000")
		}

		// 存在的静态文件
		fileServer.ServeHTTP(c.Writer, c.Request)
		c.Abort()
	}
}
