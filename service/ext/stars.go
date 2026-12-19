package ext

import (
	"context"
	"path"
	"sort"
	"strings"
	"time"

	"github.com/wzf2000/pagenest-drive/application/constants"
	"github.com/wzf2000/pagenest-drive/application/dependency"
	"github.com/wzf2000/pagenest-drive/ent"
	"github.com/wzf2000/pagenest-drive/ent/file"
	"github.com/wzf2000/pagenest-drive/ent/metadata"
	"github.com/wzf2000/pagenest-drive/ent/schema"
	"github.com/wzf2000/pagenest-drive/inventory/types"
	"github.com/wzf2000/pagenest-drive/pkg/filemanager/fs"
	"github.com/wzf2000/pagenest-drive/pkg/hashid"
	"github.com/wzf2000/pagenest-drive/pkg/pat"
	"github.com/wzf2000/pagenest-drive/pkg/serializer"
)

const (
	// StarredMetadataKey stores per-file bookmark state in the existing metadata table (zero schema change).
	StarredMetadataKey   = "ext:starred"
	StarredMetadataValue = "1"

	maxStarBatchSize   = 200
	defaultStarredPage = 1
	defaultStarredSize = 50
	maxStarredPageSize = 200
)

type (
	StarFilesInput struct {
		FileID  string   `json:"file_id"`
		FileIDs []string `json:"file_ids"`
		URI     string   `json:"uri"`
		URIs    []string `json:"uris"`
	}

	StarFilesResponse struct {
		Updated int      `json:"updated"`
		Starred bool     `json:"starred"`
		FileIDs []string `json:"file_ids"`
	}

	StarredFileItemDTO struct {
		ID            string            `json:"id"`
		Type          int               `json:"type"`
		Name          string            `json:"name"`
		Path          string            `json:"path"`
		VirtualPath   string            `json:"virtual_path"`
		ParentPath    string            `json:"parent_path"`
		ParentURI     string            `json:"parent_uri"`
		Size          int64             `json:"size"`
		CreatedAt     time.Time         `json:"created_at"`
		UpdatedAt     time.Time         `json:"updated_at"`
		Owned         bool              `json:"owned"`
		PrimaryEntity string            `json:"primary_entity,omitempty"`
		Metadata      map[string]string `json:"metadata"`
	}

	StarredFilesResponse struct {
		Items    []StarredFileItemDTO `json:"items"`
		Total    int                  `json:"total"`
		Page     int                  `json:"page"`
		PageSize int                  `json:"page_size"`
	}
)

// StarFiles marks one or more active files/folders owned by the current user with ext:starred="1".
func StarFiles(ctx context.Context, input *StarFilesInput) (*StarFilesResponse, error) {
	return setFilesStarred(ctx, input, true)
}

// UnstarFiles removes ext:starred metadata from one or more active files/folders owned by the current user.
func UnstarFiles(ctx context.Context, input *StarFilesInput) (*StarFilesResponse, error) {
	return setFilesStarred(ctx, input, false)
}

