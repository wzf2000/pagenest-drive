package ext

import (
	"context"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"io"
	"math/big"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"entgo.io/ent/dialect/sql"
	"github.com/cloudreve/Cloudreve/v4/application/dependency"
	"github.com/cloudreve/Cloudreve/v4/ent"
	"github.com/cloudreve/Cloudreve/v4/ent/entity"
	"github.com/cloudreve/Cloudreve/v4/ent/oidcprovider"
	"github.com/cloudreve/Cloudreve/v4/ent/storagescrubrun"
	"github.com/cloudreve/Cloudreve/v4/ent/task"
	"github.com/cloudreve/Cloudreve/v4/ent/user"
	"github.com/cloudreve/Cloudreve/v4/inventory"
	"github.com/cloudreve/Cloudreve/v4/inventory/types"
	"github.com/cloudreve/Cloudreve/v4/pkg/audit"
	"github.com/cloudreve/Cloudreve/v4/pkg/auth"
	"github.com/cloudreve/Cloudreve/v4/pkg/boolset"
	"github.com/cloudreve/Cloudreve/v4/pkg/cache"
	"github.com/cloudreve/Cloudreve/v4/pkg/conf"
	"github.com/cloudreve/Cloudreve/v4/pkg/filemanager/lock"
	"github.com/cloudreve/Cloudreve/v4/pkg/filemanager/manager"
	"github.com/cloudreve/Cloudreve/v4/pkg/hashid"
	"github.com/cloudreve/Cloudreve/v4/pkg/logging"
	"github.com/cloudreve/Cloudreve/v4/pkg/metrics"
	"github.com/cloudreve/Cloudreve/v4/pkg/queue"
	"github.com/cloudreve/Cloudreve/v4/pkg/setting"
	"github.com/cloudreve/Cloudreve/v4/pkg/util"
	"github.com/cloudreve/Cloudreve/v4/service/admin"
	"github.com/gin-gonic/gin"
	"github.com/gofrs/uuid"
	"github.com/golang-jwt/jwt/v5"
	"github.com/stretchr/testify/require"
)

type m4aTestConfig struct{ conf.ConfigProvider }

func (m4aTestConfig) System() *conf.System { return &conf.System{Mode: conf.MasterMode} }
func (m4aTestConfig) Slave() *conf.Slave   { return &conf.Slave{} }

type m4aTestSettings struct {
	setting.Provider
	defaultGroup int
	allowPrivate bool
	metricsToken string
}

func (s m4aTestSettings) SiteBasic(context.Context) *setting.SiteBasic {
	return &setting.SiteBasic{ID: "pagenest-m4a-test", Name: "PageNest"}
}
func (s m4aTestSettings) TokenAuth(context.Context) *setting.TokenAuth {
	return &setting.TokenAuth{
		AccessTokenTTL:  time.Hour,
		RefreshTokenTTL: 24 * time.Hour,
	}
}
func (s m4aTestSettings) DefaultGroup(context.Context) int {
	if s.defaultGroup > 0 {
		return s.defaultGroup
	}
	return 2
}
func (m4aTestSettings) DBFS(context.Context) *setting.DBFS {
	return &setting.DBFS{MaxPageSize: 1000}
}
func (m4aTestSettings) SiteURL(context.Context) *url.URL {
	u, _ := url.Parse("https://example.com")
	return u
}
func (m4aTestSettings) UploadSessionTTL(context.Context) time.Duration { return time.Hour }
func (m4aTestSettings) EntityUrlValidDuration(context.Context) time.Duration {
	return time.Hour
}
func (m4aTestSettings) EntityUrlCacheMargin(context.Context) int { return 60 }
func (s m4aTestSettings) PrometheusMetricsToken(context.Context) string {
	return s.metricsToken
}
func (s m4aTestSettings) OIDCAllowPrivateNetwork(context.Context) bool {
	return s.allowPrivate
}

type m4aRoundTripFunc func(*http.Request) (*http.Response, error)

