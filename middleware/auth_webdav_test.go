package middleware

import (
	"net/http"
	"testing"
)

func TestIsWebDAVWriteMethod(t *testing.T) {
	writes := []string{http.MethodDelete, http.MethodPut, "MKCOL", "COPY", "MOVE", "PROPPATCH", "LOCK", "UNLOCK"}
	for _, method := range writes {
		t.Run(method, func(t *testing.T) {
			if !isWebDAVWriteMethod(method) {
				t.Errorf("%s must not be allowed for a read-only WebDAV device", method)
			}
		})
	}

	reads := []string{http.MethodGet, http.MethodHead, http.MethodOptions, "PROPFIND"}
	for _, method := range reads {
		t.Run(method, func(t *testing.T) {
			if isWebDAVWriteMethod(method) {
				t.Errorf("%s must remain available to a read-only WebDAV device", method)
			}
		})
	}
}
