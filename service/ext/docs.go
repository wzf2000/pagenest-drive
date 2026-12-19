package ext

import (
	"context"
	"net/url"
	"path"
	"regexp"
	"sort"
	"strings"
	"time"
	"unicode"

	"github.com/wzf2000/pagenest-drive/application/constants"
	"github.com/wzf2000/pagenest-drive/ent"
	"github.com/wzf2000/pagenest-drive/ent/file"
	"github.com/wzf2000/pagenest-drive/ent/filesearchindex"
	"github.com/wzf2000/pagenest-drive/inventory/types"
	"github.com/wzf2000/pagenest-drive/pkg/filemanager/fs"
	"github.com/wzf2000/pagenest-drive/pkg/hashid"
	"github.com/wzf2000/pagenest-drive/pkg/pat"
	"github.com/wzf2000/pagenest-drive/pkg/serializer"
)

const (
	maxBacklinksLimit = 100
	maxResolveLimit   = 30
	maxGraphNodes     = 300
	maxGraphEdges     = 1500
)

var (
	wikiLinkRE     = regexp.MustCompile(`\[\[([^\]\n]+)\]\]`)
	markdownLinkRE = regexp.MustCompile(`!?\[([^\]\n]*)\]\(([^)\n]+)\)`)
	fenceLineRE    = regexp.MustCompile(`^\s{0,3}(` + "`{3,}|~{3,})")
)

type (
	BacklinkItemDTO struct {
		FileID      string    `json:"file_id"`
		FileName    string    `json:"file_name"`
		FileURI     string    `json:"file_uri"`
		VirtualPath string    `json:"virtual_path"`
		MatchType   string    `json:"match_type"` // wikilink | relative_link
		Snippet     string    `json:"snippet,omitempty"`
		UpdatedAt   time.Time `json:"updated_at"`
		Size        int64     `json:"size"`
	}

	DocumentBacklinksResponse struct {
		FileID      string            `json:"file_id"`
		FileName    string            `json:"file_name"`
		VirtualPath string            `json:"virtual_path"`
		Items       []BacklinkItemDTO `json:"items"`
	}

	DocMatchDTO struct {
		FileID      string    `json:"file_id"`
		FileName    string    `json:"file_name"`
		FileURI     string    `json:"file_uri"`
		VirtualPath string    `json:"virtual_path"`
		SameFolder  bool      `json:"same_folder"`
		UpdatedAt   time.Time `json:"updated_at"`
		Size        int64     `json:"size"`
	}

	ResolveDocLinkResponse struct {
		Query   string        `json:"query"`
		Heading string        `json:"heading,omitempty"`
		Matches []DocMatchDTO `json:"matches"`
	}

	DocGraphNodeDTO struct {
		FileID        string    `json:"file_id"`
		Name          string    `json:"name"`
		FileURI       string    `json:"file_uri"`
		VirtualPath   string    `json:"virtual_path"`
		FolderGroup   string    `json:"folder_group"`
		InboundCount  int       `json:"inbound_count"`
		OutboundCount int       `json:"outbound_count"`
		Orphan        bool      `json:"orphan"`
		Size          int64     `json:"size"`
		UpdatedAt     time.Time `json:"updated_at"`
		WordCount     int       `json:"word_count"`
	}

	DocGraphEdgeDTO struct {
		Source    string `json:"source"`
		Target    string `json:"target"`
		MatchType string `json:"match_type"` // wikilink | relative_link
	}

	DocGraphStatsDTO struct {
		TotalNotes  int  `json:"total_notes"`
		TotalLinks  int  `json:"total_links"`
		OrphanCount int  `json:"orphan_count"`
		Truncated   bool `json:"truncated"`
	}

	DocGraphResponse struct {
		Nodes []DocGraphNodeDTO `json:"nodes"`
		Edges []DocGraphEdgeDTO `json:"edges"`
		Stats DocGraphStatsDTO  `json:"stats"`
	}
)