func (f m4aRoundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) {
	return f(r)
}

type m4aTestDep struct {
	dependency.Dep
	client       *ent.Client
	hasher       hashid.Encoder
	logger       logging.Logger
	kv           cache.Driver
	hotKV        *cache.TwoTierStore
	settings     m4aTestSettings
	locks        lock.LockSystem
	tokenAuth    auth.TokenAuth
	auditRec     audit.Recorder
	metricsReg   *metrics.Registry
	recycleQueue queue.Queue
}

func (d *m4aTestDep) ConfigProvider() conf.ConfigProvider { return m4aTestConfig{} }
func (d *m4aTestDep) Logger() logging.Logger              { return d.logger }
func (d *m4aTestDep) DBClient() *ent.Client               { return d.client }
func (d *m4aTestDep) KV() cache.Driver                    { return d.kv }
func (d *m4aTestDep) HotKV() cache.Driver                 { return d.hotKV }
func (d *m4aTestDep) NavigatorStateKV() cache.Driver      { return d.kv }
func (d *m4aTestDep) SettingProvider() setting.Provider   { return d.settings }
func (d *m4aTestDep) HashIDEncoder() hashid.Encoder       { return d.hasher }
func (d *m4aTestDep) LockSystem() lock.LockSystem         { return d.locks }
func (d *m4aTestDep) TokenAuth() auth.TokenAuth           { return d.tokenAuth }
func (d *m4aTestDep) SettingClient() inventory.SettingClient {
	return inventory.NewSettingClient(d.client, d.kv)
}
func (d *m4aTestDep) UserClient() inventory.UserClient {
	return inventory.NewUserClient(d.client)
}
func (d *m4aTestDep) GroupClient() inventory.GroupClient {
	return inventory.NewGroupClient(d.client, "group_", d.kv)
}
func (d *m4aTestDep) FileClient() inventory.FileClient {
	return inventory.NewFileClient(d.client, conf.SQLiteDB, d.hasher)
}
func (d *m4aTestDep) StoragePolicyClient() inventory.StoragePolicyClient {
	return inventory.NewStoragePolicyClient(d.client, d.kv)
}
func (d *m4aTestDep) TaskClient() inventory.TaskClient {
	return inventory.NewTaskClient(d.client, conf.SQLiteDB, d.hasher)
}
func (d *m4aTestDep) OIDCProviderClient() inventory.OIDCProviderClient {
	return inventory.NewOIDCProviderClient(d.client)
}
func (d *m4aTestDep) AuditLogClient() inventory.AuditLogClient {
	return inventory.NewAuditLogClient(d.client)
}
func (d *m4aTestDep) ScrubRunClient() inventory.ScrubRunClient {
	return inventory.NewScrubRunClient(d.client, conf.SQLiteDB)
}
func (d *m4aTestDep) AuditRecorder() audit.Recorder          { return d.auditRec }
func (d *m4aTestDep) MetricsRegistry() *metrics.Registry     { return d.metricsReg }
func (d *m4aTestDep) MediaMetaQueue(context.Context) queue.Queue { return nil }
func (d *m4aTestDep) EntityRecycleQueue(context.Context) queue.Queue {
	return d.recycleQueue
}
func (d *m4aTestDep) IoIntenseQueue(context.Context) queue.Queue      { return nil }
func (d *m4aTestDep) RemoteDownloadQueue(context.Context) queue.Queue { return nil }
func (d *m4aTestDep) ThumbQueue(context.Context) queue.Queue          { return nil }
func (d *m4aTestDep) ForkWithLogger(ctx context.Context, _ logging.Logger) context.Context {
	return context.WithValue(ctx, dependency.DepCtx{}, d)
}

