package dependency

import (
	"context"
	"errors"
	"fmt"
	iofs "io/fs"
	"net/url"
	"reflect"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/wzf2000/pagenest-drive/application/statics"
	"github.com/wzf2000/pagenest-drive/ent"
	"github.com/wzf2000/pagenest-drive/inventory"
	"github.com/wzf2000/pagenest-drive/pkg/audit"
	"github.com/wzf2000/pagenest-drive/pkg/auth"
	"github.com/wzf2000/pagenest-drive/pkg/cache"
	"github.com/wzf2000/pagenest-drive/pkg/cluster"
	"github.com/wzf2000/pagenest-drive/pkg/conf"
	"github.com/wzf2000/pagenest-drive/pkg/credmanager"
	"github.com/wzf2000/pagenest-drive/pkg/email"
	"github.com/wzf2000/pagenest-drive/pkg/filemanager/fs/mime"
	"github.com/wzf2000/pagenest-drive/pkg/filemanager/lock"
	"github.com/wzf2000/pagenest-drive/pkg/hashid"
	"github.com/wzf2000/pagenest-drive/pkg/logging"
	"github.com/wzf2000/pagenest-drive/pkg/mediameta"
	"github.com/wzf2000/pagenest-drive/pkg/metrics"
	"github.com/wzf2000/pagenest-drive/pkg/pat"
	"github.com/wzf2000/pagenest-drive/pkg/queue"
	"github.com/wzf2000/pagenest-drive/pkg/request"
	"github.com/wzf2000/pagenest-drive/pkg/search"
	"github.com/wzf2000/pagenest-drive/pkg/search/extract"
	"github.com/wzf2000/pagenest-drive/pkg/setting"
	"github.com/wzf2000/pagenest-drive/pkg/thumb"
	"github.com/wzf2000/pagenest-drive/pkg/util"
	"github.com/wzf2000/pagenest-drive/pkg/webhook"
	"github.com/gin-contrib/static"
	"github.com/go-webauthn/webauthn/webauthn"
	"github.com/robfig/cron/v3"
	"github.com/samber/lo"
	"github.com/ua-parser/uap-go/uaparser"
)

var (
	ErrorConfigPathNotSet = errors.New("config path not set")
)

type (
	// DepCtx defines keys for dependency manager
	DepCtx struct{}
	// ReloadCtx force reload new dependency
	ReloadCtx struct{}
)

