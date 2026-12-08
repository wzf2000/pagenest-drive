//go:build linux && go1.24

package inventory

import (
	"context"
	"errors"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/cloudreve/Cloudreve/v4/ent"
	"github.com/cloudreve/Cloudreve/v4/ent/schema"
	reloadfence "github.com/cloudreve/Cloudreve/v4/internal/reloadfence"
	"github.com/cloudreve/Cloudreve/v4/internal/reloadobject"
	"github.com/cloudreve/Cloudreve/v4/internal/reloadretention"
	"github.com/cloudreve/Cloudreve/v4/inventory/types"
	"github.com/gofrs/uuid"
)

type canceledFixture struct {
	*entityLivenessFixture
	root    string
	loc     reloadobject.Locator
	pending reloadretention.PendingCleanup
	proof   reloadretention.CleanupProof
}

func canceledRetentionFixture(t *testing.T) canceledFixture {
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
	root := t.TempDir()
	const raw = "ac5237a1-0ab0-8bc0-a000-000000001133"
	loc, err := reloadobject.ForSession(raw)
	if err != nil {
		t.Fatal(err)
	}
	// A pre-expiry manual cancellation, before any physical chunk exists.
	now := time.Now().Unix()
	reg := reloadretention.Registration{SessionKey: loc.SessionKey, BindingKey: strings.Repeat("1", 64), LocatorKey: loc.KeySHA256,
		OwnerID: int64(f.owner.ID), FileID: int64(f.source.ID), EntityID: int64(f.object.ID), PolicyID: int64(f.policy.ID),
		ExpiresUnix: now + 3600, TotalBytes: 29, ChunkBytes: 8}
	pending := reloadretention.PendingCleanup{Ready: reloadretention.Ready{Registration: reg, EpochKey: strings.Repeat("2", 64)}, RetiredUnix: now}
	_, tx, txCtx, err := WithTx(ctx, f.files)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = Rollback(tx) }()
	if err := LockStorageUsers(txCtx, tx, f.owner.ID); err != nil {
		t.Fatal(err)
	}
	db := tx.tx.Client()
	if err := db.StoragePolicy.UpdateOneID(f.policy.ID).SetSettings(&types.PolicySetting{}).Exec(txCtx); err != nil {
		t.Fatal(err)
	}
	if err := db.File.UpdateOneID(f.source.ID).ClearEntities().Exec(txCtx); err != nil {
		t.Fatal(err)
	}
	if err := db.File.DeleteOneID(f.source.ID).Exec(schema.SkipSoftDelete(txCtx)); err != nil {
		t.Fatal(err)
	}
	if err := db.Entity.UpdateOneID(f.object.ID).SetSource(filepath.Join(root, filepath.FromSlash(loc.RelativeKey))).SetReferenceCount(0).
		SetUploadSessionID(uuid.Must(uuid.FromString(raw))).SetRecycleOptions(&types.EntityRecycleOption{UnlinkOnly: true}).Exec(txCtx); err != nil {
		t.Fatal(err)
	}
	bound, err := tx.UploadFenceExecutor()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := bound.ExecContext(txCtx, `INSERT INTO upload_reload_fence_v1 (session_key,binding_key,epoch_key,operation_key,fence_state,next_index)
		VALUES (?,?,?,?,?,?)`, reg.SessionKey, reg.BindingKey, pending.EpochKey, "", "canceled", 0); err != nil {
		t.Fatal(err)
	}
	if err := reloadretention.InsertRegistrationOn(txCtx, bound, reg); err != nil {
		t.Fatal(err)
	}
	// Model the already committed manual detach/outbox outcome; the public
	// cancellation flow and disk operations are covered in their own packages.
	if _, err := bound.ExecContext(txCtx, `INSERT INTO upload_reload_cleanup_v1
		(session_key,binding_key,locator_key,owner_id,file_id,entity_id,policy_id,expires_unix,total_bytes,chunk_bytes,
		 epoch_key,next_index,retired_unix,physical_present,physical_identity_key,expected_bytes)
		VALUES (?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)`, reg.SessionKey, reg.BindingKey, reg.LocatorKey, reg.OwnerID, reg.FileID, reg.EntityID,
		reg.PolicyID, reg.ExpiresUnix, reg.TotalBytes, reg.ChunkBytes, pending.EpochKey, 0, pending.RetiredUnix, 0, "", 0); err != nil {
		t.Fatal(err)
	}
	if err := Commit(tx); err != nil {
		t.Fatal(err)
	}
	return canceledFixture{entityLivenessFixture: f, root: root, loc: loc, pending: pending,
		proof: reloadretention.CleanupProof{LocatorKey: reg.LocatorKey, ConfirmedAbsent: true, ObservedUnix: now}}
}

func (f canceledFixture) lease(ctx context.Context, loc reloadobject.Locator) error {
	if ctx == nil || ctx.Err() != nil || loc != f.loc {
		return ErrReloadRetainedEntity
	}
	return nil
}

func (f canceledFixture) newTx(t *testing.T, lock bool) (*Tx, context.Context) {
	t.Helper()
	_, tx, ctx, err := WithTx(context.Background(), f.files)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = Rollback(tx) })
	if lock {
		if err := LockStorageUsers(ctx, tx, f.owner.ID); err != nil {
			t.Fatal(err)
		}
	}
	return tx, ctx
}