func newM4AServiceFixture(t *testing.T) (*m4aTestDep, *ent.StoragePolicy, string, *ent.Group, *ent.Group, *ent.Group, *ent.User, *ent.User) {
	t.Helper()
	ctx := context.Background()
	dir := t.TempDir()
	storageRoot := filepath.Join(dir, "uploads")
	require.NoError(t, os.MkdirAll(storageRoot, 0o755))

	drv, err := sql.Open("sqlite3", filepath.Join(dir, "m4a.db"))
	require.NoError(t, err)
	drv.DB().SetMaxOpenConns(1)
	client := ent.NewClient(ent.Driver(drv))
	t.Cleanup(func() { _ = client.Close() })
	require.NoError(t, client.Schema.Create(ctx))

	policy, err := client.StoragePolicy.Create().
		SetName("local-primary").
		SetType(types.PolicyTypeLocal).
		SetDirNameRule(filepath.Join(storageRoot, "{uid}")).
		SetFileNameRule("{uuid}_{originname}").
		SetSettings(&types.PolicySetting{}).
		Save(ctx)
	require.NoError(t, err)

	adminPerms := &boolset.BooleanSet{}
	boolset.Sets(map[types.GroupPermission]bool{
		types.GroupPermissionIsAdmin: true,
	}, adminPerms)
	adminGroup, err := client.Group.Create().
		SetName("Admins").
		SetMaxStorage(1024 * 1024).
		SetPermissions(adminPerms).
		SetStoragePolicyID(policy.ID).
		Save(ctx)
	require.NoError(t, err)

	userPerms := &boolset.BooleanSet{}
	userGroup, err := client.Group.Create().
		SetName("Users").
		SetMaxStorage(1024 * 1024).
		SetPermissions(userPerms).
		SetStoragePolicyID(policy.ID).
		Save(ctx)
	require.NoError(t, err)

	// Group ID 3 is AnonymousGroupID in Cloudreve schema order.
	_, err = client.Group.Create().
		SetName("Anonymous").
		SetMaxStorage(0).
		SetPermissions(&boolset.BooleanSet{}).
		Save(ctx)
	require.NoError(t, err)

	editorGroup, err := client.Group.Create().
		SetName("Editors").
		SetMaxStorage(2 * 1024 * 1024).
		SetPermissions(userPerms).
		SetStoragePolicyID(policy.ID).
		Save(ctx)
	require.NoError(t, err)

	adminUser, err := client.User.Create().
		SetEmail("admin@example.com").
		SetNick("Admin").
		SetStatus(user.StatusActive).
		SetGroup(adminGroup).
		Save(ctx)
	require.NoError(t, err)
	adminUser.Edges.Group = adminGroup

	regularUser, err := client.User.Create().
		SetEmail("member@example.com").
		SetNick("Member").
		SetStatus(user.StatusActive).
		SetGroup(userGroup).
		Save(ctx)
	require.NoError(t, err)
	regularUser.Edges.Group = userGroup

	hasher, err := hashid.New("m4a-unit-salt")
	require.NoError(t, err)
	logger := logging.NewConsoleLogger(logging.LevelError)
	kv := cache.NewMemoStore("", logger)
	hotKV := cache.NewTwoTierStore(kv, cache.WithL1MaxEntries(128), cache.WithL1TTL(time.Minute))
	settings := m4aTestSettings{defaultGroup: userGroup.ID, allowPrivate: true}
	auditCli := inventory.NewAuditLogClient(client)
	auditRec := audit.NewRecorder(auditCli, logger)
	t.Cleanup(func() { auditRec.Shutdown(context.Background()) })

	reg := metrics.NewRegistry()
	dep := &m4aTestDep{
		client:     client,
		hasher:     hasher,
		logger:     logger,
		kv:         kv,
		hotKV:      hotKV,
		settings:   settings,
		locks:      lock.NewMemLS(hasher, logger),
		tokenAuth:  auth.NewTokenAuth(hasher, settings, []byte("m4a-jwt-secret"), inventory.NewUserClient(client), logger, kv),
		auditRec:   auditRec,
		metricsReg: reg,
	}
	return dep, policy, storageRoot, adminGroup, userGroup, editorGroup, adminUser, regularUser
}