// Dep manages all dependencies of the server application. The default implementation is not
// concurrent safe, so all inner deps should be initialized before any goroutine starts.
type Dep interface {
	// ConfigProvider Get a singleton conf.ConfigProvider instance.
	ConfigProvider() conf.ConfigProvider
	// Logger Get a singleton logging.Logger instance.
	Logger() logging.Logger
	// Statics Get a singleton fs.FS instance for embedded static resources.
	Statics() iofs.FS
	// ServerStaticFS Get a singleton static.ServeFileSystem instance for serving static resources.
	ServerStaticFS() static.ServeFileSystem
	// DBClient Get a singleton ent.Client instance for database access.
	DBClient() *ent.Client
	// KV Get a singleton cache.Driver instance for KV store.
	KV() cache.Driver
	// HotKV returns a two-tier cache (L1 bounded LRU + L2 KV) for read-mostly settings, policies, and groups.
	HotKV() cache.Driver
	// NavigatorStateKV Get a singleton cache.Driver instance for navigator state store. It forces use in-memory
	// map instead of Redis to get better performance for complex nested linked list.
	NavigatorStateKV() cache.Driver
	// SettingClient Get a singleton inventory.SettingClient instance for access DB setting store.
	SettingClient() inventory.SettingClient
	// SettingProvider Get a singleton setting.Provider instance for access setting store in strong type.
	SettingProvider() setting.Provider
	// UserClient Creates a new inventory.UserClient instance for access DB user store.
	UserClient() inventory.UserClient
	// GroupClient Creates a new inventory.GroupClient instance for access DB group store.
	GroupClient() inventory.GroupClient
	// EmailClient Get a singleton email.Driver instance for sending emails.
	EmailClient(ctx context.Context) email.Driver
	// GeneralAuth Get a singleton auth.Auth instance for general authentication.
	GeneralAuth() auth.Auth
	// Shutdown the dependencies gracefully.
	Shutdown(ctx context.Context) error
	// FileClient Creates a new inventory.FileClient instance for access DB file store.
	FileClient() inventory.FileClient
	// NodeClient Creates a new inventory.NodeClient instance for access DB node store.
	NodeClient() inventory.NodeClient
	// DavAccountClient Creates a new inventory.DavAccountClient instance for access DB dav account store.
	DavAccountClient() inventory.DavAccountClient
	// DirectLinkClient Creates a new inventory.DirectLinkClient instance for access DB direct link store.
	DirectLinkClient() inventory.DirectLinkClient
	// FileRequestClient Creates a new inventory.FileRequestClient instance for access DB file request store.
	FileRequestClient() inventory.FileRequestClient
	// WebhookClient Creates a new inventory.WebhookClient instance for access DB webhook store.
	WebhookClient() inventory.WebhookClient
	// WebhookDispatcher returns the singleton asynchronous webhook dispatcher.
	WebhookDispatcher() webhook.Dispatcher
	// SmartViewClient Creates a new inventory.SmartViewClient instance for access DB smart view store.
	SmartViewClient() inventory.SmartViewClient
	// SpaceClient creates an inventory.SpaceClient for Shared Spaces and members.
	SpaceClient() inventory.SpaceClient
	// ShareAccessLogClient creates an inventory.ShareAccessLogClient for share access telemetry.
	ShareAccessLogClient() inventory.ShareAccessLogClient
	// SearchProvider returns the singleton pluggable full-text SearchProvider.
	SearchProvider() search.SearchProvider
	// SearchIndexer returns the singleton bounded asynchronous search indexer.
	SearchIndexer() search.Indexer
	// OIDCProviderClient creates an inventory.OIDCProviderClient for OIDC providers and identities.
	OIDCProviderClient() inventory.OIDCProviderClient
	// AuditLogClient creates an inventory.AuditLogClient for structured audit logs.
	AuditLogClient() inventory.AuditLogClient
	// ScrubRunClient creates an inventory.ScrubRunClient for storage scrub history and checks.
	ScrubRunClient() inventory.ScrubRunClient
	// AuditRecorder returns the singleton non-blocking asynchronous audit log recorder.
	AuditRecorder() audit.Recorder
	// MetricsRegistry returns the singleton Prometheus metrics registry.
	MetricsRegistry() *metrics.Registry
	// PATClient creates an inventory.PATClient for fine-grained Personal Access Tokens.
	PATClient() inventory.PATClient
	// PATUsageTracker returns the singleton throttled PAT last-used tracker.
	PATUsageTracker() *pat.UsageTracker
	// HashIDEncoder Get a singleton hashid.Encoder instance for encoding/decoding hashids.
	HashIDEncoder() hashid.Encoder
	// TokenAuth Get a singleton auth.TokenAuth instance for token authentication.
	TokenAuth() auth.TokenAuth
	// LockSystem Get a singleton lock.LockSystem instance for file lock management.
	LockSystem() lock.LockSystem
	// ShareClient Creates a new inventory.ShareClient instance for access DB share store.
	StoragePolicyClient() inventory.StoragePolicyClient
	// RequestClient Creates a new request.Client instance for HTTP requests.
	RequestClient(opts ...request.Option) request.Client
	// ShareClient Creates a new inventory.ShareClient instance for access DB share store.
	ShareClient() inventory.ShareClient
	// TaskClient Creates a new inventory.TaskClient instance for access DB task store.
	TaskClient() inventory.TaskClient
	// ForkWithLogger create a shallow copy of dependency with a new correlated logger, used as per-request dep.
	ForkWithLogger(ctx context.Context, l logging.Logger) context.Context
	// MediaMetaQueue Get a singleton queue.Queue instance for media metadata processing.
	MediaMetaQueue(ctx context.Context) queue.Queue
	// SlaveQueue Get a singleton queue.Queue instance for slave tasks.
	SlaveQueue(ctx context.Context) queue.Queue
	// MediaMetaExtractor Get a singleton mediameta.Extractor instance for media metadata extraction.
	MediaMetaExtractor(ctx context.Context) mediameta.Extractor
	// ThumbPipeline Get a singleton thumb.Generator instance for chained thumbnail generation.
	ThumbPipeline() thumb.Generator
	// ThumbQueue Get a singleton queue.Queue instance for thumbnail generation.
	ThumbQueue(ctx context.Context) queue.Queue
	// EntityRecycleQueue Get a singleton queue.Queue instance for entity recycle.
	EntityRecycleQueue(ctx context.Context) queue.Queue
	// MimeDetector Get a singleton fs.MimeDetector instance for MIME type detection.
	MimeDetector(ctx context.Context) mime.MimeDetector
	// CredManager Get a singleton credmanager.CredManager instance for credential management.
	CredManager() credmanager.CredManager
	// IoIntenseQueue Get a singleton queue.Queue instance for IO intense tasks.
	IoIntenseQueue(ctx context.Context) queue.Queue
	// RemoteDownloadQueue Get a singleton queue.Queue instance for remote download tasks.
	RemoteDownloadQueue(ctx context.Context) queue.Queue
	// NodePool Get a singleton cluster.NodePool instance for node pool management.
	NodePool(ctx context.Context) (cluster.NodePool, error)
	// TaskRegistry Get a singleton queue.TaskRegistry instance for task registration.
	TaskRegistry() queue.TaskRegistry
	// WebAuthn Get a singleton webauthn.WebAuthn instance for WebAuthn authentication.
	WebAuthn(ctx context.Context) (*webauthn.WebAuthn, error)
	// UAParser Get a singleton uaparser.Parser instance for user agent parsing.
	UAParser() *uaparser.Parser
}

type dependency struct {
	configProvider      conf.ConfigProvider
	logger              logging.Logger
	statics             iofs.FS
	serverStaticFS      static.ServeFileSystem
	dbClient            *ent.Client
	rawEntClient        *ent.Client
	kv                  cache.Driver
	hotKV               *cache.TwoTierStore
	hotKVOnce           sync.Once
	heavyLimiter        *queue.ConcurrencyLimiter
	heavyLimiterOnce    sync.Once
	navigatorStateKv    cache.Driver
	settingClient       inventory.SettingClient
	fileClient          inventory.FileClient
	shareClient         inventory.ShareClient
	settingProvider     setting.Provider
	userClient          inventory.UserClient
	groupClient         inventory.GroupClient
	storagePolicyClient inventory.StoragePolicyClient
	taskClient          inventory.TaskClient
	nodeClient          inventory.NodeClient
	davAccountClient    inventory.DavAccountClient
	directLinkClient    inventory.DirectLinkClient
	fileRequestClient   inventory.FileRequestClient
	webhookClient       inventory.WebhookClient
	webhookDispatcher   webhook.Dispatcher
	smartViewClient      inventory.SmartViewClient
	spaceClient          inventory.SpaceClient
	shareAccessLogClient inventory.ShareAccessLogClient
	searchProvider       search.SearchProvider
	searchIndexer        search.Indexer
	oidcProviderClient   inventory.OIDCProviderClient
	auditLogClient       inventory.AuditLogClient
	scrubRunClient       inventory.ScrubRunClient
	auditRecorder        audit.Recorder
	metricsRegistry      *metrics.Registry
	metricsRegistryOnce  sync.Once
	patClient            inventory.PATClient
	patUsageTracker      *pat.UsageTracker
	emailClient         email.Driver
	generalAuth         auth.Auth
	hashidEncoder       hashid.Encoder
	tokenAuth           auth.TokenAuth
	lockSystem          lock.LockSystem
	requestClient       request.Client
	ioIntenseQueue      queue.Queue
	thumbQueue          queue.Queue
	mediaMetaQueue      queue.Queue
	entityRecycleQueue  queue.Queue
	slaveQueue          queue.Queue
	remoteDownloadQueue queue.Queue
	// Runtime reload may retire a worker before its canceled Task.Do returns.
	// Keep those queues reachable until actual writers have returned, or for
	// the final server-wide writer join when their lifetime is unknown.
	retiredQueues      []queue.Queue
	retiredReapers     map[queue.Queue]chan struct{}
	ioIntenseQueueTask queue.Task
	mediaMeta          mediameta.Extractor
	thumbPipeline      thumb.Generator
	mimeDetector       mime.MimeDetector
	credManager        credmanager.CredManager
	nodePool           cluster.NodePool
	taskRegistry       queue.TaskRegistry
	webauthn           *webauthn.WebAuthn
	parser             *uaparser.Parser
	cron               *cron.Cron

	configPath        string
	isPro             bool
	requiredDbVersion string
	licenseKey        string

	// Protects inner deps that can be reloaded at runtime.
	mu sync.Mutex
	// Final shutdown joins can wait without blocking ordinary dependency access.
	shutdownMu sync.Mutex
}

