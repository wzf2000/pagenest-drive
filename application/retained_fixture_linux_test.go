//go:build linux && go1.24 && ext_retained_live_fixture

package application

import (
	"context"
	"crypto/tls"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"

	"github.com/wzf2000/pagenest-drive/pkg/conf"
)

type fictitiousFixtureListener struct{ net.Listener }

func (fictitiousFixtureListener) Addr() net.Addr {
	return &net.TCPAddr{IP: net.IPv4(127, 0, 0, 1), Port: 19482}
}

func TestRetainedFixtureAdmissionRejectsUnboundOrSpoofedListener(t *testing.T) {
	for _, invalid := range []net.Listener{nil, (*net.TCPListener)(nil), new(net.TCPListener), fictitiousFixtureListener{}} {
		if _, ok := retainedFixtureListener(invalid); ok {
			t.Fatal("accepted an unbound or simulated fixture listener")
		}
	}
}

func TestRetainedFixtureProxyTransportHasNoImplicitTLSFallback(t *testing.T) {
	system := &conf.System{Mode: conf.MasterMode, Listen: RetainedFixtureListen}
	withoutCert := &conf.SSL{Listen: ":443"}
	tlsOnly := &conf.SSL{Listen: RetainedFixtureListen, CertPath: "fixture.crt", KeyPath: "fixture.key"}
	if !fixtureTransportConfigured(retainedFixtureProxy, system, withoutCert) ||
		!fixtureTransportConfigured(retainedFixtureTLS, system, tlsOnly) ||
		fixtureTransportConfigured(retainedFixtureProxy, system, tlsOnly) ||
		fixtureTransportConfigured(retainedFixtureTLS, system, withoutCert) ||
		fixtureTransportConfigured(0, system, tlsOnly) {
		t.Fatal("fixture transport and certificate configuration were not exclusive")
	}
	system.Listen = "0.0.0.0:19482"
	if fixtureTransportConfigured(retainedFixtureProxy, system, withoutCert) {
		t.Fatal("proxy config admitted a non-loopback listen request")
	}
}

func TestRetainedFixtureProxyIngressAdmitsOnlyCanonicalLoopbackProxyHeaders(t *testing.T) {
	target := "/api/v4/site/config"
	newRequest := func() *http.Request {
		r := httptest.NewRequest(http.MethodGet, target, nil)
		r.RemoteAddr = "127.0.0.1:48160"
		r.Host = RetainedFixtureProxyHost
		r.Header.Set("X-Forwarded-Proto", "https")
		return r
	}
	called := 0
	f := &liveRetainedFixture{transport: retainedFixtureProxy}
	srv := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		called++
		for _, h := range []string{"Forwarded", "X-Forwarded-Host", "X-Forwarded-Port", "X-Forwarded-For", "X-Real-IP"} {
			if r.Header.Get(h) != "" {
				t.Errorf("alternate proxy witness was not removed: %s", h)
			}
		}
		if r.Header.Get("X-Forwarded-Proto") != "https" || r.URL.Path != target {
			t.Error("canonical proxy request lost its origin/path")
		}
		w.WriteHeader(http.StatusAccepted)
	})}
	f.configureTransport(srv)
	r := newRequest()
	for _, h := range []string{"Forwarded", "X-Forwarded-Host", "X-Forwarded-Port", "X-Forwarded-For", "X-Real-IP"} {
		r.Header.Set(h, "discard-this-value")
	}
	w := httptest.NewRecorder()
	srv.Handler.ServeHTTP(w, r)
	if called != 1 || w.Code != http.StatusAccepted || srv.TLSConfig != nil || !srv.DisableGeneralOptionsHandler {
		t.Fatal("the isolated listener did not select strict plaintext proxy mode")
	}
	for _, change := range []func(*http.Request){
		func(r *http.Request) { r.RemoteAddr = "198.51.100.10:48160" },
		func(r *http.Request) { r.RemoteAddr = "127.0.0.1" },
		func(r *http.Request) { r.Host = RetainedFixtureListen },
		func(r *http.Request) { r.Header.Del("X-Forwarded-Proto") },
		func(r *http.Request) { r.Header.Add("X-Forwarded-Proto", "https") },
		func(r *http.Request) { r.Header.Set("X-Forwarded-Proto", "https, http") },
		func(r *http.Request) { r.Header.Set("X-Forwarded-Proto", "http") },
		func(r *http.Request) { r.URL.Scheme = "https" },
		func(r *http.Request) { r.URL.Host = RetainedFixtureProxyHost },
		func(r *http.Request) { r.TLS = &tls.ConnectionState{} },
		func(r *http.Request) { r.Method = http.MethodConnect },
	} {
		r, w := newRequest(), httptest.NewRecorder()
		change(r)
		srv.Handler.ServeHTTP(w, r)
		if called != 1 || w.Code != http.StatusMisdirectedRequest {
			t.Fatal("ambiguous or direct request reached the protected router")
		}
	}
}

