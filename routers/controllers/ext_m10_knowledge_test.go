package controllers_test

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
	"github.com/wzf2000/pagenest-drive/inventory"
	"github.com/wzf2000/pagenest-drive/middleware"
	"github.com/wzf2000/pagenest-drive/pkg/hashid"
	"github.com/wzf2000/pagenest-drive/pkg/logging"
	"github.com/wzf2000/pagenest-drive/pkg/pat"
	"github.com/wzf2000/pagenest-drive/pkg/search"
	"github.com/wzf2000/pagenest-drive/routers/controllers"
	"github.com/wzf2000/pagenest-drive/service/ext"
)

func TestHTTP_M10KnowledgeHubStarsAndGraphEndToEnd(t *testing.T) {
	dep, baseRouter, adminUser, memberUser := setupM4BHTTPFixture(t)
	ctx := context.Background()
	require.NoError(t, inventory.EnsureReadingSchemaExtensions(ctx, logging.NewConsoleLogger(logging.LevelError), dep.DBClient()))

	r := gin.New()
	r.ContextWithFallback = true
	r.Use(middleware.InitializeHandling(dep))

	extSession := r.Group("/api/ext/v1",
		middleware.RejectPATOnPrefixes("/api/ext/v1/admin", "/api/ext/v1/tokens", "/api/ext/v1/vault", "/api/ext/v1/sessions", "/api/ext/v1/reading"),
		middleware.AuthenticatePATIfPresent(dep),
		middleware.Session(dep),
		middleware.CurrentUser(),
		middleware.LoginRequired(),
	)
	reading := extSession.Group("reading", middleware.RejectPAT())
	{
		reading.GET("hub", controllers.EXTGetReadingHub)
		reading.POST("annotations", controllers.EXTCreateReadingAnnotation)
		reading.GET("annotations/all", controllers.EXTListAllReadingAnnotations)
		reading.POST("annotations/export-all", controllers.EXTExportAllReadingAnnotations)
		reading.PUT("progress", controllers.EXTUpsertReadingProgress)
	}
	docs := extSession.Group("docs", middleware.RequirePATScope(pat.ScopeFilesRead))
	{
		docs.GET("graph", controllers.EXTGetDocumentGraph)
	}
	files := extSession.Group("files")
	{
		files.POST("star", middleware.RequirePATScope(pat.ScopeFilesWrite), controllers.EXTStarFiles)
		files.DELETE("star", middleware.RequirePATScope(pat.ScopeFilesWrite), controllers.EXTUnstarFiles)
		files.GET("starred", middleware.RequirePATScope(pat.ScopeFilesRead), controllers.EXTListStarredFiles)
	}

	adminJWT, err := dep.TokenAuth().Issue(ctx, adminUser, nil)
	require.NoError(t, err)
	memberJWT, err := dep.TokenAuth().Issue(ctx, memberUser, nil)
	require.NoError(t, err)

	// Upload two interlinked Markdown docs via baseRouter CLI API (as member).
	patFullW := doBearerJSON(baseRouter, http.MethodPost, "/api/ext/v1/tokens", memberJWT.AccessToken, map[string]any{
		"name":        "Member Write PAT",
		"scopes":      []string{"files:read", "files:write"},
		"path_prefix": "/Notes",
	})
	require.Equal(t, http.StatusOK, patFullW.Code)
	var patFullResp struct {
		Data ext.CreatePATResponse `json:"data"`
	}
	require.NoError(t, json.Unmarshal(patFullW.Body.Bytes(), &patFullResp))
	memberPAT := patFullResp.Data.PlainToken

	patReadOnlyW := doBearerJSON(baseRouter, http.MethodPost, "/api/ext/v1/tokens", memberJWT.AccessToken, map[string]any{
		"name":        "Member Read PAT",
		"scopes":      []string{"files:read"},
		"path_prefix": "/Notes",
	})
	require.Equal(t, http.StatusOK, patReadOnlyW.Code)
	var patReadResp struct {
		Data ext.CreatePATResponse `json:"data"`
	}
	require.NoError(t, json.Unmarshal(patReadOnlyW.Body.Bytes(), &patReadResp))
	memberReadPAT := patReadResp.Data.PlainToken

	// Create folders and upload files for member.
	mkW := doBearerJSON(baseRouter, http.MethodPost, "/api/ext/v1/cli/mkdir", memberPAT, map[string]any{"path": "/Notes"})
	require.Equal(t, http.StatusOK, mkW.Code)

	uploadMD := func(pathName, body string) string {
		var buf bytes.Buffer
		mw := multipart.NewWriter(&buf)
		fw, fErr := mw.CreateFormFile("file", "note.md")
		require.NoError(t, fErr)
		_, fErr = io.WriteString(fw, body)
		require.NoError(t, fErr)
		require.NoError(t, mw.Close())

		req := httptest.NewRequest(http.MethodPost, "/api/ext/v1/cli/upload?path="+pathName+"&overwrite=true", &buf)
		req.Header.Set("Authorization", "Bearer "+memberPAT)
		req.Header.Set("Content-Type", mw.FormDataContentType())
		w := httptest.NewRecorder()
		baseRouter.ServeHTTP(w, req)
		require.Equal(t, http.StatusOK, w.Code)
		var resp struct {
			Code int                    `json:"code"`
			Data ext.CLIUploadResponse  `json:"data"`
		}
		require.NoError(t, json.Unmarshal(w.Body.Bytes(), &resp))
		require.Equal(t, 0, resp.Code)
		return resp.Data.File.ID
	}

	doc1ID := uploadMD("/Notes/Index.md", "# Index\nSee [[Guide]].")
	doc2ID := uploadMD("/Notes/Guide.md", "# Guide\nBack to [[Index]].")

	// Index documents into file_search_indexes.
	raw1, err := dep.HashIDEncoder().Decode(doc1ID, hashid.FileID)
	require.NoError(t, err)
	raw2, err := dep.HashIDEncoder().Decode(doc2ID, hashid.FileID)
	require.NoError(t, err)
	require.NoError(t, dep.SearchProvider().Index(ctx, &search.Document{
		FileID: raw1, OwnerID: memberUser.ID, FileName: "Index.md", ContentText: "# Index\nSee [[Guide]].", Extractor: "markdown", IndexedAt: time.Now().UTC(),
	}))
	require.NoError(t, dep.SearchProvider().Index(ctx, &search.Document{
		FileID: raw2, OwnerID: memberUser.ID, FileName: "Guide.md", ContentText: "# Guide\nBack to [[Index]].", Extractor: "markdown", IndexedAt: time.Now().UTC(),
	}))

	// 1. PAT is strictly blocked from all /reading/* endpoints.
	for _, tc := range []struct {
		method string
		path   string
	}{
		{http.MethodGet, "/api/ext/v1/reading/hub"},
		{http.MethodGet, "/api/ext/v1/reading/annotations/all"},
		{http.MethodPost, "/api/ext/v1/reading/annotations/export-all"},
	} {
		w := doBearerJSON(r, tc.method, tc.path, memberPAT, nil)
		require.Equal(t, http.StatusForbidden, w.Code, "PAT must be rejected on %s %s", tc.method, tc.path)
	}

	// 2. Read-only PAT cannot star; write PAT can star; admin cannot star member's file.
	roStar := doBearerJSON(r, http.MethodPost, "/api/ext/v1/files/star", memberReadPAT, map[string]any{"file_id": doc1ID})
	require.Equal(t, http.StatusForbidden, roStar.Code)

	okStar := doBearerJSON(r, http.MethodPost, "/api/ext/v1/files/star", memberPAT, map[string]any{"file_ids": []string{doc1ID}})
	require.Equal(t, http.StatusOK, okStar.Code)
	var starResp struct {
		Code int                    `json:"code"`
		Data ext.StarFilesResponse  `json:"data"`
	}
	require.NoError(t, json.Unmarshal(okStar.Body.Bytes(), &starResp))
	require.Equal(t, 0, starResp.Code)
	require.True(t, starResp.Data.Starred)

	adminDenied := doBearerJSON(r, http.MethodPost, "/api/ext/v1/files/star", adminJWT.AccessToken, map[string]any{"file_id": doc1ID})
	require.Equal(t, http.StatusOK, adminDenied.Code)
	var deniedResp struct {
		Code int `json:"code"`
	}
	require.NoError(t, json.Unmarshal(adminDenied.Body.Bytes(), &deniedResp))
	require.NotEqual(t, 0, deniedResp.Code)

	// 3. List starred via read-only PAT.
	starredW := doBearerJSON(r, http.MethodGet, "/api/ext/v1/files/starred", memberReadPAT, nil)
	require.Equal(t, http.StatusOK, starredW.Code)
	var starredResp struct {
		Code int                      `json:"code"`
		Data ext.StarredFilesResponse `json:"data"`
	}
	require.NoError(t, json.Unmarshal(starredW.Body.Bytes(), &starredResp))
	require.Equal(t, 0, starredResp.Code)
	require.Equal(t, 1, starredResp.Data.Total)
	require.Equal(t, "Index.md", starredResp.Data.Items[0].Name)

	// 4. Graph endpoint works with session AND files:read PAT.
	graphW := doBearerJSON(r, http.MethodGet, "/api/ext/v1/docs/graph", memberReadPAT, nil)
	require.Equal(t, http.StatusOK, graphW.Code)
	var graphResp struct {
		Code int                  `json:"code"`
		Data ext.DocGraphResponse `json:"data"`
	}
	require.NoError(t, json.Unmarshal(graphW.Body.Bytes(), &graphResp))
	require.Equal(t, 0, graphResp.Code)
	require.Equal(t, 2, graphResp.Data.Stats.TotalNotes)
	require.Equal(t, 2, graphResp.Data.Stats.TotalLinks)

	// 5. Session creates reading progress + annotation, fetches hub, filters, exports, and unstars via query param.
	progW := doBearerJSON(r, http.MethodPut, "/api/ext/v1/reading/progress", memberJWT.AccessToken, map[string]any{
		"file_id":     doc1ID,
		"file_name":   "Index.md",
		"file_uri":    "cloudreve://my/Notes/Index.md",
		"kind":        "markdown",
		"percent":     45,
		"headingText": "Overview",
	})
	require.Equal(t, http.StatusOK, progW.Code)

	annW := doBearerJSON(r, http.MethodPost, "/api/ext/v1/reading/annotations", memberJWT.AccessToken, map[string]any{
		"file_id":   doc1ID,
		"file_name": "Index.md",
		"file_uri":  "cloudreve://my/Notes/Index.md",
		"kind":      "markdown",
		"type":      "highlight",
		"quote":     "Knowledge hub unifies highlights and graph.",
		"note":      "Key insight",
		"color":     "sage",
		"anchor":    map[string]any{"headingText": "Overview"},
	})
	require.Equal(t, http.StatusOK, annW.Code)

	hubW := doBearerJSON(r, http.MethodGet, "/api/ext/v1/reading/hub", memberJWT.AccessToken, nil)
	require.Equal(t, http.StatusOK, hubW.Code)
	var hubResp struct {
		Code int                    `json:"code"`
		Data ext.ReadingHubResponse `json:"data"`
	}
	require.NoError(t, json.Unmarshal(hubW.Body.Bytes(), &hubResp))
	require.Equal(t, 0, hubResp.Code)
	require.Equal(t, 1, hubResp.Data.Stats.StarredCount)
	require.Equal(t, 1, hubResp.Data.Stats.HighlightCount)
	require.Len(t, hubResp.Data.ContinueReading, 1)

	allW := doBearerJSON(r, http.MethodGet, "/api/ext/v1/reading/annotations/all?color=sage&q=unifies", memberJWT.AccessToken, nil)
	require.Equal(t, http.StatusOK, allW.Code)
	var allResp struct {
		Code int                        `json:"code"`
		Data ext.AllAnnotationsResponse `json:"data"`
	}
	require.NoError(t, json.Unmarshal(allW.Body.Bytes(), &allResp))
	require.Equal(t, 0, allResp.Code)
	require.Equal(t, 1, allResp.Data.Total)

	expW := doBearerJSON(r, http.MethodPost, "/api/ext/v1/reading/annotations/export-all", memberJWT.AccessToken, map[string]any{"color": "sage"})
	require.Equal(t, http.StatusOK, expW.Code)
	var expResp struct {
		Code int                              `json:"code"`
		Data ext.ExportAllAnnotationsResponse `json:"data"`
	}
	require.NoError(t, json.Unmarshal(expW.Body.Bytes(), &expResp))
	require.Equal(t, 0, expResp.Code)
	require.Equal(t, 1, expResp.Data.Count)
	require.Contains(t, expResp.Data.Markdown, "Knowledge hub unifies highlights and graph.")

	// Unstar via bodyless DELETE with query param.
	unstarW := doBearerJSON(r, http.MethodDelete, "/api/ext/v1/files/star?file_id="+doc1ID, memberPAT, nil)
	require.Equal(t, http.StatusOK, unstarW.Code)
	starredAfterW := doBearerJSON(r, http.MethodGet, "/api/ext/v1/files/starred", memberReadPAT, nil)
	require.NoError(t, json.Unmarshal(starredAfterW.Body.Bytes(), &starredResp))
	require.Equal(t, 0, starredResp.Data.Total)
}