// GetDocumentBacklinks returns Markdown files owned by the current user that link to fileID
// via [[wikilink]] or relative .md path references, using file_search_indexes with strict owner isolation.
func GetDocumentBacklinks(ctx context.Context, fileIDStr string) (*DocumentBacklinksResponse, error) {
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

	rawID := strings.TrimSpace(fileIDStr)
	if rawID == "" {
		return nil, serializer.NewError(serializer.CodeParamErr, "file_id is required", nil)
	}
	hasher := dep.HashIDEncoder()
	targetID, err := hasher.Decode(rawID, hashid.FileID)
	if err != nil {
		return nil, serializer.NewError(serializer.CodeNotFound, "Document not found", err)
	}

	db := dep.DBClient()
	if db == nil {
		return nil, serializer.NewError(serializer.CodeInternalSetting, "Database client unavailable", nil)
	}

	targetFile, err := db.File.Query().
		Where(
			file.ID(targetID),
			file.OwnerID(actor.ID),
			file.Type(int(types.FileTypeFile)),
			file.DeletedAtIsNil(),
		).
		Only(ctx)
	if err != nil {
		if ent.IsNotFound(err) {
			return nil, serializer.NewError(serializer.CodeNotFound, "Document not found", err)
		}
		return nil, serializer.NewError(serializer.CodeDBError, "Failed to load target document", err)
	}

	activePaths, err := dep.FileClient().ActiveFolderVirtualPaths(ctx, actor.ID)
	if err != nil {
		return nil, serializer.NewError(serializer.CodeDBError, "Failed to resolve folder paths", err)
	}
	parentVirtualPath, ok := activePaths[targetFile.FileChildren]
	if !ok {
		return nil, serializer.NewError(serializer.CodeNotFound, "Document not found", nil)
	}
	targetVirtualPath := joinVirtualPath(parentVirtualPath, targetFile.Name)
	if patCtx != nil && !patCtx.AllowsPath(targetVirtualPath) {
		return nil, serializer.NewError(serializer.CodeNoPermissionErr, "Target document is outside token path_prefix boundary", nil)
	}

	targetName := targetFile.Name
	targetStem := stripMarkdownExt(targetName)
	targetNoExtPath := stripMarkdownExt(targetVirtualPath)

	resp := &DocumentBacklinksResponse{
		FileID:      hashid.EncodeFileID(hasher, targetFile.ID),
		FileName:    targetName,
		VirtualPath: targetVirtualPath,
		Items:       []BacklinkItemDTO{},
	}

	if targetStem == "" && targetName == "" {
		return resp, nil
	}

	// Narrow candidate indexed files using SQL case-insensitive substring matching.
	escapedStem := url.PathEscape(targetStem)
	q := db.FileSearchIndex.Query().
		Where(
			filesearchindex.OwnerID(actor.ID),
			filesearchindex.FileIDNEQ(targetFile.ID),
			filesearchindex.DeletedAtIsNil(),
		)
	if escapedStem != "" && !strings.EqualFold(escapedStem, targetStem) {
		q = q.Where(filesearchindex.Or(
			filesearchindex.ContentTextContainsFold(targetStem),
			filesearchindex.ContentTextContainsFold(escapedStem),
		))
	} else {
		needle := targetStem
		if needle == "" {
			needle = targetName
		}
		q = q.Where(filesearchindex.ContentTextContainsFold(needle))
	}

	candidates, err := q.Limit(500).All(ctx)
	if err != nil {
		return nil, serializer.NewError(serializer.CodeDBError, "Failed to query document index", err)
	}
	if len(candidates) == 0 {
		return resp, nil
	}

	candIDs := make([]int, 0, len(candidates))
	idxByFileID := make(map[int]*ent.FileSearchIndex, len(candidates))
	for _, c := range candidates {
		if !isMarkdownFileName(c.FileName) {
			continue
		}
		candIDs = append(candIDs, c.FileID)
		idxByFileID[c.FileID] = c
	}
	if len(candIDs) == 0 {
		return resp, nil
	}

	activeFiles, err := db.File.Query().
		Where(
			file.IDIn(candIDs...),
			file.OwnerID(actor.ID),
			file.Type(int(types.FileTypeFile)),
			file.IsSymbolic(false),
			file.DeletedAtIsNil(),
		).
		All(ctx)
	if err != nil {
		return nil, serializer.NewError(serializer.CodeDBError, "Failed to verify candidate documents", err)
	}

	items := make([]BacklinkItemDTO, 0)
	for _, srcFile := range activeFiles {
		srcParentPath, active := activePaths[srcFile.FileChildren]
		if !active {
			continue
		}
		srcVirtualPath := joinVirtualPath(srcParentPath, srcFile.Name)
		if patCtx != nil && !patCtx.AllowsPath(srcVirtualPath) {
			continue
		}
		idxRow := idxByFileID[srcFile.ID]
		if idxRow == nil || idxRow.ContentText == "" {
			continue
		}

		matchType, snippet, matched := matchBacklinkContent(
			idxRow.ContentText,
			srcParentPath,
			targetVirtualPath,
			targetNoExtPath,
			targetName,
			targetStem,
		)
		if !matched {
			continue
		}

		items = append(items, BacklinkItemDTO{
			FileID:      hashid.EncodeFileID(hasher, srcFile.ID),
			FileName:    srcFile.Name,
			FileURI:     joinMyURI(srcVirtualPath),
			VirtualPath: srcVirtualPath,
			MatchType:   matchType,
			Snippet:     snippet,
			UpdatedAt:   srcFile.UpdatedAt,
			Size:        srcFile.Size,
		})
	}

	sort.Slice(items, func(i, j int) bool {
		if !items[i].UpdatedAt.Equal(items[j].UpdatedAt) {
			return items[i].UpdatedAt.After(items[j].UpdatedAt)
		}
		return items[i].VirtualPath < items[j].VirtualPath
	})
	if len(items) > maxBacklinksLimit {
		items = items[:maxBacklinksLimit]
	}
	resp.Items = items
	return resp, nil
}

