package ext

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"time"

	"github.com/wzf2000/pagenest-drive/application/constants"
	"github.com/wzf2000/pagenest-drive/application/dependency"
	"github.com/wzf2000/pagenest-drive/ent"
	"github.com/wzf2000/pagenest-drive/inventory"
	"github.com/wzf2000/pagenest-drive/inventory/types"
	"github.com/wzf2000/pagenest-drive/pkg/filemanager/fs"
	"github.com/wzf2000/pagenest-drive/pkg/filemanager/manager"
	"github.com/wzf2000/pagenest-drive/pkg/filing"
	"github.com/wzf2000/pagenest-drive/pkg/hashid"
	"github.com/wzf2000/pagenest-drive/pkg/pat"
	"github.com/wzf2000/pagenest-drive/pkg/serializer"
)

type (
	FilingRuleDTO struct {
		ID             string   `json:"id"`
		FolderID       string   `json:"folder_id"`
		FolderURI      string   `json:"folder_uri"`
		Name           string   `json:"name"`
		Enabled        bool     `json:"enabled"`
		Priority       int      `json:"priority"`
		Extensions     []string `json:"extensions"`
		NamePattern    string   `json:"name_pattern"`
		TargetTemplate string   `json:"target_template"`
		CreatedAt      int64    `json:"created_at"`
		UpdatedAt      int64    `json:"updated_at"`
	}

	FilingRuleListResponse struct {
		Items []FilingRuleDTO `json:"items"`
	}

	CreateFilingRuleInput struct {
		FolderURI      string   `json:"folder_uri" binding:"required"`
		Name           string   `json:"name" binding:"required,min=1,max=128"`
		Enabled        *bool    `json:"enabled"`
		Priority       int      `json:"priority"`
		Extensions     []string `json:"extensions"`
		NamePattern    string   `json:"name_pattern"`
		TargetTemplate string   `json:"target_template" binding:"required"`
	}

	UpdateFilingRuleInput struct {
		Name           *string   `json:"name"`
		Enabled        *bool     `json:"enabled"`
		Priority       *int      `json:"priority"`
		Extensions     *[]string `json:"extensions"`
		NamePattern    *string   `json:"name_pattern"`
		TargetTemplate *string   `json:"target_template"`
	}

	PreviewFilingRuleInput struct {
		FolderURI       string   `json:"folder_uri" binding:"required"`
		Extensions      []string `json:"extensions"`
		NamePattern     string   `json:"name_pattern"`
		TargetTemplate  string   `json:"target_template" binding:"required"`
		SampleFilenames []string `json:"sample_filenames"`
	}

	PreviewFilingRuleItem struct {
		FileName      string `json:"file_name"`
		Matched       bool   `json:"matched"`
		TargetSubpath string `json:"target_subpath,omitempty"`
		TargetURI     string `json:"target_uri,omitempty"`
	}

	PreviewFilingRuleResponse struct {
		FolderURI string                  `json:"folder_uri"`
		Items     []PreviewFilingRuleItem `json:"items"`
	}
)

func filingRuleStoreFromCtx(ctx context.Context) (dependency.Dep, *inventory.FilingRuleStore, error) {
	dep := dependency.FromContext(ctx)
	if dep == nil || dep.DBClient() == nil {
		return nil, nil, serializer.NewError(serializer.CodeInternalSetting, "Database client unavailable", nil)
	}
	return dep, inventory.NewFilingRuleStore(dep.DBClient()), nil
}

// ListFilingRules lists auto-filing rules owned by the current user, optionally filtered by folderURI.
func ListFilingRules(ctx context.Context, folderURI string) (*FilingRuleListResponse, error) {
	dep, actor, err := requireAuthenticatedUser(ctx)
	if err != nil {
		return nil, err
	}
	if p := pat.FromContext(ctx); p != nil && !p.HasScope(pat.ScopeFilesRead) {
		return nil, serializer.NewError(serializer.CodeNoPermissionErr, "Personal access token lacks files:read scope", nil)
	}
	store := inventory.NewFilingRuleStore(dep.DBClient())
	if dep.DBClient() == nil {
		return nil, serializer.NewError(serializer.CodeInternalSetting, "Database client unavailable", nil)
	}

	folderID := 0
	if trimmed := strings.TrimSpace(folderURI); trimmed != "" {
		resolvedID, _, err := resolveOwnedMyFolder(ctx, dep, actor, trimmed)
		if err != nil {
			return nil, err
		}
		folderID = resolvedID
	}

	recs, err := store.ListRules(ctx, actor.ID, folderID)
	if err != nil {
		return nil, serializer.NewError(serializer.CodeDBError, "Failed to list filing rules", err)
	}

	hasher := dep.HashIDEncoder()
	items := make([]FilingRuleDTO, 0, len(recs))
	for _, r := range recs {
		items = append(items, toFilingRuleDTO(hasher, r))
	}
	return &FilingRuleListResponse{Items: items}, nil
}