func setFilesStarred(ctx context.Context, input *StarFilesInput, starred bool) (*StarFilesResponse, error) {
	dep, actor, err := requireAuthenticatedUser(ctx)
	if err != nil {
		return nil, err
	}
	var patCtx *pat.AuthContext
	if p := pat.FromContext(ctx); p != nil {
		if !p.HasScope(pat.ScopeFilesWrite) {
			return nil, serializer.NewError(serializer.CodeNoPermissionErr, "Personal access token lacks files:write scope", nil)
		}
		patCtx = p
	}
	if dep == nil || dep.DBClient() == nil {
		return nil, serializer.NewError(serializer.CodeInternalSetting, "Database client unavailable", nil)
	}
	if input == nil {
		return nil, serializer.NewError(serializer.CodeParamErr, "Missing star request payload", nil)
	}

	targets, err := resolveStarTargets(ctx, dep, actor, patCtx, input)
	if err != nil {
		return nil, err
	}
	if len(targets) == 0 {
		return nil, serializer.NewError(serializer.CodeParamErr, "At least one file_id or uri is required", nil)
	}

	db := dep.DBClient()
	hasher := dep.HashIDEncoder()
	targetIDs := make([]int, 0, len(targets))
	encodedIDs := make([]string, 0, len(targets))
	for _, f := range targets {
		targetIDs = append(targetIDs, f.ID)
		encodedIDs = append(encodedIDs, hashid.EncodeFileID(hasher, f.ID))
	}

	if starred {
		existingRows, qErr := db.Metadata.Query().
			Where(
				metadata.FileIDIn(targetIDs...),
				metadata.NameEQ(StarredMetadataKey),
			).
			All(schema.SkipSoftDelete(ctx))
		if qErr != nil {
			return nil, serializer.NewError(serializer.CodeDBError, "Failed to query existing star metadata", qErr)
		}
		existingByFile := make(map[int]*ent.Metadata, len(existingRows))
		for _, row := range existingRows {
			existingByFile[row.FileID] = row
		}

		for _, fid := range targetIDs {
			if row := existingByFile[fid]; row != nil {
				if row.DeletedAt == nil && row.Value == StarredMetadataValue && row.IsPublic {
					continue
				}
				// Re-activate or normalize existing row to stay clean across unique (file_id, name).
				if _, dErr := db.Metadata.Delete().
					Where(metadata.ID(row.ID)).
					Exec(schema.SkipSoftDelete(ctx)); dErr != nil {
					return nil, serializer.NewError(serializer.CodeDBError, "Failed to refresh star metadata", dErr)
				}
			}
			if _, cErr := db.Metadata.Create().
				SetFileID(fid).
				SetName(StarredMetadataKey).
				SetValue(StarredMetadataValue).
				SetIsPublic(true).
				Save(ctx); cErr != nil {
				return nil, serializer.NewError(serializer.CodeDBError, "Failed to save star metadata", cErr)
			}
		}
	} else {
		if _, dErr := db.Metadata.Delete().
			Where(
				metadata.FileIDIn(targetIDs...),
				metadata.NameEQ(StarredMetadataKey),
			).
			Exec(schema.SkipSoftDelete(ctx)); dErr != nil {
			return nil, serializer.NewError(serializer.CodeDBError, "Failed to remove star metadata", dErr)
		}
	}

	return &StarFilesResponse{
		Updated: len(encodedIDs),
		Starred: starred,
		FileIDs: encodedIDs,
	}, nil
}

