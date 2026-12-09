package dbfs

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/wzf2000/pagenest-drive/application/constants"
	"github.com/wzf2000/pagenest-drive/ent"
	"github.com/wzf2000/pagenest-drive/ent/user"
	"github.com/wzf2000/pagenest-drive/inventory"
	"github.com/wzf2000/pagenest-drive/inventory/types"
	"github.com/wzf2000/pagenest-drive/pkg/boolset"
	"github.com/wzf2000/pagenest-drive/pkg/cache"
	"github.com/wzf2000/pagenest-drive/pkg/filemanager/fs"
	"github.com/wzf2000/pagenest-drive/pkg/hashid"
	"github.com/wzf2000/pagenest-drive/pkg/logging"
	"github.com/wzf2000/pagenest-drive/pkg/serializer"
	"github.com/wzf2000/pagenest-drive/pkg/setting"
)

var (
	ErrShareNotFound = serializer.NewError(serializer.CodeNotFound, "Shared file does not exist", nil)
	ErrNotPurchased  = serializer.NewError(serializer.CodePurchaseRequired, "You need to purchased this share", nil)
)

const (
	PurchaseTicketHeader = constants.CrHeaderPrefix + "Purchase-Ticket"
)

// PreviewOnlyCtxKey marks an entity URL request as an inline preview (download=false, redirect=false)
// so burn-after-reading links can still be viewed before download consumption.
type PreviewOnlyCtxKey struct{}

// WithPreviewOnly annotates ctx with preview-only intent.
func WithPreviewOnly(ctx context.Context, previewOnly bool) context.Context {
	return context.WithValue(ctx, PreviewOnlyCtxKey{}, previewOnly)
}

// IsPreviewOnly returns true if ctx explicitly marks a preview-only read.
func IsPreviewOnly(ctx context.Context) bool {
	v, _ := ctx.Value(PreviewOnlyCtxKey{}).(bool)
	return v
}

// ArchiveAuthorizedShareIDsCtxKey carries the set of Share IDs whose burn/download allowance
// was already atomically claimed by an active archive download stream.
type ArchiveAuthorizedShareIDsCtxKey struct{}

// WithArchiveAuthorizedShareIDs marks the given numeric share IDs as already consumed for this archive stream.
func WithArchiveAuthorizedShareIDs(ctx context.Context, ids map[int]struct{}) context.Context {
	return context.WithValue(ctx, ArchiveAuthorizedShareIDsCtxKey{}, ids)
}

// IsArchiveAuthorizedShare returns true if shareID was pre-consumed for the current archive stream.
func IsArchiveAuthorizedShare(ctx context.Context, shareID int) bool {
	m, _ := ctx.Value(ArchiveAuthorizedShareIDsCtxKey{}).(map[int]struct{})
	if len(m) == 0 {
		return false
	}
	_, ok := m[shareID]
	return ok
}

var shareNavigatorCapability = &boolset.BooleanSet{}

// NewShareNavigator creates a navigator for user's "shared" file system.
func NewShareNavigator(u *ent.User, fileClient inventory.FileClient, shareClient inventory.ShareClient,
	l logging.Logger, config *setting.DBFS, hasher hashid.Encoder) Navigator {
	n := &shareNavigator{
		user:        u,
		l:           l,
		fileClient:  fileClient,
		shareClient: shareClient,
		config:      config,
	}
	n.baseNavigator = newBaseNavigator(fileClient, defaultFilter, u, hasher, config)
	return n
}

type (
	shareNavigator struct {
		l           logging.Logger
		user        *ent.User
		fileClient  inventory.FileClient
		shareClient inventory.ShareClient
		config      *setting.DBFS

		*baseNavigator
		shareRoot       *File
		singleFileShare bool
		ownerRoot       *File
		share           *ent.Share
		owner           *ent.User
		disableRecycle  bool
		persist         func()
	}

	shareNavigatorState struct {
		ShareRoot       *File
		OwnerRoot       *File
		SingleFileShare bool
		Share           *ent.Share
		Owner           *ent.User
	}
)

