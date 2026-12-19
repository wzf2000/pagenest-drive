package ext

import (
	"context"
	"fmt"
	"path"
	"regexp"
	"strings"
	"unicode/utf8"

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
	FolderViewMetadataKey        = "ext:folder_view"
	FolderSortMetadataKey        = "ext:folder_sort"
	FolderSortDirMetadataKey     = "ext:folder_sort_dir"
	FolderBannerColorMetadataKey = "ext:folder_banner_color"
	FolderBannerDescMetadataKey  = "ext:folder_banner_desc"
	FolderTemplateMetadataKey    = "ext:folder_template"
	MetaTemplatePrefix           = "ext:meta:"

	maxFolderBannerDescRunes    = 240
	maxMetaTemplateValRunes     = 256
	maxMetaTemplateFieldsPerReq = 32
)

var (
	allFolderPrefMetadataKeys = []string{
		FolderViewMetadataKey,
		FolderSortMetadataKey,
		FolderSortDirMetadataKey,
		FolderBannerColorMetadataKey,
		FolderBannerDescMetadataKey,
		FolderTemplateMetadataKey,
	}

	validFolderViews = map[string]bool{
		"":          true,
		"grid":      true,
		"list":      true,
		"gallery":   true,
		"bookshelf": true,
		"columns":   true,
	}
	validFolderSorts = map[string]bool{
		"":           true,
		"name":       true,
		"size":       true,
		"updated_at": true,
		"created_at": true,
	}
	validFolderSortDirs = map[string]bool{
		"":     true,
		"asc":  true,
		"desc": true,
	}
	validFolderBannerColors = map[string]bool{
		"":           true,
		"sage":       true,
		"sand":       true,
		"slate":      true,
		"terracotta": true,
	}
	validFolderTemplates = map[string]bool{
		"":         true,
		"books":    true,
		"papers":   true,
		"projects": true,
		"photos":   true,
	}

	metaTemplateFieldRE = regexp.MustCompile(`^[a-z0-9_]{1,32}$`)
)

type (
	FolderPreferencesDTO struct {
		View        string `json:"view"`
		Sort        string `json:"sort"`
		SortDir     string `json:"sort_dir"`
		BannerColor string `json:"banner_color"`
		BannerDesc  string `json:"banner_desc"`
		Template    string `json:"template"`
	}

	UpdateFolderPreferencesInput struct {
		FileID      string  `json:"file_id"`
		URI         string  `json:"uri"`
		View        *string `json:"view"`
		Sort        *string `json:"sort"`
		SortDir     *string `json:"sort_dir"`
		BannerColor *string `json:"banner_color"`
		BannerDesc  *string `json:"banner_desc"`
		Template    *string `json:"template"`
		Reset       bool    `json:"reset"`
	}

	UpdateFolderPreferencesResponse struct {
		FileID      string               `json:"file_id"`
		URI         string               `json:"uri"`
		Preferences FolderPreferencesDTO `json:"preferences"`
		Metadata    map[string]string    `json:"metadata"`
	}

	UpdateFileMetadataTemplateInput struct {
		FileID string            `json:"file_id"`
		URI    string            `json:"uri"`
		Fields map[string]string `json:"fields"`
		Clear  []string          `json:"clear"`
	}

	UpdateFileMetadataTemplateResponse struct {
		FileID   string            `json:"file_id"`
		URI      string            `json:"uri"`
		Fields   map[string]string `json:"fields"`
		Metadata map[string]string `json:"metadata"`
	}
)

