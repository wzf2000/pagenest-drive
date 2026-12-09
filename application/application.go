package application

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"sync"
	"time"

	"github.com/wzf2000/pagenest-drive/application/constants"
	"github.com/wzf2000/pagenest-drive/application/dependency"
	"github.com/wzf2000/pagenest-drive/ent"
	"github.com/wzf2000/pagenest-drive/pkg/cache"
	"github.com/wzf2000/pagenest-drive/pkg/conf"
	"github.com/wzf2000/pagenest-drive/pkg/crontab"
	"github.com/wzf2000/pagenest-drive/pkg/email"
	"github.com/wzf2000/pagenest-drive/pkg/filemanager/driver/onedrive"
	"github.com/wzf2000/pagenest-drive/pkg/logging"
	"github.com/wzf2000/pagenest-drive/pkg/setting"
	"github.com/wzf2000/pagenest-drive/pkg/util"
	"github.com/wzf2000/pagenest-drive/routers"
	"github.com/gin-gonic/gin"
	"github.com/robfig/cron/v3"
)

type Server interface {
	// Start starts the Cloudreve server.
	Start() error
	PrintBanner()
	Close()
}

// NewServer constructs a new Cloudreve server instance with given dependency.
func NewServer(dep dependency.Dep) Server {
	return &server{
		dep:    dep,
		logger: dep.Logger(),
		config: dep.ConfigProvider(),
	}
}

type server struct {
	dep         dependency.Dep
	logger      logging.Logger
	dbClient    *ent.Client
	config      conf.ConfigProvider
	server      *http.Server
	diagnostics *http.Server
	kv           cache.Driver
	pubSubCancel context.CancelFunc
	redisLocks   *redisLockCheckpoint
	mailQueue   email.Driver
	cron        *cron.Cron
	closeOnce   sync.Once
	lifecycle   sync.Mutex
	closing     bool
	prepared    bool
	fixture     *retainedFixtureHooks
}

// Deliberately unreachable from NewServer. Only the tagged private fixture
// constructor may provide these hooks.
type retainedFixtureHooks struct {
	prepare   func() (*gin.Engine, error)
	configure func(*http.Server)
	start     func()
	listen    func(*http.Server) error
	close     func(*server)
}

func (s *server) PrintBanner() {
	fmt.Print(`
  ____                   _   _           _     ____       _
 |  _ \ __ _  __ _  ___ | \ | | ___  ___| |_  |  _ \ _ __(_)_   _____
 | |_) / _` + "`" + ` |/ _` + "`" + ` |/ _ \|  \| |/ _ \/ __| __| | | | | '__| \ \ / / _ \
 |  __/ (_| | (_| |  __/| |\  |  __/\__ \ |_  | |_| | |  | |\ V /  __/
 |_|   \__,_|\__, |\___||_| \_|\___||___/\__| |____/|_|  |_| \_/ \___|
             |___/

   PageNest Drive  V` + constants.BackendVersion + `  Commit #` + constants.LastCommit + `  GPL-3.0-only (NO WARRANTY)
======================================================================

`)
}

func (s *server) Start() error {
	s.lifecycle.Lock()
	if s.closing {
		s.lifecycle.Unlock()
		return errors.New("server is shutting down")
	}
	err := s.prepare()
	if err == nil {
		s.prepared = true
	} else if s.diagnostics != nil {
		_ = s.diagnostics.Close()
	}
	s.lifecycle.Unlock()
	if err != nil {
		return err
	}
	// Shutdown before ListenAndServe is safe: http.Server remembers shutdown
	// and refuses to open a listener if a signal arrived after preparation.
	return s.listen()
}

