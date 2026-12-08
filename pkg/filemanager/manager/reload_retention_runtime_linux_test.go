//go:build linux && go1.24 && ext_upload_reload_lifecycle_sql

package manager

import (
	"context"
	"database/sql"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"entgo.io/ent/dialect"
	entsql "entgo.io/ent/dialect/sql"
	"github.com/cloudreve/Cloudreve/v4/application/dependency"
	"github.com/cloudreve/Cloudreve/v4/ent"
	entfile "github.com/cloudreve/Cloudreve/v4/ent/file"
	entuser "github.com/cloudreve/Cloudreve/v4/ent/user"
	"github.com/cloudreve/Cloudreve/v4/internal/reloadfence"
	"github.com/cloudreve/Cloudreve/v4/internal/reloadobject"
	"github.com/cloudreve/Cloudreve/v4/internal/reloadretention"
	"github.com/cloudreve/Cloudreve/v4/inventory"
	"github.com/cloudreve/Cloudreve/v4/inventory/types"
	"github.com/cloudreve/Cloudreve/v4/pkg/boolset"
	"github.com/cloudreve/Cloudreve/v4/pkg/conf"
	"github.com/cloudreve/Cloudreve/v4/pkg/filemanager/driver/local"
	"github.com/cloudreve/Cloudreve/v4/pkg/filemanager/lock"
	"github.com/cloudreve/Cloudreve/v4/pkg/hashid"
	"github.com/cloudreve/Cloudreve/v4/pkg/logging"
)

func TestReloadRetentionLocatorLeaseOnlySerializesTheSameFile(t *testing.T) {
	leases := &retainedReloadLeases{}
	first, err := reloadobject.ForSessionKey(strings.Repeat("5", 64))
	if err != nil {
		t.Fatal(err)
	}
	second, err := reloadobject.ForSessionKey(strings.Repeat("6", 64))
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 4*time.Second)
	defer cancel()
	type heldProof struct {
		ctx   context.Context
		proof reloadobject.WriterProof
	}
	started := make(chan heldProof, 1)
	done := make(chan error, 1)
	unblock := make(chan struct{})
	defer func() {
		select {
		case <-unblock:
		default:
			close(unblock)
		}
	}()
	go func() {
		done <- leases.with(ctx, first, func(held context.Context, proof reloadobject.WriterProof) error {
			started <- heldProof{held, proof}
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-unblock:
			}
			return proof(held, first)
		})
	}()
	var observed heldProof
	select {
	case observed = <-started:
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	if observed.proof(observed.ctx, first) != nil || observed.proof(observed.ctx, second) == nil || observed.proof(ctx, first) == nil {
		t.Fatal("lease proof escaped its object or context")
	}
	if err := leases.with(observed.ctx, second, func(context.Context, reloadobject.WriterProof) error { return nil }); !errors.Is(err, uploadfence.ErrRefused) {
		t.Fatalf("nested lease allowed: %v", err)
	}
	if err := leases.with(ctx, second, func(held context.Context, prove reloadobject.WriterProof) error { return prove(held, second) }); err != nil {
		t.Fatalf("another object was blocked: %v", err)
	}
	wait, stop := context.WithTimeout(ctx, 30*time.Millisecond)
	defer stop()
	if err := leases.with(wait, first, func(context.Context, reloadobject.WriterProof) error { return nil }); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("same-object lease ignored a live owner: %v", err)
	}
	close(unblock)
	if err := <-done; err != nil || observed.proof(observed.ctx, first) == nil {
		t.Fatalf("returned lease still authoritative: %v", err)
	}
	if err := leases.with(ctx, first, func(held context.Context, prove reloadobject.WriterProof) error { return prove(held, first) }); err != nil {
		t.Fatalf("scope was not released: %v", err)
	}
	if len(leases.slots) != 0 {
		t.Fatal("idle lease entries were left behind")
	}
}

type privateRetainedStartupDeps struct {
	dependency.Dep
	db    *ent.Client
	files inventory.FileClient
	hash  hashid.Encoder
	locks lock.LockSystem
}

