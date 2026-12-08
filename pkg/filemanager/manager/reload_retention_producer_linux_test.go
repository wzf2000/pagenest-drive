//go:build linux && go1.24

package manager

import (
	"context"
	"database/sql"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"entgo.io/ent/dialect"
	entsql "entgo.io/ent/dialect/sql"
	"github.com/cloudreve/Cloudreve/v4/ent"
	"github.com/cloudreve/Cloudreve/v4/ent/schema"
	entuser "github.com/cloudreve/Cloudreve/v4/ent/user"
	"github.com/cloudreve/Cloudreve/v4/internal/reloadfence"
	"github.com/cloudreve/Cloudreve/v4/internal/reloadobject"
	"github.com/cloudreve/Cloudreve/v4/internal/reloadretention"
	"github.com/cloudreve/Cloudreve/v4/inventory"
	"github.com/cloudreve/Cloudreve/v4/inventory/types"
	"github.com/cloudreve/Cloudreve/v4/pkg/boolset"
	"github.com/cloudreve/Cloudreve/v4/pkg/conf"
)

// Fresh SQLite, actual Ent producer and consumer, actual anchored disk. Only
// runtime activation and application-lease delivery are supplied by the
// private unit harness; no listener or stock GC path is started.
func TestReloadRetentionCommittedProducerAndConsumer(t *testing.T) {
	ctx := context.Background()
	fixture, seed, live := setupCleanupWorker(t, "whole-bytes")
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	raw, err := sql.Open("sqlite3", filepath.Join(t.TempDir(), "worker.db"))
	must(err)
	raw.SetMaxOpenConns(4)
	db := ent.NewClient(ent.Driver(entsql.OpenDB(dialect.SQLite, raw)))
	t.Cleanup(func() { _ = db.Close() })
	must(db.Schema.Create(ctx))
	must(uploadfence.ProvisionSchema(ctx, db, uploadfence.SchemaSQLite))
	must(reloadretention.ProvisionSchema(ctx, db, reloadretention.SQLite))
	must(reloadretention.ProvisionCommittedOrphanSchema(ctx, db, reloadretention.SQLite))
	for _, ddl := range []string{
		"CREATE INDEX IF NOT EXISTS ext_worker_primary_reference ON files(primary_entity)",
		"CREATE INDEX IF NOT EXISTS ext_worker_version_reference ON file_entities(entity_id)",
	} {
		_, err := db.ExecContext(ctx, ddl)
		must(err)
	}
	policy, err := db.StoragePolicy.Create().SetName("private-local").SetType(types.PolicyTypeLocal).
		SetSettings(&types.PolicySetting{ChunkSize: 7}).Save(ctx)
	must(err)
	group, err := db.Group.Create().SetName("private-group").SetPermissions(&boolset.BooleanSet{0}).Save(ctx)
	must(err)
	owner, err := db.User.Create().SetEmail("owner@example.test").SetNick("Owner").SetStatus(entuser.StatusActive).SetGroup(group).Save(ctx)
	must(err)
	entity, err := db.Entity.Create().SetSource(live).SetType(int(types.EntityTypeVersion)).SetSize(seed.registration.TotalBytes).
		SetReferenceCount(0).SetUser(owner).SetStoragePolicy(policy).Save(ctx)
	must(err)
	file, err := db.File.Create().SetOwner(owner).SetName("held.bin").SetType(int(types.FileTypeFile)).
		SetStoragePolicyFiles(policy.ID).SetPrimaryEntity(entity.ID).SetSize(entity.Size).AddEntities(entity).Save(ctx)
	must(err)
	reg := seed.registration
	reg.OwnerID, reg.FileID, reg.EntityID, reg.PolicyID = int64(owner.ID), int64(file.ID), int64(entity.ID), int64(policy.ID)
	tx, err := db.Tx(ctx)
	must(err)
	must(reloadretention.InsertRegistrationOn(ctx, tx.Client(), reg))
	_, err = tx.Client().ExecContext(ctx, "INSERT INTO upload_reload_fence_v1 (session_key,binding_key,epoch_key,operation_key,fence_state,next_index) VALUES (?,?,?,?,?,?)",
		reg.SessionKey, reg.BindingKey, strings.Repeat("9", 64), "", "committed", int64(2))
	must(err)
	must(tx.Commit())
	worker, err := NewReloadRetentionWorker(db, inventory.NewFileClient(db, conf.SQLiteDB, nil), fixture.storagePath, fixture.identity, fixture.lease)
	must(err)
	t.Cleanup(func() { _ = worker.Close() })
	worker.active = fixture.active
	if handoff, err := worker.EnqueueCommittedCandidate(ctx, reg); !errors.Is(err, inventory.ErrReloadCommittedOrphan) ||
		handoff != (reloadretention.CommittedOrphan{}) {
		t.Fatalf("still-referenced entity reached producer: %#v %v", handoff, err)
	}
	workerRawFile(t, live, "whole-bytes")
	must(db.File.DeleteOneID(file.ID).Exec(schema.SkipSoftDelete(ctx)))
	handoff, err := worker.EnqueueCommittedCandidate(ctx, reg)
	must(err)
	if handoff.Registration != reg || handoff.Physical != seed.physical || handoff.OrphanedUnix >= reg.ExpiresUnix {
		t.Fatalf("wrong full pre-expiry committed handoff: %#v", handoff)
	}
	workerRawFile(t, live, "whole-bytes")
	if _, err := db.Entity.Get(ctx, entity.ID); err != nil {
		t.Fatalf("producer disposed of business entity: %v", err)
	}
	must(worker.RunCommittedOrphan(ctx, handoff))
	if _, err := os.Lstat(live); !os.IsNotExist(err) {
		t.Fatalf("physical consumer left the owned file: %v", err)
	}
	if _, err := db.Entity.Get(ctx, entity.ID); !ent.IsNotFound(err) {
		t.Fatalf("business finalizer did not dispose of exact orphan: %v", err)
	}
	if _, err := reloadretention.ReadCommittedOrphanExact(ctx, db, handoff); !errors.Is(err, reloadretention.ErrCommittedOrphanStale) {
		t.Fatalf("outbox still looked pending after acknowledgement: %v", err)
	}
	must(reloadretention.ReadCommittedRegistration(ctx, db, reg))
}

