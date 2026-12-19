package ext

import (
	"context"
	"errors"
	"path"
	"sort"
	"strings"
	"time"

	"entgo.io/ent/dialect/sql"
	"github.com/wzf2000/pagenest-drive/application/dependency"
	"github.com/wzf2000/pagenest-drive/ent"
	"github.com/wzf2000/pagenest-drive/ent/file"
	"github.com/wzf2000/pagenest-drive/ent/metadata"
	"github.com/wzf2000/pagenest-drive/inventory"
	"github.com/wzf2000/pagenest-drive/inventory/types"
	"github.com/wzf2000/pagenest-drive/pkg/hashid"
	"github.com/wzf2000/pagenest-drive/pkg/search"
	"github.com/wzf2000/pagenest-drive/pkg/serializer"
)

const (
	PresetSmartViewRecentDocs    = "preset:recent-docs"
	PresetSmartViewLargeFiles    = "preset:large-files"
	PresetSmartViewMarkdownNotes = "preset:markdown-notes"
	PresetSmartViewPDFLibrary    = "preset:pdf-library"
)

type (
	SmartViewDTO struct {
		ID        string               `json:"id"`
		Name      string               `json:"name"`
		Icon      string               `json:"icon,omitempty"`
		Color     string               `json:"color,omitempty"`
		Pinned    bool                 `json:"pinned"`
		SortOrder int                  `json:"sort_order"`
		IsPreset  bool                 `json:"is_preset"`
		Query     types.SmartViewQuery `json:"query"`
		CreatedAt *time.Time           `json:"created_at,omitempty"`
		UpdatedAt *time.Time           `json:"updated_at,omitempty"`
	}

	SmartViewListResponse struct {
		Items []SmartViewDTO `json:"items"`
	}

	CreateSmartViewInput struct {
		Name      string                `json:"name"`
		Icon      string                `json:"icon"`
		Color     string                `json:"color"`
		Pinned    bool                  `json:"pinned"`
		SortOrder int                   `json:"sort_order"`
		Query     *types.SmartViewQuery `json:"query"`
	}

	UpdateSmartViewInput struct {
		Name      *string               `json:"name"`
		Icon      *string               `json:"icon"`
		Color     *string               `json:"color"`
		Pinned    *bool                 `json:"pinned"`
		SortOrder *int                  `json:"sort_order"`
		Query     *types.SmartViewQuery `json:"query"`
	}

	SmartViewFilesResponse struct {
		View     *SmartViewDTO       `json:"view,omitempty"`
		Items    []SearchFileItemDTO `json:"items"`
		Total    int                 `json:"total"`
		Page     int                 `json:"page"`
		PageSize int                 `json:"page_size"`
	}
)

var builtInPresetSmartViews = []SmartViewDTO{
	{
		ID:        PresetSmartViewRecentDocs,
		Name:      "Recent Documents",
		Icon:      "doc",
		Color:     "#355848",
		Pinned:    true,
		SortOrder: -40,
		IsPreset:  true,
		Query: types.SmartViewQuery{
			Category:      "document",
			ModifiedDays:  30,
			SortBy:        "updated_at",
			SortDirection: "desc",
		},
	},
	{
		ID:        PresetSmartViewLargeFiles,
		Name:      "Large Files (> 50 MB)",
		Icon:      "database",
		Color:     "#8C5A2B",
		Pinned:    true,
		SortOrder: -30,
		IsPreset:  true,
		Query: types.SmartViewQuery{
			MinSize:       50 * 1024 * 1024,
			SortBy:        "size",
			SortDirection: "desc",
		},
	},
	{
		ID:        PresetSmartViewMarkdownNotes,
		Name:      "Markdown & Notes",
		Icon:      "markdown",
		Color:     "#2F5D62",
		Pinned:    true,
		SortOrder: -20,
		IsPreset:  true,
		Query: types.SmartViewQuery{
			Extensions:    []string{"md", "markdown", "mdx", "txt"},
			SortBy:        "updated_at",
			SortDirection: "desc",
		},
	},
	{
		ID:        PresetSmartViewPDFLibrary,
		Name:      "PDF Library",
		Icon:      "pdf",
		Color:     "#9A3B3B",
		Pinned:    true,
		SortOrder: -10,
		IsPreset:  true,
		Query: types.SmartViewQuery{
			Extensions:    []string{"pdf"},
			SortBy:        "updated_at",
			SortDirection: "desc",
		},
	},
}

