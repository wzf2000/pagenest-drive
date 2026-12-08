package webdav

import (
	"context"
	"path/filepath"
	"testing"
	"time"

	"entgo.io/ent/dialect/sql"
	"github.com/cloudreve/Cloudreve/v4/ent"
	"github.com/cloudreve/Cloudreve/v4/ent/file"
	"github.com/cloudreve/Cloudreve/v4/ent/user"
	"github.com/cloudreve/Cloudreve/v4/inventory"
	"github.com/cloudreve/Cloudreve/v4/inventory/types"
	"github.com/cloudreve/Cloudreve/v4/pkg/boolset"
	"github.com/cloudreve/Cloudreve/v4/pkg/cache"
	"github.com/cloudreve/Cloudreve/v4/pkg/conf"
	"github.com/cloudreve/Cloudreve/v4/pkg/filemanager/fs"
	"github.com/cloudreve/Cloudreve/v4/pkg/filemanager/fs/dbfs"
	"github.com/cloudreve/Cloudreve/v4/pkg/filemanager/lock"
	"github.com/cloudreve/Cloudreve/v4/pkg/filemanager/manager"
	"github.com/cloudreve/Cloudreve/v4/pkg/hashid"
	"github.com/cloudreve/Cloudreve/v4/pkg/logging"
	"github.com/cloudreve/Cloudreve/v4/pkg/setting"
)

type davAliasSettings struct{ setting.Provider }

func (davAliasSettings) DBFS(context.Context) *setting.DBFS { return &setting.DBFS{MaxPageSize: 1000} }

type davAliasPolicies struct {
	inventory.StoragePolicyClient
	policy *ent.StoragePolicy
}

func (p davAliasPolicies) GetByGroup(context.Context, *ent.Group) (*ent.StoragePolicy, error) {
	return p.policy, nil
}

func (p davAliasPolicies) SetClient(client *ent.Client) inventory.TxOperator {
	p.StoragePolicyClient = inventory.NewStoragePolicyClient(client, nil)
	return p
}

// Route the real DAV handler through the real SQLite-backed DBFS. The adapter
// supplies only the manager forwarding layer; no translation, lock or mutation
// result is fabricated, and no physical object/service is involved.
type davAliasManager struct {
	manager.FileManager
	storage fs.FileSystem
}

func (m davAliasManager) SharedAddressTranslation(c context.Context, u *fs.URI, o ...fs.Option) (fs.File, *fs.URI, error) {
	return m.storage.SharedAddressTranslation(c, u, o...)
}
func (m davAliasManager) Lock(c context.Context, d time.Duration, u *ent.User, z bool, a lock.Application, p *fs.URI, t string) (fs.LockSession, error) {
	return m.storage.Lock(c, d, u, z, a, p, t)
}
func (m davAliasManager) Unlock(c context.Context, t ...string) error {
	return m.storage.Unlock(c, t...)
}
func (m davAliasManager) ConfirmLock(c context.Context, a fs.File, p *fs.URI, t ...string) (func(), fs.LockSession, error) {
	return m.storage.ConfirmLock(c, a, p, t...)
}
func (m davAliasManager) MoveOrCopy(c context.Context, s []*fs.URI, d *fs.URI, copy bool) error {
	return m.storage.MoveOrCopy(c, s, d, copy)
}

