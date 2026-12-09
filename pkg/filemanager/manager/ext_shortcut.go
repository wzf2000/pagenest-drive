package manager

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"path"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/wzf2000/pagenest-drive/application/constants"
	"github.com/wzf2000/pagenest-drive/application/dependency"
	"github.com/wzf2000/pagenest-drive/ent"
	"github.com/wzf2000/pagenest-drive/ent/file"
	"github.com/wzf2000/pagenest-drive/ent/metadata"
	"github.com/wzf2000/pagenest-drive/inventory"
	"github.com/wzf2000/pagenest-drive/inventory/types"
	"github.com/wzf2000/pagenest-drive/pkg/filemanager/fs"
	"github.com/wzf2000/pagenest-drive/pkg/filemanager/fs/dbfs"
	"github.com/wzf2000/pagenest-drive/pkg/hashid"
	"github.com/wzf2000/pagenest-drive/pkg/serializer"
)

// EXTShareShortcut is a bookmark owned by the current user. It never grants
// access to its target and deliberately never persists a share password.
type EXTShareShortcut struct {
	ID         string `json:"id"`
	Path       string `json:"path"`
	SharedPath string `json:"shared_path"`
	Name       string `json:"name"`
	Type       string `json:"type"`
	Created    bool   `json:"created"`
}

func extShortcutRoot(uri *fs.URI) (*fs.URI, error) {
	if uri == nil || uri.U == nil || uri.U.Scheme != constants.CloudreveScheme ||
		uri.U.Host != string(constants.FileSystemShare) || uri.U.User == nil ||
		uri.U.User.Username() == "" || (uri.U.Path != "" && uri.U.Path != "/") ||
		uri.U.RawQuery != "" || uri.U.Fragment != "" || uri.U.Opaque != "" {
		return nil, serializer.NewError(serializer.CodeParamErr, "A share root URI is required", nil)
	}
	clean := *uri.U
	clean.User = url.User(uri.U.User.Username())
	clean.Path, clean.RawPath, clean.RawQuery, clean.Fragment = "", "", "", ""
	return &fs.URI{U: &clean}, nil
}

func extShortcutName(source, shareID string, kind types.FileType) string {
	clean := strings.Map(func(r rune) rune {
		if unicode.IsControl(r) || r == '/' || r == '\\' {
			return '_'
		}
		return r
	}, source)
	if clean == "" || clean == "." || clean == ".." || !utf8.ValidString(clean) {
		clean = "Shared item"
	}
	ext := ""
	if kind == types.FileTypeFile {
		ext = path.Ext(clean)
		if len(ext) > 32 {
			ext = ""
		}
	}
	base := strings.TrimSuffix(clean, ext)
	suffix := " [" + shareID + "]" + ext
	for len(base)+len(suffix) > 240 {
		_, n := utf8.DecodeLastRuneInString(base)
		base = base[:len(base)-n]
	}
	return base + suffix
}

