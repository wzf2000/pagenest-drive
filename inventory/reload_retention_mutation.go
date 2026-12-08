package inventory

import (
	"context"
	"path/filepath"
	"strings"
	"sync/atomic"

	"entgo.io/ent/dialect"
	"entgo.io/ent/dialect/sql"
	"github.com/cloudreve/Cloudreve/v4/ent"
	ententity "github.com/cloudreve/Cloudreve/v4/ent/entity"
	entfile "github.com/cloudreve/Cloudreve/v4/ent/file"
	entmetadata "github.com/cloudreve/Cloudreve/v4/ent/metadata"
	"github.com/cloudreve/Cloudreve/v4/ent/schema"
	entuser "github.com/cloudreve/Cloudreve/v4/ent/user"
	"github.com/cloudreve/Cloudreve/v4/internal/reloadobject"
	"github.com/cloudreve/Cloudreve/v4/internal/reloadretention"
	"github.com/cloudreve/Cloudreve/v4/inventory/types"
)

type retainedDetachKey struct{}
type retainedDetach struct {
	tx   *Tx
	reg  reloadretention.Registration
	used atomic.Bool
}

// WithExactRetainedDetach is for the internal expiry settlement only. Issue
// it after writing the exact canceled fence and pending cleanup disposition
// on tx. Delete rechecks that proof and consumes this capability, once, before
// mutating exactly one loaded placeholder. It cannot enable generic pruning,
// active user cancellation, or physical deletion.
func WithExactRetainedDetach(ctx context.Context, tx *Tx, reg reloadretention.Registration) (context.Context, error) {
	owner := int(reg.OwnerID)
	if ctx == nil || ctx.Err() != nil || tx == nil || tx.tx == nil || ctx.Value(TxCtx{}) != tx ||
		ctx.Value(retainedDetachKey{}) != nil || int64(owner) != reg.OwnerID || !tx.UploadOwnerLocked(owner) || reg.Validate() != nil {
		return nil, ErrReloadRetainedEntity
	}
	return context.WithValue(ctx, retainedDetachKey{}, &retainedDetach{tx: tx, reg: reg}), nil
}

func retainedMutationOwner(s *sql.Selector) {
	owners := sql.Table(reloadRetentionOwnerTable).As("ext_retained_logical_owner")
	if s.Dialect() == dialect.SQLite {
		owners.Schema("main")
	}
	s.Where(sql.Exists(sql.Select(owners.C("entity_id")).From(owners).
		Where(sql.ColumnsEQ(owners.C("entity_id"), s.C(ententity.FieldID)))))
}

func retainedMutationCurrent(s *sql.Selector) {
	if s.Dialect() != dialect.SQLite {
		s.ForUpdate()
	}
}

// This is a defensive lexical check only, not proof of a physical destination.
// The separately enabled local-driver guard owns actual alias prevention.
func maybeRetainedMutationSource(source string) bool {
	for _, part := range strings.FieldsFunc(source, func(r rune) bool { return r == '/' || r == '\\' }) {
		if part == reloadobject.Namespace {
			return true
		}
	}
	return false
}

func retainedMutationSource(source string, reg reloadretention.Registration) bool {
	if strings.ContainsAny(source, "\x00\\") {
		return false
	}
	loc, err := reloadobject.ForSessionKey(reg.SessionKey)
	root := filepath.Dir(filepath.Dir(source))
	return err == nil && loc.KeySHA256 == reg.LocatorKey &&
		reloadobject.ClassifyResolvedLocalPath(root, source) == reloadobject.PathReserved &&
		source == filepath.Join(root, filepath.FromSlash(loc.RelativeKey))
}

func retainedMutationStoredObject(reg reloadretention.Registration, e *ent.Entity) bool {
	return e != nil && int64(e.ID) == reg.EntityID && int64(e.StoragePolicyEntities) == reg.PolicyID &&
		e.Size == reg.TotalBytes && e.Type == int(types.EntityTypeVersion) && e.ReferenceCount > 0 && e.DeletedAt == nil &&
		retainedMutationSource(e.Source, reg)
}

