//go:build linux && go1.24

package routers

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"reflect"
	"testing"

	"github.com/wzf2000/pagenest-drive/application/dependency"
	"github.com/wzf2000/pagenest-drive/ent"
	"github.com/wzf2000/pagenest-drive/inventory"
	"github.com/wzf2000/pagenest-drive/pkg/filemanager/manager"
	"github.com/wzf2000/pagenest-drive/pkg/serializer"
	"github.com/gin-gonic/gin"
)

type unboundRetainedRouterDep struct{ dependency.Dep }

func TestReloadRetentionRouterRefusesLegacyAndUnboundRuntime(t *testing.T) {
	dep := &unboundRetainedRouterDep{}
	for _, inherited := range []string{"", "/not-an-explicit-retained-runtime"} {
		t.Setenv(reloadRootEnvironment, inherited)
		if router, err := InitRetainedRouter(dep, &manager.ReloadRuntime{}); router != nil || !errors.Is(err, ErrRetainedRouterUnavailable) {
			t.Fatalf("inherited legacy configuration admitted: %v", err)
		}
	}
	if err := os.Unsetenv(reloadRootEnvironment); err != nil {
		t.Fatal(err)
	}
	if router, err := InitRetainedRouter(dep, &manager.ReloadRuntime{}); router != nil || !errors.Is(err, ErrRetainedRouterUnavailable) {
		t.Fatalf("unbound runtime admitted: %v", err)
	}
	if router, err := InitRetainedRouter(nil, nil); router != nil || !errors.Is(err, ErrRetainedRouterUnavailable) {
		t.Fatalf("nil runtime/dependency admitted: %v", err)
	}
	stock := gin.New()
	registerEXTReloadUpload(nil, stock.Group("/api/v4/file"))
	if routes := stock.Routes(); len(routes) != 0 {
		t.Fatalf("default-off stock registrar changed: %v", routes)
	}
}

// Exercise the concrete shared registrar and its authenticated HTTP responses
// without a network listener or database. Runtime association admission is
// tested separately; no operation that reads a DB or file is admitted here.
func TestReloadRetentionRouterExplicitRegistrarKeepsWireAndFailsClosed(t *testing.T) {
	r := gin.New()
	r.ContextWithFallback = true
	ready, checks := true, 0
	retainedRouterRegistrar(&manager.ReloadRuntime{}, func() bool {
		checks++
		return ready
	})(r.Group("/api/v4/file"))
	want := map[string]bool{
		"GET /api/v4/file/upload-reload/capability":               true,
		"PUT /api/v4/file/upload-reload":                          true,
		"POST /api/v4/file/upload-reload/:sessionId/chunk/:index": true,
		"POST /api/v4/file/upload-reload/:sessionId/reopen":       true,
		"DELETE /api/v4/file/upload-reload/:sessionId":            true,
	}
	got := make(map[string]bool)
	for _, route := range r.Routes() {
		got[route.Method+" "+route.Path] = true
	}
	if len(r.Routes()) != len(want) || !reflect.DeepEqual(got, want) {
		t.Fatalf("retained group does not share the exact five protocol routes: %v", got)
	}
	type response struct {
		Code int
		Data struct{ Schema string }
	}
	call := func(authenticated bool) (response, http.Header) {
		t.Helper()
		req := httptest.NewRequest(http.MethodGet, "/api/v4/file/upload-reload/capability", nil)
		if authenticated {
			req = req.WithContext(context.WithValue(req.Context(), inventory.UserCtx{}, &ent.User{ID: 17}))
		}
		out := httptest.NewRecorder()
		r.ServeHTTP(out, req)
		var result response
		if out.Code != http.StatusOK || json.Unmarshal(out.Body.Bytes(), &result) != nil {
			t.Fatalf("unexpected protocol frame: HTTP %d", out.Code)
		}
		return result, out.Header()
	}
	if reply, _ := call(false); reply.Code != serializer.CodeCheckLogin || reply.Data.Schema != "" || checks != 0 {
		t.Fatalf("anonymous request reached retained readiness/handler: %+v", reply)
	}
	if reply, headers := call(true); reply.Code != 0 || reply.Data.Schema != "ext-upload-reload-capability/v2" ||
		headers.Get("Cache-Control") != "no-store" || checks != 1 {
		t.Fatalf("live retained capability frame differs: %+v %v", reply, headers)
	}
	ready = false
	if reply, headers := call(true); reply.Code != serializer.CodeUploadSessionExpired || reply.Data.Schema != "" ||
		headers.Get("Cache-Control") != "no-store" || checks != 2 {
		t.Fatalf("lost runtime did not fail closed: %+v %v", reply, headers)
	}
}
