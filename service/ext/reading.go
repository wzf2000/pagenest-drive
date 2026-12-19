package ext

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"path"
	"path/filepath"
	"strings"
	"time"

	"github.com/wzf2000/pagenest-drive/application/constants"
	"github.com/wzf2000/pagenest-drive/application/dependency"
	"github.com/wzf2000/pagenest-drive/ent"
	"github.com/wzf2000/pagenest-drive/ent/file"
	"github.com/wzf2000/pagenest-drive/inventory"
	"github.com/wzf2000/pagenest-drive/inventory/types"
	"github.com/wzf2000/pagenest-drive/pkg/filemanager/fs"
	"github.com/wzf2000/pagenest-drive/pkg/hashid"
	"github.com/wzf2000/pagenest-drive/pkg/serializer"
)

const (
	maxReadingFileKeyLen = 191
	maxReadingNameLen    = 255
	maxReadingURILen     = 1024
	maxQuoteLen           = 4096
	maxNoteLen            = 8192
	maxAnnotationRects    = 40
	maxAnchorContextRunes = 120
)

var (
	validReadingKinds = map[string]bool{
		"markdown": true,
		"pdf":      true,
		"epub":     true,
		"video":    true,
		"audio":    true,
	}
	validAnnotationKinds = map[string]bool{
		"markdown": true,
		"pdf":      true,
		"epub":     true,
	}
	validAnnotationTypes = map[string]bool{
		"bookmark":  true,
		"highlight": true,
		"note":      true,
	}
	validAnnotationColors = map[string]bool{
		"sage":  true,
		"amber": true,
		"sky":   true,
		"rose":  true,
	}
)

type (
	ReadingProgressPayload struct {
		ScrollRatio  *float64 `json:"scrollRatio,omitempty"`
		HeadingText  string   `json:"headingText,omitempty"`
		Page         *int     `json:"page,omitempty"`
		TotalPages   *int     `json:"totalPages,omitempty"`
		CFI          string   `json:"cfi,omitempty"`
		ChapterTitle string   `json:"chapterTitle,omitempty"`
		PositionSec  *float64 `json:"positionSec,omitempty"`
		DurationSec  *float64 `json:"durationSec,omitempty"`
	}

	ReadingProgressDTO struct {
		FileID       string   `json:"file_id"`
		FileName     string   `json:"file_name,omitempty"`
		FileURI      string   `json:"file_uri,omitempty"`
		Kind         string   `json:"kind"`
		Percent      int      `json:"percent"`
		ScrollRatio  *float64 `json:"scrollRatio,omitempty"`
		HeadingText  string   `json:"headingText,omitempty"`
		Page         *int     `json:"page,omitempty"`
		TotalPages   *int     `json:"totalPages,omitempty"`
		CFI          string   `json:"cfi,omitempty"`
		ChapterTitle string   `json:"chapterTitle,omitempty"`
		PositionSec  *float64 `json:"positionSec,omitempty"`
		DurationSec  *float64 `json:"durationSec,omitempty"`
		UpdatedAt    int64    `json:"updatedAt"`
	}

	UpsertReadingProgressInput struct {
		FileID       string   `json:"file_id" binding:"required"`
		FileName     string   `json:"file_name"`
		FileURI      string   `json:"file_uri"`
		Kind         string   `json:"kind" binding:"required"`
		Percent      int      `json:"percent"`
		ScrollRatio  *float64 `json:"scrollRatio,omitempty"`
		HeadingText  string   `json:"headingText,omitempty"`
		Page         *int     `json:"page,omitempty"`
		TotalPages   *int     `json:"totalPages,omitempty"`
		CFI          string   `json:"cfi,omitempty"`
		ChapterTitle string   `json:"chapterTitle,omitempty"`
		PositionSec  *float64 `json:"positionSec,omitempty"`
		DurationSec  *float64 `json:"durationSec,omitempty"`
		UpdatedAt    int64    `json:"updatedAt"`
	}

	ReadingProgressListResponse struct {
		Items []ReadingProgressDTO `json:"items"`
	}

	AnnotationRect struct {
		X float64 `json:"x"`
		Y float64 `json:"y"`
		W float64 `json:"w"`
		H float64 `json:"h"`
	}

	ReadingAnnotationAnchor struct {
		Page         *int             `json:"page,omitempty"`
		HeadingText  string           `json:"headingText,omitempty"`
		HeadingIndex *int             `json:"headingIndex,omitempty"`
		ScrollRatio  *float64         `json:"scrollRatio,omitempty"`
		CFI          string           `json:"cfi,omitempty"`
		ChapterTitle string           `json:"chapterTitle,omitempty"`
		Rects        []AnnotationRect `json:"rects,omitempty"`
		Prefix       string           `json:"prefix,omitempty"`
		Suffix       string           `json:"suffix,omitempty"`
	}

	ReadingAnnotationDTO struct {
		ID        string                  `json:"id"`
		FileID    string                  `json:"file_id"`
		FileName  string                  `json:"file_name,omitempty"`
		FileURI   string                  `json:"file_uri,omitempty"`
		Kind      string                  `json:"kind"`
		Type      string                  `json:"type"`
		Anchor    ReadingAnnotationAnchor `json:"anchor"`
		Quote     string                  `json:"quote,omitempty"`
		Note      string                  `json:"note,omitempty"`
		Color     string                  `json:"color"`
		CreatedAt int64                   `json:"createdAt"`
		UpdatedAt int64                   `json:"updatedAt"`
	}

	CreateReadingAnnotationInput struct {
		FileID   string                  `json:"file_id" binding:"required"`
		FileName string                  `json:"file_name"`
		FileURI  string                  `json:"file_uri"`
		Kind     string                  `json:"kind" binding:"required"`
		Type     string                  `json:"type" binding:"required"`
		Anchor   ReadingAnnotationAnchor `json:"anchor"`
		Quote    string                  `json:"quote"`
		Note     string                  `json:"note"`
		Color    string                  `json:"color"`
	}

	UpdateReadingAnnotationInput struct {
		Quote  *string                  `json:"quote"`
		Note   *string                  `json:"note"`
		Color  *string                  `json:"color"`
		Anchor *ReadingAnnotationAnchor `json:"anchor"`
	}

	ReadingAnnotationListResponse struct {
		Items []ReadingAnnotationDTO `json:"items"`
	}

	ExportReadingAnnotationsInput struct {
		FileID   string `json:"file_id" binding:"required"`
		FileName string `json:"file_name"`
	}

	ExportReadingAnnotationsResponse struct {
		Filename        string `json:"filename"`
		Markdown        string `json:"markdown"`
		AnnotationCount int    `json:"annotation_count"`
	}

	ReadingHubStatsDTO struct {
		InProgressCount    int `json:"in_progress_count"`
		TotalProgressCount int `json:"total_progress_count"`
		TotalAnnotations   int `json:"total_annotations"`
		HighlightCount     int `json:"highlight_count"`
		BookmarkCount      int `json:"bookmark_count"`
		NoteCount          int `json:"note_count"`
		AnnotatedDocCount  int `json:"annotated_doc_count"`
		StarredCount       int `json:"starred_count"`
	}

	ReadingHubProgressItemDTO struct {
		ReadingProgressDTO
		VirtualPath     string `json:"virtual_path,omitempty"`
		ParentURI       string `json:"parent_uri,omitempty"`
		LocationSummary string `json:"location_summary,omitempty"`
	}

	ReadingHubResponse struct {
		ContinueReading []ReadingHubProgressItemDTO `json:"continue_reading"`
		Stats           ReadingHubStatsDTO          `json:"stats"`
	}

	AllAnnotationsFilter struct {
		Query    string
		Type     string
		Color    string
		Kind     string
		Page     int
		PageSize int
	}

	AllAnnotationItemDTO struct {
		ReadingAnnotationDTO
		VirtualPath   string `json:"virtual_path,omitempty"`
		ParentURI     string `json:"parent_uri,omitempty"`
		LocationLabel string `json:"location_label,omitempty"`
	}

	AllAnnotationsResponse struct {
		Items    []AllAnnotationItemDTO `json:"items"`
		Total    int                    `json:"total"`
		Page     int                    `json:"page"`
		PageSize int                    `json:"page_size"`
	}

	ExportAllAnnotationsInput struct {
		Query string `json:"q"`
		Type  string `json:"type"`
		Color string `json:"color"`
		Kind  string `json:"kind"`
	}

	ExportAllAnnotationsResponse struct {
		Filename string `json:"filename"`
		Markdown string `json:"markdown"`
		Count    int    `json:"count"`
		DocCount int    `json:"doc_count"`
	}
)