func TestCanceledRetainedOrphanFinalizerIsExactAndTransactional(t *testing.T) {
	f := canceledRetentionFixture(t)
	ctx := context.Background()
	if loc, err := ReadCanceledRetainedOrphan(ctx, f.client, f.root, f.pending, f.lease); err != nil || loc != f.loc {
		t.Fatalf("manual pre-expiry committed orphan: %v %v", loc, err)
	}
	withoutLock, unlocked := f.newTx(t, false)
	if err := FinalizeCanceledRetainedOrphanOn(unlocked, withoutLock, f.root, f.pending, f.proof, f.lease); !errors.Is(err, ErrReloadRetainedEntity) {
		t.Fatalf("finalized without owner lock: %v", err)
	}
	if err := Rollback(withoutLock); err != nil {
		t.Fatal(err)
	}
	tx, txCtx := f.newTx(t, true)
	if _, err := ReadCanceledRetainedOrphan(txCtx, tx.tx.Client(), f.root, f.pending, f.lease); !errors.Is(err, ErrReloadRetainedEntity) {
		t.Fatalf("uncommitted snapshot accepted as independent: %v", err)
	}
	bad := f.proof
	bad.IdentityKey = f.pending.LocatorKey
	if err := FinalizeCanceledRetainedOrphanOn(txCtx, tx, f.root, f.pending, bad, f.lease); !errors.Is(err, reloadretention.ErrCleanupProof) {
		t.Fatalf("bad physical acknowledgement: %v", err)
	}
	if err := FinalizeCanceledRetainedOrphanOn(txCtx, tx, f.root, f.pending, f.proof, f.lease); err != nil {
		t.Fatal(err)
	}
	if _, err := tx.tx.Client().Entity.Get(schema.SkipSoftDelete(txCtx), f.object.ID); !ent.IsNotFound(err) {
		t.Fatalf("row not hard-deleted inside Tx: %v", err)
	}
	if _, err := reloadretention.ReadPendingCleanupExact(txCtx, tx.tx.Client(), f.pending); !errors.Is(err, reloadretention.ErrCleanupStale) {
		t.Fatalf("outbox not acknowledged inside Tx: %v", err)
	}
	if err := Rollback(tx); err != nil {
		t.Fatal(err)
	}
	if _, err := ReadCanceledRetainedOrphan(ctx, f.client, f.root, f.pending, f.lease); err != nil {
		t.Fatalf("finalizer committed or lost rollback: %v", err)
	}
	tx, txCtx = f.newTx(t, true)
	if err := FinalizeCanceledRetainedOrphanOn(txCtx, tx, f.root, f.pending, f.proof, f.lease); err != nil {
		t.Fatal(err)
	}
	if err := Commit(tx); err != nil {
		t.Fatal(err)
	}
	if _, err := f.client.Entity.Get(schema.SkipSoftDelete(ctx), f.object.ID); !ent.IsNotFound(err) {
		t.Fatalf("committed cleanup left the entity: %v", err)
	}
	if _, err := ReadCanceledRetainedOrphan(ctx, f.client, f.root, f.pending, f.lease); !errors.Is(err, reloadretention.ErrCleanupStale) {
		t.Fatalf("committed acknowledgement did not retire the pending claim: %v", err)
	}
	if row, err := reloadretention.LookupRegistrationByEntity(ctx, f.client, f.pending.EntityID); err != nil || row != f.pending.Registration {
		t.Fatalf("immutable registry was modified: %v %v", row, err)
	}
}

func TestCanceledRetainedOrphanRefusesHiddenReferencesAndLostOwnership(t *testing.T) {
	for _, kind := range []string{"trash-edge", "trash-primary", "wrong-source", "wrong-mode", "deleted-owner", "unheld-lease"} {
		t.Run(kind, func(t *testing.T) {
			f := canceledRetentionFixture(t)
			ctx := context.Background()
			lease := f.lease
			var err error
			switch kind {
			case "trash-edge":
				err = f.client.File.UpdateOneID(f.destination.ID).AddEntityIDs(f.object.ID).SetDeletedAt(time.Now()).Exec(ctx)
			case "trash-primary":
				err = f.client.File.UpdateOneID(f.destination.ID).SetPrimaryEntity(f.object.ID).SetDeletedAt(time.Now()).Exec(ctx)
			case "wrong-source":
				err = f.client.Entity.UpdateOneID(f.object.ID).SetSource(filepath.Join(f.root, "other.bin")).Exec(ctx)
			case "wrong-mode":
				err = f.client.Entity.UpdateOneID(f.object.ID).SetRecycleOptions(&types.EntityRecycleOption{}).Exec(ctx)
			case "deleted-owner":
				err = f.client.User.UpdateOneID(f.owner.ID).SetDeletedAt(time.Now()).Exec(ctx)
			case "unheld-lease":
				lease = func(context.Context, reloadobject.Locator) error { return ErrReloadRetainedEntity }
			}
			if err != nil {
				t.Fatal(err)
			}
			if _, err := ReadCanceledRetainedOrphan(ctx, f.client, f.root, f.pending, lease); !errors.Is(err, ErrReloadRetainedEntity) {
				t.Fatalf("unsafe independent proof accepted: %v", err)
			}
			if kind != "deleted-owner" {
				tx, txCtx := f.newTx(t, true)
				if err := FinalizeCanceledRetainedOrphanOn(txCtx, tx, f.root, f.pending, f.proof, lease); !errors.Is(err, ErrReloadRetainedEntity) {
					t.Fatalf("unsafe finalization accepted: %v", err)
				}
				if _, err := reloadretention.ReadPendingCleanupExact(txCtx, tx.tx.Client(), f.pending); err != nil {
					t.Fatalf("unsafe finalization acknowledged the pending row: %v", err)
				}
			}
		})
	}
}
