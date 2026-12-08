//go:build linux && go1.24 && ext_upload_reload_lifecycle_sql

package manager

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/cloudreve/Cloudreve/v4/ent"
	entuser "github.com/cloudreve/Cloudreve/v4/ent/user"
	"github.com/cloudreve/Cloudreve/v4/internal/reloadfence"
	"github.com/cloudreve/Cloudreve/v4/internal/reloadflow"
	"github.com/cloudreve/Cloudreve/v4/internal/reloadlocalio"
	"github.com/cloudreve/Cloudreve/v4/internal/reloadobject"
	"github.com/cloudreve/Cloudreve/v4/internal/reloadretention"
	"github.com/cloudreve/Cloudreve/v4/inventory"
	"github.com/cloudreve/Cloudreve/v4/inventory/types"
	"github.com/cloudreve/Cloudreve/v4/pkg/boolset"
	"github.com/cloudreve/Cloudreve/v4/pkg/cache"
	"github.com/cloudreve/Cloudreve/v4/pkg/filemanager/fs"
	"github.com/cloudreve/Cloudreve/v4/pkg/filemanager/fs/dbfs"
	"github.com/cloudreve/Cloudreve/v4/pkg/logging"
	"github.com/cloudreve/Cloudreve/v4/pkg/setting"
)

type privateScheduleSettings struct{ setting.Provider }

func (privateScheduleSettings) DBFS(context.Context) *setting.DBFS {
	return &setting.DBFS{MaxPageSize: 1000}
}

