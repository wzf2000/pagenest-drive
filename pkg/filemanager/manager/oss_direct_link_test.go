package manager

import (
	"context"
	"net/url"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/cloudreve/Cloudreve/v4/application/dependency"
	"github.com/cloudreve/Cloudreve/v4/ent/user"
	"github.com/cloudreve/Cloudreve/v4/inventory"
	"github.com/cloudreve/Cloudreve/v4/inventory/types"
	"github.com/cloudreve/Cloudreve/v4/pkg/boolset"
	"github.com/cloudreve/Cloudreve/v4/pkg/cache"
	"github.com/cloudreve/Cloudreve/v4/pkg/conf"
	"github.com/cloudreve/Cloudreve/v4/pkg/filemanager/fs"
	"github.com/cloudreve/Cloudreve/v4/pkg/filemanager/fs/mime"
	"github.com/cloudreve/Cloudreve/v4/pkg/filemanager/lock"
	"github.com/cloudreve/Cloudreve/v4/pkg/hashid"
	"github.com/cloudreve/Cloudreve/v4/pkg/logging"
	"github.com/cloudreve/Cloudreve/v4/pkg/request"
	"github.com/cloudreve/Cloudreve/v4/pkg/setting"
)

type ossLinkSettings struct{ davRecoverySettings }

func (ossLinkSettings) SiteURL(context.Context) *url.URL {
	return &url.URL{Scheme: "https", Host: "site.example.test"}
}
func (ossLinkSettings) EntityUrlCacheMargin(context.Context) int { return 5 }

type ossLinkDependencies struct{ *davRecoveryDep }

func (*ossLinkDependencies) SettingProvider() setting.Provider              { return ossLinkSettings{} }
func (*ossLinkDependencies) RequestClient(...request.Option) request.Client { return nil }
func (*ossLinkDependencies) MimeDetector(context.Context) mime.MimeDetector { return nil }
func (d *ossLinkDependencies) DirectLinkClient() inventory.DirectLinkClient {
	return inventory.NewDirectLinkClient(d.client, conf.SQLiteDB, d.hasher)
}

