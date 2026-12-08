//go:build linux && go1.24 && ext_retained_live_fixture

package application

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"sync/atomic"
	"syscall"
	"time"

	"github.com/cloudreve/Cloudreve/v4/application/dependency"
	"github.com/cloudreve/Cloudreve/v4/pkg/cache"
	"github.com/cloudreve/Cloudreve/v4/pkg/conf"
	"github.com/cloudreve/Cloudreve/v4/pkg/filemanager/manager"
	"github.com/cloudreve/Cloudreve/v4/pkg/util"
	"github.com/cloudreve/Cloudreve/v4/routers"
	"github.com/gin-gonic/gin"
)

const (
	RetainedFixtureListen      = "127.0.0.1:19482"
	RetainedFixtureProxyHost   = "127.0.0.1:19483"
	retainedFixturePort        = 19482
	retainedFixtureCadence     = time.Second
	retainedFixtureShutdownCap = 15 * time.Second
	retainedFixtureCaptureEnv  = "EXT_DEV_DIAGNOSTICS"
	retainedFixtureAttestCap   = 4 * time.Second
)

var (
	ErrRetainedFixtureAdmission = errors.New("private retained fixture was not admitted")
	ErrRetainedFixtureDrain     = errors.New("private retained fixture shutdown is unverified")
	fixtureMariaSocket          = regexp.MustCompile(`^/tmp/ext-upload-lifecycle-maria-([a-f0-9]{12})/fixture\.sock$`)
	fixtureRedisSocket          = regexp.MustCompile(`^/tmp/ext-upload-reload-stores-[a-f0-9]{12}/redis/redis\.sock$`)
	fixtureStorePassword        = regexp.MustCompile(`^[a-f0-9]{64}$`)
)

type retainedFixtureTransport uint8

const (
	retainedFixtureTLS retainedFixtureTransport = iota + 1
	retainedFixtureProxy
)

type liveRetainedFixture struct {
	*server
	runtime     *manager.ReloadRuntime
	gate        io.Closer
	listener    *net.TCPListener
	transport   retainedFixtureTransport
	certificate tls.Certificate
	shutdownCap time.Duration
	started     atomic.Bool
	attest      func(context.Context, dependency.Dep) error

	schedule       *manager.ReloadRetentionSchedule
	scheduleCancel context.CancelFunc
	scheduleDone   chan struct{}
	closed         chan struct{}
	closeErr       error // publication through closed
}

func usableFixtureCapability(v any) bool {
	if v == nil {
		return false
	}
	switch value := reflect.ValueOf(v); value.Kind() {
	case reflect.Pointer, reflect.Interface, reflect.Func, reflect.Map, reflect.Slice, reflect.Chan:
		return !value.IsNil()
	default:
		return true
	}
}

func retainedFixtureListener(listener net.Listener) (*net.TCPListener, bool) {
	tcp, ok := listener.(*net.TCPListener)
	if !ok || tcp == nil {
		return nil, false
	}
	raw, err := tcp.SyscallConn()
	if err != nil {
		return nil, false
	}
	var listening bool
	if err := raw.Control(func(fd uintptr) {
		status, err := syscall.GetsockoptInt(int(fd), syscall.SOL_SOCKET, syscall.SO_ACCEPTCONN)
		if err != nil || status != 1 {
			return
		}
		bound, err := syscall.Getsockname(int(fd))
		ipv4, ok := bound.(*syscall.SockaddrInet4)
		listening = err == nil && ok && ipv4.Addr == [4]byte{127, 0, 0, 1} && ipv4.Port == retainedFixturePort
	}); err != nil || !listening {
		return nil, false
	}
	addr, ok := tcp.Addr().(*net.TCPAddr)
	if !ok || addr == nil || addr.String() != RetainedFixtureListen || addr.Zone != "" {
		return nil, false
	}
	return tcp, true
}

// NewRetainedFixtureServer is compiled only into the dedicated private
// fixture. The caller must already have installed the local namespace
// gate and armed its exact runtime on the same dependency and private DB
// before calling. It transfers ownership of the already-bound listener,
// runtime, gate and dependency shutdown only on success. Start blocks;
// Close always runs at most once and callers must check the drain result.
func NewRetainedFixtureServer(dep dependency.Dep, runtime *manager.ReloadRuntime, gate io.Closer, listener net.Listener) (Server, error) {
	return newRetainedFixtureServer(dep, runtime, gate, listener, retainedFixtureTLS, nil)
}

// NewRetainedFixtureProxyServer is the explicit plaintext upstream of this
// private fixture's separately bound loopback TLS reverse proxy. It uses the
// same lifecycle as NewRetainedFixtureServer; it never starts another
// listener, opens a public binding, or falls back from failed TLS setup.
func NewRetainedFixtureProxyServer(dep dependency.Dep, runtime *manager.ReloadRuntime, gate io.Closer, listener net.Listener) (Server, error) {
	return newRetainedFixtureServer(dep, runtime, gate, listener, retainedFixtureProxy, nil)
}