func makeTestRSAMaterial(t *testing.T) (*rsa.PrivateKey, string) {
	t.Helper()
	priv, err := rsa.GenerateKey(rand.Reader, 2048)
	require.NoError(t, err)
	jwks := map[string]any{
		"keys": []map[string]any{
			{
				"kty": "RSA",
				"alg": "RS256",
				"use": "sig",
				"kid": "k1",
				"n":   base64.RawURLEncoding.EncodeToString(priv.PublicKey.N.Bytes()),
				"e":   base64.RawURLEncoding.EncodeToString(big.NewInt(int64(priv.PublicKey.E)).Bytes()),
			},
		},
	}
	raw, err := json.Marshal(jwks)
	require.NoError(t, err)
	return priv, string(raw)
}

func TestOIDCServiceFlowAdminProtectionAndReplayGuard(t *testing.T) {
	dep, _, _, adminGroup, userGroup, editorGroup, adminUser, _ := newM4AServiceFixture(t)
	priv, jwksBody := makeTestRSAMaterial(t)

	var (
		capturedChallenge string
		capturedNonce     string
		mockGroups        = []string{"editors"}
		mockEmail         = "oidc-new@example.test"
		mockSub           = "sub-oidc-1"
		emailVerified     = true
	)

	mockHTTP := &http.Client{
		Timeout: 2 * time.Second,
		Transport: m4aRoundTripFunc(func(r *http.Request) (*http.Response, error) {
			rec := httptest.NewRecorder()
			switch r.URL.Path {
			case "/.well-known/openid-configuration":
				_ = json.NewEncoder(rec).Encode(map[string]any{
					"issuer":                 "https://idp.example.test",
					"authorization_endpoint": "https://idp.example.test/authorize",
					"token_endpoint":         "https://idp.example.test/token",
					"userinfo_endpoint":      "https://idp.example.test/userinfo",
					"jwks_uri":               "https://idp.example.test/jwks.json",
				})
			case "/jwks.json":
				_, _ = rec.WriteString(jwksBody)
			case "/token":
				bodyBytes, _ := io.ReadAll(r.Body)
				form, _ := url.ParseQuery(string(bodyBytes))
				sum := sha256.Sum256([]byte(form.Get("code_verifier")))
				require.Equal(t, capturedChallenge, base64.RawURLEncoding.EncodeToString(sum[:]))

				idTok := jwt.NewWithClaims(jwt.SigningMethodRS256, jwt.MapClaims{
					"iss":            "https://idp.example.test",
					"sub":            mockSub,
					"aud":            "client-id-1",
					"nonce":          capturedNonce,
					"email":          mockEmail,
					"email_verified": emailVerified,
					"name":           "OIDC Tester",
					"groups":         mockGroups,
					"exp":            time.Now().Add(time.Hour).Unix(),
					"iat":            time.Now().Unix(),
				})
				idTok.Header["kid"] = "k1"
				signed, signErr := idTok.SignedString(priv)
				require.NoError(t, signErr)
				_ = json.NewEncoder(rec).Encode(map[string]any{
					"access_token": "idp-access-tok",
					"token_type":   "Bearer",
					"id_token":     signed,
				})
			case "/userinfo":
				_ = json.NewEncoder(rec).Encode(map[string]any{
					"sub":            mockSub,
					"email":          mockEmail,
					"email_verified": emailVerified,
					"name":           "OIDC Tester",
					"groups":         mockGroups,
				})
			default:
				rec.WriteHeader(http.StatusNotFound)
			}
			return rec.Result(), nil
		}),
	}

	ctx := WithOIDCHTTPClient(context.Background(), mockHTTP)
	ctx = context.WithValue(ctx, dependency.DepCtx{}, dep)
	ctx = context.WithValue(ctx, inventory.UserCtx{}, adminUser)

	// Discover endpoints via service
	doc, err := DiscoverOIDCProvider(ctx, &DiscoverOIDCInput{IssuerURL: "https://idp.example.test"})
	require.NoError(t, err)
	require.Equal(t, "https://idp.example.test/token", doc.TokenEndpoint)

	// Create provider with group mapping
	autoReg := true
	allowLink := true
	createdProv, err := CreateOIDCProvider(ctx, &CreateOIDCProviderInput{
		Slug:             "authentik-team",
		Name:             "Authentik SSO",
		ProviderType:     string(oidcprovider.ProviderTypeAuthentik),
		IssuerURL:        "https://idp.example.test",
		ClientID:         "client-id-1",
		ClientSecret:     "super-secret-value",
		AutoRegister:     &autoReg,
		AllowLinkByEmail: &allowLink,
		DefaultGroupID:   &userGroup.ID,
		GroupClaim:       "groups",
		GroupMapping: map[string]int{
			"editors": editorGroup.ID,
			"admins":  adminGroup.ID,
		},
	})
	require.NoError(t, err)
	require.True(t, createdProv.HasSecret)
	require.Equal(t, "authentik-team", createdProv.Slug)

	// Public providers must never leak secret
	pubs, err := ListEnabledOIDCProviders(ctx)
	require.NoError(t, err)
	require.Len(t, pubs, 1)
	pubBytes, _ := json.Marshal(pubs)
	require.NotContains(t, string(pubBytes), "super-secret-value")

	// Start login -> verify PKCE + nonce -> complete callback
	authURL, stateOut, err := StartOIDCLogin(ctx, "authentik-team", "/drive/docs", "https://example.com")
	require.NoError(t, err)
	require.NotEmpty(t, stateOut)
	parsedAuth, err := url.Parse(authURL)
	require.NoError(t, err)
	q := parsedAuth.Query()
	require.Equal(t, "S256", q.Get("code_challenge_method"))
	capturedChallenge = q.Get("code_challenge")
	capturedNonce = q.Get("nonce")
	state := q.Get("state")
	require.Equal(t, stateOut, state)

	cbRes, err := HandleOIDCCallback(ctx, "authentik-team", "auth-code-1", state, "https://example.com")
	require.NoError(t, err)
	require.NotEmpty(t, cbRes.Login.Token.AccessToken)
	require.Equal(t, "/drive/docs", cbRes.Redirect)

	createdUser, err := dep.UserClient().GetByEmail(ctx, "oidc-new@example.test")
	require.NoError(t, err)
	require.Equal(t, editorGroup.ID, createdUser.GroupUsers)

	// Replaying the same state must fail
	_, err = HandleOIDCCallback(ctx, "authentik-team", "auth-code-1", state, "https://example.com")
	require.Error(t, err)

	// Single-use exchange code
	exch, err := ExchangeOIDCCode(ctx, cbRes.ExchangeCode)
	require.NoError(t, err)
	require.Equal(t, "/drive/docs", exch.Redirect)
	_, err = ExchangeOIDCCode(ctx, cbRes.ExchangeCode)
	require.Error(t, err)

	// Admin downgrade protection: existing admin logging in via email link with "editors" group
	mockSub = "sub-admin-link"
	mockEmail = adminUser.Email
	mockGroups = []string{"editors"}
	authURL2, _, err := StartOIDCLogin(ctx, "authentik-team", "", "https://example.com")
	require.NoError(t, err)
	q2, _ := url.ParseQuery(strings.SplitN(authURL2, "?", 2)[1])
	capturedChallenge = q2.Get("code_challenge")
	capturedNonce = q2.Get("nonce")

	_, err = HandleOIDCCallback(ctx, "authentik-team", "auth-code-2", q2.Get("state"), "https://example.com")
	require.NoError(t, err)

	reloadedAdmin, err := dep.UserClient().GetByID(ctx, adminUser.ID)
	require.NoError(t, err)
	require.Equal(t, adminGroup.ID, reloadedAdmin.GroupUsers, "admin must never be downgraded by OIDC group mapping")

	require.NoError(t, dep.AuditRecorder().Flush(ctx))
	audits, err := ListAuditLogs(ctx, &AuditLogFilterInput{Action: "auth.oidc_login", Outcome: "success", Page: 1, PageSize: 20})
	require.NoError(t, err)
	require.Len(t, audits.Items, 2)
	deniedAudits, err := ListAuditLogs(ctx, &AuditLogFilterInput{Action: "auth.oidc_login", Outcome: "denied", Page: 1, PageSize: 20})
	require.NoError(t, err)
	require.Len(t, deniedAudits.Items, 1)
}

