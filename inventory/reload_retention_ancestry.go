package inventory

import (
	"context"
	"errors"
	"slices"
	"strings"
	"time"

	"github.com/wzf2000/pagenest-drive/ent"
	ententity "github.com/wzf2000/pagenest-drive/ent/entity"
	entfile "github.com/wzf2000/pagenest-drive/ent/file"
	entmetadata "github.com/wzf2000/pagenest-drive/ent/metadata"
	"github.com/wzf2000/pagenest-drive/ent/schema"
	reloadfence "github.com/wzf2000/pagenest-drive/internal/reloadfence"
	"github.com/wzf2000/pagenest-drive/internal/reloadretention"
	"github.com/wzf2000/pagenest-drive/pkg/conf"
)

const (
	retainedAncestryDepth    = 64
	retainedAncestryFiles    = 100000
	retainedAncestryVersions = 4096
	retainedAncestryTimeout  = 3 * time.Second
)

var ErrRetainedAncestryBoundary = errors.New("could not prove the retained-upload subtree is safe to change")

// RetainedAncestryRoot is a fresh DBFS/navigation selection made before taking
// the application locks. Shallow is only for a destination parent or a true
// DAV Depth:0 copy that does not read or restructure any descendants.
type RetainedAncestryRoot struct {
	File    *ent.File
	Shallow bool
}

type RetainedAncestryGuard struct {
	sealed, installed bool
	dbType            conf.DBType
}

func (g RetainedAncestryGuard) Enabled() bool { return g.sealed && g.installed }

// PrepareRetainedAncestry must run under the application path locks but before
// opening a new SQL transaction. This preserves the stock no-schema lock
// behavior and avoids creating a SQLite deferred snapshot before the required
// owner write lock. Exclusive lifecycle DDL must not run during app operations.
func PrepareRetainedAncestry(ctx context.Context, root FileClient) (RetainedAncestryGuard, error) {
	if ctx == nil || root == nil {
		return RetainedAncestryGuard{}, ErrRetainedAncestryBoundary
	}
	f, ok := root.(*fileClient)
	if !ok {
		// DBFS can decorate a client for navigation. Rebind the same
		// concrete driver as WithTx would, not a new pooled connection.
		actual := root.GetClient()
		f, ok = root.SetClient(actual).(*fileClient)
		if !ok || f == nil || f.client != actual {
			return RetainedAncestryGuard{}, ErrRetainedAncestryBoundary
		}
	}
	if f == nil || f.client == nil {
		return RetainedAncestryGuard{}, ErrRetainedAncestryBoundary
	}
	if tx, _ := ctx.Value(TxCtx{}).(*Tx); tx != nil {
		if tx.tx == nil || tx.finished || tx.inherited {
			return RetainedAncestryGuard{}, ErrRetainedAncestryBoundary
		}
		// Never open a second pooled connection while this context owns a Tx.
		f = f.SetClient(tx.tx.Client()).(*fileClient)
	}
	probe, cancel := context.WithTimeout(ctx, retainedAncestryTimeout)
	defer cancel()
	gate, err := f.reloadEntityGCGuard(probe)
	if err != nil {
		return RetainedAncestryGuard{}, err
	}
	return RetainedAncestryGuard{sealed: true, installed: gate.installed, dbType: f.dbType}, nil
}

type retainedAncestryNode struct {
	id, parent, owner int
	depth             int
}

type retainedAncestryChild struct {
	id, parent, owner int
	mayHaveChildren   bool
}

const retainedAncestrySQLiteChildIndex = "file_file_children_name"

// An ORDER BY id LIMIT on the generated child query may choose to walk rowid
// across every unrelated directory. Force the existing parent/name index and
// use its order. The leaf probe uses the same index, not the File type: a
// malformed regular file with actual children must still be inspected.
func retainedAncestrySQLiteChildSQL(parents int) string {
	return "SELECT c.id,c.file_children,c.owner_id,EXISTS(SELECT 1 FROM main.files AS nested INDEXED BY " +
		retainedAncestrySQLiteChildIndex + " WHERE nested.file_children=c.id)" +
		" FROM main.files AS c INDEXED BY " + retainedAncestrySQLiteChildIndex +
		" WHERE c.file_children IN (" + strings.Repeat("?,", parents-1) + "?) ORDER BY c.file_children,c.name LIMIT ?"
}

