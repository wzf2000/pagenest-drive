//go:build linux && go1.24

package inventory

import (
	"context"
	"path/filepath"
	"time"

	"entgo.io/ent/dialect"
	entsql "entgo.io/ent/dialect/sql"
	"github.com/cloudreve/Cloudreve/v4/ent"
	ententity "github.com/cloudreve/Cloudreve/v4/ent/entity"
	entfile "github.com/cloudreve/Cloudreve/v4/ent/file"
	"github.com/cloudreve/Cloudreve/v4/ent/predicate"
	"github.com/cloudreve/Cloudreve/v4/ent/schema"
	entpolicy "github.com/cloudreve/Cloudreve/v4/ent/storagepolicy"
	entuser "github.com/cloudreve/Cloudreve/v4/ent/user"
	"github.com/cloudreve/Cloudreve/v4/internal/reloadobject"
	"github.com/cloudreve/Cloudreve/v4/internal/reloadretention"
	"github.com/cloudreve/Cloudreve/v4/inventory/types"
	"github.com/gofrs/uuid"
)

type canceledRetainedOrphan struct {
	locator                             reloadobject.Locator
	source                              string
	ownerID, fileID, entityID, policyID int
}

func canceledRetainedOrphanFor(root string, pending reloadretention.PendingCleanup, now int64) (canceledRetainedOrphan, error) {
	r := pending.Registration
	if r.Validate() != nil || !filepath.IsAbs(root) || filepath.Clean(root) != root || root == string(filepath.Separator) ||
		pending.RetiredUnix <= 0 || pending.RetiredUnix > now {
		return canceledRetainedOrphan{}, ErrReloadRetainedEntity
	}
	// Deliberate manual cancellation may retire the upload before its expiry.
	// The canceled v1/outbox point read, not any wall-clock expiry, attests it.
	loc, err := reloadobject.ForSessionKey(r.SessionKey)
	source := filepath.Join(root, filepath.FromSlash(loc.RelativeKey))
	if err != nil || loc.KeySHA256 != r.LocatorKey || reloadobject.ClassifyResolvedLocalPath(root, source) != reloadobject.PathReserved {
		return canceledRetainedOrphan{}, ErrReloadRetainedEntity
	}
	desired := canceledRetainedOrphan{locator: loc, source: source, ownerID: int(r.OwnerID), fileID: int(r.FileID),
		entityID: int(r.EntityID), policyID: int(r.PolicyID)}
	if desired.ownerID < 1 || int64(desired.ownerID) != r.OwnerID || desired.fileID < 1 || int64(desired.fileID) != r.FileID ||
		desired.entityID < 1 || int64(desired.entityID) != r.EntityID || desired.policyID < 1 || int64(desired.policyID) != r.PolicyID {
		return canceledRetainedOrphan{}, ErrReloadRetainedEntity
	}
	return desired, nil
}

func (o canceledRetainedOrphan) matches(entity *ent.Entity, total int64) bool {
	if entity == nil || entity.ID != o.entityID || entity.CreatedBy != o.ownerID || entity.StoragePolicyEntities != o.policyID ||
		entity.DeletedAt != nil || entity.Source != o.source || entity.Size != total || entity.Type != int(types.EntityTypeVersion) ||
		entity.ReferenceCount != 0 || entity.UploadSessionID == nil || entity.RecycleOptions == nil ||
		!entity.RecycleOptions.UnlinkOnly || entity.RecycleOptions.EXTImportSourceMtime != nil {
		return false
	}
	loc, err := reloadobject.ForSession(entity.UploadSessionID.String())
	return err == nil && loc == o.locator
}

// The M2M predicate checks the relation table itself, even for a dangling
// edge. A second predicate covers the independent scalar primary ID, which
// is not represented by that table. It includes trash and any reuse of the
// original detached file ID; missing logical ownership is never inferred.
func noCanceledRetainedFileReference(o canceledRetainedOrphan) predicate.Entity {
	return func(selector *entsql.Selector) {
		files := entsql.Table(entfile.Table).As("ext_canceled_retained_refs")
		if selector.Dialect() == dialect.SQLite {
			files.Schema("main")
		}
		selector.Where(entsql.NotExists(entsql.Select(files.C(entfile.FieldID)).From(files).Where(entsql.Or(
			entsql.EQ(files.C(entfile.FieldID), o.fileID), entsql.EQ(files.C(entfile.FieldPrimaryEntity), o.entityID)))))
	}
}

func canceledRetainedEntityPredicates(o canceledRetainedOrphan, total int64) []predicate.Entity {
	return []predicate.Entity{ententity.IDEQ(o.entityID), ententity.CreatedByEQ(o.ownerID), ententity.StoragePolicyEntitiesEQ(o.policyID),
		ententity.SourceEQ(o.source), ententity.SizeEQ(total), ententity.TypeEQ(int(types.EntityTypeVersion)), ententity.ReferenceCountEQ(0),
		ententity.DeletedAtIsNil(), ententity.UploadSessionIDNotNil(), ententity.RecycleOptionsNotNil(),
		ententity.Not(ententity.HasFile()), noCanceledRetainedFileReference(o)}
}

func canceledRetainedCurrent(s *entsql.Selector) {
	if s.Dialect() != dialect.SQLite {
		s.ForUpdate()
	}
}