// CreateFilingRule creates an opt-in auto-filing rule scoped to an owned folder.
func CreateFilingRule(ctx context.Context, input *CreateFilingRuleInput) (*FilingRuleDTO, error) {
	dep, actor, err := requireAuthenticatedUser(ctx)
	if err != nil {
		return nil, err
	}
	if p := pat.FromContext(ctx); p != nil && !p.HasScope(pat.ScopeFilesWrite) {
		return nil, serializer.NewError(serializer.CodeNoPermissionErr, "Personal access token lacks files:write scope", nil)
	}
	if input == nil {
		return nil, serializer.NewError(serializer.CodeParamErr, "Missing filing rule payload", nil)
	}

	folderID, folderURI, err := resolveOwnedMyFolder(ctx, dep, actor, input.FolderURI)
	if err != nil {
		return nil, err
	}

	name := strings.TrimSpace(input.Name)
	if name == "" || len(name) > 128 {
		return nil, serializer.NewError(serializer.CodeParamErr, "Rule name must be between 1 and 128 characters", nil)
	}

	exts := filing.NormalizeExtensions(input.Extensions)
	namePattern := strings.TrimSpace(input.NamePattern)
	if len(exts) == 0 && namePattern == "" {
		return nil, serializer.NewError(serializer.CodeParamErr, "Specify at least one file extension or filename pattern", nil)
	}
	if err := filing.ValidateNamePattern(namePattern); err != nil {
		return nil, serializer.NewError(serializer.CodeParamErr, err.Error(), err)
	}
	targetTemplate := strings.TrimSpace(input.TargetTemplate)
	if err := filing.ValidateTargetTemplate(targetTemplate); err != nil {
		return nil, serializer.NewError(serializer.CodeParamErr, err.Error(), err)
	}

	priority := input.Priority
	if priority <= 0 {
		priority = 100
	}
	if priority > 10000 {
		priority = 10000
	}
	enabled := true
	if input.Enabled != nil {
		enabled = *input.Enabled
	}

	extsJSONBytes, _ := json.Marshal(exts)
	_, store, err := filingRuleStoreFromCtx(ctx)
	if err != nil {
		return nil, err
	}
	created, err := store.CreateRule(ctx, &inventory.FilingRuleRecord{
		UserID:         actor.ID,
		FolderID:       folderID,
		FolderURI:      folderURI.String(),
		Name:           name,
		Enabled:        enabled,
		Priority:       priority,
		ExtensionsJSON: string(extsJSONBytes),
		NamePattern:    namePattern,
		TargetTemplate: targetTemplate,
	})
	if err != nil {
		return nil, serializer.NewError(serializer.CodeDBError, "Failed to create filing rule", err)
	}

	filing.InvalidateUserCache(dep, actor.ID, folderID)
	dto := toFilingRuleDTO(dep.HashIDEncoder(), created)
	return &dto, nil
}