func (n *shareNavigator) PersistState(kv cache.Driver, key string) {
	n.disableRecycle = true
	n.persist = func() {
		kv.Set(key, shareNavigatorState{
			ShareRoot:       n.shareRoot,
			OwnerRoot:       n.ownerRoot,
			SingleFileShare: n.singleFileShare,
			Share:           n.share,
			Owner:           n.owner,
		}, ContextHintTTL)
	}
}

func (n *shareNavigator) RestoreState(s State) error {
	n.disableRecycle = true
	if state, ok := s.(shareNavigatorState); ok {
		n.shareRoot = state.ShareRoot
		n.ownerRoot = state.OwnerRoot
		n.singleFileShare = state.SingleFileShare
		n.share = state.Share
		n.owner = state.Owner
		return nil
	}

	return fmt.Errorf("invalid state type: %T", s)
}

func (n *shareNavigator) Recycle() {
	if n.persist != nil {
		n.persist()
		n.persist = nil
	}

	if !n.disableRecycle {
		if n.ownerRoot != nil {
			n.ownerRoot.Recycle()
		}
		if n.shareRoot != nil && (n.ownerRoot == nil || n.singleFileShare) {
			n.shareRoot.Recycle()
		}
	}
}

func (n *shareNavigator) Root(ctx context.Context, path *fs.URI) (*File, error) {
	ctx = context.WithValue(ctx, inventory.LoadShareUser{}, true)
	ctx = context.WithValue(ctx, inventory.LoadUserGroup{}, true)
	ctx = context.WithValue(ctx, inventory.LoadShareFile{}, true)
	client := inventory.WithCurrentTx(ctx, n.shareClient)
	share, err := client.GetByHashID(ctx, path.ID(hashid.EncodeUserID(n.hasher, n.user.ID)))
	if err != nil {
		return nil, ErrShareNotFound.WithError(err)
	}

	if err := inventory.IsValidShare(share); err != nil {
		allowedConsumedArchive := errors.Is(err, inventory.ErrShareLinkExpired) &&
			IsArchiveAuthorizedShare(ctx, share.ID) &&
			(share.Expires == nil || !share.Expires.Before(time.Now())) &&
			share.Edges.User != nil && share.Edges.User.Status == user.StatusActive &&
			share.Edges.File != nil && share.Edges.File.FileChildren != 0 && share.Edges.File.OwnerID == share.Edges.User.ID
		if !allowedConsumedArchive {
			return nil, ErrShareNotFound.WithError(err)
		}
	}
	if n.share != nil && n.share.ID != share.ID {
		return nil, ErrShareNotFound
	}
	if err := inventory.CheckEXTShareAccess(ctx, client.GetClient(), share, n.user); err != nil {
		return nil, ErrShareNotFound
	}

	n.owner = share.Edges.User

	// Check password
	if share.Password != "" && share.Password != path.Password() {
		return nil, ErrShareIncorrectPassword
	}

	// Share permission setting should overwrite root folder's permission
	n.shareRoot = newFile(nil, share.Edges.File)

	// Find the user side root of the file.
	ownerRoot, err := n.findRoot(ctx, n.shareRoot)
	if err != nil {
		return nil, err
	}

	n.singleFileShare = n.shareRoot.Type() == types.FileTypeFile
	if n.singleFileShare {
		// The single-file screen needs a virtual folder, not the real parent.
		// Keep the owner's physical path privately for locking/address mapping,
		// but never expose the parent's identity, metadata, timestamps or view.
		ownerRoot.Path[pathIndexRoot] = newMyIDUri(hashid.EncodeUserID(n.hasher, n.owner.ID))
		parentPath := n.shareRoot.Parent.Uri(true)
		n.shareRoot = newFile(nil, &ent.File{Type: int(types.FileTypeFolder), OwnerID: n.owner.ID})
		n.shareRoot.Path[pathIndexRoot] = parentPath
	}

	n.shareRoot.Path[pathIndexUser] = path.Root()
	n.shareRoot.OwnerModel = n.owner
	n.shareRoot.IsUserRoot = true
	n.shareRoot.disableView = (share.Props == nil || !share.Props.ShareView) && n.user.ID != n.owner.ID
	if n.singleFileShare {
		// No persisted view exists for the synthetic ID-0 folder.
		n.shareRoot.disableView = true
	}
	n.shareRoot.CapabilitiesBs = n.Capabilities(false).Capability

	// Check if any ancestors is deleted
	if ownerRoot.Name() != inventory.RootFolderName {
		return nil, ErrShareNotFound
	}

	if n.user.ID != n.owner.ID && !n.user.Edges.Group.Permissions.Enabled(int(types.GroupPermissionShareDownload)) {
		return nil, serializer.NewError(
			serializer.CodeNoPermissionErr,
			fmt.Sprintf("You don't have permission to access share links"),
			err,
		)
	}

	n.ownerRoot = ownerRoot
	n.ownerRoot.Path[pathIndexRoot] = newMyIDUri(hashid.EncodeUserID(n.hasher, n.owner.ID))
	n.share = share
	return n.shareRoot, nil
}