func findPresetSmartView(id string) (SmartViewDTO, bool) {
	for _, p := range builtInPresetSmartViews {
		if p.ID == id {
			return cloneSmartViewDTO(p), true
		}
	}
	return SmartViewDTO{}, false
}

func cloneSmartViewDTO(in SmartViewDTO) SmartViewDTO {
	out := in
	out.Query.Extensions = append([]string(nil), in.Query.Extensions...)
	out.Query.Tags = append([]string(nil), in.Query.Tags...)
	if in.Query.Metadata != nil {
		out.Query.Metadata = make(map[string]string, len(in.Query.Metadata))
		for k, v := range in.Query.Metadata {
			out.Query.Metadata[k] = v
		}
	}
	return out
}

func smartViewEntityToDTO(hasher hashid.Encoder, sv *ent.SmartView) SmartViewDTO {
	q := types.SmartViewQuery{}
	if sv.Query != nil {
		q = *sv.Query
	}
	created := sv.CreatedAt
	updated := sv.UpdatedAt
	return SmartViewDTO{
		ID:        hashid.EncodeSmartViewID(hasher, sv.ID),
		Name:      sv.Name,
		Icon:      sv.Icon,
		Color:     sv.Color,
		Pinned:    sv.Pinned,
		SortOrder: sv.SortOrder,
		IsPreset:  false,
		Query:     q,
		CreatedAt: &created,
		UpdatedAt: &updated,
	}
}

func sanitizeSmartViewQuery(raw *types.SmartViewQuery) (*types.SmartViewQuery, error) {
	if raw == nil {
		return &types.SmartViewQuery{SortBy: "updated_at", SortDirection: "desc"}, nil
	}
	q := types.SmartViewQuery{
		Keyword:       strings.TrimSpace(raw.Keyword),
		FullText:      raw.FullText,
		Extensions:    normalizeExtensionsList(raw.Extensions),
		Category:      strings.ToLower(strings.TrimSpace(raw.Category)),
		MinSize:       raw.MinSize,
		MaxSize:       raw.MaxSize,
		ModifiedDays:  raw.ModifiedDays,
		SortBy:        strings.ToLower(strings.TrimSpace(raw.SortBy)),
		SortDirection: strings.ToLower(strings.TrimSpace(raw.SortDirection)),
	}
	if q.MinSize < 0 || q.MaxSize < 0 || q.ModifiedDays < 0 {
		return nil, serializer.NewError(serializer.CodeParamErr, "Numeric filters cannot be negative", nil)
	}
	if q.MinSize > 0 && q.MaxSize > 0 && q.MinSize > q.MaxSize {
		return nil, serializer.NewError(serializer.CodeParamErr, "min_size cannot exceed max_size", nil)
	}
	switch q.Category {
	case "", "image", "video", "audio", "document", "code":
	default:
		return nil, serializer.NewError(serializer.CodeParamErr, "Unsupported smart view category", nil)
	}
	switch q.SortBy {
	case "", "updated_at", "created_at", "size", "name":
		if q.SortBy == "" {
			q.SortBy = "updated_at"
		}
	default:
		return nil, serializer.NewError(serializer.CodeParamErr, "Unsupported sort_by field", nil)
	}
	switch q.SortDirection {
	case "", "asc", "desc":
		if q.SortDirection == "" {
			if q.SortBy == "name" {
				q.SortDirection = "asc"
			} else {
				q.SortDirection = "desc"
			}
		}
	default:
		return nil, serializer.NewError(serializer.CodeParamErr, "Unsupported sort_direction", nil)
	}

	if len(raw.Tags) > 0 {
		seen := make(map[string]struct{}, len(raw.Tags))
		for _, t := range raw.Tags {
			trimmed := strings.TrimSpace(t)
			if trimmed == "" {
				continue
			}
			trimmed = strings.TrimPrefix(trimmed, "tag:")
			if trimmed == "" {
				continue
			}
			if _, ok := seen[trimmed]; !ok {
				seen[trimmed] = struct{}{}
				q.Tags = append(q.Tags, trimmed)
			}
		}
	}

	if len(raw.Metadata) > 0 {
		q.Metadata = make(map[string]string, len(raw.Metadata))
		for k, v := range raw.Metadata {
			tk := strings.TrimSpace(k)
			if tk == "" {
				continue
			}
			q.Metadata[tk] = strings.TrimSpace(v)
		}
	}
	metaKey := strings.TrimSpace(raw.MetadataKey)
	metaVal := strings.TrimSpace(raw.MetadataValue)
	if metaKey != "" {
		q.MetadataKey = metaKey
		q.MetadataValue = metaVal
		if q.Metadata == nil {
			q.Metadata = make(map[string]string, 1)
		}
		q.Metadata[metaKey] = metaVal
	}

	return &q, nil
}

