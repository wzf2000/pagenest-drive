package inventory

import (
	"context"
	"errors"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/wzf2000/pagenest-drive/ent"
	"github.com/wzf2000/pagenest-drive/ent/schema"
	"github.com/wzf2000/pagenest-drive/internal/reloadretention"
	"github.com/wzf2000/pagenest-drive/inventory/types"
)

func TestReloadCommittedOrphanInventoryHandoff(t *testing.T) {
	ctx := context.Background()
	f, ready := retainedMutationFixture(t, true)
	r := ready.Registration
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	must(reloadretention.ProvisionCommittedOrphanSchema(ctx, f.client, reloadretention.SQLite))
	obj, err := f.client.Entity.Get(ctx, f.object.ID)
	must(err)
	root := filepath.Dir(filepath.Dir(obj.Source))
	refused := func() {
		t.Helper()
		if _, err := ReadReloadCommittedOrphanEntity(ctx, f.client, root, r); !errors.Is(err, ErrReloadCommittedOrphan) {
			t.Fatalf("ineligible entity was not refused: %v", err)
		}
		page, err := FindReloadCommittedOrphanCandidates(ctx, f.client, root, 0, 1)
		if err != nil || len(page.Registrations) != 0 || page.LastScannedEntityID != r.EntityID || page.End {
			t.Fatalf("ineligible entity did not advance the bounded reservation scan: %+v %v", page, err)
		}
	}
	refused()
	// Do not trust a zero count alone. With no scalar primary, the real
	// version edge remains a logical reference even through soft deletion.
	must(f.client.Entity.UpdateOneID(obj.ID).SetReferenceCount(0).Exec(ctx))
	must(f.client.File.UpdateOneID(f.source.ID).SetPrimaryEntity(0).SetDeletedAt(time.Now()).Exec(ctx))
	refused()
	must(f.client.File.UpdateOneID(f.source.ID).SetPrimaryEntity(obj.ID).ClearDeletedAt().Exec(schema.SkipSoftDelete(ctx)))
	must(f.client.Entity.UpdateOneID(obj.ID).SetReferenceCount(1).Exec(ctx))

	// Exercise the actual stock logical Delete, not a raw simulated detach.
	file := f.snapshot(t)
	fc, tx, txCtx := retainedMutationTx(t, f)
	objects, diff, err := fc.Delete(txCtx, []*ent.File{file}, nil)
	if err != nil || len(objects) != 1 || objects[0].ID != obj.ID || diff[f.owner.ID] != -r.TotalBytes {
		t.Fatalf("stock logical deletion did not release the full logical quota: %v %v", diff, err)
	}
	must(Commit(tx))
	ordinary, err := f.files.StaleEntities(ctx, obj.ID)
	if err != nil || len(ordinary) != 0 {
		t.Fatalf("stock GC selected committed retained object: %v", err)
	}
	_, err = f.files.RemoveEntitiesByID(ctx, obj.ID)
	must(err)
	_, err = f.client.Entity.Get(ctx, obj.ID)
	must(err)

	// A scalar primary is independently authoritative even when the only
	// current file holding it is in the trash and has no M2M edge.
	trash, err := f.client.File.Create().SetName("trashed-primary.txt").SetType(int(types.FileTypeFile)).
		SetOwner(f.owner).SetParent(f.destination).SetPrimaryEntity(obj.ID).SetDeletedAt(time.Now()).Save(ctx)
	must(err)
	refused()
	must(f.client.File.DeleteOneID(trash.ID).Exec(schema.SkipSoftDelete(ctx)))
	must(f.client.Entity.UpdateOneID(obj.ID).SetRecycleOptions(&types.EntityRecycleOption{UnlinkOnly: true}).Exec(ctx))
	refused()
	must(f.client.Entity.UpdateOneID(obj.ID).ClearRecycleOptions().Exec(ctx))

	// ClearUser on its own is not proof that the original creator was
	// hard-deleted; do not grant the NULL exception while that user exists.
	must(f.client.Entity.UpdateOneID(obj.ID).ClearUser().Exec(ctx))
	refused()
	must(f.client.Entity.UpdateOneID(obj.ID).SetUser(f.owner).Exec(ctx))
	page, err := FindReloadCommittedOrphanCandidates(ctx, f.client, root, 0, 1)
	if err != nil || !reflect.DeepEqual(page.Registrations, []reloadretention.Registration{r}) || page.LastScannedEntityID != r.EntityID || page.End {
		t.Fatalf("full committed orphan missing from bounded page: %+v %v", page, err)
	}
	next, err := FindReloadCommittedOrphanCandidates(ctx, f.client, root, page.LastScannedEntityID, 1)
	if err != nil || !next.End || len(next.Registrations) != 0 || next.LastScannedEntityID != r.EntityID {
		t.Fatalf("terminal cursor did not advance predictably: %+v %v", next, err)
	}

	// Only the filesystem witness is synthetic; all handoff/finalizer SQL
	// runs through the real Ent transaction and separate SQLite pool read.
	now := time.Now().Unix()
	digest, err := reloadretention.PhysicalIdentityKey(r.LocatorKey, 19, 23, r.TotalBytes)
	must(err)
	physical := reloadretention.PhysicalDisposition{Present: true, IdentityKey: digest, ExpectedBytes: r.TotalBytes}
	proof := reloadretention.CleanupProof{LocatorKey: r.LocatorKey, IdentityKey: digest, ConfirmedAbsent: true, ObservedUnix: now}
	_, tx, txCtx = retainedMutationTx(t, f)
	if _, err := EnqueueReloadCommittedOrphanOn(ctx, tx, root, r, now, physical); !errors.Is(err, ErrReloadCommittedOrphan) {
		t.Fatalf("detached context was accepted by queue producer: %v", err)
	}
	short := physical
	short.ExpectedBytes -= 1
	if _, err := EnqueueReloadCommittedOrphanOn(txCtx, tx, root, r, now, short); !errors.Is(err, reloadretention.ErrCommittedOrphanProof) {
		t.Fatalf("prefix-only physical proof was accepted: %v", err)
	}
	pending, err := EnqueueReloadCommittedOrphanOn(txCtx, tx, root, r, now, physical)
	must(err)
	if pending.NextIndex != 4 || pending.EpochKey != ready.EpochKey || pending.Physical.ExpectedBytes != 29 || pending.Registration != r {
		t.Fatalf("queued object lost the exact full-commit geometry: %+v", pending)
	}
	if _, err := reloadretention.ReadCommittedOrphanExact(ctx, f.client, pending); !errors.Is(err, reloadretention.ErrCommittedOrphanStale) {
		t.Fatalf("independent read saw uncommitted queue row: %v", err)
	}
	must(Commit(tx))
	seen, err := reloadretention.ReadCommittedOrphanExact(ctx, f.client, pending)
	if err != nil || seen != pending {
		t.Fatalf("independent read did not observe the committed handoff: %v", err)
	}
	refusedPage, err := FindReloadCommittedOrphanCandidates(ctx, f.client, root, 0, 1)
	if err != nil || len(refusedPage.Registrations) != 0 || refusedPage.LastScannedEntityID != r.EntityID {
		t.Fatalf("queued object leaked back into producer discovery: %+v %v", refusedPage, err)
	}

	_, tx, txCtx = retainedMutationTx(t, f)
	stale := proof
	stale.IdentityKey = strings.Repeat("b", 64)
	if err := FinalizeReloadCommittedOrphanOn(txCtx, tx, root, pending, stale); !errors.Is(err, reloadretention.ErrCommittedOrphanProof) {
		t.Fatalf("stale physical identity was accepted: %v", err)
	}
	must(Rollback(tx))
	for _, commit := range []bool{false, true} {
		_, tx, txCtx = retainedMutationTx(t, f)
		must(FinalizeReloadCommittedOrphanOn(txCtx, tx, root, pending, proof))
		if _, err := f.client.Entity.Get(ctx, obj.ID); err != nil {
			t.Fatalf("peer observed an uncommitted entity hard delete: %v", err)
		}
		if _, err := reloadretention.ReadCommittedOrphanExact(ctx, f.client, pending); err != nil {
			t.Fatalf("peer observed an uncommitted queue acknowledgment: %v", err)
		}
		if commit {
			must(Commit(tx))
		} else {
			must(Rollback(tx))
		}
	}
	if _, err := f.client.Entity.Get(schema.SkipSoftDelete(ctx), obj.ID); !ent.IsNotFound(err) {
		t.Fatalf("committed finalizer did not hard-delete the exact entity: %v", err)
	}
	if _, err := reloadretention.ReadCommittedOrphanExact(ctx, f.client, pending); !errors.Is(err, reloadretention.ErrCommittedOrphanStale) {
		t.Fatalf("committed acknowledgment left an actionable queue entry: %v", err)
	}
	must(reloadretention.ReadCommittedRegistration(ctx, f.client, r))
	still, err := reloadretention.LookupRegistrationByEntity(ctx, f.client, r.EntityID)
	if err != nil || still != r {
		t.Fatalf("original immutable reservation changed: %v", err)
	}
	rows, err := f.client.QueryContext(ctx, `SELECT epoch_key,operation_key,fence_state,next_index
		FROM upload_reload_fence_v1 WHERE session_key=?`, r.SessionKey)
	must(err)
	defer rows.Close()
	var epoch, op, state string
	var index int64
	if !rows.Next() {
		t.Fatal("original v1 fence disappeared")
	}
	must(rows.Scan(&epoch, &op, &state, &index))
	if epoch != ready.EpochKey || op != "" || state != "committed" || index != 4 || rows.Next() || rows.Err() != nil {
		t.Fatal("original v1 terminal state, epoch or full geometry changed")
	}
}

func TestReloadCommittedOrphanInventoryHardDeletedOriginalCreator(t *testing.T) {
	ctx := context.Background()
	f, ready := retainedMutationFixture(t, true, true)
	obj, err := f.client.Entity.Get(ctx, f.object.ID)
	if err != nil || obj.CreatedBy != 0 || ready.OwnerID == int64(f.owner.ID) {
		t.Fatalf("fixture did not model the original creator's hard delete: %v", err)
	}
	file := f.snapshot(t)
	fc, tx, txCtx := retainedMutationTx(t, f)
	if _, _, err := fc.Delete(txCtx, []*ent.File{file}, nil); err != nil {
		t.Fatal(err)
	}
	if err := Commit(tx); err != nil {
		t.Fatal(err)
	}
	root := filepath.Dir(filepath.Dir(obj.Source))
	recovered, err := ReadReloadCommittedOrphanEntity(ctx, f.client, root, ready.Registration)
	if err != nil || recovered.ID != obj.ID || recovered.CreatedBy != 0 {
		t.Fatalf("FK-cleared creator of a true committed orphan was not admitted: %v", err)
	}
}