// NewRetainedFixtureProxyStoresServer admits the separate, disposable
// Unix-socket MariaDB+Redis fixture only. The trusted launcher must verify
// both stores before stock bootstrap and attest the same sealed backend
// descriptor, sockets and typed dependency again at this composition seam.
func NewRetainedFixtureProxyStoresServer(dep dependency.Dep, runtime *manager.ReloadRuntime, gate io.Closer,
	listener net.Listener, attest func(context.Context, dependency.Dep) error) (Server, error) {
	if attest == nil {
		return nil, ErrRetainedFixtureAdmission
	}
	return newRetainedFixtureServer(dep, runtime, gate, listener, retainedFixtureProxy, attest)
}

func fixtureTransportConfigured(transport retainedFixtureTransport, system *conf.System, ssl *conf.SSL) bool {
	if system == nil || system.Mode != conf.MasterMode || ssl == nil {
		return false
	}
	switch transport {
	case retainedFixtureTLS:
		return ssl.Listen == RetainedFixtureListen && ssl.CertPath != "" && ssl.KeyPath != ""
	case retainedFixtureProxy:
		// SSL.Listen can retain the unused stock default; TLS must be
		// terminated by the private proxy, not configured here.
		return system.Listen == RetainedFixtureListen && ssl.CertPath == "" && ssl.KeyPath == ""
	default:
		return false
	}
}

func localFixtureStoresConfigured(db *conf.Database, redis *conf.Redis) bool {
	if db == nil || !filepath.IsAbs(db.DBFile) || db.DatabaseURL != "" || redis == nil ||
		redis.Server != "" || redis.GracefulLockCheckpointID != "" {
		return false
	}
	switch db.Type {
	case "", conf.SQLiteDB, conf.SQLite3DB:
		return true
	default:
		return false
	}
}

func isolatedFixtureStoresConfigured(db *conf.Database, redis *conf.Redis) bool {
	if db == nil || db.Type != conf.MariaDB || !db.UnixSocket || db.DBFile != "" || db.DatabaseURL != "" || db.SSLMode != "" ||
		redis == nil || redis.Network != "unix" || redis.DB != "0" || redis.User != "default" || redis.UseTLS ||
		redis.GracefulLockCheckpointID != "" || !fixtureRedisSocket.MatchString(redis.Server) ||
		!fixtureStorePassword.MatchString(db.Password) || !fixtureStorePassword.MatchString(redis.Password) {
		return false
	}
	match := fixtureMariaSocket.FindStringSubmatch(db.Host)
	return len(match) == 2 && db.Name == "ext_reload_lifecycle_"+match[1] && db.User == "ext_lfc_"+match[1]
}

func verifyRetainedFixtureStores(dep dependency.Dep, attest func(context.Context, dependency.Dep) error) error {
	cfg := dep.ConfigProvider()
	if attest == nil || !usableFixtureCapability(cfg) {
		return ErrRetainedFixtureAdmission
	}
	db, redis := cfg.Database(), cfg.Redis()
	if !isolatedFixtureStoresConfigured(db, redis) {
		return ErrRetainedFixtureAdmission
	}
	for _, path := range []string{db.Host, redis.Server} {
		info, err := os.Lstat(path)
		if err != nil || info.Mode().Type() != os.ModeSocket {
			return ErrRetainedFixtureAdmission
		}
	}
	ctx, cancel := context.WithTimeout(context.Background(), retainedFixtureAttestCap)
	defer cancel()
	if err := attest(ctx, dep); err != nil || ctx.Err() != nil {
		return ErrRetainedFixtureAdmission
	}
	return nil
}