// ListSmartViews returns built-in preset views followed by the user's saved smart views.
func ListSmartViews(c context.Context) (*SmartViewListResponse, error) {
	dep, actor, err := requireAuthenticatedUser(c)
	if err != nil {
		return nil, err
	}

	customViews, err := dep.SmartViewClient().ListByUser(c, actor.ID)
	if err != nil {
		return nil, serializer.NewError(serializer.CodeDBError, "Failed to list smart views", err)
	}

	items := make([]SmartViewDTO, 0, len(builtInPresetSmartViews)+len(customViews))
	for _, p := range builtInPresetSmartViews {
		items = append(items, cloneSmartViewDTO(p))
	}
	hasher := dep.HashIDEncoder()
	for _, sv := range customViews {
		items = append(items, smartViewEntityToDTO(hasher, sv))
	}

	return &SmartViewListResponse{Items: items}, nil
}

// CreateSmartView saves a new user-owned smart view.
func CreateSmartView(c context.Context, req *CreateSmartViewInput) (*SmartViewDTO, error) {
	dep, actor, err := requireAuthenticatedUser(c)
	if err != nil {
		return nil, err
	}
	if req == nil {
		return nil, serializer.NewError(serializer.CodeParamErr, "Smart view payload is required", nil)
	}
	name := strings.TrimSpace(req.Name)
	if name == "" || len([]rune(name)) > 64 {
		return nil, serializer.NewError(serializer.CodeParamErr, "Smart view name must be 1-64 characters", nil)
	}
	icon := strings.TrimSpace(req.Icon)
	if len([]rune(icon)) > 32 {
		return nil, serializer.NewError(serializer.CodeParamErr, "Icon identifier is too long", nil)
	}
	color := strings.TrimSpace(req.Color)
	if len([]rune(color)) > 32 {
		return nil, serializer.NewError(serializer.CodeParamErr, "Color value is too long", nil)
	}
	q, err := sanitizeSmartViewQuery(req.Query)
	if err != nil {
		return nil, err
	}

	created, err := dep.SmartViewClient().Create(c, &inventory.CreateSmartViewParams{
		UserID:    actor.ID,
		Name:      name,
		Icon:      icon,
		Color:     color,
		Pinned:    req.Pinned,
		SortOrder: req.SortOrder,
		Query:     q,
	})
	if err != nil {
		return nil, serializer.NewError(serializer.CodeDBError, "Failed to create smart view", err)
	}

	dto := smartViewEntityToDTO(dep.HashIDEncoder(), created)
	return &dto, nil
}