func readingStoreFromCtx(ctx context.Context) (*inventory.ReadingStore, error) {
	dep := dependency.FromContext(ctx)
	if dep == nil || dep.DBClient() == nil {
		return nil, serializer.NewError(serializer.CodeInternalSetting, "Database client unavailable", nil)
	}
	return inventory.NewReadingStore(dep.DBClient()), nil
}

func requireAuthenticatedUserID(ctx context.Context) (int, error) {
	u := inventory.UserFromContext(ctx)
	if u == nil || u.ID <= 0 {
		return 0, serializer.NewError(serializer.CodeCheckLogin, "Authentication required", nil)
	}
	return u.ID, nil
}

// GetReadingProgress returns a single file's progress, a batch of file IDs, or the user's recent reading shelf.
func GetReadingProgress(ctx context.Context, fileID string, fileIDs []string, limit int) (*ReadingProgressListResponse, error) {
	uid, err := requireAuthenticatedUserID(ctx)
	if err != nil {
		return nil, err
	}
	store, err := readingStoreFromCtx(ctx)
	if err != nil {
		return nil, err
	}

	var recs []*inventory.ReadingProgressRecord
	if fid := strings.TrimSpace(fileID); fid != "" {
		rec, err := store.GetProgress(ctx, uid, fid)
		if err != nil {
			return nil, serializer.NewError(serializer.CodeDBError, "Failed to query reading progress", err)
		}
		if rec != nil {
			recs = []*inventory.ReadingProgressRecord{rec}
		}
	} else if len(fileIDs) > 0 {
		cleaned := make([]string, 0, len(fileIDs))
		for _, id := range fileIDs {
			id = strings.TrimSpace(id)
			if id != "" && len(id) <= maxReadingFileKeyLen {
				cleaned = append(cleaned, id)
				if len(cleaned) >= 100 {
					break
				}
			}
		}
		recs, err = store.ListProgressByKeys(ctx, uid, cleaned)
		if err != nil {
			return nil, serializer.NewError(serializer.CodeDBError, "Failed to list reading progress", err)
		}
	} else {
		recs, err = store.ListRecentProgress(ctx, uid, limit)
		if err != nil {
			return nil, serializer.NewError(serializer.CodeDBError, "Failed to list recent reading progress", err)
		}
	}

	items := make([]ReadingProgressDTO, 0, len(recs))
	for _, r := range recs {
		items = append(items, toReadingProgressDTO(r))
	}
	return &ReadingProgressListResponse{Items: items}, nil
}