func (n *shareNavigator) To(ctx context.Context, path *fs.URI) (*File, error) {
	// A context hint is a navigation optimization, never an authorization
	// snapshot. Reload password/expiry/count/principal and source on every use.
	if _, err := n.Root(ctx, path); err != nil {
		return nil, err
	}

	current, lastAncestor := n.shareRoot, n.shareRoot
	elements := path.Elements()

	// The virtual parent only preserves the single-file listing UX. It is not
	// permission to walk its real siblings or any multi-segment descendant.
	if n.singleFileShare && len(elements) > 0 {
		if len(elements) != 1 {
			return nil, fs.ErrPathNotExist
		}
		file, err := n.latestSharedSingleFile(ctx)
		if err != nil {
			return nil, err
		}

		if len(elements) == 1 && file.Name() != elements[0] {
			return nil, fs.ErrPathNotExist
		}

		return file, nil
	}

	var err error
	for index, element := range elements {
		lastAncestor = current
		current, err = n.walkNext(ctx, current, element, index == len(elements)-1)
		if err != nil {
			return lastAncestor, fmt.Errorf("failed to walk into %q: %w", element, err)
		}
	}

	return current, nil
}

func (n *shareNavigator) walkNext(ctx context.Context, root *File, next string, isLeaf bool) (*File, error) {
	nextFile, err := n.baseNavigator.walkNext(ctx, root, next, isLeaf)
	if err != nil {
		return nil, err
	}

	return nextFile, nil
}

func (n *shareNavigator) Children(ctx context.Context, parent *File, args *ListArgs) (*ListResult, error) {
	if parent == nil || parent.Uri(false) == nil {
		return nil, fs.ErrPathNotExist
	}
	fresh, err := n.To(ctx, parent.Uri(false))
	if err != nil || fresh.ID() != parent.ID() {
		return nil, fs.ErrPathNotExist.WithError(err)
	}
	if n.singleFileShare {
		file, err := n.latestSharedSingleFile(ctx)
		if err != nil {
			return nil, err
		}

		return &ListResult{
			Files:          []*File{file},
			Pagination:     &inventory.PaginationResults{},
			SingleFileView: true,
		}, nil
	}

	return n.baseNavigator.children(ctx, fresh, args)
}

func (n *shareNavigator) latestSharedSingleFile(ctx context.Context) (*File, error) {
	if n.singleFileShare {
		file, err := n.fileClient.GetByID(ctx, n.share.Edges.File.ID)
		if err != nil {
			return nil, err
		}

		f := newFile(n.shareRoot, file)
		f.OwnerModel = n.shareRoot.OwnerModel

		return f, nil
	}

	return nil, fs.ErrPathNotExist
}

