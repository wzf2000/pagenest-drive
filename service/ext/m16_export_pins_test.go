package ext

import (
	"archive/zip"
	"bytes"
	"encoding/json"
	"io"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
	"github.com/wzf2000/pagenest-drive/ent/metadata"
	"github.com/wzf2000/pagenest-drive/inventory"
	"github.com/wzf2000/pagenest-drive/pkg/hashid"
	"github.com/wzf2000/pagenest-drive/pkg/pat"
	"github.com/wzf2000/pagenest-drive/pkg/serializer"
)

func TestM16SanitizeZipEntryPath(t *testing.T) {
	valid := map[string]string{
		"Notes/Hello.md":           "Notes/Hello.md",
		"中文目录/笔记 1.md":            "中文目录/笔记 1.md",
		"a\\b\\c.md":               "a/b/c.md",
		"Reading-Highlights/p1.md": "Reading-Highlights/p1.md",
		"foo..bar.md":              "foo..bar.md",
	}
	for in, want := range valid {
		got, ok := SanitizeZipEntryPath(in)
		require.True(t, ok, "expected valid path %q", in)
		require.Equal(t, want, got)
	}

	invalid := []string{
		"",
		"/etc/passwd",
		"../secret.md",
		"notes/../../secret.md",
		"notes/./a.md",
		"notes//a.md",
		"C:/Windows/win.ini",
		"notes/bad\x00.md",
		"notes/bad\n.md",
		"..",
		".",
		"\\",
	}
	for _, in := range invalid {
		_, ok := SanitizeZipEntryPath(in)
		require.False(t, ok, "expected invalid path %q to be rejected", in)
	}
}

