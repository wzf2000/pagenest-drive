//go:build linux && go1.24 && ext_upload_fence_sqlite

package dbfs

import (
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/cloudreve/Cloudreve/v4/ent"
	"github.com/cloudreve/Cloudreve/v4/ent/metadata"
	"github.com/cloudreve/Cloudreve/v4/internal/reloadfence"
	"github.com/cloudreve/Cloudreve/v4/internal/reloadfingerprint"
	"github.com/cloudreve/Cloudreve/v4/internal/reloadflow"
	"github.com/cloudreve/Cloudreve/v4/internal/reloadlocalio"
	"github.com/cloudreve/Cloudreve/v4/inventory"
	"github.com/cloudreve/Cloudreve/v4/inventory/types"
	"github.com/cloudreve/Cloudreve/v4/pkg/filemanager/fs"
)

type reloadLifecycle struct {
	ctx       context.Context
	fixture   *davDatabaseFixture
	fs        *DBFS
	gate      *uploadfence.Store
	flow      *uploadflow.Flow
	session   *fs.UploadSession
	resolved  uploadflow.Session
	start     uploadflow.Receipt
	root      *os.Root
	directory string
	writes    int
}

func newReloadLifecycle(t *testing.T) *reloadLifecycle {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	t.Cleanup(cancel)
	f := newDAVDatabaseFixture(t) // Real Cloudreve SQLite, one pooled connection.
	// The authenticated router supplies this on every real request; Ent
	// intentionally records no entity creator for actor-less background jobs.
	ctx = context.WithValue(ctx, inventory.UserCtx{}, f.user)
	if err := uploadfence.ProvisionSchema(ctx, f.client, uploadfence.SchemaSQLite); err != nil {
		t.Fatal(err)
	}
	policy, err := f.client.StoragePolicy.UpdateOne(f.policy).SetSettings(&types.PolicySetting{ChunkSize: 4}).Save(ctx)
	if err != nil {
		t.Fatal(err)
	}
	f.policy = policy
	fsImpl := extTestFS(f)
	t.Cleanup(fsImpl.Recycle)
	if geometry, err := fsImpl.ReloadEligibleChunkBytes(ctx, policy.ID); err != nil || geometry != 4 {
		t.Fatalf("wrong geometry for admitted current policy: %d %v", geometry, err)
	}
	if _, err := fsImpl.ReloadEligibleChunkBytes(ctx, policy.ID+300); !errors.Is(err, uploadfence.ErrRefused) {
		t.Fatalf("foreign policy geometry was exposed: %v", err)
	}
	gate := uploadfence.New(f.client)
	flow := uploadflow.New(gate)
	dir := t.TempDir()
	root, err := os.OpenRoot(dir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = root.Close() })
	state := &reloadLifecycle{ctx: ctx, fixture: f, fs: fsImpl, gate: gate, flow: flow, root: root, directory: dir}
	id, err := uploadfence.NewSessionID()
	if err != nil {
		t.Fatal(err)
	}
	state.session, err = fsImpl.PrepareUpload(WithReloadRegistration(ctx,
		func(ctx context.Context, provisional *fs.UploadSession, tx *inventory.Tx) error {
			a, err := fsImpl.ResolveReloadUploadAuthorityInTx(ctx, provisional)
			if err != nil {
				return err
			}
			state.resolved = uploadflow.Session{Owner: a.OwnerHash, Binding: a.Binding}
			state.start, err = flow.RegisterIn(ctx, state.resolved, tx)
			return err
		}), &fs.UploadRequest{Props: &fs.UploadProps{
		Uri: davURI(t, "/reload.bin"), Size: 11, PreferredStoragePolicy: policy.ID,
		SavePath: "nested/objects/reload.bin", UploadSessionID: id, ExpireAt: time.Now().Add(time.Hour),
		Metadata: map[string]string{"test_note": "confirmed completion"},
	}})
	if err != nil || state.session.LockToken == "" || state.start.SessionID != id {
		t.Fatalf("prepare negotiated app fixture: %v", err)
	}
	state.checkQuota(t, 11)
	return state
}

func (f *reloadLifecycle) checkQuota(t *testing.T, want int64) {
	t.Helper()
	u, err := f.fixture.client.User.Get(f.ctx, f.fixture.user.ID)
	if err != nil || u.Storage != want {
		t.Fatalf("quota want %d: %v %v", want, u, err)
	}
}

func (f *reloadLifecycle) chunk(generation string, index int64, body string) (uploadflow.Receipt, error) {
	write := func(ctx context.Context, _, _ int64, r io.Reader) error {
		f.writes++
		return f.fs.WithReloadPath(ctx, f.session, func(authority ReloadUploadAuthority) error {
			if authority.Binding != f.resolved.Binding {
				return uploadfence.ErrRefused
			}
			if index == 0 {
				if err := localio.EnsureParent(ctx, f.root, authority.Source); err != nil {
					return err
				}
			}
			return localio.WriteChunk(ctx, f.root, authority.Source, localio.Chunk{
				Index: index, ChunkBytes: 4, TotalBytes: 11, ContentLength: int64(len(body)),
			}, r)
		})
	}
	return f.flow.Chunk(f.ctx, f.resolved, generation, index, int64(len(body)), strings.NewReader(body), write,
		f.fs.ReloadUploadCommit(f.session, f.resolved))
}