// UpdateSmartView modifies a user-owned smart view.
func UpdateSmartView(c context.Context, rawID string, req *UpdateSmartViewInput) (*SmartViewDTO, error) {
	dep, actor, err := requireAuthenticatedUser(c)
	if err != nil {
		return nil, err
	}
	if strings.HasPrefix(rawID, "preset:") {
		return nil, serializer.NewError(serializer.CodeParamErr, "Built-in preset smart views cannot be modified", nil)
	}
	if req == nil {
		return nil, serializer.NewError(serializer.CodeParamErr, "Update payload is required", nil)
	}

	id, err := dep.HashIDEncoder().Decode(rawID, hashid.SmartViewID)
	if err != nil {
		return nil, serializer.NewError(serializer.CodeNotFound, "Smart view not found", err)
	}

	params := &inventory.UpdateSmartViewParams{
		Pinned:    req.Pinned,
		SortOrder: req.SortOrder,
	}
	if req.Name != nil {
		name := strings.TrimSpace(*req.Name)
		if name == "" || len([]rune(name)) > 64 {
			return nil, serializer.NewError(serializer.CodeParamErr, "Smart view name must be 1-64 characters", nil)
		}
		params.Name = &name
	}
	if req.Icon != nil {
		icon := strings.TrimSpace(*req.Icon)
		if len([]rune(icon)) > 32 {
			return nil, serializer.NewError(serializer.CodeParamErr, "Icon identifier is too long", nil)
		}
		params.Icon = &icon
	}
	if req.Color != nil {
		color := strings.TrimSpace(*req.Color)
		if len([]rune(color)) > 32 {
			return nil, serializer.NewError(serializer.CodeParamErr, "Color value is too long", nil)
		}
		params.Color = &color
	}
	if req.Query != nil {
		q, err := sanitizeSmartViewQuery(req.Query)
		if err != nil {
			return nil, err
		}
		params.Query = q
	}

	updated, err := dep.SmartViewClient().Update(c, id, actor.ID, params)
	if err != nil {
		if errors.Is(err, inventory.ErrSmartViewNotFound) || ent.IsNotFound(err) {
			return nil, serializer.NewError(serializer.CodeNotFound, "Smart view not found", err)
		}
		return nil, serializer.NewError(serializer.CodeDBError, "Failed to update smart view", err)
	}

	dto := smartViewEntityToDTO(dep.HashIDEncoder(), updated)
	return &dto, nil
}

// DeleteSmartView deletes a user-owned smart view.
func DeleteSmartView(c context.Context, rawID string) error {
	dep, actor, err := requireAuthenticatedUser(c)
	if err != nil {
		return err
	}
	if strings.HasPrefix(rawID, "preset:") {
		return serializer.NewError(serializer.CodeParamErr, "Built-in preset smart views cannot be deleted", nil)
	}

	id, err := dep.HashIDEncoder().Decode(rawID, hashid.SmartViewID)
	if err != nil {
		return serializer.NewError(serializer.CodeNotFound, "Smart view not found", err)
	}

	if err := dep.SmartViewClient().Delete(c, id, actor.ID); err != nil {
		if errors.Is(err, inventory.ErrSmartViewNotFound) || ent.IsNotFound(err) {
			return serializer.NewError(serializer.CodeNotFound, "Smart view not found", err)
		}
		return serializer.NewError(serializer.CodeDBError, "Failed to delete smart view", err)
	}
	return nil
}

// ListSmartViewFiles evaluates either a built-in preset or user custom smart view ID and pages matching files.
func ListSmartViewFiles(c context.Context, rawID string, page, pageSize int) (*SmartViewFilesResponse, error) {
	dep, actor, err := requireAuthenticatedUser(c)
	if err != nil {
		return nil, err
	}

	var viewDTO SmartViewDTO
	if preset, ok := findPresetSmartView(rawID); ok {
		viewDTO = preset
	} else {
		id, err := dep.HashIDEncoder().Decode(rawID, hashid.SmartViewID)
		if err != nil {
			return nil, serializer.NewError(serializer.CodeNotFound, "Smart view not found", err)
		}
		sv, err := dep.SmartViewClient().GetByIDAndUser(c, id, actor.ID)
		if err != nil {
			if errors.Is(err, inventory.ErrSmartViewNotFound) || ent.IsNotFound(err) {
				return nil, serializer.NewError(serializer.CodeNotFound, "Smart view not found", err)
			}
			return nil, serializer.NewError(serializer.CodeDBError, "Failed to load smart view", err)
		}
		viewDTO = smartViewEntityToDTO(dep.HashIDEncoder(), sv)
	}

	res, err := evaluateSmartViewQuery(c, dep, actor, &viewDTO.Query, page, pageSize)
	if err != nil {
		return nil, err
	}
	res.View = &viewDTO
	return res, nil
}