// NewDependency creates a new Dep instance for construct dependencies.
func NewDependency(opts ...Option) Dep {
	d := &dependency{}
	for _, o := range opts {
		o.apply(d)
	}

	return d
}

// FromContext retrieves a Dep instance from context.
func FromContext(ctx context.Context) Dep {
	return ctx.Value(DepCtx{}).(Dep)
}

func (d *dependency) RequestClient(opts ...request.Option) request.Client {
	if d.requestClient != nil {
		return d.requestClient
	}

	return request.NewClient(d.ConfigProvider(), opts...)
}

func (d *dependency) WebAuthn(ctx context.Context) (*webauthn.WebAuthn, error) {
	if d.webauthn != nil {
		return d.webauthn, nil
	}

	settings := d.SettingProvider()
	siteBasic := settings.SiteBasic(ctx)
	wConfig := &webauthn.Config{
		RPDisplayName: siteBasic.Name,
		RPID:          settings.SiteURL(ctx).Hostname(),
		RPOrigins: lo.Map(settings.AllSiteURLs(ctx), func(item *url.URL, index int) string {
			item.Path = ""
			return item.String()
		}), // The origin URLs allowed for WebAuthn requests
	}

	return webauthn.New(wConfig)
}

func (d *dependency) UAParser() *uaparser.Parser {
	if d.parser != nil {
		return d.parser
	}

	d.parser = uaparser.NewFromSaved()
	return d.parser
}

func (d *dependency) ConfigProvider() conf.ConfigProvider {
	if d.configProvider != nil {
		return d.configProvider
	}

	if d.configPath == "" {
		d.panicError(ErrorConfigPathNotSet)
	}

	var err error
	d.configProvider, err = conf.NewIniConfigProvider(d.configPath, logging.NewConsoleLogger(logging.LevelInformational))
	if err != nil {
		d.panicError(err)
	}

	return d.configProvider
}

func (d *dependency) Logger() logging.Logger {
	if d.logger != nil {
		return d.logger
	}

	config := d.ConfigProvider()
	logLevel := logging.LogLevel(config.System().LogLevel)
	if config.System().Debug {
		logLevel = logging.LevelDebug
	}

	d.logger = logging.NewConsoleLogger(logLevel)
	d.logger.Info("Logger initialized with LogLevel=%q.", logLevel)
	return d.logger
}

func (d *dependency) Statics() iofs.FS {
	if d.statics != nil {
		return d.statics
	}

	d.statics = statics.NewStaticFS(d.Logger())
	return d.statics
}

func (d *dependency) ServerStaticFS() static.ServeFileSystem {
	if d.serverStaticFS != nil {
		return d.serverStaticFS
	}

	sfs, err := statics.NewServerStaticFSLazy(d.Logger(), d.Statics, d.isPro)
	if err != nil {
		d.panicError(err)
	}

	d.serverStaticFS = sfs
	return d.serverStaticFS
}

func (d *dependency) DBClient() *ent.Client {
	if d.dbClient != nil {
		return d.dbClient
	}

	if d.rawEntClient == nil {
		client, err := inventory.NewRawEntClient(d.Logger(), d.ConfigProvider())
		if err != nil {
			d.panicError(err)
		}

		d.rawEntClient = client
	}

	proSuffix := ""
	if d.isPro {
		proSuffix = "-pro"
	}

	requiredVersion := d.requiredDbVersion + proSuffix
	if d.ConfigProvider().Database().RequireExistingSchema {
		// In adoption mode, neither a Redis connection nor the migrator
		// is needed to validate the database. Fail before touching either.
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		if err := inventory.ValidateExistingDBSchema(ctx, d.rawEntClient, requiredVersion); err != nil {
			d.panicError(fmt.Errorf("existing database schema preflight failed: %w", err))
		}
		revCtx, revCancel := context.WithTimeout(context.Background(), 60*time.Second)
		defer revCancel()
		if err := inventory.EnsureAdditiveSchemaRevision(revCtx, d.Logger(), d.rawEntClient); err != nil {
			d.panicError(fmt.Errorf("additive database schema revision failed: %w", err))
		}
		d.Logger().Info("Existing database schema and site identity verified; bootstrap migration disabled.")
		d.dbClient = d.rawEntClient
		return d.dbClient
	}
	client, err := inventory.InitializeDBClient(d.Logger(), d.rawEntClient, d.KV(), requiredVersion)
	if err != nil {
		d.panicError(err)
	}

	d.dbClient = client
	return d.dbClient
}

func (d *dependency) KV() cache.Driver {
	if d.kv != nil {
		return d.kv
	}

	config := d.ConfigProvider().Redis()
	if config.Server != "" {
		d.kv = cache.NewRedisStore(
			d.Logger(),
			10,
			config,
		)
	} else {
		d.kv = cache.NewMemoStoreDeferred(util.DataPath(cache.DefaultCacheFile), d.Logger())
	}

	return d.kv
}

