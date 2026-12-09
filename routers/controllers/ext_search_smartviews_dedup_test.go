package controllers_test

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"entgo.io/ent/dialect/sql"
	"github.com/wzf2000/pagenest-drive/application/dependency"
	"github.com/wzf2000/pagenest-drive/ent"
	"github.com/wzf2000/pagenest-drive/ent/user"
	"github.com/wzf2000/pagenest-drive/inventory"
	"github.com/wzf2000/pagenest-drive/inventory/types"
	"github.com/wzf2000/pagenest-drive/middleware"
	"github.com/wzf2000/pagenest-drive/pkg/boolset"
	"github.com/wzf2000/pagenest-drive/pkg/cache"
	"github.com/wzf2000/pagenest-drive/pkg/conf"
	"github.com/wzf2000/pagenest-drive/pkg/filemanager/lock"
	"github.com/wzf2000/pagenest-drive/pkg/hashid"
	"github.com/wzf2000/pagenest-drive/pkg/logging"
	"github.com/wzf2000/pagenest-drive/pkg/search"
	"github.com/wzf2000/pagenest-drive/pkg/serializer"
	"github.com/wzf2000/pagenest-drive/routers/controllers"
	"github.com/wzf2000/pagenest-drive/service/explorer"
	"github.com/wzf2000/pagenest-drive/service/ext"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

type extSearchTestDep struct {
	*extTestDep
	provider search.SearchProvider
	indexer  search.Indexer
}

func (d *extSearchTestDep) SmartViewClient() inventory.SmartViewClient {
	return inventory.NewSmartViewClient(d.client)
}

func (d *extSearchTestDep) SearchProvider() search.SearchProvider { return d.provider }
func (d *extSearchTestDep) SearchIndexer() search.Indexer         { return d.indexer }

func (d *extSearchTestDep) ForkWithLogger(ctx context.Context, _ logging.Logger) context.Context {
	return context.WithValue(ctx, dependency.DepCtx{}, d)
}