func (s *server) prepare() error {
	// Debug 关闭时，切换为生产模式
	if !s.config.System().Debug {
		gin.SetMode(gin.ReleaseMode)
	}
	master := s.config.System().Mode == conf.MasterMode
	if s.fixture != nil && !master {
		return errors.New("retained fixture requires master mode")
	}
	var retainedAPI *gin.Engine
	adopting := master && s.config.Database().RequireExistingSchema
	redisConfig := s.config.Redis()
	checkpointConfigured := redisConfig != nil && redisConfig.GracefulLockCheckpointID != ""
	if checkpointConfigured && !adopting {
		// Ordinary database bootstrap/migration can FLUSHDB, erasing the
		// running marker. Never combine it with a protected handoff.
		return errors.New("Redis lock handoff requires master mode and Database.RequireExistingSchema = true")
	}
	if adopting {
		// Existing-schema preflight is read-only. Reject it before touching
		// Redis, including the opt-in lock checkpoint ownership marker.
		s.dbClient = s.dep.DBClient()
	}
	if checkpointConfigured {
		if redisConfig.Server == "" || s.config.System().SessionSecret == "" {
			return errors.New("Redis lock handoff requires Redis and an explicit stable session secret")
		}
		s.kv = s.dep.KV()
		redisKV, ok := s.kv.(*cache.RedisStore)
		if !ok {
			return errors.New("Redis lock handoff requires the Redis cache driver")
		}
		binding, err := redisLockBinding(s.config.Database(), redisConfig, s.config.System().SessionSecret)
		if err != nil {
			return err
		}
		// --use-working-dir returns a relative DataPath. Keep that configured
		// location, but pass an absolute path into the no-symlink anchor guard.
		anchorPath, err := filepath.Abs(util.DataPath("ext-redis-lock-anchor.v1"))
		if err != nil {
			return errors.New("could not resolve the Redis lock handoff anchor path")
		}
		// Only read-only SQL preflight has run. Setting fills and background
		// writes must wait until this generation claims the marker.
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		s.redisLocks, err = claimRedisLockCheckpoint(ctx, redisKV, redisConfig.GracefulLockCheckpointID,
			anchorPath, binding)
		cancel()
		if err != nil {
			return fmt.Errorf("refusing startup without a verified Redis lock handoff: %w", err)
		}
	}
	var err error
	if s.fixture == nil {
		s.diagnostics, err = startDevDiagnostics(os.Getenv("EXT_DEV_DIAGNOSTICS"))
		if err != nil {
			return err
		}
	}

	if s.kv == nil {
		s.kv = s.dep.KV()
	}
	if memKv, ok := s.kv.(*cache.MemoStore); ok && memKv.RestoreError() != nil {
		return fmt.Errorf("refusing to start with an invalid memory checkpoint: %w", memKv.RestoreError())
	}
	// delete all cached settings
	if err := s.kv.Delete(setting.KvSettingPrefix); err != nil && adopting {
		return fmt.Errorf("failed to invalidate cached settings before adopting the existing database: %w", err)
	}
	if memKv, ok := s.kv.(*cache.MemoStore); ok {
		memKv.GarbageCollect(s.logger)
	}
	if redisKV, ok := s.kv.(*cache.RedisStore); ok {
		pubSubCtx, cancelPubSub := context.WithCancel(context.Background())
		s.pubSubCancel = cancelPubSub
		redisKV.StartPubSub(pubSubCtx, cache.WithPubSubLogger(s.logger))
	}

	// TODO: make sure redis is connected in dep before user traffic.
	if master {
		if s.dbClient == nil {
			s.dbClient = s.dep.DBClient()
		}
		// TODO: make sure all dep is initialized before server start.
		if err := restoreFileLockCheckpoint(s.kv, s.dep.LockSystem()); err != nil {
			return fmt.Errorf("failed to restore file locks: %w", err)
		}
		if s.redisLocks != nil {
			if err := s.redisLocks.restore(s.dep.LockSystem()); err != nil {
				return fmt.Errorf("failed to restore Redis-backed file locks: %w", err)
			}
		}
		s.dep.UAParser()

		// Initialize OneDrive credentials
		credentials, err := onedrive.RetrieveOneDriveCredentials(context.Background(), s.dep.StoragePolicyClient())
		if err != nil {
			return fmt.Errorf("faield to retrieve OneDrive credentials for CredManager: %w", err)
		}
		if err := s.dep.CredManager().Upsert(context.Background(), credentials...); err != nil {
			return fmt.Errorf("failed to upsert OneDrive credentials to CredManager: %w", err)
		}
		crontab.Register(setting.CronTypeOauthCredRefresh, func(ctx context.Context) {
			dep := dependency.FromContext(ctx)
			cred := dep.CredManager()
			cred.RefreshAll(ctx)
		})

		// Construct all preflight dependencies before consuming the checkpoint.
		c, err := crontab.NewCron(context.Background(), s.dep)
		if err != nil {
			return err
		}
		s.cron = c

		// Start node pool
		if _, err := s.dep.NodePool(context.Background()); err != nil {
			return err
		}
		if s.fixture != nil {
			retainedAPI, err = s.fixture.prepare()
			if err != nil {
				return err
			}
			if retainedAPI == nil {
				return errors.New("retained fixture did not provide a router")
			}
		}
		if err := consumeMemoryCheckpoint(s.kv); err != nil {
			return err
		}
		// No background writer starts before lock recovery and consumption.
		_ = s.dep.EmailClient(context.Background())
		s.dep.MediaMetaQueue(context.Background()).Start()
		s.dep.EntityRecycleQueue(context.Background()).Start()
		s.dep.IoIntenseQueue(context.Background()).Start()
		s.dep.RemoteDownloadQueue(context.Background()).Start()
		s.cron.Start()
	} else {
		if err := restoreFileLockCheckpoint(s.kv, nil); err != nil {
			return err
		}
		if err := consumeMemoryCheckpoint(s.kv); err != nil {
			return err
		}
		s.dep.SlaveQueue(context.Background()).Start()
	}
	s.dep.ThumbQueue(context.Background()).Start()

	api := retainedAPI
	if s.fixture == nil {
		api = routers.InitRouter(s.dep)
		api.TrustedPlatform = s.config.System().ProxyHeader
	}
	s.server = &http.Server{Handler: api}
	if s.fixture != nil {
		s.fixture.configure(s.server)
		s.fixture.start()
	}
	return nil
}