func (d *dependency) HotKV() cache.Driver {
	d.hotKVOnce.Do(func() {
		d.hotKV = cache.NewTwoTierStore(
			d.KV(),
			cache.WithL1MaxEntries(1024),
			cache.WithL1TTL(30*time.Second),
			cache.WithAllowedPrefixes(
				setting.KvSettingPrefix,
				inventory.StoragePolicyCacheKey,
				inventory.GroupCacheKey,
				inventory.FilingRuleCachePrefix,
			),
		)
	})
	return d.hotKV
}

func (d *dependency) heavyTaskLimiter() *queue.ConcurrencyLimiter {
	d.heavyLimiterOnce.Do(func() {
		d.heavyLimiter = queue.NewConcurrencyLimiter(max(4, runtime.GOMAXPROCS(0)*2))
	})
	return d.heavyLimiter
}

func (d *dependency) NavigatorStateKV() cache.Driver {
	if d.navigatorStateKv != nil {
		return d.navigatorStateKv
	}
	d.navigatorStateKv = cache.NewMemoStore("", d.Logger())
	return d.navigatorStateKv
}

func (d *dependency) SettingClient() inventory.SettingClient {
	if d.settingClient != nil {
		return d.settingClient
	}

	d.settingClient = inventory.NewSettingClient(d.DBClient(), d.KV())
	return d.settingClient
}

func (d *dependency) SettingProvider() setting.Provider {
	if d.settingProvider != nil {
		return d.settingProvider
	}

	if d.ConfigProvider().System().Mode == conf.MasterMode {
		// For master mode, setting value will be retrieved in order:
		// Env overwrite -> KV Store -> DB Setting Store
		d.settingProvider = setting.NewProvider(
			setting.NewEnvOverrideStore(
				setting.NewTwoTierKvSettingStore(d.HotKV(),
					setting.NewDbSettingStore(d.SettingClient(), nil),
				),
				d.Logger(),
			),
		)
	} else {
		// For slave mode, setting value will be retrieved in order:
		// Env overwrite -> Config file overwrites -> Setting defaults in DB schema
		d.settingProvider = setting.NewProvider(
			setting.NewEnvOverrideStore(
				setting.NewConfSettingStore(d.ConfigProvider(),
					setting.NewDbDefaultStore(nil),
				),
				d.Logger(),
			),
		)
	}

	return d.settingProvider
}

func (d *dependency) UserClient() inventory.UserClient {
	if d.userClient != nil {
		return d.userClient
	}

	return inventory.NewUserClientWithCache(d.DBClient(), d.HotKV())
}

func (d *dependency) GroupClient() inventory.GroupClient {
	if d.groupClient != nil {
		return d.groupClient
	}

	return inventory.NewGroupClient(d.DBClient(), d.ConfigProvider().Database().Type, d.HotKV())
}

func (d *dependency) NodeClient() inventory.NodeClient {
	if d.nodeClient != nil {
		return d.nodeClient
	}

	return inventory.NewNodeClient(d.DBClient())
}

func (d *dependency) NodePool(ctx context.Context) (cluster.NodePool, error) {
	reload, _ := ctx.Value(ReloadCtx{}).(bool)
	if d.nodePool != nil && !reload {
		return d.nodePool, nil
	}

	if d.ConfigProvider().System().Mode == conf.MasterMode {
		np, err := cluster.NewNodePool(ctx, d.Logger(), d.ConfigProvider(), d.SettingProvider(), d.NodeClient())
		if err != nil {
			return nil, err
		}

		d.nodePool = np
	} else {
		d.nodePool = cluster.NewSlaveDummyNodePool(ctx, d.ConfigProvider(), d.SettingProvider())
	}

	return d.nodePool, nil
}

func (d *dependency) EmailClient(ctx context.Context) email.Driver {
	d.mu.Lock()
	defer d.mu.Unlock()

	if reload, _ := ctx.Value(ReloadCtx{}).(bool); reload || d.emailClient == nil {
		if d.emailClient != nil {
			d.emailClient.Close()
		}
		d.emailClient = email.NewSMTPPool(d.SettingProvider(), d.Logger())
	}

	return d.emailClient
}

func (d *dependency) MimeDetector(ctx context.Context) mime.MimeDetector {
	d.mu.Lock()
	defer d.mu.Unlock()

	_, reload := ctx.Value(ReloadCtx{}).(bool)
	if d.mimeDetector != nil && !reload {
		return d.mimeDetector
	}

	d.mimeDetector = mime.NewMimeDetector(ctx, d.SettingProvider(), d.Logger())
	return d.mimeDetector
}

func (d *dependency) MediaMetaExtractor(ctx context.Context) mediameta.Extractor {
	d.mu.Lock()
	defer d.mu.Unlock()

	_, reload := ctx.Value(ReloadCtx{}).(bool)
	if d.mediaMeta != nil && !reload {
		return d.mediaMeta
	}

	d.mediaMeta = mediameta.NewExtractorManager(ctx, d.SettingProvider(), d.Logger())
	return d.mediaMeta
}

func (d *dependency) ThumbQueue(ctx context.Context) queue.Queue {
	d.mu.Lock()
	defer d.mu.Unlock()

	_, reload := ctx.Value(ReloadCtx{}).(bool)
	if d.thumbQueue != nil && !reload {
		return d.thumbQueue
	}

	if d.thumbQueue != nil {
		d.retireQueueLocked(d.thumbQueue)
	}

	settings := d.SettingProvider()
	queueSetting := settings.Queue(context.Background(), setting.QueueTypeThumb)
	var (
		t inventory.TaskClient
	)
	if d.ConfigProvider().System().Mode == conf.MasterMode {
		t = d.TaskClient()
	}

	d.thumbQueue = queue.New(d.Logger(), t, nil, d,
		queue.WithBackoffFactor(queueSetting.BackoffFactor),
		queue.WithMaxRetry(queueSetting.MaxRetry),
		queue.WithBackoffMaxDuration(queueSetting.BackoffMaxDuration),
		queue.WithRetryDelay(queueSetting.RetryDelay),
		queue.WithWorkerCount(queueSetting.WorkerNum),
		queue.WithName("ThumbQueue"),
		queue.WithMaxTaskExecution(queueSetting.MaxExecution),
		queue.WithDefaultLane(queue.LaneInteractive),
	)
	return d.thumbQueue
}