func (f *fileClient) retainedAncestryChildren(ctx context.Context, parentIDs []int, maximum int) ([]retainedAncestryChild, error) {
	if len(parentIDs) == 0 || len(parentIDs) > reloadretention.MaxReservationBatch || maximum <= 0 {
		return nil, ErrRetainedAncestryBoundary
	}
	switch f.dbType {
	case "", conf.SQLiteDB, conf.SQLite3DB:
		// Check established the real outer SQLite writer lock before using
		// the bound client. The result cannot be invalidated by a concurrent
		// reparent, new attachment or insert before the mutation commits.
		args := make([]any, 0, len(parentIDs)+1)
		for _, parent := range parentIDs {
			args = append(args, parent)
		}
		rows, err := f.client.QueryContext(ctx, retainedAncestrySQLiteChildSQL(len(parentIDs)), append(args, maximum)...)
		if err != nil {
			return nil, err
		}
		defer rows.Close()
		var children []retainedAncestryChild
		for rows.Next() {
			var child retainedAncestryChild
			if err := rows.Scan(&child.id, &child.parent, &child.owner, &child.mayHaveChildren); err != nil {
				return nil, err
			}
			children = append(children, child)
		}
		if err := rows.Err(); err != nil {
			return nil, err
		}
		return children, rows.Close()
	default:
		// Preserve MariaDB locking reads and their order. Do not replace its
		// child-range locks with a non-locking EXISTS/typological leaf guess.
		childQ := f.client.File.Query().Where(entfile.FileChildrenIn(parentIDs...), retainedMutationCurrent).Unique(false).
			Order(ent.Asc(entfile.FieldID)).Limit(maximum)
		childQ.Select(entfile.FieldID, entfile.FieldFileChildren, entfile.FieldOwnerID)
		rows, err := childQ.All(ctx)
		if err != nil {
			return nil, err
		}
		children := make([]retainedAncestryChild, 0, len(rows))
		for _, child := range rows {
			children = append(children, retainedAncestryChild{id: child.ID, parent: child.FileChildren, owner: child.OwnerID, mayHaveChildren: true})
		}
		return children, nil
	}
}

// Check performs a bounded, recursive indexed SQL walk using the same live
// transaction as the change. It reads real child/attachment edges, including
// soft-deleted records, rather than trusting a browser list or a cache. The
// caller already owns its path locks and the mutation writer owner's SQL lock;
// a cross-owner copy does not modify the source owner's audit/user row.
func (g RetainedAncestryGuard) Check(ctx context.Context, target FileClient, tx *Tx, writerOwner int, maximum int, roots ...RetainedAncestryRoot) error {
	if !g.sealed {
		return ErrRetainedAncestryBoundary
	}
	if !g.installed {
		return nil
	}
	f, ok := target.(*fileClient)
	outer := tx
	for outer != nil && outer.inherited {
		outer = outer.parent
	}
	if ctx == nil || !ok || f == nil || f.dbType != g.dbType || outer == nil || outer.tx == nil ||
		tx.tx != outer.tx || ctx.Value(TxCtx{}) != outer || f.client != outer.tx.Client() ||
		!outer.UploadOwnerLocked(writerOwner) || maximum <= 0 || len(roots) == 0 {
		return ErrRetainedAncestryBoundary
	}
	limit := min(maximum, retainedAncestryFiles)
	if len(roots) > limit {
		return ErrRetainedAncestryBoundary
	}
	ctx, cancel := context.WithTimeout(ctx, retainedAncestryTimeout)
	defer cancel()
	all := schema.SkipSoftDelete(ctx)
	window := reloadretention.MaxReservationBatch
	byID := make(map[int]RetainedAncestryRoot, len(roots))
	ids := make([]int, 0, len(roots))
	for _, root := range roots {
		if root.File == nil || root.File.ID <= 0 || root.File.OwnerID <= 0 {
			return ErrRetainedAncestryBoundary
		}
		// The ordinary navigator's first copy layer reuses its pre-lock
		// selection. Even if the current row has now committed, do not let
		// that older model copy the old continuation metadata or attachments.
		if retainedAncestryOldUpload(root.File) {
			return ErrReloadRetainedEntity
		}
		if before, exists := byID[root.File.ID]; exists {
			if !sameRetainedAncestryFile(root.File, before.File) {
				return ErrRetainedAncestryBoundary
			}
			if !root.Shallow {
				byID[root.File.ID] = root
			}
			continue
		}
		ids = append(ids, root.File.ID)
		byID[root.File.ID] = root
	}
	slices.Sort(ids)
	known := make(map[int]retainedAncestryNode, len(ids))
	var frontier []retainedAncestryNode
	for i := 0; i < len(ids); i += window {
		batch := ids[i:min(i+window, len(ids))]
		rows, err := f.client.File.Query().Where(entfile.IDIn(batch...), retainedMutationCurrent).Unique(false).
			Order(ent.Asc(entfile.FieldID)).All(all)
		if err != nil {
			return err
		}
		if len(rows) != len(batch) {
			return ErrRetainedAncestryBoundary
		}
		for _, fi := range rows {
			root := byID[fi.ID]
			if !sameRetainedAncestryFile(fi, root.File) {
				return ErrRetainedAncestryBoundary
			}
			n := retainedAncestryNode{id: fi.ID, parent: fi.FileChildren, owner: fi.OwnerID}
			known[fi.ID] = n
			if !root.Shallow {
				frontier = append(frontier, n)
			}
		}
		if err := f.checkRetainedAncestrySlots(all, batch); err != nil {
			return err
		}
	}
	// A file may legitimately be selected both directly and via an ancestor.
	// Track expansion separately from membership; only that occurrence's raw
	// parent chain establishes a cycle. Each expanded file is counted once.
	expanded := make(map[int]bool, len(ids))
	for len(frontier) != 0 {
		end := min(window, len(frontier))
		batch := frontier[:end]
		frontier = frontier[end:]
		parentIDs := make([]int, 0, len(batch))
		parents := make(map[int]retainedAncestryNode, len(batch))
		for _, parent := range batch {
			if !expanded[parent.id] {
				expanded[parent.id] = true
				parents[parent.id] = parent
				parentIDs = append(parentIDs, parent.id)
			}
		}
		if len(parentIDs) == 0 {
			continue
		}
		children, err := f.retainedAncestryChildren(all, parentIDs, limit-len(known)+len(byID)+1)
		if err != nil {
			return err
		}
		if len(children) > limit-len(known)+len(byID) {
			return ErrRetainedAncestryBoundary
		}
		var fresh []int
		for _, child := range children {
			parent, ok := parents[child.parent]
			if !ok || child.id <= 0 || child.owner != parent.owner || parent.depth == retainedAncestryDepth {
				return ErrRetainedAncestryBoundary
			}
			// Follow the already locked real parent chain, not traversed URI
			// text. The depth bound also handles a corrupt preselected cycle.
			for current, hops := parent, 0; ; hops++ {
				if current.id == child.id || hops > retainedAncestryDepth {
					return ErrRetainedAncestryBoundary
				}
				next, exists := known[current.parent]
				if !exists {
					break
				}
				current = next
			}
			n := retainedAncestryNode{id: child.id, parent: child.parent, owner: child.owner, depth: parent.depth + 1}
			if _, exists := known[child.id]; !exists {
				if len(known) == limit {
					return ErrRetainedAncestryBoundary
				}
				known[child.id] = n
				fresh = append(fresh, child.id)
			}
			if child.mayHaveChildren && !expanded[child.id] {
				frontier = append(frontier, n)
			}
		}
		for i := 0; i < len(fresh); i += window {
			if err := f.checkRetainedAncestrySlots(all, fresh[i:min(i+window, len(fresh))]); err != nil {
				return err
			}
		}
	}
	return ctx.Err()
}