// UpsertReadingProgress merges and persists reading/playback progress using LWW updatedAt semantics.
func UpsertReadingProgress(ctx context.Context, input *UpsertReadingProgressInput) (*ReadingProgressDTO, error) {
	uid, err := requireAuthenticatedUserID(ctx)
	if err != nil {
		return nil, err
	}
	if input == nil {
		return nil, serializer.NewError(serializer.CodeParamErr, "Missing progress payload", nil)
	}
	fileKey := strings.TrimSpace(input.FileID)
	if fileKey == "" || len(fileKey) > maxReadingFileKeyLen {
		return nil, serializer.NewError(serializer.CodeParamErr, "Invalid file_id", nil)
	}
	kind := strings.ToLower(strings.TrimSpace(input.Kind))
	if !validReadingKinds[kind] {
		return nil, serializer.NewError(serializer.CodeParamErr, "Unsupported reading kind", nil)
	}

	percent := input.Percent
	if percent < 0 {
		percent = 0
	}
	if percent > 100 {
		percent = 100
	}
	if kind == "pdf" && input.Page != nil && input.TotalPages != nil && *input.Page >= 1 && *input.TotalPages >= 1 {
		percent = (*input.Page * 100) / *input.TotalPages
		if percent > 100 {
			percent = 100
		}
	}

	payload := ReadingProgressPayload{
		ScrollRatio:  clampOptionalRatio(input.ScrollRatio),
		HeadingText:  truncateString(strings.TrimSpace(input.HeadingText), 255),
		Page:         positiveOptionalInt(input.Page),
		TotalPages:   positiveOptionalInt(input.TotalPages),
		CFI:          truncateString(strings.TrimSpace(input.CFI), 512),
		ChapterTitle: truncateString(strings.TrimSpace(input.ChapterTitle), 255),
		PositionSec:  nonNegOptionalFloat(input.PositionSec),
		DurationSec:  nonNegOptionalFloat(input.DurationSec),
	}
	payloadBytes, err := json.Marshal(payload)
	if err != nil {
		return nil, serializer.NewError(serializer.CodeParamErr, "Failed to serialize progress payload", err)
	}

	updatedAt := input.UpdatedAt
	if updatedAt <= 0 {
		updatedAt = time.Now().UnixMilli()
	}

	store, err := readingStoreFromCtx(ctx)
	if err != nil {
		return nil, err
	}
	rec, err := store.UpsertProgress(ctx, &inventory.ReadingProgressRecord{
		UserID:      uid,
		FileKey:     fileKey,
		FileName:    truncateString(strings.TrimSpace(input.FileName), maxReadingNameLen),
		FileURI:     truncateString(strings.TrimSpace(input.FileURI), maxReadingURILen),
		Kind:        kind,
		Percent:     percent,
		PayloadJSON: string(payloadBytes),
		UpdatedAt:   updatedAt,
	})
	if err != nil {
		return nil, serializer.NewError(serializer.CodeDBError, "Failed to save reading progress", err)
	}
	dto := toReadingProgressDTO(rec)
	return &dto, nil
}

// ListReadingAnnotations lists or searches annotations owned by the authenticated user.
func ListReadingAnnotations(ctx context.Context, fileID, keyword string, limit int) (*ReadingAnnotationListResponse, error) {
	uid, err := requireAuthenticatedUserID(ctx)
	if err != nil {
		return nil, err
	}
	store, err := readingStoreFromCtx(ctx)
	if err != nil {
		return nil, err
	}
	recs, err := store.ListAnnotations(ctx, uid, fileID, keyword, limit)
	if err != nil {
		return nil, serializer.NewError(serializer.CodeDBError, "Failed to query annotations", err)
	}
	items := make([]ReadingAnnotationDTO, 0, len(recs))
	for _, r := range recs {
		items = append(items, toReadingAnnotationDTO(r))
	}
	return &ReadingAnnotationListResponse{Items: items}, nil
}

// CreateReadingAnnotation creates a new bookmark, highlight, or margin note.
func CreateReadingAnnotation(ctx context.Context, input *CreateReadingAnnotationInput) (*ReadingAnnotationDTO, error) {
	uid, err := requireAuthenticatedUserID(ctx)
	if err != nil {
		return nil, err
	}
	if input == nil {
		return nil, serializer.NewError(serializer.CodeParamErr, "Missing annotation payload", nil)
	}
	fileKey := strings.TrimSpace(input.FileID)
	if fileKey == "" || len(fileKey) > maxReadingFileKeyLen {
		return nil, serializer.NewError(serializer.CodeParamErr, "Invalid file_id", nil)
	}
	kind := strings.ToLower(strings.TrimSpace(input.Kind))
	if !validAnnotationKinds[kind] {
		return nil, serializer.NewError(serializer.CodeParamErr, "Unsupported document kind", nil)
	}
	annType := strings.ToLower(strings.TrimSpace(input.Type))
	if !validAnnotationTypes[annType] {
		return nil, serializer.NewError(serializer.CodeParamErr, "Unsupported annotation type", nil)
	}
	color := strings.ToLower(strings.TrimSpace(input.Color))
	if color == "" {
		color = "sage"
	}
	if !validAnnotationColors[color] {
		return nil, serializer.NewError(serializer.CodeParamErr, "Unsupported annotation color", nil)
	}

	quote := truncateString(strings.TrimSpace(input.Quote), maxQuoteLen)
	note := truncateString(strings.TrimSpace(input.Note), maxNoteLen)
	if annType == "highlight" && quote == "" && note == "" {
		return nil, serializer.NewError(serializer.CodeParamErr, "Highlight requires quote or note", nil)
	}
	if annType == "note" && note == "" && quote == "" {
		return nil, serializer.NewError(serializer.CodeParamErr, "Note cannot be empty", nil)
	}

	cleanAnchor, err := validateAndSanitizeAnchor(input.Anchor)
	if err != nil {
		return nil, err
	}
	anchorBytes, err := json.Marshal(cleanAnchor)
	if err != nil {
		return nil, serializer.NewError(serializer.CodeParamErr, "Invalid anchor payload", err)
	}

	store, err := readingStoreFromCtx(ctx)
	if err != nil {
		return nil, err
	}
	rec, err := store.CreateAnnotation(ctx, &inventory.ReadingAnnotationRecord{
		UserID:         uid,
		FileKey:        fileKey,
		FileName:       truncateString(strings.TrimSpace(input.FileName), maxReadingNameLen),
		FileURI:        truncateString(strings.TrimSpace(input.FileURI), maxReadingURILen),
		Kind:           kind,
		AnnotationType: annType,
		AnchorJSON:     string(anchorBytes),
		Quote:          quote,
		Note:           note,
		Color:          color,
	})
	if err != nil {
		return nil, serializer.NewError(serializer.CodeDBError, "Failed to create annotation", err)
	}
	dto := toReadingAnnotationDTO(rec)
	return &dto, nil
}

