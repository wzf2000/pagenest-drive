package inventory

import (
	"context"
	"errors"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/wzf2000/pagenest-drive/ent"
	"github.com/wzf2000/pagenest-drive/ent/entity"
	"github.com/wzf2000/pagenest-drive/ent/schema"
	reloadfence "github.com/wzf2000/pagenest-drive/internal/reloadfence"
	"github.com/wzf2000/pagenest-drive/internal/reloadobject"
	"github.com/wzf2000/pagenest-drive/internal/reloadretention"
	"github.com/wzf2000/pagenest-drive/inventory/types"
	"github.com/gofrs/uuid"
)

func retainedMutationFixture(t *testing.T, committed bool, hardDeletedCreator ...bool) (*entityLivenessFixture, reloadretention.Ready) {
	t.Helper()
	f := entityLiveFixture(t)
	ctx := context.Background()
	if err := reloadfence.ProvisionSchema(ctx, f.client, reloadfence.SchemaSQLite); err != nil {
		t.Fatal(err)
	}
	if err := reloadretention.ProvisionSchema(ctx, f.client, reloadretention.SQLite); err != nil {
		t.Fatal(err)
	}
	if err := reloadretention.ProvisionOutboxSchema(ctx, f.client, reloadretention.SQLite); err != nil {
		t.Fatal(err)
	}
	creatorID := f.owner.ID
	if committed && len(hardDeletedCreator) == 1 && hardDeletedCreator[0] {
		creator, err := f.client.User.Create().SetEmail("retained-creator@example.test").SetNick("retained-creator").
			SetGroupID(f.owner.GroupUsers).Save(ctx)
		if err != nil {
			t.Fatal(err)
		}
		creatorID = creator.ID
	}
	rawID := "ac5237a1-0ab0-8bc0-a000-000000001122"
	loc, err := reloadobject.ForSession(rawID)
	if err != nil {
		t.Fatal(err)
	}
	b := reloadfence.Binding{SessionID: rawID, TargetHash: strings.Repeat("1", 64), PolicyHash: strings.Repeat("2", 64),
		OwnerID: int64(creatorID), FileID: int64(f.source.ID), EntityID: int64(f.object.ID), PolicyID: int64(f.policy.ID),
		ExpiresUnix: time.Now().Add(-time.Minute).Unix(), TotalBytes: 29, ChunkBytes: 8}
	bind, err := b.IdentityHash()
	if err != nil {
		t.Fatal(err)
	}
	r := reloadretention.Registration{SessionKey: loc.SessionKey, BindingKey: bind, LocatorKey: loc.KeySHA256, OwnerID: b.OwnerID,
		FileID: b.FileID, EntityID: b.EntityID, PolicyID: b.PolicyID, ExpiresUnix: b.ExpiresUnix, TotalBytes: b.TotalBytes, ChunkBytes: b.ChunkBytes}
	ready := reloadretention.Ready{Registration: r, EpochKey: strings.Repeat("a", 64)}
	_, tx, txCtx, err := WithTx(ctx, f.files)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = Rollback(tx) }()
	exec, err := tx.UploadFenceExecutor()
	if err != nil {
		t.Fatal(err)
	}
	client := tx.tx.Client()
	object := client.Entity.Update().Where(entity.ID(f.object.ID)).SetSource(filepath.Join(t.TempDir(), loc.RelativeKey))
	state, next := "ready", 0
	if committed {
		object.ClearUploadSessionID()
		state, next = "committed", 4
	} else {
		object.SetUploadSessionID(uuid.Must(uuid.FromString(rawID)))
		if err := client.File.UpdateOneID(f.source.ID).SetSize(0).SetPrimaryEntity(0).SetStoragePoliciesID(f.policy.ID).Exec(txCtx); err != nil {
			t.Fatal(err)
		}
		if err := client.Metadata.Create().SetName("sys:upload_session_id").SetValue(rawID).SetFileID(f.source.ID).SetIsPublic(true).Exec(txCtx); err != nil {
			t.Fatal(err)
		}
	}
	if err := object.Exec(txCtx); err != nil {
		t.Fatal(err)
	}
	if creatorID != f.owner.ID {
		// Model a committed copy surviving the hard delete of its distinct
		// original creator. The real Entity→User FK does the SET NULL.
		if err := client.Entity.UpdateOneID(f.object.ID).SetUserID(creatorID).Exec(txCtx); err != nil {
			t.Fatal(err)
		}
		if err := client.User.DeleteOneID(creatorID).Exec(schema.SkipSoftDelete(txCtx)); err != nil {
			t.Fatal(err)
		}
		object, err := client.Entity.Get(txCtx, f.object.ID)
		if err != nil || object.CreatedBy != 0 {
			t.Fatalf("hard delete did not set the entity creator to NULL: %v", err)
		}
	}
	if _, err := exec.ExecContext(txCtx, `INSERT INTO upload_reload_fence_v1
		(session_key,binding_key,epoch_key,operation_key,fence_state,next_index) VALUES (?,?,?,?,?,?)`,
		r.SessionKey, r.BindingKey, ready.EpochKey, "", state, next); err != nil {
		t.Fatal(err)
	}
	if err := reloadretention.InsertRegistrationOn(txCtx, exec, r); err != nil {
		t.Fatal(err)
	}
	if err := Commit(tx); err != nil {
		t.Fatal(err)
	}
	return f, ready
}

