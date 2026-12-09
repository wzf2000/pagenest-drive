package ext

import (
	"context"
	"path/filepath"
	"strings"
	"time"

	"github.com/wzf2000/pagenest-drive/application/dependency"
	"github.com/wzf2000/pagenest-drive/ent"
	"github.com/wzf2000/pagenest-drive/ent/metadata"
	"github.com/wzf2000/pagenest-drive/inventory"
	"github.com/wzf2000/pagenest-drive/inventory/types"
	"github.com/wzf2000/pagenest-drive/pkg/filemanager/fs"
	"github.com/wzf2000/pagenest-drive/pkg/hashid"
	"github.com/wzf2000/pagenest-drive/pkg/pat"
	"github.com/wzf2000/pagenest-drive/pkg/search"
	"github.com/wzf2000/pagenest-drive/pkg/serializer"
)

type (
	FullTextSearchInput struct {
		Query      string
		Extensions []string
		MinSize    int64
		MaxSize    int64
		Days       int
		Page       int
		PageSize   int
	}

	SearchFileItemDTO struct {
		Type          int               `json:"type"`
		ID            string            `json:"id"`
		Name          string            `json:"name"`
		CreatedAt     time.Time         `json:"created_at"`
		UpdatedAt     time.Time         `json:"updated_at"`
		Size          int64             `json:"size"`
		Metadata      map[string]string `json:"metadata"`
		Path          string            `json:"path"`
		Owned         bool              `json:"owned"`
		PrimaryEntity string            `json:"primary_entity,omitempty"`

		VirtualPath  string   `json:"virtual_path"`
		ParentPath   string   `json:"parent_path"`
		ParentURI    string   `json:"parent_uri"`
		Ext          string   `json:"ext"`
		Snippet      string   `json:"snippet,omitempty"`
		SnippetText  string   `json:"snippet_text,omitempty"`
		MatchedTerms []string `json:"matched_terms,omitempty"`
		MatchIn      string   `json:"match_in,omitempty"`
		Extractor    string   `json:"extractor,omitempty"`
		Score        float64  `json:"score,omitempty"`
	}

	FullTextSearchResponse struct {
		Items    []SearchFileItemDTO `json:"items"`
		Total    int                 `json:"total"`
		Page     int                 `json:"page"`
		PageSize int                 `json:"page_size"`
		Provider string              `json:"provider"`
	}

	SearchReindexResponse struct {
		Started bool          `json:"started"`
		Stats   *search.Stats `json:"stats,omitempty"`
	}
)

func requireAuthenticatedUser(c context.Context) (dependency.Dep, *ent.User, error) {
	dep := dependency.FromContext(c)
	actor := inventory.UserFromContext(c)
	if actor == nil || inventory.IsAnonymousUser(actor) {
		return nil, nil, serializer.NewError(serializer.CodeCheckLogin, "Login required", nil)
	}
	return dep, actor, nil
}

// FullTextSearch runs owner-scoped full-text and metadata filtering via SearchProvider.
func FullTextSearch(c context.Context, req *FullTextSearchInput) (*FullTextSearchResponse, error) {
	dep, actor, err := requireAuthenticatedUser(c)
	if err != nil {
		return nil, err
	}

	var pathPrefix string
	if patCtx := pat.FromContext(c); patCtx != nil {
		if !patCtx.HasScope(pat.ScopeSearchRead) {
			return nil, serializer.NewError(serializer.CodeNoPermissionErr, "Personal access token missing search:read scope", nil)
		}
		pathPrefix = patCtx.PathPrefix
	}

	provider := dep.SearchProvider()
	if provider == nil {
		return nil, serializer.NewError(serializer.CodeInternalSetting, "Search provider is unavailable", nil)
	}

	if req == nil {
		req = &FullTextSearchInput{}
	}
	if req.MinSize < 0 || req.MaxSize < 0 || req.Days < 0 {
		return nil, serializer.NewError(serializer.CodeParamErr, "Filter bounds cannot be negative", nil)
	}
	if req.MinSize > 0 && req.MaxSize > 0 && req.MinSize > req.MaxSize {
		return nil, serializer.NewError(serializer.CodeParamErr, "min_size cannot exceed max_size", nil)
	}

	res, err := provider.Search(c, &search.Query{
		OwnerID:      actor.ID,
		Keyword:      req.Query,
		Extensions:   normalizeExtensionsList(req.Extensions),
		MinSize:      req.MinSize,
		MaxSize:      req.MaxSize,
		ModifiedDays: req.Days,
		PathPrefix:   pathPrefix,
		Page:         req.Page,
		PageSize:     req.PageSize,
	})
	if err != nil {
		return nil, serializer.NewError(serializer.CodeDBError, "Failed to execute full-text search", err)
	}

	fileIDs := make([]int, 0, len(res.Hits))
	for _, h := range res.Hits {
		fileIDs = append(fileIDs, h.FileID)
	}
	metaMap, err := loadFileMetadataMap(c, dep.DBClient(), fileIDs)
	if err != nil {
		return nil, serializer.NewError(serializer.CodeDBError, "Failed to load file metadata", err)
	}

	hasher := dep.HashIDEncoder()
	items := make([]SearchFileItemDTO, 0, len(res.Hits))
	for _, h := range res.Hits {
		dto := SearchFileItemDTO{
			Type:         int(types.FileTypeFile),
			ID:           hashid.EncodeFileID(hasher, h.FileID),
			Name:         h.FileName,
			CreatedAt:    h.CreatedAt,
			UpdatedAt:    h.UpdatedAt,
			Size:         h.Size,
			Metadata:     metaMap[h.FileID],
			Path:         joinMyURI(h.VirtualPath),
			Owned:        true,
			VirtualPath:  h.VirtualPath,
			ParentPath:   h.ParentPath,
			ParentURI:    joinMyURI(h.ParentPath),
			Ext:          h.Ext,
			Snippet:      h.Snippet,
			SnippetText:  h.SnippetText,
			MatchedTerms: h.MatchedTerms,
			MatchIn:      h.MatchIn,
			Extractor:    h.Extractor,
			Score:        h.Score,
		}
		if dto.Metadata == nil {
			dto.Metadata = map[string]string{}
		}
		if h.PrimaryEntityID > 0 {
			dto.PrimaryEntity = hashid.EncodeEntityID(hasher, h.PrimaryEntityID)
		}
		items = append(items, dto)
	}

	return &FullTextSearchResponse{
		Items:    items,
		Total:    res.Total,
		Page:     res.Page,
		PageSize: res.PageSize,
		Provider: res.Provider,
	}, nil
}

