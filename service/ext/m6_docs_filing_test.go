package ext

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"entgo.io/ent/dialect/sql"
	"github.com/stretchr/testify/require"
	"github.com/wzf2000/pagenest-drive/application/dependency"
	"github.com/wzf2000/pagenest-drive/ent"
	"github.com/wzf2000/pagenest-drive/ent/user"
	"github.com/wzf2000/pagenest-drive/inventory"
	"github.com/wzf2000/pagenest-drive/inventory/types"
	"github.com/wzf2000/pagenest-drive/pkg/audit"
	"github.com/wzf2000/pagenest-drive/pkg/boolset"
	"github.com/wzf2000/pagenest-drive/pkg/cache"
	"github.com/wzf2000/pagenest-drive/pkg/conf"
	"github.com/wzf2000/pagenest-drive/pkg/filemanager/lock"
	"github.com/wzf2000/pagenest-drive/pkg/filemanager/manager"
	"github.com/wzf2000/pagenest-drive/pkg/hashid"
	"github.com/wzf2000/pagenest-drive/pkg/logging"
	"github.com/wzf2000/pagenest-drive/pkg/pat"
	"github.com/wzf2000/pagenest-drive/pkg/queue"
	"github.com/wzf2000/pagenest-drive/pkg/search"
)

func setupM6Fixture(t *testing.T) (*m4bSvcDep, *ent.User, *ent.User) {
	t.Helper()
	ctx := context.Background()
	dir := t.TempDir()
	storageRoot := filepath.Join(dir, "uploads")
	require.NoError(t, os.MkdirAll(storageRoot, 0o755))

	drv, err := sql.Open("sqlite3", filepath.Join(dir, "m6.db"))
	require.NoError(t, err)
	drv.DB().SetMaxOpenConns(1)
	client := ent.NewClient(ent.Driver(drv))
	t.Cleanup(func() { _ = client.Close() })
	logger := logging.NewConsoleLogger(logging.LevelError)
	require.NoError(t, client.Schema.Create(ctx))
	require.NoError(t, inventory.EnsureSearchSchemaExtensions(ctx, logger, client))
	require.NoError(t, inventory.EnsureReadingSchemaExtensions(ctx, logger, client))
	require.NoError(t, inventory.EnsureFilingRulesSchemaExtensions(ctx, logger, client))

	policy, err := client.StoragePolicy.Create().
		SetName("m6-local").
		SetType(types.PolicyTypeLocal).
		SetDirNameRule(filepath.Join(storageRoot, "{uid}")).
		SetFileNameRule("{uuid}_{originname}").
		SetSettings(&types.PolicySetting{}).
		Save(ctx)
	require.NoError(t, err)

	perms := &boolset.BooleanSet{}
	boolset.Sets(map[types.GroupPermission]bool{
		types.GroupPermissionShare: true,
	}, perms)
	group, err := client.Group.Create().
		SetName("members").
		SetMaxStorage(10 * 1024 * 1024).
		SetPermissions(perms).
		SetSettings(&types.GroupSetting{MaxWalkedFiles: 10000}).
		SetStoragePolicyID(policy.ID).
		Save(ctx)
	require.NoError(t, err)

	u1, err := client.User.Create().
		SetEmail("writer-a@example.test").
		SetNick("writerA").
		SetStatus(user.StatusActive).
		SetGroup(group).
		Save(ctx)
	require.NoError(t, err)
	u1.Edges.Group = group

	u2, err := client.User.Create().
		SetEmail("writer-b@example.test").
		SetNick("writerB").
		SetStatus(user.StatusActive).
		SetGroup(group).
		Save(ctx)
	require.NoError(t, err)
	u2.Edges.Group = group

	hasher, err := hashid.New("m6-test-salt")
	require.NoError(t, err)
	kv := cache.NewMemoStore("", logger)
	hotKV := cache.NewTwoTierStore(
		kv,
		cache.WithL1MaxEntries(128),
		cache.WithL1TTL(time.Minute),
		cache.WithAllowedPrefixes(inventory.FilingRuleCachePrefix),
	)
	auditRec := audit.NewRecorder(inventory.NewAuditLogClient(client), logger)
	t.Cleanup(func() { auditRec.Shutdown(context.Background()) })

	fileClient := inventory.NewFileClient(client, conf.SQLiteDB, hasher)
	userClient := inventory.NewUserClient(client)
	searchProv := search.NewProvider(ctx, client, fileClient, conf.SQLiteDB, logger)
	tracker := pat.NewUsageTracker(inventory.NewPATClient(client), time.Minute)
	t.Cleanup(func() { tracker.Shutdown(context.Background()) })

	dep := &m4bSvcDep{
		client:     client,
		hasher:     hasher,
		logger:     logger,
		kv:         kv,
		hotKV:      hotKV,
		settings:   m4bSvcSettings{defaultGroup: group.ID},
		locks:      lock.NewMemLS(hasher, logger),
		auditRec:   auditRec,
		searchProv: searchProv,
		patTracker: tracker,
	}
	dep.searchIdx = search.NewIndexer(client, fileClient, userClient, searchProv, search.DefaultContentOpener(dep), conf.SQLiteDB, logger)
	t.Cleanup(func() { dep.searchIdx.Shutdown(context.Background()) })
	dep.recycleQueue = queue.New(logger, dep.TaskClient(), queue.NewTaskRegistry(), dep, queue.WithWorkerCount(1))
	t.Cleanup(func() { dep.recycleQueue.Shutdown() })

	return dep, u1, u2
}

