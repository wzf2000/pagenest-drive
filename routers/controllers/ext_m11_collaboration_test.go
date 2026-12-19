package controllers_test

import (
	"bytes"
	"context"
	"encoding/json"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"github.com/wzf2000/pagenest-drive/application/dependency"
	"github.com/wzf2000/pagenest-drive/ent"
	"github.com/wzf2000/pagenest-drive/inventory"
	"github.com/wzf2000/pagenest-drive/inventory/types"
	"github.com/wzf2000/pagenest-drive/middleware"
	"github.com/wzf2000/pagenest-drive/pkg/hashid"
	"github.com/wzf2000/pagenest-drive/pkg/logging"
	"github.com/wzf2000/pagenest-drive/pkg/pat"
	"github.com/wzf2000/pagenest-drive/pkg/serializer"
	"github.com/wzf2000/pagenest-drive/routers/controllers"
	"github.com/wzf2000/pagenest-drive/service/ext"
)

func uploadMultipartFile(t *testing.T, r http.Handler, url, fieldPath, filename, content string) *httptest.ResponseRecorder {
	t.Helper()
	var buf bytes.Buffer
	mw := multipart.NewWriter(&buf)
	require.NoError(t, mw.WriteField("path", fieldPath))
	fw, err := mw.CreateFormFile("file", filename)
	require.NoError(t, err)
	_, err = fw.Write([]byte(content))
	require.NoError(t, err)
	require.NoError(t, mw.Close())

	req := httptest.NewRequest(http.MethodPost, url, &buf)
	req.Header.Set("Content-Type", mw.FormDataContentType())
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	return w
}