// Called only by the subprocess with the actual locally installed guard and
// pin-verified runtime. A real DBFS reservation and acknowledged partial chunk
// age naturally. Explicit one-item ticks demonstrate the commit boundary.
func testReloadRetentionScheduledExpiry(t *testing.T, ctx context.Context, d *privateRetainedStartupDeps, r *ReloadRuntime, root string) {
	t.Helper()
	policy := d.db.StoragePolicy.Create().SetName("scheduled-local").SetType(types.PolicyTypeLocal).
		SetSettings(&types.PolicySetting{ChunkSize: 4}).SaveX(ctx)
	group := d.db.Group.Create().SetName("scheduled-owner").SetPermissions(&boolset.BooleanSet{}).
		SetMaxStorage(1000).SetSettings(&types.GroupSetting{MaxWalkedFiles: 1000}).SetStoragePolicyID(policy.ID).SaveX(ctx)
	owner := d.db.User.Create().SetEmail("scheduled@example.test").SetNick("Scheduled").
		SetGroup(group).SetStatus(entuser.StatusActive).SaveX(ctx)
	owner.Edges.Group = group
	_ = d.db.File.Create().SetName(inventory.RootFolderName).SetType(int(types.FileTypeFolder)).SetOwner(owner).SaveX(ctx)
	logger := logging.NewConsoleLogger(logging.LevelError)
	kv := cache.NewMemoStore("", logger)
	f := dbfs.NewDatabaseFS(owner, d.files, nil, logger, d.locks, privateScheduleSettings{},
		inventory.NewStoragePolicyClient(d.db, kv), d.hash, d.UserClient(), kv, kv, nil).(*dbfs.DBFS)
	defer f.Recycle()

	s, err := r.OpenRetentionSchedule(d)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if peer, err := r.OpenRetentionSchedule(d); peer != nil || err == nil {
		t.Fatal("a second scheduler opened on the same runtime")
	}
	uri, err := fs.NewUriFromString("cloudreve://my/scheduled.bin")
	if err != nil {
		t.Fatal(err)
	}
	id, err := uploadfence.NewSessionID()
	if err != nil {
		t.Fatal(err)
	}
	loc, err := reloadobject.ForSession(id)
	if err != nil {
		t.Fatal(err)
	}
	expiry := time.Now().Truncate(time.Second).Add(4 * time.Second)
	authenticated := context.WithValue(ctx, inventory.UserCtx{}, owner)
	var binding uploadflow.Session
	var receipt uploadflow.Receipt
	session, err := f.PrepareRetainedReload(authenticated, &fs.UploadRequest{Props: &fs.UploadProps{
		Uri: uri, UploadSessionID: id, ExpireAt: expiry, Size: 11, PreferredStoragePolicy: policy.ID,
	}}, root, func(ctx context.Context, provisional *fs.UploadSession, tx *inventory.Tx) error {
		current, err := f.ResolveReloadUploadAuthorityInTx(ctx, provisional)
		if err != nil {
			return err
		}
		binding = reloadFlowSession(current)
		receipt, err = r.flow.RegisterIn(ctx, binding, tx)
		return err
	})
	if err != nil || receipt.Generation == "" {
		t.Fatalf("real due fixture reservation: %v", err)
	}
	gate := uploadfence.New(d.db)
	claim, err := gate.StartChunk(ctx, binding.Binding, receipt.Generation, 0)
	if err != nil {
		t.Fatal(err)
	}
	if err := r.withRetainedSession(ctx, session, binding, func(ctx context.Context, got reloadobject.Locator, prove reloadobject.WriterProof) error {
		return r.retained.storage.WriteRetainedChunk(ctx, got,
			localio.Chunk{Index: 0, ChunkBytes: 4, TotalBytes: 11, ContentLength: 4}, strings.NewReader("abcd"), prove)
	}); err != nil {
		t.Fatal(err)
	}
	if err := gate.Finish(ctx, claim); err != nil {
		t.Fatal(err)
	}
	if got := d.db.User.GetX(ctx, owner.ID).Storage; got != 11 {
		t.Fatalf("reservation charged %d, want 11", got)
	}
	limits := ReloadRetentionTickLimits{MaxItems: 1, MaxScans: 16, MaxPerOwner: 1, TimeLimit: time.Second, ItemTimeout: 750 * time.Millisecond}
	if attempted, err := s.Tick(authenticated, limits); err == nil || attempted.Attempts != 0 || attempted.Scans != 0 {
		t.Fatal("request identity was accepted as maintenance")
	}
	delay := time.NewTimer(time.Until(expiry.Add(5 * time.Millisecond)))
	defer delay.Stop()
	select {
	case <-delay.C:
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	report, err := s.Tick(ctx, limits)
	if err != nil || report.Attempts != 1 || report.Lanes[0].Lane != ReloadRetentionDue || report.Lanes[0].Completed != 1 {
		t.Fatalf("exact one-item expiry tick: %+v %v", report, err)
	}
	if _, err := d.db.File.Get(ctx, session.FileID); !ent.IsNotFound(err) || d.db.User.GetX(ctx, owner.ID).Storage != 0 {
		t.Fatalf("logical hold did not detach and refund once: %v", err)
	}
	path := filepath.Join(root, filepath.FromSlash(loc.RelativeKey))
	if body, err := os.ReadFile(path); err != nil || string(body) != "abcd" {
		t.Fatalf("logical due tick touched physical data: %v", err)
	}
	pending, err := reloadretention.FindPendingCleanup(ctx, d.db, reloadretention.CleanupCursor{}, 4)
	if err != nil || len(pending) != 1 || pending[0].SessionKey != loc.SessionKey {
		t.Fatalf("logical due tick did not publish committed handoff: %v", err)
	}
	report, err = s.Tick(ctx, limits)
	if err != nil || report.Attempts != 1 || report.Lanes[1].Lane != ReloadRetentionCanceledCleanup || report.Lanes[1].Completed != 1 {
		t.Fatalf("independent cleanup tick: %+v %v", report, err)
	}
	if _, err := os.Stat(path); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("exact retired prefix still present: %v", err)
	}
	if _, err := d.db.Entity.Get(ctx, session.EntityID); !ent.IsNotFound(err) || d.db.User.GetX(ctx, owner.ID).Storage != 0 {
		t.Fatalf("cleanup did not finalize exact orphan without double charge: %v", err)
	}
}