// PreviewSmartViewFiles evaluates an unsaved SmartViewQuery against current user's files.
func PreviewSmartViewFiles(c context.Context, rawQuery *types.SmartViewQuery, page, pageSize int) (*SmartViewFilesResponse, error) {
	dep, actor, err := requireAuthenticatedUser(c)
	if err != nil {
		return nil, err
	}
	q, err := sanitizeSmartViewQuery(rawQuery)
	if err != nil {
		return nil, err
	}
	return evaluateSmartViewQuery(c, dep, actor, q, page, pageSize)
}

func evaluateSmartViewQuery(
	ctx context.Context,
	dep dependency.Dep,
	actor *ent.User,
	q *types.SmartViewQuery,
	page, pageSize int,
) (*SmartViewFilesResponse, error) {
	if page < 1 {
		page = 1
	}
	if pageSize <= 0 || pageSize > 100 {
		pageSize = 20
	}

	activeFolderPaths, err := dep.FileClient().ActiveFolderVirtualPaths(ctx, actor.ID)
	if err != nil {
		return nil, serializer.NewError(serializer.CodeDBError, "Failed to resolve folder tree", err)
	}

	var hitByFileID map[int]search.Hit
	var candidateIDs []int
	if q.FullText && q.Keyword != "" {
		provider := dep.SearchProvider()
		if provider == nil {
			return nil, serializer.NewError(serializer.CodeInternalSetting, "Search provider is unavailable", nil)
		}
		hitByFileID = make(map[int]search.Hit)
		for p := 1; p <= 5; p++ {
			ftRes, err := provider.Search(ctx, &search.Query{
				OwnerID:      actor.ID,
				Keyword:      q.Keyword,
				Extensions:   q.Extensions,
				MinSize:      q.MinSize,
				MaxSize:      q.MaxSize,
				ModifiedDays: q.ModifiedDays,
				Page:         p,
				PageSize:     100,
			})
			if err != nil {
				return nil, serializer.NewError(serializer.CodeDBError, "Failed to query full-text index", err)
			}
			for _, h := range ftRes.Hits {
				hitByFileID[h.FileID] = h
				candidateIDs = append(candidateIDs, h.FileID)
			}
			if len(candidateIDs) >= ftRes.Total || len(ftRes.Hits) < 100 {
				break
			}
		}
		if len(candidateIDs) == 0 {
			return &SmartViewFilesResponse{
				Items:    []SearchFileItemDTO{},
				Total:    0,
				Page:     page,
				PageSize: pageSize,
			}, nil
		}
	}

	db := dep.DBClient()
	fq := db.File.Query().Where(
		file.OwnerID(actor.ID),
		file.Type(int(types.FileTypeFile)),
		file.IsSymbolic(false),
		file.FileChildrenNotNil(),
		file.DeletedAtIsNil(),
	)

	if len(candidateIDs) > 0 {
		fq = fq.Where(file.IDIn(candidateIDs...))
	} else if !q.FullText && q.Keyword != "" {
		terms := search.ParseQuery(q.Keyword).Terms
		for _, term := range terms {
			pat := escapeSmartViewLike(term)
			fq = fq.Where(func(s *sql.Selector) {
				s.Where(sql.P(func(b *sql.Builder) {
					b.WriteString("LOWER(").Ident(file.FieldName).WriteString(") LIKE ").Arg(pat).WriteString(" ESCAPE '!'")
				}))
			})
		}
	}

	if q.MinSize > 0 {
		fq = fq.Where(file.SizeGTE(q.MinSize))
	}
	if q.MaxSize > 0 {
		fq = fq.Where(file.SizeLTE(q.MaxSize))
	}
	if q.ModifiedDays > 0 {
		cutoff := time.Now().UTC().Add(-time.Duration(q.ModifiedDays) * 24 * time.Hour)
		fq = fq.Where(file.UpdatedAtGTE(cutoff))
	}

	for _, tag := range q.Tags {
		tagKey := tag
		if !strings.HasPrefix(tagKey, "tag:") {
			tagKey = "tag:" + tagKey
		}
		fq = fq.Where(file.HasMetadataWith(metadata.NameEQ(tagKey), metadata.DeletedAtIsNil()))
	}

	metaFilters := make(map[string]string, len(q.Metadata)+1)
	for k, v := range q.Metadata {
		metaFilters[k] = v
	}
	if tk := strings.TrimSpace(q.MetadataKey); tk != "" {
		metaFilters[tk] = strings.TrimSpace(q.MetadataValue)
	}
	for k, v := range metaFilters {
		metaKey := k
		metaVal := v
		if metaVal == "" {
			fq = fq.Where(file.HasMetadataWith(metadata.NameEQ(metaKey), metadata.DeletedAtIsNil()))
		} else {
			pat := escapeSmartViewLike(metaVal)
			fq = fq.Where(file.HasMetadataWith(
				metadata.NameEQ(metaKey),
				metadata.DeletedAtIsNil(),
				func(s *sql.Selector) {
					s.Where(sql.P(func(b *sql.Builder) {
						b.WriteString("LOWER(").Ident(metadata.FieldValue).WriteString(") LIKE ").Arg(pat).WriteString(" ESCAPE '!'")
					}))
				},
			))
		}
	}

	rows, err := fq.All(ctx)
	if err != nil {
		return nil, serializer.NewError(serializer.CodeDBError, "Failed to query smart view files", err)
	}

	extFilter := buildSmartViewExtFilter(q.Extensions, q.Category)
	type resolvedFile struct {
		file       *ent.File
		parentPath string
		vPath      string
		ext        string
		hit        *search.Hit
	}

	matched := make([]resolvedFile, 0, len(rows))
	for _, fi := range rows {
		parentPath, active := activeFolderPaths[fi.FileChildren]
		if !active {
			continue
		}
		ext := fileExtLower(fi.Name)
		if extFilter != nil {
			if _, ok := extFilter[ext]; !ok {
				continue
			}
		}
		var vPath string
		if parentPath == "/" {
			vPath = "/" + fi.Name
		} else {
			vPath = path.Join(parentPath, fi.Name)
		}
		rf := resolvedFile{
			file:       fi,
			parentPath: parentPath,
			vPath:      vPath,
			ext:        ext,
		}
		if hitByFileID != nil {
			if h, ok := hitByFileID[fi.ID]; ok {
				hCopy := h
				rf.hit = &hCopy
			}
		}
		matched = append(matched, rf)
	}

	desc := q.SortDirection != "asc"
	sort.Slice(matched, func(i, j int) bool {
		a, b := matched[i].file, matched[j].file
		switch q.SortBy {
		case "size":
			if a.Size != b.Size {
				if desc {
					return a.Size > b.Size
				}
				return a.Size < b.Size
			}
		case "created_at":
			if !a.CreatedAt.Equal(b.CreatedAt) {
				if desc {
					return a.CreatedAt.After(b.CreatedAt)
				}
				return a.CreatedAt.Before(b.CreatedAt)
			}
		case "name":
			na := strings.ToLower(a.Name)
			nb := strings.ToLower(b.Name)
			if na != nb {
				if desc {
					return na > nb
				}
				return na < nb
			}
		default: // updated_at
			if !a.UpdatedAt.Equal(b.UpdatedAt) {
				if desc {
					return a.UpdatedAt.After(b.UpdatedAt)
				}
				return a.UpdatedAt.Before(b.UpdatedAt)
			}
		}
		return a.ID < b.ID
	})

	total := len(matched)
	start := (page - 1) * pageSize
	if start >= total {
		return &SmartViewFilesResponse{
			Items:    []SearchFileItemDTO{},
			Total:    total,
			Page:     page,
			PageSize: pageSize,
		}, nil
	}
	end := min(start+pageSize, total)
	paged := matched[start:end]

	pagedIDs := make([]int, 0, len(paged))
	for _, r := range paged {
		pagedIDs = append(pagedIDs, r.file.ID)
	}
	metaMap, err := loadFileMetadataMap(ctx, db, pagedIDs)
	if err != nil {
		return nil, serializer.NewError(serializer.CodeDBError, "Failed to load file metadata", err)
	}

	hasher := dep.HashIDEncoder()
	items := make([]SearchFileItemDTO, 0, len(paged))
	for _, r := range paged {
		fi := r.file
		dto := SearchFileItemDTO{
			Type:        int(types.FileTypeFile),
			ID:          hashid.EncodeFileID(hasher, fi.ID),
			Name:        fi.Name,
			CreatedAt:   fi.CreatedAt,
			UpdatedAt:   fi.UpdatedAt,
			Size:        fi.Size,
			Metadata:    metaMap[fi.ID],
			Path:        joinMyURI(r.vPath),
			Owned:       true,
			VirtualPath: r.vPath,
			ParentPath:  r.parentPath,
			ParentURI:   joinMyURI(r.parentPath),
			Ext:         r.ext,
		}
		if dto.Metadata == nil {
			dto.Metadata = map[string]string{}
		}
		if fi.PrimaryEntity > 0 {
			dto.PrimaryEntity = hashid.EncodeEntityID(hasher, fi.PrimaryEntity)
		}
		if r.hit != nil {
			dto.Snippet = r.hit.Snippet
			dto.SnippetText = r.hit.SnippetText
			dto.MatchedTerms = r.hit.MatchedTerms
			dto.MatchIn = r.hit.MatchIn
			dto.Extractor = r.hit.Extractor
			dto.Score = r.hit.Score
		}
		items = append(items, dto)
	}

	return &SmartViewFilesResponse{
		Items:    items,
		Total:    total,
		Page:     page,
		PageSize: pageSize,
	}, nil
}

