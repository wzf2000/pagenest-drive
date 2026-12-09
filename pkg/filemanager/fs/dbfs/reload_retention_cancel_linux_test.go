//go:build linux && go1.24 && ext_upload_fence_sqlite

package dbfs

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"github.com/wzf2000/pagenest-drive/ent"
	"github.com/wzf2000/pagenest-drive/internal/reloadfence"
	"github.com/wzf2000/pagenest-drive/internal/reloadflow"
	"github.com/wzf2000/pagenest-drive/internal/reloadobject"
	"github.com/wzf2000/pagenest-drive/internal/reloadretention"
	"github.com/wzf2000/pagenest-drive/inventory"
	"github.com/wzf2000/pagenest-drive/pkg/filemanager/driver/local"
	"github.com/wzf2000/pagenest-drive/pkg/filemanager/fs"
)

func beginReloadRetainedSQLite(t *testing.T, f *reloadLifecycle) *reloadobject.StorageRoot {
	t.Helper()
	if err := reloadretention.ProvisionSchema(f.ctx, f.fixture.client, reloadretention.SQLite); err != nil {
		t.Fatal(err)
	}
	if err := reloadretention.ProvisionOutboxSchema(f.ctx, f.fixture.client, reloadretention.SQLite); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(f.directory, 0700); err != nil {
		t.Fatal(err)
	}
	s, err := reloadobject.ProvisionStorageRoot(f.directory)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	return s
}

