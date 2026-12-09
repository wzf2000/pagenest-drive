package inventory

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"path/filepath"

	"github.com/wzf2000/pagenest-drive/ent"
	ententity "github.com/wzf2000/pagenest-drive/ent/entity"
	entfile "github.com/wzf2000/pagenest-drive/ent/file"
	"github.com/wzf2000/pagenest-drive/ent/predicate"
	"github.com/wzf2000/pagenest-drive/ent/schema"
	entpolicy "github.com/wzf2000/pagenest-drive/ent/storagepolicy"
	entuser "github.com/wzf2000/pagenest-drive/ent/user"
	"github.com/wzf2000/pagenest-drive/internal/reloadobject"
	"github.com/wzf2000/pagenest-drive/internal/reloadretention"
	"github.com/wzf2000/pagenest-drive/inventory/types"
)

var ErrReloadCommittedOrphan = errors.New("entity is not an exact committed reload orphan")

const reloadCommittedOrphanQueue = "upload_reload_committed_orphan_v1"

// ReloadCommittedOrphanPage advances the indexed reservation scan even if
// all of its rows were filtered. Registrations are not writer authority.
type ReloadCommittedOrphanPage struct {
	Registrations       []reloadretention.Registration
	LastScannedEntityID int64
	End                 bool
}

func reloadCommittedRoot(root string) bool {
	// ClassifyResolvedLocalPath applies the same lexical rules as the disk
	// adapter without opening a path or mistaking normalization for authority.
	return reloadobject.ClassifyResolvedLocalPath(root, filepath.Join(root, reloadobject.Namespace, "probe")) == reloadobject.PathReserved
}

func reloadCommittedEntityID(id int64) (int, bool) {
	n := int(id)
	return n, n > 0 && int64(n) == id
}

// Load at most one indexed page of immutable entity IDs BEFORE eligibility
// filtering. A page with no orphans cannot cause an unbounded scan looking
// for a match. A queued/done object is not handed back to a producer.
const reloadCommittedPageSQL = "SELECT p.entity_id,o.entity_id FROM (SELECT entity_id FROM " + reloadRetentionOwnerTable +
	" WHERE entity_id>? ORDER BY entity_id LIMIT ?) AS p LEFT JOIN " + reloadCommittedOrphanQueue +
	" AS o ON o.entity_id=p.entity_id ORDER BY p.entity_id"

// FindReloadCommittedOrphanCandidates is for the independent, enabled local
// retention worker only. Each registration page uses the unique entity ID
// index; exact file-reference/registration checks are bounded to that page.
// No cursor holds a lease and a stale candidate never authorizes I/O.
func FindReloadCommittedOrphanCandidates(ctx context.Context, db *ent.Client, storageRoot string, afterEntityID int64, limit int) (ReloadCommittedOrphanPage, error) {
	if ctx == nil || db == nil || ctx.Value(TxCtx{}) != nil || !reloadCommittedRoot(storageRoot) ||
		afterEntityID < 0 || limit < 1 || limit > reloadretention.MaxReservationBatch {
		return ReloadCommittedOrphanPage{}, ErrReloadCommittedOrphan
	}
	rows, err := db.QueryContext(ctx, reloadCommittedPageSQL, afterEntityID, limit)
	if err != nil {
		return ReloadCommittedOrphanPage{}, fmt.Errorf("scan committed reload orphan reservations: %w", err)
	}
	defer rows.Close()
	result := ReloadCommittedOrphanPage{LastScannedEntityID: afterEntityID, Registrations: make([]reloadretention.Registration, 0, limit)}
	need := make([]int64, 0, limit)
	n := 0
	for rows.Next() {
		var candidate int64
		var alreadyQueued sql.NullInt64
		if err := rows.Scan(&candidate, &alreadyQueued); err != nil {
			return ReloadCommittedOrphanPage{}, err
		}
		n++
		if _, ok := reloadCommittedEntityID(candidate); !ok || n > limit || candidate <= result.LastScannedEntityID ||
			alreadyQueued.Valid && alreadyQueued.Int64 != candidate {
			return ReloadCommittedOrphanPage{}, ErrReloadCommittedOrphan
		}
		result.LastScannedEntityID = candidate
		if !alreadyQueued.Valid {
			need = append(need, candidate)
		}
	}
	if err := rows.Err(); err != nil {
		return ReloadCommittedOrphanPage{}, err
	}
	if err := rows.Close(); err != nil {
		return ReloadCommittedOrphanPage{}, err
	}
	result.End = n < limit
	registrations, err := reloadretention.FindReservedEntities(ctx, db, need)
	if err != nil {
		return ReloadCommittedOrphanPage{}, err
	}
	if len(registrations) != len(need) {
		return ReloadCommittedOrphanPage{}, ErrReloadCommittedOrphan
	}
	for _, id := range need {
		r := registrations[id]
		if _, err := readReloadCommittedOrphan(ctx, db, storageRoot, r, false); err != nil {
			if errors.Is(err, ErrReloadCommittedOrphan) || errors.Is(err, reloadretention.ErrCleanupStale) {
				continue // A live link, unfinished upload or inadmissible entity.
			}
			return ReloadCommittedOrphanPage{}, err
		}
		result.Registrations = append(result.Registrations, r)
	}
	return result, nil
}