func redisLockBinding(db *conf.Database, kv *conf.Redis, secret string) (string, error) {
	// Bind effective destinations without storing credentials or raw DSNs in
	// either the anchor or Redis. This does not authorize reuse after an
	// administrative SQL/object restore at the same address.
	values, err := json.Marshal([]any{"ext-redis-lock-binding-v1", db.Type, db.Host, db.Port, db.Name,
		db.TablePrefix, db.DBFile, db.UnixSocket, db.DatabaseURL, kv.Network, kv.Server, kv.DB, kv.UseTLS, kv.TLSSkipVerify})
	if err != nil {
		return "", errors.New("could not derive Redis lock handoff deployment binding")
	}
	mac := hmac.New(sha256.New, []byte(secret))
	_, _ = mac.Write(values)
	return hex.EncodeToString(mac.Sum(nil)), nil
}

func (s *server) listen() error {
	if s.fixture != nil {
		return s.fixture.listen(s.server)
	}
	// 如果启用了SSL
	if s.config.SSL().CertPath != "" {
		s.logger.Info("Listening to %q", s.config.SSL().Listen)
		s.server.Addr = s.config.SSL().Listen
		if err := s.server.ListenAndServeTLS(s.config.SSL().CertPath, s.config.SSL().KeyPath); err != nil && !errors.Is(err, http.ErrServerClosed) {
			return fmt.Errorf("failed to listen to %q: %w", s.config.SSL().Listen, err)
		}

		return nil
	}

	// 如果启用了Unix
	if s.config.Unix().Listen != "" {
		// delete socket file before listening
		if _, err := os.Stat(s.config.Unix().Listen); err == nil {
			if err = os.Remove(s.config.Unix().Listen); err != nil {
				return fmt.Errorf("failed to delete socket file %q: %w", s.config.Unix().Listen, err)
			}
		}

		s.logger.Info("Listening to %q", s.config.Unix().Listen)
		if err := s.runUnix(s.server); err != nil && !errors.Is(err, http.ErrServerClosed) {
			return fmt.Errorf("failed to listen to %q: %w", s.config.Unix().Listen, err)
		}

		return nil
	}

	s.logger.Info("Listening to %q", s.config.System().Listen)
	s.server.Addr = s.config.System().Listen
	if err := s.server.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
		return fmt.Errorf("failed to listen to %q: %w", s.config.System().Listen, err)
	}
	return nil
}

