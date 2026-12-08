package dbfs

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net/url"
	"path"
	"strings"
	"time"
	"unicode/utf8"

	"entgo.io/ent/dialect"
	entsql "entgo.io/ent/dialect/sql"
	"github.com/cloudreve/Cloudreve/v4/application/constants"
	"github.com/cloudreve/Cloudreve/v4/ent"
	ententity "github.com/cloudreve/Cloudreve/v4/ent/entity"
	entfile "github.com/cloudreve/Cloudreve/v4/ent/file"
	entgroup "github.com/cloudreve/Cloudreve/v4/ent/group"
	entmetadata "github.com/cloudreve/Cloudreve/v4/ent/metadata"
	entpolicy "github.com/cloudreve/Cloudreve/v4/ent/storagepolicy"
	entuser "github.com/cloudreve/Cloudreve/v4/ent/user"
	"github.com/cloudreve/Cloudreve/v4/internal/reloadfence"
	"github.com/cloudreve/Cloudreve/v4/inventory"
	"github.com/cloudreve/Cloudreve/v4/inventory/types"
	"github.com/cloudreve/Cloudreve/v4/pkg/filemanager/fs"
	"github.com/cloudreve/Cloudreve/v4/pkg/hashid"
)

const (
	reloadAuthorityMaxPath  = 4096
	reloadAuthorityMaxDepth = 64
)

// ReloadUploadAuthority is private application state. In particular Source
// is the resolved database entity's local locator, not a value from HTTP,
// and must never be serialized into a browser receipt or an application log.
type ReloadUploadAuthority struct {
	Binding                            uploadfence.Binding
	OwnerHash, CanonicalTarget, Source string
	fileModel                          *ent.File
	entityModel                        *ent.Entity
}

// ResolveReloadUploadAuthority checks a negotiated placeholder using fresh
// Ent reads, not navigation, user, or policy caches. Call again after the
// writer/checking CAS, before opening the previously bound object on disk.
func (f *DBFS) ResolveReloadUploadAuthority(ctx context.Context, session *fs.UploadSession) (ReloadUploadAuthority, error) {
	if ctx == nil || ctx.Value(inventory.TxCtx{}) != nil || f == nil || f.fileClient == nil {
		return ReloadUploadAuthority{}, uploadfence.ErrRefused
	}
	return f.reloadUploadAuthority(ctx, f.fileClient.GetClient(), session, false)
}

// ResolveReloadUploadAuthorityInTx is for registration or terminal settlement
// within the application's existing path/owner-locked inventory transaction.
// It neither starts a transaction nor falls back to a pooled/root query.
func (f *DBFS) ResolveReloadUploadAuthorityInTx(ctx context.Context, session *fs.UploadSession) (ReloadUploadAuthority, error) {
	if ctx == nil || f == nil || f.user == nil || f.fileClient == nil {
		return ReloadUploadAuthority{}, uploadfence.ErrRefused
	}
	files, tx, err := inventory.RequireUploadReloadTx(ctx, f.fileClient)
	if err != nil || tx == nil || files == nil || !tx.UploadOwnerLocked(f.user.ID) {
		return ReloadUploadAuthority{}, uploadfence.ErrRefused
	}
	client := files.GetClient()
	if client == nil || client == f.fileClient.GetClient() {
		return ReloadUploadAuthority{}, uploadfence.ErrRefused
	}
	return f.reloadUploadAuthority(ctx, client, session, true)
}

// Use current locking reads in the owner-locked transaction on MariaDB.
// SQLite already acquired its writer lock via inventory.LockStorageUsers.
func reloadAuthorityCurrent(s *entsql.Selector) {
	if s.Dialect() != dialect.SQLite {
		s.ForUpdate()
	}
}