// UpdateReadingAnnotation edits an existing annotation owned by the authenticated user.
func UpdateReadingAnnotation(ctx context.Context, id string, input *UpdateReadingAnnotationInput) (*ReadingAnnotationDTO, error) {
	uid, err := requireAuthenticatedUserID(ctx)
	if err != nil {
		return nil, err
	}
	id = strings.TrimSpace(id)
	if id == "" {
		return nil, serializer.NewError(serializer.CodeParamErr, "Missing annotation id", nil)
	}
	if input == nil {
		return nil, serializer.NewError(serializer.CodeParamErr, "Missing update payload", nil)
	}

	var quotePtr, notePtr, colorPtr, anchorPtr *string
	if input.Quote != nil {
		v := truncateString(strings.TrimSpace(*input.Quote), maxQuoteLen)
		quotePtr = &v
	}
	if input.Note != nil {
		v := truncateString(strings.TrimSpace(*input.Note), maxNoteLen)
		notePtr = &v
	}
	if input.Color != nil {
		c := strings.ToLower(strings.TrimSpace(*input.Color))
		if !validAnnotationColors[c] {
			return nil, serializer.NewError(serializer.CodeParamErr, "Unsupported annotation color", nil)
		}
		colorPtr = &c
	}
	if input.Anchor != nil {
		cleanAnchor, err := validateAndSanitizeAnchor(*input.Anchor)
		if err != nil {
			return nil, err
		}
		raw, err := json.Marshal(cleanAnchor)
		if err != nil {
			return nil, serializer.NewError(serializer.CodeParamErr, "Invalid anchor payload", err)
		}
		s := string(raw)
		anchorPtr = &s
	}

	store, err := readingStoreFromCtx(ctx)
	if err != nil {
		return nil, err
	}
	rec, err := store.UpdateAnnotation(ctx, uid, id, quotePtr, notePtr, colorPtr, anchorPtr)
	if err != nil {
		if errors.Is(err, inventory.ErrReadingAnnotationNotFound) {
			return nil, serializer.NewError(serializer.CodeNotFound, "Annotation not found", err)
		}
		return nil, serializer.NewError(serializer.CodeDBError, "Failed to update annotation", err)
	}
	dto := toReadingAnnotationDTO(rec)
	return &dto, nil
}

// DeleteReadingAnnotation removes an annotation owned by the authenticated user.
func DeleteReadingAnnotation(ctx context.Context, id string) error {
	uid, err := requireAuthenticatedUserID(ctx)
	if err != nil {
		return err
	}
	id = strings.TrimSpace(id)
	if id == "" {
		return serializer.NewError(serializer.CodeParamErr, "Missing annotation id", nil)
	}
	store, err := readingStoreFromCtx(ctx)
	if err != nil {
		return err
	}
	if err := store.DeleteAnnotation(ctx, uid, id); err != nil {
		if errors.Is(err, inventory.ErrReadingAnnotationNotFound) {
			return serializer.NewError(serializer.CodeNotFound, "Annotation not found", err)
		}
		return serializer.NewError(serializer.CodeDBError, "Failed to delete annotation", err)
	}
	return nil
}