func (f *fileClient) retainedCommittedCreator(ctx context.Context, e *ent.Entity, reg reloadretention.Registration) bool {
	if int64(e.CreatedBy) == reg.OwnerID {
		return true
	}
	// Copies can outlive the original creator. The existing FK sets the
	// creator to NULL on a hard delete. A soft-deleted or differently owned
	// creator does not qualify; the immutable companion is still authoritative.
	original := int(reg.OwnerID)
	if e.CreatedBy != 0 || original <= 0 || int64(original) != reg.OwnerID {
		return false
	}
	exists, err := f.client.User.Query().Where(entuser.IDEQ(original)).Exist(schema.SkipSoftDelete(ctx))
	return err == nil && !exists
}

func (f *fileClient) retainedMutationRegistrations(ctx context.Context, ids []int64) (map[int64]reloadretention.Registration, error) {
	result := make(map[int64]reloadretention.Registration)
	for i := 0; i < len(ids); i += reloadretention.MaxReservationBatch {
		rows, err := reloadretention.FindReservedEntities(ctx, f.client, ids[i:min(i+reloadretention.MaxReservationBatch, len(ids))])
		if err != nil {
			return nil, err
		}
		for id, reg := range rows {
			result[id] = reg
		}
	}
	return result, nil
}

// checkRetainedLogicalMutation runs before reference count, metadata or quota
// changes. Lookup both the submitted IDs and the current File→Entity edges:
// a stale or intentionally empty loaded edge cannot omit a retained slot.
func (f *fileClient) checkRetainedLogicalMutation(ctx context.Context, files []*ent.File, options *types.EntityRecycleOption, detachAllowed bool) error {
	if ctx == nil {
		return ErrReloadRetainedEntity
	}
	capability, _ := ctx.Value(retainedDetachKey{}).(*retainedDetach)
	if capability != nil && (!detachAllowed || len(files) != 1 || options == nil || !options.UnlinkOnly) {
		return ErrReloadRetainedEntity
	}
	if len(files) == 0 {
		return nil
	}
	tx, _ := ctx.Value(TxCtx{}).(*Tx)
	bound := tx != nil && tx.tx != nil && !tx.inherited && !tx.finished && f.client == tx.tx.Client()
	// Correct stock callers pass the WithTx client (or no transaction).
	// Refuse a mismatched client before any schema query to avoid opening a
	// pooled connection while SQLite's only connection is held by the Tx.
	if tx != nil && !bound || capability != nil && (!bound || tx != capability.tx || capability.used.Load()) {
		return ErrReloadRetainedEntity
	}
	gate, err := f.reloadEntityGCGuard(ctx)
	if err != nil {
		return err
	}
	if !gate.installed {
		if capability != nil {
			return ErrReloadRetainedEntity
		}
		return nil
	}
	fileIDs, entityIDs := make([]int, 0, len(files)), make([]int64, 0, len(files))
	selectedFiles := make(map[int]struct{}, len(files))
	selectedEntities := make(map[int64]struct{}, len(files))
	selected := make([][]*ent.Entity, len(files))
	rememberEntity := func(id int) {
		if _, found := selectedEntities[int64(id)]; !found {
			selectedEntities[int64(id)] = struct{}{}
			entityIDs = append(entityIDs, int64(id))
		}
	}
	for i, fi := range files {
		if fi == nil || fi.ID <= 0 {
			return ErrReloadRetainedEntity
		}
		if _, found := selectedFiles[fi.ID]; !found {
			selectedFiles[fi.ID] = struct{}{}
			fileIDs = append(fileIDs, fi.ID)
		}
		entities, err := fi.Edges.EntitiesOrErr()
		if err != nil {
			return err
		}
		for _, e := range entities {
			if e == nil || e.ID <= 0 {
				return ErrReloadRetainedEntity
			}
			rememberEntity(e.ID)
		}
		selected[i] = entities
	}
	current := make(map[int]*ent.File)
	all := schema.SkipSoftDelete(ctx)
	for i := 0; i < len(fileIDs); i += reloadretention.MaxReservationBatch {
		// The lexical branch is scoped by the selected File IDs and their
		// edges: catch an unregistered reserved slot omitted from the submitted
		// model without doing a storage-wide Source scan.
		protected := ententity.Or(retainedMutationOwner, ententity.SourceContains(reloadobject.Namespace))
		q := f.client.File.Query().Where(entfile.IDIn(fileIDs[i:min(i+reloadretention.MaxReservationBatch, len(fileIDs))]...),
			entfile.HasEntitiesWith(protected)).WithEntities(func(e *ent.EntityQuery) {
			e.Where(protected)
			if bound {
				e.Where(retainedMutationCurrent).Unique(false)
			}
		})
		if bound {
			q.Where(retainedMutationCurrent).Unique(false)
		}
		models, err := q.All(all)
		if err != nil {
			return err
		}
		for _, fi := range models {
			current[fi.ID] = fi
			for _, e := range fi.Edges.Entities {
				rememberEntity(e.ID)
			}
		}
	}
	registrations, err := f.retainedMutationRegistrations(ctx, entityIDs)
	if err != nil {
		return err
	}
	matchedDetach := false
	seenProtectedFile := make(map[int]bool)
	for i, fi := range files {
		live := current[fi.ID]
		liveByID := make(map[int]*ent.Entity)
		if live != nil {
			for _, e := range live.Edges.Entities {
				if _, owned := registrations[int64(e.ID)]; owned || maybeRetainedMutationSource(e.Source) {
					liveByID[e.ID] = e
				}
			}
			if len(liveByID) != 0 {
				if seenProtectedFile[live.ID] || live.OwnerID != fi.OwnerID || !bound || !tx.UploadOwnerLocked(fi.OwnerID) {
					return ErrReloadRetainedEntity
				}
				seenProtectedFile[live.ID] = true
			}
		}
		for _, e := range selected[i] {
			reg, owned := registrations[int64(e.ID)]
			if !owned {
				if maybeRetainedMutationSource(e.Source) || liveByID[e.ID] != nil {
					return ErrReloadRetainedEntity
				}
				continue
			}
			stored := liveByID[e.ID]
			if !retainedMutationStoredObject(reg, stored) || e.Source != stored.Source || e.Size != stored.Size ||
				e.CreatedBy != stored.CreatedBy || e.StoragePolicyEntities != stored.StoragePolicyEntities || e.Type != stored.Type || e.DeletedAt != nil {
				return ErrReloadRetainedEntity
			}
			delete(liveByID, e.ID)
			if stored.UploadSessionID == nil && e.UploadSessionID == nil {
				if !f.retainedCommittedCreator(ctx, stored, reg) {
					return ErrReloadRetainedEntity
				}
				if err := reloadretention.ReadCommittedRegistration(ctx, f.client, reg); err != nil {
					return ErrReloadRetainedEntity
				}
				continue // Ordinary logical deletion, even of a copy or an older version.
			}
			if capability == nil || matchedDetach || capability.reg != reg || len(selected[i]) != 1 ||
				e.UploadSessionID == nil || stored.UploadSessionID == nil || *e.UploadSessionID != *stored.UploadSessionID ||
				fi.Name != live.Name || fi.FileChildren != live.FileChildren ||
				!validRetainedDetachModels(fi, e, reg) || !validRetainedDetachModels(live, stored, reg) {
				return ErrReloadRetainedEntity
			}
			if err := f.checkRetainedDetachRelations(ctx, live, stored); err != nil {
				return err
			}
			if err := f.checkRetainedDetachOutbox(ctx, reg); err != nil {
				return err
			}
			matchedDetach = true
		}
		if len(liveByID) != 0 {
			return ErrReloadRetainedEntity
		}
	}
	if capability != nil && (!matchedDetach || !capability.used.CompareAndSwap(false, true)) {
		return ErrReloadRetainedEntity
	}
	return nil
}