// ListStarredFiles lists active non-trashed starred files/folders owned by the current user,
// enforcing PAT files:read scope and path_prefix boundaries.
func ListStarredFiles(ctx context.Context, page, pageSize int, sortBy, order string) (*StarredFilesResponse, error) {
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

	if page <= 0 {
		page = defaultStarredPage
	}
	if pageSize <= 0 {
		pageSize = defaultStarredSize
	}
	if pageSize > maxStarredPageSize {
		pageSize = maxStarredPageSize
	}

	db := dep.DBClient()
	metaRows, err := db.Metadata.Query().
		Where(
			metadata.NameEQ(StarredMetadataKey),
			metadata.ValueEQ(StarredMetadataValue),
			metadata.DeletedAtIsNil(),
			metadata.HasFileWith(
				file.OwnerID(actor.ID),
				file.IsSymbolic(false),
				file.DeletedAtIsNil(),
			),
		).
		WithFile().
		All(ctx)
	if err != nil {
		return nil, serializer.NewError(serializer.CodeDBError, "Failed to query starred files", err)
	}
	if len(metaRows) == 0 {
		return &StarredFilesResponse{
			Items:    []StarredFileItemDTO{},
			Total:    0,
			Page:     page,
			PageSize: pageSize,
		}, nil
	}

	activePaths, err := dep.FileClient().ActiveFolderVirtualPaths(ctx, actor.ID)
	if err != nil {
		return nil, serializer.NewError(serializer.CodeDBError, "Failed to resolve active folders", err)
	}

	type resolvedStar struct {
		f           *ent.File
		virtualPath string
		parentPath  string
		starredAt   time.Time
	}
	resolved := make([]resolvedStar, 0, len(metaRows))
	for _, mr := range metaRows {
		f := mr.Edges.File
		if f == nil || f.OwnerID != actor.ID || f.DeletedAt != nil || f.IsSymbolic {
			continue
		}
		parentPath, active := activePaths[f.FileChildren]
		if !active {
			// Skip root itself or anything inside trashed folders.
			continue
		}
		vPath := joinVirtualPath(parentPath, f.Name)
		if patCtx != nil && !patCtx.AllowsPath(vPath) {
			continue
		}
		resolved = append(resolved, resolvedStar{
			f:           f,
			virtualPath: vPath,
			parentPath:  parentPath,
			starredAt:   mr.UpdatedAt,
		})
	}

	sortField := strings.ToLower(strings.TrimSpace(sortBy))
	sortDesc := !strings.EqualFold(strings.TrimSpace(order), "asc")
	sort.Slice(resolved, func(i, j int) bool {
		a, b := resolved[i], resolved[j]
		switch sortField {
		case "name":
			cmp := strings.Compare(strings.ToLower(a.f.Name), strings.ToLower(b.f.Name))
			if cmp != 0 {
				if sortDesc {
					return cmp > 0
				}
				return cmp < 0
			}
		case "size":
			if a.f.Size != b.f.Size {
				if sortDesc {
					return a.f.Size > b.f.Size
				}
				return a.f.Size < b.f.Size
			}
		case "created_at":
			if !a.f.CreatedAt.Equal(b.f.CreatedAt) {
				if sortDesc {
					return a.f.CreatedAt.After(b.f.CreatedAt)
				}
				return a.f.CreatedAt.Before(b.f.CreatedAt)
			}
		case "starred_at":
			if !a.starredAt.Equal(b.starredAt) {
				if sortDesc {
					return a.starredAt.After(b.starredAt)
				}
				return a.starredAt.Before(b.starredAt)
			}
		default: // updated_at
			if !a.f.UpdatedAt.Equal(b.f.UpdatedAt) {
				if sortDesc {
					return a.f.UpdatedAt.After(b.f.UpdatedAt)
				}
				return a.f.UpdatedAt.Before(b.f.UpdatedAt)
			}
		}
		return a.virtualPath < b.virtualPath
	})

	total := len(resolved)
	start := (page - 1) * pageSize
	if start > total {
		start = total
	}
	end := start + pageSize
	if end > total {
		end = total
	}
	pageSlice := resolved[start:end]

	fileIDs := make([]int, 0, len(pageSlice))
	for _, r := range pageSlice {
		fileIDs = append(fileIDs, r.f.ID)
	}
	metaMap, err := loadFileMetadataMap(ctx, db, fileIDs)
	if err != nil {
		return nil, serializer.NewError(serializer.CodeDBError, "Failed to load starred file metadata", err)
	}

	hasher := dep.HashIDEncoder()
	items := make([]StarredFileItemDTO, 0, len(pageSlice))
	for _, r := range pageSlice {
		m := metaMap[r.f.ID]
		if m == nil {
			m = map[string]string{StarredMetadataKey: StarredMetadataValue}
		}
		dto := StarredFileItemDTO{
			ID:          hashid.EncodeFileID(hasher, r.f.ID),
			Type:        r.f.Type,
			Name:        r.f.Name,
			Path:        joinMyURI(r.virtualPath),
			VirtualPath: r.virtualPath,
			ParentPath:  r.parentPath,
			ParentURI:   joinMyURI(r.parentPath),
			Size:        r.f.Size,
			CreatedAt:   r.f.CreatedAt,
			UpdatedAt:   r.f.UpdatedAt,
			Owned:       true,
			Metadata:    m,
		}
		if r.f.PrimaryEntity > 0 {
			dto.PrimaryEntity = hashid.EncodeEntityID(hasher, r.f.PrimaryEntity)
		}
		items = append(items, dto)
	}

	return &StarredFilesResponse{
		Items:    items,
		Total:    total,
		Page:     page,
		PageSize: pageSize,
	}, nil
}

