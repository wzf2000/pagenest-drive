package ext

import (
	"context"
	"path"
	"sort"
	"strings"
	"time"

	"github.com/wzf2000/pagenest-drive/ent"
	"github.com/wzf2000/pagenest-drive/ent/file"
	"github.com/wzf2000/pagenest-drive/ent/metadata"
	"github.com/wzf2000/pagenest-drive/inventory/types"
	"github.com/wzf2000/pagenest-drive/pkg/hashid"
	"github.com/wzf2000/pagenest-drive/pkg/pat"
	"github.com/wzf2000/pagenest-drive/pkg/serializer"
)

const (
	// PinnedFolderMetadataKey stores sidebar quick-access folder pin state in the existing metadata table (zero schema change).
	PinnedFolderMetadataKey   = "ext:pinned"
	PinnedFolderMetadataValue = "1"

	maxPinFolderBatchSize = 50
	maxPinnedFoldersLimit = 100
)

type (
	FolderPinInput struct {
		FileID  string   `json:"file_id"`
		FileIDs []string `json:"file_ids"`
		URI     string   `json:"uri"`
		URIs    []string `json:"uris"`
	}

	FolderPinActionResponse struct {
		Updated int      `json:"updated"`
		Pinned  bool     `json:"pinned"`
		FileIDs []string `json:"file_ids"`
	}

	PinnedFolderDTO struct {
		ID          string            `json:"id"`
		Name        string            `json:"name"`
		VirtualPath string            `json:"virtual_path"`
		FileURI     string            `json:"file_uri"`
		Color       string            `json:"color,omitempty"`
		BannerColor string            `json:"banner_color,omitempty"`
		Icon        string            `json:"icon,omitempty"`
		PinnedAt    time.Time         `json:"pinned_at"`
		UpdatedAt   time.Time         `json:"updated_at"`
		Metadata    map[string]string `json:"metadata,omitempty"`
	}

	PinnedFoldersResponse struct {
		Items []PinnedFolderDTO `json:"items"`
		Total int               `json:"total"`
	}
)

// PinFolders marks one or more owned active folders with ext:pinned="1" (excluding root, trash, and /vault).
func PinFolders(ctx context.Context, input *FolderPinInput) (*FolderPinActionResponse, error) {
	return setFoldersPinned(ctx, input, true)
}

// UnpinFolders removes ext:pinned metadata from one or more owned active folders.
func UnpinFolders(ctx context.Context, input *FolderPinInput) (*FolderPinActionResponse, error) {
	return setFoldersPinned(ctx, input, false)
}

func setFoldersPinned(ctx context.Context, input *FolderPinInput, pinned bool) (*FolderPinActionResponse, error) {
	dep, actor, patCtx, err := requireFileWriteActor(ctx)
	if err != nil {
		return nil, err
	}
	if input == nil {
		return nil, serializer.NewError(serializer.CodeParamErr, "Missing folder pin payload", nil)
	}

	rawIDs := collectUniqueTrimmed(input.FileID, input.FileIDs)
	rawURIs := collectUniqueTrimmed(input.URI, input.URIs)
	if len(rawIDs) == 0 && len(rawURIs) == 0 {
		return nil, serializer.NewError(serializer.CodeParamErr, "At least one file_id or uri is required", nil)
	}
	if len(rawIDs)+len(rawURIs) > maxPinFolderBatchSize {
		return nil, serializer.NewError(serializer.CodeParamErr, "Too many folders in one pin request", nil)
	}

	seen := make(map[int]bool, len(rawIDs)+len(rawURIs))
	targets := make([]*ent.File, 0, len(rawIDs)+len(rawURIs))
	for _, rawID := range rawIDs {
		f, vPath, rErr := resolveOwnedActiveTarget(ctx, dep, actor, patCtx, rawID, "", true)
		if rErr != nil {
			return nil, rErr
		}
		if path.Clean("/"+strings.TrimPrefix(vPath, "/")) == "/" {
			return nil, serializer.NewError(serializer.CodeParamErr, "Root folder cannot be pinned", nil)
		}
		if !seen[f.ID] {
			seen[f.ID] = true
			targets = append(targets, f)
		}
	}
	for _, rawURI := range rawURIs {
		f, vPath, rErr := resolveOwnedActiveTarget(ctx, dep, actor, patCtx, "", rawURI, true)
		if rErr != nil {
			return nil, rErr
		}
		if path.Clean("/"+strings.TrimPrefix(vPath, "/")) == "/" {
			return nil, serializer.NewError(serializer.CodeParamErr, "Root folder cannot be pinned", nil)
		}
		if !seen[f.ID] {
			seen[f.ID] = true
			targets = append(targets, f)
		}
	}

	db := dep.DBClient()
	hasher := dep.HashIDEncoder()
	encodedIDs := make([]string, 0, len(targets))
	val := ""
	if pinned {
		val = PinnedFolderMetadataValue
	}
	updates := map[string]string{
		PinnedFolderMetadataKey: val,
	}
	for _, f := range targets {
		if err := upsertPublicMetadataKeys(ctx, db, f.ID, updates); err != nil {
			return nil, serializer.NewError(serializer.CodeDBError, "Failed to update folder pin state", err)
		}
		encodedIDs = append(encodedIDs, hashid.EncodeFileID(hasher, f.ID))
	}

	return &FolderPinActionResponse{
		Updated: len(encodedIDs),
		Pinned:  pinned,
		FileIDs: encodedIDs,
	}, nil
}

