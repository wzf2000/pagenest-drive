package routers

import (
	"net/http"
	"testing"
)

func TestWebDAVFileResponseGzipScope(t *testing.T) {
	for _, tc := range []struct {
		name   string
		method string
		path   string
		want   bool
	}{
		{"GET DAV root", http.MethodGet, "/dav", true},
		{"HEAD DAV root", http.MethodHead, "/dav", true},
		{"GET DAV trailing slash", http.MethodGet, "/dav/", true},
		{"HEAD DAV trailing slash", http.MethodHead, "/dav/", true},
		{"GET DAV file", http.MethodGet, "/dav/folder/file.txt", true},
		{"HEAD DAV file", http.MethodHead, "/dav/folder/file.txt", true},
		{"GET DAV-like sibling", http.MethodGet, "/davish/file.txt", false},
		{"HEAD DAV-like sibling", http.MethodHead, "/dav.txt", false},
		{"GET uppercase non-DAV path", http.MethodGet, "/Dav/file.txt", false},
		{"GET site root", http.MethodGet, "/", false},
		{"GET static bundle", http.MethodGet, "/static/js/main.abcd.chunk.js", false},
		{"HEAD static asset", http.MethodHead, "/assets/main.js", false},
		{"GET existing API", http.MethodGet, "/api/v4/site/config/basic", false},
		{"HEAD existing API", http.MethodHead, "/api/v4/file/content/id/0/name", false},
		{"POST DAV file", http.MethodPost, "/dav/folder/file.txt", false},
		{"PUT DAV file", http.MethodPut, "/dav/folder/file.txt", false},
		{"PATCH DAV file", http.MethodPatch, "/dav/folder/file.txt", false},
		{"DELETE DAV file", http.MethodDelete, "/dav/folder/file.txt", false},
		{"OPTIONS DAV root", http.MethodOptions, "/dav", false},
		{"PROPFIND DAV root", "PROPFIND", "/dav/", false},
		{"PROPFIND DAV file", "PROPFIND", "/dav/folder/file.txt", false},
		{"PROPPATCH DAV file", "PROPPATCH", "/dav/folder/file.txt", false},
		{"MKCOL DAV folder", "MKCOL", "/dav/folder/", false},
		{"COPY DAV file", "COPY", "/dav/folder/file.txt", false},
		{"MOVE DAV file", "MOVE", "/dav/folder/file.txt", false},
		{"LOCK DAV file", "LOCK", "/dav/folder/file.txt", false},
		{"UNLOCK DAV file", "UNLOCK", "/dav/folder/file.txt", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := bypassWebDAVFileResponseGzip(tc.method, tc.path); got != tc.want {
				t.Fatalf("bypass for %s %q = %t, want %t", tc.method, tc.path, got, tc.want)
			}
		})
	}
}