func (d *dependency) MediaMetaQueue(ctx context.Context) queue.Queue {
	d.mu.Lock()
	defer d.mu.Unlock()

	_, reload := ctx.Value(ReloadCtx{}).(bool)
	if d.mediaMetaQueue != nil && !reload {
		return d.mediaMetaQueue
	}

	if d.mediaMetaQueue != nil {
		d.retireQueueLocked(d.mediaMetaQueue)
	}

	settings := d.SettingProvider()
	queueSetting := settings.Queue(context.Background(), setting.QueueTypeMediaMeta)

	d.mediaMetaQueue = queue.New(d.Logger(), d.TaskClient(), nil, d,
		queue.WithBackoffFactor(queueSetting.BackoffFactor),
		queue.WithMaxRetry(queueSetting.MaxRetry),
		queue.WithBackoffMaxDuration(queueSetting.BackoffMaxDuration),
		queue.WithRetryDelay(queueSetting.RetryDelay),
		queue.WithWorkerCount(queueSetting.WorkerNum),
		queue.WithName("MediaMetadataQueue"),
		queue.WithMaxTaskExecution(queueSetting.MaxExecution),
		queue.WithResumeTaskType(queue.MediaMetaTaskType),
		queue.WithDefaultLane(queue.LaneInteractive),
	)
	return d.mediaMetaQueue
}

func (d *dependency) IoIntenseQueue(ctx context.Context) queue.Queue {
	d.mu.Lock()
	defer d.mu.Unlock()

	_, reload := ctx.Value(ReloadCtx{}).(bool)
	if d.ioIntenseQueue != nil && !reload {
		return d.ioIntenseQueue
	}

	if d.ioIntenseQueue != nil {
		d.retireQueueLocked(d.ioIntenseQueue)
	}

	settings := d.SettingProvider()
	queueSetting := settings.Queue(context.Background(), setting.QueueTypeIOIntense)

	d.ioIntenseQueue = queue.New(d.Logger(), d.TaskClient(), d.TaskRegistry(), d,
		queue.WithBackoffFactor(queueSetting.BackoffFactor),
		queue.WithMaxRetry(queueSetting.MaxRetry),
		queue.WithBackoffMaxDuration(queueSetting.BackoffMaxDuration),
		queue.WithRetryDelay(queueSetting.RetryDelay),
		queue.WithWorkerCount(queueSetting.WorkerNum),
		queue.WithName("IoIntenseQueue"),
		queue.WithMaxTaskExecution(queueSetting.MaxExecution),
		queue.WithResumeTaskType(queue.CreateArchiveTaskType, queue.ExtractArchiveTaskType, queue.RelocateTaskType, queue.ImportTaskType),
		queue.WithTaskPullInterval(10*time.Second),
		queue.WithDefaultLane(queue.LaneBackground),
		queue.WithLaneLimiter(queue.LaneBackground, d.heavyTaskLimiter()),
	)
	return d.ioIntenseQueue
}

func (d *dependency) RemoteDownloadQueue(ctx context.Context) queue.Queue {
	d.mu.Lock()
	defer d.mu.Unlock()

	_, reload := ctx.Value(ReloadCtx{}).(bool)
	if d.remoteDownloadQueue != nil && !reload {
		return d.remoteDownloadQueue
	}

	if d.remoteDownloadQueue != nil {
		d.retireQueueLocked(d.remoteDownloadQueue)
	}

	settings := d.SettingProvider()
	queueSetting := settings.Queue(context.Background(), setting.QueueTypeRemoteDownload)

	d.remoteDownloadQueue = queue.New(d.Logger(), d.TaskClient(), d.TaskRegistry(), d,
		queue.WithBackoffFactor(queueSetting.BackoffFactor),
		queue.WithMaxRetry(queueSetting.MaxRetry),
		queue.WithBackoffMaxDuration(queueSetting.BackoffMaxDuration),
		queue.WithRetryDelay(queueSetting.RetryDelay),
		queue.WithWorkerCount(queueSetting.WorkerNum),
		queue.WithName("RemoteDownloadQueue"),
		queue.WithMaxTaskExecution(queueSetting.MaxExecution),
		queue.WithResumeTaskType(queue.RemoteDownloadTaskType),
		queue.WithTaskPullInterval(10*time.Second),
		queue.WithDefaultLane(queue.LaneBackground),
		queue.WithLaneLimiter(queue.LaneBackground, d.heavyTaskLimiter()),
	)
	return d.remoteDownloadQueue
}

func (d *dependency) EntityRecycleQueue(ctx context.Context) queue.Queue {
	d.mu.Lock()
	defer d.mu.Unlock()

	_, reload := ctx.Value(ReloadCtx{}).(bool)
	if d.entityRecycleQueue != nil && !reload {
		return d.entityRecycleQueue
	}

	if d.entityRecycleQueue != nil {
		d.retireQueueLocked(d.entityRecycleQueue)
	}

	settings := d.SettingProvider()
	queueSetting := settings.Queue(context.Background(), setting.QueueTypeEntityRecycle)

	d.entityRecycleQueue = queue.New(d.Logger(), d.TaskClient(), nil, d,
		queue.WithBackoffFactor(queueSetting.BackoffFactor),
		queue.WithMaxRetry(queueSetting.MaxRetry),
		queue.WithBackoffMaxDuration(queueSetting.BackoffMaxDuration),
		queue.WithRetryDelay(queueSetting.RetryDelay),
		queue.WithWorkerCount(queueSetting.WorkerNum),
		queue.WithName("EntityRecycleQueue"),
		queue.WithMaxTaskExecution(queueSetting.MaxExecution),
		queue.WithResumeTaskType(queue.EntityRecycleRoutineTaskType, queue.ExplicitEntityRecycleTaskType, queue.UploadSentinelCheckTaskType),
		queue.WithTaskPullInterval(10*time.Second),
		queue.WithDefaultLane(queue.LaneBackground),
		queue.WithLaneLimiter(queue.LaneBackground, d.heavyTaskLimiter()),
	)
	return d.entityRecycleQueue
}