func buildSmartViewExtFilter(exts []string, category string) map[string]struct{} {
	var catSet map[string]struct{}
	if category != "" {
		catExts := smartViewCategoryExtensions(category)
		catSet = make(map[string]struct{}, len(catExts))
		for _, ext := range catExts {
			catSet[ext] = struct{}{}
		}
	}

	if len(exts) == 0 {
		return catSet
	}

	explicitSet := make(map[string]struct{}, len(exts))
	for _, ext := range exts {
		if catSet != nil {
			if _, ok := catSet[ext]; !ok {
				continue
			}
		}
		explicitSet[ext] = struct{}{}
	}
	return explicitSet
}

func smartViewCategoryExtensions(category string) []string {
	switch category {
	case "image":
		return []string{
			"bmp", "iff", "png", "gif", "jpg", "jpeg", "psd", "svg", "webp", "heif", "heic", "tiff", "tif", "avif",
			"3fr", "ari", "arw", "bay", "braw", "crw", "cr2", "cr3", "dng", "erf", "nef", "nrw", "orf", "pef", "raf", "raw", "rw2", "sr2", "srw",
		}
	case "video":
		return []string{"mp4", "m3u8", "flv", "avi", "wmv", "mkv", "rm", "rmvb", "mov", "ogv", "webm"}
	case "audio":
		return []string{"mp3", "flac", "ape", "wav", "acc", "aac", "ogg", "m4a"}
	case "document":
		return []string{"pdf", "doc", "docx", "ppt", "pptx", "xls", "xlsx", "csv", "txt", "md", "markdown", "mdx", "pub", "rtf"}
	case "code":
		return []string{"go", "ts", "tsx", "js", "jsx", "py", "rs", "java", "css", "html", "xml", "yaml", "yml", "toml", "json", "sql", "sh"}
	default:
		return nil
	}
}

func escapeSmartViewLike(term string) string {
	lower := strings.ToLower(term)
	replacer := strings.NewReplacer(
		"!", "!!",
		"%", "!%",
		"_", "!_",
	)
	return "%" + replacer.Replace(lower) + "%"
}
