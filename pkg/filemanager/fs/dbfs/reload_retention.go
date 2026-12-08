//go:build linux && go1.24

package dbfs

import (
	"context"
	"net/url"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/cloudreve/Cloudreve/v4/application/constants"
	"github.com/cloudreve/Cloudreve/v4/ent"
	ententity "github.com/cloudreve/Cloudreve/v4/ent/entity"
	entfile "github.com/cloudreve/Cloudreve/v4/ent/file"
	"github.com/cloudreve/Cloudreve/v4/ent/schema"
	"github.com/cloudreve/Cloudreve/v4/internal/reloadfence"
	"github.com/cloudreve/Cloudreve/v4/internal/reloadobject"
	"github.com/cloudreve/Cloudreve/v4/internal/reloadretention"
	"github.com/cloudreve/Cloudreve/v4/inventory"
	"github.com/cloudreve/Cloudreve/v4/inventory/types"
	"github.com/cloudreve/Cloudreve/v4/pkg/filemanager/fs"
	"github.com/cloudreve/Cloudreve/v4/pkg/filemanager/lock"
	"github.com/cloudreve/Cloudreve/v4/pkg/hashid"
)

const (
	reloadRetirementApplication  = "ext-local-upload-retirement-v1"
	reloadRetirementObserveLimit = 2 * time.Second
)

// retainedReloadRegistration maps only a DBFS-authorized fresh reservation. A
// policy-derived legacy source or anything outside the exact reserved locator
// cannot be adopted retroactively, even if the journal ID is valid.
func retainedReloadRegistration(a ReloadUploadAuthority, storageRoot string) (reloadretention.Registration, reloadobject.Locator, error) {
	b := a.Binding
	loc, err := reloadobject.ForSession(b.SessionID)
	if err != nil || reloadobject.ClassifyResolvedLocalPath(storageRoot, a.Source) != reloadobject.PathReserved ||
		a.Source != filepath.Join(storageRoot, filepath.FromSlash(loc.RelativeKey)) {
		return reloadretention.Registration{}, reloadobject.Locator{}, uploadfence.ErrRefused
	}
	binding, err := b.IdentityHash()
	if err != nil {
		return reloadretention.Registration{}, reloadobject.Locator{}, err
	}
	r := reloadretention.Registration{SessionKey: loc.SessionKey, BindingKey: binding, LocatorKey: loc.KeySHA256,
		OwnerID: b.OwnerID, FileID: b.FileID, EntityID: b.EntityID, PolicyID: b.PolicyID,
		ExpiresUnix: b.ExpiresUnix, TotalBytes: b.TotalBytes, ChunkBytes: b.ChunkBytes}
	return r, loc, r.Validate()
}

// registerRetainedReloadOn adds the lifecycle row to the existing reservation
// transaction, not to a separate root DB connection. The caller must already
// have registered v1 on this tx and must roll back on any returned error.
// No request or account can opt into this by setting SavePath or metadata.
func (f *DBFS) registerRetainedReloadOn(ctx context.Context, a ReloadUploadAuthority, tx *inventory.Tx, storageRoot string) error {
	if ctx == nil || f == nil || f.user == nil || tx == nil || ctx.Value(inventory.TxCtx{}) != tx || !tx.UploadOwnerLocked(f.user.ID) ||
		!exactReloadUploadModels(a, f.user.ID) {
		return uploadfence.ErrRefused
	}
	r, _, err := retainedReloadRegistration(a, storageRoot)
	if err != nil {
		return err
	}
	bound, err := tx.UploadFenceExecutor()
	if err != nil {
		return err
	}
	return reloadretention.InsertRegistrationOn(ctx, bound, r)
}

func exactPositiveID(v int64) (int, bool) {
	n := int(v)
	return n, n > 0 && int64(n) == v
}