func (d *dependency) SlaveQueue(ctx context.Context) queue.Queue {
	d.mu.Lock()
	defer d.mu.Unlock()

	_, reload := ctx.Value(ReloadCtx{}).(bool)
	if d.slaveQueue != nil && !reload {
		return d.slaveQueue
	}

	if d.slaveQueue != nil {
		d.retireQueueLocked(d.slaveQueue)
	}

	settings := d.SettingProvider()
	queueSetting := settings.Queue(context.Background(), setting.QueueTypeSlave)

	d.slaveQueue = queue.New(d.Logger(), nil, nil, d,
		queue.WithBackoffFactor(queueSetting.BackoffFactor),
		queue.WithMaxRetry(queueSetting.MaxRetry),
		queue.WithBackoffMaxDuration(queueSetting.BackoffMaxDuration),
		queue.WithRetryDelay(queueSetting.RetryDelay),
		queue.WithWorkerCount(queueSetting.WorkerNum),
		queue.WithName("SlaveQueue"),
		queue.WithMaxTaskExecution(queueSetting.MaxExecution),
		queue.WithDefaultLane(queue.LaneInteractive),
		queue.WithLaneConcurrency(queue.LaneBackground, max(1, queueSetting.WorkerNum/2)),
		queue.WithLaneLimiter(queue.LaneBackground, d.heavyTaskLimiter()),
	)
	return d.slaveQueue
}

func (d *dependency) GeneralAuth() auth.Auth {
	if d.generalAuth != nil {
		return d.generalAuth
	}

	var secretKey string
	if d.ConfigProvider().System().Mode == conf.MasterMode {
		secretKey = d.SettingProvider().SecretKey(context.Background())
	} else {
		secretKey = d.ConfigProvider().Slave().Secret
		if secretKey == "" {
			d.panicError(errors.New("SlaveSecret is not set, please specify it in config file"))
		}
	}

	d.generalAuth = auth.HMACAuth{
		SecretKey: []byte(secretKey),
	}

	return d.generalAuth
}

func (d *dependency) FileClient() inventory.FileClient {
	if d.fileClient != nil {
		return d.fileClient
	}

	return inventory.NewFileClient(d.DBClient(), d.ConfigProvider().Database().Type, d.HashIDEncoder())
}

func (d *dependency) ShareClient() inventory.ShareClient {
	if d.shareClient != nil {
		return d.shareClient
	}

	return inventory.NewShareClient(d.DBClient(), d.ConfigProvider().Database().Type, d.HashIDEncoder())
}

func (d *dependency) TaskClient() inventory.TaskClient {
	if d.taskClient != nil {
		return d.taskClient
	}

	return inventory.NewTaskClient(d.DBClient(), d.ConfigProvider().Database().Type, d.HashIDEncoder())
}

func (d *dependency) DavAccountClient() inventory.DavAccountClient {
	if d.davAccountClient != nil {
		return d.davAccountClient
	}

	return inventory.NewDavAccountClient(d.DBClient(), d.ConfigProvider().Database().Type, d.HashIDEncoder())
}

func (d *dependency) DirectLinkClient() inventory.DirectLinkClient {
	if d.directLinkClient != nil {
		return d.directLinkClient
	}

	return inventory.NewDirectLinkClient(d.DBClient(), d.ConfigProvider().Database().Type, d.HashIDEncoder())
}

func (d *dependency) FileRequestClient() inventory.FileRequestClient {
	if d.fileRequestClient != nil {
		return d.fileRequestClient
	}

	return inventory.NewFileRequestClient(d.DBClient(), d.ConfigProvider().Database().Type, d.HashIDEncoder())
}

func (d *dependency) WebhookClient() inventory.WebhookClient {
	if d.webhookClient != nil {
		return d.webhookClient
	}

	return inventory.NewWebhookClient(d.DBClient())
}

func (d *dependency) WebhookDispatcher() webhook.Dispatcher {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.webhookDispatcher != nil {
		return d.webhookDispatcher
	}

	d.webhookDispatcher = webhook.NewDispatcher(
		d.WebhookClient(),
		d.Logger(),
		webhook.WithSiteURLProvider(func(ctx context.Context) string {
			if u := d.SettingProvider().SiteURL(ctx); u != nil {
				return u.String()
			}
			return ""
		}),
	)
	return d.webhookDispatcher
}

func (d *dependency) SmartViewClient() inventory.SmartViewClient {
	if d.smartViewClient != nil {
		return d.smartViewClient
	}
	return inventory.NewSmartViewClient(d.DBClient())
}

func (d *dependency) SpaceClient() inventory.SpaceClient {
	if d.spaceClient != nil {
		return d.spaceClient
	}
	return inventory.NewSpaceClient(d.DBClient(), d.ConfigProvider().Database().Type)
}

func (d *dependency) ShareAccessLogClient() inventory.ShareAccessLogClient {
	if d.shareAccessLogClient != nil {
		return d.shareAccessLogClient
	}
	return inventory.NewShareAccessLogClient(d.DBClient(), d.ConfigProvider().Database().Type)
}

func (d *dependency) SearchProvider() search.SearchProvider {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.searchProvider != nil {
		return d.searchProvider
	}
	d.searchProvider = search.NewProvider(
		context.Background(),
		d.DBClient(),
		d.FileClient(),
		d.ConfigProvider().Database().Type,
		d.Logger(),
	)
	return d.searchProvider
}

func (d *dependency) SearchIndexer() search.Indexer {
	d.mu.Lock()
	if d.searchIndexer != nil {
		idx := d.searchIndexer
		d.mu.Unlock()
		return idx
	}
	d.mu.Unlock()

	provider := d.SearchProvider()
	dbClient := d.DBClient()
	fileClient := d.FileClient()
	userClient := d.UserClient()
	dbType := d.ConfigProvider().Database().Type
	logger := d.Logger()
	opener := search.DefaultContentOpener(d)

	d.mu.Lock()
	defer d.mu.Unlock()
	if d.searchIndexer != nil {
		return d.searchIndexer
	}
	d.searchIndexer = search.NewIndexer(
		dbClient,
		fileClient,
		userClient,
		provider,
		opener,
		dbType,
		logger,
		search.WithOCRResolver(d.resolveOptionalOCR),
	)
	return d.searchIndexer
}