// ResolveDocumentLink locates Markdown files matching a [[wikilink]] or path-qualified link
// for the authenticated user, prioritizing documents in the same directory as fromURI.
func ResolveDocumentLink(ctx context.Context, rawQuery string, fromURI string) (*ResolveDocLinkResponse, error) {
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

	targetPart, headingPart := parseWikiTarget(rawQuery)
	if targetPart == "" {
		return nil, serializer.NewError(serializer.CodeParamErr, "target query is required", nil)
	}

	var fromDir string
	if strings.TrimSpace(fromURI) != "" {
		if parsed, uErr := fs.NewUriFromString(fromURI); uErr == nil && parsed.FileSystem() == constants.FileSystemMy {
			fromDir = path.Clean(parsed.Dir())
			if fromDir == "." {
				fromDir = "/"
			}
		}
	}

	// Support explicit relative prefix if passed to resolve.
	normalizedTarget := strings.ReplaceAll(strings.TrimSpace(targetPart), "\\", "/")
	var resolvedExplicitPath string
	if strings.HasPrefix(normalizedTarget, "./") || strings.HasPrefix(normalizedTarget, "../") {
		base := fromDir
		if base == "" {
			base = "/"
		}
		resolvedExplicitPath = path.Clean(path.Join(base, normalizedTarget))
	} else if strings.HasPrefix(normalizedTarget, "/") {
		resolvedExplicitPath = path.Clean(normalizedTarget)
	}

	baseName := path.Base(normalizedTarget)
	baseNoExt := stripMarkdownExt(baseName)
	if baseNoExt == "" {
		baseNoExt = baseName
	}

	db := dep.DBClient()
	if db == nil {
		return nil, serializer.NewError(serializer.CodeInternalSetting, "Database client unavailable", nil)
	}

	candidates, err := db.File.Query().
		Where(
			file.OwnerID(actor.ID),
			file.Type(int(types.FileTypeFile)),
			file.IsSymbolic(false),
			file.DeletedAtIsNil(),
			file.Or(
				file.NameEqualFold(baseName),
				file.NameEqualFold(baseNoExt+".md"),
				file.NameEqualFold(baseNoExt+".markdown"),
				file.NameEqualFold(baseNoExt+".mdx"),
			),
		).
		All(ctx)
	if err != nil {
		return nil, serializer.NewError(serializer.CodeDBError, "Failed to resolve markdown link", err)
	}

	activePaths, err := dep.FileClient().ActiveFolderVirtualPaths(ctx, actor.ID)
	if err != nil {
		return nil, serializer.NewError(serializer.CodeDBError, "Failed to resolve folder paths", err)
	}

	hasher := dep.HashIDEncoder()
	matches := make([]DocMatchDTO, 0)
	targetHasSlash := strings.Contains(normalizedTarget, "/")
	targetSuffix := strings.TrimPrefix(normalizedTarget, "/")
	targetSuffixNoExt := stripMarkdownExt(targetSuffix)

	for _, cand := range candidates {
		parentPath, active := activePaths[cand.FileChildren]
		if !active {
			continue
		}
		vPath := joinVirtualPath(parentPath, cand.Name)
		if patCtx != nil && !patCtx.AllowsPath(vPath) {
			continue
		}

		if resolvedExplicitPath != "" {
			vNoExt := stripMarkdownExt(vPath)
			if !strings.EqualFold(vPath, resolvedExplicitPath) && !strings.EqualFold(vNoExt, stripMarkdownExt(resolvedExplicitPath)) {
				continue
			}
		} else if targetHasSlash {
			trimmedV := strings.TrimPrefix(vPath, "/")
			trimmedVNoExt := stripMarkdownExt(trimmedV)
			if !hasPathSegmentSuffixFold(trimmedV, targetSuffix) && !hasPathSegmentSuffixFold(trimmedVNoExt, targetSuffixNoExt) {
				continue
			}
		}

		sameFolder := fromDir != "" && strings.EqualFold(path.Clean(parentPath), fromDir)
		matches = append(matches, DocMatchDTO{
			FileID:      hashid.EncodeFileID(hasher, cand.ID),
			FileName:    cand.Name,
			FileURI:     joinMyURI(vPath),
			VirtualPath: vPath,
			SameFolder:  sameFolder,
			UpdatedAt:   cand.UpdatedAt,
			Size:        cand.Size,
		})
	}

	sort.Slice(matches, func(i, j int) bool {
		if matches[i].SameFolder != matches[j].SameFolder {
			return matches[i].SameFolder
		}
		di := strings.Count(matches[i].VirtualPath, "/")
		dj := strings.Count(matches[j].VirtualPath, "/")
		if di != dj {
			return di < dj
		}
		return matches[i].VirtualPath < matches[j].VirtualPath
	})
	if len(matches) > maxResolveLimit {
		matches = matches[:maxResolveLimit]
	}

	return &ResolveDocLinkResponse{
		Query:   targetPart,
		Heading: headingPart,
		Matches: matches,
	}, nil
}

