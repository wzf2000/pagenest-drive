package ext

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"github.com/wzf2000/pagenest-drive/pkg/pat"
	"github.com/wzf2000/pagenest-drive/pkg/search"
)

func TestM10FileStarsIsolationTrashFilteringAndPAT(t *testing.T) {
	dep, userA, userB := setupM6Fixture(t)
	ctxA := m6UserCtx(dep, userA)
	ctxB := m6UserCtx(dep, userB)

	_, err := CLIMkdir(ctxA, &CLIMkdirInput{Path: "/Research"})
	require.NoError(t, err)
	_, err = CLIMkdir(ctxA, &CLIMkdirInput{Path: "/Archive"})
	require.NoError(t, err)
	_, err = CLIMkdir(ctxB, &CLIMkdirInput{Path: "/Research"})
	require.NoError(t, err)

	docA1 := uploadTestMarkdown(t, ctxA, dep, "/Research/Paper1.md", "# Paper 1")
	docA2 := uploadTestMarkdown(t, ctxA, dep, "/Archive/Draft.md", "# Draft")
	uploadTestMarkdown(t, ctxA, dep, "/Archive/Old.md", "# Old")
	docB1 := uploadTestMarkdown(t, ctxB, dep, "/Research/PrivateB.md", "# Private B")

	// Star single & batch by file_id and uri.
	res1, err := StarFiles(ctxA, &StarFilesInput{FileID: docA1.File.ID})
	require.NoError(t, err)
	require.True(t, res1.Starred)
	require.Equal(t, 1, res1.Updated)

	// Idempotent re-star.
	resDup, err := StarFiles(ctxA, &StarFilesInput{FileID: docA1.File.ID})
	require.NoError(t, err)
	require.Equal(t, 1, resDup.Updated)

	resBatch, err := StarFiles(ctxA, &StarFilesInput{
		URIs: []string{"cloudreve://my/Archive/Draft.md", "cloudreve://my/Archive/Old.md"},
	})
	require.NoError(t, err)
	require.Equal(t, 2, resBatch.Updated)

	// User B cannot star User A's file, nor see User A's starred items.
	_, err = StarFiles(ctxB, &StarFilesInput{FileID: docA1.File.ID})
	require.Error(t, err)
	_, err = UnstarFiles(ctxB, &StarFilesInput{FileID: docA1.File.ID})
	require.Error(t, err)

	listB, err := ListStarredFiles(ctxB, 1, 20, "updated_at", "desc")
	require.NoError(t, err)
	require.Equal(t, 0, listB.Total)

	// Starred file moved to trash must disappear from /files/starred.
	_, err = CLIRm(ctxA, "/Archive/Old.md", false)
	require.NoError(t, err)

	listA, err := ListStarredFiles(ctxA, 1, 20, "name", "asc")
	require.NoError(t, err)
	require.Equal(t, 2, listA.Total)
	require.Equal(t, "Draft.md", listA.Items[0].Name)
	require.Equal(t, "/Archive", listA.Items[0].ParentPath)
	require.Equal(t, "cloudreve://my/Archive", listA.Items[0].ParentURI)
	require.Equal(t, "1", listA.Items[0].Metadata[StarredMetadataKey])
	require.Equal(t, "Paper1.md", listA.Items[1].Name)

	// Pagination check.
	page1, err := ListStarredFiles(ctxA, 1, 1, "name", "asc")
	require.NoError(t, err)
	require.Equal(t, 2, page1.Total)
	require.Len(t, page1.Items, 1)
	require.Equal(t, "Draft.md", page1.Items[0].Name)

	page2, err := ListStarredFiles(ctxA, 2, 1, "name", "asc")
	require.NoError(t, err)
	require.Len(t, page2.Items, 1)
	require.Equal(t, "Paper1.md", page2.Items[0].Name)

	// PAT scoping: read-only PAT limited to /Research sees only Paper1.md and cannot star/unstar.
	patReadResearch := pat.WithContext(ctxA, &pat.AuthContext{
		TokenID:    1,
		Scopes:     map[string]struct{}{pat.ScopeFilesRead: {}},
		PathPrefix: "/Research",
	})
	patList, err := ListStarredFiles(patReadResearch, 1, 20, "name", "asc")
	require.NoError(t, err)
	require.Equal(t, 1, patList.Total)
	require.Equal(t, "Paper1.md", patList.Items[0].Name)

	_, err = StarFiles(patReadResearch, &StarFilesInput{FileID: docA2.File.ID})
	require.Error(t, err)

	patWriteResearch := pat.WithContext(ctxA, &pat.AuthContext{
		TokenID:    2,
		Scopes:     map[string]struct{}{pat.ScopeFilesWrite: {}},
		PathPrefix: "/Research",
	})
	_, err = UnstarFiles(patWriteResearch, &StarFilesInput{FileID: docA2.File.ID})
	require.Error(t, err) // Outside /Research boundary.
	_, err = UnstarFiles(patWriteResearch, &StarFilesInput{FileID: docA1.File.ID})
	require.NoError(t, err)

	// Unstarred file leaves list; User B's file unaffected.
	_, err = StarFiles(ctxB, &StarFilesInput{FileID: docB1.File.ID})
	require.NoError(t, err)
	afterA, err := ListStarredFiles(ctxA, 1, 20, "", "")
	require.NoError(t, err)
	require.Equal(t, 1, afterA.Total)
	require.Equal(t, docA2.File.ID, afterA.Items[0].ID)

	afterB, err := ListStarredFiles(ctxB, 1, 20, "", "")
	require.NoError(t, err)
	require.Equal(t, 1, afterB.Total)
	require.Equal(t, docB1.File.ID, afterB.Items[0].ID)
}

