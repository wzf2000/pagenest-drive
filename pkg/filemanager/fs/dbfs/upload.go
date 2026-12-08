package dbfs

import (
	"context"
	"fmt"
	"math"
	"path"
	"time"

	"github.com/cloudreve/Cloudreve/v4/ent"
	"github.com/cloudreve/Cloudreve/v4/internal/reloadfence"
	"github.com/cloudreve/Cloudreve/v4/inventory"
	"github.com/cloudreve/Cloudreve/v4/inventory/types"
	"github.com/cloudreve/Cloudreve/v4/pkg/filemanager/driver/local"
	"github.com/cloudreve/Cloudreve/v4/pkg/filemanager/fs"
	"github.com/cloudreve/Cloudreve/v4/pkg/hashid"
	"github.com/cloudreve/Cloudreve/v4/pkg/serializer"
	"github.com/cloudreve/Cloudreve/v4/pkg/util"
)

func (f *DBFS) PreValidateUpload(ctx context.Context, dst *fs.URI, files ...fs.PreValidateFile) error {
	// Get navigator
	navigator, err := f.getNavigator(ctx, dst, NavigatorCapabilityUploadFile, NavigatorCapabilityLockFile)
	if err != nil {
		return err
	}

	dstFile, err := f.getFileByPath(ctx, navigator, dst)
	if err != nil {
		return fmt.Errorf("failed to get destination folder: %w", err)
	}

	if dstFile.Type() != types.FileTypeFolder {
		return fmt.Errorf("destination is not a folder")
	}

	// check ownership
	if f.user.ID != dstFile.OwnerID() {
		return fmt.Errorf("failed to evaluate permission: %w", err)
	}

	total := int64(0)
	for _, file := range files {
		total += file.Size
	}

	currentOwner, err := f.currentUploadOwner(ctx, dstFile)
	if err != nil {
		return err
	}
	policyClient, err := f.uploadPolicyClient(ctx)
	if err != nil {
		return err
	}
	if inventory.HasEXTStoragePolicies(currentOwner.Edges.Group) {
		// A batch preflight checks that every file has an eligible destination;
		// it never elects a policy, since only a real session pins a selection.
		candidates, err := inventory.EXTStoragePolicyCandidates(ctx, policyClient, currentOwner.Edges.Group)
		if err != nil {
			return err
		}
		for _, file := range files {
			if _, err := eligibleEXTStoragePolicies(candidates, path.Base(file.Name), file.Size, file.OmitName); err != nil {
				return err
			}
		}
	} else {
		// The unconfigured path retains its original single-policy validation.
		policy, err := policyClient.GetByGroup(ctx, currentOwner.Edges.Group)
		if err != nil {
			return err
		}
		for _, file := range files {
			if file.OmitName {
				if err := validateFileSize(file.Size, policy); err != nil {
					return err
				}
			} else if err := validateNewFile(path.Base(file.Name), file.Size, policy); err != nil {
				return err
			}
		}
	}

	// Validate available capacity
	if err := f.validateUserCapacity(ctx, total, currentOwner); err != nil {
		return err
	}

	return nil
}