func TestDAVCopyMoveSymbolicLeafUsesResolvedParent(t *testing.T) {
	for _, scenario := range []struct {
		method string
		share  bool
	}{
		{method: "COPY"}, {method: "MOVE"},
		{method: "COPY", share: true}, {method: "MOVE", share: true},
	} {
		name := scenario.method + "/legacy-my-redirect"
		if scenario.share {
			name = scenario.method + "/public-share-shortcut"
		}
		t.Run(name, func(t *testing.T) {
			method := scenario.method
			ctx := context.Background()
			driver, err := sql.Open("sqlite3", filepath.Join(t.TempDir(), "alias.db"))
			if err != nil {
				t.Fatal(err)
			}
			driver.DB().SetMaxOpenConns(1)
			client := ent.NewClient(ent.Driver(driver))
			t.Cleanup(func() { _ = client.Close() })
			if err = client.Schema.Create(ctx); err != nil {
				t.Fatal(err)
			}
			hasher, err := hashid.New("real-alias-dav")
			if err != nil {
				t.Fatal(err)
			}
			policy, err := client.StoragePolicy.Create().SetName("alias-test").SetType("local").Save(ctx)
			if err != nil {
				t.Fatal(err)
			}
			group, err := client.Group.Create().SetName("alias-test").SetPermissions(&boolset.BooleanSet{}).SetMaxStorage(100000).SetSettings(&types.GroupSetting{MaxWalkedFiles: 1000}).SetStoragePolicyID(policy.ID).Save(ctx)
			if err != nil {
				t.Fatal(err)
			}
			u, err := client.User.Create().SetEmail("alias@example.test").SetNick("synthetic-alias-owner").SetGroup(group).SetStatus(user.StatusActive).Save(ctx)
			if err != nil {
				t.Fatal(err)
			}
			u.Edges.Group = group
			u.Edges.DavAccounts = []*ent.DavAccount{{URI: "cloudreve://my"}}
			root, err := client.File.Create().SetName("").SetType(int(types.FileTypeFolder)).SetOwner(u).Save(ctx)
			if err != nil {
				t.Fatal(err)
			}
			destination, err := client.File.Create().SetName("actual").SetType(int(types.FileTypeFolder)).SetOwner(u).SetParent(root).Save(ctx)
			if err != nil {
				t.Fatal(err)
			}
			document := func(parent *ent.File, name string, size int64) (*ent.File, *ent.Entity) {
				t.Helper()
				f, e := client.File.Create().SetName(name).SetType(int(types.FileTypeFile)).SetSize(size).SetOwner(u).SetParent(parent).Save(ctx)
				if e != nil {
					t.Fatal(e)
				}
				obj, e := client.Entity.Create().SetType(int(types.EntityTypeVersion)).SetSource("synthetic-" + name).SetSize(size).SetStoragePolicy(policy).SetUser(u).AddFile(f).Save(ctx)
				if e != nil {
					t.Fatal(e)
				}
				if e = client.File.UpdateOne(f).SetPrimaryEntity(obj.ID).Exec(ctx); e != nil {
					t.Fatal(e)
				}
				if e = client.User.UpdateOne(u).AddStorage(size).Exec(ctx); e != nil {
					t.Fatal(e)
				}
				return f, obj
			}
			source, sourceEntity := document(root, "source.txt", 13)
			unrelated, unrelatedEntity := document(root, "target.txt", 5)
			oldTarget, oldTargetEntity := document(destination, "target.txt", 7)
			redirect := "cloudreve://my/actual/target.txt"
			if scenario.share {
				// Public shortcut validation permits share URIs, not raw my
				// redirects. Use a real owned share and the real ShareClient:
				// its read-only destination must be rejected without mutating
				// the same-named unrelated file in the request's raw parent.
				share, e := client.Share.Create().SetFile(destination).SetUser(u).
					SetProps(&types.ShareProps{ShareView: true}).Save(ctx)
				if e != nil {
					t.Fatal(e)
				}
				redirect = "cloudreve://" + hashid.EncodeShareID(hasher, share.ID) + "@share/target.txt"
			}
			alias, err := client.File.Create().SetName("leaf-alias").SetType(int(types.FileTypeFile)).SetIsSymbolic(true).SetOwner(u).SetParent(root).Save(ctx)
			if err != nil {
				t.Fatal(err)
			}
			if _, err = client.Metadata.Create().SetName(dbfs.MetadataSharedRedirect).SetValue(redirect).SetIsPublic(true).SetFile(alias).Save(ctx); err != nil {
				t.Fatal(err)
			}
			u, err = client.User.Get(ctx, u.ID)
			if err != nil {
				t.Fatal(err)
			}
			u.Edges.Group = group
			u.Edges.DavAccounts = []*ent.DavAccount{{URI: "cloudreve://my"}}
			logger := logging.NewConsoleLogger(logging.LevelError)
			storage := dbfs.NewDatabaseFS(u, inventory.NewFileClient(client, conf.SQLiteDB, hasher), inventory.NewShareClient(client, conf.SQLiteDB, hasher), logger, lock.NewMemLS(hasher, logger), davAliasSettings{}, davAliasPolicies{StoragePolicyClient: inventory.NewStoragePolicyClient(client, nil), policy: policy}, hasher, inventory.NewUserClient(client), cache.NewMemoStore("", logger), cache.NewMemoStore("", logger), nil)
			defer storage.Recycle()
			var headers map[string]string
			if scenario.share {
				// Confirm a valid lock through the owner's real path. Without
				// If, share navigation rejects Lock before the vulnerable raw
				// parent/name mix can reach DBFS, so that would not regress the
				// public shortcut bug. ConfirmLock resolves this same owner path
				// from the actual share file and can legitimately confirm it.
				lockOwnerPath := func(raw string) string {
					t.Helper()
					uri, e := fs.NewUriFromString(raw)
					if e != nil {
						t.Fatal(e)
					}
					session, e := storage.Lock(ctx, time.Hour, u, false, lock.Application{Type: string(fs.ApplicationDAV)}, uri, "")
					if e != nil {
						t.Fatal(e)
					}
					token := session.LastToken()
					deferUnlock := token
					t.Cleanup(func() { _ = storage.Unlock(ctx, deferUnlock) })
					return "<" + token + ">"
				}
				conditions := lockOwnerPath("cloudreve://my/actual/target.txt")
				if method == "MOVE" {
					conditions = lockOwnerPath("cloudreve://my/source.txt") + " " + conditions
				}
				headers = map[string]string{"If": "(" + conditions + ")"}
			}
			status, err := davCopyRequest(t, u, davAliasManager{storage: storage}, hasher, method, "/dav/source.txt", "/dav/leaf-alias", headers)
			if scenario.share {
				if status != 403 || err == nil {
					t.Fatalf("read-only share alias %s status=%d err=%v", method, status, err)
				}
			} else if err != nil || status != 204 {
				t.Fatalf("resolved alias %s status=%d err=%v", method, status, err)
			}
			untouched, err := client.File.Get(ctx, unrelated.ID)
			if err != nil || untouched.PrimaryEntity != unrelatedEntity.ID {
				t.Fatal("translated leaf combined with raw parent overwrote unrelated sibling", err)
			}
			actual, err := client.File.Query().Where(file.FileChildren(destination.ID), file.Name("target.txt")).Only(ctx)
			if scenario.share {
				if err != nil || actual.ID != oldTarget.ID || actual.PrimaryEntity != oldTargetEntity.ID {
					t.Fatal("read-only share alias changed actual share target", err)
				}
				original, e := client.File.Get(ctx, source.ID)
				if e != nil || original.Name != "source.txt" || original.PrimaryEntity != sourceEntity.ID {
					t.Fatal("rejected share alias changed source", e)
				}
			} else if err != nil || actual.PrimaryEntity != sourceEntity.ID {
				t.Fatal("resolved target was not updated", err)
			} else if method == "COPY" {
				if actual.ID == oldTarget.ID {
					t.Fatal("old target was not replaced")
				}
				if _, err = client.File.Get(ctx, source.ID); err != nil {
					t.Fatal("alias COPY removed source", err)
				}
			} else if actual.ID != source.ID {
				t.Fatal("alias MOVE changed wrong file")
			}
			if _, err = client.File.Get(ctx, alias.ID); err != nil {
				t.Fatal("symbolic alias itself was deleted", err)
			}
		})
	}
}
