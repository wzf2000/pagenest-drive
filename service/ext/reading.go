package ext

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"time"

	"github.com/wzf2000/pagenest-drive/application/dependency"
	"github.com/wzf2000/pagenest-drive/inventory"
	"github.com/wzf2000/pagenest-drive/pkg/serializer"
)

const (
	maxReadingFileKeyLen = 191
	maxReadingNameLen    = 255
	maxReadingURILen     = 1024
	maxQuoteLen          = 4096
	maxNoteLen           = 8192
)

var (
	validReadingKinds = map[string]bool{
		"markdown": true,
		"pdf":      true,
		"epub":     true,
		"video":    true,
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

	ReadingAnnotationAnchor struct {
		Page         *int     `json:"page,omitempty"`
		HeadingText  string   `json:"headingText,omitempty"`
		HeadingIndex *int     `json:"headingIndex,omitempty"`
		ScrollRatio  *float64 `json:"scrollRatio,omitempty"`
		CFI          string   `json:"cfi,omitempty"`
		ChapterTitle string   `json:"chapterTitle,omitempty"`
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

	anchorBytes, err := json.Marshal(sanitizeAnchor(input.Anchor))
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
		raw, err := json.Marshal(sanitizeAnchor(*input.Anchor))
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

func sanitizeAnchor(a ReadingAnnotationAnchor) ReadingAnnotationAnchor {
	return ReadingAnnotationAnchor{
		Page:         positiveOptionalInt(a.Page),
		HeadingText:  truncateString(strings.TrimSpace(a.HeadingText), 255),
		HeadingIndex: nonNegOptionalInt(a.HeadingIndex),
		ScrollRatio:  clampOptionalRatio(a.ScrollRatio),
		CFI:          truncateString(strings.TrimSpace(a.CFI), 512),
		ChapterTitle: truncateString(strings.TrimSpace(a.ChapterTitle), 255),
	}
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