func TestHTTP_M11CommentsActivitiesAndShareReviewEndToEnd(t *testing.T) {
	dep, r, actorMu, actorPtr, owner, viewer, editor, outsider, policy, _, calls, callsMu := setupM3CControllerFixture(t)
	ctx := context.Background()
	logger := logging.NewConsoleLogger(logging.LevelError)
	require.NoError(t, inventory.EnsureCollaborationSchemaExtensions(ctx, logger, dep.DBClient()))
	require.NoError(t, inventory.EnsureVaultSchemaExtensions(ctx, logger, dep.DBClient()))

	// Mount M11 routes on fixture router.
	optAuth := r.Group("/api/ext/v1", middleware.CacheControl())
	optAuth.GET("shares/:id/review", controllers.EXTGetPublicShareReview)
	optAuth.POST("shares/:id/comments", controllers.EXTCreatePublicShareComment)
	optAuth.POST("shares/:id/picks", controllers.EXTUpsertPublicSharePick)
	optAuth.DELETE("shares/:id/picks", controllers.EXTDeletePublicSharePick)

	extAuth := r.Group("/api/ext/v1", middleware.CacheControl(), middleware.LoginRequired())
	extAuth.GET("files/:id/comments", controllers.EXTListFileComments)
	extAuth.POST("files/:id/comments", controllers.EXTCreateFileComment)
	extAuth.PATCH("files/:id/comments/:comment_id/resolve", controllers.EXTResolveFileComment)
	extAuth.DELETE("files/:id/comments/:comment_id", controllers.EXTDeleteFileComment)
	extAuth.GET("spaces/:id/activities", controllers.EXTListSpaceActivities)
	extAuth.GET("shares/:id/picks/summary", controllers.EXTGetSharePicksSummary)

	setActor := func(u *ent.User) {
		actorMu.Lock()
		*actorPtr = u
		actorMu.Unlock()
	}

	// Register a webhook listening for share.commented.
	_, err := dep.WebhookClient().Create(ctx, &inventory.CreateWebhookParams{
		Name:       "Review Hook",
		URL:        "https://hooks.example.test/review",
		Secret:     "whsec_test_secret",
		Events:     []string{inventory.WebhookEventShareCommented},
		Enabled:    true,
		MaxRetries: 1,
	})
	require.NoError(t, err)

	// 1. Create a Shared Space, add editor & viewer, create folder, upload, rename, and delete.
	setActor(owner)
	wSpace := doJSONRequest(r, http.MethodPost, "/api/ext/v1/spaces", map[string]any{
		"name": "Editorial Shoot",
		"slug": "editorial-shoot",
	})
	code, sp := decodeAPIResp[ext.SpaceDTO](t, wSpace)
	require.Equal(t, 0, code)

	wAddEditor := doJSONRequest(r, http.MethodPost, "/api/ext/v1/spaces/"+sp.ID+"/members", map[string]any{
		"email": editor.Email,
		"role":  "editor",
	})
	code, _ = decodeAPIResp[ext.SpaceMemberDTO](t, wAddEditor)
	require.Equal(t, 0, code)

	wAddViewer := doJSONRequest(r, http.MethodPost, "/api/ext/v1/spaces/"+sp.ID+"/members", map[string]any{
		"email": viewer.Email,
		"role":  "viewer",
	})
	code, _ = decodeAPIResp[ext.SpaceMemberDTO](t, wAddViewer)
	require.Equal(t, 0, code)

	wFolder := doJSONRequest(r, http.MethodPost, "/api/ext/v1/spaces/"+sp.ID+"/folders", map[string]any{
		"path": "/",
		"name": "Cuts",
	})
	code, _ = decodeAPIResp[ext.SpaceFileDTO](t, wFolder)
	require.Equal(t, 0, code)

	wUpload := uploadMultipartFile(t, r, "/api/ext/v1/spaces/"+sp.ID+"/upload", "/Cuts", "trailer.txt", "scene 1")
	code, uploaded := decodeAPIResp[ext.SpaceFileDTO](t, wUpload)
	require.Equal(t, 0, code)

	setActor(editor)
	wRename := doJSONRequest(r, http.MethodPatch, "/api/ext/v1/spaces/"+sp.ID+"/files/"+uploaded.ID, map[string]any{
		"new_name": "trailer-v2.txt",
	})
	code, renamed := decodeAPIResp[ext.SpaceFileDTO](t, wRename)
	require.Equal(t, 0, code)

	// 2. Threaded comments on the shared space file with video timestamp & image anchor validation.
	setActor(viewer)
	ts := 83.5
	wCmt := doJSONRequest(r, http.MethodPost, "/api/ext/v1/files/"+renamed.ID+"/comments", map[string]any{
		"body":          "Great pacing right here",
		"timestamp_sec": ts,
	})
	code, rootCmt := decodeAPIResp[ext.FileCommentDTO](t, wCmt)
	require.Equal(t, 0, code)
	require.NotNil(t, rootCmt.TimestampSec)
	require.Equal(t, 83.5, *rootCmt.TimestampSec)

	// Invalid partial image anchor fails closed.
	wBadAnchor := doJSONRequest(r, http.MethodPost, "/api/ext/v1/files/"+renamed.ID+"/comments", map[string]any{
		"body":     "Bad anchor",
		"anchor_x": 0.4,
	})
	code, _ = decodeAPIResp[any](t, wBadAnchor)
	require.Equal(t, serializer.CodeParamErr, code)

	// Reply by editor.
	setActor(editor)
	wReply := doJSONRequest(r, http.MethodPost, "/api/ext/v1/files/"+renamed.ID+"/comments", map[string]any{
		"parent_id": rootCmt.ID,
		"body":      "Agreed, locking this cut.",
	})
	code, replyCmt := decodeAPIResp[ext.FileCommentDTO](t, wReply)
	require.Equal(t, 0, code)
	require.Equal(t, rootCmt.ID, replyCmt.ParentID)

	// Outsider cannot read or write comments or space activities.
	setActor(outsider)
	wOutsiderCmt := doJSONRequest(r, http.MethodGet, "/api/ext/v1/files/"+renamed.ID+"/comments", nil)
	code, _ = decodeAPIResp[any](t, wOutsiderCmt)
	require.Equal(t, serializer.CodeNoPermissionErr, code)

	wOutsiderAct := doJSONRequest(r, http.MethodGet, "/api/ext/v1/spaces/"+sp.ID+"/activities", nil)
	code, _ = decodeAPIResp[any](t, wOutsiderAct)
	require.Equal(t, serializer.CodeNoPermissionErr, code)

	// Viewer cannot delete editor's reply, but owner/manager can resolve & delete.
	setActor(viewer)
	wBadDel := doJSONRequest(r, http.MethodDelete, "/api/ext/v1/files/"+renamed.ID+"/comments/"+replyCmt.ID, nil)
	code, _ = decodeAPIResp[any](t, wBadDel)
	require.Equal(t, serializer.CodeNoPermissionErr, code)

	// Owner resolves thread, checks include_resolved=false filtering, then reopens.
	setActor(owner)
	wResolve := doJSONRequest(r, http.MethodPatch, "/api/ext/v1/files/"+renamed.ID+"/comments/"+rootCmt.ID+"/resolve", map[string]any{
		"resolved": true,
	})
	code, resolvedCmt := decodeAPIResp[ext.FileCommentDTO](t, wResolve)
	require.Equal(t, 0, code)
	require.True(t, resolvedCmt.Resolved)

	wFiltered := doJSONRequest(r, http.MethodGet, "/api/ext/v1/files/"+renamed.ID+"/comments?include_resolved=false", nil)
	code, filteredList := decodeAPIResp[ext.FileCommentsResponse](t, wFiltered)
	require.Equal(t, 0, code)
	require.Empty(t, filteredList.Items)
	require.Equal(t, 0, filteredList.UnresolvedCount)
	require.Equal(t, 2, filteredList.TotalCount)

	wAll := doJSONRequest(r, http.MethodGet, "/api/ext/v1/files/"+renamed.ID+"/comments?include_resolved=true", nil)
	code, allList := decodeAPIResp[ext.FileCommentsResponse](t, wAll)
	require.Equal(t, 0, code)
	require.Len(t, allList.Items, 1)
	require.Len(t, allList.Items[0].Replies, 1)

	// Check space activities recorded upload, folder_create, rename, member_change, comment.
	wActs := doJSONRequest(r, http.MethodGet, "/api/ext/v1/spaces/"+sp.ID+"/activities?page=1&page_size=50", nil)
	code, actsResp := decodeAPIResp[ext.SpaceActivitiesResponse](t, wActs)
	require.Equal(t, 0, code)
	seenActions := map[string]bool{}
	for _, a := range actsResp.Items {
		seenActions[a.Action] = true
	}
	require.True(t, seenActions[inventory.SpaceActivityMemberChange])
	require.True(t, seenActions[inventory.SpaceActivityFolderCreate])
	require.True(t, seenActions[inventory.SpaceActivityUpload])
	require.True(t, seenActions[inventory.SpaceActivityRename])
	require.True(t, seenActions[inventory.SpaceActivityComment])

	// Action filter works cleanly.
	wOnlyCmt := doJSONRequest(r, http.MethodGet, "/api/ext/v1/spaces/"+sp.ID+"/activities?action=comment", nil)
	code, onlyCmt := decodeAPIResp[ext.SpaceActivitiesResponse](t, wOnlyCmt)
	require.Equal(t, 0, code)
	require.Len(t, onlyCmt.Items, 2)

	// 3. Vault item IDs cannot be commented on.
	wVaultReject := doJSONRequest(r, http.MethodPost, "/api/ext/v1/files/00000000-0000-4000-8000-000000000001/comments", map[string]any{
		"body": "should fail",
	})
	code, _ = decodeAPIResp[any](t, wVaultReject)
	require.Equal(t, serializer.CodeNotFound, code)

	// 4. Personal file PAT path_prefix boundary.
	ownerRoot, err := dep.FileClient().Root(ctx, owner)
	if ent.IsNotFound(err) {
		ownerRoot, err = dep.FileClient().CreateFolder(ctx, nil, &inventory.CreateFolderParameters{
			Owner: owner.ID,
			Name:  inventory.RootFolderName,
		})
	}
	require.NoError(t, err)
	privateFolder, err := dep.FileClient().CreateFolder(ctx, ownerRoot, &inventory.CreateFolderParameters{
		Owner: owner.ID,
		Name:  "Private",
	})
	require.NoError(t, err)
	privateFile, _, _, err := dep.FileClient().CreateFile(ctx, privateFolder, &inventory.CreateFileParameters{
		FileType:        types.FileTypeFile,
		Name:            "secret.md",
		StoragePolicyID: policy.ID,
	})
	require.NoError(t, err)
	privateFileHash := hashid.EncodeFileID(dep.HashIDEncoder(), privateFile.ID)

	patCtx := pat.WithContext(
		context.WithValue(context.WithValue(ctx, inventory.UserCtx{}, owner), dependency.DepCtx{}, dep),
		&pat.AuthContext{TokenID: 1, Scopes: map[string]struct{}{pat.ScopeFilesRead: {}, pat.ScopeFilesWrite: {}}, PathPrefix: "/Allowed"},
	)
	_, err = ext.ListFileComments(patCtx, privateFileHash, true, 1, 20)
	require.Error(t, err)
	require.Contains(t, err.Error(), "path_prefix")

	// 5. Share Delivery Review & Picks Mode (default off, password gate, picks idempotency, summary export, webhook).
	portfolioFolder, err := dep.FileClient().CreateFolder(ctx, ownerRoot, &inventory.CreateFolderParameters{
		Owner: owner.ID,
		Name:  "Portfolio",
	})
	require.NoError(t, err)
	photo1, _, _, err := dep.FileClient().CreateFile(ctx, portfolioFolder, &inventory.CreateFileParameters{
		FileType:        types.FileTypeFile,
		Name:            "hero-01.jpg",
		StoragePolicyID: policy.ID,
	})
	require.NoError(t, err)
	photo1Hash := hashid.EncodeFileID(dep.HashIDEncoder(), photo1.ID)

	createdShare, err := dep.ShareClient().Upsert(ctx, &inventory.CreateShareParams{
		OwnerID:  owner.ID,
		FileID:   portfolioFolder.ID,
		Password: "pw123",
		Props:    &types.ShareProps{DeliveryMode: types.ShareDeliveryModeGallery},
	})
	require.NoError(t, err)
	shareHash := hashid.EncodeShareID(dep.HashIDEncoder(), createdShare.ID)

	// Anonymous locked request returns unlocked=false with no leaked data.
	setActor(nil)
	wLocked := doJSONRequest(r, http.MethodGet, "/api/ext/v1/shares/"+shareHash+"/review", nil)
	code, lockedResp := decodeAPIResp[ext.PublicShareReviewResponse](t, wLocked)
	require.Equal(t, 0, code)
	require.False(t, lockedResp.Unlocked)
	require.False(t, lockedResp.AllowReviewComments)
	require.False(t, lockedResp.AllowPicks)

	// Even when unlocked, default off rejects comments and picks.
	wDisabledCmt := doJSONRequest(r, http.MethodPost, "/api/ext/v1/shares/"+shareHash+"/comments", map[string]any{
		"password":   "pw123",
		"guest_name": "Client",
		"body":       "Nice!",
	})
	code, _ = decodeAPIResp[any](t, wDisabledCmt)
	require.Equal(t, serializer.CodeNoPermissionErr, code)

	wDisabledPick := doJSONRequest(r, http.MethodPost, "/api/ext/v1/shares/"+shareHash+"/picks", map[string]any{
		"password":   "pw123",
		"guest_name": "Client",
		"file_id":    photo1Hash,
	})
	code, _ = decodeAPIResp[any](t, wDisabledPick)
	require.Equal(t, serializer.CodeNoPermissionErr, code)

	// Owner enables allow_review_comments and allow_picks via PATCH delivery.
	setActor(owner)
	wPatch := doJSONRequest(r, http.MethodPatch, "/api/ext/v1/shares/"+shareHash+"/delivery", map[string]any{
		"delivery_mode":         "gallery",
		"allow_review_comments": true,
		"allow_picks":           true,
	})
	code, deliveryDTO := decodeAPIResp[map[string]any](t, wPatch)
	require.Equal(t, 0, code)
	require.Equal(t, true, deliveryDTO["allow_review_comments"])
	require.Equal(t, true, deliveryDTO["allow_picks"])

	// Visitor cannot pick a file outside the share subtree.
	setActor(nil)
	wCrossPick := doJSONRequest(r, http.MethodPost, "/api/ext/v1/shares/"+shareHash+"/picks", map[string]any{
		"password":    "pw123",
		"guest_token": "tok_client_a_1234",
		"guest_name":  "Client A",
		"file_id":     privateFileHash,
	})
	code, _ = decodeAPIResp[any](t, wCrossPick)
	require.Equal(t, serializer.CodeNotFound, code)

	// Visitor picks photo1 twice (idempotent update of note).
	wPick1 := doJSONRequest(r, http.MethodPost, "/api/ext/v1/shares/"+shareHash+"/picks", map[string]any{
		"password":    "pw123",
		"guest_token": "tok_client_a_1234",
		"guest_name":  "Client A",
		"file_id":     photo1Hash,
		"note":        "Maybe cover",
	})
	code, pick1Resp := decodeAPIResp[struct {
		PickCount int `json:"pick_count"`
	}](t, wPick1)
	require.Equal(t, 0, code)
	require.Equal(t, 1, pick1Resp.PickCount)

	wPick2 := doJSONRequest(r, http.MethodPost, "/api/ext/v1/shares/"+shareHash+"/picks", map[string]any{
		"password":    "pw123",
		"guest_token": "tok_client_a_1234",
		"guest_name":  "Client A",
		"file_id":     photo1Hash,
		"note":        "Final cover pick",
	})
	code, pick2Resp := decodeAPIResp[struct {
		PickCount int `json:"pick_count"`
	}](t, wPick2)
	require.Equal(t, 0, code)
	require.Equal(t, 1, pick2Resp.PickCount)

	// Visitor posts review comment -> triggers share.commented webhook.
	wShareCmt := doJSONRequest(r, http.MethodPost, "/api/ext/v1/shares/"+shareHash+"/comments", map[string]any{
		"password":    "pw123",
		"guest_token": "tok_client_a_1234",
		"guest_name":  "Client A",
		"file_id":     photo1Hash,
		"body":        "Warm color grading looks wonderful!",
	})
	code, shareCmtDTO := decodeAPIResp[ext.FileCommentDTO](t, wShareCmt)
	require.Equal(t, 0, code)
	require.True(t, shareCmtDTO.IsGuest)
	require.Equal(t, "Client A", shareCmtDTO.GuestName)

	// Wait briefly for async webhook delivery.
	deadline := time.Now().Add(3 * time.Second)
	var sawCommentHook bool
	for time.Now().Before(deadline) {
		callsMu.Lock()
		for _, c := range *calls {
			if c.Event == inventory.WebhookEventShareCommented {
				sawCommentHook = true
			}
		}
		callsMu.Unlock()
		if sawCommentHook {
			break
		}
		time.Sleep(25 * time.Millisecond)
	}
	require.True(t, sawCommentHook, "expected share.commented webhook delivery")

	// Owner views picks summary in JSON, TXT, and CSV.
	setActor(owner)
	wSum := doJSONRequest(r, http.MethodGet, "/api/ext/v1/shares/"+shareHash+"/picks/summary", nil)
	code, sum := decodeAPIResp[ext.SharePicksSummaryResponse](t, wSum)
	require.Equal(t, 0, code)
	require.Equal(t, 1, sum.TotalPicks)
	require.Equal(t, 1, sum.UniqueGuests)
	require.Len(t, sum.Items, 1)
	require.Equal(t, "hero-01.jpg", sum.Items[0].FileName)
	require.Equal(t, "Final cover pick", sum.Items[0].Voters[0].Note)

	wTxt := doJSONRequest(r, http.MethodGet, "/api/ext/v1/shares/"+shareHash+"/picks/summary?format=txt", nil)
	require.Equal(t, http.StatusOK, wTxt.Code)
	require.Equal(t, "hero-01.jpg", strings.TrimSpace(wTxt.Body.String()))

	wCsv := doJSONRequest(r, http.MethodGet, "/api/ext/v1/shares/"+shareHash+"/picks/summary?format=csv", nil)
	require.Equal(t, http.StatusOK, wCsv.Code)
	require.Contains(t, wCsv.Body.String(), "hero-01.jpg,1,Client A,Final cover pick")

	// Outsider cannot read picks summary.
	setActor(outsider)
	wOutSum := doJSONRequest(r, http.MethodGet, "/api/ext/v1/shares/"+shareHash+"/picks/summary", nil)
	code, _ = decodeAPIResp[any](t, wOutSum)
	require.Equal(t, serializer.CodeNoPermissionErr, code)

	// Visitor unpicks photo1 and confirms count returns to 0.
	setActor(nil)
	wDelPick := doJSONRequest(r, http.MethodDelete, "/api/ext/v1/shares/"+shareHash+"/picks?password=pw123&file_id="+photo1Hash+"&guest_token=tok_client_a_1234", nil)
	code, delPickResp := decodeAPIResp[struct {
		PickCount int `json:"pick_count"`
	}](t, wDelPick)
	require.Equal(t, 0, code)
	require.Equal(t, 0, delPickResp.PickCount)

	// Rate limit kicks in after 6 comments per IP/share window.
	lastCode := 0
	lastHTTP := 0
	for i := 0; i < 8; i++ {
		wRL := doJSONRequest(r, http.MethodPost, "/api/ext/v1/shares/"+shareHash+"/comments", map[string]any{
			"password":   "pw123",
			"guest_name": "Flood Guest",
			"body":       "msg",
		})
		lastHTTP = wRL.Code
		var env struct {
			Code int `json:"code"`
		}
		require.NoError(t, json.Unmarshal(wRL.Body.Bytes(), &env))
		lastCode = env.Code
		if lastCode == ext.CodeTooManyRequests {
			break
		}
	}
	require.Equal(t, http.StatusTooManyRequests, lastHTTP)
	require.Equal(t, ext.CodeTooManyRequests, lastCode)
}