// ExportReadingAnnotations renders a PageNest/MarkBridge/Obsidian-ready Markdown note with YAML frontmatter.
func ExportReadingAnnotations(ctx context.Context, input *ExportReadingAnnotationsInput) (*ExportReadingAnnotationsResponse, error) {
	uid, err := requireAuthenticatedUserID(ctx)
	if err != nil {
		return nil, err
	}
	if input == nil || strings.TrimSpace(input.FileID) == "" {
		return nil, serializer.NewError(serializer.CodeParamErr, "file_id is required", nil)
	}
	fileKey := strings.TrimSpace(input.FileID)

	store, err := readingStoreFromCtx(ctx)
	if err != nil {
		return nil, err
	}
	recs, err := store.ListAnnotations(ctx, uid, fileKey, "", 200)
	if err != nil {
		return nil, serializer.NewError(serializer.CodeDBError, "Failed to query annotations", err)
	}
	prog, _ := store.GetProgress(ctx, uid, fileKey)

	sourceName := strings.TrimSpace(input.FileName)
	sourceKind := ""
	if sourceName == "" && prog != nil {
		sourceName = prog.FileName
		sourceKind = prog.Kind
	}
	if sourceName == "" && len(recs) > 0 {
		sourceName = recs[0].FileName
	}
	if sourceKind == "" && len(recs) > 0 {
		sourceKind = recs[0].Kind
	}
	if sourceName == "" {
		sourceName = fileKey
	}

	baseTitle := strings.TrimSuffix(filepath.Base(sourceName), filepath.Ext(sourceName))
	if strings.TrimSpace(baseTitle) == "" {
		baseTitle = "reading-notes"
	}
	exportFilename := baseTitle + ".notes.md"

	var md strings.Builder
	nowISO := time.Now().UTC().Format(time.RFC3339)
	md.WriteString("---\n")
	fmt.Fprintf(&md, "title: %q\n", baseTitle+" — Reading Notes")
	fmt.Fprintf(&md, "source_file: %q\n", sourceName)
	if sourceKind != "" {
		fmt.Fprintf(&md, "source_type: %q\n", sourceKind)
	}
	if prog != nil {
		fmt.Fprintf(&md, "reading_progress: %d%%\n", prog.Percent)
	}
	fmt.Fprintf(&md, "annotation_count: %d\n", len(recs))
	fmt.Fprintf(&md, "exported_at: %q\n", nowISO)
	md.WriteString("tags:\n  - reading-notes\n  - pagenest-drive\n")
	md.WriteString("---\n\n")
	fmt.Fprintf(&md, "# %s — Reading Notes\n\n", baseTitle)
	if prog != nil {
		fmt.Fprintf(&md, "> Source: `%s` · Progress: **%d%%**\n\n", sourceName, prog.Percent)
	} else {
		fmt.Fprintf(&md, "> Source: `%s`\n\n", sourceName)
	}

	if len(recs) == 0 {
		md.WriteString("_No bookmarks, highlights, or notes recorded yet._\n")
	} else {
		for idx, rec := range recs {
			dto := toReadingAnnotationDTO(rec)
			loc := formatAnchorLabel(dto.Anchor)
			badge := strings.ToUpper(dto.Type)
			if loc != "" {
				fmt.Fprintf(&md, "## %d. [%s] %s\n\n", idx+1, badge, loc)
			} else {
				fmt.Fprintf(&md, "## %d. [%s]\n\n", idx+1, badge)
			}
			if dto.Quote != "" {
				for _, line := range strings.Split(dto.Quote, "\n") {
					fmt.Fprintf(&md, "> %s\n", line)
				}
				md.WriteByte('\n')
			}
			if dto.Note != "" {
				md.WriteString(dto.Note)
				md.WriteString("\n\n")
			}
		}
	}

	return &ExportReadingAnnotationsResponse{
		Filename:        exportFilename,
		Markdown:        md.String(),
		AnnotationCount: len(recs),
	}, nil
}

// GetReadingHub aggregates recent reading/playback progress and cross-document knowledge hub stats
// for the authenticated session user.
func GetReadingHub(ctx context.Context, limit int) (*ReadingHubResponse, error) {
	uid, err := requireAuthenticatedUserID(ctx)
	if err != nil {
		return nil, err
	}
	store, err := readingStoreFromCtx(ctx)
	if err != nil {
		return nil, err
	}
	if limit <= 0 || limit > 100 {
		limit = 24
	}

	recs, err := store.ListRecentProgress(ctx, uid, limit)
	if err != nil {
		return nil, serializer.NewError(serializer.CodeDBError, "Failed to list reading hub progress", err)
	}
	stats, err := store.GetHubStats(ctx, uid)
	if err != nil {
		return nil, serializer.NewError(serializer.CodeDBError, "Failed to aggregate reading hub stats", err)
	}

	dep := dependency.FromContext(ctx)
	activeInfo := loadActiveFilePathsForKeys(ctx, dep, uid, extractProgressKeys(recs))

	items := make([]ReadingHubProgressItemDTO, 0, len(recs))
	for _, rec := range recs {
		dto := toReadingProgressDTO(rec)
		vPath, parentURI, trashed := resolveHubFilePath(dto.FileID, dto.FileURI, activeInfo)
		if trashed {
			continue
		}
		items = append(items, ReadingHubProgressItemDTO{
			ReadingProgressDTO: dto,
			VirtualPath:        vPath,
			ParentURI:          parentURI,
			LocationSummary:    formatProgressLocationSummary(dto),
		})
	}

	starredCount := countStarredFiles(ctx, dep, uid)
	return &ReadingHubResponse{
		ContinueReading: items,
		Stats: ReadingHubStatsDTO{
			InProgressCount:    stats.InProgressItems,
			TotalProgressCount: stats.TotalProgressItems,
			TotalAnnotations:   stats.TotalAnnotations,
			HighlightCount:     stats.HighlightCount,
			BookmarkCount:      stats.BookmarkCount,
			NoteCount:          stats.NoteCount,
			AnnotatedDocCount:  stats.AnnotatedDocCount,
			StarredCount:       starredCount,
		},
	}, nil
}

// ListAllReadingAnnotations searches and paginates annotations across all documents owned by the session user.
func ListAllReadingAnnotations(ctx context.Context, filter *AllAnnotationsFilter) (*AllAnnotationsResponse, error) {
	uid, err := requireAuthenticatedUserID(ctx)
	if err != nil {
		return nil, err
	}
	store, err := readingStoreFromCtx(ctx)
	if err != nil {
		return nil, err
	}
	if filter == nil {
		filter = &AllAnnotationsFilter{}
	}
	annType, color, kind, err := validateAnnotationFilter(filter.Type, filter.Color, filter.Kind)
	if err != nil {
		return nil, err
	}
	page := filter.Page
	if page <= 0 {
		page = 1
	}
	pageSize := filter.PageSize
	if pageSize <= 0 {
		pageSize = 30
	}
	if pageSize > 200 {
		pageSize = 200
	}

	recs, total, err := store.ListAnnotationsFiltered(ctx, inventory.ReadingAnnotationFilter{
		UserID:   uid,
		Keyword:  strings.TrimSpace(filter.Query),
		Type:     annType,
		Color:    color,
		Kind:     kind,
		Page:     page,
		PageSize: pageSize,
	})
	if err != nil {
		return nil, serializer.NewError(serializer.CodeDBError, "Failed to list all annotations", err)
	}

	dep := dependency.FromContext(ctx)
	activeInfo := loadActiveFilePathsForKeys(ctx, dep, uid, extractAnnotationKeys(recs))

	items := make([]AllAnnotationItemDTO, 0, len(recs))
	for _, rec := range recs {
		dto := toReadingAnnotationDTO(rec)
		vPath, parentURI, _ := resolveHubFilePath(dto.FileID, dto.FileURI, activeInfo)
		items = append(items, AllAnnotationItemDTO{
			ReadingAnnotationDTO: dto,
			VirtualPath:          vPath,
			ParentURI:            parentURI,
			LocationLabel:        formatAnchorLabel(dto.Anchor),
		})
	}

	return &AllAnnotationsResponse{
		Items:    items,
		Total:    total,
		Page:     page,
		PageSize: pageSize,
	}, nil
}

