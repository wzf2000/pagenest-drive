//go:build linux && go1.24

package manager

import (
	"context"
	"database/sql"
	"errors"
	"os"
	"path/filepath"
	"sync/atomic"

	entsql "entgo.io/ent/dialect/sql"
	"github.com/cloudreve/Cloudreve/v4/ent"
	ententity "github.com/cloudreve/Cloudreve/v4/ent/entity"
	entfile "github.com/cloudreve/Cloudreve/v4/ent/file"
	"github.com/cloudreve/Cloudreve/v4/ent/schema"
	entuser "github.com/cloudreve/Cloudreve/v4/ent/user"
	"github.com/cloudreve/Cloudreve/v4/internal/reloadobject"
	"github.com/cloudreve/Cloudreve/v4/internal/reloadretention"
	"github.com/cloudreve/Cloudreve/v4/inventory"
	"github.com/cloudreve/Cloudreve/v4/inventory/types"
	"github.com/cloudreve/Cloudreve/v4/pkg/filemanager/driver"
	"github.com/cloudreve/Cloudreve/v4/pkg/filemanager/driver/local"
	"github.com/cloudreve/Cloudreve/v4/pkg/filemanager/fs"
)

// ReloadCommittedReadLease is supplied by the trusted lifecycle composition.
// It excludes writes, last-reference detachment, and retirement for the exact
// locator for the full synchronous invocation of run (exactly once). Merely
// calling run, holding an unrelated lock, or granting authority by request
// context values is not a valid lease. No lease survives the returned FD.
type ReloadCommittedReadLease func(ctx context.Context, loc reloadobject.Locator, run func(context.Context) error) error

// ReloadCommittedReadAuthority is separate from the stock signed/normal
// authorizer. It is deliberately not installed by this source overlay.
type ReloadCommittedReadAuthority struct {
	db          *ent.Client
	storage     *reloadobject.StorageRoot
	storagePath string
	lease       ReloadCommittedReadLease
	closed      atomic.Bool
}

var reloadReadAuthority atomic.Pointer[ReloadCommittedReadAuthority]

// NewReloadCommittedReadAuthority opens the already provisioned descriptor
// root at the same exact path used for DB source comparison. The identity is
// mandatory: a caller cannot point the verified descriptor at a second root.
func NewReloadCommittedReadAuthority(db *ent.Client, storagePath string, expected reloadobject.StorageIdentity,
	withReadLease ReloadCommittedReadLease) (*ReloadCommittedReadAuthority, error) {
	if db == nil || withReadLease == nil || expected.RootInode == 0 || expected.NamespaceInode == 0 ||
		expected.RootInode == expected.NamespaceInode || !filepath.IsAbs(storagePath) || filepath.Clean(storagePath) != storagePath ||
		storagePath == string(filepath.Separator) {
		return nil, fs.ErrEntityNotExist
	}
	storage, err := reloadobject.OpenStorageRoot(storagePath, expected)
	if err != nil {
		return nil, err
	}
	return &ReloadCommittedReadAuthority{db: db, storage: storage, storagePath: storagePath, lease: withReadLease}, nil
}

// InstallReloadCommittedReadAuthority is explicit startup composition only;
// it cannot replace another in-use authority and requires the local guard.
func InstallReloadCommittedReadAuthority(a *ReloadCommittedReadAuthority) error {
	if a == nil || a.db == nil || a.storage == nil || a.lease == nil || a.closed.Load() || !local.ReloadLocalIsolationActive() ||
		!reloadReadAuthority.CompareAndSwap(nil, a) {
		return fs.ErrEntityNotExist
	}
	if a.closed.Load() {
		reloadReadAuthority.CompareAndSwap(a, nil)
		return fs.ErrEntityNotExist
	}
	return nil
}

// Close safely disables new opens before retiring the held root descriptors.
// An HTTP response with a previously admitted content FD keeps its ordinary
// independent file lease until EntitySource.Close.
func (a *ReloadCommittedReadAuthority) Close() error {
	if a == nil || a.storage == nil {
		return fs.ErrEntityNotExist
	}
	a.closed.Store(true)
	reloadReadAuthority.CompareAndSwap(a, nil)
	return a.storage.Close()
}