func setupExtSearchSmartViewDedupFixture(t *testing.T) (
	*extSearchTestDep,
	*gin.Engine,
	**ent.User,
	*ent.User,
	*ent.User,
	*ent.StoragePolicy,
	string,
) {
	t.Helper()
	gin.SetMode(gin.TestMode)
	ctx := context.Background()
	rawDir := t.TempDir()
	dir, err := filepath.EvalSymlinks(rawDir)
	require.NoError(t, err)
	storageDir := filepath.Join(dir, "uploads")
	require.NoError(t, os.MkdirAll(storageDir, 0o755))

	logger := logging.NewConsoleLogger(logging.LevelError)
	drv, err := sql.Open("sqlite3", filepath.Join(dir, "search3b.db"))
	require.NoError(t, err)
	drv.DB().SetMaxOpenConns(1)
	client := ent.NewClient(ent.Driver(drv))
	t.Cleanup(func() { _ = client.Close() })
	require.NoError(t, client.Schema.Create(ctx))
	require.NoError(t, inventory.EnsureSearchSchemaExtensions(ctx, logger, client))

	policy, err := client.StoragePolicy.Create().
		SetName("local-3b").
		SetType(types.PolicyTypeLocal).
		SetDirNameRule(filepath.Join(storageDir, "{uid}")).
		SetFileNameRule("{randomkey8}_{originname}").
		SetSettings(&types.PolicySetting{}).
		Save(ctx)
	require.NoError(t, err)

	userPerms := &boolset.BooleanSet{}
	boolset.Sets(map[types.GroupPermission]bool{
		types.GroupPermissionShare:         true,
		types.GroupPermissionShareDownload: true,
	}, userPerms)
	userGroup, err := client.Group.Create().
		SetName("members").
		SetMaxStorage(500 * 1024 * 1024).
		SetPermissions(userPerms).
		SetSettings(&types.GroupSetting{MaxWalkedFiles: 1000}).
		SetStoragePolicyID(policy.ID).
		Save(ctx)
	require.NoError(t, err)

	ownerUser, err := client.User.Create().
		SetEmail("owner@example.com").
		SetNick("owner").
		SetStatus(user.StatusActive).
		SetGroup(userGroup).
		Save(ctx)
	require.NoError(t, err)
	ownerUser.Edges.Group = userGroup

	otherUser, err := client.User.Create().
		SetEmail("other@example.com").
		SetNick("other").
		SetStatus(user.StatusActive).
		SetGroup(userGroup).
		Save(ctx)
	require.NoError(t, err)
	otherUser.Edges.Group = userGroup

	_, err = client.File.Create().
		SetName("").
		SetType(int(types.FileTypeFolder)).
		SetOwner(ownerUser).
		Save(ctx)
	require.NoError(t, err)

	_, err = client.File.Create().
		SetName("").
		SetType(int(types.FileTypeFolder)).
		SetOwner(otherUser).
		Save(ctx)
	require.NoError(t, err)

	hasher, err := hashid.New("unit-3b-salt")
	require.NoError(t, err)
	kv := cache.NewMemoStore("", logger)

	baseDep := &extTestDep{
		client: client,
		hasher: hasher,
		logger: logger,
		kv:     kv,
		locks:  lock.NewMemLS(hasher, logger),
	}
	fc := inventory.NewFileClient(client, conf.SQLiteDB, hasher)
	uc := inventory.NewUserClient(client)
	provider := search.NewProvider(ctx, client, fc, conf.SQLiteDB, logger)

	dep := &extSearchTestDep{
		extTestDep: baseDep,
		provider:   provider,
	}
	opener := search.DefaultContentOpener(dep)
	require.NotNil(t, opener)
	indexer := search.NewIndexer(client, fc, uc, provider, opener, conf.SQLiteDB, logger, search.WithWorkerCount(1))
	dep.indexer = indexer
	t.Cleanup(func() { indexer.Shutdown(context.Background()) })

	var currentUser *ent.User
	r := gin.New()
	r.ContextWithFallback = true
	r.Use(func(c *gin.Context) {
		reqCtx := context.WithValue(c.Request.Context(), dependency.DepCtx{}, dep)
		reqCtx = context.WithValue(reqCtx, logging.LoggerCtx{}, logger)
		if currentUser != nil {
			reqCtx = context.WithValue(reqCtx, inventory.UserCtx{}, currentUser)
		}
		c.Request = c.Request.WithContext(reqCtx)
		c.Next()
	})

	auth := r.Group("/api/ext/v1", middleware.LoginRequired())
	searchGroup := auth.Group("search")
	searchGroup.GET("fulltext", controllers.EXTFullTextSearch)
	searchGroup.POST("reindex", controllers.EXTTriggerSearchReindex)
	searchGroup.GET("stats", controllers.EXTGetSearchStats)

	smartViews := auth.Group("smart-views")
	smartViews.GET("", controllers.EXTListSmartViews)
	smartViews.POST("", controllers.EXTCreateSmartView)
	smartViews.POST("preview", controllers.EXTPreviewSmartViewFiles)
	smartViews.PATCH(":id", controllers.EXTUpdateSmartView)
	smartViews.DELETE(":id", controllers.EXTDeleteSmartView)
	smartViews.GET(":id/files", controllers.EXTListSmartViewFiles)

	duplicates := auth.Group("duplicates")
	duplicates.GET("", controllers.EXTListDuplicates)
	duplicates.POST("clean", controllers.EXTCleanDuplicates)

	return dep, r, &currentUser, ownerUser, otherUser, policy, storageDir
}