func newRetainedFixtureServer(dep dependency.Dep, runtime *manager.ReloadRuntime, gate io.Closer, listener net.Listener,
	transport retainedFixtureTransport, attest func(context.Context, dependency.Dep) error) (Server, error) {
	tcp, ok := retainedFixtureListener(listener)
	if !ok || !usableFixtureCapability(dep) || runtime == nil || !usableFixtureCapability(gate) ||
		os.Getenv(retainedFixtureCaptureEnv) != "" {
		return nil, ErrRetainedFixtureAdmission
	}
	cfg := dep.ConfigProvider()
	logger := dep.Logger()
	if !usableFixtureCapability(cfg) || !usableFixtureCapability(logger) {
		return nil, ErrRetainedFixtureAdmission
	}
	system, ssl, db, unix, redis := cfg.System(), cfg.SSL(), cfg.Database(), cfg.Unix(), cfg.Redis()
	if !fixtureTransportConfigured(transport, system, ssl) || unix == nil || unix.Listen != "" {
		return nil, ErrRetainedFixtureAdmission
	}
	if attest == nil && !localFixtureStoresConfigured(db, redis) ||
		attest != nil && (transport != retainedFixtureProxy || verifyRetainedFixtureStores(dep, attest) != nil) {
		return nil, ErrRetainedFixtureAdmission
	}
	if err := runtime.VerifyRetainedRouterDependency(dep); err != nil || !runtime.RetainedRouterReady() {
		return nil, ErrRetainedFixtureAdmission
	}
	var cert tls.Certificate
	if transport == retainedFixtureTLS {
		// Load the configured key pair before any worker starts. ServeTLS
		// uses that copy instead of reopening a file after startup.
		var err error
		cert, err = tls.LoadX509KeyPair(ssl.CertPath, ssl.KeyPath)
		if err != nil {
			return nil, ErrRetainedFixtureAdmission
		}
	}
	dbClient := dep.DBClient()
	if dbClient == nil {
		return nil, ErrRetainedFixtureAdmission
	}
	shutdownCap := retainedFixtureShutdownCap
	if seconds := system.GracePeriod; seconds > 0 && seconds < int(shutdownCap/time.Second) {
		shutdownCap = time.Duration(seconds) * time.Second
	}
	f := &liveRetainedFixture{
		server:  &server{dep: dep, logger: logger, config: cfg, dbClient: dbClient},
		runtime: runtime, gate: gate, listener: tcp, transport: transport, certificate: cert, shutdownCap: shutdownCap,
		attest: attest, closed: make(chan struct{}),
	}
	f.server.fixture = &retainedFixtureHooks{
		prepare: f.prepareWriters, configure: f.configureTransport, start: f.startSchedule, listen: f.serve, close: f.closeFixture,
	}
	return f, nil
}

func (f *liveRetainedFixture) Start() error {
	if f == nil || !f.started.CompareAndSwap(false, true) {
		return ErrRetainedFixtureAdmission
	}
	return f.server.Start()
}

func (f *liveRetainedFixture) prepareWriters() (*gin.Engine, error) {
	if f.attest != nil && verifyRetainedFixtureStores(f.dep, f.attest) != nil {
		return nil, ErrRetainedFixtureAdmission
	}
	api, err := routers.InitRetainedRouter(f.dep, f.runtime)
	if err != nil || api == nil {
		return nil, ErrRetainedFixtureAdmission
	}
	// Only a directly bound loopback fixture is accepted, and forwarded
	// headers do not become authority even for localhost test clients.
	api.TrustedPlatform = ""
	api.ForwardedByClientIP = false
	if err := api.SetTrustedProxies(nil); err != nil {
		return nil, ErrRetainedFixtureAdmission
	}
	f.schedule, err = f.runtime.OpenRetentionSchedule(f.dep)
	if err != nil || f.schedule == nil {
		return nil, ErrRetainedFixtureAdmission
	}
	return api, nil
}

func (f *liveRetainedFixture) startSchedule() {
	ctx, cancel := context.WithCancel(context.Background())
	f.scheduleCancel, f.scheduleDone = cancel, make(chan struct{})
	go func(done chan struct{}) {
		defer close(done)
		ticker := time.NewTicker(retainedFixtureCadence)
		defer ticker.Stop()
		limits := manager.ReloadRetentionTickLimits{
			MaxItems: 8, MaxScans: 40, MaxPerOwner: 2,
			TimeLimit: 2 * time.Second, ItemTimeout: 750 * time.Millisecond, Grace: time.Second,
		}
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				if ctx.Err() != nil {
					return
				}
				// Schedule reports are bounded, and errors may contain
				// backend details; do not put those details in fixture logs.
				_, err := f.schedule.Tick(ctx, limits)
				if err != nil && ctx.Err() == nil {
					f.logger.Warning("Private retained fixture maintenance tick did not finish")
				}
			}
		}
	}(f.scheduleDone)
}

func (f *liveRetainedFixture) configureTransport(s *http.Server) {
	s.Addr = RetainedFixtureListen
	s.ReadHeaderTimeout = 5 * time.Second
	s.IdleTimeout = 15 * time.Second
	switch f.transport {
	case retainedFixtureTLS:
		s.TLSConfig = &tls.Config{MinVersion: tls.VersionTLS12, Certificates: []tls.Certificate{f.certificate}}
	case retainedFixtureProxy:
		s.DisableGeneralOptionsHandler = true
		s.Handler = retainedFixtureProxyIngress(s.Handler)
	}
}