func TestRetainedFixtureStoresShapeDoesNotBroadenSQLiteConstructors(t *testing.T) {
	database := conf.Database{
		Type: conf.MariaDB, UnixSocket: true, Host: "/tmp/ext-upload-lifecycle-maria-abcdef123456/fixture.sock",
		Name: "ext_reload_lifecycle_abcdef123456", User: "ext_lfc_abcdef123456", Password: strings.Repeat("a", 64),
	}
	redis := conf.Redis{Network: "unix", Server: "/tmp/ext-upload-reload-stores-fedcba654321/redis/redis.sock",
		DB: "0", User: "default", Password: strings.Repeat("b", 64)}
	if !isolatedFixtureStoresConfigured(&database, &redis) || localFixtureStoresConfigured(&database, &redis) ||
		isolatedFixtureStoresConfigured(&conf.Database{Type: conf.SQLiteDB, DBFile: "/tmp/private/reload.db"}, &conf.Redis{}) ||
		!localFixtureStoresConfigured(&conf.Database{Type: conf.SQLiteDB, DBFile: "/tmp/private/reload.db"}, &conf.Redis{}) {
		t.Fatal("local and explicit private store configurations must be separate")
	}
	for _, change := range []func(*conf.Database, *conf.Redis){
		func(db *conf.Database, _ *conf.Redis) { db.DatabaseURL = "synthetic-dsn" },
		func(db *conf.Database, _ *conf.Redis) { db.UnixSocket = false },
		func(db *conf.Database, _ *conf.Redis) { db.Host = "127.0.0.1:3306" },
		func(db *conf.Database, _ *conf.Redis) { db.Name = "wrong_database" },
		func(db *conf.Database, _ *conf.Redis) { db.User = "ext_lfc_abcdef123457" },
		func(db *conf.Database, _ *conf.Redis) { db.Password = strings.Repeat("A", 64) },
		func(_ *conf.Database, redis *conf.Redis) { redis.Network = "tcp" },
		func(_ *conf.Database, redis *conf.Redis) { redis.Server = "/var/run/redis.sock" },
		func(_ *conf.Database, redis *conf.Redis) { redis.DB = "1" },
		func(_ *conf.Database, redis *conf.Redis) { redis.UseTLS = true },
		func(_ *conf.Database, redis *conf.Redis) { redis.GracefulLockCheckpointID = "unrelated" },
	} {
		db, kv := database, redis
		change(&db, &kv)
		if isolatedFixtureStoresConfigured(&db, &kv) {
			t.Fatal("unsafe or mismatched store configuration was admitted")
		}
	}
	if _, err := NewRetainedFixtureProxyStoresServer(nil, nil, nil, nil, nil); !errors.Is(err, ErrRetainedFixtureAdmission) {
		t.Fatal("store constructor accepted missing trusted attestation")
	}
}

func TestRetainedFixtureDrainOrdersProducersBeforeResourceRelease(t *testing.T) {
	var calls []string
	done := make(chan struct{})
	close(done)
	add := func(name string) error { calls = append(calls, name); return nil }
	err := drainRetainedFixture(context.Background(), func(context.Context) error {
		return add("maintenance joined")
	}, shutdownSteps{
		stopScheduling: func() <-chan struct{} { return done },
		shutdownHTTP: func(context.Context) error {
			return add("http drained")
		},
		shutdownDependencies: func(context.Context) error {
			return add("dependencies drained")
		},
		persist:       func() error { return add("checkpoint") },
		closeDatabase: func() error { return add("release runtime, gate and database") },
	})
	want := []string{"maintenance joined", "http drained", "dependencies drained", "checkpoint", "release runtime, gate and database"}
	if err != nil || !reflect.DeepEqual(calls, want) {
		t.Fatalf("unexpected fixture lifecycle order %v: %v", calls, err)
	}
}

func TestRetainedFixtureUnprovedDrainNeverReleasesResources(t *testing.T) {
	failure := errors.New("simulated drain error")
	for _, phase := range []string{"maintenance", "http", "dependency"} {
		t.Run(phase, func(t *testing.T) {
			done := make(chan struct{})
			close(done)
			var httpCalls, dependencies, persist, release int
			err := drainRetainedFixture(context.Background(), func(context.Context) error {
				if phase == "maintenance" {
					return failure
				}
				return nil
			}, shutdownSteps{
				stopScheduling: func() <-chan struct{} { return done },
				shutdownHTTP: func(context.Context) error {
					httpCalls++
					if phase == "http" {
						return failure
					}
					return nil
				},
				shutdownDependencies: func(context.Context) error {
					dependencies++
					return failure
				},
				persist:       func() error { persist++; return nil },
				closeDatabase: func() error { release++; return nil },
			})
			if !errors.Is(err, failure) || httpCalls != 1 || persist != 0 || release != 0 ||
				phase != "dependency" && dependencies != 0 || phase == "dependency" && dependencies != 1 {
				t.Fatal("unproven shutdown did not stop admission or released live resources")
			}
		})
	}
}

func TestRetainedFixtureShutdownResultRequiresCompletedFixture(t *testing.T) {
	f := &liveRetainedFixture{closed: make(chan struct{})}
	if err := RetainedFixtureShutdownResult(&server{}); !errors.Is(err, ErrRetainedFixtureAdmission) {
		t.Fatal("reported ordinary server as a retained fixture")
	}
	if err := RetainedFixtureShutdownResult(f); !errors.Is(err, ErrRetainedFixtureDrain) {
		t.Fatal("reported incomplete fixture shutdown as clean")
	}
	close(f.closed)
	if err := RetainedFixtureShutdownResult(f); err != nil {
		t.Fatal("reported terminal clean witness as incomplete")
	}
}