func TestReloadSQLiteLifecycleKeepsOneFileOneQuotaAndMissingChunks(t *testing.T) {
	f := newReloadLifecycle(t)
	start := f.start.Generation
	if ack, err := f.chunk(start, 0, "abcd"); err != nil || ack.AcknowledgedBytes != 4 {
		t.Fatalf("first chunk: %+v %v", ack, err)
	}
	verify := func(ctx context.Context, b uploadfence.Binding, n int64) (string, error) {
		var found string
		err := f.fs.WithReloadPath(ctx, f.session, func(a ReloadUploadAuthority) error {
			if a.Binding != b {
				return uploadfence.ErrRefused
			}
			var err error
			found, err = localio.WithPrefix(ctx, f.root, a.Source, n, func(r io.ReaderAt) (string, error) {
				return reloadfingerprint.Prefix(ctx, r, b.TotalBytes, n)
			})
			return err
		})
		return found, err
	}
	full := []byte("abcdefghijk")
	expected, err := reloadfingerprint.Prefix(f.ctx, bytes.NewReader(full), 11, 4)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.flow.Reopen(f.ctx, f.resolved, start, 4, strings.Repeat("0", 64), verify); !errors.Is(err, uploadfence.ErrPrefixMismatch) {
		t.Fatalf("wrong prefix was not refused: %v", err)
	}
	recovery, err := f.flow.Reopen(f.ctx, f.resolved, start, 4, expected, verify)
	if err != nil || recovery.Generation == start || recovery.AcknowledgedBytes != 4 || recovery.SessionID != f.start.SessionID {
		t.Fatalf("bad reopen receipt: %+v %v", recovery, err)
	}
	if _, err := f.chunk(start, 1, "efgh"); !errors.Is(err, uploadfence.ErrRefused) || f.writes != 1 {
		t.Fatalf("superseded generation wrote: %d, %v", f.writes, err)
	}
	for index, body := range []string{"efgh", "ijk"} {
		if ack, err := f.chunk(recovery.Generation, int64(index+1), body); err != nil || ack.AcknowledgedBytes != int64(8+index*3) {
			t.Fatalf("remaining chunk: %+v %v", ack, err)
		}
	}
	if f.writes != 3 {
		t.Fatalf("unexpected physical writer count %d", f.writes)
	}
	stored, err := os.ReadFile(filepath.Join(f.directory, f.session.Props.SavePath))
	if err != nil || !bytes.Equal(stored, full) {
		t.Fatalf("verified complete object differs: %v", err)
	}
	record, err := f.fixture.client.File.Get(f.ctx, f.session.FileID)
	if err != nil || record.PrimaryEntity != f.session.EntityID || record.Size != 11 {
		t.Fatalf("same file was not promoted: %v %v", record, err)
	}
	marker, err := f.fixture.client.Metadata.Query().Where(metadata.FileID(f.session.FileID), metadata.Name(MetadataUploadSessionID)).Exist(f.ctx)
	if err != nil || marker {
		t.Fatalf("reservation marker after promotion: %v %v", marker, err)
	}
	progress, err := f.gate.Read(f.ctx, f.resolved.Binding, recovery.Generation)
	if err != nil || progress.State != uploadfence.Committed || progress.AcknowledgedBytes != 11 {
		t.Fatalf("journal did not commit with application: %+v %v", progress, err)
	}
	f.checkQuota(t, 11)
}

func TestReloadSQLiteCancelReturnsOnlyOwnedPlaceholderAndQuota(t *testing.T) {
	f := newReloadLifecycle(t)
	start := f.start.Generation
	if ack, err := f.chunk(start, 0, "abcd"); err != nil || ack.AcknowledgedBytes != 4 {
		t.Fatalf("first chunk: %+v %v", ack, err)
	}
	called := 0
	terminal := f.fs.ReloadUploadCancel(f.session, f.resolved, func(ctx context.Context, ids []int) error {
		called++
		if len(ids) != 1 || ids[0] != f.session.EntityID || ctx.Value(inventory.TxCtx{}) != nil {
			t.Fatalf("wrong postcommit callback: %v", ids)
		}
		if _, err := f.fixture.client.File.Get(ctx, f.session.FileID); !ent.IsNotFound(err) {
			t.Fatalf("postcommit callback saw uncommitted file: %v", err)
		}
		return nil
	})
	if err := f.flow.Cancel(f.ctx, f.resolved, start, 1, terminal); err != nil || called != 1 {
		t.Fatalf("cancel should commit once: calls=%d err=%v", called, err)
	}
	f.checkQuota(t, 0)
	progress, err := f.gate.Read(f.ctx, f.resolved.Binding, start)
	if err != nil || progress.State != uploadfence.Canceled || progress.AcknowledgedBytes != 4 {
		t.Fatalf("journal did not cancel with application: %+v %v", progress, err)
	}
	if _, err := f.chunk(start, 1, "efgh"); !errors.Is(err, uploadfence.ErrRefused) || f.writes != 1 {
		t.Fatalf("canceled session continued writing: %d %v", f.writes, err)
	}
}