func TestReloadRetentionCleanupRootPoolRejectsPlainAndDebugTransaction(t *testing.T) {
	raw, err := sql.Open("sqlite3", filepath.Join(t.TempDir(), "pool.db"))
	if err != nil {
		t.Fatal(err)
	}
	db := ent.NewClient(ent.Driver(entsql.OpenDB(dialect.SQLite, raw)))
	defer db.Close()
	if err := proveReloadCleanupRootPool(db); err != nil {
		t.Fatalf("trusted root pool: %v", err)
	}
	if err := proveReloadCleanupRootPool(db.Debug()); err != nil {
		t.Fatalf("Debug-wrapped root pool: %v", err)
	}
	tx, err := db.Tx(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	for _, candidate := range []*ent.Client{tx.Client(), tx.Client().Debug(), ent.NewClient()} {
		if err := proveReloadCleanupRootPool(candidate); !errors.Is(err, ErrReloadCleanupWorker) {
			t.Fatalf("transaction-bound/unsupported client was admitted: %v", err)
		}
	}
}

func TestReloadRetentionCommittedProducerObserveDoesNotMutate(t *testing.T) {
	w, work, live := setupCleanupWorker(t, "whole-bytes")
	loc, _ := reloadobject.ForSessionKey(work.registration.SessionKey)
	points := 0
	physical, err := w.observeCommittedCandidate(context.Background(), loc, 11, func(_ context.Context, observed reloadobject.Locator) error {
		if observed != loc {
			t.Fatal("candidate proof used another locator")
		}
		points++
		return nil
	})
	if err != nil || physical != work.physical || points < 2 {
		t.Fatalf("anchored observation had wrong geometry or proof count: %+v %v", physical, err)
	}
	workerRawFile(t, live, "whole-bytes")
	if _, err := w.observeCommittedCandidate(context.Background(), loc, 7, func(context.Context, reloadobject.Locator) error { return nil }); !errors.Is(err, reloadobject.ErrObjectIdentity) {
		t.Fatalf("producer accepted prefix rather than entire object: %v", err)
	}
}