func (f *DBFS) PrepareUpload(ctx context.Context, req *fs.UploadRequest, opts ...fs.Option) (*fs.UploadSession, error) {
	// Get navigator
	navigator, err := f.getNavigator(ctx, req.Props.Uri, NavigatorCapabilityUploadFile, NavigatorCapabilityLockFile)
	if err != nil {
		return nil, err
	}

	// Get most recent ancestor or target file
	ctx = context.WithValue(ctx, inventory.LoadFileEntity{}, true)
	ancestor, err := f.getFileByPath(ctx, navigator, req.Props.Uri)
	if err != nil && !ent.IsNotFound(err) {
		return nil, fmt.Errorf("failed to get ancestor: %w", err)
	}

	if ancestor.IsSymbolic() {
		return nil, ErrSymbolicFolderFound
	}

	fileExisted := false
	if ancestor.Uri(false).IsSame(req.Props.Uri, hashid.EncodeUserID(f.hasher, f.user.ID)) {
		fileExisted = true
	}

	// If file already exist, and update operation is suspended or existing file is not a file
	if fileExisted && (req.Props.EntityType == nil || ancestor.Type() != types.FileTypeFile) {
		return nil, fs.ErrFileExisted
	}

	// If file not exist, only empty entity / version entity is allowed
	if !fileExisted && (req.Props.EntityType != nil && *req.Props.EntityType != types.EntityTypeVersion) {
		return nil, fs.ErrPathNotExist
	}

	if _, ok := ctx.Value(ByPassOwnerCheckCtxKey{}).(bool); !ok && ancestor.OwnerID() != f.user.ID {
		return nil, fs.ErrOwnerOnly
	}

	callbackSecret, err := util.SecureRandomString(32)
	if err != nil {
		return nil, fmt.Errorf("failed to generate upload callback secret: %w", err)
	}

	// Lock target
	lockedPath := ancestor.RootUri().JoinRaw(req.Props.Uri.PathTrimmed())
	lr := &LockByPath{lockedPath, ancestor, types.FileTypeFile, ""}
	ls, err := f.acquireByPath(ctx, time.Until(req.Props.ExpireAt), f.user, false, fs.LockApp(fs.ApplicationUpload), lr)
	defer func() { _ = f.Release(ctx, ls) }()
	ctx = fs.LockSessionToContext(ctx, ls)
	if err != nil {
		return nil, err
	}

	// Get parent folder storage policy and performs validation
	var (
		policy *ent.StoragePolicy
	)
	if req.ImportFrom == nil {
		policy, err = f.chooseUploadPolicy(ctx, ancestor, req)
	} else {
		policy, err = f.storagePolicyClient.GetPolicyByID(ctx, req.Props.PreferredStoragePolicy)
	}
	if err != nil {
		return nil, err
	}

	// validate upload request
	if err := validateNewFile(req.Props.Uri.Name(), req.Props.Size, policy); err != nil {
		return nil, err
	}

	// Validate available capacity
	if err := f.validateUserCapacity(ctx, req.Props.Size, ancestor.Owner()); err != nil {
		return nil, err
	}

	// Generate save path by storage policy
	isThumbnailAndPolicyNotAvailable := policy.ID != ancestor.Model.StoragePolicyFiles &&
		(req.Props.EntityType != nil && *req.Props.EntityType == types.EntityTypeThumbnail) &&
		req.ImportFrom == nil
	if req.Props.SavePath == "" || isThumbnailAndPolicyNotAvailable {
		req.Props.SavePath = generateSavePath(policy, req, f.user)
		if isThumbnailAndPolicyNotAvailable {
			req.Props.SavePath = fmt.Sprintf(
				"%s.%s%s",
				req.Props.SavePath,
				util.RandStringRunes(16),
				f.settingClient.ThumbEntitySuffix(ctx))
		}
	}

	// Guard even stateless import callers at the final database binding seam.
	privateTarget, err := retainedReloadTarget(ctx, req, policy, fileExisted)
	if err != nil {
		return nil, err
	}
	if !privateTarget && policy.Type == types.PolicyTypeLocal && local.ReloadLocalIsolationActive() {
		if req.ImportFrom != nil {
			if req.ImportFrom.Source != req.Props.SavePath {
				return nil, fs.ErrInvalidImportSource
			}
			if err := local.GuardLocalImport(ctx, *req.ImportFrom); err != nil {
				return nil, fmt.Errorf("local import is outside admitted storage: %w", err)
			}
		} else if err := local.GuardLocalTarget(ctx, req.Props.SavePath); err != nil {
			return nil, fmt.Errorf("local upload destination is outside admitted storage: %w", err)
		}
	}

	if fileExisted && req.ImportFrom == nil {
		if err := fs.RejectPreservedImportOverwrite(ancestor, policy.ID, req.Props.SavePath, policy.Type == types.PolicyTypeLocal); err != nil {
			return nil, err
		}
	}

	// Create upload placeholder
	var (
		fileId     int
		entityId   int
		targetFile *ent.File
	)
	fc, dbTx, ctx, err := inventory.WithTx(ctx, f.fileClient)
	if err != nil {
		return nil, serializer.NewError(serializer.CodeDBError, "Failed to start transaction", err)
	}
	if err := f.lockStorageUsers(ctx, dbTx, ancestor.OwnerID()); err != nil {
		_ = inventory.Rollback(dbTx)
		return nil, err
	}

	// Attempt zero-copy same-policy deduplication only when the caller passed a valid
	// SHA-256 digest for an ordinary (non-import, non-retained-v8) version upload.
	canAttemptDedup := req.ImportFrom == nil &&
		!privateTarget &&
		!uploadfence.NegotiatedSessionID(req.Props.UploadSessionID) &&
		ctx.Value(reloadRegistrationKey{}) == nil &&
		(req.Props.EntityType == nil || *req.Props.EntityType == types.EntityTypeVersion)
	if canAttemptDedup {
		if normalizedSHA, validSHA := inventory.NormalizeSHA256(req.Props.ContentSHA256); validSHA {
			session, handled, err := f.tryPrepareDedupUpload(ctx, fc, dbTx, ancestor, policy, req, fileExisted, normalizedSHA, callbackSecret)
			if err != nil {
				_ = inventory.Rollback(dbTx)
				return nil, err
			}
			if handled {
				return session, nil
			}
		}
	}

	if fileExisted {
		entityType := types.EntityTypeVersion
		if req.Props.EntityType != nil {
			entityType = *req.Props.EntityType
		}
		entity, err := f.CreateEntity(ctx, ancestor, policy, entityType, req,
			WithPreviousVersion(req.Props.PreviousVersion),
			fs.WithUploadRequest(req),
			WithRemoveStaleEntities(),
		)
		if err != nil {
			_ = inventory.Rollback(dbTx)
			return nil, fmt.Errorf("failed to create new entity: %w", err)
		}
		fileId = ancestor.ID()
		entityId = entity.ID()
		targetFile = ancestor.Model
	} else {
		uploadPlaceholder, err := f.Create(ctx, req.Props.Uri, types.FileTypeFile,
			fs.WithUploadRequest(req),
			WithPreferredStoragePolicy(policy),
			WithErrorOnConflict(),
			WithAncestor(ancestor),
		)
		if err != nil {
			_ = inventory.Rollback(dbTx)
			return nil, fmt.Errorf("failed to create upload placeholder: %w", err)
		}

		fileId = uploadPlaceholder.ID()
		entityId = uploadPlaceholder.Entities()[0].ID()
		targetFile = uploadPlaceholder.(*File).Model
	}

	if req.ImportFrom == nil {
		// create metadata to record uploading entity id
		if err := fc.UpsertMetadata(ctx, targetFile, map[string]string{
			MetadataUploadSessionID: req.Props.UploadSessionID,
		}, nil); err != nil {
			_ = inventory.Rollback(dbTx)
			return nil, serializer.NewError(serializer.CodeDBError, "Failed to update upload session metadata", err)
		}
	}

	session := &fs.UploadSession{
		Props: &fs.UploadProps{
			Uri:             req.Props.Uri,
			Size:            req.Props.Size,
			SavePath:        req.Props.SavePath,
			LastModified:    req.Props.LastModified,
			UploadSessionID: req.Props.UploadSessionID,
			ExpireAt:        req.Props.ExpireAt,
			EntityType:      req.Props.EntityType,
			Metadata:        req.Props.Metadata,
		},
		FileID:         fileId,
		NewFileCreated: !fileExisted,
		Importing:      req.ImportFrom != nil,
		EntityID:       entityId,
		UID:            f.user.ID,
		Policy:         policy,
		CallbackSecret: callbackSecret,
	}

	if err := registerReloadPlaceholder(ctx, session, dbTx); err != nil {
		_ = inventory.Rollback(dbTx)
		return nil, err
	}
	if err := inventory.CommitWithStorageDiff(ctx, dbTx, f.l, f.userClient); err != nil {
		return nil, serializer.NewError(serializer.CodeDBError, "Failed to commit file upload preparation", err)
	}
	if req.ImportFrom == nil {
		// Retain the lock only after a successful reservation/commit. On quota
		// refusal the deferred Release must still release this target's lock.
		session.LockToken = ls.Exclude(lr, f.user, f.hasher)
	}

	// TODO: frontend should create new upload session if resumed session does not exist.
	return session, nil
}