func (n *shareNavigator) Capabilities(isSearching bool) *fs.NavigatorProps {
	res := &fs.NavigatorProps{
		Capability:            shareNavigatorCapability,
		OrderDirectionOptions: fullOrderDirectionOption,
		OrderByOptions:        fullOrderByOption,
		MaxPageSize:           n.config.MaxPageSize,
	}

	if isSearching {
		res.OrderByOptions = nil
		res.OrderDirectionOptions = nil
	}

	return res
}

func (n *shareNavigator) FollowTx(ctx context.Context) (func(), error) {
	if _, ok := ctx.Value(inventory.TxCtx{}).(*inventory.Tx); !ok {
		return nil, fmt.Errorf("navigator: no inherited transaction found in context")
	}
	newFileClient, _, _, err := inventory.WithTx(ctx, n.fileClient)
	if err != nil {
		return nil, err
	}

	newSharClient, _, _, err := inventory.WithTx(ctx, n.shareClient)

	oldFileClient, oldShareClient := n.fileClient, n.shareClient
	revert := func() {
		n.fileClient = oldFileClient
		n.shareClient = oldShareClient
		n.baseNavigator.fileClient = oldFileClient
	}

	n.fileClient = newFileClient
	n.shareClient = newSharClient
	n.baseNavigator.fileClient = newFileClient
	return revert, nil
}

func (n *shareNavigator) ExecuteHook(ctx context.Context, hookType fs.HookType, file *File) error {
	switch hookType {
	case fs.HookTypeBeforeDownload:
		if file == nil || file.Uri(false) == nil {
			return ErrShareNotFound
		}
		fresh, err := n.To(ctx, file.Uri(false))
		if err != nil || fresh.ID() != file.ID() || (n.singleFileShare && file.ID() != n.share.Edges.File.ID) {
			return ErrShareNotFound
		}
		if n.share != nil && n.share.Props != nil && n.share.Props.BurnAfterReading {
			if IsPreviewOnly(ctx) {
				return nil
			}
			err := inventory.WithCurrentTx(ctx, n.shareClient).ConsumeBurnDownload(ctx, n.share)
			if errors.Is(err, inventory.ErrShareLinkExpired) {
				return ErrShareNotFound.WithError(err)
			}
			return err
		}
		if n.singleFileShare {
			err := inventory.WithCurrentTx(ctx, n.shareClient).Downloaded(ctx, n.share)
			if errors.Is(err, inventory.ErrShareLinkExpired) {
				return ErrShareNotFound.WithError(err)
			}
			return err
		}
	}
	return nil
}

func (n *shareNavigator) Walk(ctx context.Context, levelFiles []*File, limit, depth int, f WalkFunc) error {
	if n.shareRoot == nil || n.shareRoot.Uri(false) == nil {
		return ErrShareNotFound
	}
	if _, err := n.Root(ctx, n.shareRoot.Uri(false).Root()); err != nil {
		return err
	}
	fresh := make([]*File, 0, len(levelFiles))
	for _, candidate := range levelFiles {
		if candidate == nil || candidate.Uri(false) == nil {
			return ErrShareNotFound
		}
		resolved, err := n.To(ctx, candidate.Uri(false))
		if err != nil || resolved.ID() != candidate.ID() {
			return ErrShareNotFound
		}
		if n.singleFileShare {
			if candidate.ID() != n.shareRoot.ID() && candidate.ID() != n.share.Edges.File.ID {
				return ErrShareNotFound
			}
			resolved, err = n.latestSharedSingleFile(ctx)
			if err != nil {
				return err
			}
		}
		fresh = append(fresh, resolved)
	}
	if n.singleFileShare {
		if len(fresh) == 0 {
			return nil
		}
		if limit < 1 {
			return ErrFileCountLimitedReached
		}
		return f(fresh[:1], 0)
	}
	return n.baseNavigator.walk(ctx, fresh, limit, depth, f)
}

func (n *shareNavigator) GetView(ctx context.Context, file *File) *types.ExplorerView {
	return file.View()
}