func (d *dependency) resolveOptionalOCR(ctx context.Context) (extract.OCRProvider, int64) {
	sc := d.SettingClient()
	if sc == nil {
		return nil, 0
	}
	vals, err := sc.Gets(ctx, []string{
		"ext_ocr_enabled",
		"ext_ocr_mode",
		"ext_ocr_endpoint",
		"ext_ocr_token",
		"ext_ocr_command",
		"ext_ocr_timeout_sec",
		"ext_ocr_max_size_mb",
		"ext_ocr_allow_private_network",
	})
	if err != nil {
		return nil, 0
	}
	enabled := strings.EqualFold(strings.TrimSpace(vals["ext_ocr_enabled"]), "true") || strings.TrimSpace(vals["ext_ocr_enabled"]) == "1"
	if !enabled {
		return nil, 0
	}
	timeoutSec, _ := strconv.Atoi(strings.TrimSpace(vals["ext_ocr_timeout_sec"]))
	if timeoutSec <= 0 {
		timeoutSec = extract.DefaultOCRTimeoutSec
	}
	maxMB, _ := strconv.Atoi(strings.TrimSpace(vals["ext_ocr_max_size_mb"]))
	maxBytes := extract.DefaultOCRMaxPDFBytes
	if maxMB > 0 {
		maxBytes = int64(maxMB) * 1024 * 1024
	}
	allowPrivate := strings.EqualFold(strings.TrimSpace(vals["ext_ocr_allow_private_network"]), "true") || strings.TrimSpace(vals["ext_ocr_allow_private_network"]) == "1"
	prov, err := extract.NewOCRProvider(extract.OCRConfig{
		Enabled:             true,
		Mode:                vals["ext_ocr_mode"],
		Endpoint:            vals["ext_ocr_endpoint"],
		Token:               vals["ext_ocr_token"],
		Command:             vals["ext_ocr_command"],
		Timeout:             time.Duration(timeoutSec) * time.Second,
		MaxPDFBytes:         maxBytes,
		AllowPrivateNetwork: allowPrivate,
	})
	if err != nil {
		if l := d.Logger(); l != nil {
			l.Warning("Search OCR provider skipped due to invalid config: %s", err)
		}
		return nil, 0
	}
	return prov, maxBytes
}

func (d *dependency) OIDCProviderClient() inventory.OIDCProviderClient {
	if d.oidcProviderClient != nil {
		return d.oidcProviderClient
	}
	return inventory.NewOIDCProviderClient(d.DBClient())
}

func (d *dependency) AuditLogClient() inventory.AuditLogClient {
	if d.auditLogClient != nil {
		return d.auditLogClient
	}
	return inventory.NewAuditLogClient(d.DBClient())
}

func (d *dependency) ScrubRunClient() inventory.ScrubRunClient {
	if d.scrubRunClient != nil {
		return d.scrubRunClient
	}
	return inventory.NewScrubRunClient(d.DBClient(), d.ConfigProvider().Database().Type)
}

func (d *dependency) AuditRecorder() audit.Recorder {
	d.mu.Lock()
	if d.auditRecorder != nil {
		rec := d.auditRecorder
		d.mu.Unlock()
		return rec
	}
	d.mu.Unlock()

	client := d.AuditLogClient()
	logger := d.Logger()

	d.mu.Lock()
	defer d.mu.Unlock()
	if d.auditRecorder != nil {
		return d.auditRecorder
	}
	d.auditRecorder = audit.NewRecorder(client, logger)
	return d.auditRecorder
}

func (d *dependency) MetricsRegistry() *metrics.Registry {
	d.metricsRegistryOnce.Do(func() {
		if d.metricsRegistry == nil {
			d.metricsRegistry = metrics.NewRegistry()
		}
	})
	return d.metricsRegistry
}

func (d *dependency) PATClient() inventory.PATClient {
	if d.patClient != nil {
		return d.patClient
	}
	return inventory.NewPATClient(d.DBClient())
}

func (d *dependency) PATUsageTracker() *pat.UsageTracker {
	d.mu.Lock()
	if d.patUsageTracker != nil {
		tracker := d.patUsageTracker
		d.mu.Unlock()
		return tracker
	}
	d.mu.Unlock()

	client := d.PATClient()

	d.mu.Lock()
	defer d.mu.Unlock()
	if d.patUsageTracker != nil {
		return d.patUsageTracker
	}
	d.patUsageTracker = pat.NewUsageTracker(client, pat.LastUsedThrottle)
	return d.patUsageTracker
}

func (d *dependency) HashIDEncoder() hashid.Encoder {
	if d.hashidEncoder != nil {
		return d.hashidEncoder
	}

	encoder, err := hashid.New(d.SettingProvider().HashIDSalt(context.Background()))
	if err != nil {
		d.panicError(err)
	}

	d.hashidEncoder = encoder
	return d.hashidEncoder
}

func (d *dependency) CredManager() credmanager.CredManager {
	if d.credManager != nil {
		return d.credManager
	}

	if d.ConfigProvider().System().Mode == conf.MasterMode {
		d.credManager = credmanager.New(d.KV())
	} else {
		d.credManager = credmanager.NewSlaveManager(d.KV(), d.ConfigProvider())
	}
	return d.credManager
}

func (d *dependency) TokenAuth() auth.TokenAuth {
	if d.tokenAuth != nil {
		return d.tokenAuth
	}

	d.tokenAuth = auth.NewTokenAuth(d.HashIDEncoder(), d.SettingProvider(),
		[]byte(d.SettingProvider().SecretKey(context.Background())), d.UserClient(), d.Logger(), d.KV())
	return d.tokenAuth
}

