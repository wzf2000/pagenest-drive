package ext

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"path"
	"sort"
	"strings"
	"time"
	"unicode"

	"github.com/wzf2000/pagenest-drive/application/dependency"
	"github.com/wzf2000/pagenest-drive/ent"
	"github.com/wzf2000/pagenest-drive/ent/file"
	"github.com/wzf2000/pagenest-drive/ent/filesearchindex"
	"github.com/wzf2000/pagenest-drive/ent/metadata"
	"github.com/wzf2000/pagenest-drive/inventory"
	"github.com/wzf2000/pagenest-drive/inventory/types"
	"github.com/wzf2000/pagenest-drive/pkg/audit"
	"github.com/wzf2000/pagenest-drive/pkg/filemanager/manager"
	"github.com/wzf2000/pagenest-drive/pkg/hashid"
	"github.com/wzf2000/pagenest-drive/pkg/pat"
	"github.com/wzf2000/pagenest-drive/pkg/serializer"
)

const (
	MaxKnowledgeExportFiles = 1000
	MaxKnowledgeExportBytes = 200 * 1024 * 1024 // 200 MiB raw limit

	maxExportHighlightLimit = 1000
	maxExportNoteGraphBytes = 256 * 1024 // buffer cap per note for link graph parsing
	maxExportMOCProgress    = 30
)

type (
	ExportKnowledgeVaultInput struct {
		Scope             string `json:"scope"`              // all | starred | folder
		PathPrefix        string `json:"path_prefix"`        // required when scope == folder
		IncludeHighlights *bool  `json:"include_highlights"` // default true
		IncludeMOC        *bool  `json:"include_moc"`        // default true
		IncludeGraph      *bool  `json:"include_graph"`      // default true
	}

	KnowledgeExportNote struct {
		File        *ent.File
		EncodedID   string
		VirtualPath string
		ParentPath  string
		FolderGroup string
		ZipPath     string
		Starred     bool
	}

	KnowledgeExportPlan struct {
		Dep               dependency.Dep
		Actor             *ent.User
		PAT               *pat.AuthContext
		Scope             string
		PathPrefix        string
		IncludeHighlights bool
		IncludeMOC        bool
		IncludeGraph      bool
		Filename          string
		ExportedAt        time.Time
		Notes             []KnowledgeExportNote
		HighlightsCount   int
		highlightGroups   []exportHighlightGroup
		continueReading   []ReadingHubProgressItemDTO
	}

	exportHighlightGroup struct {
		fileKey     string
		fileName    string
		fileURI     string
		virtualPath string
		kind        string
		zipPath     string
		items       []ReadingAnnotationDTO
	}

	KnowledgeVaultGraphJSON struct {
		ExportedAt string            `json:"exported_at"`
		Scope      string            `json:"scope"`
		PathPrefix string            `json:"path_prefix,omitempty"`
		Nodes      []DocGraphNodeDTO `json:"nodes"`
		Edges      []DocGraphEdgeDTO `json:"edges"`
		Stats      DocGraphStatsDTO  `json:"stats"`
	}

	KnowledgeExportStats struct {
		NotesExported      int
		NotesSkipped       int
		HighlightsExported int
		HighlightDocs      int
		BytesWritten       int64
		LinksCount         int
		OrphanCount        int
	}
)

// SanitizeZipEntryPath normalizes and validates a relative ZIP entry path, blocking
// traversal (".."), absolute paths, drive letters, empty segments, and control characters.
func SanitizeZipEntryPath(raw string) (string, bool) {
	if raw == "" {
		return "", false
	}
	if strings.ContainsRune(raw, '\x00') {
		return "", false
	}
	for _, r := range raw {
		if r < 0x20 || r == 0x7f {
			return "", false
		}
	}
	normalized := strings.ReplaceAll(raw, "\\", "/")
	if strings.HasPrefix(normalized, "/") {
		return "", false
	}
	parts := strings.Split(normalized, "/")
	cleaned := make([]string, 0, len(parts))
	for i, seg := range parts {
		if seg == "" || seg == "." || seg == ".." {
			return "", false
		}
		if i == 0 && len(seg) >= 2 && seg[1] == ':' && unicode.IsLetter(rune(seg[0])) {
			return "", false
		}
		cleaned = append(cleaned, seg)
	}
	if len(cleaned) == 0 {
		return "", false
	}
	out := strings.Join(cleaned, "/")
	if out == "" || strings.HasPrefix(out, "/") || strings.Contains(out, "..") && hasDotDotSegment(out) {
		return "", false
	}
	return out, true
}

func hasDotDotSegment(p string) bool {
	for _, seg := range strings.Split(p, "/") {
		if seg == ".." {
			return true
		}
	}
	return false
}