// UpdateFilingRule modifies an existing filing rule owned by the current user.
func UpdateFilingRule(ctx context.Context, id string, input *UpdateFilingRuleInput) (*FilingRuleDTO, error) {
	dep, actor, err := requireAuthenticatedUser(ctx)
	if err != nil {
		return nil, err
	}
	if p := pat.FromContext(ctx); p != nil && !p.HasScope(pat.ScopeFilesWrite) {
		return nil, serializer.NewError(serializer.CodeNoPermissionErr, "Personal access token lacks files:write scope", nil)
	}
	if input == nil {
		return nil, serializer.NewError(serializer.CodeParamErr, "Missing filing rule update payload", nil)
	}

	_, store, err := filingRuleStoreFromCtx(ctx)
	if err != nil {
		return nil, err
	}
	existing, err := store.GetRule(ctx, actor.ID, strings.TrimSpace(id))
	if err != nil {
		if errors.Is(err, inventory.ErrFilingRuleNotFound) {
			return nil, serializer.NewError(serializer.CodeNotFound, "Filing rule not found", err)
		}
		return nil, serializer.NewError(serializer.CodeDBError, "Failed to load filing rule", err)
	}

	if input.Name != nil {
		trimmed := strings.TrimSpace(*input.Name)
		if trimmed == "" || len(trimmed) > 128 {
			return nil, serializer.NewError(serializer.CodeParamErr, "Rule name must be between 1 and 128 characters", nil)
		}
		existing.Name = trimmed
	}
	if input.Enabled != nil {
		existing.Enabled = *input.Enabled
	}
	if input.Priority != nil {
		p := *input.Priority
		if p <= 0 {
			p = 1
		}
		if p > 10000 {
			p = 10000
		}
		existing.Priority = p
	}
	var currentExts []string
	if existing.ExtensionsJSON != "" {
		_ = json.Unmarshal([]byte(existing.ExtensionsJSON), &currentExts)
	}
	if input.Extensions != nil {
		currentExts = filing.NormalizeExtensions(*input.Extensions)
		raw, _ := json.Marshal(currentExts)
		existing.ExtensionsJSON = string(raw)
	}
	if input.NamePattern != nil {
		trimmed := strings.TrimSpace(*input.NamePattern)
		if err := filing.ValidateNamePattern(trimmed); err != nil {
			return nil, serializer.NewError(serializer.CodeParamErr, err.Error(), err)
		}
		existing.NamePattern = trimmed
	}
	if len(currentExts) == 0 && strings.TrimSpace(existing.NamePattern) == "" {
		return nil, serializer.NewError(serializer.CodeParamErr, "Specify at least one file extension or filename pattern", nil)
	}
	if input.TargetTemplate != nil {
		trimmed := strings.TrimSpace(*input.TargetTemplate)
		if err := filing.ValidateTargetTemplate(trimmed); err != nil {
			return nil, serializer.NewError(serializer.CodeParamErr, err.Error(), err)
		}
		existing.TargetTemplate = trimmed
	}

	updated, err := store.UpdateRule(ctx, existing)
	if err != nil {
		if errors.Is(err, inventory.ErrFilingRuleNotFound) {
			return nil, serializer.NewError(serializer.CodeNotFound, "Filing rule not found", err)
		}
		return nil, serializer.NewError(serializer.CodeDBError, "Failed to update filing rule", err)
	}

	filing.InvalidateUserCache(dep, actor.ID, existing.FolderID)
	dto := toFilingRuleDTO(dep.HashIDEncoder(), updated)
	return &dto, nil
}

// DeleteFilingRule removes a filing rule owned by the current user.
func DeleteFilingRule(ctx context.Context, id string) error {
	dep, actor, err := requireAuthenticatedUser(ctx)
	if err != nil {
		return err
	}
	if p := pat.FromContext(ctx); p != nil && !p.HasScope(pat.ScopeFilesWrite) {
		return serializer.NewError(serializer.CodeNoPermissionErr, "Personal access token lacks files:write scope", nil)
	}
	_, store, err := filingRuleStoreFromCtx(ctx)
	if err != nil {
		return err
	}
	existing, getErr := store.GetRule(ctx, actor.ID, strings.TrimSpace(id))
	if getErr != nil {
		if errors.Is(getErr, inventory.ErrFilingRuleNotFound) {
			return serializer.NewError(serializer.CodeNotFound, "Filing rule not found", getErr)
		}
		return serializer.NewError(serializer.CodeDBError, "Failed to load filing rule", getErr)
	}
	if err := store.DeleteRule(ctx, actor.ID, existing.ID); err != nil {
		if errors.Is(err, inventory.ErrFilingRuleNotFound) {
			return serializer.NewError(serializer.CodeNotFound, "Filing rule not found", err)
		}
		return serializer.NewError(serializer.CodeDBError, "Failed to delete filing rule", err)
	}
	filing.InvalidateUserCache(dep, actor.ID, existing.FolderID)
	return nil
}