func TestReloadManualCancellationCommitsHandoffBeforeAnyRemoval(t *testing.T) {
	f := newReloadLifecycle(t)
	storage := beginReloadRetainedSQLite(t, f)
	expiry := time.Now().Add(2 * time.Minute)
	ready, err := seedRetainedApp(t, f, "manual-retire.bin", expiry, f.directory)
	if err != nil {
		t.Fatal(err)
	}
	other, err := seedRetainedApp(t, f, "unknown-observation.bin", expiry, f.directory)
	if err != nil {
		t.Fatal(err)
	}
	f.checkQuota(t, 33)
	claim, err := f.gate.StartChunk(f.ctx, ready.bound, ready.epoch, 0)
	if err != nil {
		t.Fatal(err)
	}
	physical := ready.session.Props.SavePath
	if err := os.WriteFile(physical, []byte("abcd"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := f.gate.Finish(f.ctx, claim); err != nil {
		t.Fatal(err)
	}
	proves := 0
	proof := func(_ context.Context, loc reloadobject.Locator) error {
		if loc != ready.loc {
			return reloadobject.ErrWriterExclusion
		}
		proves++
		return nil
	}
	flowSession := uploadflow.Session{Owner: f.resolved.Owner, Binding: ready.bound}
	callback := f.fs.ReloadRetainedUploadCancel(ready.session, flowSession, ready.epoch, 1, f.directory, storage, proof)
	if err := f.flow.Cancel(f.ctx, flowSession, differentRetentionTestDigest(ready.epoch), 1, callback); err == nil || proves != 0 {
		t.Fatalf("wrong generation reached retirement observer: %v calls=%d", err, proves)
	}
	if err := f.flow.Cancel(f.ctx, flowSession, ready.epoch, 0, callback); err == nil || proves != 0 {
		t.Fatalf("wrong prefix geometry reached retirement observer: %v calls=%d", err, proves)
	}
	if err := f.flow.Cancel(f.ctx, flowSession, ready.epoch, 1, callback); err != nil || proves < 1 {
		t.Fatalf("retained manual cancel: %v calls=%d", err, proves)
	}
	f.checkQuota(t, 22)
	if p, err := f.gate.Read(f.ctx, ready.bound, ready.epoch); err != nil || p.State != uploadfence.Canceled || p.NextIndex != 1 {
		t.Fatalf("manual cancel did not settle exact fence index: %+v %v", p, err)
	}
	if _, err := f.fixture.client.File.Get(f.ctx, ready.session.FileID); !ent.IsNotFound(err) {
		t.Fatalf("manual cancel left a placeholder: %v", err)
	}
	if body, err := os.ReadFile(physical); err != nil || string(body) != "abcd" {
		t.Fatalf("cancel callback performed I/O disposal: %q %v", body, err)
	}
	pending, err := reloadretention.FindPendingCleanup(f.ctx, f.fixture.client, reloadretention.CleanupCursor{}, 4)
	if err != nil || len(pending) != 1 || pending[0].LocatorKey != ready.loc.KeySHA256 ||
		pending[0].RetiredUnix >= expiry.Unix() || pending[0].Physical.ExpectedBytes != 4 {
		t.Fatalf("actual pre-expiry handoff was not readable: %v", err)
	}
	if err := f.flow.Cancel(f.ctx, flowSession, ready.epoch, 1, callback); err == nil {
		t.Fatal("retained manual cancellation was allowed twice")
	}
	unknownScope := errors.New("temporary namespace exclusion unavailable")
	sessionOther := uploadflow.Session{Owner: f.resolved.Owner, Binding: other.bound}
	unknown := f.fs.ReloadRetainedUploadCancel(other.session, sessionOther, other.epoch, 0, f.directory, storage,
		func(context.Context, reloadobject.Locator) error { return unknownScope })
	if err := f.flow.Cancel(f.ctx, sessionOther, other.epoch, 0, unknown); !errors.Is(err, unknownScope) {
		t.Fatalf("uncertain observation did not fail closed: %v", err)
	}
	if p, err := f.gate.Read(f.ctx, other.bound, other.epoch); err != nil || p.State != uploadfence.Ambiguous {
		t.Fatalf("uncertain session was retired/reopened: %+v %v", p, err)
	}
	if _, err := f.fixture.client.File.Get(f.ctx, other.session.FileID); err != nil {
		t.Fatalf("uncertain session lost its placeholder: %v", err)
	}
	if list, err := reloadretention.FindPendingCleanup(f.ctx, f.fixture.client, reloadretention.CleanupCursor{}, 4); err != nil || len(list) != 1 {
		t.Fatalf("uncertain session published a cleanup handoff: %d %v", len(list), err)
	}
	f.checkQuota(t, 22)
}

func TestReloadRetainedBeginUsesPrivateLocatorAndGuardsDirectTargets(t *testing.T) {
	// The isolation switch is process-lifetime. Run the real DBFS path in a
	// self-contained test-binary child rather than resetting the singleton.
	const child = "EXT_TEST_RELOAD_RETAINED_BEGIN_CHILD"
	if os.Getenv(child) != "yes" {
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		cmd := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestReloadRetainedBeginUsesPrivateLocatorAndGuardsDirectTargets$")
		cmd.Env = append(os.Environ(), child+"=yes")
		if output, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("guarded child: %v, %s", err, output)
		}
		return
	}
	f := newReloadLifecycle(t)
	storage := beginReloadRetainedSQLite(t, f)
	got, err := reloadobject.OpenOrdinaryGate(storage, f.directory)
	if err != nil {
		t.Fatal(err)
	}
	defer got.Close()
	if err := local.InstallReloadLocalIsolation(got); err != nil {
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
	wantPath := filepath.Join(f.directory, loc.RelativeKey)
	input := fs.UploadRequest{Props: &fs.UploadProps{Uri: davURI(t, "/private.bin"), Size: 11, PreferredStoragePolicy: f.fixture.policy.ID,
		UploadSessionID: id, ExpireAt: time.Now().Add(time.Minute)}}
	ordinary := input
	ordinary.Props = input.Props.Copy()
	ordinary.Props.SavePath = wantPath
	var base uploadfence.Binding
	var epoch string
	registered := 0
	reg := func(ctx context.Context, s *fs.UploadSession, tx *inventory.Tx) error {
		registered++
		a, err := f.fs.ResolveReloadUploadAuthorityInTx(ctx, s)
		if err != nil {
			return err
		}
		base = a.Binding
		epoch, err = f.gate.RegisterOn(ctx, base, tx)
		return err
	}
	if _, err := f.fs.PrepareUpload(WithReloadRegistration(f.ctx, reg), &ordinary); err == nil || registered != 0 {
		t.Fatalf("stock source override reached v8 journal: %v calls=%d", err, registered)
	}
	if _, err := f.fs.PrepareRetainedReload(f.ctx, &ordinary, f.directory, reg); err == nil || registered != 0 {
		t.Fatalf("private upload trusted prefilled client source: %v calls=%d", err, registered)
	}
	s, err := f.fs.PrepareRetainedReload(f.ctx, &input, f.directory, reg)
	if err != nil || registered != 1 || s == nil || s.Props.SavePath != wantPath || input.Props.SavePath != "" || s.LockToken == "" {
		t.Fatalf("server did not reserve a single private target: %v calls=%d", err, registered)
	}
	if p, err := f.gate.Read(f.ctx, base, epoch); err != nil || p.State != uploadfence.Ready || p.NextIndex != 0 {
		t.Fatalf("journal and ownership were split: %+v %v", p, err)
	}
	byID, err := reloadretention.LookupRegistrationByEntity(f.ctx, f.fixture.client, int64(s.EntityID))
	if err != nil || byID.LocatorKey != loc.KeySHA256 || byID.SessionKey != loc.SessionKey {
		t.Fatalf("private target lacked indexed ownership: %v", err)
	}
	if _, err := os.Lstat(wantPath); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("reservation created or opened the physical object: %v", err)
	}
	f.checkQuota(t, 22)
}