func normalizeExportPathPrefix(raw string) (string, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return "", serializer.NewError(serializer.CodeParamErr, "path_prefix is required when scope is folder", nil)
	}
	if strings.ContainsRune(trimmed, '\x00') || strings.Contains(trimmed, "\\") {
		return "", serializer.NewError(serializer.CodeParamErr, "Invalid path_prefix", nil)
	}
	for _, seg := range strings.Split(trimmed, "/") {
		if seg == ".." {
			return "", serializer.NewError(serializer.CodeParamErr, "path_prefix cannot contain '..'", nil)
		}
	}
	norm := path.Clean("/" + strings.TrimPrefix(trimmed, "/"))
	if isVaultProtectedPath(norm) {
		return "", serializer.NewError(serializer.CodeNoPermissionErr, "Zero-knowledge /vault paths cannot be exported", nil)
	}
	return norm, nil
}

func pathMatchesPrefix(vPath, prefix string) bool {
	cleanPath := path.Clean("/" + strings.TrimPrefix(vPath, "/"))
	cleanPrefix := path.Clean("/" + strings.TrimPrefix(prefix, "/"))
	if cleanPrefix == "/" {
		return true
	}
	return cleanPath == cleanPrefix || strings.HasPrefix(cleanPath, cleanPrefix+"/")
}

func sanitizeHighlightFileStem(name, fallback string) string {
	base := strings.TrimSpace(name)
	if base == "" {
		base = fallback
	}
	base = strings.ReplaceAll(base, "/", "_")
	base = strings.ReplaceAll(base, "\\", "_")
	base = strings.ReplaceAll(base, ":", "_")
	base = strings.ReplaceAll(base, "..", "_")
	var b strings.Builder
	for _, r := range base {
		if r < 0x20 || r == 0x7f || strings.ContainsRune("<>\"|?*", r) {
			b.WriteByte('_')
			continue
		}
		b.WriteRune(r)
	}
	out := strings.Trim(b.String(), " ._")
	if out == "" {
		out = "reading-notes"
	}
	if ext := strings.ToLower(path.Ext(out)); ext == ".md" || ext == ".markdown" || ext == ".pdf" || ext == ".epub" {
		out = strings.TrimSuffix(out, path.Ext(out))
	}
	out = strings.Trim(out, " ._")
	if out == "" {
		return "reading-notes"
	}
	runes := []rune(out)
	if len(runes) > 96 {
		out = string(runes[:96])
	}
	return out
}

func allocateUniqueZipPath(desired string, used map[string]bool) (string, bool) {
	safe, ok := SanitizeZipEntryPath(desired)
	if !ok {
		return "", false
	}
	key := strings.ToLower(safe)
	if !used[key] {
		used[key] = true
		return safe, true
	}
	dir := path.Dir(safe)
	base := path.Base(safe)
	ext := path.Ext(base)
	stem := strings.TrimSuffix(base, ext)
	for i := 2; i < 10000; i++ {
		candidateName := fmt.Sprintf("%s-%d%s", stem, i, ext)
		candidate := candidateName
		if dir != "." && dir != "" {
			candidate = dir + "/" + candidateName
		}
		cKey := strings.ToLower(candidate)
		if !used[cKey] {
			used[cKey] = true
			return candidate, true
		}
	}
	return "", false
}

