package dbfs

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/cloudreve/Cloudreve/v4/ent"
	"github.com/cloudreve/Cloudreve/v4/ent/task"
	"github.com/cloudreve/Cloudreve/v4/inventory"
	"github.com/cloudreve/Cloudreve/v4/inventory/types"
	"github.com/cloudreve/Cloudreve/v4/pkg/filemanager/fs"
	"github.com/cloudreve/Cloudreve/v4/pkg/filemanager/lock"
	"github.com/cloudreve/Cloudreve/v4/pkg/hashid"
	"github.com/cloudreve/Cloudreve/v4/pkg/logging"
	"github.com/cloudreve/Cloudreve/v4/pkg/queue"
	"github.com/cloudreve/Cloudreve/v4/pkg/serializer"
	"github.com/gofrs/uuid"
	"golang.org/x/tools/container/intsets"
)

var ErrDAVDestinationExists = errors.New("DAV overwrite precondition failed")

type davCopyMoveContextKey struct{}

// DAVCopyMoveOptions applies only to one explicit DAV destination. Ordinary
// multi-file explorer operations do not install this context value.
type DAVCopyMoveOptions struct {
	DestinationName string
	Depth           int
	Overwrite       bool
	Replaced        bool
	StaleEntities   []fs.Entity
	RecycleTask     *ent.Task
	CleanupDeferred bool
	capacityCredit  int64
}

func WithDAVCopyMove(ctx context.Context, options *DAVCopyMoveOptions) context.Context {
	return context.WithValue(ctx, davCopyMoveContextKey{}, options)
}

func DAVCopyMoveOptionsFromContext(ctx context.Context) *DAVCopyMoveOptions {
	options, _ := ctx.Value(davCopyMoveContextKey{}).(*DAVCopyMoveOptions)
	return options
}