// GetDocumentGraph builds a bounded [[wikilink]] and relative Markdown link graph
// from the current user's active file_search_indexes entries, respecting PAT scope and path_prefix.
func GetDocumentGraph(ctx context.Context) (*DocGraphResponse, error) {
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
	db := dep.DBClient()
	if db == nil {
		return nil, serializer.NewError(serializer.CodeInternalSetting, "Database client unavailable", nil)
	}

	activePaths, err := dep.FileClient().ActiveFolderVirtualPaths(ctx, actor.ID)
	if err != nil {
		return nil, serializer.NewError(serializer.CodeDBError, "Failed to resolve folder paths", err)
	}

	indexRows, err := db.FileSearchIndex.Query().
		Where(
			filesearchindex.OwnerID(actor.ID),
			filesearchindex.DeletedAtIsNil(),
		).
		Limit(2000).
		All(ctx)
	if err != nil {
		return nil, serializer.NewError(serializer.CodeDBError, "Failed to query document index", err)
	}

	empty := &DocGraphResponse{
		Nodes: []DocGraphNodeDTO{},
		Edges: []DocGraphEdgeDTO{},
		Stats: DocGraphStatsDTO{},
	}
	if len(indexRows) == 0 {
		return empty, nil
	}

	mdIDs := make([]int, 0, len(indexRows))
	idxByFileID := make(map[int]*ent.FileSearchIndex, len(indexRows))
	for _, row := range indexRows {
		if !isMarkdownFileName(row.FileName) {
			continue
		}
		mdIDs = append(mdIDs, row.FileID)
		idxByFileID[row.FileID] = row
	}
	if len(mdIDs) == 0 {
		return empty, nil
	}

	activeFiles, err := db.File.Query().
		Where(
			file.IDIn(mdIDs...),
			file.OwnerID(actor.ID),
			file.Type(int(types.FileTypeFile)),
			file.IsSymbolic(false),
			file.DeletedAtIsNil(),
		).
		All(ctx)
	if err != nil {
		return nil, serializer.NewError(serializer.CodeDBError, "Failed to load active documents", err)
	}

	type graphDoc struct {
		file        *ent.File
		fileID      string
		virtualPath string
		parentPath  string
		folderGroup string
		content     string
		nodeIndex   int
	}

	docs := make([]*graphDoc, 0, len(activeFiles))
	hasher := dep.HashIDEncoder()
	for _, f := range activeFiles {
		parentPath, active := activePaths[f.FileChildren]
		if !active {
			continue
		}
		vPath := joinVirtualPath(parentPath, f.Name)
		if patCtx != nil && !patCtx.AllowsPath(vPath) {
			continue
		}
		idxRow := idxByFileID[f.ID]
		content := ""
		if idxRow != nil {
			content = idxRow.ContentText
		}
		docs = append(docs, &graphDoc{
			file:        f,
			fileID:      hashid.EncodeFileID(hasher, f.ID),
			virtualPath: vPath,
			parentPath:  parentPath,
			folderGroup: topFolderGroup(vPath),
			content:     content,
		})
	}

	// Keep the most recently updated notes when truncating oversized libraries.
	truncated := len(docs) > maxGraphNodes
	sort.Slice(docs, func(i, j int) bool {
		if !docs[i].file.UpdatedAt.Equal(docs[j].file.UpdatedAt) {
			return docs[i].file.UpdatedAt.After(docs[j].file.UpdatedAt)
		}
		return docs[i].virtualPath < docs[j].virtualPath
	})
	if truncated {
		docs = docs[:maxGraphNodes]
	}

	// Re-sort deterministically by virtual path for stable initial layouts.
	sort.Slice(docs, func(i, j int) bool {
		return docs[i].virtualPath < docs[j].virtualPath
	})

	nodes := make([]DocGraphNodeDTO, len(docs))
	byPathFold := make(map[string]*graphDoc, len(docs))
	byNoExtPathFold := make(map[string]*graphDoc, len(docs))
	byNameFold := make(map[string][]*graphDoc, len(docs))
	byStemFold := make(map[string][]*graphDoc, len(docs))
	allRelPaths := make([]string, len(docs))

	for i, d := range docs {
		d.nodeIndex = i
		nodes[i] = DocGraphNodeDTO{
			FileID:      d.fileID,
			Name:        d.file.Name,
			FileURI:     joinMyURI(d.virtualPath),
			VirtualPath: d.virtualPath,
			FolderGroup: d.folderGroup,
			Size:        d.file.Size,
			UpdatedAt:   d.file.UpdatedAt,
			WordCount:   countMarkdownWords(d.content),
		}
		lp := strings.ToLower(d.virtualPath)
		byPathFold[lp] = d
		lNoExt := strings.ToLower(stripMarkdownExt(d.virtualPath))
		byNoExtPathFold[lNoExt] = d
		allRelPaths[i] = strings.TrimPrefix(d.virtualPath, "/")

		ln := strings.ToLower(d.file.Name)
		byNameFold[ln] = append(byNameFold[ln], d)
		ls := strings.ToLower(stripMarkdownExt(d.file.Name))
		byStemFold[ls] = append(byStemFold[ls], d)
	}

	pickBest := func(cands []*graphDoc, src *graphDoc) *graphDoc {
		if len(cands) == 0 {
			return nil
		}
		if len(cands) == 1 {
			return cands[0]
		}
		var best *graphDoc
		bestSameDir := false
		bestDepth := 1 << 30
		for _, c := range cands {
			if c == src {
				continue
			}
			sameDir := strings.EqualFold(path.Clean(c.parentPath), path.Clean(src.parentPath))
			depth := strings.Count(c.virtualPath, "/")
			if best == nil ||
				(sameDir && !bestSameDir) ||
				(sameDir == bestSameDir && depth < bestDepth) ||
				(sameDir == bestSameDir && depth == bestDepth && c.virtualPath < best.virtualPath) {
				best = c
				bestSameDir = sameDir
				bestDepth = depth
			}
		}
		return best
	}

	resolveGraphWikiTarget := func(src *graphDoc, rawTarget string) *graphDoc {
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

	type edgeKey struct {
		source string
		target string
	}
	seenEdges := make(map[edgeKey]bool)
	edges := make([]DocGraphEdgeDTO, 0)

	for _, src := range docs {
		if src.content == "" {
			continue
		}
		links := extractMarkdownOutboundLinks(src.content, src.parentPath)
		for _, lnk := range links {
			var dst *graphDoc
			if lnk.matchType == "wikilink" {
				dst = resolveGraphWikiTarget(src, lnk.target)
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
			key := edgeKey{source: src.fileID, target: dst.fileID}
			if seenEdges[key] {
				continue
			}
			if len(edges) >= maxGraphEdges {
				truncated = true
				break
			}
			seenEdges[key] = true
			edges = append(edges, DocGraphEdgeDTO{
				Source:    src.fileID,
				Target:    dst.fileID,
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

	return &DocGraphResponse{
		Nodes: nodes,
		Edges: edges,
		Stats: DocGraphStatsDTO{
			TotalNotes:  len(nodes),
			TotalLinks:  len(edges),
			OrphanCount: orphanCount,
			Truncated:   truncated,
		},
	}, nil
}

type extractedOutboundLink struct {
	matchType string
	target    string
	resolved  string
}

func extractMarkdownOutboundLinks(content string, sourceDir string) []extractedOutboundLink {
	lines := strings.Split(strings.ReplaceAll(content, "\r\n", "\n"), "\n")
	inFence := false
	fenceChar := byte(0)
	fenceLen := 0
	out := make([]extractedOutboundLink, 0)

	for _, line := range lines {
		if m := fenceLineRE.FindStringSubmatch(line); len(m) == 2 {
			marker := m[1]
			if !inFence {
				inFence = true
				fenceChar = marker[0]
				fenceLen = len(marker)
				continue
			}
			if marker[0] == fenceChar && len(marker) >= fenceLen && strings.TrimSpace(strings.TrimLeft(strings.TrimSpace(line), string(fenceChar))) == "" {
				inFence = false
				fenceChar = 0
				fenceLen = 0
				continue
			}
		}
		if inFence {
			continue
		}

		for _, wm := range wikiLinkRE.FindAllStringSubmatch(line, -1) {
			targetPart, _ := parseWikiTarget(strings.TrimSpace(wm[1]))
			if targetPart != "" {
				out = append(out, extractedOutboundLink{
					matchType: "wikilink",
					target:    targetPart,
				})
			}
		}

		for _, mm := range markdownLinkRE.FindAllStringSubmatch(line, -1) {
			if strings.HasPrefix(mm[0], "!") {
				continue
			}
			href := strings.TrimSpace(mm[2])
			if idx := strings.IndexAny(href, " \t"); idx > 0 {
				href = strings.TrimSpace(href[:idx])
			}
			href = strings.Trim(href, "<>")
			if href == "" || strings.HasPrefix(href, "#") {
				continue
			}
			lowerHref := strings.ToLower(href)
			if strings.HasPrefix(lowerHref, "http://") ||
				strings.HasPrefix(lowerHref, "https://") ||
				strings.HasPrefix(lowerHref, "mailto:") ||
				strings.HasPrefix(lowerHref, "tel:") ||
				strings.HasPrefix(lowerHref, "data:") {
				continue
			}
			if idx := strings.IndexAny(href, "#?"); idx >= 0 {
				href = href[:idx]
			}
			if href == "" {
				continue
			}
			if decoded, err := url.PathUnescape(href); err == nil {
				href = decoded
			}
			href = strings.ReplaceAll(href, "\\", "/")
			var resolved string
			if strings.HasPrefix(href, "/") {
				resolved = path.Clean(href)
			} else {
				baseDir := sourceDir
				if baseDir == "" {
					baseDir = "/"
				}
				resolved = path.Clean(path.Join(baseDir, href))
			}
			out = append(out, extractedOutboundLink{
				matchType: "relative_link",
				resolved:  resolved,
			})
		}
	}
	return out
}

func topFolderGroup(virtualPath string) string {
	trimmed := strings.TrimPrefix(path.Clean(virtualPath), "/")
	if slash := strings.IndexByte(trimmed, '/'); slash > 0 {
		return trimmed[:slash]
	}
	return "Root"
}

func countMarkdownWords(content string) int {
	words := 0
	inWord := false
	for _, r := range content {
		if unicode.Is(unicode.Han, r) || unicode.Is(unicode.Hiragana, r) || unicode.Is(unicode.Katakana, r) || unicode.Is(unicode.Hangul, r) {
			if inWord {
				inWord = false
			}
			words++
		} else if unicode.IsLetter(r) || unicode.IsDigit(r) {
			if !inWord {
				inWord = true
				words++
			}
		} else {
			inWord = false
		}
	}
	return words
}

func matchBacklinkContent(
	content string,
	sourceDir string,
	targetVirtualPath string,
	targetNoExtPath string,
	targetName string,
	targetStem string,
) (matchType string, snippet string, matched bool) {
	lines := strings.Split(strings.ReplaceAll(content, "\r\n", "\n"), "\n")
	inFence := false
	fenceChar := byte(0)
	fenceLen := 0

	targetRel := strings.TrimPrefix(targetVirtualPath, "/")
	targetRelNoExt := strings.TrimPrefix(targetNoExtPath, "/")

	for _, line := range lines {
		if m := fenceLineRE.FindStringSubmatch(line); len(m) == 2 {
			marker := m[1]
			if !inFence {
				inFence = true
				fenceChar = marker[0]
				fenceLen = len(marker)
				continue
			}
			if marker[0] == fenceChar && len(marker) >= fenceLen && strings.TrimSpace(strings.TrimLeft(strings.TrimSpace(line), string(fenceChar))) == "" {
				inFence = false
				fenceChar = 0
				fenceLen = 0
				continue
			}
		}
		if inFence {
			continue
		}

		// 1. Check [[wikilinks]] on this line.
		for _, wm := range wikiLinkRE.FindAllStringSubmatch(line, -1) {
			rawInner := strings.TrimSpace(wm[1])
			targetPart, _ := parseWikiTarget(rawInner)
			if targetPart == "" {
				continue
			}
			cleanTarget := strings.ReplaceAll(strings.TrimPrefix(targetPart, "./"), "\\", "/")
			if strings.Contains(cleanTarget, "/") {
				cleanNoExt := stripMarkdownExt(strings.TrimPrefix(cleanTarget, "/"))
				if hasPathSegmentSuffixFold(targetRel, strings.TrimPrefix(cleanTarget, "/")) ||
					hasPathSegmentSuffixFold(targetRelNoExt, cleanNoExt) {
					return "wikilink", truncateSnippet(line), true
				}
			} else {
				if strings.EqualFold(cleanTarget, targetStem) || strings.EqualFold(cleanTarget, targetName) {
					return "wikilink", truncateSnippet(line), true
				}
			}
		}

		// 2. Check relative Markdown links [text](href) on this line.
		for _, mm := range markdownLinkRE.FindAllStringSubmatch(line, -1) {
			// Skip images ![alt](...)
			if strings.HasPrefix(mm[0], "!") {
				continue
			}
			href := strings.TrimSpace(mm[2])
			// Strip optional link title `url "title"`.
			if idx := strings.IndexAny(href, " \t"); idx > 0 {
				href = strings.TrimSpace(href[:idx])
			}
			href = strings.Trim(href, "<>")
			if href == "" || strings.HasPrefix(href, "#") {
				continue
			}
			lowerHref := strings.ToLower(href)
			if strings.HasPrefix(lowerHref, "http://") ||
				strings.HasPrefix(lowerHref, "https://") ||
				strings.HasPrefix(lowerHref, "mailto:") ||
				strings.HasPrefix(lowerHref, "tel:") ||
				strings.HasPrefix(lowerHref, "data:") {
				continue
			}

			if idx := strings.IndexAny(href, "#?"); idx >= 0 {
				href = href[:idx]
			}
			if href == "" {
				continue
			}
			if decoded, err := url.PathUnescape(href); err == nil {
				href = decoded
			}
			href = strings.ReplaceAll(href, "\\", "/")
			var resolved string
			if strings.HasPrefix(href, "/") {
				resolved = path.Clean(href)
			} else {
				baseDir := sourceDir
				if baseDir == "" {
					baseDir = "/"
				}
				resolved = path.Clean(path.Join(baseDir, href))
			}
			if strings.EqualFold(resolved, targetVirtualPath) || strings.EqualFold(resolved, targetNoExtPath) {
				return "relative_link", truncateSnippet(line), true
			}
		}
	}
	return "", "", false
}

func parseWikiTarget(raw string) (target string, heading string) {
	s := strings.TrimSpace(raw)
	s = strings.TrimPrefix(s, "[[")
	s = strings.TrimSuffix(s, "]]")
	s = strings.TrimSpace(s)
	if pipe := strings.IndexByte(s, '|'); pipe >= 0 {
		s = strings.TrimSpace(s[:pipe])
	}
	if hash := strings.IndexByte(s, '#'); hash >= 0 {
		heading = strings.TrimSpace(s[hash+1:])
		s = strings.TrimSpace(s[:hash])
	}
	return s, heading
}

func hasPathSegmentSuffixFold(fullPath, suffix string) bool {
	if suffix == "" || fullPath == "" {
		return false
	}
	if strings.EqualFold(fullPath, suffix) {
		return true
	}
	return len(fullPath) > len(suffix) &&
		fullPath[len(fullPath)-len(suffix)-1] == '/' &&
		strings.EqualFold(fullPath[len(fullPath)-len(suffix):], suffix)
}

func isMarkdownFileName(name string) bool {
	ext := strings.ToLower(path.Ext(name))
	return ext == ".md" || ext == ".markdown" || ext == ".mdx"
}

func stripMarkdownExt(name string) string {
	ext := strings.ToLower(path.Ext(name))
	if ext == ".md" || ext == ".markdown" || ext == ".mdx" {
		return strings.TrimSuffix(name, path.Ext(name))
	}
	return name
}

func joinVirtualPath(dir, name string) string {
	cleaned := path.Clean(dir)
	if cleaned == "." || cleaned == "" {
		cleaned = "/"
	}
	if cleaned == "/" {
		return "/" + name
	}
	return cleaned + "/" + name
}

func truncateSnippet(line string) string {
	cleaned := strings.Join(strings.Fields(strings.TrimSpace(line)), " ")
	runes := []rune(cleaned)
	if len(runes) <= 180 {
		return cleaned
	}
	return string(runes[:177]) + "..."
}