// PrepareKnowledgeVaultExport validates permissions, scopes, safety caps, and builds the
// streaming export plan BEFORE writing HTTP ZIP headers so errors fail cleanly as JSON.
func PrepareKnowledgeVaultExport(ctx context.Context, input *ExportKnowledgeVaultInput) (*KnowledgeExportPlan, error) {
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
	if input == nil {
		input = &ExportKnowledgeVaultInput{}
	}

	scope := strings.ToLower(strings.TrimSpace(input.Scope))
	if scope == "" {
		scope = "all"
	}
	if scope != "all" && scope != "starred" && scope != "folder" {
		return nil, serializer.NewError(serializer.CodeParamErr, "Invalid export scope (expected all, starred, or folder)", nil)
	}

	var pathPrefix string
	if scope == "folder" {
		norm, pErr := normalizeExportPathPrefix(input.PathPrefix)
		if pErr != nil {
			return nil, pErr
		}
		if patCtx != nil && !patCtx.AllowsPath(norm) {
			return nil, serializer.NewError(serializer.CodeNoPermissionErr, "Requested path_prefix is outside token boundary", nil)
		}
		pathPrefix = norm
	}

	includeHighlights := true
	if input.IncludeHighlights != nil {
		includeHighlights = *input.IncludeHighlights
	}
	includeMOC := true
	if input.IncludeMOC != nil {
		includeMOC = *input.IncludeMOC
	}
	includeGraph := true
	if input.IncludeGraph != nil {
		includeGraph = *input.IncludeGraph
	}

	db := dep.DBClient()
	activePaths, err := dep.FileClient().ActiveFolderVirtualPaths(ctx, actor.ID)
	if err != nil {
		return nil, serializer.NewError(serializer.CodeDBError, "Failed to resolve active folders", err)
	}

	// Query active non-symbolic regular files owned by the actor.
	allFiles, err := db.File.Query().
		Where(
			file.OwnerID(actor.ID),
			file.Type(int(types.FileTypeFile)),
			file.IsSymbolic(false),
			file.DeletedAtIsNil(),
		).
		All(ctx)
	if err != nil {
		return nil, serializer.NewError(serializer.CodeDBError, "Failed to query user files", err)
	}

	mdCandidates := make([]*ent.File, 0, len(allFiles))
	mdIDs := make([]int, 0, len(allFiles))
	for _, f := range allFiles {
		if !isMarkdownFileName(f.Name) {
			continue
		}
		parentPath, active := activePaths[f.FileChildren]
		if !active {
			continue
		}
		vPath := joinVirtualPath(parentPath, f.Name)
		if isVaultProtectedPath(vPath) {
			continue
		}
		if patCtx != nil && !patCtx.AllowsPath(vPath) {
			continue
		}
		if scope == "folder" && !pathMatchesPrefix(vPath, pathPrefix) {
			continue
		}
		mdCandidates = append(mdCandidates, f)
		mdIDs = append(mdIDs, f.ID)
	}

	starredIDs := make(map[int]bool)
	trashedIDs := make(map[int]bool)
	if len(mdIDs) > 0 {
		metaRows, mErr := db.Metadata.Query().
			Where(
				metadata.FileIDIn(mdIDs...),
				metadata.NameIn(StarredMetadataKey, "sys:restore_uri"),
				metadata.DeletedAtIsNil(),
			).
			All(ctx)
		if mErr != nil {
			return nil, serializer.NewError(serializer.CodeDBError, "Failed to load file metadata", mErr)
		}
		for _, mr := range metaRows {
			if mr.Name == "sys:restore_uri" {
				trashedIDs[mr.FileID] = true
			}
			if mr.Name == StarredMetadataKey && mr.Value == StarredMetadataValue {
				starredIDs[mr.FileID] = true
			}
		}
	}

	// Also capture starred non-markdown IDs (encoded) so scope="starred" can match highlights on starred PDFs/EPUBs.
	hasher := dep.HashIDEncoder()
	starredEncodedIDs := make(map[string]bool)
	if scope == "starred" || includeHighlights {
		starMeta, sErr := db.Metadata.Query().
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
			All(ctx)
		if sErr == nil {
			for _, mr := range starMeta {
				starredEncodedIDs[hashid.EncodeFileID(hasher, mr.FileID)] = true
			}
		}
	}

	usedZipPaths := map[string]bool{
		"readme-moc.md":        true,
		"knowledge-graph.json": true,
	}
	notes := make([]KnowledgeExportNote, 0, len(mdCandidates))
	var declaredBytes int64
	for _, f := range mdCandidates {
		if trashedIDs[f.ID] {
			continue
		}
		isStarred := starredIDs[f.ID]
		if scope == "starred" && !isStarred {
			continue
		}
		parentPath := activePaths[f.FileChildren]
		vPath := joinVirtualPath(parentPath, f.Name)
		rel := strings.TrimPrefix(vPath, "/")
		zipPath, ok := allocateUniqueZipPath(rel, usedZipPaths)
		if !ok {
			continue
		}
		notes = append(notes, KnowledgeExportNote{
			File:        f,
			EncodedID:   hashid.EncodeFileID(hasher, f.ID),
			VirtualPath: vPath,
			ParentPath:  parentPath,
			FolderGroup: topFolderGroup(vPath),
			ZipPath:     zipPath,
			Starred:     isStarred,
		})
		if len(notes) > MaxKnowledgeExportFiles {
			return nil, serializer.NewError(
				serializer.CodeParamErr,
				fmt.Sprintf("Export exceeds maximum file count limit (%d files). Narrow scope with path_prefix or starred.", MaxKnowledgeExportFiles),
				nil,
			)
		}
		if f.Size > 0 {
			declaredBytes += f.Size
			if declaredBytes > MaxKnowledgeExportBytes {
				return nil, serializer.NewError(
					serializer.CodeParamErr,
					"Export exceeds maximum raw size limit (200 MiB). Narrow scope with path_prefix or starred.",
					nil,
				)
			}
		}
	}

	sort.Slice(notes, func(i, j int) bool {
		return notes[i].VirtualPath < notes[j].VirtualPath
	})

	now := time.Now().UTC()
	plan := &KnowledgeExportPlan{
		Dep:               dep,
		Actor:             actor,
		PAT:               patCtx,
		Scope:             scope,
		PathPrefix:        pathPrefix,
		IncludeHighlights: includeHighlights,
		IncludeMOC:        includeMOC,
		IncludeGraph:      includeGraph,
		Filename:          fmt.Sprintf("pagenest-knowledge-vault-%s.zip", now.Format("2006-01-02")),
		ExportedAt:        now,
		Notes:             notes,
	}

	// Reading annotations & continue-reading list (if reading store is configured).
	if store, sErr := readingStoreFromCtx(ctx); sErr == nil && store != nil {
		if includeHighlights {
			recs, _, qErr := store.ListAnnotationsFiltered(ctx, inventory.ReadingAnnotationFilter{
				UserID: actor.ID,
				Limit:  maxExportHighlightLimit,
			})
			if qErr == nil && len(recs) > 0 {
				activeInfo := loadActiveFilePathsForKeys(ctx, dep, actor.ID, extractAnnotationKeys(recs))
				groupOrder := make([]string, 0)
				groups := make(map[string]*exportHighlightGroup)
				for _, rec := range recs {
					dto := toReadingAnnotationDTO(rec)
					vPath, _, trashed := resolveHubFilePath(dto.FileID, dto.FileURI, activeInfo)
					if trashed {
						continue
					}
					if vPath != "" && isVaultProtectedPath(vPath) {
						continue
					}
					if dto.FileURI != "" {
						rawURIPath := strings.TrimPrefix(dto.FileURI, "cloudreve://my")
						if rawURIPath != dto.FileURI && isVaultProtectedPath(rawURIPath) {
							continue
						}
					}
					if patCtx != nil {
						// Fail closed for PATs when annotation target path cannot be verified inside path_prefix.
						if vPath == "" || !patCtx.AllowsPath(vPath) {
							continue
						}
					}
					if scope == "folder" {
						if vPath == "" || !pathMatchesPrefix(vPath, pathPrefix) {
							continue
						}
					}
					if scope == "starred" {
						if !starredEncodedIDs[dto.FileID] {
							continue
						}
					}

					g := groups[dto.FileID]
					if g == nil {
						stem := sanitizeHighlightFileStem(dto.FileName, dto.FileID)
						zPath, ok := allocateUniqueZipPath("Reading-Highlights/"+stem+".md", usedZipPaths)
						if !ok {
							continue
						}
						g = &exportHighlightGroup{
							fileKey:     dto.FileID,
							fileName:    firstNonEmpty(dto.FileName, dto.FileID),
							fileURI:     dto.FileURI,
							virtualPath: vPath,
							kind:        dto.Kind,
							zipPath:     zPath,
						}
						groups[dto.FileID] = g
						groupOrder = append(groupOrder, dto.FileID)
					}
					g.items = append(g.items, dto)
					plan.HighlightsCount++
				}
				for _, key := range groupOrder {
					plan.highlightGroups = append(plan.highlightGroups, *groups[key])
				}
			}
		}

		if includeMOC {
			progressRecs, pErr := store.ListRecentProgress(ctx, actor.ID, maxExportMOCProgress)
			if pErr == nil && len(progressRecs) > 0 {
				activeInfo := loadActiveFilePathsForKeys(ctx, dep, actor.ID, extractProgressKeys(progressRecs))
				for _, rec := range progressRecs {
					dto := toReadingProgressDTO(rec)
					vPath, parentURI, trashed := resolveHubFilePath(dto.FileID, dto.FileURI, activeInfo)
					if trashed {
						continue
					}
					if vPath != "" && isVaultProtectedPath(vPath) {
						continue
					}
					if patCtx != nil && (vPath == "" || !patCtx.AllowsPath(vPath)) {
						continue
					}
					if scope == "folder" && (vPath == "" || !pathMatchesPrefix(vPath, pathPrefix)) {
						continue
					}
					if scope == "starred" && !starredEncodedIDs[dto.FileID] {
						continue
					}
					plan.continueReading = append(plan.continueReading, ReadingHubProgressItemDTO{
						ReadingProgressDTO: dto,
						VirtualPath:        vPath,
						ParentURI:          parentURI,
						LocationSummary:    formatProgressLocationSummary(dto),
					})
				}
			}
		}
	}

	return plan, nil
}

