package ext

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
	"github.com/wzf2000/pagenest-drive/application/dependency"
	"github.com/wzf2000/pagenest-drive/ent"
	"github.com/wzf2000/pagenest-drive/inventory"
	"github.com/wzf2000/pagenest-drive/inventory/types"
	"github.com/wzf2000/pagenest-drive/pkg/hashid"
	"github.com/wzf2000/pagenest-drive/pkg/serializer"
	"github.com/wzf2000/pagenest-drive/pkg/util"
	adminsvc "github.com/wzf2000/pagenest-drive/service/admin"
)

func createTestMediaPhoto(
	t *testing.T,
	ctx context.Context,
	dep *m4bSvcDep,
	owner *ent.User,
	parent *ent.File,
	name string,
	updatedAt time.Time,
	meta map[string]string,
) *ent.File {
	t.Helper()
	fc := dep.FileClient()
	fi, _, _, err := fc.CreateFile(ctx, parent, &inventory.CreateFileParameters{
		FileType:        types.FileTypeFile,
		Name:            name,
		StoragePolicyID: 1,
		EntityParameters: &inventory.EntityParameters{
			EntityType:    types.EntityTypeVersion,
			Source:        "photos/" + name,
			Size:          2048,
			ContentSHA256: strings.Repeat("b", 64),
			Importing:     true,
		},
	})
	require.NoError(t, err)
	if !updatedAt.IsZero() {
		_, err = dep.DBClient().File.UpdateOneID(fi.ID).SetUpdatedAt(updatedAt).Save(ctx)
		require.NoError(t, err)
	}
	for k, v := range meta {
		_, err = dep.DBClient().Metadata.Create().
			SetFileID(fi.ID).
			SetName(k).
			SetValue(v).
			SetIsPublic(true).
			Save(ctx)
		require.NoError(t, err)
	}
	return fi
}