func reloadAuthorityTarget(uri *fs.URI, ownerHash string) (string, []string, bool) {
	if uri == nil || uri.U == nil || ownerHash == "" {
		return "", nil, false
	}
	u := uri.U
	if u.Scheme != constants.CloudreveScheme || u.Host != string(constants.FileSystemMy) || u.Opaque != "" ||
		u.ForceQuery || u.RawQuery != "" || u.Fragment != "" || u.RawFragment != "" || u.OmitHost {
		return "", nil, false
	}
	if u.User != nil {
		_, hasPassword := u.User.Password()
		if hasPassword || u.User.Username() != ownerHash {
			return "", nil, false
		}
	}
	if len(u.Path) < 2 || len(u.Path) > reloadAuthorityMaxPath || u.Path[0] != '/' || !utf8.ValidString(u.Path) ||
		strings.ContainsAny(u.Path, "\x00\\") || path.Clean(u.Path) != u.Path {
		return "", nil, false
	}
	escaped := u.EscapedPath()
	parts := strings.Split(u.Path[1:], "/")
	// Reject an encoded separator, not just duplicate decoded slashes. Exact
	// decoded names are checked against the owned DB parent chain below.
	if len(parts) > reloadAuthorityMaxDepth || strings.Count(escaped, "/") != len(parts) ||
		(u.RawPath != "" && u.RawPath != escaped) {
		return "", nil, false
	}
	canonical := (&url.URL{Scheme: constants.CloudreveScheme, Host: string(constants.FileSystemMy), Path: u.Path}).String()
	return canonical, parts, true
}

func reloadAuthorityHash(domain string, payload []byte) string {
	h := sha256.New()
	_, _ = h.Write([]byte(domain))
	_, _ = h.Write([]byte{0})
	_, _ = h.Write(payload)
	return hex.EncodeToString(h.Sum(nil))
}

func reloadAuthorityPolicyHash(policy *ent.StoragePolicy, source string) (string, error) {
	// Bind the admitted local policy version and the exact physical locator to
	// the persistent fence, even if a cached session object were reconstructed.
	// Only this domain-separated digest enters the binding; no raw settings or
	// storage locator are emitted on the wire.
	value, err := json.Marshal(struct {
		ID, NodeID                      int
		Type, DirNameRule, FileNameRule string
		MaxSize                         int64
		UpdatedAt                       time.Time
		Settings                        *types.PolicySetting
		Source                          string
	}{policy.ID, policy.NodeID, policy.Type, policy.DirNameRule, policy.FileNameRule, policy.MaxSize,
		policy.UpdatedAt.UTC(), policy.Settings, source})
	if err != nil {
		return "", uploadfence.ErrRefused
	}
	return reloadAuthorityHash("ext-local-upload-policy-source-v2", value), nil
}

func reloadAuthorityGroupAllows(group *ent.Group, policyID int) bool {
	if group == nil || group.DeletedAt != nil {
		return false
	}
	if !inventory.HasEXTStoragePolicies(group) {
		return group.StoragePolicyID == policyID
	}
	assignments := group.Settings.EXTStoragePolicies
	if inventory.ValidateEXTStoragePolicyAssignments(assignments) != nil {
		return false
	}
	for _, assignment := range assignments {
		if assignment.PolicyID == policyID && assignment.Weight > 0 {
			return true
		}
	}
	return false
}

// ReloadEligibleChunkBytes advertises only the geometry of an active,
// assigned direct-local policy. This does not reserve a file/session; the
// normal checked creation transaction revalidates the same eligibility.
func (f *DBFS) ReloadEligibleChunkBytes(ctx context.Context, policyID int) (int64, error) {
	if f == nil || f.fileClient == nil || f.user == nil || f.user.ID <= 0 || policyID <= 0 || ctx.Value(inventory.TxCtx{}) != nil {
		return 0, uploadfence.ErrRefused
	}
	c := f.fileClient.GetClient()
	owner, err := c.User.Query().Where(entuser.IDEQ(f.user.ID), entuser.DeletedAtIsNil(), entuser.StatusEQ(entuser.StatusActive)).Only(ctx)
	if err != nil || owner.GroupUsers <= 0 {
		return 0, uploadfence.ErrRefused
	}
	group, err := c.Group.Query().Where(entgroup.IDEQ(owner.GroupUsers), entgroup.DeletedAtIsNil()).Only(ctx)
	if err != nil || !reloadAuthorityGroupAllows(group, policyID) {
		return 0, uploadfence.ErrRefused
	}
	policy, err := c.StoragePolicy.Query().Where(entpolicy.IDEQ(policyID), entpolicy.DeletedAtIsNil()).Only(ctx)
	if err != nil || policy.Type != types.PolicyTypeLocal || policy.NodeID != 0 || policy.Settings == nil || policy.Settings.Relay ||
		policy.Settings.ChunkSize <= 0 || policy.Settings.ChunkSize >= (1<<53)-1 {
		return 0, uploadfence.ErrRefused
	}
	return policy.Settings.ChunkSize, nil
}

func (f *DBFS) reloadUploadAuthority(ctx context.Context, c *ent.Client, s *fs.UploadSession, locked bool) (ReloadUploadAuthority, error) {
	return f.reloadUploadAuthorityWithWindow(ctx, c, s, locked, 0)
}

