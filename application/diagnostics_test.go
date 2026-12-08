package application

import (
	"context"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"runtime"
	"strings"
	"testing"
	"time"
)

func TestDevDiagnosticsDisabledAndLoopbackValidation(t *testing.T) {
	server, err := startDevDiagnostics("")
	if err != nil || server != nil {
		t.Fatalf("empty address must be disabled: server=%v error=%v", server, err)
	}
	for _, addr := range []string{
		"localhost:19764", "0.0.0.0:19764", "[::1]:19764", "127.0.0.2:19764",
		"192.0.2.1:19764", "127.0.0.1:0", "127.0.0.1:1024", "127.0.0.1:65536",
		"127.0.0.1:-1", "127.0.0.1:019764", "127.0.0.1:+19764", " ", ":19764",
	} {
		t.Run(addr, func(t *testing.T) {
			server, err := startDevDiagnostics(addr)
			if server != nil {
				server.Close()
			}
			if err == nil || server != nil {
				t.Fatal("invalid address must fail without starting a server")
			}
		})
	}
}

func TestDevDiagnosticsRuntimeWhitelistAndGlobalMux(t *testing.T) {
	global := http.DefaultServeMux
	paths := []string{"/runtime", "/debug/pprof/heap", "/debug/pprof/allocs", "/debug/pprof/goroutine", "/debug/pprof/profile"}
	before := map[string]string{}
	for _, path := range paths {
		_, before[path] = global.Handler(httptest.NewRequest(http.MethodGet, path, nil))
	}
	handler := devDiagnosticsHandler()
	recorder := httptest.NewRecorder()
	handler.ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, "/runtime", nil))
	if recorder.Code != http.StatusOK || recorder.Header().Get("Cache-Control") != "no-store" {
		t.Fatal("runtime metrics must be available and noncacheable")
	}
	var result map[string]any
	if err := json.Unmarshal(recorder.Body.Bytes(), &result); err != nil {
		t.Fatal(err)
	}
	if len(result) != 6 || result["go_version"] != runtime.Version() || result["goroutines"].(float64) < 1 {
		t.Fatalf("unexpected runtime field set: %v", result)
	}
	for _, name := range []string{"go_version", "goroutines", "gomaxprocs", "num_cpu", "memory", "gc"} {
		if _, ok := result[name]; !ok {
			t.Errorf("missing whitelisted field %s", name)
		}
	}
	mem := result["memory"].(map[string]any)
	if mem["heap_alloc_bytes"].(float64) < 1 || mem["heap_inuse_bytes"].(float64) < 1 || len(mem) != 13 {
		t.Fatal("expected explicit memory counters")
	}
	if global != http.DefaultServeMux {
		t.Fatal("diagnostics must not replace DefaultServeMux")
	}
	for _, path := range paths {
		_, after := global.Handler(httptest.NewRequest(http.MethodGet, path, nil))
		if after != before[path] {
			t.Fatalf("diagnostics modified global route %s", path)
		}
	}
}

func TestDevDiagnosticsProfileFormatsAndRequestBounds(t *testing.T) {
	handler := devDiagnosticsHandler()
	for _, name := range []string{"heap", "allocs", "goroutine"} {
		t.Run(name, func(t *testing.T) {
			r := httptest.NewRecorder()
			handler.ServeHTTP(r, httptest.NewRequest(http.MethodGet, "/debug/pprof/"+name, nil))
			body := r.Body.Bytes()
			if r.Code != http.StatusOK || len(body) < 16 || body[0] != 0x1f || body[1] != 0x8b || r.Header().Get("Content-Type") != "application/octet-stream" {
				t.Fatal("expected standard gzip-compressed pprof profile")
			}
		})
	}
	for _, query := range []string{"0", "31", "-1", "1.5", "abc", "01", "+1"} {
		r := httptest.NewRecorder()
		handler.ServeHTTP(r, httptest.NewRequest(http.MethodGet, "/debug/pprof/profile?seconds="+query, nil))
		if r.Code != http.StatusBadRequest {
			t.Errorf("invalid profile duration %q must not start profiling", query)
		}
	}
	for _, path := range []string{"/debug/pprof/heap?gc=2", "/debug/pprof/goroutine?debug=2", "/debug/pprof/heap?debug=1"} {
		r := httptest.NewRecorder()
		handler.ServeHTTP(r, httptest.NewRequest(http.MethodGet, path, nil))
		if r.Code != http.StatusBadRequest {
			t.Errorf("invalid or raw debug profile request must fail: %s", path)
		}
	}
	r := httptest.NewRecorder()
	handler.ServeHTTP(r, httptest.NewRequest(http.MethodPost, "/runtime", strings.NewReader("ignored")))
	if r.Code != http.StatusMethodNotAllowed || r.Header().Get("Allow") != http.MethodGet {
		t.Fatal("non-GET diagnostics must be rejected")
	}
	r = httptest.NewRecorder()
	handler.ServeHTTP(r, httptest.NewRequest(http.MethodGet, "/config", nil))
	if r.Code != http.StatusNotFound {
		t.Fatal("only explicit whitelisted routes may be served")
	}
}