// UpdateFolderPreferences persists optional default view, sort, editorial banner, and asset template
// preferences for an owned active folder using public metadata keys (zero schema change).
func UpdateFolderPreferences(ctx context.Context, input *UpdateFolderPreferencesInput) (*UpdateFolderPreferencesResponse, error) {
	dep, actor, patCtx, err := requireFileWriteActor(ctx)
	if err != nil {
		return nil, err
	}
	if input == nil {
		return nil, serializer.NewError(serializer.CodeParamErr, "Missing folder preferences payload", nil)
	}

	target, vPath, err := resolveOwnedActiveTarget(ctx, dep, actor, patCtx, input.FileID, input.URI, true)
	if err != nil {
		return nil, err
	}

	updates := make(map[string]string)
	if input.Reset {
		for _, k := range allFolderPrefMetadataKeys {
			updates[k] = ""
		}
	} else {
		if input.View != nil {
			v := strings.ToLower(strings.TrimSpace(*input.View))
			if !validFolderViews[v] {
				return nil, serializer.NewError(serializer.CodeParamErr, "Unsupported folder default view", nil)
			}
			updates[FolderViewMetadataKey] = v
		}
		if input.Sort != nil {
			v := strings.ToLower(strings.TrimSpace(*input.Sort))
			if !validFolderSorts[v] {
				return nil, serializer.NewError(serializer.CodeParamErr, "Unsupported folder sort field", nil)
			}
			updates[FolderSortMetadataKey] = v
		}
		if input.SortDir != nil {
			v := strings.ToLower(strings.TrimSpace(*input.SortDir))
			if !validFolderSortDirs[v] {
				return nil, serializer.NewError(serializer.CodeParamErr, "Unsupported folder sort direction", nil)
			}
			updates[FolderSortDirMetadataKey] = v
		}
		if input.BannerColor != nil {
			v := strings.ToLower(strings.TrimSpace(*input.BannerColor))
			if !validFolderBannerColors[v] {
				return nil, serializer.NewError(serializer.CodeParamErr, "Unsupported folder banner color", nil)
			}
			updates[FolderBannerColorMetadataKey] = v
		}
		if input.BannerDesc != nil {
			v := strings.TrimSpace(*input.BannerDesc)
			if utf8.RuneCountInString(v) > maxFolderBannerDescRunes {
				return nil, serializer.NewError(serializer.CodeParamErr, fmt.Sprintf("Folder banner description must be <= %d characters", maxFolderBannerDescRunes), nil)
			}
			updates[FolderBannerDescMetadataKey] = v
		}
		if input.Template != nil {
			v := strings.ToLower(strings.TrimSpace(*input.Template))
			if !validFolderTemplates[v] {
				return nil, serializer.NewError(serializer.CodeParamErr, "Unsupported folder metadata template", nil)
			}
			updates[FolderTemplateMetadataKey] = v
		}
		if len(updates) == 0 {
			return nil, serializer.NewError(serializer.CodeParamErr, "At least one preference field or reset=true is required", nil)
		}
	}

	db := dep.DBClient()
	if err := upsertPublicMetadataKeys(ctx, db, target.ID, updates); err != nil {
		return nil, serializer.NewError(serializer.CodeDBError, "Failed to update folder preferences", err)
	}

	metaMap, err := loadFileMetadataMap(ctx, db, []int{target.ID})
	if err != nil {
		return nil, serializer.NewError(serializer.CodeDBError, "Failed to reload folder metadata", err)
	}
	meta := metaMap[target.ID]
	if meta == nil {
		meta = map[string]string{}
	}

	return &UpdateFolderPreferencesResponse{
		FileID: hashid.EncodeFileID(dep.HashIDEncoder(), target.ID),
		URI:    joinMyURI(vPath),
		Preferences: FolderPreferencesDTO{
			View:        meta[FolderViewMetadataKey],
			Sort:        meta[FolderSortMetadataKey],
			SortDir:     meta[FolderSortDirMetadataKey],
			BannerColor: meta[FolderBannerColorMetadataKey],
			BannerDesc:  meta[FolderBannerDescMetadataKey],
			Template:    meta[FolderTemplateMetadataKey],
		},
		Metadata: meta,
	}, nil
}

