package dbfs

import (
	"context"
	"fmt"

	"github.com/wzf2000/pagenest-drive/application/constants"
	"github.com/wzf2000/pagenest-drive/ent"
	"github.com/wzf2000/pagenest-drive/inventory"
	"github.com/wzf2000/pagenest-drive/inventory/types"
	"github.com/wzf2000/pagenest-drive/pkg/boolset"
	"github.com/wzf2000/pagenest-drive/pkg/cache"
	"github.com/wzf2000/pagenest-drive/pkg/filemanager/fs"
	"github.com/wzf2000/pagenest-drive/pkg/hashid"
	"github.com/wzf2000/pagenest-drive/pkg/logging"
	"github.com/wzf2000/pagenest-drive/pkg/setting"
)

var sharedWithMeNavigatorCapability = &boolset.BooleanSet{}

// NewSharedWithMeNavigator creates a navigator for user's "shared with me" file system.
func NewSharedWithMeNavigator(u *ent.User, fileClient inventory.FileClient, l logging.Logger,
	config *setting.DBFS, hasher hashid.Encoder) Navigator {
	n := &sharedWithMeNavigator{
		user:       u,
		l:          l,
		fileClient: fileClient,
		config:     config,
		hasher:     hasher,
	}
	n.baseNavigator = newBaseNavigator(fileClient, defaultFilter, u, hasher, config)
	return n
}

type sharedWithMeNavigator struct {
	l          logging.Logger
	user       *ent.User
	fileClient inventory.FileClient
	config     *setting.DBFS
	hasher     hashid.Encoder

	root         *File
	recycleRoots []*File
	*baseNavigator
}

func (t *sharedWithMeNavigator) Recycle() {
	if t.root != nil {
		t.root.Recycle()
		t.root = nil
	}
	for _, root := range t.recycleRoots {
		root.Recycle()
	}
	t.recycleRoots = nil
}

func (n *sharedWithMeNavigator) PersistState(kv cache.Driver, key string) {
}

func (n *sharedWithMeNavigator) RestoreState(s State) error {
	return nil
}

func (t *sharedWithMeNavigator) To(ctx context.Context, path *fs.URI) (*File, error) {
	// Anonymous user does not have a trash folder.
	if inventory.IsAnonymousUser(t.user) {
		return nil, ErrLoginRequired
	}

	elements := path.Elements()
	canonical := path.U.Path == "" || path.U.Path == "/"
	if len(elements) == 1 {
		canonical = path.U.Path == "/"+elements[0]
	}
	if !canonical || path.U.User != nil || path.U.Fragment != "" || (len(elements) > 0 && path.U.RawQuery != "") || len(elements) > 1 {
		// Existing 4.3 output uses /<file-id>, not a user/owner URI. No nested
		// address may turn this flat bookmark index into a source navigator.
		return nil, fs.ErrPathNotExist.WithError(fmt.Errorf("invalid Path %q", path))
	}
	if len(elements) == 1 {
		id, err := t.hasher.Decode(elements[0], hashid.FileID)
		if err != nil {
			return nil, fs.ErrPathNotExist
		}
		model, err := t.fileClient.GetByID(ctx, id)
		if err != nil || model.OwnerID != t.user.ID || !model.IsSymbolic || model.FileChildren == 0 || model.DeletedAt != nil {
			return nil, fs.ErrPathNotExist
		}
		if err := t.fileClient.QueryMetadata(ctx, model); err != nil {
			return nil, err
		}
		entry := newFile(nil, model)
		redirect, found := entry.Metadata()[MetadataSharedRedirect]
		target, parseErr := fs.NewUriFromString(redirect)
		if !found || parseErr != nil || target.FileSystem() != constants.FileSystemShare {
			entry.Recycle()
			return nil, fs.ErrPathNotExist
		}
		root, err := t.baseNavigator.findRoot(ctx, entry)
		if err != nil || root.Name() != inventory.RootFolderName || root.OwnerID() != t.user.ID {
			entry.Root().Recycle()
			return nil, fs.ErrPathNotExist
		}
		// The source is not followed here. Delete/soft-delete operate only on
		// this user's symbolic entry and use its real my path for locking.
		root.Path[pathIndexRoot] = newMyUri()
		root.Path[pathIndexUser] = newSharedWithMeUri("")
		root.OwnerModel, root.IsUserRoot = t.user, true
		for current := entry; current != nil; current = current.Parent {
			current.CapabilitiesBs = t.Capabilities(false).Capability
		}
		entry.Path[pathIndexUser] = newSharedWithMeUri(elements[0])
		t.recycleRoots = append(t.recycleRoots, root)
		return entry, nil
	}

	if t.root == nil {
		rootFile, err := inventory.EnsureUserRoot(ctx, t.fileClient, t.user, nil)
		if err != nil {
			return nil, fmt.Errorf("failed to open user root: %w", err)
		}

		t.root = newFile(nil, rootFile)
		rootPath := newSharedWithMeUri("")
		t.root.Path[pathIndexRoot], t.root.Path[pathIndexUser] = rootPath, rootPath
		t.root.OwnerModel = t.user
		t.root.IsUserRoot = true
		t.root.CapabilitiesBs = t.Capabilities(false).Capability
	}

	return t.root, nil
}