// TriggerSearchReindex starts a bounded background reindex for the current user's files.
func TriggerSearchReindex(c context.Context) (*SearchReindexResponse, error) {
	dep, actor, err := requireAuthenticatedUser(c)
	if err != nil {
		return nil, err
	}
	if patCtx := pat.FromContext(c); patCtx != nil && !patCtx.HasScope(pat.ScopeSearchRead) {
		return nil, serializer.NewError(serializer.CodeNoPermissionErr, "Personal access token missing search:read scope", nil)
	}

	indexer := dep.SearchIndexer()
	if indexer == nil {
		return nil, serializer.NewError(serializer.CodeInternalSetting, "Search indexer is unavailable", nil)
	}

	started := indexer.StartReindex(c, actor.ID)
	stats, err := indexer.Stats(c, actor.ID)
	if err != nil {
		return nil, serializer.NewError(serializer.CodeDBError, "Failed to load search index stats", err)
	}

	return &SearchReindexResponse{
		Started: started,
		Stats:   stats,
	}, nil
}

// GetSearchStats returns current user's indexed file count, active provider name, and reindex status.
func GetSearchStats(c context.Context) (*search.Stats, error) {
	dep, actor, err := requireAuthenticatedUser(c)
	if err != nil {
		return nil, err
	}
	if patCtx := pat.FromContext(c); patCtx != nil && !patCtx.HasScope(pat.ScopeSearchRead) {
		return nil, serializer.NewError(serializer.CodeNoPermissionErr, "Personal access token missing search:read scope", nil)
	}

	if indexer := dep.SearchIndexer(); indexer != nil {
		stats, err := indexer.Stats(c, actor.ID)
		if err != nil {
			return nil, serializer.NewError(serializer.CodeDBError, "Failed to load search index stats", err)
		}
		return stats, nil
	}

	if provider := dep.SearchProvider(); provider != nil {
		stats, err := provider.Stats(c, actor.ID)
		if err != nil {
			return nil, serializer.NewError(serializer.CodeDBError, "Failed to load search index stats", err)
		}
		return stats, nil
	}

	return nil, serializer.NewError(serializer.CodeInternalSetting, "Search provider is unavailable", nil)
}

func joinMyURI(virtualPath string) string {
	base, err := fs.NewUriFromString(fs.NewMyUri(""))
	if err != nil {
		return fs.NewMyUri("") + virtualPath
	}
	trimmed := strings.TrimPrefix(virtualPath, "/")
	if trimmed == "" {
		return base.String()
	}
	return base.JoinRaw(trimmed).String()
}

func normalizeExtensionsList(exts []string) []string {
	if len(exts) == 0 {
		return nil
	}
	seen := make(map[string]struct{}, len(exts))
	out := make([]string, 0, len(exts))
	for _, raw := range exts {
		for _, part := range strings.Split(raw, ",") {
			ext := strings.ToLower(strings.TrimPrefix(strings.TrimSpace(part), "."))
			if ext == "" {
				continue
			}
			if _, ok := seen[ext]; !ok {
				seen[ext] = struct{}{}
				out = append(out, ext)
			}
		}
	}
	return out
}

func fileExtLower(name string) string {
	return strings.TrimPrefix(strings.ToLower(filepath.Ext(name)), ".")
}

func loadFileMetadataMap(ctx context.Context, db *ent.Client, fileIDs []int) (map[int]map[string]string, error) {
	out := make(map[int]map[string]string, len(fileIDs))
	if db == nil || len(fileIDs) == 0 {
		return out, nil
	}
	rows, err := db.Metadata.Query().
		Where(metadata.FileIDIn(fileIDs...), metadata.DeletedAtIsNil()).
		All(ctx)
	if err != nil {
		return nil, err
	}
	for _, row := range rows {
		m := out[row.FileID]
		if m == nil {
			m = make(map[string]string)
			out[row.FileID] = m
		}
		m[row.Name] = row.Value
	}
	return out, nil
}