func seedDiskFile(
	t *testing.T,
	ctx context.Context,
	dep *extSearchTestDep,
	owner *ent.User,
	parent *ent.File,
	policy *ent.StoragePolicy,
	storageDir, relSource, name string,
	content []byte,
) *ent.File {
	t.Helper()
	diskPath := filepath.Join(storageDir, relSource)
	require.NoError(t, os.MkdirAll(filepath.Dir(diskPath), 0o755))
	require.NoError(t, os.WriteFile(diskPath, content, 0o600))
	sum := sha256.Sum256(content)
	digest := hex.EncodeToString(sum[:])

	fc := dep.FileClient()
	f, _, _, err := fc.CreateFile(ctx, parent, &inventory.CreateFileParameters{
		FileType:        types.FileTypeFile,
		Name:            name,
		StoragePolicyID: policy.ID,
		EntityParameters: &inventory.EntityParameters{
			EntityType:    types.EntityTypeVersion,
			Source:        diskPath,
			Size:          int64(len(content)),
			ContentSHA256: digest,
			Importing:     true,
		},
	})
	require.NoError(t, err)
	return f
}

func doJSONReq(t *testing.T, r http.Handler, method, path string, body any) *httptest.ResponseRecorder {
	t.Helper()
	var buf bytes.Buffer
	if body != nil {
		require.NoError(t, json.NewEncoder(&buf).Encode(body))
	}
	req := httptest.NewRequest(method, path, &buf)
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	return w
}