// StreamKnowledgeVaultZip writes the prepared KnowledgeExportPlan directly to w using
// archive/zip streaming compression and emits an audit event on completion.
func StreamKnowledgeVaultZip(ctx context.Context, w io.Writer, plan *KnowledgeExportPlan) (*KnowledgeExportStats, error) {
	if plan == nil {
		return nil, serializer.NewError(serializer.CodeInternalSetting, "Missing export plan", nil)
	}
	zw := zip.NewWriter(w)
	stats := &KnowledgeExportStats{
		HighlightDocs:      len(plan.highlightGroups),
		HighlightsExported: plan.HighlightsCount,
	}

	fm := manager.NewFileManager(plan.Dep, plan.Actor)
	defer fm.Recycle()

	// Optionally preload search-index content only as fallback when a file has no primary entity.
	idxFallback := make(map[int]string)
	if len(plan.Notes) > 0 && plan.Dep.DBClient() != nil {
		ids := make([]int, 0, len(plan.Notes))
		for _, n := range plan.Notes {
			if n.File.PrimaryEntity == 0 {
				ids = append(ids, n.File.ID)
			}
		}
		if len(ids) > 0 {
			if rows, err := plan.Dep.DBClient().FileSearchIndex.Query().
				Where(
					filesearchindex.FileIDIn(ids...),
					filesearchindex.OwnerID(plan.Actor.ID),
					filesearchindex.DeletedAtIsNil(),
				).
				All(ctx); err == nil {
				for _, r := range rows {
					idxFallback[r.FileID] = r.ContentText
				}
			}
		}
	}

	needGraphContent := plan.IncludeGraph || plan.IncludeMOC
	noteContents := make([]string, len(plan.Notes))
	skippedNotes := make([]string, 0)
	var remaining int64 = MaxKnowledgeExportBytes

	for i, n := range plan.Notes {
		if ctx.Err() != nil {
			_ = zw.Close()
			return stats, ctx.Err()
		}
		if remaining <= 0 {
			skippedNotes = append(skippedNotes, n.VirtualPath+" (export byte limit reached)")
			stats.NotesSkipped++
			continue
		}

		// Write real bytes from primary entity source; handle empty/missing cleanly.
		var rawSrc io.ReadCloser
		if n.File.PrimaryEntity > 0 {
			src, err := fm.GetEntitySource(ctx, n.File.PrimaryEntity)
			if err != nil {
				skippedNotes = append(skippedNotes, n.VirtualPath+" (content unavailable)")
				stats.NotesSkipped++
				continue
			}
			rawSrc = src
		} else if fb, ok := idxFallback[n.File.ID]; ok {
			rawSrc = io.NopCloser(strings.NewReader(fb))
		} else {
			rawSrc = io.NopCloser(strings.NewReader(""))
		}

		hdr := &zip.FileHeader{
			Name:     n.ZipPath,
			Method:   zip.Deflate,
			Modified: n.File.UpdatedAt,
		}
		entryWriter, err := zw.CreateHeader(hdr)
		if err != nil {
			_ = rawSrc.Close()
			_ = zw.Close()
			return stats, err
		}

		limited := &io.LimitedReader{R: rawSrc, N: remaining}
		var capBuf bytes.Buffer
		var dst io.Writer = entryWriter
		if needGraphContent {
			dst = io.MultiWriter(entryWriter, &cappedBufferWriter{buf: &capBuf, limit: maxExportNoteGraphBytes})
		}
		written, copyErr := io.Copy(dst, limited)
		_ = rawSrc.Close()
		if copyErr != nil {
			_ = zw.Close()
			return stats, copyErr
		}
		remaining -= written
		stats.BytesWritten += written
		stats.NotesExported++
		if needGraphContent {
			noteContents[i] = capBuf.String()
		}
	}

	// Write Reading-Highlights/<doc>.md entries.
	for _, grp := range plan.highlightGroups {
		if ctx.Err() != nil {
			_ = zw.Close()
			return stats, ctx.Err()
		}
		md := renderHighlightGroupMarkdown(grp, plan.ExportedAt)
		if remaining < int64(len(md)) {
			break
		}
		nBytes, err := writeStringZipEntry(zw, grp.zipPath, md, plan.ExportedAt)
		if err != nil {
			_ = zw.Close()
			return stats, err
		}
		remaining -= nBytes
		stats.BytesWritten += nBytes
	}

	// Build knowledge graph from exported notes when requested for JSON or MOC.
	var graph *KnowledgeVaultGraphJSON
	if plan.IncludeGraph || plan.IncludeMOC {
		graph = buildVaultExportGraph(plan, noteContents)
		stats.LinksCount = graph.Stats.TotalLinks
		stats.OrphanCount = graph.Stats.OrphanCount
	}

	if plan.IncludeGraph && graph != nil {
		rawJSON, err := json.MarshalIndent(graph, "", "  ")
		if err != nil {
			_ = zw.Close()
			return stats, err
		}
		nBytes, err := writeBytesZipEntry(zw, "knowledge-graph.json", rawJSON, plan.ExportedAt)
		if err != nil {
			_ = zw.Close()
			return stats, err
		}
		stats.BytesWritten += nBytes
	}

	if plan.IncludeMOC {
		moc := renderKnowledgeMOC(plan, graph, skippedNotes)
		nBytes, err := writeStringZipEntry(zw, "README-MOC.md", moc, plan.ExportedAt)
		if err != nil {
			_ = zw.Close()
			return stats, err
		}
		stats.BytesWritten += nBytes
	}

	if err := zw.Close(); err != nil {
		return stats, err
	}

	RecordAudit(ctx, audit.Entry{
		Action:     "knowledge.export_vault",
		Category:   "file",
		TargetType: "knowledge_vault",
		TargetName: plan.Filename,
		Outcome:    "success",
		Details: map[string]any{
			"scope":              plan.Scope,
			"path_prefix":        plan.PathPrefix,
			"notes_exported":     stats.NotesExported,
			"notes_skipped":      stats.NotesSkipped,
			"highlights_count":   stats.HighlightsExported,
			"links_count":        stats.LinksCount,
			"bytes_written":      stats.BytesWritten,
			"include_highlights": plan.IncludeHighlights,
			"include_moc":        plan.IncludeMOC,
			"include_graph":      plan.IncludeGraph,
		},
	})

	return stats, nil
}