// UpdateFileMetadataTemplate batch-sets or clears public ext:meta:<field> structured attributes
// on an owned active file (zero schema change, strictly excluding trash and /vault).
func UpdateFileMetadataTemplate(ctx context.Context, input *UpdateFileMetadataTemplateInput) (*UpdateFileMetadataTemplateResponse, error) {
	dep, actor, patCtx, err := requireFileWriteActor(ctx)
	if err != nil {
		return nil, err
	}
	if input == nil {
		return nil, serializer.NewError(serializer.CodeParamErr, "Missing metadata template payload", nil)
	}
	if len(input.Fields) == 0 && len(input.Clear) == 0 {
		return nil, serializer.NewError(serializer.CodeParamErr, "At least one field or clear entry is required", nil)
	}
	if len(input.Fields) > maxMetaTemplateFieldsPerReq || len(input.Clear) > maxMetaTemplateFieldsPerReq {
		return nil, serializer.NewError(serializer.CodeParamErr, fmt.Sprintf("Too many metadata template fields (max %d)", maxMetaTemplateFieldsPerReq), nil)
	}

	target, vPath, err := resolveOwnedActiveTarget(ctx, dep, actor, patCtx, input.FileID, input.URI, false)
	if err != nil {
		return nil, err
	}

	updates := make(map[string]string, len(input.Fields)+len(input.Clear))
	for _, rawKey := range input.Clear {
		field, ok := normalizeMetaTemplateField(rawKey)
		if !ok {
			return nil, serializer.NewError(serializer.CodeParamErr, fmt.Sprintf("Invalid metadata field name: %q", rawKey), nil)
		}
		updates[MetaTemplatePrefix+field] = ""
	}
	for rawKey, rawVal := range input.Fields {
		field, ok := normalizeMetaTemplateField(rawKey)
		if !ok {
			return nil, serializer.NewError(serializer.CodeParamErr, fmt.Sprintf("Invalid metadata field name: %q", rawKey), nil)
		}
		val := strings.TrimSpace(rawVal)
		if utf8.RuneCountInString(val) > maxMetaTemplateValRunes {
			return nil, serializer.NewError(serializer.CodeParamErr, fmt.Sprintf("Metadata value for %q must be <= %d characters", field, maxMetaTemplateValRunes), nil)
		}
		updates[MetaTemplatePrefix+field] = val
	}

	db := dep.DBClient()
	if err := upsertPublicMetadataKeys(ctx, db, target.ID, updates); err != nil {
		return nil, serializer.NewError(serializer.CodeDBError, "Failed to update file metadata template", err)
	}

	metaMap, err := loadFileMetadataMap(ctx, db, []int{target.ID})
	if err != nil {
		return nil, serializer.NewError(serializer.CodeDBError, "Failed to reload file metadata", err)
	}
	meta := metaMap[target.ID]
	if meta == nil {
		meta = map[string]string{}
	}
	fields := make(map[string]string)
	for k, v := range meta {
		if strings.HasPrefix(k, MetaTemplatePrefix) {
			fields[strings.TrimPrefix(k, MetaTemplatePrefix)] = v
		}
	}

	return &UpdateFileMetadataTemplateResponse{
		FileID:   hashid.EncodeFileID(dep.HashIDEncoder(), target.ID),
		URI:      joinMyURI(vPath),
		Fields:   fields,
		Metadata: meta,
	}, nil
}

func requireFileWriteActor(ctx context.Context) (dependency.Dep, *ent.User, *pat.AuthContext, error) {
	dep, actor, err := requireAuthenticatedUser(ctx)
	if err != nil {
		return nil, nil, nil, err
	}
	var patCtx *pat.AuthContext
	if p := pat.FromContext(ctx); p != nil {
		if !p.HasScope(pat.ScopeFilesWrite) {
			return nil, nil, nil, serializer.NewError(serializer.CodeNoPermissionErr, "Personal access token lacks files:write scope", nil)
		}
		patCtx = p
	}
	if dep == nil || dep.DBClient() == nil {
		return nil, nil, nil, serializer.NewError(serializer.CodeInternalSetting, "Database client unavailable", nil)
	}
	return dep, actor, patCtx, nil
}

func normalizeMetaTemplateField(raw string) (string, bool) {
	trimmed := strings.TrimSpace(raw)
	trimmed = strings.TrimPrefix(trimmed, MetaTemplatePrefix)
	if !metaTemplateFieldRE.MatchString(trimmed) {
		return "", false
	}
	return trimmed, true
}

func isVaultProtectedPath(vPath string) bool {
	cleaned := path.Clean("/" + strings.TrimPrefix(vPath, "/"))
	return cleaned == "/vault" || strings.HasPrefix(cleaned, "/vault/")
}