func (f *DBFS) CompleteUpload(ctx context.Context, session *fs.UploadSession) (fs.File, error) {
	// Get placeholder file
	file, err := f.Get(ctx, session.Props.Uri, WithFileEntities(), WithNotRoot())
	if err != nil {
		return nil, fmt.Errorf("failed to get placeholder file: %w", err)
	}

	filePrivate := file.(*File)

	// Confirm locks on placeholder file
	if session.LockToken != "" {
		release, ls, err := f.ConfirmLock(ctx, file, file.Uri(false), session.LockToken)
		if err != nil {
			return nil, fs.ErrLockExpired.WithError(err)
		}

		release()
		ctx = fs.LockSessionToContext(ctx, ls)
	}

	// Update placeholder entity to actual desired entity
	entityType := types.EntityTypeVersion
	if session.Props.EntityType != nil {
		entityType = *session.Props.EntityType
	}

	// Check version retention policy
	maxVersions := versionRetentionMax(filePrivate.Owner(), file.Name())

	// Start transaction to update file
	fc, tx, ctx, err := inventory.WithTx(ctx, f.fileClient)
	if err != nil {
		return nil, serializer.NewError(serializer.CodeDBError, "Failed to start transaction", err)
	}
	if err := f.lockStorageUsers(ctx, tx, filePrivate.OwnerID()); err != nil {
		_ = inventory.Rollback(tx)
		return nil, err
	}

	err = fc.UpgradePlaceholder(ctx, filePrivate.Model, session.Props.LastModified, session.EntityID, entityType)
	if err != nil {
		_ = inventory.Rollback(tx)
		return nil, serializer.NewError(serializer.CodeDBError, "Failed to update placeholder file", err)
	}

	if entityType == types.EntityTypeVersion && session.VerifiedContentSHA256 != "" {
		if err := fc.SetEntityContentSHA256(ctx, filePrivate.Model, session.EntityID, session.VerifiedContentSHA256); err != nil {
			_ = inventory.Rollback(tx)
			return nil, serializer.NewError(serializer.CodeDBError, "Failed to persist entity content hash", err)
		}
	}

	// Remove metadata that are defined in upload session
	err = fc.RemoveMetadata(ctx, filePrivate.Model, MetadataUploadSessionID, ThumbDisabledKey)
	if err != nil {
		_ = inventory.Rollback(tx)
		return nil, serializer.NewError(serializer.CodeDBError, "Failed to update placeholder metadata", err)
	}

	if len(session.Props.Metadata) > 0 {
		if err := fc.UpsertMetadata(ctx, filePrivate.Model, session.Props.Metadata, nil); err != nil {
			_ = inventory.Rollback(tx)
			return nil, serializer.NewError(serializer.CodeDBError, "Failed to upsert placeholder metadata", err)
		}
	}

	owner := filePrivate.Owner()
	diff, err := fc.CapEntities(ctx, filePrivate.Model, owner, maxVersions, entityType)
	if err != nil {
		_ = inventory.Rollback(tx)
		return nil, serializer.NewError(serializer.CodeDBError, "Failed to cap version entities", err)
	}
	tx.AppendStorageDiff(diff)

	if entityType == types.EntityTypeVersion {
		// If updating version entity, we need to cap all existing thumbnail entity to let it re-generate.
		diff, err = fc.CapEntities(ctx, filePrivate.Model, owner, 0, types.EntityTypeThumbnail)
		if err != nil {
			_ = inventory.Rollback(tx)
			return nil, serializer.NewError(serializer.CodeDBError, "Failed to cap thumbnail entities", err)
		}

		tx.AppendStorageDiff(diff)
	}

	if err := inventory.CommitWithStorageDiff(ctx, tx, f.l, f.userClient); err != nil {
		return nil, serializer.NewError(serializer.CodeDBError, "Failed to commit file change", err)
	}

	// Unlock file
	if session.LockToken != "" {
		if err := f.ls.Unlock(time.Now(), session.LockToken); err != nil {
			return nil, serializer.NewError(serializer.CodeLockConflict, "Failed to unlock file", err)
		}
	}

	file, err = f.Get(ctx, session.Props.Uri, WithFileEntities(), WithNotRoot())
	if err != nil {
		return nil, fmt.Errorf("failed to get updated file: %w", err)
	}

	return file, nil
}