type cappedBufferWriter struct {
	buf   *bytes.Buffer
	limit int
}

func (w *cappedBufferWriter) Write(p []byte) (int, error) {
	rem := w.limit - w.buf.Len()
	if rem > 0 {
		if len(p) <= rem {
			_, _ = w.buf.Write(p)
		} else {
			_, _ = w.buf.Write(p[:rem])
		}
	}
	return len(p), nil
}

func writeStringZipEntry(zw *zip.Writer, entryPath, content string, modTime time.Time) (int64, error) {
	return writeBytesZipEntry(zw, entryPath, []byte(content), modTime)
}

func writeBytesZipEntry(zw *zip.Writer, entryPath string, data []byte, modTime time.Time) (int64, error) {
	safe, ok := SanitizeZipEntryPath(entryPath)
	if !ok {
		return 0, fmt.Errorf("unsafe zip entry path: %q", entryPath)
	}
	w, err := zw.CreateHeader(&zip.FileHeader{
		Name:     safe,
		Method:   zip.Deflate,
		Modified: modTime,
	})
	if err != nil {
		return 0, err
	}
	n, err := w.Write(data)
	return int64(n), err
}

func buildVaultExportGraph(plan *KnowledgeExportPlan, contents []string) *KnowledgeVaultGraphJSON {
	type exportGraphDoc struct {
		note      KnowledgeExportNote
		content   string
		nodeIndex int
	}
	docs := make([]*exportGraphDoc, len(plan.Notes))
	nodes := make([]DocGraphNodeDTO, len(plan.Notes))
	byPathFold := make(map[string]*exportGraphDoc, len(plan.Notes))
	byNoExtPathFold := make(map[string]*exportGraphDoc, len(plan.Notes))
	byNameFold := make(map[string][]*exportGraphDoc, len(plan.Notes))
	byStemFold := make(map[string][]*exportGraphDoc, len(plan.Notes))
	allRelPaths := make([]string, len(plan.Notes))

	for i, n := range plan.Notes {
		content := ""
		if i < len(contents) {
			content = contents[i]
		}
		d := &exportGraphDoc{note: n, content: content, nodeIndex: i}
		docs[i] = d
		nodes[i] = DocGraphNodeDTO{
			FileID:      n.EncodedID,
			Name:        n.File.Name,
			FileURI:     joinMyURI(n.VirtualPath),
			VirtualPath: n.VirtualPath,
			FolderGroup: n.FolderGroup,
			Size:        n.File.Size,
			UpdatedAt:   n.File.UpdatedAt,
			WordCount:   countMarkdownWords(content),
		}
		lp := strings.ToLower(n.VirtualPath)
		byPathFold[lp] = d
		byNoExtPathFold[strings.ToLower(stripMarkdownExt(n.VirtualPath))] = d
		allRelPaths[i] = strings.TrimPrefix(n.VirtualPath, "/")

		ln := strings.ToLower(n.File.Name)
		byNameFold[ln] = append(byNameFold[ln], d)
		ls := strings.ToLower(stripMarkdownExt(n.File.Name))
		byStemFold[ls] = append(byStemFold[ls], d)
	}

	pickBest := func(cands []*exportGraphDoc, src *exportGraphDoc) *exportGraphDoc {
		var best *exportGraphDoc
		bestSameDir := false
		bestDepth := 1 << 30
		for _, c := range cands {
			if c == src {
				continue
			}
			sameDir := strings.EqualFold(path.Clean(c.note.ParentPath), path.Clean(src.note.ParentPath))
			depth := strings.Count(c.note.VirtualPath, "/")
			if best == nil ||
				(sameDir && !bestSameDir) ||
				(sameDir == bestSameDir && depth < bestDepth) ||
				(sameDir == bestSameDir && depth == bestDepth && c.note.VirtualPath < best.note.VirtualPath) {
				best = c
				bestSameDir = sameDir
				bestDepth = depth
			}
		}
		return best
	}

	resolveWiki := func(src *exportGraphDoc, rawTarget string) *exportGraphDoc {
		cleanTarget := strings.ReplaceAll(strings.TrimPrefix(strings.TrimSpace(rawTarget), "./"), "\\", "/")
		if cleanTarget == "" {
			return nil
		}
		if strings.Contains(cleanTarget, "/") {
			trimmed := strings.TrimPrefix(cleanTarget, "/")
			trimmedNoExt := stripMarkdownExt(trimmed)
			if d := byPathFold["/"+strings.ToLower(trimmed)]; d != nil && d != src {
				return d
			}
			if d := byNoExtPathFold["/"+strings.ToLower(trimmedNoExt)]; d != nil && d != src {
				return d
			}
			for i, rel := range allRelPaths {
				cand := docs[i]
				if cand == src {
					continue
				}
				if hasPathSegmentSuffixFold(rel, trimmed) || hasPathSegmentSuffixFold(stripMarkdownExt(rel), trimmedNoExt) {
					return cand
				}
			}
			return nil
		}
		lc := strings.ToLower(cleanTarget)
		if d := pickBest(byNameFold[lc], src); d != nil {
			return d
		}
		return pickBest(byStemFold[lc], src)
	}

	type edgeKey struct{ source, target string }
	seen := make(map[edgeKey]bool)
	edges := make([]DocGraphEdgeDTO, 0)
	truncated := false
	for _, src := range docs {
		if src.content == "" {
			continue
		}
		for _, lnk := range extractMarkdownOutboundLinks(src.content, src.note.ParentPath) {
			var dst *exportGraphDoc
			if lnk.matchType == "wikilink" {
				dst = resolveWiki(src, lnk.target)
			} else {
				lr := strings.ToLower(lnk.resolved)
				dst = byPathFold[lr]
				if dst == nil {
					dst = byNoExtPathFold[lr]
				}
			}
			if dst == nil || dst == src {
				continue
			}
			ek := edgeKey{source: src.note.EncodedID, target: dst.note.EncodedID}
			if seen[ek] {
				continue
			}
			if len(edges) >= maxGraphEdges {
				truncated = true
				break
			}
			seen[ek] = true
			edges = append(edges, DocGraphEdgeDTO{
				Source:    src.note.EncodedID,
				Target:    dst.note.EncodedID,
				MatchType: lnk.matchType,
			})
			nodes[src.nodeIndex].OutboundCount++
			nodes[dst.nodeIndex].InboundCount++
		}
	}

	sort.Slice(edges, func(i, j int) bool {
		if edges[i].Source != edges[j].Source {
			return edges[i].Source < edges[j].Source
		}
		return edges[i].Target < edges[j].Target
	})

	orphanCount := 0
	for i := range nodes {
		if nodes[i].InboundCount == 0 && nodes[i].OutboundCount == 0 {
			nodes[i].Orphan = true
			orphanCount++
		}
	}

	return &KnowledgeVaultGraphJSON{
		ExportedAt: plan.ExportedAt.Format(time.RFC3339),
		Scope:      plan.Scope,
		PathPrefix: plan.PathPrefix,
		Nodes:      nodes,
		Edges:      edges,
		Stats: DocGraphStatsDTO{
			TotalNotes:  len(nodes),
			TotalLinks:  len(edges),
			OrphanCount: orphanCount,
			Truncated:   truncated,
		},
	}
}