// ListPinnedFolders lists active, owned, non-trashed, non-/vault folders pinned by the current user,
// enforcing PAT files:read scope and path_prefix boundaries.
func ListPinnedFolders(ctx context.Context) (*PinnedFoldersResponse, error) {
	dep, actor, err := requireAuthenticatedUser(ctx)
	if err != nil {
		return nil, err
	}
	var patCtx *pat.AuthContext
	if p := pat.FromContext(ctx); p != nil {
		if !p.HasScope(pat.ScopeFilesRead) {
			return nil, serializer.NewError(serializer.CodeNoPermissionErr, "Personal access token lacks files:read scope", nil)
		}
		patCtx = p
	}
	if dep == nil || dep.DBClient() == nil {
		return nil, serializer.NewError(serializer.CodeInternalSetting, "Database client unavailable", nil)
	}

	db := dep.DBClient()
	metaRows, err := db.Metadata.Query().
		Where(
			metadata.NameEQ(PinnedFolderMetadataKey),
			metadata.ValueEQ(PinnedFolderMetadataValue),
			metadata.DeletedAtIsNil(),
			metadata.HasFileWith(
				file.OwnerID(actor.ID),
				file.Type(int(types.FileTypeFolder)),
				file.IsSymbolic(false),
				file.DeletedAtIsNil(),
			),
		).
		WithFile().
		Limit(maxPinnedFoldersLimit).
		All(ctx)
	if err != nil {
		return nil, serializer.NewError(serializer.CodeDBError, "Failed to query pinned folders", err)
	}
	if len(metaRows) == 0 {
		return &PinnedFoldersResponse{Items: []PinnedFolderDTO{}, Total: 0}, nil
	}

	activePaths, err := dep.FileClient().ActiveFolderVirtualPaths(ctx, actor.ID)
	if err != nil {
		return nil, serializer.NewError(serializer.CodeDBError, "Failed to resolve active folders", err)
	}

	type resolvedPin struct {
		f           *ent.File
		virtualPath string
		pinnedAt    time.Time
	}
	resolved := make([]resolvedPin, 0, len(metaRows))
	folderIDs := make([]int, 0, len(metaRows))
	for _, mr := range metaRows {
		f := mr.Edges.File
		if f == nil || f.OwnerID != actor.ID || f.DeletedAt != nil || f.IsSymbolic || f.Type != int(types.FileTypeFolder) {
			continue
		}
		vPath, active := activePaths[f.ID]
		if !active {
			continue
		}
		cleaned := path.Clean("/" + strings.TrimPrefix(vPath, "/"))
		if cleaned == "/" || isVaultProtectedPath(cleaned) {
			continue
		}
		if patCtx != nil && !patCtx.AllowsPath(cleaned) {
			continue
		}
		resolved = append(resolved, resolvedPin{
			f:           f,
			virtualPath: cleaned,
			pinnedAt:    mr.CreatedAt,
		})
		folderIDs = append(folderIDs, f.ID)
	}
	if len(resolved) == 0 {
		return &PinnedFoldersResponse{Items: []PinnedFolderDTO{}, Total: 0}, nil
	}

	metaMap, err := loadFileMetadataMap(ctx, db, folderIDs)
	if err != nil {
		return nil, serializer.NewError(serializer.CodeDBError, "Failed to load pinned folder metadata", err)
	}

	hasher := dep.HashIDEncoder()
	items := make([]PinnedFolderDTO, 0, len(resolved))
	for _, r := range resolved {
		m := metaMap[r.f.ID]
		if m != nil {
			if _, trashed := m["sys:restore_uri"]; trashed {
				continue
			}
		}
		publicMeta := make(map[string]string)
		for k, v := range m {
			if strings.HasPrefix(k, "sys:") {
				continue
			}
			publicMeta[k] = v
		}
		items = append(items, PinnedFolderDTO{
			ID:          hashid.EncodeFileID(hasher, r.f.ID),
			Name:        r.f.Name,
			VirtualPath: r.virtualPath,
			FileURI:     joinMyURI(r.virtualPath),
			Color:       publicMeta["customize:icon_color"],
			BannerColor: publicMeta[FolderBannerColorMetadataKey],
			Icon:        publicMeta["customize:emoji"],
			PinnedAt:    r.pinnedAt,
			UpdatedAt:   r.f.UpdatedAt,
			Metadata:    publicMeta,
		})
	}

	sort.Slice(items, func(i, j int) bool {
		if !items[i].PinnedAt.Equal(items[j].PinnedAt) {
			return items[i].PinnedAt.Before(items[j].PinnedAt)
		}
		return items[i].VirtualPath < items[j].VirtualPath
	})

	return &PinnedFoldersResponse{
		Items: items,
		Total: len(items),
	}, nil
}

func collectUniqueTrimmed(single string, list []string) []string {
	out := make([]string, 0, 1+len(list))
	seen := make(map[string]bool, 1+len(list))
	add := func(s string) {
		trimmed := strings.TrimSpace(s)
		if trimmed == "" || seen[trimmed] {
			return
		}
		seen[trimmed] = true
		out = append(out, trimmed)
	}
	add(single)
	for _, s := range list {
		add(s)
	}
	return out
}