// PreviewFilingRule evaluates rule matching and template rendering against existing files in folderURI
// and/or caller-supplied sample filenames without modifying any files or folders.
func PreviewFilingRule(ctx context.Context, input *PreviewFilingRuleInput) (*PreviewFilingRuleResponse, error) {
	dep, actor, err := requireAuthenticatedUser(ctx)
	if err != nil {
		return nil, err
	}
	if p := pat.FromContext(ctx); p != nil && !p.HasScope(pat.ScopeFilesRead) {
		return nil, serializer.NewError(serializer.CodeNoPermissionErr, "Personal access token lacks files:read scope", nil)
	}
	if input == nil {
		return nil, serializer.NewError(serializer.CodeParamErr, "Missing preview payload", nil)
	}

	_, folderURI, err := resolveOwnedMyFolder(ctx, dep, actor, input.FolderURI)
	if err != nil {
		return nil, err
	}

	exts := filing.NormalizeExtensions(input.Extensions)
	namePattern := strings.TrimSpace(input.NamePattern)
	if len(exts) == 0 && namePattern == "" {
		return nil, serializer.NewError(serializer.CodeParamErr, "Specify at least one file extension or filename pattern", nil)
	}
	if err := filing.ValidateNamePattern(namePattern); err != nil {
		return nil, serializer.NewError(serializer.CodeParamErr, err.Error(), err)
	}
	targetTemplate := strings.TrimSpace(input.TargetTemplate)
	if err := filing.ValidateTargetTemplate(targetTemplate); err != nil {
		return nil, serializer.NewError(serializer.CodeParamErr, err.Error(), err)
	}

	var candidateNames []string
	seenNames := make(map[string]struct{})
	for _, sample := range input.SampleFilenames {
		trimmed := strings.TrimSpace(sample)
		if trimmed == "" || len(trimmed) > 255 {
			continue
		}
		if _, dup := seenNames[trimmed]; !dup {
			seenNames[trimmed] = struct{}{}
			candidateNames = append(candidateNames, trimmed)
		}
		if len(candidateNames) >= 50 {
			break
		}
	}

	if len(candidateNames) == 0 {
		m := manager.NewFileManager(dep, actor)
		defer m.Recycle()
		_, listed, listErr := m.List(ctx, folderURI, &manager.ListArgs{Page: 0, PageSize: 50})
		if listErr == nil && listed != nil {
			for _, f := range listed.Files {
				if f.Type() != types.FileTypeFile || f.IsSymbolic() {
					continue
				}
				if _, dup := seenNames[f.Name()]; !dup {
					seenNames[f.Name()] = struct{}{}
					candidateNames = append(candidateNames, f.Name())
				}
			}
		}
	}

	now := time.Now()
	items := make([]PreviewFilingRuleItem, 0, len(candidateNames))
	for _, name := range candidateNames {
		matched := filing.MatchFileName(name, exts, namePattern)
		item := PreviewFilingRuleItem{
			FileName: name,
			Matched:  matched,
		}
		if matched {
			if sub, rErr := filing.RenderTargetTemplate(targetTemplate, name, now); rErr == nil {
				item.TargetSubpath = sub
				item.TargetURI = folderURI.JoinRaw(sub).Join(name).String()
			}
		}
		items = append(items, item)
	}

	return &PreviewFilingRuleResponse{
		FolderURI: folderURI.String(),
		Items:     items,
	}, nil
}

func resolveOwnedMyFolder(ctx context.Context, dep dependency.Dep, actor *ent.User, rawURI string) (int, *fs.URI, error) {
	uri, err := fs.NewUriFromString(strings.TrimSpace(rawURI))
	if err != nil || uri.FileSystem() != constants.FileSystemMy {
		return 0, nil, serializer.NewError(serializer.CodeParamErr, "Target folder must be in your drive", err)
	}
	if p := pat.FromContext(ctx); p != nil && !p.AllowsPath(uri.Path()) {
		return 0, nil, serializer.NewError(serializer.CodeNoPermissionErr, "Target folder is outside token path_prefix boundary", nil)
	}

	m := manager.NewFileManager(dep, actor)
	defer m.Recycle()
	target, err := m.Get(ctx, uri)
	if err != nil {
		return 0, nil, serializer.NewError(serializer.CodeNotFound, "Target folder not found", err)
	}
	if target.OwnerID() != actor.ID || target.Type() != types.FileTypeFolder || target.IsSymbolic() {
		return 0, nil, serializer.NewError(serializer.CodeNoPermissionErr, "Target must be an owned folder", nil)
	}
	copiedURI, parseErr := fs.NewUriFromString(target.Uri(false).String())
	if parseErr != nil {
		copiedURI = uri
	}
	return target.ID(), copiedURI, nil
}

func toFilingRuleDTO(hasher hashid.Encoder, rec *inventory.FilingRuleRecord) FilingRuleDTO {
	var exts []string
	if rec.ExtensionsJSON != "" {
		_ = json.Unmarshal([]byte(rec.ExtensionsJSON), &exts)
	}
	if exts == nil {
		exts = []string{}
	}
	return FilingRuleDTO{
		ID:             rec.ID,
		FolderID:       hashid.EncodeFileID(hasher, rec.FolderID),
		FolderURI:      rec.FolderURI,
		Name:           rec.Name,
		Enabled:        rec.Enabled,
		Priority:       rec.Priority,
		Extensions:     exts,
		NamePattern:    rec.NamePattern,
		TargetTemplate: rec.TargetTemplate,
		CreatedAt:      rec.CreatedAt,
		UpdatedAt:      rec.UpdatedAt,
	}
}