func validRetainedDetachModels(fi *ent.File, e *ent.Entity, reg reloadretention.Registration) bool {
	if fi == nil || e == nil || e.UploadSessionID == nil {
		return false
	}
	loc, err := reloadobject.ForSession(e.UploadSessionID.String())
	return err == nil && loc.SessionKey == reg.SessionKey && loc.KeySHA256 == reg.LocatorKey &&
		int64(fi.ID) == reg.FileID && int64(fi.OwnerID) == reg.OwnerID && int64(fi.StoragePolicyFiles) == reg.PolicyID &&
		fi.FileChildren > 0 && fi.Type == int(types.FileTypeFile) && fi.PrimaryEntity == 0 && fi.Size == 0 && !fi.IsSymbolic && fi.DeletedAt == nil &&
		int64(e.CreatedBy) == reg.OwnerID && e.ReferenceCount == 1 && e.RecycleOptions == nil
}

func (f *fileClient) checkRetainedDetachRelations(ctx context.Context, fi *ent.File, e *ent.Entity) error {
	all := schema.SkipSoftDelete(ctx)
	objects, err := fi.QueryEntities().Where(retainedMutationCurrent).Unique(false).Limit(2).All(all)
	if err != nil || len(objects) != 1 || objects[0].ID != e.ID {
		return ErrReloadRetainedEntity
	}
	files, err := e.QueryFile().Where(retainedMutationCurrent).Unique(false).Limit(2).All(all)
	if err != nil || len(files) != 1 || files[0].ID != fi.ID {
		return ErrReloadRetainedEntity
	}
	primary, err := f.client.File.Query().Where(entfile.PrimaryEntityEQ(e.ID)).Exist(all)
	if err != nil || primary {
		return ErrReloadRetainedEntity
	}
	shared, err := fi.QueryShares().Exist(all)
	if err != nil || shared {
		return ErrReloadRetainedEntity
	}
	linked, err := fi.QueryDirectLinks().Exist(all)
	if err != nil || linked {
		return ErrReloadRetainedEntity
	}
	marker, err := f.client.Metadata.Query().Where(entmetadata.FileIDEQ(fi.ID), entmetadata.NameEQ("sys:upload_session_id"),
		entmetadata.DeletedAtIsNil(), retainedMutationCurrent).Unique(false).Only(ctx)
	if err != nil || marker.Name != "sys:upload_session_id" || !marker.IsPublic || marker.Value != e.UploadSessionID.String() {
		return ErrReloadRetainedEntity
	}
	return nil
}

func (f *fileClient) checkRetainedDetachOutbox(ctx context.Context, reg reloadretention.Registration) error {
	rows, err := f.client.QueryContext(ctx, `SELECT epoch_key,next_index,retired_unix,physical_present,physical_identity_key,expected_bytes
		FROM upload_reload_cleanup_v1 WHERE session_key=? AND done_unix IS NULL LIMIT 2`, reg.SessionKey)
	if err != nil {
		return err
	}
	defer rows.Close()
	var pending reloadretention.PendingCleanup
	pending.Registration = reg
	var present int64
	if !rows.Next() || rows.Scan(&pending.EpochKey, &pending.NextIndex, &pending.RetiredUnix, &present,
		&pending.Physical.IdentityKey, &pending.Physical.ExpectedBytes) != nil || rows.Next() || rows.Err() != nil ||
		present < 0 || present > 1 {
		return ErrReloadRetainedEntity
	}
	if err := rows.Close(); err != nil {
		return err
	}
	pending.Physical.Present = present == 1
	if _, err := reloadretention.ReadPendingCleanupExact(ctx, f.client, pending); err != nil {
		return ErrReloadRetainedEntity
	}
	return nil
}