// This function will be used:
// - File still locked by uplaod session
// - File unlocked, upload session valid
// - File unlocked, upload session not valid
func (f *DBFS) CancelUploadSession(ctx context.Context, path *fs.URI, sessionID string, session *fs.UploadSession) ([]fs.Entity, error) {
	// Get placeholder file
	file, err := f.Get(ctx, path, WithFileEntities(), WithNotRoot())
	if err != nil {
		return nil, fmt.Errorf("failed to get placeholder file: %w", err)
	}

	filePrivate := file.(*File)
	if protectsReloadPlaceholder(filePrivate) {
		return nil, serializer.NewError(serializer.CodeUploadSessionExpired, "", nil)
	}

	// Make sure presented upload session is valid
	if session != nil && (session.UID != f.user.ID || session.FileID != file.ID()) {
		return nil, serializer.NewError(serializer.CodeNotFound, "Upload session not found", nil)
	}

	// Confirm locks on placeholder file
	if session != nil && session.LockToken != "" {
		release, ls, err := f.ConfirmLock(ctx, file, file.Uri(false), session.LockToken)
		if err == nil {
			release()
			ctx = fs.LockSessionToContext(ctx, ls)
		}
	}

	if _, ok := ctx.Value(ByPassOwnerCheckCtxKey{}).(bool); !ok && filePrivate.OwnerID() != f.user.ID {
		return nil, fs.ErrOwnerOnly
	}

	// Lock file
	ls, err := f.acquireByPath(ctx, -1, f.user, true, fs.LockApp(fs.ApplicationUpload),
		&LockByPath{filePrivate.Uri(true), filePrivate, filePrivate.Type(), ""})
	defer func() { _ = f.Release(ctx, ls) }()
	ctx = fs.LockSessionToContext(ctx, ls)
	if err != nil {
		return nil, err
	}

	// Find placeholder entity
	var entity fs.Entity
	for _, e := range filePrivate.Entities() {
		if sid := e.UploadSessionID(); sid != nil && sid.String() == sessionID {
			entity = e
			break
		}
	}

	if entity == nil {
		// Given upload session does not exist
		if err := f.fileClient.RemoveMetadata(ctx, filePrivate.Model, MetadataUploadSessionID, ThumbDisabledKey); err != nil {
			return nil, serializer.NewError(serializer.CodeDBError, "Failed to remove upload session metadata", err)
		}
		return nil, nil
	}

	if session != nil && session.LockToken != "" {
		defer func() {
			if err := f.ls.Unlock(time.Now(), session.LockToken); err != nil {
				f.l.Warning("Failed to unlock file %q: %s", filePrivate.Uri(true).String(), err)
			}
		}()
	}

	if len(filePrivate.Entities()) == 1 {
		// Only one placeholder entity, just delete this file
		return f.Delete(ctx, []*fs.URI{path})
	}

	// Delete place holder entity
	if err := f.deleteEntity(ctx, filePrivate, entity.ID()); err != nil {
		return nil, fmt.Errorf("failed to delete placeholder entity: %w", err)
	}

	return nil, nil
}