func (t *sharedWithMeNavigator) Children(ctx context.Context, parent *File, args *ListArgs) (*ListResult, error) {
	args.SharedWithMe = true
	res, err := t.baseNavigator.children(ctx, nil, args)
	if err != nil {
		return nil, err
	}

	// Adding user uri for each file.
	for i := 0; i < len(res.Files); i++ {
		res.Files[i].Path[pathIndexUser] = newSharedWithMeUri(hashid.EncodeFileID(t.hasher, res.Files[i].Model.ID))
		res.Files[i].OwnerModel = t.user
		res.Files[i].CapabilitiesBs = t.Capabilities(false).Capability
		t.recycleRoots = append(t.recycleRoots, res.Files[i])
	}

	return res, nil
}

func (t *sharedWithMeNavigator) Capabilities(isSearching bool) *fs.NavigatorProps {
	capabilities := &boolset.BooleanSet{}
	boolset.Sets(map[NavigatorCapability]bool{
		NavigatorCapabilityListChildren: true, NavigatorCapabilityDownloadFile: true,
		NavigatorCapabilityEnterFolder: true, NavigatorCapabilityInfo: true,
		NavigatorCapabilityDeleteFile: true, NavigatorCapabilitySoftDelete: true, NavigatorCapabilityLockFile: true,
	}, capabilities)
	res := &fs.NavigatorProps{
		Capability:            capabilities,
		OrderDirectionOptions: fullOrderDirectionOption,
		OrderByOptions:        fullOrderByOption,
		MaxPageSize:           t.config.MaxPageSize,
	}

	if isSearching {
		res.OrderByOptions = searchLimitedOrderByOption
	}

	return res
}

func (t *sharedWithMeNavigator) Walk(ctx context.Context, levelFiles []*File, limit, depth int, f WalkFunc) error {
	if len(levelFiles) > limit {
		return ErrFileCountLimitedReached
	}
	for _, entry := range levelFiles {
		if entry == nil || entry.OwnerID() != t.user.ID || !entry.IsSymbolic() || entry.Model.FileChildren == 0 {
			return ErrPermissionDenied
		}
	}
	// Symbolic bookmarks are leaves. Never walk target paths or children.
	return f(levelFiles, 0)
}

func (n *sharedWithMeNavigator) FollowTx(ctx context.Context) (func(), error) {
	if _, ok := ctx.Value(inventory.TxCtx{}).(*inventory.Tx); !ok {
		return nil, fmt.Errorf("navigator: no inherited transaction found in context")
	}
	newFileClient, _, _, err := inventory.WithTx(ctx, n.fileClient)
	if err != nil {
		return nil, err
	}

	oldFileClient := n.fileClient
	revert := func() {
		n.fileClient = oldFileClient
		n.baseNavigator.fileClient = oldFileClient
	}

	n.fileClient = newFileClient
	n.baseNavigator.fileClient = newFileClient
	return revert, nil
}

func (n *sharedWithMeNavigator) ExecuteHook(ctx context.Context, hookType fs.HookType, file *File) error {
	return nil
}

func (n *sharedWithMeNavigator) GetView(ctx context.Context, file *File) *types.ExplorerView {
	if view, ok := n.user.Settings.FsViewMap[string(constants.FileSystemSharedWithMe)]; ok {
		return &view
	}
	return defaultView
}
