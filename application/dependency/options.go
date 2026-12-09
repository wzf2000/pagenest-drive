package dependency

import (
	"github.com/cloudreve/Cloudreve/v4/ent"
	"github.com/cloudreve/Cloudreve/v4/inventory"
	"github.com/cloudreve/Cloudreve/v4/pkg/audit"
	"github.com/cloudreve/Cloudreve/v4/pkg/auth"
	"github.com/cloudreve/Cloudreve/v4/pkg/cache"
	"github.com/cloudreve/Cloudreve/v4/pkg/conf"
	"github.com/cloudreve/Cloudreve/v4/pkg/email"
	"github.com/cloudreve/Cloudreve/v4/pkg/hashid"
	"github.com/cloudreve/Cloudreve/v4/pkg/logging"
	"github.com/cloudreve/Cloudreve/v4/pkg/metrics"
	"github.com/cloudreve/Cloudreve/v4/pkg/pat"
	"github.com/cloudreve/Cloudreve/v4/pkg/search"
	"github.com/cloudreve/Cloudreve/v4/pkg/setting"
	"github.com/cloudreve/Cloudreve/v4/pkg/webhook"
	"github.com/gin-contrib/static"
	"io/fs"
)

// Option 发送请求的额外设置
type Option interface {
	apply(*dependency)
}

type optionFunc func(*dependency)

func (f optionFunc) apply(o *dependency) {
	f(o)
}

// WithConfigPath Set the path of the config file.
func WithConfigPath(p string) Option {
	return optionFunc(func(o *dependency) {
		o.configPath = p
	})
}

// WithLogger Set the default logging.
func WithLogger(l logging.Logger) Option {
	return optionFunc(func(o *dependency) {
		o.logger = l
	})
}

// WithConfigProvider Set the default config provider.
func WithConfigProvider(c conf.ConfigProvider) Option {
	return optionFunc(func(o *dependency) {
		o.configProvider = c
	})
}

// WithStatics Set the default statics FS.
func WithStatics(c fs.FS) Option {
	return optionFunc(func(o *dependency) {
		o.statics = c
	})
}

// WithServerStaticFS Set the default statics FS for server.
func WithServerStaticFS(c static.ServeFileSystem) Option {
	return optionFunc(func(o *dependency) {
		o.serverStaticFS = c
	})
}

// WithProFlag Set if current instance is a pro version.
func WithProFlag(c bool) Option {
	return optionFunc(func(o *dependency) {
		o.isPro = c
	})
}

func WithLicenseKey(c string) Option {
	return optionFunc(func(o *dependency) {
		o.licenseKey = c
	})
}

// WithRawEntClient Set the default raw ent client.
func WithRawEntClient(c *ent.Client) Option {
	return optionFunc(func(o *dependency) {
		o.rawEntClient = c
	})
}

// WithDbClient Set the default ent client.
func WithDbClient(c *ent.Client) Option {
	return optionFunc(func(o *dependency) {
		o.dbClient = c
	})
}

// WithRequiredDbVersion Set the required db version.
func WithRequiredDbVersion(c string) Option {
	return optionFunc(func(o *dependency) {
		o.requiredDbVersion = c
	})
}

// WithKV Set the default KV store driverold
func WithKV(c cache.Driver) Option {
	return optionFunc(func(o *dependency) {
		o.kv = c
	})
}

// WithSettingClient Set the default setting client
func WithSettingClient(s inventory.SettingClient) Option {
	return optionFunc(func(o *dependency) {
		o.settingClient = s
	})
}

// WithSettingProvider Set the default setting provider
func WithSettingProvider(s setting.Provider) Option {
	return optionFunc(func(o *dependency) {
		o.settingProvider = s
	})
}

// WithUserClient Set the default user client
func WithUserClient(s inventory.UserClient) Option {
	return optionFunc(func(o *dependency) {
		o.userClient = s
	})
}