// reloadRetirementSession reconstructs the smallest authority input from
// current, bounded DB reads. It never reads Redis or makes an expired upload
// look active. The caller verifies its original binding again after taking the
// independent path and SQL locks. No raw IDs or path enter from a browser.
func (f *DBFS) reloadRetirementSession(ctx context.Context, client *ent.Client, r reloadretention.Registration, locked bool) (*fs.UploadSession, error) {
	fileID, fileOK := exactPositiveID(r.FileID)
	entityID, entityOK := exactPositiveID(r.EntityID)
	policyID, policyOK := exactPositiveID(r.PolicyID)
	if f == nil || f.user == nil || f.hasher == nil || client == nil || int64(f.user.ID) != r.OwnerID ||
		!fileOK || !entityOK || !policyOK || r.Validate() != nil {
		return nil, uploadfence.ErrRefused
	}
	lookup := func(id int, typ types.FileType) (*ent.File, error) {
		q := client.File.Query().Where(entfile.IDEQ(id), entfile.OwnerIDEQ(f.user.ID), entfile.TypeEQ(int(typ)),
			entfile.IsSymbolicEQ(false), entfile.DeletedAtIsNil())
		if locked {
			q.Where(reloadAuthorityCurrent).Unique(false)
		}
		return q.Only(ctx)
	}
	file, err := lookup(fileID, types.FileTypeFile)
	if err != nil || file.FileChildren <= 0 || file.StoragePolicyFiles != policyID || file.Size != 0 || file.PrimaryEntity != 0 {
		return nil, uploadfence.ErrRefused
	}
	q := client.Entity.Query().Where(ententity.IDEQ(entityID), ententity.DeletedAtIsNil())
	if locked {
		q.Where(reloadAuthorityCurrent).Unique(false)
	}
	object, err := q.Only(ctx)
	if err != nil || object.UploadSessionID == nil || object.CreatedBy != f.user.ID || object.StoragePolicyEntities != policyID {
		return nil, uploadfence.ErrRefused
	}
	rawID := object.UploadSessionID.String()
	loc, err := reloadobject.ForSession(rawID)
	if err != nil || loc.SessionKey != r.SessionKey || loc.KeySHA256 != r.LocatorKey {
		return nil, uploadfence.ErrRefused
	}
	parts := []string{file.Name}
	for parent := file.FileChildren; ; {
		folder, err := lookup(parent, types.FileTypeFolder)
		if err != nil {
			return nil, uploadfence.ErrRefused
		}
		if folder.FileChildren == 0 {
			if folder.Name != inventory.RootFolderName {
				return nil, uploadfence.ErrRefused
			}
			break
		}
		if folder.FileChildren < 0 || len(parts) >= reloadAuthorityMaxDepth {
			return nil, uploadfence.ErrRefused
		}
		parts = append(parts, folder.Name)
		parent = folder.FileChildren
	}
	for _, part := range parts {
		if part == "" || part == "." || part == ".." || strings.ContainsAny(part, "/\\\x00") {
			return nil, uploadfence.ErrRefused
		}
	}
	slices.Reverse(parts)
	uri := &fs.URI{U: &url.URL{Scheme: constants.CloudreveScheme, Host: string(constants.FileSystemMy), Path: "/" + strings.Join(parts, "/")}}
	return &fs.UploadSession{UID: f.user.ID, FileID: fileID, EntityID: entityID, NewFileCreated: true, ChunkSize: r.ChunkBytes,
		Policy: &ent.StoragePolicy{ID: policyID, Type: types.PolicyTypeLocal, Settings: &types.PolicySetting{ChunkSize: r.ChunkBytes}},
		Props:  &fs.UploadProps{Uri: uri, SavePath: object.Source, Size: r.TotalBytes, ExpireAt: time.Unix(r.ExpiresUnix, 0), UploadSessionID: rawID}}, nil
}

func (f *DBFS) lockReloadRetirement(canonical string) (func(), error) {
	exact, ok := f.ls.(interface {
		ConfirmExact(time.Time, lock.LockInfo, types.FileType, string) (func(), error)
	})
	uri, err := fs.NewUriFromString(canonical)
	if !ok || err != nil || uri.Path() == "/" {
		return nil, uploadfence.ErrRefused
	}
	ns, target, _ := lockTupleFromUri(uri, f.user, f.hasher)
	now := time.Now()
	tokens, err := f.ls.Create(now, lock.LockDetails{Ns: ns, Root: target, Type: types.FileTypeFile, Duration: time.Minute,
		Owner: lock.Owner{Application: lock.Application{Type: reloadRetirementApplication}}})
	if err != nil {
		return nil, err
	}
	if len(tokens) != 1 || tokens[0] == "" {
		_ = f.ls.Unlock(time.Now(), tokens...)
		return nil, uploadfence.ErrRefused
	}
	release, err := exact.ConfirmExact(time.Now(), lock.LockInfo{Ns: ns, Root: target, Token: tokens}, types.FileTypeFile, reloadRetirementApplication)
	if err != nil || release == nil {
		_ = f.ls.Unlock(time.Now(), tokens...)
		return nil, uploadfence.ErrRefused
	}
	return func() { release(); _ = f.ls.Unlock(time.Now(), tokens...) }, nil
}

// An observer may inspect an exact descriptor after establishing the private
// namespace's writer exclusion. It must not unlink, rename, create, or change
// bytes. An unknown physical observation aborts the entire application tx.
type reloadRetirementObserve func(context.Context, reloadobject.Locator, int64) (reloadretention.PhysicalDisposition, error)