// davCopyMove preserves normal navigator, owner, lock and quota checks while
// making target removal and the newly named copy/move one DB transaction.
func (f *DBFS) davCopyMove(ctx context.Context, paths []*fs.URI, dst *fs.URI, copy bool, options *DAVCopyMoveOptions) error {
	options.Replaced, options.StaleEntities, options.capacityCredit = false, nil, 0
	options.RecycleTask, options.CleanupDeferred = nil, false
	if len(paths) != 1 || paths[0] == nil || dst == nil ||
		(options.Depth != 0 && options.Depth != intsets.MaxInt) || (!copy && options.Depth != intsets.MaxInt) {
		return fs.ErrNotSupportedAction
	}
	if err := validateFileName(options.DestinationName); err != nil {
		return fs.ErrIllegalObjectName.WithError(err)
	}
	if !canMoveOrCopyTo(paths[0], dst, copy) {
		return fs.ErrNotSupportedAction
	}
	ctx = context.WithValue(ctx, inventory.LoadFileEntity{}, true)
	ctx = context.WithValue(ctx, inventory.LoadFileMetadata{}, true)
	navigator, err := f.getNavigator(ctx, paths[0], NavigatorCapabilityLockFile)
	if err != nil {
		return err
	}
	dstNavigator, err := f.getNavigator(ctx, dst, NavigatorCapabilityLockFile, NavigatorCapabilityCreateFile)
	if err != nil {
		return err
	}
	source, err := f.getFileByPath(ctx, navigator, paths[0])
	if err != nil {
		return err
	}
	parent, err := f.getFileByPath(ctx, dstNavigator, dst)
	if err != nil {
		return err
	}
	if source.IsRootFolder() || !parent.CanHaveChildren() {
		return fs.ErrNotSupportedAction
	}
	// DAV never enables the internal owner-bypass context.
	if source.Owner().ID != f.user.ID || parent.Owner().ID != f.user.ID {
		return fs.ErrOwnerOnly
	}
	targetPath := parent.Uri(true).Join(options.DestinationName)
	sourcePath := source.Uri(true)
	uid := hashid.EncodeUserID(f.hasher, f.user.ID)
	if sourcePath.IsSame(targetPath, uid) ||
		(source.Type() == types.FileTypeFolder && targetPath.EqualOrIsDescendantOf(sourcePath, uid)) ||
		sourcePath.EqualOrIsDescendantOf(targetPath, uid) {
		return fs.ErrNotSupportedAction
	}
	target, err := f.getFileByPath(ctx, dstNavigator, dst.Join(options.DestinationName))
	exists := err == nil
	if err != nil && !ent.IsNotFound(err) {
		return err
	}
	if exists && target.Owner().ID != f.user.ID {
		return fs.ErrOwnerOnly
	}
	if exists && !options.Overwrite {
		return ErrDAVDestinationExists
	}
	if source.Type() == types.FileTypeFolder || (exists && target.Type() == types.FileTypeFolder) {
		if err := f.requireDAVRecursiveToken(ctx, targetPath); err != nil {
			return err
		}
	}
	if !copy && source.Type() == types.FileTypeFolder {
		if err := f.requireDAVRecursiveToken(ctx, sourcePath); err != nil {
			return err
		}
	}
	locks := []*LockByPath{{targetPath, parent, source.Type(), ""}}
	if !copy {
		locks = append(locks, &LockByPath{sourcePath, source, source.Type(), ""})
	}
	// The root lock is recursive. The DAV handler must not substitute a
	// zero-depth collection token for recursive destination authorization.
	ls, err := f.acquireByPath(ctx, -1, f.user, false, fs.LockApp(fs.ApplicationMoveCopy), locks...)
	if err != nil {
		return err
	}
	defer func() { _ = f.Release(ctx, ls) }()
	retained, err := inventory.PrepareRetainedAncestry(ctx, f.fileClient)
	if err != nil {
		return err
	}
	ctx = fs.LockSessionToContext(ctx, ls)
	fc, tx, txCtx, err := inventory.WithTx(ctx, f.fileClient)
	if err != nil {
		return serializer.NewError(serializer.CodeDBError, "Failed to start DAV transaction", err)
	}
	defer func() { _ = inventory.Rollback(tx) }()
	if err := f.lockStorageUsers(txCtx, tx, f.user.ID); err != nil {
		return err
	}
	// The request may have resolved files before acquiring its DAV locks.
	// Reload entities inside this transaction so replacement never decrements
	// stale pre-lock reference lists or copies an outdated primary entity.
	refresh := func(file *File) error {
		current, err := fc.GetByID(txCtx, file.ID())
		if err != nil {
			return err
		}
		if current.OwnerID != f.user.ID || current.Name != file.Model.Name ||
			current.FileChildren != file.Model.FileChildren || current.Type != file.Model.Type {
			return fs.ErrModified
		}
		file.Model = current
		return nil
	}
	if err := refresh(source); err != nil {
		return err
	}
	if exists {
		if err := refresh(target); err != nil {
			return err
		}
	}
	if retained.Enabled() {
		roots := []inventory.RetainedAncestryRoot{
			{File: source.Model, Shallow: copy && options.Depth == 0},
			{File: parent.Model, Shallow: true},
		}
		if exists {
			roots = append(roots, inventory.RetainedAncestryRoot{File: target.Model})
		}
		if err := f.checkRetainedRoute(txCtx, fc, tx, retained, f.user.ID, nil, roots...); err != nil {
			return err
		}
	}
	if source.Type() == types.FileTypeFile {
		if copy {
			if err := f.validateCopyDestination(txCtx, parent, options.DestinationName, source.Size()); err != nil {
				return fs.ErrIllegalObjectName.WithError(err)
			}
		} else {
			policy, err := f.renameStoragePolicy(txCtx, source)
			if err != nil {
				return err
			}
			if err := validateExtension(options.DestinationName, policy); err != nil {
				return fs.ErrIllegalObjectName.WithError(err)
			}
		}
	}
	if copy {
		uc, _, _, err := inventory.WithTx(txCtx, f.userClient)
		if err != nil {
			return err
		}
		owner, err := uc.GetByID(txCtx, f.user.ID)
		if err != nil {
			return err
		}
		options.capacityCredit = owner.Storage - f.user.Storage
	}
	var stale []fs.Entity
	diff := make(inventory.StorageDiff)
	if exists {
		var removed inventory.StorageDiff
		stale, removed, err = f.deleteFiles(txCtx, map[Navigator][]*File{dstNavigator: {target}}, fc, nil)
		if err != nil {
			return err
		}
		diff.Merge(removed)
		options.capacityCredit += removed[f.user.ID]
	}
	if copy {
		var added inventory.StorageDiff
		_, added, err = f.copyFiles(txCtx, map[Navigator][]*File{navigator: {source}}, parent, fc)
		diff.Merge(added)
	} else {
		// A transaction-private unique name avoids unrelated source-basename
		// collisions in the destination while parent and name are changed.
		var moving *ent.File
		moving, err = fc.Rename(txCtx, source.Model, ".dav-move-"+uuid.Must(uuid.NewV4()).String())
		if err == nil {
			err = fc.SetParent(txCtx, []*ent.File{moving}, parent.Model)
		}
		if err == nil {
			_, err = fc.Rename(txCtx, moving, options.DestinationName)
		}
	}
	if err != nil {
		return fmt.Errorf("DAV copy/move transaction failed: %w", err)
	}
	var recycleTask *ent.Task
	if len(stale) > 0 {
		// Persist the cleanup intent in the replacement transaction. The
		// process may stop after commit but before its queue can accept work;
		// the normal startup queue resumes this queued model by task type.
		ids := make([]int, 0, len(stale))
		for _, entity := range stale {
			ids = append(ids, entity.ID())
		}
		state, err := json.Marshal(struct {
			EntityIDs []int `json:"entity_ids,omitempty"`
		}{EntityIDs: ids})
		if err != nil {
			return err
		}
		recycleTask, err = fc.GetClient().Task.Create().
			SetType(queue.ExplicitEntityRecycleTaskType).
			SetStatus(task.StatusQueued).
			SetPrivateState(string(state)).
			SetPublicState(&types.TaskPublicState{ResumeTime: time.Now().Unix() - 1}).
			SetUser(f.user).
			SetCorrelationID(logging.CorrelationID(ctx)).
			Save(txCtx)
		if err != nil {
			return serializer.NewError(serializer.CodeDBError, "Failed to persist DAV cleanup intent", err)
		}
	}
	tx.AppendStorageDiff(diff)
	if err := inventory.CommitWithStorageDiff(txCtx, tx, f.l, f.userClient); err != nil {
		return serializer.NewError(serializer.CodeDBError, "Failed to commit DAV transaction", err)
	}
	options.Replaced, options.StaleEntities = exists, stale
	if recycleTask != nil {
		recycleTask.SetUser(f.user)
		options.RecycleTask = recycleTask
	}
	return nil
}

func (f *DBFS) requireDAVRecursiveToken(ctx context.Context, uri *fs.URI) error {
	session, _ := ctx.Value(fs.LockSessionCtxKey{}).(*LockSession)
	if session == nil {
		return nil // davCopyMove will acquire its own recursive lock.
	}
	ns, root, key := lockTupleFromUri(uri, f.user, f.hasher)
	token, exists := session.Tokens[key]
	if !exists {
		return nil
	}
	detail, err := lock.Inspect(f.ls, time.Now(), token)
	if err != nil || detail.ZeroDepth || detail.Ns != ns ||
		(detail.Root != root && detail.Root != "/" && !strings.HasPrefix(root, detail.Root+"/")) {
		return fs.ErrLockConflict.WithError(fmt.Errorf("a recursive lock is required for a DAV collection"))
	}
	return nil
}