func TestM10ReadingHubAllAnnotationsAndExport(t *testing.T) {
	dep, userA, userB := setupM6Fixture(t)
	ctxA := m6UserCtx(dep, userA)
	ctxB := m6UserCtx(dep, userB)

	_, err := CLIMkdir(ctxA, &CLIMkdirInput{Path: "/Library"})
	require.NoError(t, err)
	mdDoc := uploadTestMarkdown(t, ctxA, dep, "/Library/Notes.md", "# Notes\nHello")
	trashedDoc := uploadTestMarkdown(t, ctxA, dep, "/Library/Gone.md", "# Gone")

	// Seed reading progress (in-progress + completed + video + trashed).
	p10, p40 := 10, 40
	_, err = UpsertReadingProgress(ctxA, &UpsertReadingProgressInput{
		FileID:     "pdf-book-1",
		FileName:   "Designing Data Systems.pdf",
		FileURI:    "cloudreve://my/Library/Designing Data Systems.pdf",
		Kind:       "pdf",
		Page:       &p10,
		TotalPages: &p40,
		UpdatedAt:  3000,
	})
	require.NoError(t, err)

	pos, dur := 125.0, 600.0
	_, err = UpsertReadingProgress(ctxA, &UpsertReadingProgressInput{
		FileID:      "video-lecture-1",
		FileName:    "Consensus Talk.mp4",
		FileURI:     "cloudreve://my/Videos/Consensus Talk.mp4",
		Kind:        "video",
		Percent:     21,
		PositionSec: &pos,
		DurationSec: &dur,
		UpdatedAt:   5000,
	})
	require.NoError(t, err)

	_, err = UpsertReadingProgress(ctxA, &UpsertReadingProgressInput{
		FileID:      mdDoc.File.ID,
		FileName:    "Notes.md",
		FileURI:     "cloudreve://my/Library/Notes.md",
		Kind:        "markdown",
		Percent:     100,
		HeadingText: "Summary",
		UpdatedAt:   4000,
	})
	require.NoError(t, err)

	_, err = UpsertReadingProgress(ctxA, &UpsertReadingProgressInput{
		FileID:    trashedDoc.File.ID,
		FileName:  "Gone.md",
		FileURI:   "cloudreve://my/Library/Gone.md",
		Kind:      "markdown",
		Percent:   50,
		UpdatedAt: 6000,
	})
	require.NoError(t, err)
	_, err = CLIRm(ctxA, "/Library/Gone.md", false)
	require.NoError(t, err)

	// Star one file so Hub stats include starred_count.
	_, err = StarFiles(ctxA, &StarFilesInput{FileID: mdDoc.File.ID})
	require.NoError(t, err)

	// Seed annotations across formats, types, and colors.
	page7 := 7
	_, err = CreateReadingAnnotation(ctxA, &CreateReadingAnnotationInput{
		FileID:   "pdf-book-1",
		FileName: "Designing Data Systems.pdf",
		FileURI:  "cloudreve://my/Library/Designing Data Systems.pdf",
		Kind:     "pdf",
		Type:     "highlight",
		Anchor:   ReadingAnnotationAnchor{Page: &page7, HeadingText: "Replication"},
		Quote:    "Single-leader replication simplifies conflict resolution.",
		Note:     "Check failover split-brain risks.",
		Color:    "amber",
	})
	require.NoError(t, err)

	_, err = CreateReadingAnnotation(ctxA, &CreateReadingAnnotationInput{
		FileID:   mdDoc.File.ID,
		FileName: "Notes.md",
		FileURI:  "cloudreve://my/Library/Notes.md",
		Kind:     "markdown",
		Type:     "note",
		Anchor:   ReadingAnnotationAnchor{HeadingText: "Architecture"},
		Note:     "Keep zero schema changes in Milestone 10.",
		Color:    "sage",
	})
	require.NoError(t, err)

	_, err = CreateReadingAnnotation(ctxA, &CreateReadingAnnotationInput{
		FileID:   "epub-book-1",
		FileName: "Design Patterns.epub",
		FileURI:  "cloudreve://my/Books/Design Patterns.epub",
		Kind:     "epub",
		Type:     "bookmark",
		Anchor:   ReadingAnnotationAnchor{ChapterTitle: "Chapter 3"},
		Quote:    "Favor object composition over class inheritance.",
		Color:    "sky",
	})
	require.NoError(t, err)

	// User B annotation must not leak into User A's hub or queries.
	_, err = CreateReadingAnnotation(ctxB, &CreateReadingAnnotationInput{
		FileID:   "epub-b",
		FileName: "SecretB.epub",
		Kind:     "epub",
		Type:     "highlight",
		Quote:    "User B replication secret.",
		Color:    "amber",
	})
	require.NoError(t, err)

	// Hub verification.
	hub, err := GetReadingHub(ctxA, 20)
	require.NoError(t, err)
	require.Equal(t, 3, len(hub.ContinueReading), "trashed Gone.md should be filtered from continue_reading")
	require.Equal(t, "video-lecture-1", hub.ContinueReading[0].FileID)
	require.Equal(t, "02:05 / 10:00", hub.ContinueReading[0].LocationSummary)
	require.Equal(t, "Summary", hub.ContinueReading[1].LocationSummary)
	require.Equal(t, "Page 10 / 40", hub.ContinueReading[2].LocationSummary)
	require.Equal(t, 3, hub.Stats.TotalAnnotations)
	require.Equal(t, 1, hub.Stats.HighlightCount)
	require.Equal(t, 1, hub.Stats.BookmarkCount)
	require.Equal(t, 1, hub.Stats.NoteCount)
	require.Equal(t, 3, hub.Stats.AnnotatedDocCount)
	require.Equal(t, 1, hub.Stats.StarredCount)
	require.Equal(t, 3, hub.Stats.InProgressCount)

	// Multi-dimensional filtering.
	filteredColor, err := ListAllReadingAnnotations(ctxA, &AllAnnotationsFilter{
		Query: "replication",
		Type:  "highlight",
		Color: "amber",
		Kind:  "pdf",
	})
	require.NoError(t, err)
	require.Equal(t, 1, filteredColor.Total)
	require.Equal(t, "Page 7 · Replication", filteredColor.Items[0].LocationLabel)
	require.Equal(t, "/Library/Designing Data Systems.pdf", filteredColor.Items[0].VirtualPath)

	// Invalid filter value fails cleanly.
	_, err = ListAllReadingAnnotations(ctxA, &AllAnnotationsFilter{Color: "neon"})
	require.Error(t, err)

	// Export-all honors filter and emits Frontmatter grouped by document.
	expAll, err := ExportAllReadingAnnotations(ctxA, &ExportAllAnnotationsInput{})
	require.NoError(t, err)
	require.Equal(t, 3, expAll.Count)
	require.Equal(t, 3, expAll.DocCount)
	require.Contains(t, expAll.Markdown, "count: 3")
	require.Contains(t, expAll.Markdown, "doc_count: 3")
	require.Contains(t, expAll.Markdown, "## Designing Data Systems.pdf")
	require.Contains(t, expAll.Markdown, "## Notes.md")
	require.Contains(t, expAll.Markdown, "## Design Patterns.epub")
	require.NotContains(t, expAll.Markdown, "SecretB.epub")

	expFiltered, err := ExportAllReadingAnnotations(ctxA, &ExportAllAnnotationsInput{Color: "sage"})
	require.NoError(t, err)
	require.Equal(t, 1, expFiltered.Count)
	require.Equal(t, 1, expFiltered.DocCount)
	require.Contains(t, expFiltered.Markdown, "Keep zero schema changes")
}

