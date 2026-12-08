package inventory

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/cloudreve/Cloudreve/v4/ent"
	"github.com/cloudreve/Cloudreve/v4/ent/entity"
	"github.com/cloudreve/Cloudreve/v4/ent/schema"
	"github.com/cloudreve/Cloudreve/v4/internal/reloadretention"
	"github.com/cloudreve/Cloudreve/v4/inventory/types"
)

func reloadGCOrphan(t *testing.T, f *entityLivenessFixture, name string, keepPhysical bool) *ent.Entity {
	t.Helper()
	create := f.client.Entity.Create().SetSource(name).SetType(int(types.EntityTypeVersion)).SetSize(29).
		SetReferenceCount(0).SetStoragePolicy(f.policy).SetUser(f.owner)
	if keepPhysical {
		create.SetRecycleOptions(&types.EntityRecycleOption{UnlinkOnly: true})
	}
	object, err := create.Save(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	return object
}

func reserveReloadGCEntity(t *testing.T, f *entityLivenessFixture, id, seed int) {
	t.Helper()
	_, tx, ctx, err := WithTx(context.Background(), f.files)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = Rollback(tx) }()
	exec, err := tx.UploadFenceExecutor()
	if err != nil {
		t.Fatal(err)
	}
	key := func(n int) string { return fmt.Sprintf("%064x", seed*10+n) }
	r := reloadretention.Registration{SessionKey: key(1), BindingKey: key(2), LocatorKey: key(3),
		OwnerID: int64(f.owner.ID), FileID: int64(f.source.ID), EntityID: int64(id), PolicyID: int64(f.policy.ID),
		ExpiresUnix: 100, TotalBytes: 29, ChunkBytes: 8}
	if err := reloadretention.InsertRegistrationOn(ctx, exec, r); err != nil {
		t.Fatal(err)
	}
	if err := Commit(tx); err != nil {
		t.Fatal(err)
	}
}

func assertReloadGCSelection(t *testing.T, rows []*ent.Entity, err error, ids ...int) {
	t.Helper()
	if err != nil || len(rows) != len(ids) {
		t.Fatalf("wrong GC selection size: got %d, want %d (%v)", len(rows), len(ids), err)
	}
	want := make(map[int]bool, len(ids))
	for _, id := range ids {
		want[id] = true
	}
	for _, row := range rows {
		if !want[row.ID] {
			t.Fatalf("GC selected unexpected entity %d", row.ID)
		}
		delete(want, row.ID)
	}
}

