package ext

import (
	"context"
	"path/filepath"
	"testing"

	"entgo.io/ent/dialect/sql"
	"github.com/stretchr/testify/require"
	"github.com/wzf2000/pagenest-drive/application/dependency"
	"github.com/wzf2000/pagenest-drive/ent"
	"github.com/wzf2000/pagenest-drive/inventory"
	"github.com/wzf2000/pagenest-drive/pkg/logging"
)

type m5aTestDep struct {
	dependency.Dep
	client *ent.Client
}

func (d *m5aTestDep) DBClient() *ent.Client { return d.client }

func newM5AReadingTestClient(t *testing.T) *ent.Client {
	t.Helper()
	drv, err := sql.Open("sqlite3", filepath.Join(t.TempDir(), "m5a-reading.db"))
	require.NoError(t, err)
	client := ent.NewClient(ent.Driver(drv))
	t.Cleanup(func() { _ = client.Close() })
	logger := logging.NewConsoleLogger(logging.LevelError)
	require.NoError(t, inventory.EnsureReadingSchemaExtensions(context.Background(), logger, client))
	return client
}

func m5aCtx(client *ent.Client, userID int) context.Context {
	ctx := context.WithValue(context.Background(), dependency.DepCtx{}, &m5aTestDep{client: client})
	return context.WithValue(ctx, inventory.UserCtx{}, &ent.User{ID: userID})
}

func TestReadingProgressCrossDeviceLWWAndIsolation(t *testing.T) {
	client := newM5AReadingTestClient(t)
	ctxA := m5aCtx(client, 101)
	ctxB := m5aCtx(client, 202)

	p3, total := 3, 12
	saved, err := UpsertReadingProgress(ctxA, &UpsertReadingProgressInput{
		FileID:     "file-pdf-1",
		FileName:   "architecture.pdf",
		FileURI:    "cloudreve://my/Books/architecture.pdf",
		Kind:       "pdf",
		Page:       &p3,
		TotalPages: &total,
		UpdatedAt:  2000,
	})
	require.NoError(t, err)
	require.Equal(t, 25, saved.Percent)
	require.Equal(t, int64(2000), saved.UpdatedAt)

	// Stale device sends an older timestamp: must NOT overwrite newer server state.
	p1 := 1
	mergedStale, err := UpsertReadingProgress(ctxA, &UpsertReadingProgressInput{
		FileID:     "file-pdf-1",
		Kind:       "pdf",
		Page:       &p1,
		TotalPages: &total,
		UpdatedAt:  1500,
	})
	require.NoError(t, err)
	require.Equal(t, 25, mergedStale.Percent)
	require.Equal(t, 3, *mergedStale.Page)

	// Newer device advances to page 9: must update cleanly.
	p9 := 9
	advanced, err := UpsertReadingProgress(ctxA, &UpsertReadingProgressInput{
		FileID:     "file-pdf-1",
		Kind:       "pdf",
		Page:       &p9,
		TotalPages: &total,
		UpdatedAt:  3500,
	})
	require.NoError(t, err)
	require.Equal(t, 75, advanced.Percent)
	require.Equal(t, 9, *advanced.Page)

	// Batch lookup & user isolation.
	batchA, err := GetReadingProgress(ctxA, "", []string{"file-pdf-1", "missing"}, 10)
	require.NoError(t, err)
	require.Len(t, batchA.Items, 1)
	require.Equal(t, 75, batchA.Items[0].Percent)

	batchB, err := GetReadingProgress(ctxB, "file-pdf-1", nil, 10)
	require.NoError(t, err)
	require.Empty(t, batchB.Items)
}

func TestReadingAnnotationsCRUDIsolationSearchAndExport(t *testing.T) {
	client := newM5AReadingTestClient(t)
	ctxA := m5aCtx(client, 101)
	ctxB := m5aCtx(client, 202)

	page := 7
	created, err := CreateReadingAnnotation(ctxA, &CreateReadingAnnotationInput{
		FileID:   "file-pdf-1",
		FileName: "Distributed Systems.pdf",
		FileURI:  "cloudreve://my/Papers/Distributed Systems.pdf",
		Kind:     "pdf",
		Type:     "highlight",
		Anchor:   ReadingAnnotationAnchor{Page: &page, HeadingText: "Consensus"},
		Quote:    "Safety holds even under asynchronous network partitions.",
		Note:     "Compare with Raft leader lease assumptions.",
		Color:    "amber",
	})
	require.NoError(t, err)
	require.NotEmpty(t, created.ID)
	require.Equal(t, "amber", created.Color)

	// User B cannot modify or delete User A's annotation.
	newNote := "hijacked"
	_, err = UpdateReadingAnnotation(ctxB, created.ID, &UpdateReadingAnnotationInput{Note: &newNote})
	require.Error(t, err)
	require.Error(t, DeleteReadingAnnotation(ctxB, created.ID))

	// User A updates note and searches across annotations.
	updatedNote := "Compare with Raft & Paxos safety proofs."
	updated, err := UpdateReadingAnnotation(ctxA, created.ID, &UpdateReadingAnnotationInput{Note: &updatedNote})
	require.NoError(t, err)
	require.Equal(t, updatedNote, updated.Note)

	searched, err := ListReadingAnnotations(ctxA, "", "Paxos", 20)
	require.NoError(t, err)
	require.Len(t, searched.Items, 1)
	require.Equal(t, created.ID, searched.Items[0].ID)

	// Export produces PageNest/MarkBridge/Obsidian-ready Frontmatter Markdown.
	exp, err := ExportReadingAnnotations(ctxA, &ExportReadingAnnotationsInput{
		FileID:   "file-pdf-1",
		FileName: "Distributed Systems.pdf",
	})
	require.NoError(t, err)
	require.Equal(t, "Distributed Systems.notes.md", exp.Filename)
	require.Equal(t, 1, exp.AnnotationCount)
	require.Contains(t, exp.Markdown, "---\ntitle: \"Distributed Systems — Reading Notes\"")
	require.Contains(t, exp.Markdown, "## 1. [HIGHLIGHT] Page 7 · Consensus")
	require.Contains(t, exp.Markdown, "> Safety holds even under asynchronous network partitions.")
	require.Contains(t, exp.Markdown, updatedNote)

	// Delete succeeds for owner and subsequent list is empty.
	require.NoError(t, DeleteReadingAnnotation(ctxA, created.ID))
	remaining, err := ListReadingAnnotations(ctxA, "file-pdf-1", "", 20)
	require.NoError(t, err)
	require.Empty(t, remaining.Items)
}