// Exercise the actual manager/DBFS + SQLite link record and OSS signer. The
// hostnames only label generated URLs and must never be contacted.
func TestOSSDirectLinksPreservePermanentAddress(t *testing.T) {
	for _, tc := range []struct {
		name, mode string
		private    bool
		redirect   bool
	}{
		{"private-v4", "v4", true, true},
		{"private-legacy", "", true, false},
		{"public-v4", "v4", false, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			client := davOpenRecoveryDB(t, filepath.Join(t.TempDir(), "direct-link.db"))
			if err := client.Schema.Create(ctx); err != nil {
				t.Fatal(err)
			}
			policy, err := client.StoragePolicy.Create().SetType(types.PolicyTypeOss).SetName(tc.name).
				SetServer("https://objects.example.test").SetBucketName("ext-test-bucket").SetIsPrivate(tc.private).
				SetAccessKey("synthetic-link-ak").SetSecretKey("synthetic-link-secret").
				SetSettings(&types.PolicySetting{OSSSignatureVersion: tc.mode, Region: "cn-hangzhou"}).Save(ctx)
			if err != nil {
				t.Fatal(err)
			}
			group, err := client.Group.Create().SetName("synthetic").SetStoragePolicyID(policy.ID).
				SetPermissions(&boolset.BooleanSet{}).SetSettings(&types.GroupSetting{RedirectedSource: false}).Save(ctx)
			if err != nil {
				t.Fatal(err)
			}
			owner, err := client.User.Create().SetEmail("owner@direct-link.test").SetNick("synthetic").
				SetGroup(group).SetStatus(user.StatusActive).Save(ctx)
			if err != nil {
				t.Fatal(err)
			}
			owner.Edges.Group = group
			root, err := client.File.Create().SetName("").SetType(int(types.FileTypeFolder)).SetOwner(owner).Save(ctx)
			if err != nil {
				t.Fatal(err)
			}
			f, err := client.File.Create().SetName("fixture.jpg").SetType(int(types.FileTypeFile)).SetSize(11).
				SetOwner(owner).SetParent(root).Save(ctx)
			if err != nil {
				t.Fatal(err)
			}
			e, err := client.Entity.Create().SetType(int(types.EntityTypeVersion)).SetSource("synthetic/fixture.jpg").SetSize(11).
				SetStoragePolicy(policy).SetUser(owner).AddFile(f).Save(ctx)
			if err != nil {
				t.Fatal(err)
			}
			if err := client.File.UpdateOne(f).SetPrimaryEntity(e.ID).Exec(ctx); err != nil {
				t.Fatal(err)
			}
			hasher, err := hashid.New("oss-direct-link-fixture")
			if err != nil {
				t.Fatal(err)
			}
			logger := logging.NewConsoleLogger(logging.LevelError)
			dep := &ossLinkDependencies{&davRecoveryDep{client: client, hasher: hasher, logger: logger,
				kv: cache.NewMemoStore("", logger), locks: lock.NewMemLS(hasher, logger)}}
			ctx = context.WithValue(ctx, dependency.DepCtx{}, dep)
			ctx = context.WithValue(ctx, inventory.UserCtx{}, owner)
			ctx = context.WithValue(ctx, logging.LoggerCtx{}, logger)
			fm := NewFileManager(dep, owner)
			defer fm.Recycle()
			uri, err := fs.NewUriFromString("cloudreve://my/fixture.jpg")
			if err != nil {
				t.Fatal(err)
			}
			links, err := fm.GetDirectLink(ctx, uri)
			if err != nil || len(links) != 1 {
				t.Fatalf("direct links: len=%d, err=%v", len(links), err)
			}
			u, err := url.Parse(links[0].Url)
			if err != nil {
				t.Fatal(err)
			}
			records, err := client.DirectLink.Query().All(ctx)
			if err != nil {
				t.Fatal(err)
			}
			if !tc.redirect {
				if len(records) != 0 || u.Host != "ext-test-bucket.objects.example.test" || u.Path != "/synthetic/fixture.jpg" {
					t.Fatal("legacy/private or V4/public source must remain a direct provider link")
				}
				if tc.private && (u.Query().Get("OSSAccessKeyId") != "synthetic-link-ak" || u.Query().Get("Signature") == "") {
					t.Fatal("legacy private link lost V1 signing")
				}
				if !tc.private && u.RawQuery != "" {
					t.Fatal("public V4 direct link must not include auth fields")
				}
				return
			}
			if u.Host != "site.example.test" || u.RawQuery != "" || len(records) != 1 || records[0].FileID != f.ID {
				t.Fatal("private V4 link must use the site and persist its file association")
			}
			hash := hashid.EncodeSourceLinkID(hasher, records[0].ID)
			if u.Path != "/f/"+hash+"/fixture.jpg" {
				t.Fatalf("unexpected permanent direct-link route: %s", u.Path)
			}
			second, err := fm.GetDirectLink(ctx, uri)
			if err != nil || len(second) != 1 || second[0].Url != links[0].Url {
				t.Fatal("a repeated private V4 request did not reuse the permanent link")
			}
			// Match the direct-link controller's eager loading, then use the
			// resolved record to mint a bounded provider URL at redirect time.
			ctx = context.WithValue(ctx, inventory.LoadDirectLinkFile{}, true)
			ctx = context.WithValue(ctx, inventory.LoadFileEntity{}, true)
			ctx = context.WithValue(ctx, inventory.LoadFileUser{}, true)
			ctx = context.WithValue(ctx, inventory.LoadUserGroup{}, true)
			record, err := dep.DirectLinkClient().GetByNameID(ctx, records[0].ID, "fixture.jpg")
			if err != nil {
				t.Fatal(err)
			}
			until := time.Now().Add(15 * 24 * time.Hour)
			location, expiry, err := fm.GetUrlForRedirectedDirectLink(ctx, record, fs.WithUrlExpire(&until))
			if err != nil || expiry == nil || expiry.After(time.Now().Add(7*24*time.Hour)) {
				t.Fatalf("redirect did not mint a bounded URL: expiry=%v, err=%v", expiry, err)
			}
			provider, err := url.Parse(location)
			if err != nil {
				t.Fatal(err)
			}
			seconds, ttlErr := strconv.Atoi(provider.Query().Get("x-oss-expires"))
			if provider.Host != "ext-test-bucket.objects.example.test" || provider.Path != "/synthetic/fixture.jpg" ||
				!strings.Contains(provider.Query().Get("x-oss-credential"), "/cn-hangzhou/oss/") || ttlErr != nil || seconds < 1 || seconds > 604800 {
				t.Fatal("redirect did not issue a short-lived V4 URL for the original object")
			}
		})
	}
}