func retainedReadSource(root string, reg reloadretention.Registration, src string) (reloadobject.Locator, error) {
	loc, err := reloadobject.ForSessionKey(reg.SessionKey)
	if err != nil || reg.Validate() != nil || loc.KeySHA256 != reg.LocatorKey ||
		reloadobject.ClassifyResolvedLocalPath(root, src) != reloadobject.PathReserved ||
		src != filepath.Join(root, filepath.FromSlash(loc.RelativeKey)) {
		return reloadobject.Locator{}, fs.ErrEntityNotExist
	}
	return loc, nil
}

func retainedReadEntity(reg reloadretention.Registration, obj *ent.Entity, exactSource string) bool {
	return obj != nil && int64(obj.ID) == reg.EntityID && obj.DeletedAt == nil && obj.UploadSessionID == nil &&
		obj.ReferenceCount > 0 && obj.Type == int(types.EntityTypeVersion) && (int64(obj.CreatedBy) == reg.OwnerID || obj.CreatedBy == 0) &&
		int64(obj.StoragePolicyEntities) == reg.PolicyID && obj.Size == reg.TotalBytes && obj.Source == exactSource
}

// A live attachment may use the selected entity as its current or historical
// version. An ID in primary_entity is not an edge: prove that the primary
// itself is also a live, complete version attached to this same file, and
// that its size agrees with the logical file. Use a correlated existence
// predicate instead of retaining or arbitrarily limiting the set of copies.
func retainedReadAttachmentPrimary(file *entsql.Selector) {
	primaryID, fileSize := file.C(entfile.FieldPrimaryEntity), file.C(entfile.FieldSize)
	entfile.HasEntitiesWith(ententity.DeletedAtIsNil(), ententity.ReferenceCountGT(0), ententity.UploadSessionIDIsNil(),
		ententity.TypeEQ(int(types.EntityTypeVersion)), func(primary *entsql.Selector) {
			primary.Where(entsql.ColumnsEQ(primary.C(ententity.FieldID), primaryID)).
				Where(entsql.ColumnsEQ(primary.C(ententity.FieldSize), fileSize))
		})(file)
}

func (a *ReloadCommittedReadAuthority) verifyAssociation(ctx context.Context, reg reloadretention.Registration, source string) error {
	ownerID, entityID, policyID := int(reg.OwnerID), int(reg.EntityID), int(reg.PolicyID)
	if reg.Validate() != nil || int64(ownerID) != reg.OwnerID || int64(entityID) != reg.EntityID || int64(policyID) != reg.PolicyID {
		return fs.ErrEntityNotExist
	}
	obj, err := a.db.Entity.Query().Where(ententity.IDEQ(entityID), ententity.DeletedAtIsNil(),
		ententity.Or(ententity.CreatedByEQ(ownerID), ententity.CreatedByIsNil())).Only(ctx)
	if err != nil || !retainedReadEntity(reg, obj, source) {
		return fs.ErrEntityNotExist
	}
	if obj.CreatedBy == 0 {
		// The optional creator FK is NULLed by a hard deletion of the
		// original account. It is never replaced by the copy's owner. Refuse
		// premature NULL (including while an original row is only soft-deleted).
		exists, err := a.db.User.Query().Where(entuser.IDEQ(ownerID)).Exist(schema.SkipSoftDelete(ctx))
		if err != nil || exists {
			return fs.ErrEntityNotExist
		}
	}
	// A stock copy attaches the same entity to a new file, possibly owned
	// by a different user. FileID/OwnerID in the durable registration prove
	// upload provenance, not access to whatever logical copy now exists.
	// The caller's original signed/normal resolver remains the authorizer.
	exists, err := a.db.File.Query().Where(entfile.DeletedAtIsNil(), entfile.TypeEQ(int(types.FileTypeFile)),
		entfile.IsSymbolicEQ(false), entfile.SizeGTE(0), entfile.PrimaryEntityGT(0), entfile.StoragePolicyFilesEQ(policyID),
		entfile.HasOwnerWith(entuser.DeletedAtIsNil()), entfile.HasParentWith(entfile.DeletedAtIsNil(), entfile.TypeEQ(int(types.FileTypeFolder))),
		entfile.HasEntitiesWith(ententity.IDEQ(entityID), ententity.DeletedAtIsNil()), retainedReadAttachmentPrimary).Exist(ctx)
	if err != nil || !exists {
		return fs.ErrEntityNotExist
	}
	return nil
}