func sameRetainedAncestryFile(current, earlier *ent.File) bool {
	return current != nil && earlier != nil && current.ID == earlier.ID && current.OwnerID == earlier.OwnerID &&
		current.FileChildren == earlier.FileChildren && current.Name == earlier.Name && current.Type == earlier.Type &&
		current.IsSymbolic == earlier.IsSymbolic && current.DeletedAt == nil && earlier.DeletedAt == nil
}

func retainedAncestryOldUpload(file *ent.File) bool {
	for _, mark := range file.Edges.Metadata {
		if mark != nil && mark.Name == "sys:upload_session_id" && reloadfence.NegotiatedSessionID(mark.Value) {
			return true
		}
	}
	for _, object := range file.Edges.Entities {
		if object != nil && object.UploadSessionID != nil && reloadfence.NegotiatedSessionID(object.UploadSessionID.String()) {
			return true
		}
	}
	return false
}

func (f *fileClient) checkRetainedAncestrySlots(ctx context.Context, fileIDs []int) error {
	// A valid v8 marker remains unsafe even if another path already lost the
	// business join or companion; ordinary v4 upload markers remain ordinary.
	markerQ := f.client.Metadata.Query().Where(entmetadata.FileIDIn(fileIDs...), entmetadata.NameEQ("sys:upload_session_id"),
		retainedMutationCurrent).Unique(false).Limit(len(fileIDs) + 1)
	markerQ.Select(entmetadata.FieldValue)
	markers, err := markerQ.All(ctx)
	if err != nil {
		return err
	}
	if len(markers) > len(fileIDs) {
		return ErrRetainedAncestryBoundary
	}
	for _, mark := range markers {
		if reloadfence.NegotiatedSessionID(mark.Value) {
			return ErrReloadRetainedEntity
		}
	}
	objects, err := f.client.Entity.Query().Where(ententity.HasFileWith(entfile.IDIn(fileIDs...)), retainedMutationOwner,
		retainedMutationCurrent).Unique(false).Order(ent.Asc(ententity.FieldID)).Limit(retainedAncestryVersions + 1).All(ctx)
	if err != nil {
		return err
	}
	if len(objects) > retainedAncestryVersions {
		return ErrRetainedAncestryBoundary
	}
	for _, object := range objects {
		if object.UploadSessionID != nil || object.DeletedAt != nil || object.ReferenceCount <= 0 {
			return ErrReloadRetainedEntity
		}
		reg, err := reloadretention.LookupRegistrationByEntity(ctx, f.client, int64(object.ID))
		if err != nil {
			return err
		}
		if !retainedMutationStoredObject(reg, object) || !f.retainedCommittedCreator(ctx, object, reg) ||
			reloadretention.ReadCommittedRegistration(ctx, f.client, reg) != nil {
			return ErrReloadRetainedEntity
		}
	}
	return nil
}