func TestM10DocsGraphOrphansBacklinksIsolationAndPAT(t *testing.T) {
	dep, userA, userB := setupM6Fixture(t)
	ctxA := m6UserCtx(dep, userA)
	ctxB := m6UserCtx(dep, userB)

	_, err := CLIMkdir(ctxA, &CLIMkdirInput{Path: "/Projects"})
	require.NoError(t, err)
	_, err = CLIMkdir(ctxA, &CLIMkdirInput{Path: "/Daily"})
	require.NoError(t, err)
	_, err = CLIMkdir(ctxB, &CLIMkdirInput{Path: "/Projects"})
	require.NoError(t, err)

	hubDoc := uploadTestMarkdown(t, ctxA, dep, "/Projects/Hub.md", "# Hub\nLinks to [[Design|Arch Doc]] and [Log](../Daily/Log.md).\n```\n[[Orphan]]\n```\n![img](./pic.png)")
	designDoc := uploadTestMarkdown(t, ctxA, dep, "/Projects/Design.md", "# Design\nReferences [[Hub]].")
	logDoc := uploadTestMarkdown(t, ctxA, dep, "/Daily/Log.md", "# Log\nRead [Hub](../Projects/Hub.md) and [[Hub]] twice.")
	orphanDoc := uploadTestMarkdown(t, ctxA, dep, "/Orphan.md", "# Orphan\nNo links here.")
	userBDoc := uploadTestMarkdown(t, ctxB, dep, "/Projects/Other.md", "Links to [[Hub]].")

	prov := dep.SearchProvider()
	for _, item := range []struct {
		fileID  int
		ownerID int
		name    string
		text    string
	}{
		{decodeTestFileID(t, dep, hubDoc.File.ID), userA.ID, "Hub.md", "# Hub\nLinks to [[Design|Arch Doc]] and [Log](../Daily/Log.md).\n```\n[[Orphan]]\n```\n![img](./pic.png)"},
		{decodeTestFileID(t, dep, designDoc.File.ID), userA.ID, "Design.md", "# Design\nReferences [[Hub]]."},
		{decodeTestFileID(t, dep, logDoc.File.ID), userA.ID, "Log.md", "# Log\nRead [Hub](../Projects/Hub.md) and [[Hub]] twice."},
		{decodeTestFileID(t, dep, orphanDoc.File.ID), userA.ID, "Orphan.md", "# Orphan\nNo links here."},
		{decodeTestFileID(t, dep, userBDoc.File.ID), userB.ID, "Other.md", "Links to [[Hub]]."},
	} {
		require.NoError(t, prov.Index(context.Background(), &search.Document{
			FileID:      item.fileID,
			OwnerID:     item.ownerID,
			FileName:    item.name,
			ContentText: item.text,
			Extractor:   "markdown",
			IndexedAt:   time.Now().UTC(),
		}))
	}

	graphA, err := GetDocumentGraph(ctxA)
	require.NoError(t, err)
	require.Equal(t, 4, graphA.Stats.TotalNotes)
	require.Equal(t, 4, graphA.Stats.TotalLinks) // Hub->Design, Hub->Log, Design->Hub, Log->Hub (deduped)
	require.Equal(t, 1, graphA.Stats.OrphanCount)
	require.False(t, graphA.Stats.Truncated)

	nodeByPath := map[string]DocGraphNodeDTO{}
	for _, n := range graphA.Nodes {
		nodeByPath[n.VirtualPath] = n
	}
	require.Equal(t, "Projects", nodeByPath["/Projects/Hub.md"].FolderGroup)
	require.Equal(t, 2, nodeByPath["/Projects/Hub.md"].InboundCount)
	require.Equal(t, 2, nodeByPath["/Projects/Hub.md"].OutboundCount)
	require.False(t, nodeByPath["/Projects/Hub.md"].Orphan)

	require.Equal(t, "Daily", nodeByPath["/Daily/Log.md"].FolderGroup)
	require.Equal(t, 1, nodeByPath["/Daily/Log.md"].InboundCount)
	require.Equal(t, 1, nodeByPath["/Daily/Log.md"].OutboundCount)

	require.Equal(t, "Root", nodeByPath["/Orphan.md"].FolderGroup)
	require.True(t, nodeByPath["/Orphan.md"].Orphan)
	require.Equal(t, 0, nodeByPath["/Orphan.md"].InboundCount)
	require.Equal(t, 0, nodeByPath["/Orphan.md"].OutboundCount)

	// PAT scoped to /Projects excludes /Daily/Log.md and /Orphan.md.
	patCtx := pat.WithContext(ctxA, &pat.AuthContext{
		TokenID:    3,
		Scopes:     map[string]struct{}{pat.ScopeFilesRead: {}},
		PathPrefix: "/Projects",
	})
	graphScoped, err := GetDocumentGraph(patCtx)
	require.NoError(t, err)
	require.Equal(t, 2, graphScoped.Stats.TotalNotes)
	require.Equal(t, 2, graphScoped.Stats.TotalLinks)
	require.Equal(t, 0, graphScoped.Stats.OrphanCount)

	// PAT missing files:read is denied.
	patNoScope := pat.WithContext(ctxA, &pat.AuthContext{
		TokenID: 4,
		Scopes:  map[string]struct{}{pat.ScopeSearchRead: {}},
	})
	_, err = GetDocumentGraph(patNoScope)
	require.Error(t, err)

	// User B graph only contains User B's document.
	graphB, err := GetDocumentGraph(ctxB)
	require.NoError(t, err)
	require.Equal(t, 1, graphB.Stats.TotalNotes)
	require.Equal(t, 0, graphB.Stats.TotalLinks)
	require.Equal(t, 1, graphB.Stats.OrphanCount)
}