func resolveOwnedActiveTarget(
	ctx context.Context,
	dep dependency.Dep,
	actor *ent.User,
	patCtx *pat.AuthContext,
	rawFileID string,
	rawURI string,
	requireFolder bool,
) (*ent.File, string, error) {
	fileIDStr := strings.TrimSpace(rawFileID)
	uriStr := strings.TrimSpace(rawURI)
	if fileIDStr == "" && uriStr == "" {
		return nil, "", serializer.NewError(serializer.CodeParamErr, "file_id or uri is required", nil)
	}

	db := dep.DBClient()
	hasher := dep.HashIDEncoder()
	activePaths, err := dep.FileClient().ActiveFolderVirtualPaths(ctx, actor.ID)
	if err != nil {
		return nil, "", serializer.NewError(serializer.CodeDBError, "Failed to resolve active folders", err)
	}
	folderIDByPath := make(map[string]int, len(activePaths))
	for fid, vp := range activePaths {
		folderIDByPath[path.Clean(vp)] = fid
	}

	var target *ent.File
	var vPath string

	if fileIDStr != "" {
		fid, dErr := hasher.Decode(fileIDStr, hashid.FileID)
		if dErr != nil {
			return nil, "", serializer.NewError(serializer.CodeNotFound, "Target not found", dErr)
		}
		f, qErr := db.File.Query().
			Where(
				file.ID(fid),
				file.OwnerID(actor.ID),
				file.IsSymbolic(false),
				file.DeletedAtIsNil(),
			).
			Only(ctx)
		if qErr != nil {
			if ent.IsNotFound(qErr) {
				return nil, "", serializer.NewError(serializer.CodeNotFound, "Target not found", qErr)
			}
			return nil, "", serializer.NewError(serializer.CodeDBError, "Failed to load target", qErr)
		}
		target = f
		if vp, ok := activePaths[target.ID]; ok && target.Type == int(types.FileTypeFolder) {
			vPath = vp
		} else {
			parentPath, active := activePaths[target.FileChildren]
			if !active {
				return nil, "", serializer.NewError(serializer.CodeNotFound, "Target not found", nil)
			}
			vPath = joinVirtualPath(parentPath, target.Name)
		}
	} else {
		parsed, uErr := fs.NewUriFromString(uriStr)
		if uErr != nil || parsed.FileSystem() != constants.FileSystemMy {
			return nil, "", serializer.NewError(serializer.CodeParamErr, "Only my-filesystem URIs are supported", uErr)
		}
		cleaned := path.Clean("/" + strings.TrimPrefix(parsed.Path(), "/"))
		if cleaned == "/" {
			rootID, ok := folderIDByPath["/"]
			if !ok {
				return nil, "", serializer.NewError(serializer.CodeNotFound, "Root folder not found", nil)
			}
			f, qErr := db.File.Query().
				Where(file.ID(rootID), file.OwnerID(actor.ID), file.DeletedAtIsNil()).
				Only(ctx)
			if qErr != nil {
				return nil, "", serializer.NewError(serializer.CodeNotFound, "Root folder not found", qErr)
			}
			target = f
			vPath = "/"
		} else {
			parentPath := path.Clean(path.Dir(cleaned))
			name := path.Base(cleaned)
			parentID, ok := folderIDByPath[parentPath]
			if !ok {
				return nil, "", serializer.NewError(serializer.CodeNotFound, "Target not found", nil)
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
					return nil, "", serializer.NewError(serializer.CodeNotFound, "Target not found", qErr)
				}
				return nil, "", serializer.NewError(serializer.CodeDBError, "Failed to load target by URI", qErr)
			}
			target = f
			vPath = cleaned
		}
	}

	if target == nil || target.OwnerID != actor.ID || target.DeletedAt != nil || target.IsSymbolic {
		return nil, "", serializer.NewError(serializer.CodeNotFound, "Target not found", nil)
	}
	if isVaultProtectedPath(vPath) {
		return nil, "", serializer.NewError(serializer.CodeNoPermissionErr, "Zero-knowledge /vault paths cannot be modified", nil)
	}
	if patCtx != nil && !patCtx.AllowsPath(vPath) {
		return nil, "", serializer.NewError(serializer.CodeNoPermissionErr, "Target is outside token path_prefix boundary", nil)
	}

	// Explicitly reject items inside trash even if a stale folder edge existed.
	restoreCount, err := db.Metadata.Query().
		Where(metadata.FileID(target.ID), metadata.NameEQ("sys:restore_uri"), metadata.DeletedAtIsNil()).
		Count(ctx)
	if err == nil && restoreCount > 0 {
		return nil, "", serializer.NewError(serializer.CodeNoPermissionErr, "Trashed items cannot be modified", nil)
	}

	if requireFolder && target.Type != int(types.FileTypeFolder) {
		return nil, "", serializer.NewError(serializer.CodeParamErr, "Target must be a folder", nil)
	}
	if !requireFolder && target.Type != int(types.FileTypeFile) {
		return nil, "", serializer.NewError(serializer.CodeParamErr, "Target must be a file", nil)
	}

	return target, vPath, nil
}

// upsertPublicMetadataKeys physically purges existing rows (including soft-deleted rows) for the
// specified keys before inserting non-empty public rows, preventing unique (file_id, name) conflicts
// across SQLite, MySQL/MariaDB, and PostgreSQL.
func upsertPublicMetadataKeys(ctx context.Context, db *ent.Client, fileID int, updates map[string]string) error {
	if len(updates) == 0 {
		return nil
	}
	keys := make([]string, 0, len(updates))
	for k := range updates {
		keys = append(keys, k)
	}
	if _, err := db.Metadata.Delete().
		Where(
			metadata.FileID(fileID),
			metadata.NameIn(keys...),
		).
		Exec(schema.SkipSoftDelete(ctx)); err != nil {
		return err
	}
	for k, v := range updates {
		if v == "" {
			continue
		}
		if _, err := db.Metadata.Create().
			SetFileID(fileID).
			SetName(k).
			SetValue(v).
			SetIsPublic(true).
			Save(ctx); err != nil {
			return err
		}
	}
	return nil
}
