package inventory

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"entgo.io/ent/dialect"
	"entgo.io/ent/dialect/sql"
	"github.com/wzf2000/pagenest-drive/ent"
	"github.com/wzf2000/pagenest-drive/ent/entity"
	"github.com/wzf2000/pagenest-drive/ent/file"
	"github.com/wzf2000/pagenest-drive/ent/schema"
	"github.com/wzf2000/pagenest-drive/ent/user"
	"github.com/wzf2000/pagenest-drive/inventory/types"
	"github.com/wzf2000/pagenest-drive/pkg/boolset"
	"github.com/wzf2000/pagenest-drive/pkg/conf"
	"github.com/wzf2000/pagenest-drive/pkg/hashid"
	"github.com/gofrs/uuid"
)

type entityLivenessFixture struct {
	client              *ent.Client
	files               FileClient
	source, destination *ent.File
	object              *ent.Entity
	policy              *ent.StoragePolicy
	owner               *ent.User
	trace               *entityLivenessSQLTrace
	driver              *sql.Driver
}

type entityLivenessSQLTrace struct {
	mu    sync.Mutex
	lines []string
}

func (s *entityLivenessSQLTrace) log(args ...any) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.lines = append(s.lines, fmt.Sprint(args...))
}
func (s *entityLivenessSQLTrace) snapshot() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]string(nil), s.lines...)
}