func TestReloadRetentionGCStockNoSchemaBehavior(t *testing.T) {
	f := entityLiveFixture(t)
	ctx := context.Background()
	old := reloadGCOrphan(t, f, "ordinary-unregistered-orphan", true)
	rows, err := f.files.StaleEntities(ctx)
	assertReloadGCSelection(t, rows, err, old.ID)
	rows, err = f.files.StaleEntities(ctx, old.ID, f.object.ID)
	assertReloadGCSelection(t, rows, err, old.ID)
	admin := f.adminContext(t)
	rows, err = f.files.StaleEntities(admin, old.ID)
	assertReloadGCSelection(t, rows, err, old.ID)
	if rows[0].DeletedAt == nil {
		t.Fatal("legacy administrator claim did not mark its entity")
	}
	if _, err := f.files.RemoveEntitiesByID(admin, old.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := f.client.Entity.Get(schema.SkipSoftDelete(ctx), old.ID); !ent.IsNotFound(err) {
		t.Fatalf("legacy administrator deletion retained its entity: %v", err)
	}
}

func TestReloadRetentionGCProtectsSweepAdminAndFinalDelete(t *testing.T) {
	f := entityLiveFixture(t)
	ctx := context.Background()
	admin := f.adminContext(t)
	if err := reloadretention.ProvisionSchema(ctx, f.client, reloadretention.SQLite); err != nil {
		t.Fatal(err)
	}
	if err := reloadretention.ProvisionOutboxSchema(ctx, f.client, reloadretention.SQLite); err != nil {
		t.Fatal(err)
	}
	retained := reloadGCOrphan(t, f, "retained-unlinked-object", true)
	ordinary := reloadGCOrphan(t, f, "ordinary-orphan", false)
	reserveReloadGCEntity(t, f, retained.ID, 1)
	reserveReloadGCEntity(t, f, f.object.ID, 2)

	rows, err := f.files.StaleEntities(ctx)
	assertReloadGCSelection(t, rows, err, ordinary.ID)
	rows, err = f.files.StaleEntities(ctx, retained.ID, ordinary.ID, f.object.ID)
	assertReloadGCSelection(t, rows, err, ordinary.ID)
	if _, err := f.files.RemoveEntitiesByID(ctx, retained.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := f.client.Entity.Get(ctx, retained.ID); err != nil {
		t.Fatalf("ordinary final delete removed retained orphan: %v", err)
	}

	for _, forbidden := range []int{retained.ID, f.object.ID} {
		rows, err := f.files.StaleEntities(admin, ordinary.ID, forbidden, ordinary.ID)
		if !errors.Is(err, ErrReloadRetainedEntity) || len(rows) != 0 {
			t.Fatalf("explicit admin could claim retained or mixed selection: %v", err)
		}
		for _, id := range []int{ordinary.ID, forbidden} {
			object, err := f.client.Entity.Get(schema.SkipSoftDelete(ctx), id)
			if err != nil || object.DeletedAt != nil {
				t.Fatalf("admin refusal nevertheless marked entity %d: %v", id, err)
			}
		}
	}
	rows, err = f.files.StaleEntities(admin, ordinary.ID)
	assertReloadGCSelection(t, rows, err, ordinary.ID)
	if rows[0].DeletedAt == nil {
		t.Fatal("unrelated administrator claim no longer works")
	}
	if err := f.client.Entity.Update().Where(entity.ID(retained.ID)).SetDeletedAt(time.Now()).Exec(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err := f.files.RemoveEntitiesByID(admin, ordinary.ID, retained.ID); !errors.Is(err, ErrReloadRetainedEntity) {
		t.Fatalf("admin final delete bypassed protection after a stale claim: %v", err)
	}
	// Also exercise the final SQL predicates directly without the preflight:
	// an old claimed model cannot become authority over a retained row.
	bound, tx, txCtx, err := WithTx(admin, f.files)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = Rollback(tx) }()
	fc := bound.(*fileClient)
	if err := LockStorageUsers(txCtx, tx, f.owner.ID); err != nil {
		t.Fatal(err)
	}
	gate, err := fc.reloadEntityGCGuard(txCtx)
	if err != nil || !gate.installed {
		t.Fatalf("same-transaction catalog check failed: %v", err)
	}
	if diff, err := fc.removeClaimedEntities(txCtx, []int{retained.ID}, gate); err != nil || len(diff) != 0 {
		t.Fatalf("old claimed model caused a retained deletion or quota update: %v %v", diff, err)
	}
	if err := Commit(tx); err != nil {
		t.Fatal(err)
	}
	if _, err := f.client.Entity.Get(schema.SkipSoftDelete(ctx), retained.ID); err != nil {
		t.Fatalf("final guarded admin SQL removed the retained row: %v", err)
	}
	if _, err := f.files.RemoveEntitiesByID(admin, ordinary.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := f.client.Entity.Get(schema.SkipSoftDelete(ctx), ordinary.ID); !ent.IsNotFound(err) {
		t.Fatalf("unrelated ordinary entity was not removed: %v", err)
	}
}

func TestReloadRetentionGCUnsafeCatalogDoesNotFallBack(t *testing.T) {
	for name, statement := range map[string]string{
		"outbox-without-owner": `CREATE TABLE upload_reload_cleanup_v1 (entity_id INTEGER)`,
		"view-deflects-owner":  `CREATE VIEW upload_reload_retention_v1 AS SELECT 1 AS entity_id`,
		"temp-case-shadow":     `CREATE TEMP TABLE UPLOAD_RELOAD_RETENTION_V1 (entity_id INTEGER)`,
	} {
		t.Run(name, func(t *testing.T) {
			f := entityLiveFixture(t)
			f.driver.DB().SetMaxOpenConns(1)
			ctx := f.adminContext(t)
			item := reloadGCOrphan(t, f, "ordinary-looking-orphan", false)
			if _, err := f.client.ExecContext(ctx, statement); err != nil {
				t.Fatal(err)
			}
			if _, err := f.files.StaleEntities(ctx, item.ID); !errors.Is(err, errReloadRetentionCatalog) {
				t.Fatalf("unsafe catalog allowed stock admin claim: %v", err)
			}
			if _, err := f.files.RemoveEntitiesByID(context.Background(), item.ID); !errors.Is(err, errReloadRetentionCatalog) {
				t.Fatalf("unsafe catalog allowed final stock deletion: %v", err)
			}
			object, err := f.client.Entity.Get(schema.SkipSoftDelete(ctx), item.ID)
			if err != nil || object.DeletedAt != nil {
				t.Fatalf("unsafe catalog changed the candidate row: %v", err)
			}
		})
	}
}
