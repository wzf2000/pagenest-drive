package ext

import (
	"math"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
	"github.com/wzf2000/pagenest-drive/ent/metadata"
	"github.com/wzf2000/pagenest-drive/inventory/types"
	"github.com/wzf2000/pagenest-drive/pkg/hashid"
	"github.com/wzf2000/pagenest-drive/pkg/pat"
	"github.com/wzf2000/pagenest-drive/pkg/serializer"
)

func TestM13ReadingAnnotationRectsValidationAndLegacyCompat(t *testing.T) {
	client := newM5AReadingTestClient(t)
	ctx := m5aCtx(client, 101)
	page := 3

	// 1. Valid highlight with normalized rects and CJK prefix/suffix truncated to 120 runes.
	longCtx := strings.Repeat("中文", 80) // 160 runes
	created, err := CreateReadingAnnotation(ctx, &CreateReadingAnnotationInput{
		FileID:   "doc-m13-pdf",
		FileName: "Paper.pdf",
		Kind:     "pdf",
		Type:     "highlight",
		Anchor: ReadingAnnotationAnchor{
			Page: &page,
			Rects: []AnnotationRect{
				{X: 0.1, Y: 0.2, W: 0.5, H: 0.04},
				{X: 0.1, Y: 0.25, W: 0.3, H: 0.04},
			},
			Prefix: longCtx,
			Suffix: longCtx,
		},
		Quote: "Normalized highlighter rectangles stay aligned across zoom.",
		Color: "sage",
	})
	require.NoError(t, err)
	require.Len(t, created.Anchor.Rects, 2)
	require.InDelta(t, 0.1, created.Anchor.Rects[0].X, 1e-6)
	require.Len(t, []rune(created.Anchor.Prefix), 120)
	require.Len(t, []rune(created.Anchor.Suffix), 120)

	// 2. Reject invalid rects: > 40, out-of-range, zero size, NaN, overflow beyond 1.
	tooMany := make([]AnnotationRect, 41)
	for i := range tooMany {
		tooMany[i] = AnnotationRect{X: 0.1, Y: 0.1, W: 0.1, H: 0.02}
	}
	_, err = CreateReadingAnnotation(ctx, &CreateReadingAnnotationInput{
		FileID: "doc-m13-pdf",
		Kind:   "pdf",
		Type:   "highlight",
		Anchor: ReadingAnnotationAnchor{Page: &page, Rects: tooMany},
		Quote:  "too many",
		Color:  "amber",
	})
	require.Error(t, err)
	var appErr serializer.AppError
	require.ErrorAs(t, err, &appErr)
	require.Equal(t, serializer.CodeParamErr, appErr.Code)

	invalidCases := []AnnotationRect{
		{X: -0.1, Y: 0.2, W: 0.3, H: 0.1},
		{X: 0.2, Y: 1.2, W: 0.3, H: 0.1},
		{X: 0.2, Y: 0.2, W: 0, H: 0.1},
		{X: 0.2, Y: 0.2, W: 0.3, H: -0.05},
		{X: 0.8, Y: 0.2, W: 0.4, H: 0.1},
		{X: math.NaN(), Y: 0.2, W: 0.3, H: 0.1},
		{X: 0.1, Y: math.Inf(1), W: 0.3, H: 0.1},
	}
	for _, bad := range invalidCases {
		_, err = CreateReadingAnnotation(ctx, &CreateReadingAnnotationInput{
			FileID: "doc-m13-pdf",
			Kind:   "pdf",
			Type:   "highlight",
			Anchor: ReadingAnnotationAnchor{Page: &page, Rects: []AnnotationRect{bad}},
			Quote:  "bad rect",
			Color:  "rose",
		})
		require.Error(t, err, "expected invalid rect %+v to fail", bad)
	}

	// 3. Update annotation anchor rects validates cleanly.
	updatedAnchor := ReadingAnnotationAnchor{
		Page: &page,
		Rects: []AnnotationRect{
			{X: 0.15, Y: 0.3, W: 0.4, H: 0.05},
		},
		Prefix: "before ",
		Suffix: " after",
	}
	updated, err := UpdateReadingAnnotation(ctx, created.ID, &UpdateReadingAnnotationInput{Anchor: &updatedAnchor})
	require.NoError(t, err)
	require.Len(t, updated.Anchor.Rects, 1)
	require.Equal(t, "before", updated.Anchor.Prefix)
	require.Equal(t, "after", updated.Anchor.Suffix)

	// 4. Legacy annotation without rects continues to work seamlessly.
	legacy, err := CreateReadingAnnotation(ctx, &CreateReadingAnnotationInput{
		FileID: "doc-m13-legacy",
		Kind:   "markdown",
		Type:   "highlight",
		Anchor: ReadingAnnotationAnchor{HeadingText: "Overview"},
		Quote:  "Legacy highlight without rects.",
		Color:  "sky",
	})
	require.NoError(t, err)
	require.Empty(t, legacy.Anchor.Rects)
	require.Empty(t, legacy.Anchor.Prefix)
	require.Empty(t, legacy.Anchor.Suffix)

	listed, err := ListReadingAnnotations(ctx, "doc-m13-pdf", "", 20)
	require.NoError(t, err)
	require.Len(t, listed.Items, 1)
	require.Len(t, listed.Items[0].Anchor.Rects, 1)
}

