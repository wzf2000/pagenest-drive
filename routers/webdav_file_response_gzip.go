package routers

import (
	"net/http"
	"strings"
)

// Keep WebDAV file GET and HEAD on the same uncompressed representation.
// The legacy gzip middleware otherwise closes an empty gzip stream on HEAD,
// allowing the framing size to replace the entity's Content-Length.
func bypassWebDAVFileResponseGzip(method, path string) bool {
	if method != http.MethodGet && method != http.MethodHead {
		return false
	}
	return path == "/dav" || strings.HasPrefix(path, "/dav/")
}