// ReadReloadCommittedOrphanEntity checks current business authority using an
// independent committed client. The caller still needs the exact pending
// outbox point read and its writer-exclusion lease before doing any I/O.
func ReadReloadCommittedOrphanEntity(ctx context.Context, db *ent.Client, storageRoot string, r reloadretention.Registration) (*ent.Entity, error) {
	if ctx == nil || ctx.Value(TxCtx{}) != nil {
		return nil, ErrReloadCommittedOrphan
	}
	return readReloadCommittedOrphan(ctx, db, storageRoot, r, false)
}

func reloadCommittedConditions(storageRoot string, r reloadretention.Registration) ([]predicate.Entity, error) {
	id, idOK := reloadCommittedEntityID(r.EntityID)
	owner, ownerOK := reloadCommittedEntityID(r.OwnerID)
	policy, policyOK := reloadCommittedEntityID(r.PolicyID)
	if r.Validate() != nil || !idOK || !ownerOK || !policyOK || !reloadCommittedRoot(storageRoot) {
		return nil, ErrReloadCommittedOrphan
	}
	loc, err := reloadobject.ForSessionKey(r.SessionKey)
	if err != nil || loc.KeySHA256 != r.LocatorKey {
		return nil, ErrReloadCommittedOrphan
	}
	source := filepath.Join(storageRoot, filepath.FromSlash(loc.RelativeKey))
	return []predicate.Entity{ententity.IDEQ(id), ententity.SourceEQ(source), ententity.StoragePolicyEntitiesEQ(policy),
		ententity.TypeEQ(int(types.EntityTypeVersion)), ententity.SizeEQ(r.TotalBytes), ententity.ReferenceCountEQ(0),
		ententity.UploadSessionIDIsNil(), ententity.DeletedAtIsNil(),
		ententity.Or(ententity.CreatedByEQ(owner), ententity.CreatedByIsNil()), ententity.Not(ententity.HasFile()), entityHasNoPrimaryFile}, nil
}

func readReloadCommittedOrphan(ctx context.Context, db *ent.Client, storageRoot string, r reloadretention.Registration, locked bool) (*ent.Entity, error) {
	criteria, err := reloadCommittedConditions(storageRoot, r)
	if err != nil || db == nil {
		return nil, ErrReloadCommittedOrphan
	}
	all := schema.SkipSoftDelete(ctx)
	objects := db.Entity.Query().Where(criteria...).Unique(false)
	if locked {
		objects.Where(retainedMutationCurrent)
	}
	obj, err := objects.Only(all)
	if ent.IsNotFound(err) {
		return nil, ErrReloadCommittedOrphan
	}
	if err != nil {
		return nil, err
	}
	// Confirm collation-independent source bytes and preserve any unlink-only
	// or preserved-import mark. Neither field can authorize a physical unlink.
	loc, _ := reloadobject.ForSessionKey(r.SessionKey)
	if obj.Source != filepath.Join(storageRoot, filepath.FromSlash(loc.RelativeKey)) ||
		obj.RecycleOptions != nil && (obj.RecycleOptions.UnlinkOnly || obj.RecycleOptions.EXTImportSourceMtime != nil) {
		return nil, ErrReloadCommittedOrphan
	}
	if obj.CreatedBy == 0 {
		// Existing nullable creator FK is SET NULL only on hard delete. A
		// soft-deleted original user or a different creator is not equivalent.
		owners := db.User.Query().Where(entuser.IDEQ(int(r.OwnerID))).Unique(false).Select(entuser.FieldID).Limit(1)
		if locked {
			owners.Where(retainedMutationCurrent)
		}
		original, err := owners.All(all)
		if err != nil {
			return nil, err
		}
		if len(original) != 0 {
			return nil, ErrReloadCommittedOrphan
		}
	} else if int64(obj.CreatedBy) != r.OwnerID {
		return nil, ErrReloadCommittedOrphan
	}
	policies := db.StoragePolicy.Query().Where(entpolicy.IDEQ(int(r.PolicyID)), entpolicy.DeletedAtIsNil()).Unique(false)
	if locked {
		policies.Where(retainedMutationCurrent)
	}
	policy, err := policies.Only(all)
	if ent.IsNotFound(err) {
		return nil, ErrReloadCommittedOrphan
	}
	if err != nil {
		return nil, err
	}
	if policy.Type != string(types.PolicyTypeLocal) {
		return nil, ErrReloadCommittedOrphan
	}
	if locked {
		// Subqueries in a parent locking read do not themselves establish
		// current reads on MariaDB. Explicitly recheck both reference shapes.
		edges, err := obj.QueryFile().Where(retainedMutationCurrent).Unique(false).Limit(1).All(all)
		if err != nil {
			return nil, err
		}
		if len(edges) != 0 {
			return nil, ErrReloadCommittedOrphan
		}
		primary, err := db.File.Query().Where(entfile.PrimaryEntityEQ(obj.ID), retainedMutationCurrent).Unique(false).Limit(1).All(all)
		if err != nil {
			return nil, err
		}
		if len(primary) != 0 {
			return nil, ErrReloadCommittedOrphan
		}
	}
	if err := reloadretention.ReadCommittedRegistration(ctx, db, r); err != nil {
		return nil, err
	}
	return obj, nil
}