func TestEXTFullTextSearchReindexIsolationAndSnippetXSS(t *testing.T) {
	ctx := context.Background()
	dep, r, currentUser, owner, other, policy, storageDir := setupExtSearchSmartViewDedupFixture(t)

	fc := dep.FileClient()
	ownerRoot, err := fc.Root(ctx, owner)
	require.NoError(t, err)
	notesFolder, err := fc.CreateFolder(ctx, ownerRoot, &inventory.CreateFolderParameters{Name: "Notes", Owner: owner.ID})
	require.NoError(t, err)

	otherRoot, err := fc.Root(ctx, other)
	require.NoError(t, err)

	// Owner files: Markdown with XSS-like text, and a PDF/txt file.
	mdContent := []byte("# Milestone Architecture\nSearchable keyword obsidian-phoenix <script>alert('xss')</script> end.")
	mdFile := seedDiskFile(t, ctx, dep, owner, notesFolder, policy, storageDir, "owner/arch.md", "architecture.md", mdContent)
	_, err = dep.DBClient().Metadata.Create().
		SetName("tag:design").
		SetValue("1").
		SetFileID(mdFile.ID).
		Save(ctx)
	require.NoError(t, err)

	// Other user file containing the same keyword (must never leak to owner).
	seedDiskFile(t, ctx, dep, other, otherRoot, policy, storageDir, "other/secret.md", "other-secret.md", []byte("obsidian-phoenix confidential"))

	// Anonymous access must fail closed.
	*currentUser = nil
	wAnon := doJSONReq(t, r, http.MethodGet, "/api/ext/v1/search/fulltext?q=obsidian-phoenix", nil)
	var anonResp serializer.Response
	require.NoError(t, json.Unmarshal(wAnon.Body.Bytes(), &anonResp))
	require.Equal(t, serializer.CodeCheckLogin, anonResp.Code)

	// Trigger reindex as owner and wait until indexing completes.
	*currentUser = owner
	wReindex := doJSONReq(t, r, http.MethodPost, "/api/ext/v1/search/reindex", nil)
	require.Equal(t, http.StatusOK, wReindex.Code)
	var reindexResp struct {
		Code int                       `json:"code"`
		Data ext.SearchReindexResponse `json:"data"`
	}
	require.NoError(t, json.Unmarshal(wReindex.Body.Bytes(), &reindexResp))
	require.Equal(t, 0, reindexResp.Code)
	require.True(t, reindexResp.Data.Started)

	require.Eventually(t, func() bool {
		wStats := doJSONReq(t, r, http.MethodGet, "/api/ext/v1/search/stats", nil)
		var statsResp struct {
			Code int          `json:"code"`
			Data search.Stats `json:"data"`
		}
		if err := json.Unmarshal(wStats.Body.Bytes(), &statsResp); err != nil || statsResp.Code != 0 {
			return false
		}
		return !statsResp.Data.Reindexing && statsResp.Data.IndexedCount >= 1
	}, 5*time.Second, 30*time.Millisecond)

	// Full-text query matches owner's file only, returns escaped snippet and metadata.
	wSearch := doJSONReq(t, r, http.MethodGet, "/api/ext/v1/search/fulltext?q=obsidian-phoenix&ext=md", nil)
	require.Equal(t, http.StatusOK, wSearch.Code)
	var searchResp struct {
		Code int                        `json:"code"`
		Data ext.FullTextSearchResponse `json:"data"`
	}
	require.NoError(t, json.Unmarshal(wSearch.Body.Bytes(), &searchResp))
	require.Equal(t, 0, searchResp.Code)
	require.Equal(t, 1, searchResp.Data.Total)
	require.Len(t, searchResp.Data.Items, 1)

	hit := searchResp.Data.Items[0]
	require.Equal(t, "architecture.md", hit.Name)
	require.Equal(t, "/Notes/architecture.md", hit.VirtualPath)
	require.Equal(t, "/Notes", hit.ParentPath)
	require.Equal(t, "content", hit.MatchIn)
	require.Contains(t, hit.Snippet, "<mark>obsidian-phoenix</mark>")
	require.NotContains(t, hit.Snippet, "<script>")
	require.Contains(t, hit.Snippet, "&lt;script&gt;")
	require.Equal(t, "1", hit.Metadata["tag:design"])

	// Other user searching sees only other user's file.
	*currentUser = other
	_ = doJSONReq(t, r, http.MethodPost, "/api/ext/v1/search/reindex", nil)
	require.Eventually(t, func() bool {
		wStats := doJSONReq(t, r, http.MethodGet, "/api/ext/v1/search/stats", nil)
		var statsResp struct {
			Code int          `json:"code"`
			Data search.Stats `json:"data"`
		}
		_ = json.Unmarshal(wStats.Body.Bytes(), &statsResp)
		return !statsResp.Data.Reindexing && statsResp.Data.IndexedCount >= 1
	}, 5*time.Second, 30*time.Millisecond)

	wOtherSearch := doJSONReq(t, r, http.MethodGet, "/api/ext/v1/search/fulltext?q=Milestone", nil)
	var otherResp struct {
		Code int                        `json:"code"`
		Data ext.FullTextSearchResponse `json:"data"`
	}
	require.NoError(t, json.Unmarshal(wOtherSearch.Body.Bytes(), &otherResp))
	require.Equal(t, 0, otherResp.Code)
	require.Equal(t, 0, otherResp.Data.Total)
}