func readCanceledRetainedOrphan(ctx context.Context, db *ent.Client, o canceledRetainedOrphan,
	expected reloadretention.PendingCleanup, locked bool) (uuid.UUID, error) {
	if _, err := reloadretention.ReadPendingCleanupExact(ctx, db, expected); err != nil {
		return uuid.Nil, err
	}
	// Two independently indexed durable ownership names must still resolve
	// to the same reservation as the immutable canceled outbox record.
	r := expected.Registration
	entity, err := reloadretention.LookupRegistrationByEntity(ctx, db, r.EntityID)
	if err != nil || entity != r {
		return uuid.Nil, ErrReloadRetainedEntity
	}
	byLocator, err := reloadretention.LookupRegistrationByLocator(ctx, db, r.LocatorKey)
	if err != nil || byLocator != r {
		return uuid.Nil, ErrReloadRetainedEntity
	}
	all := schema.SkipSoftDelete(ctx)
	q := db.Entity.Query().Where(canceledRetainedEntityPredicates(o, r.TotalBytes)...)
	if locked {
		q = q.Where(canceledRetainedCurrent).Unique(false)
	}
	row, err := q.Only(all)
	if err != nil || !o.matches(row, r.TotalBytes) {
		return uuid.Nil, ErrReloadRetainedEntity
	}
	owner, err := db.User.Query().Where(entuser.IDEQ(o.ownerID), entuser.DeletedAtIsNil()).Exist(all)
	if err != nil || !owner {
		return uuid.Nil, ErrReloadRetainedEntity
	}
	policy, err := db.StoragePolicy.Query().Where(entpolicy.IDEQ(o.policyID), entpolicy.DeletedAtIsNil()).Only(all)
	// node_id is nullable in stock Ent; a missing node and explicit zero
	// are the same local-only policy model, not an assigned remote node.
	if err != nil || policy.Type != types.PolicyTypeLocal || policy.NodeID != 0 || policy.Settings == nil || policy.Settings.Relay {
		return uuid.Nil, ErrReloadRetainedEntity
	}
	return *row.UploadSessionID, nil
}

// ReadCanceledRetainedOrphan corroborates a committed outbox using the root
// client outside any inventory transaction. Call only under an actual
// application writer lease, using its live exact-locator proof callback.
// The result is permission to attempt the separately anchored disk check,
// not an inode identity or a substitute for the writer lease.
func ReadCanceledRetainedOrphan(ctx context.Context, db *ent.Client, storageRoot string,
	expected reloadretention.PendingCleanup, lease reloadobject.WriterProof) (reloadobject.Locator, error) {
	if ctx == nil || db == nil || lease == nil || ctx.Value(TxCtx{}) != nil || ctx.Err() != nil {
		return reloadobject.Locator{}, ErrReloadRetainedEntity
	}
	o, err := canceledRetainedOrphanFor(storageRoot, expected, time.Now().Unix())
	if err != nil || lease(ctx, o.locator) != nil {
		return reloadobject.Locator{}, ErrReloadRetainedEntity
	}
	if _, err := readCanceledRetainedOrphan(ctx, db, o, expected, false); err != nil {
		return reloadobject.Locator{}, err
	}
	if ctx.Err() != nil || lease(ctx, o.locator) != nil {
		return reloadobject.Locator{}, ErrReloadRetainedEntity
	}
	return o.locator, nil
}

// FinalizeCanceledRetainedOrphanOn changes only the exact outbox and entity,
// on the caller's live root inventory transaction and under the already held
// writer lease. The caller must roll back on any error. No filesystem I/O,
// secondary DB connection, quota mutation, or commit is performed here.
// The lease callback only corroborates the held application lease; it must
// not call back into a root SQL connection or into StorageRoot from this Tx.
func FinalizeCanceledRetainedOrphanOn(ctx context.Context, tx *Tx, storageRoot string,
	expected reloadretention.PendingCleanup, proof reloadretention.CleanupProof, lease reloadobject.WriterProof) error {
	if ctx == nil || ctx.Err() != nil || tx == nil || tx.tx == nil || tx.inherited || tx.finished ||
		ctx.Value(TxCtx{}) != tx || lease == nil {
		return ErrReloadRetainedEntity
	}
	now := time.Now().Unix()
	o, err := canceledRetainedOrphanFor(storageRoot, expected, now)
	if err != nil || !tx.UploadOwnerLocked(o.ownerID) || lease(ctx, o.locator) != nil {
		return ErrReloadRetainedEntity
	}
	if !proof.ConfirmedAbsent || proof.LocatorKey != expected.LocatorKey || proof.IdentityKey != expected.Physical.IdentityKey ||
		proof.ObservedUnix < expected.RetiredUnix || proof.ObservedUnix > now {
		return reloadretention.ErrCleanupProof
	}
	db := tx.tx.Client()
	session, err := readCanceledRetainedOrphan(ctx, db, o, expected, true)
	if err != nil {
		return err
	}
	if ctx.Err() != nil || lease(ctx, o.locator) != nil {
		return ErrReloadRetainedEntity
	}
	bound, err := tx.UploadFenceExecutor()
	if err != nil {
		return err
	}
	if err := reloadretention.AcknowledgeCleanupOn(ctx, bound, expected, proof); err != nil {
		return err
	}
	ps := append(canceledRetainedEntityPredicates(o, expected.TotalBytes), ententity.UploadSessionIDEQ(session))
	n, err := db.Entity.Delete().Where(ps...).Exec(schema.SkipSoftDelete(ctx))
	if err != nil || n != 1 {
		return ErrReloadRetainedEntity
	}
	if ctx.Err() != nil || lease(ctx, o.locator) != nil {
		return ErrReloadRetainedEntity
	}
	return nil
}