// WithEmailClient Set the default email client
func WithEmailClient(s email.Driver) Option {
	return optionFunc(func(o *dependency) {
		o.emailClient = s
	})
}

// WithGeneralAuth Set the default general auth
func WithGeneralAuth(s auth.Auth) Option {
	return optionFunc(func(o *dependency) {
		o.generalAuth = s
	})
}

// WithHashIDEncoder Set the default hash id encoder
func WithHashIDEncoder(s hashid.Encoder) Option {
	return optionFunc(func(o *dependency) {
		o.hashidEncoder = s
	})
}

// WithTokenAuth Set the default token auth
func WithTokenAuth(s auth.TokenAuth) Option {
	return optionFunc(func(o *dependency) {
		o.tokenAuth = s
	})
}

// WithFileClient Set the default file client
func WithFileClient(s inventory.FileClient) Option {
	return optionFunc(func(o *dependency) {
		o.fileClient = s
	})
}

// WithShareClient Set the default share client
func WithShareClient(s inventory.ShareClient) Option {
	return optionFunc(func(o *dependency) {
		o.shareClient = s
	})
}

// WithWebhookDispatcher Set the default webhook dispatcher
func WithWebhookDispatcher(w webhook.Dispatcher) Option {
	return optionFunc(func(o *dependency) {
		o.webhookDispatcher = w
	})
}

// WithSmartViewClient sets the default smart view client.
func WithSmartViewClient(c inventory.SmartViewClient) Option {
	return optionFunc(func(o *dependency) {
		o.smartViewClient = c
	})
}

// WithSpaceClient sets the default shared space client.
func WithSpaceClient(c inventory.SpaceClient) Option {
	return optionFunc(func(o *dependency) {
		o.spaceClient = c
	})
}

// WithShareAccessLogClient sets the default share access log client.
func WithShareAccessLogClient(c inventory.ShareAccessLogClient) Option {
	return optionFunc(func(o *dependency) {
		o.shareAccessLogClient = c
	})
}

// WithSearchProvider sets the default search provider.
func WithSearchProvider(p search.SearchProvider) Option {
	return optionFunc(func(o *dependency) {
		o.searchProvider = p
	})
}

// WithSearchIndexer sets the default search indexer.
func WithSearchIndexer(idx search.Indexer) Option {
	return optionFunc(func(o *dependency) {
		o.searchIndexer = idx
	})
}

// WithOIDCProviderClient sets the default OIDC provider client.
func WithOIDCProviderClient(c inventory.OIDCProviderClient) Option {
	return optionFunc(func(o *dependency) {
		o.oidcProviderClient = c
	})
}

// WithAuditLogClient sets the default audit log client.
func WithAuditLogClient(c inventory.AuditLogClient) Option {
	return optionFunc(func(o *dependency) {
		o.auditLogClient = c
	})
}

// WithScrubRunClient sets the default storage scrub run client.
func WithScrubRunClient(c inventory.ScrubRunClient) Option {
	return optionFunc(func(o *dependency) {
		o.scrubRunClient = c
	})
}

// WithAuditRecorder sets the default audit recorder.
func WithAuditRecorder(r audit.Recorder) Option {
	return optionFunc(func(o *dependency) {
		o.auditRecorder = r
	})
}

// WithMetricsRegistry sets the default Prometheus metrics registry.
func WithMetricsRegistry(r *metrics.Registry) Option {
	return optionFunc(func(o *dependency) {
		o.metricsRegistry = r
	})
}

// WithPATClient sets the default Personal Access Token inventory client.
func WithPATClient(c inventory.PATClient) Option {
	return optionFunc(func(o *dependency) {
		o.patClient = c
	})
}

// WithPATUsageTracker sets the default throttled PAT last-used tracker.
func WithPATUsageTracker(t *pat.UsageTracker) Option {
	return optionFunc(func(o *dependency) {
		o.patUsageTracker = t
	})
}