func resolveStarTargets(
	ctx context.Context,
	dep dependency.Dep,
	actor *ent.User,
	patCtx *pat.AuthContext,
	input *StarFilesInput,
) ([]*ent.File, error) {
	rawIDs := make([]string, 0, len(input.FileIDs)+1)
	if s := strings.TrimSpace(input.FileID); s != "" {
		rawIDs = append(rawIDs, s)
	}
	for _, s := range input.FileIDs {
		if trimmed := strings.TrimSpace(s); trimmed != "" {
			rawIDs = append(rawIDs, trimmed)
		}
	}
	rawURIs := make([]string, 0, len(input.URIs)+1)
	if s := strings.TrimSpace(input.URI); s != "" {
		rawURIs = append(rawURIs, s)
	}
	for _, s := range input.URIs {
		if trimmed := strings.TrimSpace(s); trimmed != "" {
			rawURIs = append(rawURIs, trimmed)
		}
	}
	if len(rawIDs)+len(rawURIs) > maxStarBatchSize {
		return nil, serializer.NewError(serializer.CodeParamErr, "Too many items in a single star request", nil)
	}
	if len(rawIDs) == 0 && len(rawURIs) == 0 {
		return nil, nil
	}

	db := dep.DBClient()
	hasher := dep.HashIDEncoder()
	activePaths, err := dep.FileClient().ActiveFolderVirtualPaths(ctx, actor.ID)
	if err != nil {
		return nil, serializer.NewError(serializer.CodeDBError, "Failed to resolve active folders", err)
	}
	folderIDByPath := make(map[string]int, len(activePaths))
	for folderID, vPath := range activePaths {
		folderIDByPath[path.Clean(vPath)] = folderID
	}

	seen := make(map[int]bool)
	result := make([]*ent.File, 0, len(rawIDs)+len(rawURIs))

	appendChecked := func(f *ent.File) error {
		if f == nil || f.OwnerID != actor.ID || f.DeletedAt != nil || f.IsSymbolic {
			return serializer.NewError(serializer.CodeNotFound, "File not found", nil)
		}
		parentPath, active := activePaths[f.FileChildren]
		if !active {
			return serializer.NewError(serializer.CodeNotFound, "File not found", nil)
		}
		vPath := joinVirtualPath(parentPath, f.Name)
		if patCtx != nil && !patCtx.AllowsPath(vPath) {
			return serializer.NewError(serializer.CodeNoPermissionErr, "File is outside token path_prefix boundary", nil)
		}
		if !seen[f.ID] {
			seen[f.ID] = true
			result = append(result, f)
		}
		return nil
	}

	if len(rawIDs) > 0 {
		decodedIDs := make([]int, 0, len(rawIDs))
		for _, rid := range rawIDs {
			fid, dErr := hasher.Decode(rid, hashid.FileID)
			if dErr != nil {
				return nil, serializer.NewError(serializer.CodeNotFound, "File not found", dErr)
			}
			decodedIDs = append(decodedIDs, fid)
		}
		files, qErr := db.File.Query().
			Where(
				file.IDIn(decodedIDs...),
				file.OwnerID(actor.ID),
				file.IsSymbolic(false),
				file.DeletedAtIsNil(),
			).
			All(ctx)
		if qErr != nil {
			return nil, serializer.NewError(serializer.CodeDBError, "Failed to load files", qErr)
		}
		byID := make(map[int]*ent.File, len(files))
		for _, f := range files {
			byID[f.ID] = f
		}
		for _, fid := range decodedIDs {
			if err := appendChecked(byID[fid]); err != nil {
				return nil, err
			}
		}
	}

	for _, rawURI := range rawURIs {
		parsed, uErr := fs.NewUriFromString(rawURI)
		if uErr != nil || parsed.FileSystem() != constants.FileSystemMy {
			return nil, serializer.NewError(serializer.CodeParamErr, "Only my-filesystem URIs can be starred", uErr)
		}
		cleaned := path.Clean("/" + strings.TrimPrefix(parsed.Path(), "/"))
		if cleaned == "/" {
			return nil, serializer.NewError(serializer.CodeParamErr, "Root directory cannot be starred", nil)
		}
		parentPath := path.Clean(path.Dir(cleaned))
		name := path.Base(cleaned)
		parentID, ok := folderIDByPath[parentPath]
		if !ok {
			return nil, serializer.NewError(serializer.CodeNotFound, "File not found", nil)
		}
		f, qErr := db.File.Query().
			Where(
				file.OwnerID(actor.ID),
				file.FileChildren(parentID),
				file.NameEQ(name),
				file.IsSymbolic(false),
				file.DeletedAtIsNil(),
			).
			Only(ctx)
		if qErr != nil {
			if ent.IsNotFound(qErr) {
				return nil, serializer.NewError(serializer.CodeNotFound, "File not found", qErr)
			}
			return nil, serializer.NewError(serializer.CodeDBError, "Failed to load file by URI", qErr)
		}
		if err := appendChecked(f); err != nil {
			return nil, err
		}
	}

	return result, nil
}

func countStarredFiles(ctx context.Context, dep dependency.Dep, actorID int) int {
	if dep == nil || dep.DBClient() == nil || dep.FileClient() == nil {
		return 0
	}
	metaRows, err := dep.DBClient().Metadata.Query().
		Where(
			metadata.NameEQ(StarredMetadataKey),
			metadata.ValueEQ(StarredMetadataValue),
			metadata.DeletedAtIsNil(),
			metadata.HasFileWith(
				file.OwnerID(actorID),
				file.IsSymbolic(false),
				file.DeletedAtIsNil(),
			),
		).
		WithFile().
		All(ctx)
	if err != nil || len(metaRows) == 0 {
		return 0
	}
	activePaths, err := dep.FileClient().ActiveFolderVirtualPaths(ctx, actorID)
	if err != nil {
		return 0
	}
	count := 0
	for _, mr := range metaRows {
		f := mr.Edges.File
		if f == nil || f.OwnerID != actorID || f.DeletedAt != nil || f.IsSymbolic {
			continue
		}
		if _, ok := activePaths[f.FileChildren]; ok {
			count++
		}
	}
	_ = types.FileTypeFile
	return count
}