func TestMediaTimelineAndMapPointsIsolationAndClustering(t *testing.T) {
	dep, userA, userB := setupM6Fixture(t)
	ctxA := m6UserCtx(dep, userA)
	ctxB := m6UserCtx(dep, userB)
	fc := dep.FileClient()

	rootA, err := fc.CreateFolder(ctxA, nil, &inventory.CreateFolderParameters{Owner: userA.ID, Name: inventory.RootFolderName})
	require.NoError(t, err)
	tripsA, err := fc.CreateFolder(ctxA, rootA, &inventory.CreateFolderParameters{Owner: userA.ID, Name: "Trips"})
	require.NoError(t, err)

	rootB, err := fc.CreateFolder(ctxB, nil, &inventory.CreateFolderParameters{Owner: userB.ID, Name: inventory.RootFolderName})
	require.NoError(t, err)

	// User A photos across 2026-08 (EXIF taken_at) and 2026-05 (UpdatedAt fallback) + non-image + Trash
	createTestMediaPhoto(t, ctxA, dep, userA, tripsA, "kyoto1.jpg", time.Date(2026, 9, 1, 0, 0, 0, 0, time.UTC), map[string]string{
		"exif:taken_at":     "2026-08-14T10:20:00Z",
		"exif:latitude":     "35.0116",
		"exif:longitude":    "135.7681",
		"exif:camera_model": "FUJIFILM X-T5",
	})
	createTestMediaPhoto(t, ctxA, dep, userA, tripsA, "kyoto2.jpg", time.Date(2026, 9, 2, 0, 0, 0, 0, time.UTC), map[string]string{
		"exif:taken_at":  "2026-08-15T12:00:00Z",
		"exif:latitude":  "35.0120",
		"exif:longitude": "135.7685",
	})
	createTestMediaPhoto(t, ctxA, dep, userA, rootA, "paris.png", time.Date(2026, 5, 10, 8, 0, 0, 0, time.UTC), map[string]string{
		"exif:latitude":  "48.8566",
		"exif:longitude": "2.3522",
	})
	// Non-image note & trashed photo must never appear in timeline or map.
	createTestMediaPhoto(t, ctxA, dep, userA, rootA, "notes.md", time.Date(2026, 8, 1, 0, 0, 0, 0, time.UTC), nil)
	trashedPhoto := createTestMediaPhoto(t, ctxA, dep, userA, rootA, "deleted.jpg", time.Date(2026, 10, 1, 0, 0, 0, 0, time.UTC), map[string]string{
		"exif:taken_at":  "2026-10-01T00:00:00Z",
		"exif:latitude":  "37.7749",
		"exif:longitude": "-122.4194",
	})
	_, err = CLIRm(ctxA, "/deleted.jpg", false)
	require.NoError(t, err)
	_ = trashedPhoto

	// User B GPS photo must stay completely isolated.
	createTestMediaPhoto(t, ctxB, dep, userB, rootB, "userb.jpg", time.Date(2026, 8, 20, 0, 0, 0, 0, time.UTC), map[string]string{
		"exif:taken_at":  "2026-08-20T09:00:00Z",
		"exif:latitude":  "40.7128",
		"exif:longitude": "-74.0060",
	})

	// 1. Global timeline for User A
	tlA, err := GetMediaTimeline(ctxA, &MediaTimelineInput{})
	require.NoError(t, err)
	require.Equal(t, 3, tlA.TotalPhotos)
	require.Len(t, tlA.Months, 2)
	require.Equal(t, "2026-08", tlA.Months[0].YM)
	require.Equal(t, 2, tlA.Months[0].Count)
	require.Equal(t, "kyoto2.jpg", tlA.Months[0].AnchorFileName)
	require.Equal(t, "2026-05", tlA.Months[1].YM)
	require.Equal(t, 1, tlA.Months[1].Count)

	// 2. Folder-scoped non-recursive timeline (/Trips)
	recFalse := false
	tlTrips, err := GetMediaTimeline(ctxA, &MediaTimelineInput{Path: "cloudreve://my/Trips", Recursive: &recFalse})
	require.NoError(t, err)
	require.Equal(t, 2, tlTrips.TotalPhotos)
	require.Len(t, tlTrips.Months, 1)
	require.Equal(t, "2026-08", tlTrips.Months[0].YM)

	// 3. Map points & zoom clustering for User A
	mapLowZoom, err := GetMediaMapPoints(ctxA, &MediaMapPointsInput{Zoom: 3})
	require.NoError(t, err)
	require.Equal(t, 3, mapLowZoom.TotalPoints)
	require.Len(t, mapLowZoom.Points, 3)
	// At zoom 3, Kyoto1 + Kyoto2 merge into one cluster and Paris is separate -> 2 clusters.
	require.Len(t, mapLowZoom.Clusters, 2)

	mapHighZoom, err := GetMediaMapPoints(ctxA, &MediaMapPointsInput{Zoom: 18})
	require.NoError(t, err)
	require.Len(t, mapHighZoom.Clusters, 3)

	// 4. User B sees only User B's photo
	tlB, err := GetMediaTimeline(ctxB, &MediaTimelineInput{})
	require.NoError(t, err)
	require.Equal(t, 1, tlB.TotalPhotos)
	mapB, err := GetMediaMapPoints(ctxB, &MediaMapPointsInput{Zoom: 4})
	require.NoError(t, err)
	require.Equal(t, 1, mapB.TotalPoints)
	require.Equal(t, "userb.jpg", mapB.Points[0].FileName)
}