func m6UserCtx(dep *m4bSvcDep, u *ent.User) context.Context {
	ctx := context.WithValue(context.Background(), dependency.DepCtx{}, dep)
	return context.WithValue(ctx, inventory.UserCtx{}, u)
}

func uploadTestMarkdown(t *testing.T, ctx context.Context, dep *m4bSvcDep, remotePath, content string) *CLIUploadResponse {
	t.Helper()
	sum := sha256.Sum256([]byte(content))
	sha := hex.EncodeToString(sum[:])
	res, err := CLIUpload(ctx, remotePath, "", filepath.Base(remotePath), true, sha, nil, io.NopCloser(strings.NewReader(content)), int64(len(content)))
	require.NoError(t, err)
	return res
}

func TestDocsBacklinksAndResolveIsolation(t *testing.T) {
	dep, u1, u2 := setupM6Fixture(t)
	ctxA := m6UserCtx(dep, u1)
	ctxB := m6UserCtx(dep, u2)

	// Create folders and markdown documents for User A.
	_, err := CLIMkdir(ctxA, &CLIMkdirInput{Path: "/Projects"})
	require.NoError(t, err)
	_, err = CLIMkdir(ctxA, &CLIMkdirInput{Path: "/Daily"})
	require.NoError(t, err)
	_, err = CLIMkdir(ctxA, &CLIMkdirInput{Path: "/Work"})
	require.NoError(t, err)
	_, err = CLIMkdir(ctxA, &CLIMkdirInput{Path: "/Personal"})
	require.NoError(t, err)

	target := uploadTestMarkdown(t, ctxA, dep, "/Projects/Architecture.md", "# Architecture\nCore design doc.")
	wikiLinker := uploadTestMarkdown(t, ctxA, dep, "/Daily/2026-12-09.md", "Reviewed [[Architecture|System Arch]] today.")
	relLinker := uploadTestMarkdown(t, ctxA, dep, "/Projects/Overview.md", "See [the spec](./Architecture.md#overview) for details.")
	codeOnly := uploadTestMarkdown(t, ctxA, dep, "/Daily/CodeExample.md", "```markdown\n[[Architecture]]\n```\nNo real link.")
	trashedDoc := uploadTestMarkdown(t, ctxA, dep, "/Daily/OldNote.md", "Legacy ref [[Architecture]].")

	// Duplicate filename in two folders for resolve disambiguation.
	uploadTestMarkdown(t, ctxA, dep, "/Work/Meeting.md", "# Work Meeting")
	uploadTestMarkdown(t, ctxA, dep, "/Personal/Meeting.md", "# Personal Meeting")

	// User B has a same-named doc linking to Architecture.
	_, err = CLIMkdir(ctxB, &CLIMkdirInput{Path: "/Projects"})
	require.NoError(t, err)
	userBDoc := uploadTestMarkdown(t, ctxB, dep, "/Projects/BNote.md", "User B [[Architecture]]")

	// Soft-delete OldNote.md so trashed files never appear in backlinks or resolve.
	_, err = CLIRm(ctxA, "/Daily/OldNote.md", false)
	require.NoError(t, err)

	// Populate file_search_indexes directly for deterministic test execution without waiting on async worker.
	prov := dep.SearchProvider()
	for _, item := range []struct {
		fileID  int
		ownerID int
		name    string
		text    string
	}{
		{decodeTestFileID(t, dep, target.File.ID), u1.ID, "Architecture.md", "# Architecture\nCore design doc."},
		{decodeTestFileID(t, dep, wikiLinker.File.ID), u1.ID, "2026-12-09.md", "Reviewed [[Architecture|System Arch]] today."},
		{decodeTestFileID(t, dep, relLinker.File.ID), u1.ID, "Overview.md", "See [the spec](./Architecture.md#overview) for details."},
		{decodeTestFileID(t, dep, codeOnly.File.ID), u1.ID, "CodeExample.md", "```markdown\n[[Architecture]]\n```\nNo real link."},
		{decodeTestFileID(t, dep, trashedDoc.File.ID), u1.ID, "OldNote.md", "Legacy ref [[Architecture]]."},
		{decodeTestFileID(t, dep, userBDoc.File.ID), u2.ID, "BNote.md", "User B [[Architecture]]"},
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

	// Verify backlinks for User A's Architecture.md.
	bl, err := GetDocumentBacklinks(ctxA, target.File.ID)
	require.NoError(t, err)
	require.Equal(t, "/Projects/Architecture.md", bl.VirtualPath)
	require.Len(t, bl.Items, 2)

	byPath := map[string]BacklinkItemDTO{}
	for _, it := range bl.Items {
		byPath[it.VirtualPath] = it
	}
	require.Contains(t, byPath, "/Daily/2026-12-09.md")
	require.Equal(t, "wikilink", byPath["/Daily/2026-12-09.md"].MatchType)
	require.Contains(t, byPath["/Daily/2026-12-09.md"].Snippet, "[[Architecture|System Arch]]")

	require.Contains(t, byPath, "/Projects/Overview.md")
	require.Equal(t, "relative_link", byPath["/Projects/Overview.md"].MatchType)

	// User B cannot query User A's backlinks.
	_, err = GetDocumentBacklinks(ctxB, target.File.ID)
	require.Error(t, err)

	// Verify ResolveDocumentLink: unique match.
	resUnique, err := ResolveDocumentLink(ctxA, "Architecture#Section", "cloudreve://my/Daily/2026-12-09.md")
	require.NoError(t, err)
	require.Equal(t, "Section", resUnique.Heading)
	require.Len(t, resUnique.Matches, 1)
	require.Equal(t, "/Projects/Architecture.md", resUnique.Matches[0].VirtualPath)

	// Verify ResolveDocumentLink: duplicate filename prioritizes same_folder.
	resDup, err := ResolveDocumentLink(ctxA, "Meeting", "cloudreve://my/Work/Notes.md")
	require.NoError(t, err)
	require.Len(t, resDup.Matches, 2)
	require.Equal(t, "/Work/Meeting.md", resDup.Matches[0].VirtualPath)
	require.True(t, resDup.Matches[0].SameFolder)
	require.Equal(t, "/Personal/Meeting.md", resDup.Matches[1].VirtualPath)
	require.False(t, resDup.Matches[1].SameFolder)

	// Verify ResolveDocumentLink: path-qualified wikilink narrows to 1 match.
	resQualified, err := ResolveDocumentLink(ctxA, "Personal/Meeting", "")
	require.NoError(t, err)
	require.Len(t, resQualified.Matches, 1)
	require.Equal(t, "/Personal/Meeting.md", resQualified.Matches[0].VirtualPath)

	// Missing doc returns empty matches.
	resMissing, err := ResolveDocumentLink(ctxA, "DoesNotExist", "")
	require.NoError(t, err)
	require.Empty(t, resMissing.Matches)
}

func TestFilingRulesCRUDPreviewAndUploadHook(t *testing.T) {
	dep, u1, u2 := setupM6Fixture(t)
	ctxA := m6UserCtx(dep, u1)
	ctxB := m6UserCtx(dep, u2)

	_, err := CLIMkdir(ctxA, &CLIMkdirInput{Path: "/Inbox"})
	require.NoError(t, err)

	// Without any enabled rules, uploading stays directly in /Inbox (fast path caches "0").
	noteUpload, err := CLIUpload(ctxA, "/Inbox/readme.md", "", "readme.md", false, "", nil, io.NopCloser(strings.NewReader("hello")), 5)
	require.NoError(t, err)
	require.Equal(t, "/Inbox/readme.md", noteUpload.File.Path)

	// Create an opt-in rule on /Inbox for images -> Images/{YYYY}/{MM}.
	enabled := true
	rule, err := CreateFilingRule(ctxA, &CreateFilingRuleInput{
		FolderURI:      "cloudreve://my/Inbox",
		Name:           "Archive Images",
		Enabled:        &enabled,
		Priority:       10,
		Extensions:     []string{".png", "jpg"},
		TargetTemplate: "Images/{YYYY}/{MM}",
	})
	require.NoError(t, err)
	require.True(t, rule.Enabled)
	require.Equal(t, []string{"png", "jpg"}, rule.Extensions)

	// User B cannot modify or delete User A's rule.
	newName := "Hijack"
	_, err = UpdateFilingRule(ctxB, rule.ID, &UpdateFilingRuleInput{Name: &newName})
	require.Error(t, err)
	require.Error(t, DeleteFilingRule(ctxB, rule.ID))

	// Preview against sample filenames.
	prev, err := PreviewFilingRule(ctxA, &PreviewFilingRuleInput{
		FolderURI:       "cloudreve://my/Inbox",
		Extensions:      []string{"png"},
		TargetTemplate:  "Images/{YYYY}/{MM}",
		SampleFilenames: []string{"shot.png", "doc.pdf"},
	})
	require.NoError(t, err)
	require.Len(t, prev.Items, 2)
	require.True(t, prev.Items[0].Matched)
	require.Equal(t, time.Now().Format("Images/2006/01"), prev.Items[0].TargetSubpath)
	require.False(t, prev.Items[1].Matched)

	// Upload a matching PNG -> automatically filed to /Inbox/Images/<YYYY>/<MM>/shot.png.
	imgBytes := []byte("fake-png-bytes-1")
	imgSum := sha256.Sum256(imgBytes)
	imgUpload, err := CLIUpload(ctxA, "/Inbox/shot.png", "", "shot.png", false, hex.EncodeToString(imgSum[:]), nil, io.NopCloser(bytes.NewReader(imgBytes)), int64(len(imgBytes)))
	require.NoError(t, err)
	expectedSub := time.Now().Format("Images/2006/01")
	require.Equal(t, "/Inbox/"+expectedSub+"/shot.png", imgUpload.File.Path)

	// Upload another shot.png -> collision disambiguation moves it safely without error.
	imgBytes2 := []byte("fake-png-bytes-2")
	imgSum2 := sha256.Sum256(imgBytes2)
	imgUpload2, err := CLIUpload(ctxA, "/Inbox/shot.png", "", "shot.png", false, hex.EncodeToString(imgSum2[:]), nil, io.NopCloser(bytes.NewReader(imgBytes2)), int64(len(imgBytes2)))
	require.NoError(t, err)
	require.True(t, strings.HasPrefix(imgUpload2.File.Path, "/Inbox/"+expectedSub+"/shot-"))
	require.True(t, strings.HasSuffix(imgUpload2.File.Path, ".png"))

	// Upload non-matching PDF -> remains directly in /Inbox.
	pdfBytes := []byte("%PDF-1.4")
	pdfUpload, err := CLIUpload(ctxA, "/Inbox/spec.pdf", "", "spec.pdf", false, "", nil, io.NopCloser(bytes.NewReader(pdfBytes)), int64(len(pdfBytes)))
	require.NoError(t, err)
	require.Equal(t, "/Inbox/spec.pdf", pdfUpload.File.Path)

	// Disable rule -> matching file stays in /Inbox.
	disabled := false
	_, err = UpdateFilingRule(ctxA, rule.ID, &UpdateFilingRuleInput{Enabled: &disabled})
	require.NoError(t, err)

	imgBytes3 := []byte("fake-png-bytes-3")
	imgUpload3, err := CLIUpload(ctxA, "/Inbox/unfiled.png", "", "unfiled.png", false, "", nil, io.NopCloser(bytes.NewReader(imgBytes3)), int64(len(imgBytes3)))
	require.NoError(t, err)
	require.Equal(t, "/Inbox/unfiled.png", imgUpload3.File.Path)

	// List & Delete cleanup.
	listed, err := ListFilingRules(ctxA, "cloudreve://my/Inbox")
	require.NoError(t, err)
	require.Len(t, listed.Items, 1)
	require.NoError(t, DeleteFilingRule(ctxA, rule.ID))
	listedAfter, err := ListFilingRules(ctxA, "cloudreve://my/Inbox")
	require.NoError(t, err)
	require.Empty(t, listedAfter.Items)

	// Silence unused import if any.
	_ = http.StatusOK
	_ = manager.ListArgs{}
}

func decodeTestFileID(t *testing.T, dep *m4bSvcDep, id string) int {
	t.Helper()
	n, err := dep.HashIDEncoder().Decode(id, hashid.FileID)
	require.NoError(t, err)
	return n
}