type privateRetainedStartupConf struct{ conf.ConfigProvider }

func (privateRetainedStartupConf) System() *conf.System { return &conf.System{Mode: conf.MasterMode} }
func (privateRetainedStartupConf) Database() *conf.Database {
	return &conf.Database{Type: conf.SQLiteDB}
}
func (d *privateRetainedStartupDeps) DBClient() *ent.Client            { return d.db }
func (d *privateRetainedStartupDeps) FileClient() inventory.FileClient { return d.files }
func (d *privateRetainedStartupDeps) UserClient() inventory.UserClient {
	return inventory.NewUserClient(d.db)
}
func (d *privateRetainedStartupDeps) HashIDEncoder() hashid.Encoder { return d.hash }
func (d *privateRetainedStartupDeps) LockSystem() lock.LockSystem   { return d.locks }
func (*privateRetainedStartupDeps) ConfigProvider() conf.ConfigProvider {
	return privateRetainedStartupConf{}
}

func TestReloadRetentionExplicitStartupRequiresAllPinsAndNoLiveLegacy(t *testing.T) {
	const child = "EXT_TEST_PRIVATE_RETENTION_COMPOSITION"
	if os.Getenv(child) != "yes" {
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		cmd := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestReloadRetentionExplicitStartupRequiresAllPinsAndNoLiveLegacy$")
		cmd.Env = append(os.Environ(), child+"=yes")
		if output, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("private startup child: %v, %s", err, output)
		}
		return
	}
	ctx := context.Background()
	conn, err := sql.Open("sqlite3", filepath.Join(t.TempDir(), "arm.db"))
	if err != nil {
		t.Fatal(err)
	}
	conn.SetMaxOpenConns(1)
	db := ent.NewClient(ent.Driver(entsql.OpenDB(dialect.SQLite, conn)))
	defer db.Close()
	if err := db.Schema.Create(ctx); err != nil {
		t.Fatal(err)
	}
	encoder, err := hashid.New("private-retention-scheduler-fixture")
	if err != nil {
		t.Fatal(err)
	}
	d := &privateRetainedStartupDeps{db: db, files: inventory.NewFileClient(db, conf.SQLiteDB, encoder),
		hash: encoder, locks: lock.NewMemLS(encoder, logging.NewConsoleLogger(logging.LevelError))}
	path := t.TempDir()
	if err := os.Chmod(path, 0700); err != nil {
		t.Fatal(err)
	}
	storage, err := reloadobject.ProvisionStorageRoot(path)
	if err != nil {
		t.Fatal(err)
	}
	defer storage.Close()
	stat := storage.Identity()
	if r, err := OpenRetainedReloadRuntime(ctx, d, path, stat); err == nil || r != nil {
		t.Fatal("armed before the ordinary gate was installed")
	}
	gate, err := reloadobject.OpenOrdinaryGate(storage, path)
	if err != nil {
		t.Fatal(err)
	}
	defer gate.Close()
	if err := local.InstallReloadLocalIsolation(gate); err != nil {
		t.Fatal(err)
	}
	if err := uploadfence.ProvisionSchema(ctx, db, uploadfence.SchemaSQLite); err != nil {
		t.Fatal(err)
	}
	if r, err := OpenRetainedReloadRuntime(ctx, d, path, stat); err == nil || r != nil {
		t.Fatal("armed a partially provisioned DB")
	}
	for _, provision := range []func(context.Context, reloadretention.Database, reloadretention.Dialect) error{
		reloadretention.ProvisionSchema, reloadretention.ProvisionOutboxSchema, reloadretention.ProvisionCommittedOrphanSchema,
	} {
		if err := provision(ctx, db, reloadretention.SQLite); err != nil {
			t.Fatal(err)
		}
	}
	if r, err := OpenRetainedReloadRuntime(ctx, d, path, stat); err == nil || r != nil {
		t.Fatal("armed without required reference/source indexes")
	}
	if err := inventory.ProvisionReloadRetentionReferenceIndexes(ctx, db, reloadretention.SQLite); err != nil {
		t.Fatal(err)
	}
	if _, err := db.ExecContext(ctx, `INSERT INTO upload_reload_fence_v1
		(session_key,binding_key,epoch_key,operation_key,fence_state,next_index) VALUES (?,?,?,?,?,?)`,
		strings.Repeat("a", 64), strings.Repeat("b", 64), strings.Repeat("c", 64), strings.Repeat("d", 64), "writing", 0); err != nil {
		t.Fatal(err)
	}
	if r, err := OpenRetainedReloadRuntime(ctx, d, path, stat); err == nil || r != nil {
		t.Fatal("silently adopted an unregistered legacy writer")
	}
	if _, err := db.ExecContext(ctx, "UPDATE upload_reload_fence_v1 SET fence_state=?,operation_key=? WHERE session_key=?",
		"canceled", "", strings.Repeat("a", 64)); err != nil {
		t.Fatal(err)
	}
	bad := stat
	bad.NamespaceInode++
	if r, err := OpenRetainedReloadRuntime(ctx, d, path, bad); err == nil || r != nil {
		t.Fatal("armed against a mismatched physical namespace")
	}
	r, err := OpenRetainedReloadRuntime(ctx, d, path, stat)
	if err != nil || r == nil || r.retained == nil {
		t.Fatalf("pinned independent composition: %v", err)
	}
	defer r.Close()
	if err := r.VerifyRetainedRouterDependency(d); err != nil || !r.RetainedRouterReady() {
		t.Fatalf("retained router refused its exact deployment: %v", err)
	}
	substitute := *d
	if err := r.VerifyRetainedRouterDependency(&substitute); err == nil {
		t.Fatal("another dependency instance with the same SQL pool was admitted")
	}
	w, err := r.OpenRetentionWorker(d)
	if err != nil || w == nil {
		t.Fatalf("did not share writer domain with the independent worker: %v", err)
	}
	defer w.Close()
	testReloadRetentionLastCommittedReference(t, ctx, d, path, w)
	testReloadRetentionScheduledExpiry(t, ctx, d, r, path)
}