func entityLiveFixture(t *testing.T) *entityLivenessFixture {
	t.Helper()
	ctx := context.Background()
	driver, err := sql.Open("sqlite3", filepath.Join(t.TempDir(), "liveness.db")+"?_pragma=busy_timeout(5000)&_pragma=journal_mode(WAL)")
	if err != nil {
		t.Fatal(err)
	}
	driver.DB().SetMaxOpenConns(4)
	trace := &entityLivenessSQLTrace{}
	client := ent.NewClient(ent.Driver(driver), ent.Debug(), ent.Log(trace.log))
	t.Cleanup(func() { _ = client.Close() })
	if err := client.Schema.Create(ctx); err != nil {
		t.Fatal(err)
	}
	policy, err := client.StoragePolicy.Create().SetName("synthetic").SetType("local").Save(ctx)
	if err != nil {
		t.Fatal(err)
	}
	group, err := client.Group.Create().SetName("synthetic").SetPermissions(&boolset.BooleanSet{}).SetStoragePolicyID(policy.ID).Save(ctx)
	if err != nil {
		t.Fatal(err)
	}
	owner, err := client.User.Create().SetEmail("liveness@example.test").SetNick("synthetic").SetGroup(group).Save(ctx)
	if err != nil {
		t.Fatal(err)
	}
	root, err := client.File.Create().SetName("").SetType(int(types.FileTypeFolder)).SetOwner(owner).Save(ctx)
	if err != nil {
		t.Fatal(err)
	}
	dst, err := client.File.Create().SetName("destination").SetType(int(types.FileTypeFolder)).SetOwner(owner).SetParent(root).Save(ctx)
	if err != nil {
		t.Fatal(err)
	}
	src, err := client.File.Create().SetName("source.txt").SetType(int(types.FileTypeFile)).SetSize(29).SetOwner(owner).SetParent(root).Save(ctx)
	if err != nil {
		t.Fatal(err)
	}
	obj, err := client.Entity.Create().SetType(int(types.EntityTypeVersion)).SetSource("synthetic-not-a-real-file").SetSize(29).SetStoragePolicy(policy).SetUser(owner).AddFile(src).Save(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if err := client.File.UpdateOne(src).SetPrimaryEntity(obj.ID).Exec(ctx); err != nil {
		t.Fatal(err)
	}
	h, err := hashid.New("entity-liveness-tests")
	if err != nil {
		t.Fatal(err)
	}
	fc := NewFileClient(client, conf.SQLiteDB, h)
	f := &entityLivenessFixture{client: client, files: fc, source: src, destination: dst, object: obj, owner: owner, policy: policy, trace: trace, driver: driver}
	f.source = f.snapshot(t)
	return f
}

func (f *entityLivenessFixture) snapshot(t *testing.T) *ent.File {
	t.Helper()
	src, err := f.client.File.Query().Where(file.ID(f.source.ID)).WithEntities().WithMetadata().Only(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	return src
}

func (f *entityLivenessFixture) copy(snapshot *ent.File) error {
	ctx := context.Background()
	fc, tx, txCtx, err := WithTx(ctx, f.files)
	if err != nil {
		return err
	}
	_, _, err = fc.Copy(txCtx, []*ent.File{snapshot}, map[int][]*ent.File{snapshot.FileChildren: {f.destination}})
	if err != nil {
		_ = Rollback(tx)
		return err
	}
	return Commit(tx)
}

func (f *entityLivenessFixture) removeSource(snapshot *ent.File) error {
	fc, tx, txCtx, err := WithTx(context.Background(), f.files)
	if err != nil {
		return err
	}
	if _, _, err := fc.Delete(txCtx, []*ent.File{snapshot}, nil); err != nil {
		_ = Rollback(tx)
		return err
	}
	return Commit(tx)
}

func TestEntityLivenessStaleExplicitIDsNeverAuthorizeLiveDeletion(t *testing.T) {
	f := entityLiveFixture(t)
	ctx := context.Background()
	for _, refs := range []int{1, 0, -1} {
		if err := f.client.Entity.UpdateOne(f.object).SetReferenceCount(refs).Exec(ctx); err != nil {
			t.Fatal(err)
		}
		stale, err := f.files.StaleEntities(ctx, f.object.ID)
		if err != nil || len(stale) != 0 {
			t.Fatalf("live file edge was selected with refs=%d: %v", refs, err)
		}
		if _, err := f.files.RemoveEntitiesByID(ctx, f.object.ID); err != nil {
			t.Fatal(err)
		}
		if ok, err := f.client.Entity.Query().Where(entity.ID(f.object.ID)).Exist(ctx); err != nil || !ok {
			t.Fatal("explicit delete removed a file-referenced object", err)
		}
	}
	if err := f.client.Entity.UpdateOne(f.object).ClearFile().SetReferenceCount(1).Exec(ctx); err != nil {
		t.Fatal(err)
	}
	if stale, err := f.files.StaleEntities(ctx, f.object.ID); err != nil || len(stale) != 0 {
		t.Fatal("positive reference count was selected", err)
	}
	if err := f.client.Entity.UpdateOne(f.object).SetReferenceCount(0).Exec(ctx); err != nil {
		t.Fatal(err)
	}
	// PrimaryEntity is a scalar foreign reference, independent of M2M edges.
	// A missing edge/refcount must not authorize destruction of that object.
	for _, softDeleted := range []bool{false, true} {
		if softDeleted {
			if err := f.client.File.UpdateOneID(f.source.ID).SetDeletedAt(time.Now()).Exec(ctx); err != nil {
				t.Fatal(err)
			}
		}
		if stale, err := f.files.StaleEntities(ctx, f.object.ID); err != nil || len(stale) != 0 {
			t.Fatal("primary-referenced entity was selected", softDeleted, err)
		}
		if stale, err := f.files.StaleEntities(ctx); err != nil || len(stale) != 0 {
			t.Fatal("global scan selected primary-referenced entity", softDeleted, err)
		}
		if _, err := f.files.RemoveEntitiesByID(ctx, f.object.ID); err != nil {
			t.Fatal(err)
		}
		if exists, err := f.client.Entity.Query().Where(entity.ID(f.object.ID)).Exist(ctx); err != nil || !exists {
			t.Fatal("primary-referenced entity was deleted", softDeleted, err)
		}
	}
	if err := f.client.File.UpdateOneID(f.source.ID).SetPrimaryEntity(0).ClearDeletedAt().Exec(ctx); err != nil {
		t.Fatal(err)
	}
	if stale, err := f.files.StaleEntities(ctx, f.object.ID); err != nil || len(stale) != 1 {
		t.Fatal("unlinked zero-ref entity not selected", err)
	}
	// A stale earlier ID list must still be checked by the SQL DELETE itself.
	if err := f.client.Entity.UpdateOne(f.object).SetReferenceCount(1).AddFile(f.source).Exec(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err := f.files.RemoveEntitiesByID(ctx, f.object.ID); err != nil {
		t.Fatal(err)
	}
	if exists, err := f.client.Entity.Query().Where(entity.ID(f.object.ID)).Exist(ctx); err != nil || !exists {
		t.Fatal("delete statement did not recheck liveness", err)
	}
}

func TestEntityLivenessCASUsesGuardedSQLUpdateNotEntEdgeSelection(t *testing.T) {
	f := entityLiveFixture(t)
	before := len(f.trace.snapshot())
	if err := f.copy(f.source); err != nil {
		t.Fatal(err)
	}
	found := false
	for _, line := range f.trace.snapshot()[before:] {
		upper := strings.ToUpper(line)
		update := strings.Index(upper, "UPDATE ")
		if update < 0 {
			continue
		}
		rest := line[update+len("UPDATE "):]
		if !strings.HasPrefix(rest, "`entities`") && !strings.HasPrefix(rest, "\"entities\"") {
			continue
		}
		where := strings.Index(strings.ToUpper(rest), " WHERE ")
		if where < 0 {
			t.Fatal("entity ref update has no predicate")
		}
		guard := rest[where:]
		for _, field := range []string{"reference_count", "file_entities", "upload_session_id", "deleted_at"} {
			if !strings.Contains(guard, field) {
				t.Fatalf("entity CAS UPDATE lost %s guard: %s", field, line)
			}
		}
		found = true
	}
	if !found {
		t.Fatal("did not observe the actual guarded entity UPDATE")
	}
}

func TestEntityLivenessDeleteWinsRejectsCachedCopyBeforePhysicalRecycle(t *testing.T) {
	f := entityLiveFixture(t)
	snapshot := f.source
	done := make(chan error, 1)
	go func() { done <- f.removeSource(snapshot) }()
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	stale, err := f.files.StaleEntities(context.Background(), f.object.ID)
	if err != nil || len(stale) != 1 {
		t.Fatal("deleted source did not produce a recycle candidate", err)
	}
	if err := f.copy(snapshot); !errors.Is(err, ErrStaleEntityReference) {
		t.Fatalf("cached copy resurrected retired entity: %v", err)
	}
	count, err := f.client.File.Query().Where(file.FileChildren(f.destination.ID)).Count(context.Background())
	if err != nil || count != 0 {
		t.Fatal("failed cached copy left a file or primary entity", err)
	}
	if _, err := f.files.RemoveEntitiesByID(context.Background(), f.object.ID); err != nil {
		t.Fatal(err)
	}
	if exists, _ := f.client.Entity.Query().Where(entity.ID(f.object.ID)).Exist(context.Background()); exists {
		t.Fatal("safe unreferenced entity was not removed")
	}
}

func TestEntityLivenessCopyWinsKeepsObjectOutOfExplicitRecycler(t *testing.T) {
	f := entityLiveFixture(t)
	if err := f.copy(f.source); err != nil {
		t.Fatal(err)
	}
	if err := f.removeSource(f.source); err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	obj, err := f.client.Entity.Query().Where(entity.ID(f.object.ID)).WithFile().Only(ctx)
	if err != nil || obj.ReferenceCount != 1 || len(obj.Edges.File) != 1 {
		t.Fatal("copied object reference was lost", err)
	}
	if stale, err := f.files.StaleEntities(ctx, f.object.ID); err != nil || len(stale) != 0 {
		t.Fatal("explicit recycler selected copied entity", err)
	}
	if _, err := f.files.RemoveEntitiesByID(ctx, f.object.ID); err != nil {
		t.Fatal(err)
	}
	if exists, err := f.client.Entity.Query().Where(entity.ID(f.object.ID)).Exist(ctx); err != nil || !exists {
		t.Fatal("copied object was removed", err)
	}
}

func TestEntityLivenessPartialCASFailureRollsBackAllNewEdges(t *testing.T) {
	f := entityLiveFixture(t)
	ctx := context.Background()
	old, err := f.client.Entity.Create().SetType(int(types.EntityTypeVersion)).SetSource("synthetic-old-version").SetSize(7).SetStoragePolicy(f.policy).SetUser(f.owner).AddFile(f.source).Save(ctx)
	if err != nil {
		t.Fatal(err)
	}
	snapshot := f.snapshot(t)
	if _, err := f.files.UnlinkEntity(ctx, old, f.source, f.owner); err != nil {
		t.Fatal(err)
	}
	if err := f.copy(snapshot); !errors.Is(err, ErrStaleEntityReference) {
		t.Fatalf("partial CAS accepted stale version: %v", err)
	}
	obj, err := f.client.Entity.Query().Where(entity.ID(f.object.ID)).WithFile().Only(ctx)
	if err != nil || obj.ReferenceCount != 1 || len(obj.Edges.File) != 1 {
		t.Fatal("partial CAS was not rolled back", err)
	}
	if n, _ := f.client.File.Query().Where(file.FileChildren(f.destination.ID)).Count(ctx); n != 0 {
		t.Fatal("partial failed copy retained target")
	}
}

func TestEntityLivenessBareCopyOwnsRollbackOfPartialCAS(t *testing.T) {
	f := entityLiveFixture(t)
	ctx := context.Background()
	old, err := f.client.Entity.Create().SetType(int(types.EntityTypeVersion)).SetSource("synthetic-old-version").SetSize(7).SetStoragePolicy(f.policy).SetUser(f.owner).AddFile(f.source).Save(ctx)
	if err != nil {
		t.Fatal(err)
	}
	snapshot := f.snapshot(t)
	if _, err := f.files.UnlinkEntity(ctx, old, f.source, f.owner); err != nil {
		t.Fatal(err)
	}
	_, _, err = f.files.Copy(ctx, []*ent.File{snapshot}, map[int][]*ent.File{snapshot.FileChildren: {f.destination}})
	if !errors.Is(err, ErrStaleEntityReference) {
		t.Fatalf("bare copy accepted stale version: %v", err)
	}
	obj, err := f.client.Entity.Query().Where(entity.ID(f.object.ID)).WithFile().Only(ctx)
	if err != nil || obj.ReferenceCount != 1 || len(obj.Edges.File) != 1 {
		t.Fatal("bare copy partial CAS was not rolled back", err)
	}
	if n, _ := f.client.File.Query().Where(file.FileChildren(f.destination.ID)).Count(ctx); n != 0 {
		t.Fatal("bare failed copy retained target")
	}
}

func TestEntityLivenessForeignLiveReferenceCannotStandInForSourceEdge(t *testing.T) {
	f := entityLiveFixture(t)
	if err := f.copy(f.source); err != nil {
		t.Fatal(err)
	}
	snapshot := f.source
	if err := f.removeSource(snapshot); err != nil {
		t.Fatal(err)
	}
	if err := f.client.File.Update().Where(file.FileChildren(f.destination.ID)).SetName("existing-copy.txt").Exec(context.Background()); err != nil {
		t.Fatal(err)
	}
	if err := f.copy(snapshot); !errors.Is(err, ErrStaleEntityReference) {
		t.Fatalf("unrelated live reference authorized cached source: %v", err)
	}
	obj, err := f.client.Entity.Get(context.Background(), f.object.ID)
	if err != nil || obj.ReferenceCount != 1 {
		t.Fatal("cached source changed unrelated live reference", err)
	}
}

func TestEntityLivenessPrimaryRestoreRequiresCurrentLiveFileEdge(t *testing.T) {
	for _, mode := range []string{"unlinked", "foreign-live", "uploading", "soft-deleted"} {
		t.Run(mode, func(t *testing.T) {
			f := entityLiveFixture(t)
			ctx := context.Background()
			if err := f.files.SetPrimaryEntity(ctx, f.source, f.object.ID); err != nil {
				t.Fatal(err)
			}
			if mode == "foreign-live" {
				if err := f.copy(f.source); err != nil {
					t.Fatal(err)
				}
			}
			switch mode {
			case "unlinked", "foreign-live":
				if _, err := f.files.UnlinkEntity(ctx, f.object, f.source, f.owner); err != nil {
					t.Fatal(err)
				}
			case "uploading":
				if err := f.client.Entity.UpdateOne(f.object).SetUploadSessionID(uuid.Must(uuid.NewV4())).Exec(ctx); err != nil {
					t.Fatal(err)
				}
			case "soft-deleted":
				if err := f.client.Entity.UpdateOne(f.object).SetDeletedAt(time.Now()).Exec(ctx); err != nil {
					t.Fatal(err)
				}
			}
			if err := f.files.SetPrimaryEntity(ctx, f.source, f.object.ID); !errors.Is(err, ErrStaleEntityReference) {
				t.Fatalf("stale primary restored: %v", err)
			}
		})
	}
}

type entityLivenessZeroChangedResult struct{ sql.Result }

func (entityLivenessZeroChangedResult) RowsAffected() (int64, error) { return 0, nil }

type entityLivenessZeroChangedDriver struct {
	dialect.Driver
	forced int
}

func (d *entityLivenessZeroChangedDriver) Exec(ctx context.Context, query string, args, value any) error {
	if err := d.Driver.Exec(ctx, query, args, value); err != nil {
		return err
	}
	d.forceZero(query, value)
	return nil
}

func (d *entityLivenessZeroChangedDriver) forceZero(query string, value any) {
	if strings.HasPrefix(query, "UPDATE `files`") && strings.Contains(query, "`primary_entity`") {
		if result, ok := value.(*sql.Result); ok {
			*result = entityLivenessZeroChangedResult{*result}
			d.forced++
		}
	}
}

func (d *entityLivenessZeroChangedDriver) Tx(ctx context.Context) (dialect.Tx, error) {
	tx, err := d.Driver.Tx(ctx)
	if err != nil {
		return nil, err
	}
	return &entityLivenessZeroChangedTx{Tx: tx, driver: d}, nil
}

type entityLivenessZeroChangedTx struct {
	dialect.Tx
	driver *entityLivenessZeroChangedDriver
}

func (tx *entityLivenessZeroChangedTx) Exec(ctx context.Context, query string, args, value any) error {
	if err := tx.Tx.Exec(ctx, query, args, value); err != nil {
		return err
	}
	tx.driver.forceZero(query, value)
	return nil
}

func TestEntityLivenessPrimaryRestoreAcceptsZeroChangedRowsOnlyWhenStillLive(t *testing.T) {
	f := entityLiveFixture(t)
	driver := &entityLivenessZeroChangedDriver{Driver: f.driver}
	client := ent.NewClient(ent.Driver(driver))
	h, err := hashid.New("entity-liveness-tests")
	if err != nil {
		t.Fatal(err)
	}
	fc := NewFileClient(client, conf.SQLiteDB, h)
	ctx := context.Background()
	// The real SQLite statement executes. Only its changed-rows reporting is
	// changed to simulate MySQL's legitimate no-op UPDATE result.
	if err := fc.SetPrimaryEntity(ctx, f.source, f.object.ID); err != nil {
		t.Fatal("live idempotent primary update rejected", err)
	}
	if driver.forced != 1 {
		t.Fatal("test did not intercept the primary UPDATE")
	}
	if _, err := f.files.UnlinkEntity(ctx, f.object, f.source, f.owner); err != nil {
		t.Fatal(err)
	}
	if err := fc.SetPrimaryEntity(ctx, f.source, f.object.ID); !errors.Is(err, ErrStaleEntityReference) {
		t.Fatal("zero changed rows incorrectly accepted stale primary", err)
	}
}

func TestEntityLivenessPrimaryRestoreDoesNotChangeVersionModificationTime(t *testing.T) {
	f := entityLiveFixture(t)
	modified := time.Unix(1_700_000_000, 0).UTC()
	if err := f.client.Entity.UpdateOne(f.object).SetUpdatedAt(modified).Exec(context.Background()); err != nil {
		t.Fatal(err)
	}
	if err := f.files.SetPrimaryEntity(context.Background(), f.source, f.object.ID); err != nil {
		t.Fatal(err)
	}
	object, err := f.client.Entity.Get(context.Background(), f.object.ID)
	if err != nil || !object.UpdatedAt.Equal(modified) {
		t.Fatal("primary restore changed the version's modification time", err)
	}
}

func (f *entityLivenessFixture) pendingSnapshot(t *testing.T, uploading bool, entityType types.EntityType) *ent.File {
	t.Helper()
	ctx := context.Background()
	stm := f.client.Entity.UpdateOne(f.object).SetType(int(entityType))
	if uploading {
		stm.SetUploadSessionID(uuid.Must(uuid.NewV4()))
	}
	if err := stm.Exec(ctx); err != nil {
		t.Fatal(err)
	}
	if err := f.client.File.UpdateOneID(f.source.ID).SetPrimaryEntity(0).SetSize(0).Exec(ctx); err != nil {
		t.Fatal(err)
	}
	return f.snapshot(t)
}

func TestEntityLivenessCachedUploadCompletionCannotPublishSelectedGCEntity(t *testing.T) {
	f := entityLiveFixture(t)
	snapshot := f.pendingSnapshot(t, true, types.EntityTypeVersion)
	resume := make(chan struct{})
	var resumeOnce sync.Once
	release := func() { resumeOnce.Do(func() { close(resume) }) }
	defer release()
	done := make(chan error, 1)
	go func() {
		<-resume // the request has already loaded the old pending entities
		done <- f.files.UpgradePlaceholder(context.Background(), snapshot, nil, f.object.ID, types.EntityTypeVersion)
	}()
	ctx := context.Background()
	if _, err := f.files.RemoveStaleEntities(ctx, snapshot); err != nil {
		t.Fatal(err)
	}
	if stale, err := f.files.StaleEntities(ctx, f.object.ID); err != nil || len(stale) != 1 {
		t.Fatal("old uploading entity was not selected for GC", err)
	}
	release()
	if err := <-done; !errors.Is(err, ErrStaleEntityReference) {
		t.Fatal("cached completion republished an already selected GC object", err)
	}
	object, err := f.client.Entity.Get(ctx, f.object.ID)
	if err != nil || object.ReferenceCount != 0 || object.UploadSessionID == nil {
		t.Fatal("failed completion changed the retired placeholder", err)
	}
	target, err := f.client.File.Get(ctx, f.source.ID)
	if err != nil || target.PrimaryEntity != 0 || target.Size != 0 {
		t.Fatal("failed completion published a dangling primary", err)
	}
	if _, err := f.files.RemoveEntitiesByID(ctx, f.object.ID); err != nil {
		t.Fatal(err)
	}
}

func TestEntityLivenessCachedUploadCompletionCannotBypassAdminClaim(t *testing.T) {
	f := entityLiveFixture(t)
	snapshot := f.pendingSnapshot(t, true, types.EntityTypeVersion)
	admin := f.adminContext(t)
	if claimed, err := f.files.StaleEntities(admin, f.object.ID); err != nil || len(claimed) != 1 {
		t.Fatal("admin did not claim pending entity", err)
	}
	if err := f.files.UpgradePlaceholder(context.Background(), snapshot, nil, f.object.ID, types.EntityTypeVersion); !errors.Is(err, ErrStaleEntityReference) {
		t.Fatal("cached completion bypassed durable admin claim", err)
	}
	object, err := f.client.Entity.Get(schema.SkipSoftDelete(context.Background()), f.object.ID)
	if err != nil || object.DeletedAt == nil || object.UploadSessionID == nil {
		t.Fatal("failed completion cleared admin claim or upload state", err)
	}
	target, err := f.client.File.Get(context.Background(), f.source.ID)
	if err != nil || target.PrimaryEntity != 0 || target.Size != 0 {
		t.Fatal("claimed completion changed the file", err)
	}
}

func TestEntityLivenessUploadCompletionAllowsLiveImportAndIdempotentRetry(t *testing.T) {
	for _, mode := range []string{"normal", "nil-session-import", "thumbnail"} {
		t.Run(mode, func(t *testing.T) {
			f := entityLiveFixture(t)
			entityType := types.EntityTypeVersion
			if mode == "thumbnail" {
				entityType = types.EntityTypeThumbnail
			}
			snapshot := f.pendingSnapshot(t, mode != "nil-session-import", entityType)
			modified := time.Unix(1_700_000_000, 0).UTC()
			for retry := 0; retry < 2; retry++ {
				if err := f.files.UpgradePlaceholder(context.Background(), snapshot, &modified, f.object.ID, entityType); err != nil {
					t.Fatal("live completion/retry rejected", err)
				}
			}
			object, err := f.client.Entity.Get(context.Background(), f.object.ID)
			if err != nil || object.UploadSessionID != nil || object.ReferenceCount != 1 || !object.UpdatedAt.Equal(modified) {
				t.Fatal("live completion left incorrect entity state", err)
			}
			target, err := f.client.File.Get(context.Background(), f.source.ID)
			if err != nil {
				t.Fatal(err)
			}
			if entityType == types.EntityTypeVersion && (target.PrimaryEntity != f.object.ID || target.Size != 29) {
				t.Fatal("live completion did not publish the version")
			}
			if entityType == types.EntityTypeThumbnail && (target.PrimaryEntity != 0 || target.Size != 0) {
				t.Fatal("thumbnail completion replaced the primary file")
			}
		})
	}
}

func TestEntityLivenessUploadCompletionRollsBackClearedSessionWhenFileUpdateFails(t *testing.T) {
	for _, inherited := range []bool{false, true} {
		t.Run(fmt.Sprintf("inherited=%t", inherited), func(t *testing.T) {
			f := entityLiveFixture(t)
			snapshot := f.pendingSnapshot(t, true, types.EntityTypeVersion)
			forced := errors.New("synthetic file publication failure")
			clearedBeforeFailure := false
			f.client.File.Use(func(next ent.Mutator) ent.Mutator {
				return ent.MutateFunc(func(ctx context.Context, m ent.Mutation) (ent.Value, error) {
					if mutation, ok := m.(*ent.FileMutation); ok {
						if primary, set := mutation.PrimaryEntity(); set && primary == f.object.ID {
							object, err := mutation.Client().Entity.Get(ctx, f.object.ID)
							if err != nil {
								return nil, err
							}
							clearedBeforeFailure = object.UploadSessionID == nil
							return nil, forced
						}
					}
					return next.Mutate(ctx, m)
				})
			})
			fc, ctx := f.files, context.Background()
			var tx *Tx
			if inherited {
				var err error
				fc, tx, ctx, err = WithTx(ctx, fc)
				if err != nil {
					t.Fatal(err)
				}
			}
			err := fc.UpgradePlaceholder(ctx, snapshot, nil, f.object.ID, types.EntityTypeVersion)
			if inherited {
				_ = Rollback(tx)
			}
			if !clearedBeforeFailure || !errors.Is(err, forced) {
				t.Fatal("test did not fail after clearing the session", err)
			}
			object, err := f.client.Entity.Get(context.Background(), f.object.ID)
			if err != nil || object.UploadSessionID == nil {
				t.Fatal("partial completion did not roll back session clear", err)
			}
			target, err := f.client.File.Get(context.Background(), f.source.ID)
			if err != nil || target.PrimaryEntity != 0 || target.Size != 0 {
				t.Fatal("partial completion retained the new primary/size", err)
			}
		})
	}
}

func (f *entityLivenessFixture) adminContext(t *testing.T) context.Context {
	t.Helper()
	permissions := &boolset.BooleanSet{}
	boolset.Set(types.GroupPermissionIsAdmin, true, permissions)
	group, err := f.client.Group.Create().SetName("synthetic-admin").SetPermissions(permissions).SetStoragePolicyID(f.policy.ID).Save(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	actor, err := f.client.User.Create().SetEmail("liveness-admin@example.test").SetNick("synthetic-admin").SetGroup(group).Save(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	actor, err = f.client.User.Query().Where(user.ID(actor.ID)).WithGroup().Only(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.WithValue(context.Background(), UserCtx{}, actor)
	return context.WithValue(ctx, AllowLiveEntityRemovalCtx{}, true)
}

func TestEntityLivenessAdminRemovalClaimsBeforeStorageIOAndBlocksCachedWriters(t *testing.T) {
	f := entityLiveFixture(t)
	untouched, err := f.client.Entity.Create().SetType(int(types.EntityTypeVersion)).SetSource("synthetic-unselected-version").SetSize(7).SetStoragePolicy(f.policy).SetUser(f.owner).AddFile(f.source).Save(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	ctx := f.adminContext(t)
	// Without the explicit trusted opt-in, even an administrator doing routine
	// automatic cleanup cannot select a live entity.
	automatic := context.WithValue(ctx, AllowLiveEntityRemovalCtx{}, false)
	if stale, err := f.files.StaleEntities(automatic, f.object.ID); err != nil || len(stale) != 0 {
		t.Fatal("admin actor alone bypassed GC safety", err)
	}
	if stale, err := f.files.StaleEntities(ctx); err != nil || len(stale) != 0 {
		t.Fatal("admin flag without explicit IDs bypassed GC safety", err)
	}
	if _, err := f.files.RemoveEntitiesByID(ctx, f.object.ID); err != nil {
		t.Fatal(err)
	}
	if exists, err := f.client.Entity.Query().Where(entity.ID(f.object.ID)).Exist(context.Background()); err != nil || !exists {
		t.Fatal("unclaimed live entity was removed", err)
	}
	claimed, err := f.files.StaleEntities(ctx, f.object.ID)
	if err != nil || len(claimed) != 1 || claimed[0].DeletedAt == nil || len(claimed[0].Edges.File) != 1 {
		t.Fatal("explicit admin request did not durably claim and load live edges", err)
	}
	// Simulate storage deletion failing: keep the claim but do not remove the
	// database record. Cached Copy / version restore still must not reference it.
	if err := f.copy(f.source); !errors.Is(err, ErrStaleEntityReference) {
		t.Fatal("admin-claimed entity accepted a cached copy", err)
	}
	if err := f.files.SetPrimaryEntity(context.Background(), f.source, f.object.ID); !errors.Is(err, ErrStaleEntityReference) {
		t.Fatal("admin-claimed entity accepted a primary restore", err)
	}
	if retried, err := f.files.StaleEntities(ctx, f.object.ID); err != nil || len(retried) != 1 || retried[0].DeletedAt == nil {
		t.Fatal("admin retry could not select previously claimed entity", err)
	}
	for _, cleanupCtx := range []context.Context{context.Background(), automatic} {
		if stale, err := f.files.StaleEntities(cleanupCtx, f.object.ID); err != nil || len(stale) != 0 {
			t.Fatal("automatic recycler selected admin claim", err)
		}
		if _, err := f.files.RemoveEntitiesByID(cleanupCtx, f.object.ID); err != nil {
			t.Fatal(err)
		}
		if exists, err := f.client.Entity.Query().Where(entity.ID(f.object.ID)).Exist(schema.SkipSoftDelete(context.Background())); err != nil || !exists {
			t.Fatal("automatic recycler deleted live admin claim", err)
		}
	}
	diff, err := f.files.RemoveEntitiesByID(ctx, f.object.ID)
	if err != nil || diff[f.owner.ID] != -29 || len(diff) != 1 {
		t.Fatal("explicit admin removal returned wrong quota reduction", diff, err)
	}
	if exists, err := f.client.Entity.Query().Where(entity.ID(f.object.ID)).Exist(schema.SkipSoftDelete(context.Background())); err != nil || exists {
		t.Fatal("explicit admin removal retained claimed record", err)
	}
	if unselected, err := f.client.Entity.Get(schema.SkipSoftDelete(context.Background()), untouched.ID); err != nil || unselected.DeletedAt != nil {
		t.Fatal("explicit admin request claimed or removed an unselected ID", err)
	}
}

func TestEntityLivenessAdminRemovalQuotaUsesActualCurrentEdges(t *testing.T) {
	f := entityLiveFixture(t)
	if err := f.copy(f.source); err != nil {
		t.Fatal(err)
	}
	if err := f.client.File.Update().Where(file.FileChildren(f.destination.ID)).SetDeletedAt(time.Now()).Exec(context.Background()); err != nil {
		t.Fatal(err)
	}
	otherOwner, err := f.client.User.Create().SetEmail("liveness-other@example.test").SetNick("synthetic-other").SetGroupID(f.owner.GroupUsers).Save(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	otherDestination, err := f.client.File.Create().SetName("").SetType(int(types.FileTypeFolder)).SetOwner(otherOwner).Save(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := f.files.Copy(context.Background(), []*ent.File{f.source}, map[int][]*ent.File{f.source.FileChildren: {otherDestination}}); err != nil {
		t.Fatal(err)
	}
	ctx := f.adminContext(t)
	// A deliberately inconsistent legacy count must not be used for quota:
	// three actual file references in two owners (including a restorable soft-
	// deleted file) each own the entity's size.
	if err := f.client.Entity.UpdateOne(f.object).SetReferenceCount(0).Exec(context.Background()); err != nil {
		t.Fatal(err)
	}
	if claimed, err := f.files.StaleEntities(ctx, f.object.ID); err != nil || len(claimed) != 1 || len(claimed[0].Edges.File) != 3 {
		t.Fatal("admin claim did not include all true edges", err)
	}
	diff, err := f.files.RemoveEntitiesByID(ctx, f.object.ID)
	if err != nil || diff[f.owner.ID] != -58 || diff[otherOwner.ID] != -29 || len(diff) != 2 {
		t.Fatal("admin quota did not use actual file relations", diff, err)
	}
}

func TestEntityLivenessConcurrentAdminRemovalReducesQuotaOnlyOnce(t *testing.T) {
	f := entityLiveFixture(t)
	ctx := f.adminContext(t)
	if _, err := f.files.StaleEntities(ctx, f.object.ID); err != nil {
		t.Fatal(err)
	}
	start := make(chan struct{})
	type removalResult struct {
		diff map[int]int64
		err  error
	}
	results := make(chan removalResult, 2)
	for attempt := 0; attempt < 2; attempt++ {
		go func() {
			<-start
			diff, err := f.files.RemoveEntitiesByID(ctx, f.object.ID)
			results <- removalResult{diff, err}
		}()
	}
	close(start)
	var reduced int64
	for attempt := 0; attempt < 2; attempt++ {
		result := <-results
		if result.err != nil {
			t.Fatal(result.err)
		}
		reduced += result.diff[f.owner.ID]
	}
	if reduced != -29 {
		t.Fatal("concurrent admin removals reduced the same file quota twice", reduced)
	}
	if exists, err := f.client.Entity.Query().Where(entity.ID(f.object.ID)).Exist(schema.SkipSoftDelete(context.Background())); err != nil || exists {
		t.Fatal("concurrent admin removals retained claimed entity", err)
	}
}

func TestEntityLivenessUntrustedAdminRemovalFlagNeverBypassesGC(t *testing.T) {
	for _, mode := range []string{"missing-actor", "missing-group", "missing-permissions", "ordinary-actor", "non-bool-flag", "false-flag"} {
		t.Run(mode, func(t *testing.T) {
			f := entityLiveFixture(t)
			ctx := context.WithValue(context.Background(), AllowLiveEntityRemovalCtx{}, true)
			switch mode {
			case "missing-group":
				ctx = context.WithValue(ctx, UserCtx{}, f.owner)
			case "missing-permissions":
				actor := &ent.User{ID: f.owner.ID}
				actor.SetGroup(&ent.Group{})
				ctx = context.WithValue(ctx, UserCtx{}, actor)
			case "ordinary-actor":
				actor, err := f.client.User.Query().Where(user.ID(f.owner.ID)).WithGroup().Only(context.Background())
				if err != nil {
					t.Fatal(err)
				}
				ctx = context.WithValue(ctx, UserCtx{}, actor)
			case "non-bool-flag":
				ctx = context.WithValue(f.adminContext(t), AllowLiveEntityRemovalCtx{}, "true")
			case "false-flag":
				ctx = context.WithValue(f.adminContext(t), AllowLiveEntityRemovalCtx{}, false)
			}
			if stale, err := f.files.StaleEntities(ctx, f.object.ID); err != nil || len(stale) != 0 {
				t.Fatal("untrusted flag selected live entity", err)
			}
			if _, err := f.files.RemoveEntitiesByID(ctx, f.object.ID); err != nil {
				t.Fatal(err)
			}
			obj, err := f.client.Entity.Get(schema.SkipSoftDelete(context.Background()), f.object.ID)
			if err != nil || obj.DeletedAt != nil {
				t.Fatal("untrusted flag claimed or removed live entity", err)
			}
		})
	}
}

func TestEntityLivenessConcurrentCopyAndDeleteHasOnlySafeOutcomes(t *testing.T) {
	for round := 0; round < 8; round++ {
		f := entityLiveFixture(t)
		start := make(chan struct{})
		var wg sync.WaitGroup
		wg.Add(2)
		var copyErr, deleteErr error
		go func() { defer wg.Done(); <-start; copyErr = f.copy(f.source) }()
		go func() { defer wg.Done(); <-start; deleteErr = f.removeSource(f.source) }()
		close(start)
		wg.Wait()
		if deleteErr != nil {
			t.Fatal("concurrent delete failed", deleteErr)
		}
		if copyErr != nil && !errors.Is(copyErr, ErrStaleEntityReference) {
			t.Fatal("unexpected concurrent copy failure", copyErr)
		}
		ctx := context.Background()
		targets, err := f.client.File.Query().Where(file.FileChildren(f.destination.ID)).All(ctx)
		if err != nil {
			t.Fatal(err)
		}
		stale, err := f.files.StaleEntities(ctx, f.object.ID)
		if err != nil {
			t.Fatal(err)
		}
		if copyErr == nil {
			if len(targets) != 1 || targets[0].PrimaryEntity != f.object.ID || len(stale) != 0 {
				t.Fatal("successful copy became a recycle candidate")
			}
		} else if len(targets) != 0 || len(stale) != 1 {
			t.Fatal("losing cached copy retained an entity reference")
		}
		if _, err := f.files.RemoveEntitiesByID(ctx, f.object.ID); err != nil {
			t.Fatal(err)
		}
		exists, err := f.client.Entity.Query().Where(entity.ID(f.object.ID)).Exist(ctx)
		if err != nil || exists != (copyErr == nil) {
			t.Fatal("conditional recycler did not preserve exactly live objects", err)
		}
	}
}