func TestM16FolderPinsIsolationVaultTrashAndPAT(t *testing.T) {
	dep, userA, userB := setupM6Fixture(t)
	ctxA := m6UserCtx(dep, userA)
	ctxB := m6UserCtx(dep, userB)

	_, err := CLIMkdir(ctxA, &CLIMkdirInput{Path: "/Research"})
	require.NoError(t, err)
	_, err = CLIMkdir(ctxA, &CLIMkdirInput{Path: "/Books"})
	require.NoError(t, err)
	_, err = CLIMkdir(ctxA, &CLIMkdirInput{Path: "/vault"})
	require.NoError(t, err)
	_, err = CLIMkdir(ctxA, &CLIMkdirInput{Path: "/vault/private"})
	require.NoError(t, err)
	_, err = CLIMkdir(ctxA, &CLIMkdirInput{Path: "/TempTrash"})
	require.NoError(t, err)
	doc := uploadTestMarkdown(t, ctxA, dep, "/Research/Paper.md", "# Paper")

	// Set color & banner metadata on /Research to verify DTO surfacing.
	color := "sage"
	_, err = UpdateFolderPreferences(ctxA, &UpdateFolderPreferencesInput{
		URI:         "cloudreve://my/Research",
		BannerColor: &color,
	})
	require.NoError(t, err)

	// Pin /Research and /Books.
	pinRes, err := PinFolders(ctxA, &FolderPinInput{
		URIs: []string{"cloudreve://my/Research", "cloudreve://my/Books"},
	})
	require.NoError(t, err)
	require.True(t, pinRes.Pinned)
	require.Equal(t, 2, pinRes.Updated)

	// Pinning again with a soft-deleted row must stay clean across unique (file_id, name).
	resFID, err := dep.HashIDEncoder().Decode(pinRes.FileIDs[0], hashid.FileID)
	require.NoError(t, err)
	_, err = dep.DBClient().Metadata.Delete().
		Where(metadata.FileID(resFID), metadata.NameEQ(PinnedFolderMetadataKey)).
		Exec(ctxA)
	require.NoError(t, err)
	_, err = PinFolders(ctxA, &FolderPinInput{FileID: pinRes.FileIDs[0]})
	require.NoError(t, err)

	// Set customize:icon_color and customize:emoji on /Research.
	_, err = dep.DBClient().Metadata.Create().
		SetFileID(resFID).
		SetName("customize:icon_color").
		SetValue("#355848").
		SetIsPublic(true).
		Save(ctxA)
	require.NoError(t, err)
	_, err = dep.DBClient().Metadata.Create().
		SetFileID(resFID).
		SetName("customize:emoji").
		SetValue("📚").
		SetIsPublic(true).
		Save(ctxA)
	require.NoError(t, err)

	listA, err := ListPinnedFolders(ctxA)
	require.NoError(t, err)
	require.Equal(t, 2, listA.Total)
	foundResearch := false
	for _, it := range listA.Items {
		if it.VirtualPath == "/Research" {
			foundResearch = true
			require.Equal(t, "cloudreve://my/Research", it.FileURI)
			require.Equal(t, "#355848", it.Color)
			require.Equal(t, "sage", it.BannerColor)
			require.Equal(t, "📚", it.Icon)
		}
	}
	require.True(t, foundResearch)

	// User B cannot see or unpin User A's folders.
	listB, err := ListPinnedFolders(ctxB)
	require.NoError(t, err)
	require.Equal(t, 0, listB.Total)
	_, err = UnpinFolders(ctxB, &FolderPinInput{FileID: pinRes.FileIDs[0]})
	require.Error(t, err)

	// Reject regular file, root /, /vault, /vault/private.
	_, err = PinFolders(ctxA, &FolderPinInput{FileID: doc.File.ID})
	require.Error(t, err)
	_, err = PinFolders(ctxA, &FolderPinInput{URI: "cloudreve://my"})
	require.Error(t, err)
	_, err = PinFolders(ctxA, &FolderPinInput{URI: "cloudreve://my/vault"})
	require.Error(t, err)
	_, err = PinFolders(ctxA, &FolderPinInput{URI: "cloudreve://my/vault/private"})
	require.Error(t, err)

	// Pinning then moving a folder to trash must exclude it from ListPinnedFolders.
	trashPin, err := PinFolders(ctxA, &FolderPinInput{URI: "cloudreve://my/TempTrash"})
	require.NoError(t, err)
	require.Equal(t, 1, trashPin.Updated)
	_, err = CLIRm(ctxA, "/TempTrash", false)
	require.NoError(t, err)
	listAfterTrash, err := ListPinnedFolders(ctxA)
	require.NoError(t, err)
	require.Equal(t, 2, listAfterTrash.Total)

	// PAT scope & path_prefix checks.
	patReadRes := pat.WithContext(ctxA, &pat.AuthContext{
		TokenID:    1,
		Scopes:     map[string]struct{}{pat.ScopeFilesRead: {}},
		PathPrefix: "/Research",
	})
	patList, err := ListPinnedFolders(patReadRes)
	require.NoError(t, err)
	require.Equal(t, 1, patList.Total)
	require.Equal(t, "/Research", patList.Items[0].VirtualPath)

	_, err = PinFolders(patReadRes, &FolderPinInput{URI: "cloudreve://my/Research"})
	require.Error(t, err)

	patWriteRes := pat.WithContext(ctxA, &pat.AuthContext{
		TokenID:    2,
		Scopes:     map[string]struct{}{pat.ScopeFilesWrite: {}},
		PathPrefix: "/Research",
	})
	_, err = UnpinFolders(patWriteRes, &FolderPinInput{URI: "cloudreve://my/Books"})
	require.Error(t, err)
	_, err = UnpinFolders(patWriteRes, &FolderPinInput{URI: "cloudreve://my/Research"})
	require.NoError(t, err)

	finalA, err := ListPinnedFolders(ctxA)
	require.NoError(t, err)
	require.Equal(t, 1, finalA.Total)
	require.Equal(t, "/Books", finalA.Items[0].VirtualPath)
}