func TestScrubDryRunAndRepairRespectsGracePeriodAndFixesDrift(t *testing.T) {
	dep, policy, storageRoot, _, _, _, adminUser, regularUser := newM4AServiceFixture(t)
	ctx := context.WithValue(context.Background(), dependency.DepCtx{}, dep)
	ctx = context.WithValue(ctx, inventory.UserCtx{}, adminUser)

	policySubdir := filepath.Join(storageRoot, "2")
	require.NoError(t, os.MkdirAll(policySubdir, 0o755))

	// 1. Valid file on disk
	validAbs := filepath.Join(policySubdir, "valid.bin")
	validRel := filepath.ToSlash(validAbs)
	require.NoError(t, os.WriteFile(validAbs, []byte("hello-valid"), 0o644))
	validEntity, err := dep.DBClient().Entity.Create().
		SetType(int(types.EntityTypeVersion)).
		SetSource(validRel).
		SetSize(11).
		SetReferenceCount(1).
		SetStoragePolicyEntities(policy.ID).
		SetCreatedBy(regularUser.ID).
		Save(ctx)
	require.NoError(t, err)
	_, err = dep.DBClient().File.Create().
		SetName("valid.bin").
		SetType(int(types.FileTypeFile)).
		SetOwner(regularUser).
		SetPrimaryEntity(validEntity.ID).
		AddEntities(validEntity).
		Save(ctx)
	require.NoError(t, err)

	// 2. Drifted refcount file (ReferenceCount=7, real edges=1)
	driftAbs := filepath.Join(policySubdir, "drift.bin")
	driftRel := filepath.ToSlash(driftAbs)
	require.NoError(t, os.WriteFile(driftAbs, []byte("drift"), 0o644))
	driftEntity, err := dep.DBClient().Entity.Create().
		SetType(int(types.EntityTypeVersion)).
		SetSource(driftRel).
		SetSize(5).
		SetReferenceCount(7).
		SetStoragePolicyEntities(policy.ID).
		SetCreatedBy(regularUser.ID).
		Save(ctx)
	require.NoError(t, err)
	_, err = dep.DBClient().File.Create().
		SetName("drift.bin").
		SetType(int(types.FileTypeFile)).
		SetOwner(regularUser).
		SetPrimaryEntity(driftEntity.ID).
		AddEntities(driftEntity).
		Save(ctx)
	require.NoError(t, err)

	// 3. Missing physical entity in DB (properly linked with ReferenceCount=1)
	missingRel := filepath.ToSlash(filepath.Join(policySubdir, "missing.bin"))
	missingEntity, err := dep.DBClient().Entity.Create().
		SetType(int(types.EntityTypeVersion)).
		SetSource(missingRel).
		SetSize(123).
		SetReferenceCount(1).
		SetStoragePolicyEntities(policy.ID).
		SetCreatedBy(regularUser.ID).
		Save(ctx)
	require.NoError(t, err)
	_, err = dep.DBClient().File.Create().
		SetName("missing.bin").
		SetType(int(types.FileTypeFile)).
		SetOwner(regularUser).
		SetPrimaryEntity(missingEntity.ID).
		AddEntities(missingEntity).
		Save(ctx)
	require.NoError(t, err)

	// 4. Old orphan file (>10m)
	orphanOldAbs := filepath.Join(policySubdir, "orphan-old.bin")
	require.NoError(t, os.WriteFile(orphanOldAbs, []byte("orphan-bytes-here"), 0o644))
	oldTime := time.Now().Add(-2 * time.Hour)
	require.NoError(t, os.Chtimes(orphanOldAbs, oldTime, oldTime))

	// 5. Recent file within 10-minute grace window (must be skipped!)
	recentAbs := filepath.Join(policySubdir, "orphan-recent.bin")
	require.NoError(t, os.WriteFile(recentAbs, []byte("recent"), 0o644))

	// 6. Active upload session physical path & entity (must be skipped in both missing & orphan checks!)
	activeUploadAbs := filepath.Join(policySubdir, "active-upload.bin")
	require.NoError(t, os.WriteFile(activeUploadAbs, []byte("in-flight"), 0o644))
	require.NoError(t, os.Chtimes(activeUploadAbs, oldTime, oldTime))
	sessID := uuid.Must(uuid.NewV4())
	_, err = dep.DBClient().Entity.Create().
		SetType(int(types.EntityTypeVersion)).
		SetSource(filepath.ToSlash(activeUploadAbs)).
		SetSize(9).
		SetReferenceCount(0).
		SetUploadSessionID(sessID).
		SetStoragePolicyEntities(policy.ID).
		SetCreatedBy(regularUser.ID).
		Save(ctx)
	require.NoError(t, err)
	require.NoError(t, dep.KV().Set(manager.UploadSessionCachePrefix+sessID.String(), "active", 3600))

	// 7. Existing quarantine directory must always be skipped
	qDir := filepath.Join(policySubdir, ".pagenest-quarantine", "run-0")
	require.NoError(t, os.MkdirAll(qDir, 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(qDir, "old.bin"), []byte("kept"), 0o644))

	// Dry-run scrub
	dryRun, err := TriggerScrub(ctx, &TriggerScrubInput{PolicyID: &policy.ID, Mode: "dry_run"})
	require.NoError(t, err)
	require.Equal(t, string(storagescrubrun.StatusCompleted), dryRun.Status)
	require.Equal(t, int64(4), dryRun.ScannedEntities)
	require.Equal(t, int64(1), dryRun.MissingPhysicalCount)
	require.Equal(t, int64(1), dryRun.RefcountDriftCount)
	require.Equal(t, int64(1), dryRun.OrphanFileCount)
	require.Equal(t, int64(len("orphan-bytes-here")), dryRun.OrphanBytes)
	require.FileExists(t, orphanOldAbs)
	require.FileExists(t, recentAbs)
	require.FileExists(t, activeUploadAbs)

	// Repair: fix refcounts + quarantine orphans
	repairRun, err := TriggerScrub(ctx, &TriggerScrubInput{
		PolicyID:          &policy.ID,
		Mode:              "repair",
		FixRefcounts:      true,
		QuarantineOrphans: true,
	})
	require.NoError(t, err)
	require.Equal(t, int64(2), repairRun.RepairedCount)

	updatedDrift, err := dep.DBClient().Entity.Query().Where(entity.ID(driftEntity.ID)).Only(ctx)
	require.NoError(t, err)
	require.Equal(t, 1, updatedDrift.ReferenceCount)
	require.NoFileExists(t, orphanOldAbs)
	require.FileExists(t, recentAbs)
	require.FileExists(t, activeUploadAbs)
}