func TestEXTSmartViewsCRUDPresetsFullTextAndPreview(t *testing.T) {
	ctx := context.Background()
	dep, r, currentUser, owner, other, policy, storageDir := setupExtSearchSmartViewDedupFixture(t)

	fc := dep.FileClient()
	ownerRoot, err := fc.Root(ctx, owner)
	require.NoError(t, err)
	docsFolder, err := fc.CreateFolder(ctx, ownerRoot, &inventory.CreateFolderParameters{Name: "Docs", Owner: owner.ID})
	require.NoError(t, err)
	trashSubFolder, err := fc.CreateFolder(ctx, ownerRoot, &inventory.CreateFolderParameters{Name: "OldSub", Owner: owner.ID})
	require.NoError(t, err)

	mdFile := seedDiskFile(t, ctx, dep, owner, docsFolder, policy, storageDir, "s/notes.md", "meeting-notes.md", []byte("roadmap aurora-signal review"))
	_, err = dep.DBClient().Metadata.Create().
		SetName("tag:pinned-topic").
		SetValue("q4").
		SetFileID(mdFile.ID).
		Save(ctx)
	require.NoError(t, err)

	pdfFile := seedDiskFile(t, ctx, dep, owner, docsFolder, policy, storageDir, "s/spec.pdf", "spec.pdf", []byte("not-a-pdf-but-by-ext"))
	require.NotNil(t, pdfFile)

	// Folder-trashed markdown file must be filtered out of Smart Views.
	seedDiskFile(t, ctx, dep, owner, trashSubFolder, policy, storageDir, "s/trashed.md", "trashed-note.md", []byte("should not show"))
	require.NoError(t, fc.SoftDelete(ctx, trashSubFolder))

	*currentUser = owner

	// Reindex so full_text Smart View matches content inside meeting-notes.md.
	_ = doJSONReq(t, r, http.MethodPost, "/api/ext/v1/search/reindex", nil)
	require.Eventually(t, func() bool {
		w := doJSONReq(t, r, http.MethodGet, "/api/ext/v1/search/stats", nil)
		var resp struct {
			Code int          `json:"code"`
			Data search.Stats `json:"data"`
		}
		_ = json.Unmarshal(w.Body.Bytes(), &resp)
		return !resp.Data.Reindexing && resp.Data.IndexedCount >= 1
	}, 5*time.Second, 30*time.Millisecond)

	// 1. List includes built-in presets.
	wList := doJSONReq(t, r, http.MethodGet, "/api/ext/v1/smart-views", nil)
	require.Equal(t, http.StatusOK, wList.Code)
	var listResp struct {
		Code int                       `json:"code"`
		Data ext.SmartViewListResponse `json:"data"`
	}
	require.NoError(t, json.Unmarshal(wList.Body.Bytes(), &listResp))
	require.Equal(t, 0, listResp.Code)
	require.GreaterOrEqual(t, len(listResp.Data.Items), 4)

	// 2. Preset markdown-notes includes meeting-notes.md but excludes trashed-note.md.
	wPreset := doJSONReq(t, r, http.MethodGet, "/api/ext/v1/smart-views/"+ext.PresetSmartViewMarkdownNotes+"/files", nil)
	var presetResp struct {
		Code int                        `json:"code"`
		Data ext.SmartViewFilesResponse `json:"data"`
	}
	require.NoError(t, json.Unmarshal(wPreset.Body.Bytes(), &presetResp))
	require.Equal(t, 0, presetResp.Code)
	require.Equal(t, 1, presetResp.Data.Total)
	require.Equal(t, "meeting-notes.md", presetResp.Data.Items[0].Name)

	// 3. Preview query with full_text + tag filter.
	wPreview := doJSONReq(t, r, http.MethodPost, "/api/ext/v1/smart-views/preview", map[string]any{
		"query": map[string]any{
			"keyword":   "aurora-signal",
			"full_text": true,
			"tags":      []string{"pinned-topic"},
		},
	})
	var previewResp struct {
		Code int                        `json:"code"`
		Data ext.SmartViewFilesResponse `json:"data"`
	}
	require.NoError(t, json.Unmarshal(wPreview.Body.Bytes(), &previewResp))
	require.Equal(t, 0, previewResp.Code)
	require.Equal(t, 1, previewResp.Data.Total)
	require.Contains(t, previewResp.Data.Items[0].Snippet, "<mark>aurora-signal</mark>")

	// 4. Create custom Smart View, evaluate, update, verify isolation, and delete.
	wCreate := doJSONReq(t, r, http.MethodPost, "/api/ext/v1/smart-views", map[string]any{
		"name":   "PDF Specs",
		"icon":   "pdf",
		"color":  "#355848",
		"pinned": true,
		"query": map[string]any{
			"extensions":     []string{"pdf"},
			"sort_by":        "name",
			"sort_direction": "asc",
		},
	})
	var createResp struct {
		Code int              `json:"code"`
		Data ext.SmartViewDTO `json:"data"`
	}
	require.NoError(t, json.Unmarshal(wCreate.Body.Bytes(), &createResp))
	require.Equal(t, 0, createResp.Code)
	require.NotEmpty(t, createResp.Data.ID)
	require.True(t, createResp.Data.Pinned)

	wViewFiles := doJSONReq(t, r, http.MethodGet, "/api/ext/v1/smart-views/"+createResp.Data.ID+"/files", nil)
	var viewFilesResp struct {
		Code int                        `json:"code"`
		Data ext.SmartViewFilesResponse `json:"data"`
	}
	require.NoError(t, json.Unmarshal(wViewFiles.Body.Bytes(), &viewFilesResp))
	require.Equal(t, 0, viewFilesResp.Code)
	require.Equal(t, 1, viewFilesResp.Data.Total)
	require.Equal(t, "spec.pdf", viewFilesResp.Data.Items[0].Name)

	// Other user cannot read or update owner's custom smart view.
	*currentUser = other
	wOtherView := doJSONReq(t, r, http.MethodGet, "/api/ext/v1/smart-views/"+createResp.Data.ID+"/files", nil)
	var errResp serializer.Response
	require.NoError(t, json.Unmarshal(wOtherView.Body.Bytes(), &errResp))
	require.Equal(t, serializer.CodeNotFound, errResp.Code)

	wOtherDel := doJSONReq(t, r, http.MethodDelete, "/api/ext/v1/smart-views/"+createResp.Data.ID, nil)
	require.NoError(t, json.Unmarshal(wOtherDel.Body.Bytes(), &errResp))
	require.Equal(t, serializer.CodeNotFound, errResp.Code)

	// Owner updates and deletes.
	*currentUser = owner
	wPatch := doJSONReq(t, r, http.MethodPatch, "/api/ext/v1/smart-views/"+createResp.Data.ID, map[string]any{
		"name":   "All Documents",
		"pinned": false,
	})
	var patchResp struct {
		Code int              `json:"code"`
		Data ext.SmartViewDTO `json:"data"`
	}
	require.NoError(t, json.Unmarshal(wPatch.Body.Bytes(), &patchResp))
	require.Equal(t, 0, patchResp.Code)
	require.Equal(t, "All Documents", patchResp.Data.Name)
	require.False(t, patchResp.Data.Pinned)

	wDel := doJSONReq(t, r, http.MethodDelete, "/api/ext/v1/smart-views/"+createResp.Data.ID, nil)
	require.NoError(t, json.Unmarshal(wDel.Body.Bytes(), &errResp))
	require.Equal(t, 0, errResp.Code)
}