func TestIntelligenceDefaultOffMaskingAuditAndAIConnector(t *testing.T) {
	dep, userA, userB := setupM6Fixture(t)
	ctxA := m6UserCtx(dep, userA)
	ctxB := m6UserCtx(dep, userB)
	fc := dep.FileClient()

	rootA, err := fc.CreateFolder(ctxA, nil, &inventory.CreateFolderParameters{Owner: userA.ID, Name: inventory.RootFolderName})
	require.NoError(t, err)
	require.NotNil(t, rootA)

	uploadRes := uploadTestMarkdown(
		t,
		ctxA,
		dep,
		"/Docs/architecture.md",
		"# PageNest Drive\nPageNest Drive stores notes locally and indexes Markdown with SQLite FTS5.",
	)

	// 1. Default-off checks
	require.False(t, IsAIAssistantEnabled(ctxA))
	statusOff, err := GetIntelligenceRuntimeStatus(ctxA)
	require.NoError(t, err)
	require.False(t, statusOff.AIAssistantEnabled)
	require.True(t, statusOff.AIAssistantAvailable)
	require.False(t, statusOff.OCREnabled)

	_, err = SummarizeDocument(ctxA, &AISummarizeInput{FileID: uploadRes.File.ID})
	require.Error(t, err)
	var appErr serializer.AppError
	require.ErrorAs(t, err, &appErr)
	require.Equal(t, serializer.CodeFeatureNotEnabled, appErr.Code)

	// 2. Mock OpenAI-Compatible endpoint
	var aiCalls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		aiCalls.Add(1)
		require.Equal(t, "Bearer sk-live-secret-9876", r.Header.Get("Authorization"))
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/v1/models":
			_, _ = w.Write([]byte(`{"data":[{"id":"gpt-4o-mini"}]}`))
		case "/v1/chat/completions":
			var req struct {
				Messages []struct {
					Role    string `json:"role"`
					Content string `json:"content"`
				} `json:"messages"`
			}
			require.NoError(t, json.NewDecoder(r.Body).Decode(&req))
			lastMsg := req.Messages[len(req.Messages)-1].Content
			var reply string
			switch {
			case strings.Contains(lastMsg, "JSON array"):
				reply = `["PageNest", "Markdown", "SQLite"]`
			case strings.Contains(lastMsg, "summarize"):
				reply = "Overview: PageNest Drive indexes Markdown notes with FTS5."
			default:
				reply = "It uses SQLite FTS5 for Markdown indexing."
			}
			respBytes, _ := json.Marshal(map[string]any{
				"model": "gpt-4o-mini",
				"choices": []map[string]any{
					{"message": map[string]string{"content": reply}},
				},
			})
			_, _ = w.Write(respBytes)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	// 3. Admin enables AI & OCR config; secrets must be masked & redacted from GetSetting
	boolTrue := true
	baseURL := srv.URL + "/v1"
	apiKey := "sk-live-secret-9876"
	model := "gpt-4o-mini"
	timeout := 15
	ocrEndpoint := "https://ocr.example.invalid/parse"
	ocrToken := "ocr-secret-4321"
	cfgRes, err := UpdateAdminIntelligenceConfig(ctxA, &UpdateAdminIntelligenceConfigInput{
		AIEnabled:             &boolTrue,
		AIBaseURL:             &baseURL,
		AIAPIKey:              &apiKey,
		AIModel:               &model,
		AITimeoutSec:          &timeout,
		AIAllowPrivateNetwork: &boolTrue,
		OCREnabled:            &boolTrue,
		OCREndpoint:           &ocrEndpoint,
		OCRToken:              &ocrToken,
	})
	require.NoError(t, err)
	require.True(t, cfgRes.AIEnabled)
	require.True(t, cfgRes.HasAIAPIKey)
	require.Equal(t, "••••9876", cfgRes.AIAPIKeyPreview)
	require.True(t, cfgRes.HasOCRToken)
	require.Equal(t, "••••4321", cfgRes.OCRTokenPreview)

	// Re-updating model without API key preserves the stored secret.
	emptyKey := ""
	cfgRes2, err := UpdateAdminIntelligenceConfig(ctxA, &UpdateAdminIntelligenceConfigInput{
		AIAPIKey: &emptyKey,
	})
	require.NoError(t, err)
	require.True(t, cfgRes2.HasAIAPIKey)
	require.Equal(t, "••••9876", cfgRes2.AIAPIKeyPreview)

	// Generic admin GetSetting must NOT expose ext_ai_api_key or ext_ocr_token.
	gin.SetMode(gin.TestMode)
	r := gin.New()
	r.ContextWithFallback = true
	var gotSettings map[string]string
	var getErr error
	r.POST("/test-settings", func(gc *gin.Context) {
		util.WithValue(gc, dependency.DepCtx{}, dep)
		util.WithValue(gc, inventory.UserCtx{}, userA)
		getSvc := adminsvc.GetSettingService{Keys: []string{SettingAIModel, SettingAIAPIKey, SettingOCRToken}}
		gotSettings, getErr = getSvc.GetSetting(gc)
	})
	r.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodPost, "/test-settings", nil))
	require.NoError(t, getErr)
	require.Equal(t, "gpt-4o-mini", gotSettings[SettingAIModel])
	require.Empty(t, gotSettings[SettingAIAPIKey])
	require.Empty(t, gotSettings[SettingOCRToken])

	// Audit log recorded config update
	require.NoError(t, dep.AuditRecorder().Flush(ctxA))
	audits, err := ListAuditLogs(ctxA, &AuditLogFilterInput{Category: "admin", Action: "admin.intelligence_config"})
	require.NoError(t, err)
	require.NotEmpty(t, audits.Items)

	// 4. Runtime status now reports enabled
	require.True(t, IsAIAssistantEnabled(ctxA))
	statusOn, err := GetIntelligenceRuntimeStatus(ctxA)
	require.NoError(t, err)
	require.True(t, statusOn.AIAssistantEnabled)
	require.Equal(t, "gpt-4o-mini", statusOn.Model)

	// 5. Connectivity test
	testRes, err := TestAdminIntelligenceConfig(ctxA, &TestAdminIntelligenceInput{Target: "ai"})
	require.NoError(t, err)
	require.True(t, testRes.OK)

	// 6. Summarize, Tag Suggestions, and Single-Doc Ask
	sumRes, err := SummarizeDocument(ctxA, &AISummarizeInput{FileID: uploadRes.File.ID, Language: "en-US"})
	require.NoError(t, err)
	require.Contains(t, sumRes.Summary, "PageNest Drive")

	tagRes, err := SuggestDocumentTags(ctxA, &AITagsInput{FileID: uploadRes.File.ID, MaxTags: 4})
	require.NoError(t, err)
	require.Equal(t, []string{"PageNest", "Markdown", "SQLite"}, tagRes.Tags)

	askRes, err := AskDocument(ctxA, &AIAskInput{
		FileID:   uploadRes.File.ID,
		Question: "What search engine does it use?",
	})
	require.NoError(t, err)
	require.Contains(t, askRes.Answer, "SQLite FTS5")
	require.GreaterOrEqual(t, int(aiCalls.Load()), 4)

	// 7. User B cannot access User A's document via AI endpoints.
	_, err = SummarizeDocument(ctxB, &AISummarizeInput{FileID: uploadRes.File.ID})
	require.Error(t, err)

	// 8. Video progress roundtrip on reading_progress table
	pos := 142.5
	dur := 300.0
	vidSaved, err := UpsertReadingProgress(ctxA, &UpsertReadingProgressInput{
		FileID:      hashid.EncodeFileID(dep.HashIDEncoder(), 999),
		FileName:    "demo.mp4",
		Kind:        "video",
		Percent:     48,
		PositionSec: &pos,
		DurationSec: &dur,
		UpdatedAt:   5000,
	})
	require.NoError(t, err)
	require.Equal(t, "video", vidSaved.Kind)
	require.NotNil(t, vidSaved.PositionSec)
	require.InDelta(t, 142.5, *vidSaved.PositionSec, 0.01)
	require.NotNil(t, vidSaved.DurationSec)
	require.InDelta(t, 300.0, *vidSaved.DurationSec, 0.01)
}