func lockReloadCommittedOrphan(ctx context.Context, tx *Tx, storageRoot string, r reloadretention.Registration) (*ent.Client, *ent.Entity, error) {
	if ctx == nil || tx == nil || tx.tx == nil || tx.inherited || tx.finished || ctx.Value(TxCtx{}) != tx {
		return nil, nil, ErrReloadCommittedOrphan
	}
	if _, err := reloadCommittedConditions(storageRoot, r); err != nil {
		return nil, nil, err
	}
	db := tx.tx.Client()
	// Acquire a genuine SQLite writer before any read; do not change the
	// reference count or updated_at. MariaDB may report zero changed rows,
	// so the subsequent point read, not that count, establishes authority.
	if _, err := db.ExecContext(ctx, "UPDATE "+ententity.Table+" SET reference_count=reference_count WHERE id=? AND reference_count=0 AND deleted_at IS NULL AND upload_session_id IS NULL", r.EntityID); err != nil {
		return nil, nil, err
	}
	obj, err := readReloadCommittedOrphan(ctx, db, storageRoot, r, true)
	return db, obj, err
}

type reloadCommittedWitness struct {
	tx          *Tx
	storageRoot string
}

var _ reloadretention.CommittedOrphanTx = reloadCommittedWitness{}

func (w reloadCommittedWitness) ProveCommittedOrphanOn(ctx context.Context, r reloadretention.Registration, d reloadretention.PhysicalDisposition) (reloadretention.Database, error) {
	// The manager supplies anchored filesystem evidence under its writer
	// exclusion. Inventory attests full geometry and business state only.
	if !d.Present || d.ExpectedBytes != r.TotalBytes {
		return nil, ErrReloadCommittedOrphan
	}
	db, _, err := lockReloadCommittedOrphan(ctx, w.tx, w.storageRoot, r)
	if err != nil {
		return nil, err
	}
	return db, nil
}

// EnqueueReloadCommittedOrphanOn leaves the entity row intact and enlists
// only in the caller's live Tx. Writers/physical observers must be excluded
// by the manager lease. A returned value needs commit and independent read.
func EnqueueReloadCommittedOrphanOn(ctx context.Context, tx *Tx, storageRoot string, r reloadretention.Registration, orphanedUnix int64, physical reloadretention.PhysicalDisposition) (reloadretention.CommittedOrphan, error) {
	return reloadretention.EnqueueCommittedOrphanOn(ctx, reloadCommittedWitness{tx, storageRoot}, r, orphanedUnix, physical)
}

// FinalizeReloadCommittedOrphanOn rechecks no references and commits neither
// SQL mutation itself. Only invoke it after anchored, exact absence proof
// under the same manager exclusion used for the independent point checks.
// Caller must roll back BOTH operations on any error. Logical deletion
// already accounted for quota; this routine never charges or refunds bytes.
func FinalizeReloadCommittedOrphanOn(ctx context.Context, tx *Tx, storageRoot string, pending reloadretention.CommittedOrphan, proof reloadretention.CleanupProof) error {
	if err := pending.Validate(); err != nil {
		return err
	}
	db, obj, err := lockReloadCommittedOrphan(ctx, tx, storageRoot, pending.Registration)
	if err != nil {
		return err
	}
	if err := reloadretention.AcknowledgeCommittedOrphanOn(ctx, db, pending, proof); err != nil {
		return err
	}
	criteria, err := reloadCommittedConditions(storageRoot, pending.Registration)
	if err != nil {
		return err
	}
	if obj.CreatedBy == 0 {
		criteria = append(criteria, ententity.CreatedByIsNil())
	} else {
		criteria = append(criteria, ententity.CreatedByEQ(obj.CreatedBy))
	}
	n, err := db.Entity.Delete().Where(criteria...).Exec(schema.SkipSoftDelete(ctx))
	if err != nil {
		return err
	}
	if n != 1 {
		return ErrReloadCommittedOrphan
	}
	return nil
}