func testReloadRetentionLastCommittedReference(t *testing.T, ctx context.Context, d *privateRetainedStartupDeps,
	root string, worker *ReloadRetentionWorker) {
	t.Helper()
	const bytes = "abcdefghijk"
	policy := d.db.StoragePolicy.Create().SetName("committed-test-local").SetType(types.PolicyTypeLocal).
		SetSettings(&types.PolicySetting{ChunkSize: 4}).SaveX(ctx)
	group := d.db.Group.Create().SetName("committed-test-owner").SetPermissions(&boolset.BooleanSet{}).
		SetStoragePolicyID(policy.ID).SaveX(ctx)
	owner := d.db.User.Create().SetEmail("test-committed@example.test").SetNick("Fixture").SetGroup(group).
		SetStatus(entuser.StatusActive).SetStorage(int64(len(bytes))).SaveX(ctx)
	parent := d.db.File.Create().SetName(inventory.RootFolderName).SetType(int(types.FileTypeFolder)).SetOwner(owner).SaveX(ctx)
	raw, err := uploadfence.NewSessionID()
	if err != nil {
		t.Fatal(err)
	}
	loc, err := reloadobject.ForSession(raw)
	if err != nil {
		t.Fatal(err)
	}
	filename := filepath.Join(root, loc.RelativeKey)
	obj := d.db.Entity.Create().SetSource(filename).SetType(int(types.EntityTypeVersion)).SetSize(int64(len(bytes))).
		SetUser(owner).SetStoragePolicy(policy).SetReferenceCount(1).SaveX(ctx)
	file := d.db.File.Create().SetName("client-name.bin").SetType(int(types.FileTypeFile)).SetOwner(owner).SetParent(parent).
		SetSize(int64(len(bytes))).SetPrimaryEntity(obj.ID).SetStoragePolicyFiles(policy.ID).AddEntities(obj).SaveX(ctx)
	if err := os.WriteFile(filename, []byte(bytes), 0600); err != nil {
		t.Fatal(err)
	}
	outside := filepath.Join(root, "do-not-touch.bin")
	if err := os.WriteFile(outside, []byte("other payload"), 0600); err != nil {
		t.Fatal(err)
	}
	reg := reloadretention.Registration{SessionKey: loc.SessionKey, BindingKey: strings.Repeat("d", 64), LocatorKey: loc.KeySHA256,
		OwnerID: int64(owner.ID), FileID: int64(file.ID), EntityID: int64(obj.ID), PolicyID: int64(policy.ID),
		ExpiresUnix: time.Now().Add(time.Hour).Unix(), TotalBytes: int64(len(bytes)), ChunkBytes: 4}
	_, seed, seedCtx, err := inventory.WithTx(ctx, d.files)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = inventory.Rollback(seed) }()
	store, err := seed.UploadFenceExecutor()
	if err != nil {
		t.Fatal(err)
	}
	if err := reloadretention.InsertRegistrationOn(seedCtx, store, reg); err != nil {
		t.Fatal(err)
	}
	if _, err := store.ExecContext(seedCtx, `INSERT INTO upload_reload_fence_v1
		(session_key,binding_key,epoch_key,operation_key,fence_state,next_index) VALUES (?,?,?,?,?,?)`,
		reg.SessionKey, reg.BindingKey, strings.Repeat("f", 64), "", "committed", 3); err != nil {
		t.Fatal(err)
	}
	if err := inventory.Commit(seed); err != nil {
		t.Fatal(err)
	}
	if _, err := worker.EnqueueCommittedCandidate(ctx, reg); err == nil {
		t.Fatal("still-live committed file admitted to last-reference cleanup")
	}
	selected := d.db.File.Query().Where(entfile.IDEQ(file.ID)).WithEntities().OnlyX(ctx)
	fc, tx, held, err := inventory.WithTx(ctx, d.files)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = inventory.Rollback(tx) }()
	if err := inventory.LockStorageUsers(held, tx, owner.ID); err != nil {
		t.Fatal(err)
	}
	stale, diff, err := fc.Delete(held, []*ent.File{selected}, nil)
	if err != nil || len(stale) != 1 || stale[0].ID != obj.ID || diff[owner.ID] != -int64(len(bytes)) {
		t.Fatalf("stock last reference did not detach exactly: %v", err)
	}
	tx.AppendStorageDiff(diff)
	if err := inventory.CommitWithStorageDiff(held, tx, nil, inventory.NewUserClient(d.db)); err != nil {
		t.Fatal(err)
	}
	if d.db.User.GetX(ctx, owner.ID).Storage != 0 {
		t.Fatal("logical deletion did not release quota")
	}
	work, err := worker.EnqueueCommittedCandidate(ctx, reg)
	if err != nil || work.Registration != reg || work.Physical.ExpectedBytes != int64(len(bytes)) {
		t.Fatalf("last committed object was not durably enqueued: %v", err)
	}
	if content, err := os.ReadFile(filename); err != nil || string(content) != bytes {
		t.Fatalf("producer changed physical bytes: %v", err)
	}
	if err := worker.RunCommittedOrphan(ctx, work); err != nil {
		t.Fatalf("composed independent worker: %v", err)
	}
	if _, err := os.Stat(filename); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("verified cleanup left its physical object: %v", err)
	}
	if _, err := d.db.Entity.Get(ctx, obj.ID); !ent.IsNotFound(err) {
		t.Fatalf("verified cleanup left the orphan inventory row: %v", err)
	}
	if err := reloadretention.ReadCommittedRegistration(ctx, d.db, reg); err != nil || d.db.User.GetX(ctx, owner.ID).Storage != 0 {
		t.Fatalf("cleanup changed committed status or charged quota again: %v", err)
	}
	if remained, err := os.ReadFile(outside); err != nil || string(remained) != "other payload" {
		t.Fatalf("isolated cleanup touched another object: %v", err)
	}
}