// ExportAllReadingAnnotations compiles filtered cross-document annotations into one YAML-frontmatter Markdown document grouped by file.
func ExportAllReadingAnnotations(ctx context.Context, input *ExportAllAnnotationsInput) (*ExportAllAnnotationsResponse, error) {
	uid, err := requireAuthenticatedUserID(ctx)
	if err != nil {
		return nil, err
	}
	store, err := readingStoreFromCtx(ctx)
	if err != nil {
		return nil, err
	}
	if input == nil {
		input = &ExportAllAnnotationsInput{}
	}
	annType, color, kind, err := validateAnnotationFilter(input.Type, input.Color, input.Kind)
	if err != nil {
		return nil, err
	}
	keyword := strings.TrimSpace(input.Query)

	recs, _, err := store.ListAnnotationsFiltered(ctx, inventory.ReadingAnnotationFilter{
		UserID:  uid,
		Keyword: keyword,
		Type:    annType,
		Color:   color,
		Kind:    kind,
		Limit:   500,
	})
	if err != nil {
		return nil, serializer.NewError(serializer.CodeDBError, "Failed to export reading annotations", err)
	}

	dep := dependency.FromContext(ctx)
	activeInfo := loadActiveFilePathsForKeys(ctx, dep, uid, extractAnnotationKeys(recs))

	type docGroup struct {
		fileKey     string
		fileName    string
		fileURI     string
		virtualPath string
		kind        string
		items       []ReadingAnnotationDTO
	}
	groupOrder := make([]string, 0)
	groups := make(map[string]*docGroup)
	for _, rec := range recs {
		dto := toReadingAnnotationDTO(rec)
		g := groups[dto.FileID]
		if g == nil {
			vPath, _, _ := resolveHubFilePath(dto.FileID, dto.FileURI, activeInfo)
			name := dto.FileName
			if name == "" {
				name = dto.FileID
			}
			g = &docGroup{
				fileKey:     dto.FileID,
				fileName:    name,
				fileURI:     dto.FileURI,
				virtualPath: vPath,
				kind:        dto.Kind,
			}
			groups[dto.FileID] = g
			groupOrder = append(groupOrder, dto.FileID)
		}
		g.items = append(g.items, dto)
	}

	now := time.Now().UTC()
	filename := fmt.Sprintf("pagenest-reading-notes-%s.md", now.Format("2006-01-02"))

	var md strings.Builder
	md.WriteString("---\n")
	fmt.Fprintf(&md, "title: %q\n", "PageNest Reading Notes Export")
	fmt.Fprintf(&md, "exported_at: %q\n", now.Format(time.RFC3339))
	fmt.Fprintf(&md, "count: %d\n", len(recs))
	fmt.Fprintf(&md, "doc_count: %d\n", len(groupOrder))
	if keyword != "" {
		fmt.Fprintf(&md, "filter_query: %q\n", keyword)
	}
	if annType != "" {
		fmt.Fprintf(&md, "filter_type: %q\n", annType)
	}
	if color != "" {
		fmt.Fprintf(&md, "filter_color: %q\n", color)
	}
	if kind != "" {
		fmt.Fprintf(&md, "filter_kind: %q\n", kind)
	}
	md.WriteString("tags:\n  - reading-notes\n  - knowledge-hub\n  - pagenest-drive\n")
	md.WriteString("---\n\n")
	md.WriteString("# PageNest Reading Notes\n\n")
	fmt.Fprintf(&md, "> Exported **%d** annotations across **%d** documents on %s.\n\n", len(recs), len(groupOrder), now.Format("2006-01-02"))

	if len(recs) == 0 {
		md.WriteString("_No matching bookmarks, highlights, or notes found._\n")
	} else {
		for _, key := range groupOrder {
			g := groups[key]
			fmt.Fprintf(&md, "## %s\n\n", g.fileName)
			if g.virtualPath != "" {
				fmt.Fprintf(&md, "> Path: `%s` · Format: `%s` · Items: **%d**\n\n", g.virtualPath, g.kind, len(g.items))
			} else if g.fileURI != "" {
				fmt.Fprintf(&md, "> Source: `%s` · Format: `%s` · Items: **%d**\n\n", g.fileURI, g.kind, len(g.items))
			} else {
				fmt.Fprintf(&md, "> Format: `%s` · Items: **%d**\n\n", g.kind, len(g.items))
			}
			for _, dto := range g.items {
				loc := formatAnchorLabel(dto.Anchor)
				badge := strings.ToUpper(dto.Type)
				if loc != "" {
					fmt.Fprintf(&md, "### [%s] %s\n\n", badge, loc)
				} else {
					fmt.Fprintf(&md, "### [%s]\n\n", badge)
				}
				if dto.Quote != "" {
					for _, line := range strings.Split(dto.Quote, "\n") {
						fmt.Fprintf(&md, "> %s\n", line)
					}
					md.WriteByte('\n')
				}
				if dto.Note != "" {
					md.WriteString(dto.Note)
					md.WriteString("\n\n")
				}
			}
		}
	}

	return &ExportAllAnnotationsResponse{
		Filename: filename,
		Markdown: md.String(),
		Count:    len(recs),
		DocCount: len(groupOrder),
	}, nil
}

