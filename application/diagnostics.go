package application

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"runtime"
	"runtime/pprof"
	"strconv"
	"time"
)

const devCPUProfileMaxSeconds = 30

// startDevDiagnostics is explicitly opt-in. Callers must pass an empty address
// unless developer diagnostics were requested, and must shut down the returned
// server with the application. No handler is installed on DefaultServeMux.
//
// Profiles can perturb allocations, scheduling and GC. Collect them separately
// from timed acceptance samples; /heap?gc=1 explicitly forces a collection.
func startDevDiagnostics(addr string) (*http.Server, error) {
	if addr == "" {
		return nil, nil
	}
	host, port, err := net.SplitHostPort(addr)
	if err != nil || host != "127.0.0.1" {
		return nil, errors.New("developer diagnostics require a literal 127.0.0.1 address")
	}
	n, err := strconv.Atoi(port)
	if err != nil || n <= 1024 || n > 65535 || strconv.Itoa(n) != port {
		return nil, errors.New("developer diagnostics require an explicit port from 1025 to 65535")
	}
	listener, err := net.Listen("tcp4", addr)
	if err != nil {
		return nil, fmt.Errorf("cannot listen for developer diagnostics: %w", err)
	}
	return serveDevDiagnostics(listener, devDiagnosticsHandler()), nil
}

func serveDevDiagnostics(listener net.Listener, handler http.Handler) *http.Server {
	ctx, cancel := context.WithCancel(context.Background())
	server := &http.Server{
		Addr:              listener.Addr().String(),
		Handler:           handler,
		ReadHeaderTimeout: 5 * time.Second,
		IdleTimeout:       30 * time.Second,
		WriteTimeout:      35 * time.Second,
		MaxHeaderBytes:    16 * 1024,
		BaseContext:       func(net.Listener) context.Context { return ctx },
	}
	// Unlike a plain Shutdown, canceling the base context also interrupts the
	// CPU sampling timer, so a profile does not consume the shutdown grace period.
	server.RegisterOnShutdown(cancel)
	go func() {
		defer cancel()
		_ = server.Serve(listener) // Shutdown/Close owns the listener lifecycle.
	}()
	return server
}

func devDiagnosticsHandler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("/runtime", devRuntimeMetrics)
	for _, name := range []string{"heap", "allocs", "goroutine"} {
		name := name
		mux.HandleFunc("/debug/pprof/"+name, func(w http.ResponseWriter, r *http.Request) {
			// Use runtime/pprof rather than net/http/pprof: importing the latter
			// runs an init function that registers handlers globally.
			if r.URL.Query().Get("debug") != "" && r.URL.Query().Get("debug") != "0" {
				http.Error(w, "only binary profiles are available", http.StatusBadRequest)
				return
			}
			if name == "heap" {
				switch r.URL.Query().Get("gc") {
				case "", "0":
				case "1":
					runtime.GC()
				default:
					http.Error(w, "gc must be 0 or 1", http.StatusBadRequest)
					return
				}
			}
			profile := pprof.Lookup(name)
			if profile == nil {
				http.NotFound(w, r)
				return
			}
			w.Header().Set("Content-Type", "application/octet-stream")
			w.Header().Set("Content-Disposition", "attachment; filename="+name+".pb.gz")
			_ = profile.WriteTo(w, 0)
		})
	}
	mux.HandleFunc("/debug/pprof/profile", devCPUProfile)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		if r.Method != http.MethodGet {
			w.Header().Set("Allow", http.MethodGet)
			http.Error(w, "GET required", http.StatusMethodNotAllowed)
			return
		}
		mux.ServeHTTP(w, r)
	})
}

func devRuntimeMetrics(w http.ResponseWriter, _ *http.Request) {
	var mem runtime.MemStats
	runtime.ReadMemStats(&mem)
	// This explicit whitelist intentionally excludes environment, configuration,
	// goroutine stacks, cache/session contents and all application/user objects.
	metrics := struct {
		GoVersion  string            `json:"go_version"`
		Goroutines int               `json:"goroutines"`
		GOMAXPROCS int               `json:"gomaxprocs"`
		NumCPU     int               `json:"num_cpu"`
		Memory     map[string]uint64 `json:"memory"`
		GC         map[string]uint64 `json:"gc"`
	}{
		GoVersion: runtime.Version(), Goroutines: runtime.NumGoroutine(),
		GOMAXPROCS: runtime.GOMAXPROCS(0), NumCPU: runtime.NumCPU(),
		Memory: map[string]uint64{
			"alloc_bytes": mem.Alloc, "total_alloc_bytes": mem.TotalAlloc,
			"sys_bytes": mem.Sys, "heap_alloc_bytes": mem.HeapAlloc,
			"heap_sys_bytes": mem.HeapSys, "heap_inuse_bytes": mem.HeapInuse,
			"heap_idle_bytes": mem.HeapIdle, "heap_released_bytes": mem.HeapReleased,
			"heap_objects": mem.HeapObjects, "stack_inuse_bytes": mem.StackInuse,
			"stack_sys_bytes": mem.StackSys, "mallocs": mem.Mallocs, "frees": mem.Frees,
		},
		GC: map[string]uint64{
			"count": uint64(mem.NumGC), "forced_count": uint64(mem.NumForcedGC),
			"last_gc_unix_nano": mem.LastGC, "pause_total_ns": mem.PauseTotalNs,
			"next_gc_heap_bytes": mem.NextGC,
		},
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(metrics)
}

func devCPUProfile(w http.ResponseWriter, r *http.Request) {
	seconds := 10
	if query := r.URL.Query().Get("seconds"); query != "" {
		n, err := strconv.Atoi(query)
		if err != nil || n < 1 || n > devCPUProfileMaxSeconds || strconv.Itoa(n) != query {
			http.Error(w, "seconds must be an integer from 1 to 30", http.StatusBadRequest)
			return
		}
		seconds = n
	}
	w.Header().Set("Content-Type", "application/octet-stream")
	w.Header().Set("Content-Disposition", "attachment; filename=cpu.pb.gz")
	if err := pprof.StartCPUProfile(w); err != nil {
		http.Error(w, "CPU profiler is already in use", http.StatusServiceUnavailable)
		return
	}
	defer pprof.StopCPUProfile()
	timer := time.NewTimer(time.Duration(seconds) * time.Second)
	defer timer.Stop()
	select {
	case <-timer.C:
	case <-r.Context().Done():
	}
}