func (d *dependency) LockSystem() lock.LockSystem {
	if d.lockSystem != nil {
		return d.lockSystem
	}

	d.lockSystem = lock.NewMemLS(d.HashIDEncoder(), d.Logger())
	return d.lockSystem
}

func (d *dependency) StoragePolicyClient() inventory.StoragePolicyClient {
	if d.storagePolicyClient != nil {
		return d.storagePolicyClient
	}

	return inventory.NewStoragePolicyClient(d.DBClient(), d.HotKV())
}

func (d *dependency) ThumbPipeline() thumb.Generator {
	if d.thumbPipeline != nil {
		return d.thumbPipeline
	}

	d.thumbPipeline = thumb.NewPipeline(d.SettingProvider(), d.Logger())
	return d.thumbPipeline
}

func (d *dependency) TaskRegistry() queue.TaskRegistry {
	if d.taskRegistry != nil {
		return d.taskRegistry
	}

	d.taskRegistry = queue.NewTaskRegistry()
	return d.taskRegistry
}

// retireQueueLocked preserves runtime reload's existing worker-only Shutdown
// semantics. The caller holds d.mu, but the stronger Task.Do join must not.
func (d *dependency) retireQueueLocked(q queue.Queue) {
	if q == nil {
		return
	}
	d.retiredQueues = append(d.retiredQueues, q)
	q.Shutdown()
	joiner, ok := q.(interface{ WaitTasks() })
	// Queue's concrete implementation is a pointer. Conservatively retain an
	// unknown/non-comparable implementation instead of guessing its identity
	// or lifetime, or introducing an interface-comparison panic.
	if !ok || !reflect.ValueOf(q).Comparable() {
		return
	}
	if _, running := d.retiredReapers[q]; running {
		return
	}
	if d.retiredReapers == nil {
		d.retiredReapers = make(map[queue.Queue]chan struct{})
	}
	done := make(chan struct{})
	d.retiredReapers[q] = done
	go func() {
		defer close(done)
		joiner.WaitTasks()
		// Final Shutdown captures retiredCount and later slices the registry.
		// Serialize removals with that operation; always take locks in the
		// same shutdownMu -> mu order, never while waiting for Task.Do.
		d.shutdownMu.Lock()
		defer d.shutdownMu.Unlock()
		d.mu.Lock()
		defer d.mu.Unlock()
		kept := d.retiredQueues[:0]
		for _, retired := range d.retiredQueues {
			if retired != q {
				kept = append(kept, retired)
			}
		}
		clear(d.retiredQueues[len(kept):])
		d.retiredQueues = kept
		if len(d.retiredQueues) == 0 {
			d.retiredQueues = nil
		}
		delete(d.retiredReapers, q)
		if len(d.retiredReapers) == 0 {
			d.retiredReapers = nil
		}
	}()
}

func (d *dependency) Shutdown(ctx context.Context) error {
	d.shutdownMu.Lock()
	defer d.shutdownMu.Unlock()
	d.mu.Lock()
	queues := append([]queue.Queue(nil), d.retiredQueues...)
	retiredCount := len(d.retiredQueues)
	current := []queue.Queue{d.mediaMetaQueue, d.thumbQueue, d.ioIntenseQueue,
		d.entityRecycleQueue, d.slaveQueue, d.remoteDownloadQueue}
	for _, q := range current {
		if q != nil {
			queues = append(queues, q)
		}
	}
	mailer := d.emailClient
	hotKV := d.hotKV
	rawKV := d.kv
	webhookDispatcher := d.webhookDispatcher
	searchIndexer := d.searchIndexer
	auditRecorder := d.auditRecorder
	patUsageTracker := d.patUsageTracker
	d.mu.Unlock()

	// HTTP and cron producers have already stopped. Never join Task.Do while
	// holding d.mu: an in-flight task can still need an existing dependency.
	if webhookDispatcher != nil {
		webhookDispatcher.Shutdown(ctx)
	}
	if searchIndexer != nil {
		searchIndexer.Shutdown(ctx)
	}
	wg := sync.WaitGroup{}
	for _, q := range queues {
		q := q
		wg.Add(1)
		go func() {
			defer wg.Done()
			q.Shutdown()
			if joiner, ok := q.(interface{ WaitTasks() }); ok {
				joiner.WaitTasks()
			}
		}()
	}
	wg.Wait()
	if auditRecorder != nil {
		auditRecorder.Shutdown(ctx)
	}
	if patUsageTracker != nil {
		patUsageTracker.Shutdown(ctx)
	}
	if mailer != nil {
		mailer.Close()
	}
	if hotKV != nil {
		hotKV.Close()
	}
	if redisKV, ok := rawKV.(*cache.RedisStore); ok {
		redisKV.StopPubSub()
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	// Preserve any later retirement rather than dropping an unjoined queue.
	clear(d.retiredQueues[:retiredCount])
	d.retiredQueues = d.retiredQueues[retiredCount:]
	if len(d.retiredQueues) == 0 {
		d.retiredQueues = nil
	}
	now := []queue.Queue{d.mediaMetaQueue, d.thumbQueue, d.ioIntenseQueue,
		d.entityRecycleQueue, d.slaveQueue, d.remoteDownloadQueue}
	for i := range current {
		if current[i] != now[i] {
			return fmt.Errorf("queue dependencies changed during final shutdown")
		}
	}
	if len(d.retiredQueues) != 0 {
		return fmt.Errorf("new queues retired during final shutdown")
	}

	return nil
}

func (d *dependency) panicError(err error) {
	if d.logger != nil {
		d.logger.Panic("Fatal error in dependency initialization: %s", err)
	}

	panic(err)
}

func (d *dependency) ForkWithLogger(ctx context.Context, l logging.Logger) context.Context {
	dep := &dependencyCorrelated{
		l:          l,
		dependency: d,
	}
	return context.WithValue(ctx, DepCtx{}, dep)
}

type dependencyCorrelated struct {
	l logging.Logger
	*dependency
}

func (d *dependencyCorrelated) Logger() logging.Logger {
	return d.l
}