func TestEXTDuplicateListAndSafeClean(t *testing.T) {
	ctx := context.Background()
	dep, r, currentUser, owner, other, policy, storageDir := setupExtSearchSmartViewDedupFixture(t)

	fc := dep.FileClient()
	ownerRoot, err := fc.Root(ctx, owner)
	require.NoError(t, err)
	otherRoot, err := fc.Root(ctx, other)
	require.NoError(t, err)

	dupBytes := []byte("duplicate-payload-for-cleaner-safety-check")
	f1 := seedDiskFile(t, ctx, dep, owner, ownerRoot, policy, storageDir, "d/a.bin", "copy-a.bin", dupBytes)
	f2 := seedDiskFile(t, ctx, dep, owner, ownerRoot, policy, storageDir, "d/b.bin", "copy-b.bin", dupBytes)
	fOther := seedDiskFile(t, ctx, dep, other, otherRoot, policy, storageDir, "d/other.bin", "other.bin", dupBytes)

	id1 := hashid.EncodeFileID(dep.HashIDEncoder(), f1.ID)
	id2 := hashid.EncodeFileID(dep.HashIDEncoder(), f2.ID)
	idOther := hashid.EncodeFileID(dep.HashIDEncoder(), fOther.ID)

	*currentUser = owner

	// 1. List returns 1 duplicate group with 2 files.
	wList := doJSONReq(t, r, http.MethodGet, "/api/ext/v1/duplicates?page=1&page_size=20", nil)
	require.Equal(t, http.StatusOK, wList.Code)
	var listResp struct {
		Code int                             `json:"code"`
		Data explorer.DuplicateFilesResponse `json:"data"`
	}
	require.NoError(t, json.Unmarshal(wList.Body.Bytes(), &listResp))
	require.Equal(t, 0, listResp.Code)
	require.Equal(t, 1, listResp.Data.TotalGroups)
	require.Equal(t, 2, listResp.Data.TotalDuplicateFiles)
	require.Len(t, listResp.Data.Groups, 1)
	require.Equal(t, int64(len(dupBytes)), listResp.Data.TotalReclaimableBytes)

	// 2. Deleting another user's file is rejected.
	wCross := doJSONReq(t, r, http.MethodPost, "/api/ext/v1/duplicates/clean", map[string]any{
		"file_ids": []string{idOther},
	})
	var errResp serializer.Response
	require.NoError(t, json.Unmarshal(wCross.Body.Bytes(), &errResp))
	require.Equal(t, serializer.CodeNoPermissionErr, errResp.Code)

	// 3. Attempting to delete ALL copies of a duplicate group without allow_delete_all is rejected.
	wAllBlocked := doJSONReq(t, r, http.MethodPost, "/api/ext/v1/duplicates/clean", map[string]any{
		"file_ids": []string{id1, id2},
	})
	require.NoError(t, json.Unmarshal(wAllBlocked.Body.Bytes(), &errResp))
	require.Equal(t, serializer.CodeParamErr, errResp.Code)
	require.True(t, strings.Contains(errResp.Msg, "At least one copy"))

	// 4. Deleting one redundant copy succeeds and clears the duplicate group cleanly.
	wCleanOne := doJSONReq(t, r, http.MethodPost, "/api/ext/v1/duplicates/clean", map[string]any{
		"file_ids": []string{id2},
	})
	var cleanResp struct {
		Code int                         `json:"code"`
		Data ext.CleanDuplicatesResponse `json:"data"`
	}
	require.NoError(t, json.Unmarshal(wCleanOne.Body.Bytes(), &cleanResp))
	require.Equal(t, 0, cleanResp.Code)
	require.Equal(t, 1, cleanResp.Data.DeletedCount)
	require.Equal(t, int64(len(dupBytes)), cleanResp.Data.ReclaimedBytes)
	require.Equal(t, 0, cleanResp.Data.TotalGroups)

	// 5. With allow_delete_all: true + skip_soft_delete: true on a fresh group, all copies can be cleaned safely.
	g2Bytes := []byte("second-group-delete-all-confirmed")
	g1 := seedDiskFile(t, ctx, dep, owner, ownerRoot, policy, storageDir, "d/g1.bin", "g1.bin", g2Bytes)
	g2 := seedDiskFile(t, ctx, dep, owner, ownerRoot, policy, storageDir, "d/g2.bin", "g2.bin", g2Bytes)
	wCleanAll := doJSONReq(t, r, http.MethodPost, "/api/ext/v1/duplicates/clean", map[string]any{
		"file_ids":         []string{hashid.EncodeFileID(dep.HashIDEncoder(), g1.ID), hashid.EncodeFileID(dep.HashIDEncoder(), g2.ID)},
		"allow_delete_all": true,
		"skip_soft_delete": true,
	})
	require.NoError(t, json.Unmarshal(wCleanAll.Body.Bytes(), &cleanResp))
	require.Equal(t, 0, cleanResp.Code)
	require.Equal(t, 2, cleanResp.Data.DeletedCount)
	require.Equal(t, 0, cleanResp.Data.TotalGroups)
}