func renderHighlightGroupMarkdown(grp exportHighlightGroup, exportedAt time.Time) string {
	var md strings.Builder
	md.WriteString("---\n")
	fmt.Fprintf(&md, "title: %q\n", grp.fileName+" — Reading Highlights")
	fmt.Fprintf(&md, "source_file: %q\n", grp.fileName)
	if grp.virtualPath != "" {
		fmt.Fprintf(&md, "source_path: %q\n", grp.virtualPath)
	}
	if grp.kind != "" {
		fmt.Fprintf(&md, "format: %q\n", grp.kind)
	}
	fmt.Fprintf(&md, "annotation_count: %d\n", len(grp.items))
	fmt.Fprintf(&md, "exported_at: %q\n", exportedAt.Format(time.RFC3339))
	md.WriteString("tags:\n  - reading-highlights\n  - pagenest-drive\n")
	md.WriteString("---\n\n")
	fmt.Fprintf(&md, "# %s\n\n", grp.fileName)
	if grp.virtualPath != "" {
		fmt.Fprintf(&md, "> Source: `%s` · Format: `%s` · Items: **%d**\n\n", grp.virtualPath, grp.kind, len(grp.items))
	} else {
		fmt.Fprintf(&md, "> Format: `%s` · Items: **%d**\n\n", grp.kind, len(grp.items))
	}
	for _, dto := range grp.items {
		loc := formatAnchorLabel(dto.Anchor)
		badge := strings.ToUpper(firstNonEmpty(dto.Type, "highlight"))
		if loc != "" {
			fmt.Fprintf(&md, "## [%s] %s\n\n", badge, loc)
		} else {
			fmt.Fprintf(&md, "## [%s]\n\n", badge)
		}
		if dto.Color != "" {
			fmt.Fprintf(&md, "_Color: %s_\n\n", dto.Color)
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
	return md.String()
}

func renderKnowledgeMOC(plan *KnowledgeExportPlan, graph *KnowledgeVaultGraphJSON, skipped []string) string {
	starredNotes := make([]KnowledgeExportNote, 0)
	byFolder := make(map[string][]KnowledgeExportNote)
	for _, n := range plan.Notes {
		if n.Starred {
			starredNotes = append(starredNotes, n)
		}
		byFolder[n.FolderGroup] = append(byFolder[n.FolderGroup], n)
	}
	folderNames := make([]string, 0, len(byFolder))
	for k := range byFolder {
		folderNames = append(folderNames, k)
	}
	sort.Strings(folderNames)

	totalLinks := 0
	orphans := make([]DocGraphNodeDTO, 0)
	if graph != nil {
		totalLinks = graph.Stats.TotalLinks
		for _, node := range graph.Nodes {
			if node.Orphan {
				orphans = append(orphans, node)
			}
		}
	}

	var md strings.Builder
	md.WriteString("---\n")
	fmt.Fprintf(&md, "title: %q\n", "PageNest Knowledge Vault — Map of Content")
	fmt.Fprintf(&md, "exported_at: %q\n", plan.ExportedAt.Format(time.RFC3339))
	fmt.Fprintf(&md, "scope: %q\n", plan.Scope)
	if plan.PathPrefix != "" {
		fmt.Fprintf(&md, "path_prefix: %q\n", plan.PathPrefix)
	}
	fmt.Fprintf(&md, "notes_count: %d\n", len(plan.Notes))
	fmt.Fprintf(&md, "starred_count: %d\n", len(starredNotes))
	fmt.Fprintf(&md, "highlights_count: %d\n", plan.HighlightsCount)
	fmt.Fprintf(&md, "links_count: %d\n", totalLinks)
	fmt.Fprintf(&md, "orphan_count: %d\n", len(orphans))
	md.WriteString("tags:\n  - moc\n  - knowledge-vault\n  - pagenest-drive\n")
	md.WriteString("---\n\n")

	md.WriteString("# PageNest Knowledge Vault\n\n")
	fmt.Fprintf(&md, "> Exported on **%s** · Zero-lock-in Obsidian / Markdown compatible archive.\n\n", plan.ExportedAt.Format("2006-01-02"))

	md.WriteString("## Summary\n\n")
	md.WriteString("| Metric | Value |\n| :--- | ---: |\n")
	fmt.Fprintf(&md, "| Export Scope | `%s` |\n", plan.Scope)
	if plan.PathPrefix != "" {
		fmt.Fprintf(&md, "| Folder Prefix | `%s` |\n", plan.PathPrefix)
	}
	fmt.Fprintf(&md, "| Markdown Notes | %d |\n", len(plan.Notes))
	fmt.Fprintf(&md, "| Starred Notes | %d |\n", len(starredNotes))
	fmt.Fprintf(&md, "| Reading Highlights | %d (%d documents) |\n", plan.HighlightsCount, len(plan.highlightGroups))
	fmt.Fprintf(&md, "| Internal Bi-Links | %d |\n", totalLinks)
	fmt.Fprintf(&md, "| Orphan Notes | %d |\n\n", len(orphans))

	md.WriteString("## Starred Notes\n\n")
	if len(starredNotes) == 0 {
		md.WriteString("_No starred Markdown notes in this export._\n\n")
	} else {
		for _, n := range starredNotes {
			fmt.Fprintf(&md, "- [[%s]] — [%s](%s)\n", stripMarkdownExt(n.ZipPath), n.VirtualPath, encodeRelativeLinkPath(n.ZipPath))
		}
		md.WriteByte('\n')
	}

	md.WriteString("## Continue Reading\n\n")
	if len(plan.continueReading) == 0 {
		md.WriteString("_No active reading progress recorded for this scope._\n\n")
	} else {
		for _, item := range plan.continueReading {
			name := firstNonEmpty(item.FileName, item.VirtualPath, item.FileID)
			if item.LocationSummary != "" {
				fmt.Fprintf(&md, "- **%s** (%d%% · %s)\n", name, item.Percent, item.LocationSummary)
			} else {
				fmt.Fprintf(&md, "- **%s** (%d%%)\n", name, item.Percent)
			}
		}
		md.WriteByte('\n')
	}

	md.WriteString("## Directory Navigation\n\n")
	if len(folderNames) == 0 {
		md.WriteString("_No Markdown notes matched this export scope._\n\n")
	} else {
		for _, fg := range folderNames {
			fmt.Fprintf(&md, "### %s\n\n", fg)
			for _, n := range byFolder[fg] {
				fmt.Fprintf(&md, "- [%s](%s)\n", n.File.Name, encodeRelativeLinkPath(n.ZipPath))
			}
			md.WriteByte('\n')
		}
	}

	if len(plan.highlightGroups) > 0 {
		md.WriteString("## Reading Highlights\n\n")
		for _, g := range plan.highlightGroups {
			fmt.Fprintf(&md, "- [%s](%s) (%d items)\n", g.fileName, encodeRelativeLinkPath(g.zipPath), len(g.items))
		}
		md.WriteByte('\n')
	}

	md.WriteString("## Orphan Notes\n\n")
	if len(orphans) == 0 {
		md.WriteString("_Every exported note is connected by at least one link._\n\n")
	} else {
		fmt.Fprintf(&md, "_%d note(s) currently have no inbound or outbound links within this export._\n\n", len(orphans))
		limit := len(orphans)
		if limit > 50 {
			limit = 50
		}
		for _, o := range orphans[:limit] {
			fmt.Fprintf(&md, "- `%s`\n", o.VirtualPath)
		}
		if len(orphans) > 50 {
			fmt.Fprintf(&md, "- _...and %d more (see `knowledge-graph.json`)._\n", len(orphans)-50)
		}
		md.WriteByte('\n')
	}

	if len(skipped) > 0 {
		md.WriteString("## Skipped Notes\n\n")
		for _, s := range skipped {
			fmt.Fprintf(&md, "- `%s`\n", s)
		}
		md.WriteByte('\n')
	}

	return md.String()
}

func encodeRelativeLinkPath(zipPath string) string {
	return strings.ReplaceAll(zipPath, " ", "%20")
}

func firstNonEmpty(vals ...string) string {
	for _, v := range vals {
		if strings.TrimSpace(v) != "" {
			return v
		}
	}
	return ""
}