func (a *ReloadCommittedReadAuthority) open(ctx context.Context, reg reloadretention.Registration,
	loc reloadobject.Locator, source string) (*os.File, error) {
	if a == nil || ctx == nil || ctx.Err() != nil || a.closed.Load() || reloadReadAuthority.Load() != a || !local.ReloadLocalIsolationActive() {
		return nil, fs.ErrEntityNotExist
	}
	var fd *os.File
	defer func() {
		if fd != nil {
			_ = fd.Close()
		}
	}()
	called, proved, violated := false, false, false
	leaseErr := a.lease(ctx, loc, func(held context.Context) error {
		if called || held == nil || held.Err() != nil || ctx.Err() != nil || held.Value(inventory.TxCtx{}) != nil {
			violated = true
			return fs.ErrEntityNotExist
		}
		called = true
		// Read an independent committed proof under exclusion, never a retained
		// discovery row, an upload cache entry, or request-supplied identifiers.
		if err := reloadretention.ReadCommittedRegistration(held, a.db, reg); err != nil {
			return fs.ErrEntityNotExist
		}
		if err := a.verifyAssociation(held, reg, source); err != nil {
			return err
		}
		var err error
		fd, err = a.storage.OpenCommitted(held, loc, reg.TotalBytes)
		if err != nil || fd == nil || held.Err() != nil || ctx.Err() != nil {
			return fs.ErrEntityNotExist
		}
		proved = true
		return nil
	})
	if leaseErr != nil || !proved || violated || fd == nil || ctx.Err() != nil || a.closed.Load() ||
		reloadReadAuthority.Load() != a || !local.ReloadLocalIsolationActive() {
		return nil, fs.ErrEntityNotExist
	}
	result := fd
	fd = nil
	return result, nil
}

func (m *manager) withReloadCommittedRead(ctx context.Context, e fs.Entity, policy *ent.StoragePolicy,
	handler driver.Handler) (driver.Handler, error) {
	d, isLocal := handler.(*local.Driver)
	if !isLocal || !local.ReloadLocalIsolationActive() {
		return handler, nil
	}
	if ctx == nil || ctx.Value(inventory.TxCtx{}) != nil || e == nil || policy == nil || d == nil {
		return nil, fs.ErrEntityNotExist
	}
	if e.ID() == 0 && e.Source() == "" {
		// Preserve the stock virtual empty-file source. It has no real path.
		return handler, nil
	}
	a := reloadReadAuthority.Load()
	if a == nil || m == nil || m.dep == nil || a.db != m.dep.DBClient() || e.ID() <= 0 {
		return nil, fs.ErrEntityNotExist
	}
	reg, err := reloadretention.LookupRegistrationByEntity(ctx, a.db, int64(e.ID()))
	if errors.Is(err, sql.ErrNoRows) {
		// The stock driver still enforces the namespace guard on *all* raw
		// paths; this additional exact test handles already absolute sources.
		if reloadobject.ClassifyResolvedLocalPath(a.storagePath, e.Source()) == reloadobject.PathReserved {
			return nil, fs.ErrEntityNotExist
		}
		return handler, nil
	}
	source := e.Source()
	if err != nil || policy.Type != types.PolicyTypeLocal || int64(policy.ID) != reg.PolicyID || policy.NodeID != 0 ||
		!retainedReadEntity(reg, e.Model(), source) {
		return nil, fs.ErrEntityNotExist
	}
	loc, err := retainedReadSource(a.storagePath, reg, source)
	if err != nil {
		return nil, fs.ErrEntityNotExist
	}
	// Selection is not a lease. Still, don't publish an EntitySource whose
	// committed journal or all current file attachments are already missing.
	if reloadretention.ReadCommittedRegistration(ctx, a.db, reg) != nil ||
		a.verifyAssociation(ctx, reg, source) != nil {
		return nil, fs.ErrEntityNotExist
	}
	// Use the stock EntitySource for MIME, logical Content-Disposition,
	// cache/preconditions and Range. It may reopen on a seek; every new FD
	// must pass the same proof. This is not a LocalPath/thumbnail bridge.
	bound, err := d.WithReloadCommittedRead(source, func(readCtx context.Context) (*os.File, error) {
		return a.open(readCtx, reg, loc, source)
	})
	if err != nil || bound == nil {
		return nil, fs.ErrEntityNotExist
	}
	return bound, nil
}