func TestSettingRedactionAndMetricsAndDeadLetterRetry(t *testing.T) {
	dep, _, _, _, _, _, adminUser, regularUser := newM4AServiceFixture(t)
	ctx := context.WithValue(context.Background(), dependency.DepCtx{}, dep)
	ctx = context.WithValue(ctx, inventory.UserCtx{}, adminUser)

	// Rotate metrics token & verify GetSetting hides prometheus_metrics_token
	tokRes, err := UpdateMetricsToken(ctx, "rotate")
	require.NoError(t, err)
	require.True(t, tokRes.Configured)
	require.True(t, strings.HasPrefix(tokRes.Token, "pnm_"))
	require.True(t, VerifyMetricsBearerToken(ctx, "Bearer "+tokRes.Token))
	require.False(t, VerifyMetricsBearerToken(ctx, "Bearer wrong-token"))

	gin.SetMode(gin.TestMode)
	r := gin.New()
	r.ContextWithFallback = true
	var (
		gotSettings map[string]string
		getErr      error
		setErr      error
	)
	r.POST("/settings-test", func(gc *gin.Context) {
		util.WithValue(gc, dependency.DepCtx{}, dep)
		util.WithValue(gc, inventory.UserCtx{}, adminUser)

		getSvc := admin.GetSettingService{Keys: []string{"siteURL", "prometheus_metrics_token", "secret_key"}}
		gotSettings, getErr = getSvc.GetSetting(gc)

		setSvc := admin.SetSettingService{Settings: map[string]string{
			"siteName":       "PageNest Test",
			"webhook_secret": "super-secret-dont-log",
		}}
		_, setErr = setSvc.SetSetting(gc)
	})
	r.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodPost, "https://example.com/settings-test", nil))
	require.NoError(t, getErr)
	require.NoError(t, setErr)
	_, hasMetricsTok := gotSettings["prometheus_metrics_token"]
	_, hasSecretKey := gotSettings["secret_key"]
	require.False(t, hasMetricsTok)
	require.False(t, hasSecretKey)
	require.NoError(t, dep.AuditRecorder().Flush(ctx))

	settingLogs, err := ListAuditLogs(ctx, &AuditLogFilterInput{Action: "admin.setting_update", Page: 1, PageSize: 10})
	require.NoError(t, err)
	require.Len(t, settingLogs.Items, 1)
	rawDetails, _ := json.Marshal(settingLogs.Items[0].Details)
	require.NotContains(t, string(rawDetails), "super-secret-dont-log")
	require.Contains(t, string(rawDetails), "webhook_secret")

	// Register retryable task factory and attach recycle queue
	queue.RegisterResumableTaskFactory(queue.ExplicitEntityRecycleTaskType, func(m *ent.Task) queue.Task {
		return &m4aStubRetryTask{
			InMemoryTask: &queue.InMemoryTask{
				DBTask: &queue.DBTask{Task: m, DirectOwner: regularUser},
			},
		}
	})
	recycleQ := queue.New(dep.Logger(), dep.TaskClient(), queue.NewTaskRegistry(), dep, queue.WithWorkerCount(1))
	dep.recycleQueue = recycleQ

	failedTask, err := dep.DBClient().Task.Create().
		SetType(queue.ExplicitEntityRecycleTaskType).
		SetStatus(task.StatusError).
		SetCorrelationID(uuid.Must(uuid.NewV4())).
		SetUser(regularUser).
		SetPublicState(&types.TaskPublicState{Error: "boom", RetryCount: 3}).
		Save(ctx)
	require.NoError(t, err)
	require.NotZero(t, failedTask.ID)

	deadList, err := ListDeadLetterTasks(ctx, 1, 20, "", "")
	require.NoError(t, err)
	require.Len(t, deadList.Items, 1)
	require.Equal(t, "boom", deadList.Items[0].Error)

	retried, err := RetryDeadLetterTask(ctx, deadList.Items[0].ID)
	require.NoError(t, err)
	require.Equal(t, string(task.StatusQueued), retried.Status)
	require.Equal(t, 0, retried.RetryCount)

	// Prometheus metrics text format check
	promText, err := CollectPrometheusMetrics(ctx)
	require.NoError(t, err)
	require.Contains(t, promText, "pagenest_build_info{")
	require.Contains(t, promText, "pagenest_db_users_total 2")
	require.Contains(t, promText, "pagenest_cache_l1_hits_total")
}

type m4aStubRetryTask struct {
	*queue.InMemoryTask
}

func (t *m4aStubRetryTask) Do(context.Context) (task.Status, error) {
	return task.StatusCompleted, nil
}