func validateAnnotationFilter(rawType, rawColor, rawKind string) (annType, color, kind string, err error) {
	annType = strings.ToLower(strings.TrimSpace(rawType))
	if annType != "" && !validAnnotationTypes[annType] {
		return "", "", "", serializer.NewError(serializer.CodeParamErr, "Unsupported annotation type", nil)
	}
	color = strings.ToLower(strings.TrimSpace(rawColor))
	if color != "" && !validAnnotationColors[color] {
		return "", "", "", serializer.NewError(serializer.CodeParamErr, "Unsupported annotation color", nil)
	}
	kind = strings.ToLower(strings.TrimSpace(rawKind))
	if kind != "" && !validAnnotationKinds[kind] {
		return "", "", "", serializer.NewError(serializer.CodeParamErr, "Unsupported document kind", nil)
	}
	return annType, color, kind, nil
}

type hubFileResolution struct {
	virtualPath string
	parentURI   string
	trashed     bool
}

func extractProgressKeys(recs []*inventory.ReadingProgressRecord) []string {
	keys := make([]string, 0, len(recs))
	for _, r := range recs {
		keys = append(keys, r.FileKey)
	}
	return keys
}

func extractAnnotationKeys(recs []*inventory.ReadingAnnotationRecord) []string {
	keys := make([]string, 0, len(recs))
	for _, r := range recs {
		keys = append(keys, r.FileKey)
	}
	return keys
}

func loadActiveFilePathsForKeys(ctx context.Context, dep dependency.Dep, uid int, keys []string) map[string]hubFileResolution {
	out := make(map[string]hubFileResolution)
	if dep == nil || dep.DBClient() == nil || dep.HashIDEncoder() == nil || dep.FileClient() == nil || len(keys) == 0 {
		return out
	}
	hasher := dep.HashIDEncoder()
	decodedByKey := make(map[string]int)
	idSet := make(map[int]bool)
	ids := make([]int, 0, len(keys))
	for _, k := range keys {
		if _, seen := decodedByKey[k]; seen {
			continue
		}
		fid, err := hasher.Decode(k, hashid.FileID)
		if err != nil {
			continue
		}
		decodedByKey[k] = fid
		if !idSet[fid] {
			idSet[fid] = true
			ids = append(ids, fid)
		}
	}
	if len(ids) == 0 {
		return out
	}

	files, err := dep.DBClient().File.Query().
		Where(
			file.IDIn(ids...),
			file.OwnerID(uid),
			file.Type(int(types.FileTypeFile)),
		).
		All(ctx)
	if err != nil {
		return out
	}
	activePaths, pErr := dep.FileClient().ActiveFolderVirtualPaths(ctx, uid)
	if pErr != nil {
		return out
	}
	byID := make(map[int]*ent.File, len(files))
	for _, f := range files {
		byID[f.ID] = f
	}
	for k, fid := range decodedByKey {
		f := byID[fid]
		if f == nil {
			continue
		}
		if f.DeletedAt != nil || f.IsSymbolic {
			out[k] = hubFileResolution{trashed: true}
			continue
		}
		parentPath, active := activePaths[f.FileChildren]
		if !active {
			out[k] = hubFileResolution{trashed: true}
			continue
		}
		out[k] = hubFileResolution{
			virtualPath: joinVirtualPath(parentPath, f.Name),
			parentURI:   joinMyURI(parentPath),
		}
	}
	return out
}

func resolveHubFilePath(fileKey, fileURI string, activeInfo map[string]hubFileResolution) (vPath, parentURI string, trashed bool) {
	if res, ok := activeInfo[fileKey]; ok {
		if res.trashed {
			return "", "", true
		}
		return res.virtualPath, res.parentURI, false
	}
	if strings.TrimSpace(fileURI) != "" {
		if parsed, err := fs.NewUriFromString(fileURI); err == nil && parsed.FileSystem() == constants.FileSystemMy {
			cleaned := path.Clean("/" + strings.TrimPrefix(parsed.Path(), "/"))
			parent := path.Clean(path.Dir(cleaned))
			return cleaned, joinMyURI(parent), false
		}
	}
	return "", "", false
}

func formatProgressLocationSummary(dto ReadingProgressDTO) string {
	switch dto.Kind {
	case "pdf":
		if dto.Page != nil && dto.TotalPages != nil && *dto.TotalPages > 0 {
			return fmt.Sprintf("Page %d / %d", *dto.Page, *dto.TotalPages)
		}
		if dto.Page != nil {
			return fmt.Sprintf("Page %d", *dto.Page)
		}
	case "epub":
		if dto.ChapterTitle != "" {
			return dto.ChapterTitle
		}
	case "markdown":
		if dto.HeadingText != "" {
			return dto.HeadingText
		}
	case "video", "audio":
		if dto.PositionSec != nil && dto.DurationSec != nil && *dto.DurationSec > 0 {
			return fmt.Sprintf("%s / %s", formatSecondsCompact(*dto.PositionSec), formatSecondsCompact(*dto.DurationSec))
		}
		if dto.PositionSec != nil {
			return formatSecondsCompact(*dto.PositionSec)
		}
	}
	return fmt.Sprintf("%d%%", dto.Percent)
}

func formatSecondsCompact(sec float64) string {
	total := int(sec)
	if total < 0 {
		total = 0
	}
	h := total / 3600
	m := (total % 3600) / 60
	s := total % 60
	if h > 0 {
		return fmt.Sprintf("%d:%02d:%02d", h, m, s)
	}
	return fmt.Sprintf("%02d:%02d", m, s)
}