// A positive cutoff is private to the retirement path. HTTP, writer,
// registration and client cancellation keep the ordinary unexpired-only
// window. Do not rewrite the recorded expiry or inject a fake clock.
func reloadAuthorityInWindow(expires, retireThrough int64) bool {
	now := time.Now().Unix()
	if retireThrough == 0 {
		return expires > now
	}
	return retireThrough > 0 && retireThrough <= now && expires > 0 && expires <= retireThrough
}

func (f *DBFS) reloadUploadAuthorityWithWindow(ctx context.Context, c *ent.Client, s *fs.UploadSession, locked bool,
	retireThrough int64) (ReloadUploadAuthority, error) {
	if c == nil || f.user == nil || f.user.ID <= 0 || f.hasher == nil || s == nil || s.Props == nil || s.Policy == nil ||
		s.UID != f.user.ID || !s.NewFileCreated || s.Importing || s.Props.EntityType != nil || s.FileID <= 0 || s.EntityID <= 0 ||
		s.Policy.ID <= 0 || s.Policy.Type != types.PolicyTypeLocal || s.Policy.NodeID != 0 || s.Policy.Settings == nil ||
		s.Policy.Settings.Relay || s.ChunkSize != s.Policy.Settings.ChunkSize ||
		!uploadfence.NegotiatedSessionID(s.Props.UploadSessionID) || !reloadAuthorityInWindow(s.Props.ExpireAt.Unix(), retireThrough) ||
		s.Props.Size <= 0 || s.Props.Size > (1<<53)-1 || s.ChunkSize <= 0 || s.ChunkSize >= s.Props.Size ||
		s.Props.SavePath == "" || len(s.Props.SavePath) > reloadAuthorityMaxPath || !utf8.ValidString(s.Props.SavePath) ||
		strings.IndexByte(s.Props.SavePath, 0) >= 0 {
		return ReloadUploadAuthority{}, uploadfence.ErrRefused
	}
	ownerHash := hashid.EncodeUserID(f.hasher, f.user.ID)
	canonical, parts, ok := reloadAuthorityTarget(s.Props.Uri, ownerHash)
	if !ok {
		return ReloadUploadAuthority{}, uploadfence.ErrRefused
	}

	// Read the authenticated owner and current group/policy directly. Never
	// elect a fresh policy, and never adopt a disabled old policy assignment.
	qOwner := c.User.Query().Where(entuser.IDEQ(f.user.ID), entuser.DeletedAtIsNil(), entuser.StatusEQ(entuser.StatusActive))
	qOwner.Select(entuser.FieldID, entuser.FieldGroupUsers)
	if locked {
		qOwner.Where(reloadAuthorityCurrent).Unique(false)
	}
	owner, err := qOwner.Only(ctx)
	if err != nil || owner.GroupUsers <= 0 {
		return ReloadUploadAuthority{}, uploadfence.ErrRefused
	}
	qGroup := c.Group.Query().Where(entgroup.IDEQ(owner.GroupUsers), entgroup.DeletedAtIsNil())
	if locked {
		qGroup.Where(reloadAuthorityCurrent).Unique(false)
	}
	group, err := qGroup.Only(ctx)
	if err != nil || !reloadAuthorityGroupAllows(group, s.Policy.ID) {
		return ReloadUploadAuthority{}, uploadfence.ErrRefused
	}
	qPolicy := c.StoragePolicy.Query().Where(entpolicy.IDEQ(s.Policy.ID), entpolicy.DeletedAtIsNil())
	if locked {
		qPolicy.Where(reloadAuthorityCurrent).Unique(false)
	}
	policy, err := qPolicy.Only(ctx)
	if err != nil || policy.Type != types.PolicyTypeLocal || policy.NodeID != 0 || policy.Settings == nil || policy.Settings.Relay ||
		policy.Settings.ChunkSize != s.ChunkSize || validateNewFile(parts[len(parts)-1], s.Props.Size, policy) != nil {
		return ReloadUploadAuthority{}, uploadfence.ErrRefused
	}

	lookup := func() *ent.FileQuery {
		q := c.File.Query().Where(entfile.OwnerIDEQ(f.user.ID), entfile.DeletedAtIsNil(), entfile.IsSymbolicEQ(false))
		if locked {
			q.Where(reloadAuthorityCurrent).Unique(false)
		}
		return q
	}
	file, err := lookup().Where(entfile.IDEQ(s.FileID), entfile.TypeEQ(int(types.FileTypeFile))).
		WithEntities(func(q *ent.EntityQuery) {
			q.Where(ententity.DeletedAtIsNil()).Limit(2)
			if locked {
				q.Where(reloadAuthorityCurrent).Unique(false)
			}
		}).Only(ctx)
	if err != nil || file.Name != parts[len(parts)-1] || file.FileChildren <= 0 || file.Size != 0 || file.PrimaryEntity != 0 ||
		file.StoragePolicyFiles != policy.ID {
		return ReloadUploadAuthority{}, uploadfence.ErrRefused
	}
	parent := file.FileChildren
	for i := len(parts) - 2; i >= 0; i-- {
		folder, err := lookup().Where(entfile.IDEQ(parent), entfile.TypeEQ(int(types.FileTypeFolder))).Only(ctx)
		if err != nil || folder.Name != parts[i] || folder.FileChildren <= 0 {
			return ReloadUploadAuthority{}, uploadfence.ErrRefused
		}
		parent = folder.FileChildren
	}
	root, err := lookup().Where(entfile.TypeEQ(int(types.FileTypeFolder)), entfile.FileChildrenIsNil(), entfile.NameEQ(inventory.RootFolderName)).Only(ctx)
	if err != nil || root.ID != parent || root.Name != inventory.RootFolderName {
		return ReloadUploadAuthority{}, uploadfence.ErrRefused
	}

	objects, err := file.Edges.EntitiesOrErr()
	if err != nil || len(objects) != 1 {
		return ReloadUploadAuthority{}, uploadfence.ErrRefused
	}
	object := objects[0]
	if object.ID != s.EntityID || object.CreatedBy != f.user.ID || object.Type != int(types.EntityTypeVersion) ||
		object.ReferenceCount != 1 || object.StoragePolicyEntities != policy.ID || object.Size != s.Props.Size ||
		object.Source != s.Props.SavePath || object.UploadSessionID == nil || object.UploadSessionID.String() != s.Props.UploadSessionID ||
		object.RecycleOptions != nil {
		return ReloadUploadAuthority{}, uploadfence.ErrRefused
	}
	qLinks := c.Entity.QueryFile(object)
	if locked {
		qLinks.Where(reloadAuthorityCurrent).Unique(false)
	}
	linked, err := qLinks.Only(ctx)
	if err != nil || linked.ID != file.ID || linked.OwnerID != f.user.ID || linked.FileChildren != file.FileChildren ||
		linked.Name != file.Name || linked.PrimaryEntity != 0 || linked.Size != 0 || linked.IsSymbolic || linked.DeletedAt != nil {
		return ReloadUploadAuthority{}, uploadfence.ErrRefused
	}
	qMarker := c.Metadata.Query().Where(entmetadata.FileIDEQ(file.ID), entmetadata.NameEQ(MetadataUploadSessionID), entmetadata.DeletedAtIsNil())
	if locked {
		qMarker.Where(reloadAuthorityCurrent).Unique(false)
	}
	marker, err := qMarker.Only(ctx)
	if err != nil || !marker.IsPublic || marker.Name != MetadataUploadSessionID || marker.Value != s.Props.UploadSessionID ||
		!reloadAuthorityInWindow(s.Props.ExpireAt.Unix(), retireThrough) || ctx.Err() != nil {
		return ReloadUploadAuthority{}, uploadfence.ErrRefused
	}
	policyHash, err := reloadAuthorityPolicyHash(policy, object.Source)
	if err != nil {
		return ReloadUploadAuthority{}, err
	}
	binding := uploadfence.Binding{
		SessionID: s.Props.UploadSessionID, TargetHash: reloadAuthorityHash("ext-local-upload-target-v2", []byte(ownerHash+"\x00"+canonical)),
		PolicyHash: policyHash, OwnerID: int64(f.user.ID), FileID: int64(file.ID), EntityID: int64(object.ID), PolicyID: int64(policy.ID),
		TotalBytes: object.Size, ChunkBytes: s.ChunkSize, ExpiresUnix: s.Props.ExpireAt.Unix(),
	}
	if _, err := binding.IdentityHash(); err != nil {
		return ReloadUploadAuthority{}, err
	}
	return ReloadUploadAuthority{Binding: binding, OwnerHash: ownerHash, CanonicalTarget: canonical, Source: object.Source,
		fileModel: file, entityModel: object}, nil
}