func (s *server) Close() {
	s.closeOnce.Do(func() {
		s.lifecycle.Lock()
		defer s.lifecycle.Unlock()
		s.closing = true
		if s.fixture != nil {
			s.fixture.close(s)
			return
		}
		if !s.prepared {
			// Failed preflight has not started writers. In particular, never
			// replace a rejected deferred checkpoint with partial startup state.
			if s.dbClient != nil {
				if err := s.dbClient.Close(); err != nil {
					s.logger.Warning("Failed to close database after startup failure: %s", err)
				}
			}
			return
		}
		ctx := context.Background()
		if period := s.config.System().GracePeriod; period > 0 {
			var cancel context.CancelFunc
			ctx, cancel = context.WithTimeout(ctx, time.Duration(period)*time.Second)
			defer cancel()
		}
		err := drainAndCheckpoint(ctx, shutdownSteps{
			stopScheduling: func() <-chan struct{} {
				if s.cron != nil {
					return s.cron.Stop().Done()
				}
				done := make(chan struct{})
				close(done)
				return done
			},
			shutdownHTTP: func(ctx context.Context) error {
				var mainErr, diagnosticsErr error
				if s.server != nil {
					mainErr = s.server.Shutdown(ctx)
				}
				if s.diagnostics != nil {
					diagnosticsErr = s.diagnostics.Shutdown(ctx)
				}
				return errors.Join(mainErr, diagnosticsErr)
			},
			shutdownDependencies: s.dep.Shutdown,
			persist: func() error {
				if s.kv == nil {
					return nil
				}
				if s.config.System().Mode == conf.MasterMode {
					if err := saveFileLockCheckpoint(s.kv, s.dep.LockSystem()); err != nil {
						return err
					}
				}
				return s.kv.Persist(util.DataPath(cache.DefaultCacheFile))
			},
			closeDatabase: func() error {
				if s.dbClient != nil {
					return s.dbClient.Close()
				}
				return nil
			},
		})
		if s.pubSubCancel != nil {
			s.pubSubCancel()
		}
		if err == nil && s.redisLocks != nil {
			if err = ctx.Err(); err == nil {
				// The marker only becomes clean after HTTP, jobs, cron and DB
				// all drained successfully. An interrupted run remains running.
				err = s.redisLocks.save(ctx, s.dep.LockSystem())
			}
		}
		if err != nil {
			s.logger.Warning("Shutdown did not produce a verified graceful checkpoint: %s", err)
		}
	})
}

func (s *server) runUnix(server *http.Server) error {
	listener, err := net.Listen("unix", s.config.Unix().Listen)
	if err != nil {
		return err
	}

	defer listener.Close()
	defer os.Remove(s.config.Unix().Listen)

	if conf.UnixConfig.Perm > 0 {
		err = os.Chmod(conf.UnixConfig.Listen, os.FileMode(s.config.Unix().Perm))
		if err != nil {
			s.logger.Warning(
				"Failed to set permission to %q for socket file %q: %s",
				s.config.Unix().Perm,
				s.config.Unix().Listen,
				err,
			)
		}
	}

	return server.Serve(listener)
}