func (f *liveRetainedFixture) serve(s *http.Server) error {
	var err error
	switch f.transport {
	case retainedFixtureTLS:
		err = s.ServeTLS(f.listener, "", "")
	case retainedFixtureProxy:
		err = s.Serve(f.listener)
	default:
		return ErrRetainedFixtureAdmission
	}
	if err != nil && !errors.Is(err, http.ErrServerClosed) {
		return fmt.Errorf("private retained fixture server failed: %w", err)
	}
	return nil
}

// This is a strict ingress configuration check, not authentication of a
// loopback process. A client able to connect directly on the same host can
// forge the headers; the harness must independently pin its proxy process
// and do its acceptance against that proxy's private TLS listener.
func retainedFixtureProxyIngress(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		peer, _, err := net.SplitHostPort(r.RemoteAddr)
		scheme := r.Header.Values("X-Forwarded-Proto")
		if next == nil || err != nil || peer != "127.0.0.1" || r.TLS != nil ||
			r.Host != RetainedFixtureProxyHost || r.URL == nil || r.URL.IsAbs() || r.URL.Host != "" ||
			r.Method == http.MethodConnect || len(scheme) != 1 || scheme[0] != "https" {
			http.Error(w, "private proxy ingress required", http.StatusMisdirectedRequest)
			return
		}
		// There is one permitted proxy origin. Do not let client-supplied
		// alternate origin or identity headers through to the router.
		r.Header.Del("Forwarded")
		r.Header.Del("X-Forwarded-Host")
		r.Header.Del("X-Forwarded-Port")
		r.Header.Del("X-Forwarded-For")
		r.Header.Del("X-Real-IP")
		next.ServeHTTP(w, r)
	})
}

func (f *liveRetainedFixture) awaitSchedule(ctx context.Context) error {
	if f.scheduleDone == nil {
		return nil // Admission or preparation never reached cadence.
	}
	select {
	case <-f.scheduleDone:
		return nil
	case <-ctx.Done():
		return ErrRetainedFixtureDrain
	}
}

// The fixture stops and joins its own producer before starting the stock
// HTTP/cron/queue drain. A timeout only closes admission; it is never
// permission to close shared runtime descriptors, gate, or database.
func drainRetainedFixture(ctx context.Context, await func(context.Context) error, steps shutdownSteps) error {
	if err := await(ctx); err != nil {
		return errors.Join(ErrRetainedFixtureDrain, err, steps.shutdownHTTP(ctx))
	}
	return drainAndCheckpoint(ctx, steps)
}

func (f *liveRetainedFixture) closeFixture(s *server) {
	defer close(f.closed)
	ctx, cancel := context.WithTimeout(context.Background(), f.shutdownCap)
	defer cancel()
	if f.scheduleCancel != nil {
		f.scheduleCancel()
	}
	var cronDone <-chan struct{}
	if s.cron != nil {
		cronDone = s.cron.Stop().Done()
	} else {
		done := make(chan struct{})
		close(done)
		cronDone = done
	}
	f.closeErr = drainRetainedFixture(ctx, f.awaitSchedule, shutdownSteps{
		stopScheduling: func() <-chan struct{} { return cronDone },
		shutdownHTTP: func(ctx context.Context) error {
			var mainErr, diagnosticsErr error
			if s.server != nil {
				mainErr = s.server.Shutdown(ctx)
			}
			if s.diagnostics != nil {
				diagnosticsErr = s.diagnostics.Shutdown(ctx)
			}
			// The listener could be held before ServeTLS was entered.
			listenerErr := f.listener.Close()
			if errors.Is(listenerErr, net.ErrClosed) {
				listenerErr = nil
			}
			return errors.Join(mainErr, diagnosticsErr, listenerErr)
		},
		shutdownDependencies: s.dep.Shutdown,
		persist: func() error {
			if !s.prepared || s.kv == nil {
				return nil // Never publish a partial preflight checkpoint.
			}
			if err := saveFileLockCheckpoint(s.kv, s.dep.LockSystem()); err != nil {
				return err
			}
			return s.kv.Persist(util.DataPath(cache.DefaultCacheFile))
		},
		closeDatabase: func() error {
			var workerErr error
			if f.schedule != nil {
				workerErr = f.schedule.Close()
			}
			return errors.Join(workerErr, f.runtime.Close(), f.gate.Close(), s.dbClient.Close())
		},
	})
	if f.closeErr != nil {
		f.logger.Warning("Private retained fixture shutdown did not establish a clean drain")
	}
}

// RetainedFixtureShutdownResult reads the fixture's final drain result after
// Close. An ordinary server or a still-running fixture is never reported
// clean by this helper.
func RetainedFixtureShutdownResult(s Server) error {
	fixture, ok := s.(*liveRetainedFixture)
	if !ok || fixture == nil {
		return ErrRetainedFixtureAdmission
	}
	select {
	case <-fixture.closed:
		return fixture.closeErr
	default:
		return ErrRetainedFixtureDrain
	}
}