func TestDevDiagnosticsListenerAndShutdown(t *testing.T) {
	server := startTestDiagnostics(t)
	client := &http.Client{Timeout: 2 * time.Second}
	defer client.CloseIdleConnections()
	response, err := client.Get("http://" + server.Addr + "/runtime")
	if err != nil {
		t.Fatal(err)
	}
	_, _ = io.Copy(io.Discard, response.Body)
	response.Body.Close()
	if response.StatusCode != http.StatusOK || !strings.HasPrefix(server.Addr, "127.0.0.1:") {
		t.Fatal("diagnostics must serve only its loopback listener")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	if err := server.Shutdown(ctx); err != nil {
		t.Fatal(err)
	}
	if r, err := client.Get("http://" + server.Addr + "/runtime"); err == nil {
		r.Body.Close()
		t.Fatal("shut down diagnostics must not remain accessible")
	}
}

func TestDevDiagnosticsCPUProfileCanceledByShutdown(t *testing.T) {
	client := &http.Client{Timeout: 3 * time.Second}
	defer client.CloseIdleConnections()
	requestStarted := make(chan struct{})
	base := devDiagnosticsHandler()
	// Observe admission without guessing a sleep duration or waiting 30 seconds.
	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/debug/pprof/profile" {
			close(requestStarted)
		}
		base.ServeHTTP(w, r)
	})
	listener, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	server := serveDevDiagnostics(listener, handler)
	t.Cleanup(func() { server.Close() })
	finished := make(chan error, 1)
	go func() {
		r, err := client.Get("http://" + server.Addr + "/debug/pprof/profile?seconds=30")
		if err == nil {
			_, err = io.Copy(io.Discard, r.Body)
			r.Body.Close()
			if r.StatusCode != http.StatusOK {
				err = io.ErrUnexpectedEOF
			}
		}
		finished <- err
	}()
	select {
	case <-requestStarted:
	case <-time.After(2 * time.Second):
		t.Fatal("profiling request was not admitted")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	if err := server.Shutdown(ctx); err != nil {
		t.Fatal("shutdown must cancel the CPU profile rather than await its timer:", err)
	}
	select {
	case err := <-finished:
		if err != nil {
			t.Fatal(err)
		}
	case <-ctx.Done():
		t.Fatal("profile did not stop with the server")
	}
}

func startTestDiagnostics(t *testing.T) *http.Server {
	t.Helper()
	for i := 0; i < 5; i++ {
		// The public API rejects port zero. Reserve then release an ephemeral
		// loopback port, retrying only the unavoidable listen-race on that port.
		listener, err := net.Listen("tcp4", "127.0.0.1:0")
		if err != nil {
			t.Fatal(err)
		}
		addr := listener.Addr().String()
		listener.Close()
		server, err := startDevDiagnostics(addr)
		if err == nil {
			t.Cleanup(func() { server.Close() })
			return server
		}
	}
	t.Fatal("could not bind an available ephemeral loopback diagnostics port")
	return nil
}