// expireRetainedReload separates the business transaction from the pinned
// worker entry point, so tests can inject an inconclusive disk observation.
// Enable a worker only once normal writers and GC exclude this reserved family. A caller cannot
// use this function's return value as unlink permission: a separate outbox
// read and post-commit authority check are required, including after errors.
func (f *DBFS) expireRetainedReload(ctx context.Context, r reloadretention.Ready, cutoffUnix int64, storageRoot string,
	observe reloadRetirementObserve) error {
	if ctx == nil || ctx.Value(inventory.TxCtx{}) != nil || f == nil || f.user == nil || f.fileClient == nil || f.userClient == nil ||
		f.ls == nil || observe == nil || cutoffUnix <= 0 || cutoffUnix > time.Now().Unix() || r.ExpiresUnix > cutoffUnix ||
		r.Validate() != nil || r.NextIndex < 0 || r.NextIndex > (r.TotalBytes-1)/r.ChunkBytes {
		return uploadfence.ErrRefused
	}
	rootClient := f.fileClient.GetClient()
	before, err := f.reloadRetirementSession(ctx, rootClient, r.Registration, false)
	if err != nil {
		return err
	}
	canonical, _, ok := reloadAuthorityTarget(before.Props.Uri, hashid.EncodeUserID(f.hasher, f.user.ID))
	if !ok {
		return uploadfence.ErrRefused
	}
	release, err := f.lockReloadRetirement(canonical)
	if err != nil {
		return err
	}
	defer release()
	fc, tx, txCtx, err := inventory.WithTx(ctx, f.fileClient)
	if err != nil {
		return err
	}
	submitted := false
	defer func() {
		if !submitted {
			_ = inventory.Rollback(tx)
		}
	}()
	if err := f.lockStorageUsers(txCtx, tx, f.user.ID); err != nil {
		return err
	}
	client := fc.GetClient()
	if client == nil || client == rootClient || !tx.UploadOwnerLocked(f.user.ID) {
		return uploadfence.ErrRefused
	}
	session, err := f.reloadRetirementSession(txCtx, client, r.Registration, true)
	if err != nil {
		return err
	}
	authority, err := f.reloadUploadAuthorityWithWindow(txCtx, client, session, true, cutoffUnix)
	if err != nil || authority.CanonicalTarget != canonical || !exactReloadUploadModels(authority, f.user.ID) {
		return uploadfence.ErrRefused
	}
	reg, loc, err := retainedReloadRegistration(authority, storageRoot)
	if err != nil || reg != r.Registration {
		return uploadfence.ErrRefused
	}
	if err := retainedReloadIndexes(txCtx, client, reg); err != nil {
		return err
	}
	// Keep the independent duplicate check, including trashed rows. The
	// retained runtime verifies the additive source index at admission; the
	// locator lease and ordinary-writer guard exclude reserved-path changes,
	// so MariaDB does not need a FOR UPDATE range lock on this search.
	all := schema.SkipSoftDelete(txCtx)
	sources, err := client.Entity.Query().Where(ententity.SourceEQ(authority.Source)).Select(ententity.FieldID).Limit(2).All(all)
	if err != nil || len(sources) != 1 || sources[0].ID != authority.entityModel.ID {
		return uploadfence.ErrRefused
	}
	primary, err := client.File.Query().Where(entfile.PrimaryEntityEQ(authority.entityModel.ID)).Exist(all)
	if err != nil || primary {
		return uploadfence.ErrRefused
	}
	shared, err := authority.fileModel.QueryShares().Exist(all)
	if err != nil || shared {
		return uploadfence.ErrRefused
	}
	linked, err := authority.fileModel.QueryDirectLinks().Exist(all)
	if err != nil || linked {
		return uploadfence.ErrRefused
	}
	inspect, cancel := context.WithTimeout(txCtx, reloadRetirementObserveLimit)
	physical, err := observe(inspect, loc, r.NextIndex*r.ChunkBytes)
	if err == nil {
		err = inspect.Err()
	}
	cancel()
	if err != nil {
		return err
	}
	executor, err := tx.UploadFenceExecutor()
	if err != nil {
		return err
	}
	if _, err := reloadretention.RetireReadyOn(txCtx, executor, r, cutoffUnix, time.Now().Unix(), physical); err != nil {
		return err
	}
	if err := detachRetainedReloadOn(txCtx, fc, tx, authority, reg); err != nil {
		return err
	}
	// Before submission the defer rolls back. After submission success may
	// be unknown; nobody executes physical actions on this return path.
	submitted = true
	return inventory.CommitWithStorageDiff(txCtx, tx, f.l, f.userClient)
}