func TestM16KnowledgeVaultExportScopesSecurityAndLimits(t *testing.T) {
	dep, userA, userB := setupM6Fixture(t)
	ctxA := m6UserCtx(dep, userA)
	ctxB := m6UserCtx(dep, userB)

	_, err := CLIMkdir(ctxA, &CLIMkdirInput{Path: "/Research"})
	require.NoError(t, err)
	_, err = CLIMkdir(ctxA, &CLIMkdirInput{Path: "/Journal"})
	require.NoError(t, err)
	_, err = CLIMkdir(ctxA, &CLIMkdirInput{Path: "/vault"})
	require.NoError(t, err)

	indexContent := "# Research Index\n\nSee [[Consensus]] for protocol notes.\n"
	consensusContent := "# Consensus\n\nRaft and Paxos comparison.\n"
	journalContent := "# Daily Log\n\nUnlinked orphan note.\n"
	vaultContent := "# Secret Vault Note\n\nMUST NEVER BE EXPORTED.\n"
	trashContent := "# Deleted Note\n\nMUST NEVER BE EXPORTED.\n"

	indexDoc := uploadTestMarkdown(t, ctxA, dep, "/Research/Index.md", indexContent)
	consensusDoc := uploadTestMarkdown(t, ctxA, dep, "/Research/Consensus.md", consensusContent)
	uploadTestMarkdown(t, ctxA, dep, "/Journal/Log.md", journalContent)
	vaultDoc := uploadTestMarkdown(t, ctxA, dep, "/vault/Secret.md", vaultContent)
	uploadTestMarkdown(t, ctxA, dep, "/Journal/Trashed.md", trashContent)
	_, err = CLIRm(ctxA, "/Journal/Trashed.md", false)
	require.NoError(t, err)

	// User B's note must never appear in User A's export.
	_, err = CLIMkdir(ctxB, &CLIMkdirInput{Path: "/Research"})
	require.NoError(t, err)
	uploadTestMarkdown(t, ctxB, dep, "/Research/UserB.md", "# User B Private")

	// Star Index.md.
	_, err = StarFiles(ctxA, &StarFilesInput{FileID: indexDoc.File.ID})
	require.NoError(t, err)

	// Seed reading highlight on Consensus.md, reading progress on Index.md, and one secret highlight in /vault.
	page := 2
	_, err = CreateReadingAnnotation(ctxA, &CreateReadingAnnotationInput{
		FileID:   consensusDoc.File.ID,
		FileName: "Consensus.md",
		FileURI:  "cloudreve://my/Research/Consensus.md",
		Kind:     "markdown",
		Type:     "highlight",
		Anchor:   ReadingAnnotationAnchor{Page: &page, HeadingText: "Safety"},
		Quote:    "Safety must never be violated.",
		Note:     "Core distributed invariant.",
		Color:    "sage",
	})
	require.NoError(t, err)
	_, err = CreateReadingAnnotation(ctxA, &CreateReadingAnnotationInput{
		FileID:   vaultDoc.File.ID,
		FileName: "Secret.md",
		FileURI:  "cloudreve://my/vault/Secret.md",
		Kind:     "markdown",
		Type:     "highlight",
		Quote:    "Vault secret highlight must not leak.",
		Color:    "rose",
	})
	require.NoError(t, err)

	ratio := 0.45
	_, err = UpsertReadingProgress(ctxA, &UpsertReadingProgressInput{
		FileID:      indexDoc.File.ID,
		FileName:    "Index.md",
		FileURI:     "cloudreve://my/Research/Index.md",
		Kind:        "markdown",
		Percent:     45,
		ScrollRatio: &ratio,
		HeadingText: "Research Index",
	})
	require.NoError(t, err)

	// 1. Export scope="all" with everything enabled.
	planAll, err := PrepareKnowledgeVaultExport(ctxA, &ExportKnowledgeVaultInput{Scope: "all"})
	require.NoError(t, err)
	var buf bytes.Buffer
	stats, err := StreamKnowledgeVaultZip(ctxA, &buf, planAll)
	require.NoError(t, err)
	require.Equal(t, 3, stats.NotesExported)
	require.Equal(t, 1, stats.HighlightsExported)
	require.Equal(t, 1, stats.LinksCount)
	require.Equal(t, 1, stats.OrphanCount)

	entries := readZipEntries(t, buf.Bytes())
	require.Contains(t, entries, "Research/Index.md")
	require.Contains(t, entries, "Research/Consensus.md")
	require.Contains(t, entries, "Journal/Log.md")
	require.Contains(t, entries, "README-MOC.md")
	require.Contains(t, entries, "knowledge-graph.json")
	require.Contains(t, entries, "Reading-Highlights/Consensus.md")
	require.NotContains(t, entries, "vault/Secret.md")
	require.NotContains(t, entries, "Journal/Trashed.md")
	require.NotContains(t, entries, "Research/UserB.md")
	require.NotContains(t, entries, "Reading-Highlights/Secret.md")
	for k := range entries {
		require.False(t, strings.HasPrefix(strings.ToLower(k), "vault/"))
		require.False(t, strings.Contains(k, ".."))
	}

	require.Equal(t, indexContent, entries["Research/Index.md"])
	require.Contains(t, entries["Reading-Highlights/Consensus.md"], "Safety must never be violated.")
	require.Contains(t, entries["Reading-Highlights/Consensus.md"], "tags:")
	require.Contains(t, entries["README-MOC.md"], "[[Research/Index]]")
	require.Contains(t, entries["README-MOC.md"], "Journal/Log.md")
	require.Contains(t, entries["README-MOC.md"], "Index.md")

	var graph KnowledgeVaultGraphJSON
	require.NoError(t, json.Unmarshal([]byte(entries["knowledge-graph.json"]), &graph))
	require.Equal(t, 3, graph.Stats.TotalNotes)
	require.Equal(t, 1, graph.Stats.TotalLinks)
	require.Equal(t, 1, graph.Stats.OrphanCount)

	// Flush audit log and confirm knowledge.export_vault recorded.
	require.NoError(t, dep.AuditRecorder().Flush(ctxA))
	logs, _, err := dep.AuditLogClient().List(ctxA, &inventory.ListAuditLogArgs{Page: 1, PageSize: 20})
	require.NoError(t, err)
	foundAudit := false
	for _, l := range logs {
		if l.Action == "knowledge.export_vault" {
			foundAudit = true
			break
		}
	}
	require.True(t, foundAudit, "expected knowledge.export_vault audit event")

	// 2. Scope="starred" with optional files toggled off.
	fFalse := false
	planStar, err := PrepareKnowledgeVaultExport(ctxA, &ExportKnowledgeVaultInput{
		Scope:             "starred",
		IncludeHighlights: &fFalse,
		IncludeMOC:        &fFalse,
		IncludeGraph:      &fFalse,
	})
	require.NoError(t, err)
	buf.Reset()
	starStats, err := StreamKnowledgeVaultZip(ctxA, &buf, planStar)
	require.NoError(t, err)
	require.Equal(t, 1, starStats.NotesExported)
	starEntries := readZipEntries(t, buf.Bytes())
	require.Len(t, starEntries, 1)
	require.Contains(t, starEntries, "Research/Index.md")

	// 3. Scope="folder" + PAT path_prefix enforcement.
	patResearch := pat.WithContext(ctxA, &pat.AuthContext{
		TokenID:    7,
		Scopes:     map[string]struct{}{pat.ScopeFilesRead: {}},
		PathPrefix: "/Research",
	})
	planFolder, err := PrepareKnowledgeVaultExport(patResearch, &ExportKnowledgeVaultInput{
		Scope:      "folder",
		PathPrefix: "/Research",
	})
	require.NoError(t, err)
	buf.Reset()
	_, err = StreamKnowledgeVaultZip(patResearch, &buf, planFolder)
	require.NoError(t, err)
	folderEntries := readZipEntries(t, buf.Bytes())
	require.Contains(t, folderEntries, "Research/Index.md")
	require.Contains(t, folderEntries, "Research/Consensus.md")
	require.NotContains(t, folderEntries, "Journal/Log.md")

	// Reject /vault, traversal, outside PAT prefix, and bad scope.
	_, err = PrepareKnowledgeVaultExport(patResearch, &ExportKnowledgeVaultInput{Scope: "folder", PathPrefix: "/Journal"})
	require.Error(t, err)
	_, err = PrepareKnowledgeVaultExport(ctxA, &ExportKnowledgeVaultInput{Scope: "folder", PathPrefix: "/vault"})
	require.Error(t, err)
	_, err = PrepareKnowledgeVaultExport(ctxA, &ExportKnowledgeVaultInput{Scope: "folder", PathPrefix: "/Research/../Journal"})
	require.Error(t, err)
	_, err = PrepareKnowledgeVaultExport(ctxA, &ExportKnowledgeVaultInput{Scope: "everything"})
	require.Error(t, err)
	patNoRead := pat.WithContext(ctxA, &pat.AuthContext{
		TokenID: 8,
		Scopes:  map[string]struct{}{pat.ScopeFilesWrite: {}},
	})
	_, err = PrepareKnowledgeVaultExport(patNoRead, &ExportKnowledgeVaultInput{Scope: "all"})
	require.Error(t, err)

	// 4. Reject declared raw size over 200 MiB before writing ZIP headers.
	idxFID, err := dep.HashIDEncoder().Decode(indexDoc.File.ID, hashid.FileID)
	require.NoError(t, err)
	_, err = dep.DBClient().File.UpdateOneID(idxFID).SetSize(MaxKnowledgeExportBytes + 1).Save(ctxA)
	require.NoError(t, err)
	_, err = PrepareKnowledgeVaultExport(ctxA, &ExportKnowledgeVaultInput{Scope: "starred"})
	require.Error(t, err)
	var appErr serializer.AppError
	require.ErrorAs(t, err, &appErr)
	require.Equal(t, serializer.CodeParamErr, appErr.Code)
}

func readZipEntries(t *testing.T, data []byte) map[string]string {
	t.Helper()
	zr, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	require.NoError(t, err)
	out := make(map[string]string, len(zr.File))
	for _, f := range zr.File {
		rc, err := f.Open()
		require.NoError(t, err)
		b, err := io.ReadAll(rc)
		_ = rc.Close()
		require.NoError(t, err)
		out[f.Name] = string(b)
	}
	return out
}