func retainedMutationTx(t *testing.T, f *entityLivenessFixture) (FileClient, *Tx, context.Context) {
	t.Helper()
	fc, tx, ctx, err := WithTx(context.Background(), f.files)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = Rollback(tx) })
	if err := LockStorageUsers(ctx, tx, f.owner.ID); err != nil {
		t.Fatal(err)
	}
	return fc, tx, ctx
}

func TestReloadRetentionLogicalPendingAndExactExpiryCapability(t *testing.T) {
	f, ready := retainedMutationFixture(t, false)
	file := f.snapshot(t)
	fc, tx, ctx := retainedMutationTx(t, f)
	if _, _, err := fc.Delete(ctx, []*ent.File{file}, nil); !errors.Is(err, ErrReloadRetainedEntity) {
		t.Fatalf("generic delete accepted pending retention: %v", err)
	}
	if _, err := fc.RemoveStaleEntities(ctx, file); !errors.Is(err, ErrReloadRetainedEntity) {
		t.Fatalf("normal version preparation detached a retained upload: %v", err)
	}
	spoof := *file
	spoof.Edges.Entities = []*ent.Entity{}
	if _, _, err := fc.Delete(ctx, []*ent.File{&spoof}, nil); !errors.Is(err, ErrReloadRetainedEntity) {
		t.Fatalf("empty stale input hid the real retained entity: %v", err)
	}
	if _, err := WithExactRetainedDetach(context.Background(), tx, ready.Registration); !errors.Is(err, ErrReloadRetainedEntity) {
		t.Fatalf("context detached from the live transaction received a capability: %v", err)
	}
	capCtx, err := WithExactRetainedDetach(ctx, tx, ready.Registration)
	if err != nil {
		t.Fatal(err)
	}
	unlink := &types.EntityRecycleOption{UnlinkOnly: true}
	if _, _, err := fc.Delete(capCtx, []*ent.File{file}, unlink); !errors.Is(err, ErrReloadRetainedEntity) {
		t.Fatalf("capability allowed detaching without the exact pending outbox: %v", err)
	}
	exec, err := tx.UploadFenceExecutor()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := reloadretention.RetireReadyOn(ctx, exec, ready, ready.ExpiresUnix, time.Now().Unix(), reloadretention.PhysicalDisposition{}); err != nil {
		t.Fatal(err)
	}
	wrong := ready.Registration
	wrong.BindingKey = strings.Repeat("b", 64)
	wrongCtx, err := WithExactRetainedDetach(ctx, tx, wrong)
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := fc.Delete(wrongCtx, []*ent.File{file}, unlink); !errors.Is(err, ErrReloadRetainedEntity) {
		t.Fatalf("different binding got access to known retained file: %v", err)
	}
	if _, _, err := f.files.Delete(capCtx, []*ent.File{file}, unlink); !errors.Is(err, ErrReloadRetainedEntity) {
		t.Fatalf("pooled client accepted a transaction-only capability: %v", err)
	}
	if _, _, err := fc.Delete(capCtx, []*ent.File{file}, nil); !errors.Is(err, ErrReloadRetainedEntity) {
		t.Fatalf("capability bypassed mandatory unlink-only handoff: %v", err)
	}
	if _, err := fc.RemoveStaleEntities(capCtx, file); !errors.Is(err, ErrReloadRetainedEntity) {
		t.Fatalf("exact expiry capability allowed ordinary pruning: %v", err)
	}
	stale, diff, err := fc.Delete(capCtx, []*ent.File{file}, unlink)
	if err != nil || len(stale) != 1 || stale[0].ID != f.object.ID || !stale[0].RecycleOptions.UnlinkOnly || diff[f.owner.ID] != -29 {
		t.Fatalf("exact guarded detachment failed: diff=%v err=%v", diff, err)
	}
	if _, _, err := fc.Delete(capCtx, []*ent.File{file}, unlink); !errors.Is(err, ErrReloadRetainedEntity) {
		t.Fatalf("same capability was accepted twice: %v", err)
	}
	if err := Commit(tx); err != nil {
		t.Fatal(err)
	}
	if _, err := f.client.File.Get(context.Background(), file.ID); !ent.IsNotFound(err) {
		t.Fatalf("successful exact logical detachment left the file: %v", err)
	}
}

func TestReloadRetentionLogicalCommittedAndStockDeletion(t *testing.T) {
	for mode := 0; mode < 3; mode++ {
		name := "stock-no-schema"
		if mode == 1 {
			name = "committed-retained"
		} else if mode == 2 {
			name = "committed-retained-copy-after-creator-hard-delete"
		}
		t.Run(name, func(t *testing.T) {
			var f *entityLivenessFixture
			if mode >= 1 {
				f, _ = retainedMutationFixture(t, true, mode == 2)
			} else {
				f = entityLiveFixture(t)
			}
			file := f.snapshot(t)
			fc, tx, ctx := retainedMutationTx(t, f)
			stale, diff, err := fc.Delete(ctx, []*ent.File{file}, nil)
			if err != nil || len(stale) != 1 || stale[0].ID != f.object.ID || diff[f.owner.ID] != -29 {
				t.Fatalf("regular logical deletion was incorrectly blocked: %v %v", diff, err)
			}
			if err := Commit(tx); err != nil {
				t.Fatal(err)
			}
			if _, err := f.client.File.Get(context.Background(), file.ID); !ent.IsNotFound(err) {
				t.Fatalf("regular logical deletion left the file: %v", err)
			}
		})
	}
}