func formatAnchorLabel(a ReadingAnnotationAnchor) string {
	parts := make([]string, 0, 3)
	if a.Page != nil && *a.Page > 0 {
		parts = append(parts, fmt.Sprintf("Page %d", *a.Page))
	}
	if a.ChapterTitle != "" {
		parts = append(parts, a.ChapterTitle)
	}
	if a.HeadingText != "" {
		parts = append(parts, a.HeadingText)
	}
	if len(parts) == 0 && a.ScrollRatio != nil {
		parts = append(parts, fmt.Sprintf("%d%%", int((*a.ScrollRatio)*100+0.5)))
	}
	return strings.Join(parts, " · ")
}

func toReadingProgressDTO(rec *inventory.ReadingProgressRecord) ReadingProgressDTO {
	dto := ReadingProgressDTO{
		FileID:    rec.FileKey,
		FileName:  rec.FileName,
		FileURI:   rec.FileURI,
		Kind:      rec.Kind,
		Percent:   rec.Percent,
		UpdatedAt: rec.UpdatedAt,
	}
	if rec.PayloadJSON != "" {
		var p ReadingProgressPayload
		if err := json.Unmarshal([]byte(rec.PayloadJSON), &p); err == nil {
			dto.ScrollRatio = p.ScrollRatio
			dto.HeadingText = p.HeadingText
			dto.Page = p.Page
			dto.TotalPages = p.TotalPages
			dto.CFI = p.CFI
			dto.ChapterTitle = p.ChapterTitle
			dto.PositionSec = p.PositionSec
			dto.DurationSec = p.DurationSec
		}
	}
	return dto
}

func toReadingAnnotationDTO(rec *inventory.ReadingAnnotationRecord) ReadingAnnotationDTO {
	var anchor ReadingAnnotationAnchor
	if rec.AnchorJSON != "" {
		_ = json.Unmarshal([]byte(rec.AnchorJSON), &anchor)
	}
	return ReadingAnnotationDTO{
		ID:        rec.ID,
		FileID:    rec.FileKey,
		FileName:  rec.FileName,
		FileURI:   rec.FileURI,
		Kind:      rec.Kind,
		Type:      rec.AnnotationType,
		Anchor:    anchor,
		Quote:     rec.Quote,
		Note:      rec.Note,
		Color:     rec.Color,
		CreatedAt: rec.CreatedAt,
		UpdatedAt: rec.UpdatedAt,
	}
}

func validateAndSanitizeAnchor(a ReadingAnnotationAnchor) (ReadingAnnotationAnchor, error) {
	out := ReadingAnnotationAnchor{
		Page:         positiveOptionalInt(a.Page),
		HeadingText:  truncateString(strings.TrimSpace(a.HeadingText), 255),
		HeadingIndex: nonNegOptionalInt(a.HeadingIndex),
		ScrollRatio:  clampOptionalRatio(a.ScrollRatio),
		CFI:          truncateString(strings.TrimSpace(a.CFI), 512),
		ChapterTitle: truncateString(strings.TrimSpace(a.ChapterTitle), 255),
		Prefix:       truncateRunes(strings.TrimSpace(a.Prefix), maxAnchorContextRunes),
		Suffix:       truncateRunes(strings.TrimSpace(a.Suffix), maxAnchorContextRunes),
	}
	if len(a.Rects) > maxAnnotationRects {
		return out, serializer.NewError(serializer.CodeParamErr, fmt.Sprintf("Annotation rects exceed limit (%d)", maxAnnotationRects), nil)
	}
	if len(a.Rects) > 0 {
		rects := make([]AnnotationRect, 0, len(a.Rects))
		for _, r := range a.Rects {
			if math.IsNaN(r.X) || math.IsInf(r.X, 0) ||
				math.IsNaN(r.Y) || math.IsInf(r.Y, 0) ||
				math.IsNaN(r.W) || math.IsInf(r.W, 0) ||
				math.IsNaN(r.H) || math.IsInf(r.H, 0) {
				return out, serializer.NewError(serializer.CodeParamErr, "Annotation rect values must be finite numbers", nil)
			}
			if r.X < 0 || r.X > 1 || r.Y < 0 || r.Y > 1 || r.W <= 0 || r.W > 1 || r.H <= 0 || r.H > 1 {
				return out, serializer.NewError(serializer.CodeParamErr, "Annotation rect values must be normalized within [0, 1] with positive size", nil)
			}
			if r.X+r.W > 1.0001 || r.Y+r.H > 1.0001 {
				return out, serializer.NewError(serializer.CodeParamErr, "Annotation rect exceeds page bounds", nil)
			}
			w := r.W
			if r.X+w > 1 {
				w = 1 - r.X
			}
			h := r.H
			if r.Y+h > 1 {
				h = 1 - r.Y
			}
			rects = append(rects, AnnotationRect{
				X: r.X,
				Y: r.Y,
				W: w,
				H: h,
			})
		}
		out.Rects = rects
	}
	return out, nil
}

func clampOptionalRatio(v *float64) *float64 {
	if v == nil {
		return nil
	}
	n := *v
	if n < 0 {
		n = 0
	}
	if n > 1 {
		n = 1
	}
	return &n
}

func nonNegOptionalFloat(v *float64) *float64 {
	if v == nil || *v < 0 {
		return nil
	}
	n := *v
	return &n
}

func positiveOptionalInt(v *int) *int {
	if v == nil || *v <= 0 {
		return nil
	}
	n := *v
	return &n
}

func nonNegOptionalInt(v *int) *int {
	if v == nil || *v < 0 {
		return nil
	}
	n := *v
	return &n
}

func truncateString(s string, maxLen int) string {
	if maxLen <= 0 || len(s) <= maxLen {
		return s
	}
	// Trim on rune boundary.
	runes := []rune(s)
	var b strings.Builder
	for _, r := range runes {
		if b.Len()+len(string(r)) > maxLen {
			break
		}
		b.WriteRune(r)
	}
	return b.String()
}