func versionRetentionMax(owner *ent.User, fileName string) int {
	maxVersions := 1
	if owner != nil && owner.Settings != nil &&
		owner.Settings.VersionRetention &&
		(len(owner.Settings.VersionRetentionExt) == 0 || util.IsInExtensionList(owner.Settings.VersionRetentionExt, fileName)) {
		maxVersions = owner.Settings.VersionRetentionMax
		if maxVersions == 0 {
			maxVersions = math.MaxInt32
		}
	}
	return maxVersions
}

func (f *DBFS) tryPrepareDedupUpload(
	ctx context.Context,
	fc inventory.FileClient,
	dbTx *inventory.Tx,
	ancestor *File,
	policy *ent.StoragePolicy,
	req *fs.UploadRequest,
	fileExisted bool,
	normalizedSHA string,
	callbackSecret string,
) (*fs.UploadSession, bool, error) {
	if fileExisted && req.Props.PreviousVersion != "" {
		prevID, err := f.hasher.Decode(req.Props.PreviousVersion, hashid.EntityID)
		if err != nil {
			return nil, false, serializer.NewError(serializer.CodeParamErr, "Unknown version ID", err)
		}
		if e := ancestor.PrimaryEntity(); e == nil || e.ID() != prevID {
			return nil, false, fs.ErrStaleVersion
		}
	}

	reuseArgs := &inventory.DedupReuseParameters{
		OwnerID:         ancestor.OwnerID(),
		FileName:        req.Props.Uri.Name(),
		Metadata:        req.Props.Metadata,
		StoragePolicyID: policy.ID,
		Size:            req.Props.Size,
		ContentSHA256:   normalizedSHA,
		ModifiedAt:      req.Props.LastModified,
	}
	if fileExisted {
		staleDiff, err := fc.RemoveStaleEntities(ctx, ancestor.Model)
		if err != nil {
			return nil, false, serializer.NewError(serializer.CodeDBError, "Failed to remove stale entities", err)
		}
		dbTx.AppendStorageDiff(staleDiff)
		reuseArgs.ExistingFile = ancestor.Model
	} else {
		reuseArgs.Parent = ancestor.Model
	}

	dedupRes, err := fc.ReuseEntityByContentSHA256(ctx, reuseArgs)
	if err != nil {
		return nil, false, serializer.NewError(serializer.CodeDBError, "Failed to deduplicate upload entity", err)
	}
	if !dedupRes.Matched {
		return nil, false, nil
	}

	dbTx.AppendStorageDiff(dedupRes.StorageDiff)

	if fileExisted {
		if err := fc.RemoveMetadata(ctx, dedupRes.File, MetadataUploadSessionID, ThumbDisabledKey); err != nil {
			return nil, false, serializer.NewError(serializer.CodeDBError, "Failed to update file metadata", err)
		}
		if len(req.Props.Metadata) > 0 {
			if err := fc.UpsertMetadata(ctx, dedupRes.File, req.Props.Metadata, nil); err != nil {
				return nil, false, serializer.NewError(serializer.CodeDBError, "Failed to upsert file metadata", err)
			}
		}

		maxVersions := versionRetentionMax(ancestor.Owner(), ancestor.Name())
		verDiff, err := fc.CapEntitiesKeeping(ctx, dedupRes.File, ancestor.Owner(), maxVersions, types.EntityTypeVersion, dedupRes.Entity.ID)
		if err != nil {
			return nil, false, serializer.NewError(serializer.CodeDBError, "Failed to cap version entities", err)
		}
		dbTx.AppendStorageDiff(verDiff)

		thumbDiff, err := fc.CapEntities(ctx, dedupRes.File, ancestor.Owner(), 0, types.EntityTypeThumbnail)
		if err != nil {
			return nil, false, serializer.NewError(serializer.CodeDBError, "Failed to cap thumbnail entities", err)
		}
		dbTx.AppendStorageDiff(thumbDiff)
	}

	if err := inventory.CommitWithStorageDiff(ctx, dbTx, f.l, f.userClient); err != nil {
		return nil, false, serializer.NewError(serializer.CodeDBError, "Failed to commit deduplicated upload", err)
	}

	var promoted fs.File
	if reloaded, getErr := f.Get(ctx, req.Props.Uri, WithFileEntities(), WithNotRoot()); getErr == nil {
		promoted = reloaded
	} else {
		promoted = newFile(ancestor, dedupRes.File)
	}

	return &fs.UploadSession{
		Props: &fs.UploadProps{
			Uri:             req.Props.Uri,
			Size:            req.Props.Size,
			LastModified:    req.Props.LastModified,
			UploadSessionID: req.Props.UploadSessionID,
			ExpireAt:        req.Props.ExpireAt,
			EntityType:      req.Props.EntityType,
			Metadata:        req.Props.Metadata,
			ContentSHA256:   normalizedSHA,
		},
		FileID:         dedupRes.File.ID,
		NewFileCreated: !fileExisted,
		EntityID:       dedupRes.Entity.ID,
		UID:            f.user.ID,
		Policy:         policy,
		CallbackSecret: callbackSecret,
		InstantUpload:  true,
		File:           promoted,
	}, true, nil
}