// SaveEXTShareShortcut is intentionally separate from generic Create/Patch. The
// protected marker is authored only after real share navigation and a fresh
// transactional authorization check. No owner impersonation is used.
func SaveEXTShareShortcut(ctx context.Context, dep dependency.Dep, actor *ent.User, uri *fs.URI) (*EXTShareShortcut, error) {
	canonical, err := extShortcutRoot(uri)
	if err != nil {
		return nil, err
	}
	if actor == nil || actor.ID <= 0 || inventory.IsAnonymousUser(actor) {
		return nil, dbfs.ErrLoginRequired
	}
	shareID, err := dep.HashIDEncoder().Decode(canonical.ID(""), hashid.ShareID)
	if err != nil || shareID <= 0 {
		return nil, serializer.NewError(serializer.CodeParamErr, "Invalid share identifier", nil)
	}
	fm := NewFileManager(dep, actor)
	defer fm.Recycle()
	// This exercises normal password, source ancestry, group and named access
	// checks. The virtual root of a single-file share is not its real source.
	if _, err := fm.Get(ctx, uri, dbfs.WithRequiredCapabilities(dbfs.NavigatorCapabilityDownloadFile)); err != nil {
		return nil, err
	}

	fc, tx, txCtx, err := inventory.WithTx(ctx, dep.FileClient())
	if err != nil {
		return nil, serializer.NewError(serializer.CodeDBError, "Failed to create shortcut transaction", err)
	}
	defer func() { _ = inventory.Rollback(tx) }()
	// Keep the recipient lock before the first transactional read so root
	// creation can use this snapshot after another request releases the lock.
	if err := inventory.LockStorageUsers(txCtx, tx, actor.ID); err != nil {
		return nil, err
	}
	currentActor, err := inventory.WithCurrentTx(txCtx, dep.UserClient()).GetLoginUserByID(txCtx, actor.ID)
	if err != nil || currentActor == nil || currentActor.Edges.Group == nil || inventory.IsAnonymousUser(currentActor) {
		return nil, serializer.NewError(serializer.CodeNoPermissionErr, "Shortcut owner is unavailable", err)
	}
	shareCtx := context.WithValue(txCtx, inventory.LoadShareUser{}, true)
	shareCtx = context.WithValue(shareCtx, inventory.LoadShareFile{}, true)
	sc := inventory.WithCurrentTx(txCtx, dep.ShareClient())
	shared, err := sc.GetByID(shareCtx, shareID)
	if err != nil {
		return nil, dbfs.ErrShareNotFound.WithError(err)
	}
	if err := inventory.IsValidShare(shared); err != nil {
		return nil, dbfs.ErrShareNotFound.WithError(err)
	}
	if shared.Password != "" && shared.Password != uri.Password() {
		return nil, dbfs.ErrShareIncorrectPassword
	}
	if err := inventory.CheckEXTShareAccess(txCtx, sc.GetClient(), shared, currentActor); err != nil {
		if errors.Is(err, inventory.ErrEXTShareAccessDenied) {
			return nil, dbfs.ErrShareNotFound.WithError(err)
		}
		return nil, err
	}
	if shared.Edges.User.ID == currentActor.ID || shared.Edges.File.IsSymbolic ||
		!currentActor.Edges.Group.Permissions.Enabled(int(types.GroupPermissionShareDownload)) {
		return nil, serializer.NewError(serializer.CodeNoPermissionErr, "This share cannot be saved", nil)
	}

	model, err := fc.GetClient().File.Query().Where(
		file.OwnerID(actor.ID), file.IsSymbolic(true), file.FileChildrenNotNil(), file.DeletedAtIsNil(),
		file.HasMetadataWith(metadata.Name(dbfs.MetadataEXTShareShortcut), metadata.Value("1")),
		file.HasMetadataWith(metadata.Name(dbfs.MetadataSharedRedirect), metadata.Value(canonical.String())),
	).Order(ent.Asc(file.FieldID)).First(txCtx)
	created := false
	if ent.IsNotFound(err) {
		root, rootErr := inventory.EnsureUserRoot(txCtx, fc, currentActor, tx)
		if rootErr != nil {
			return nil, rootErr
		}
		kind := types.FileType(shared.Edges.File.Type)
		if kind != types.FileTypeFile && kind != types.FileTypeFolder {
			return nil, fs.ErrNotSupportedAction
		}
		name := extShortcutName(shared.Edges.File.Name, canonical.ID(""), kind)
		values := map[string]string{
			dbfs.MetadataSharedRedirect:   canonical.String(),
			dbfs.MetadataSharedOwner:      hashid.EncodeUserID(dep.HashIDEncoder(), shared.Edges.User.ID),
			dbfs.MetadataEXTShareShortcut: "1",
		}
		if kind == types.FileTypeFolder {
			// Unlike generic CreateFolder's conflict-ignore upsert, a bookmark
			// must never add routing metadata to an unrelated same-name folder.
			model, err = fc.GetClient().File.Create().SetOwnerID(actor.ID).SetParent(root).
				SetName(name).SetType(int(types.FileTypeFolder)).SetIsSymbolic(true).Save(txCtx)
			if err == nil {
				err = fc.UpsertMetadata(txCtx, model, values, nil)
			}
		} else {
			pc := inventory.WithCurrentTx(txCtx, dep.StoragePolicyClient())
			policy, e := pc.GetByGroup(txCtx, currentActor.Edges.Group)
			if e != nil {
				return nil, e
			}
			model, _, _, err = fc.CreateFile(txCtx, root, &inventory.CreateFileParameters{
				FileType: kind, Name: name, IsSymbolic: true, Metadata: values, StoragePolicyID: policy.ID,
			})
		}
		created = true
	}
	if err != nil {
		if ent.IsConstraintError(err) {
			return nil, fs.ErrFileExisted
		}
		return nil, fmt.Errorf("failed to save share shortcut: %w", err)
	}
	myPath, err := extShortcutOwnedPath(txCtx, fc.GetClient(), model, actor.ID)
	if err != nil {
		return nil, err
	}
	if err := inventory.Commit(tx); err != nil {
		return nil, serializer.NewError(serializer.CodeDBError, "Failed to commit shortcut", err)
	}
	id := hashid.EncodeFileID(dep.HashIDEncoder(), model.ID)
	kind := "folder"
	if model.Type == int(types.FileTypeFile) {
		kind = "file"
	}
	return &EXTShareShortcut{ID: id, Path: myPath, SharedPath: "cloudreve://shared_with_me/" + id,
		Name: model.Name, Type: kind, Created: created}, nil
}

func extShortcutOwnedPath(ctx context.Context, client *ent.Client, model *ent.File, actorID int) (string, error) {
	parts := []string{}
	seen := make(map[int]bool)
	for current := model; current != nil; {
		if current.OwnerID != actorID || current.DeletedAt != nil || seen[current.ID] || len(parts) > 1024 {
			return "", fs.ErrPathNotExist
		}
		seen[current.ID] = true
		if current.FileChildren == 0 {
			if current.Name != inventory.RootFolderName {
				return "", fs.ErrPathNotExist
			}
			break
		}
		parts = append([]string{current.Name}, parts...)
		parent, err := client.File.Query().Where(file.ID(current.FileChildren), file.OwnerID(actorID), file.DeletedAtIsNil()).Only(ctx)
		if err != nil {
			return "", err
		}
		current = parent
	}
	root, _ := fs.NewUriFromString("cloudreve://my")
	return root.Join(parts...).String(), nil
}