func TestM13FolderPreferencesMetadataTemplatesAndSmartViews(t *testing.T) {
	dep, userA, userB := setupM6Fixture(t)
	ctxA := m6UserCtx(dep, userA)
	ctxB := m6UserCtx(dep, userB)

	_, err := CLIMkdir(ctxA, &CLIMkdirInput{Path: "/Library"})
	require.NoError(t, err)
	_, err = CLIMkdir(ctxA, &CLIMkdirInput{Path: "/Archive"})
	require.NoError(t, err)
	_, err = CLIMkdir(ctxA, &CLIMkdirInput{Path: "/vault"})
	require.NoError(t, err)
	_, err = CLIMkdir(ctxA, &CLIMkdirInput{Path: "/vault/nested"})
	require.NoError(t, err)

	book1 := uploadTestMarkdown(t, ctxA, dep, "/Library/DDIA.md", "# Designing Data-Intensive Applications")
	book2 := uploadTestMarkdown(t, ctxA, dep, "/Library/Crafting.md", "# Crafting Interpreters")
	trashDoc := uploadTestMarkdown(t, ctxA, dep, "/Archive/Trashed.md", "# Trashed")

	// Mark trashDoc as trashed via sys:restore_uri to verify rejection even before move.
	trashFID, err := dep.HashIDEncoder().Decode(trashDoc.File.ID, hashid.FileID)
	require.NoError(t, err)
	_, err = dep.DBClient().Metadata.Create().
		SetFileID(trashFID).
		SetName("sys:restore_uri").
		SetValue("cloudreve://my/Archive/Trashed.md").
		SetIsPublic(false).
		Save(ctxA)
	require.NoError(t, err)

	strPtr := func(s string) *string { return &s }

	// 1. Set folder preferences for /Library.
	prefsRes, err := UpdateFolderPreferences(ctxA, &UpdateFolderPreferencesInput{
		URI:         "cloudreve://my/Library",
		View:        strPtr("bookshelf"),
		Sort:        strPtr("name"),
		SortDir:     strPtr("asc"),
		BannerColor: strPtr("sage"),
		BannerDesc:  strPtr("Systems architecture & programming language classics."),
		Template:    strPtr("books"),
	})
	require.NoError(t, err)
	require.Equal(t, "bookshelf", prefsRes.Preferences.View)
	require.Equal(t, "name", prefsRes.Preferences.Sort)
	require.Equal(t, "asc", prefsRes.Preferences.SortDir)
	require.Equal(t, "sage", prefsRes.Preferences.BannerColor)
	require.Equal(t, "books", prefsRes.Preferences.Template)
	require.Equal(t, "bookshelf", prefsRes.Metadata[FolderViewMetadataKey])

	// Verify metadata rows are marked is_public = true for zero-round-trip ListDirectory/FileInfo.
	libFID, err := dep.HashIDEncoder().Decode(prefsRes.FileID, hashid.FileID)
	require.NoError(t, err)
	rows, err := dep.DBClient().Metadata.Query().Where(metadata.FileID(libFID)).All(ctxA)
	require.NoError(t, err)
	require.NotEmpty(t, rows)
	for _, r := range rows {
		require.True(t, r.IsPublic, "folder pref key %s must be public", r.Name)
	}

	// Simulate soft-deleted row then update again (must not fail unique constraint).
	_, err = dep.DBClient().Metadata.Delete().Where(metadata.FileID(libFID), metadata.NameEQ(FolderViewMetadataKey)).Exec(ctxA)
	require.NoError(t, err)
	prefsRes2, err := UpdateFolderPreferences(ctxA, &UpdateFolderPreferencesInput{
		URI:  "cloudreve://my/Library",
		View: strPtr("list"),
	})
	require.NoError(t, err)
	require.Equal(t, "list", prefsRes2.Preferences.View)
	require.Equal(t, "books", prefsRes2.Preferences.Template)

	// 2. Reject invalid enums, overlong desc, wrong target type, user isolation, /vault, trash, and PAT scope/prefix.
	_, err = UpdateFolderPreferences(ctxA, &UpdateFolderPreferencesInput{
		URI:  "cloudreve://my/Library",
		View: strPtr("kanban"),
	})
	require.Error(t, err)

	_, err = UpdateFolderPreferences(ctxA, &UpdateFolderPreferencesInput{
		URI:        "cloudreve://my/Library",
		BannerDesc: strPtr(strings.Repeat("字", 241)),
	})
	require.Error(t, err)

	_, err = UpdateFolderPreferences(ctxA, &UpdateFolderPreferencesInput{
		FileID: book1.File.ID, // file, not folder
		View:   strPtr("grid"),
	})
	require.Error(t, err)

	_, err = UpdateFolderPreferences(ctxB, &UpdateFolderPreferencesInput{
		FileID: prefsRes.FileID,
		View:   strPtr("grid"),
	})
	require.Error(t, err)

	_, err = UpdateFolderPreferences(ctxA, &UpdateFolderPreferencesInput{
		URI:  "cloudreve://my/vault",
		View: strPtr("grid"),
	})
	require.Error(t, err)

	_, err = UpdateFolderPreferences(ctxA, &UpdateFolderPreferencesInput{
		URI:  "cloudreve://my/vault/nested",
		View: strPtr("grid"),
	})
	require.Error(t, err)

	patReadOnly := pat.WithContext(ctxA, &pat.AuthContext{
		TokenID: 1,
		Scopes:  map[string]struct{}{pat.ScopeFilesRead: {}},
	})
	_, err = UpdateFolderPreferences(patReadOnly, &UpdateFolderPreferencesInput{
		URI:  "cloudreve://my/Library",
		View: strPtr("grid"),
	})
	require.Error(t, err)

	patArchiveOnly := pat.WithContext(ctxA, &pat.AuthContext{
		TokenID:    2,
		Scopes:     map[string]struct{}{pat.ScopeFilesWrite: {}},
		PathPrefix: "/Archive",
	})
	_, err = UpdateFolderPreferences(patArchiveOnly, &UpdateFolderPreferencesInput{
		URI:  "cloudreve://my/Library",
		View: strPtr("grid"),
	})
	require.Error(t, err)

	patLibraryWrite := pat.WithContext(ctxA, &pat.AuthContext{
		TokenID:    3,
		Scopes:     map[string]struct{}{pat.ScopeFilesWrite: {}},
		PathPrefix: "/Library",
	})
	_, err = UpdateFolderPreferences(patLibraryWrite, &UpdateFolderPreferencesInput{
		URI:  "cloudreve://my/Library",
		View: strPtr("bookshelf"),
	})
	require.NoError(t, err)

	// 3. Reset clears all ext:folder_* keys cleanly.
	resetRes, err := UpdateFolderPreferences(ctxA, &UpdateFolderPreferencesInput{
		URI:   "cloudreve://my/Library",
		Reset: true,
	})
	require.NoError(t, err)
	require.Empty(t, resetRes.Preferences.View)
	require.Empty(t, resetRes.Preferences.BannerColor)
	require.Empty(t, resetRes.Preferences.Template)

	// 4. Structured file metadata templates (ext:meta:*).
	meta1, err := UpdateFileMetadataTemplate(ctxA, &UpdateFileMetadataTemplateInput{
		FileID: book1.File.ID,
		Fields: map[string]string{
			"author":                  "Martin Kleppmann",
			"year":                    "2017",
			"ext:meta:reading_status": "reading",
			"rating":                  "5",
		},
	})
	require.NoError(t, err)
	require.Equal(t, "Martin Kleppmann", meta1.Fields["author"])
	require.Equal(t, "reading", meta1.Fields["reading_status"])
	require.Equal(t, "reading", meta1.Metadata["ext:meta:reading_status"])

	meta2, err := UpdateFileMetadataTemplate(ctxA, &UpdateFileMetadataTemplateInput{
		FileID: book2.File.ID,
		Fields: map[string]string{
			"author":         "Robert Nystrom",
			"reading_status": "finished",
		},
	})
	require.NoError(t, err)
	require.Equal(t, "finished", meta2.Fields["reading_status"])

	// Reject invalid field names, overlong values, trash target, and unauthorized actor.
	for _, badKey := range []string{"UPPER", "../bad", "a-b", "space key", strings.Repeat("a", 33)} {
		_, err = UpdateFileMetadataTemplate(ctxA, &UpdateFileMetadataTemplateInput{
			FileID: book1.File.ID,
			Fields: map[string]string{badKey: "val"},
		})
		require.Error(t, err, "expected invalid key %q to fail", badKey)
	}
	_, err = UpdateFileMetadataTemplate(ctxA, &UpdateFileMetadataTemplateInput{
		FileID: book1.File.ID,
		Fields: map[string]string{"author": strings.Repeat("x", 257)},
	})
	require.Error(t, err)

	_, err = UpdateFileMetadataTemplate(ctxA, &UpdateFileMetadataTemplateInput{
		FileID: trashDoc.File.ID,
		Fields: map[string]string{"author": "nope"},
	})
	require.Error(t, err)

	_, err = UpdateFileMetadataTemplate(ctxB, &UpdateFileMetadataTemplateInput{
		FileID: book1.File.ID,
		Fields: map[string]string{"author": "hijack"},
	})
	require.Error(t, err)

	// 5. Smart View filtering via metadata_key + metadata_value AND metadata map.
	svRes, err := PreviewSmartViewFiles(ctxA, &types.SmartViewQuery{
		MetadataKey:   "ext:meta:reading_status",
		MetadataValue: "read",
	}, 1, 20)
	require.NoError(t, err)
	require.Equal(t, 1, svRes.Total)
	require.Equal(t, "DDIA.md", svRes.Items[0].Name)

	svMapRes, err := PreviewSmartViewFiles(ctxA, &types.SmartViewQuery{
		Metadata: map[string]string{"ext:meta:author": "nystrom"},
	}, 1, 20)
	require.NoError(t, err)
	require.Equal(t, 1, svMapRes.Total)
	require.Equal(t, "Crafting.md", svMapRes.Items[0].Name)

	// Clear field & confirm it disappears from metadata and smart view.
	cleared, err := UpdateFileMetadataTemplate(ctxA, &UpdateFileMetadataTemplateInput{
		FileID: book1.File.ID,
		Clear:  []string{"reading_status"},
	})
	require.NoError(t, err)
	_, exists := cleared.Fields["reading_status"]
	require.False(t, exists)

	svAfterClear, err := PreviewSmartViewFiles(ctxA, &types.SmartViewQuery{
		MetadataKey:   "ext:meta:reading_status",
		MetadataValue: "reading",
	}, 1, 20)
	require.NoError(t, err)
	require.Equal(t, 0, svAfterClear.Total)
}
