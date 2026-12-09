package controllers_test

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"sync"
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
	"github.com/wzf2000/pagenest-drive/pkg/filemanager/fs"
	"github.com/wzf2000/pagenest-drive/pkg/filemanager/lock"
	"github.com/wzf2000/pagenest-drive/pkg/hashid"
	"github.com/wzf2000/pagenest-drive/pkg/logging"
	"github.com/wzf2000/pagenest-drive/pkg/serializer"
	"github.com/wzf2000/pagenest-drive/pkg/setting"
	"github.com/wzf2000/pagenest-drive/pkg/webhook"
	"github.com/wzf2000/pagenest-drive/routers/controllers"
	"github.com/wzf2000/pagenest-drive/service/explorer"
	"github.com/wzf2000/pagenest-drive/service/ext"
	"github.com/wzf2000/pagenest-drive/service/share"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

type recordedEmail struct {
	To    string
	Title string
	Body  string
}

type mockEmailDriver struct {
	mu     sync.Mutex
	emails []recordedEmail
}

func (m *mockEmailDriver) Close() {}
func (m *mockEmailDriver) Send(_ context.Context, to, title, body string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.emails = append(m.emails, recordedEmail{To: to, Title: title, Body: body})
	return nil
}

func (m *mockEmailDriver) Snapshot() []recordedEmail {
	m.mu.Lock()
	defer m.mu.Unlock()
	cp := make([]recordedEmail, len(m.emails))
	copy(cp, m.emails)
	return cp
}

type m3cSettings struct {
	extTestSettings
	smtpHost string
}

func (s m3cSettings) SMTP(context.Context) *setting.SMTP {
	return &setting.SMTP{Host: s.smtpHost}
}

type m3cTestDep struct {
	*extTestDep
	settings *m3cSettings
}

func (d *m3cTestDep) SettingProvider() setting.Provider { return d.settings }
func (d *m3cTestDep) ForkWithLogger(ctx context.Context, _ logging.Logger) context.Context {
	return context.WithValue(ctx, dependency.DepCtx{}, d)
}

func setupM3CControllerFixture(t *testing.T) (
	*m3cTestDep,
	*gin.Engine,
	*sync.RWMutex,
	**ent.User,
	*ent.User,
	*ent.User,
	*ent.User,
	*ent.User,
	*ent.StoragePolicy,
	*mockEmailDriver,
	*[]recordedWebhookCall,
	*sync.Mutex,
) {
	t.Helper()
	gin.SetMode(gin.TestMode)
	ctx := context.Background()
	rawDir := t.TempDir()
	dir, err := filepath.EvalSymlinks(rawDir)
	require.NoError(t, err)
	storageDir := filepath.Join(dir, "uploads")
	require.NoError(t, os.MkdirAll(storageDir, 0o755))

	drv, err := sql.Open("sqlite3", filepath.Join(dir, "m3c.db"))
	require.NoError(t, err)
	drv.DB().SetMaxOpenConns(1)
	client := ent.NewClient(ent.Driver(drv))
	t.Cleanup(func() { _ = client.Close() })
	require.NoError(t, client.Schema.Create(ctx))

	policy, err := client.StoragePolicy.Create().
		SetName("local-m3c").
		SetType(types.PolicyTypeLocal).
		SetDirNameRule(filepath.Join(storageDir, "{uid}")).
		SetFileNameRule("{randomkey8}_{originname}").
		SetSettings(&types.PolicySetting{}).
		Save(ctx)
	require.NoError(t, err)

	memberPerms := &boolset.BooleanSet{}
	boolset.Sets(map[types.GroupPermission]bool{
		types.GroupPermissionShare:           true,
		types.GroupPermissionShareDownload:   true,
		types.GroupPermissionArchiveDownload: true,
	}, memberPerms)
	userGroup, err := client.Group.Create().
		SetName("members").
		SetMaxStorage(1024 * 1024).
		SetPermissions(memberPerms).
		SetSettings(&types.GroupSetting{MaxWalkedFiles: 100, CompressSize: 1024 * 1024}).
		SetStoragePolicyID(policy.ID).
		Save(ctx)
	require.NoError(t, err)

	anonGroup, err := client.Group.Create().
		SetName("anonymous").
		SetPermissions(&boolset.BooleanSet{}).
		SetStoragePolicyID(policy.ID).
		Save(ctx)
	require.NoError(t, err)

	makeUser := func(name string) *ent.User {
		u, err := client.User.Create().
			SetEmail(name + "@example.test").
			SetNick(name).
			SetStatus(user.StatusActive).
			SetGroup(userGroup).
			Save(ctx)
		require.NoError(t, err)
		u.Edges.Group = userGroup
		return u
	}

	owner := makeUser("owner")
	viewer := makeUser("viewer")
	editor := makeUser("editor")
	outsider := makeUser("outsider")

	hasher, err := hashid.New("example-m3c-salt")
	require.NoError(t, err)
	logger := logging.NewConsoleLogger(logging.LevelError)
	kv := cache.NewMemoStore("", logger)

	var calls []recordedWebhookCall
	var callsMu sync.Mutex
	mockHTTP := &http.Client{
		Transport: extRoundTripFunc(func(r *http.Request) (*http.Response, error) {
			b, _ := os.ReadFile("/dev/null")
			if r.Body != nil {
				var buf bytes.Buffer
				_, _ = buf.ReadFrom(r.Body)
				b = buf.Bytes()
			}
			callsMu.Lock()
			calls = append(calls, recordedWebhookCall{
				Event:     r.Header.Get(webhook.EventHeader),
				Delivery:  r.Header.Get(webhook.DeliveryHeader),
				Signature: r.Header.Get(webhook.SignatureHeader),
				Body:      b,
			})
			callsMu.Unlock()
			return &http.Response{
				StatusCode: http.StatusOK,
				Body:       io.NopCloser(bytes.NewBufferString(`{"ok":true}`)),
				Header:     make(http.Header),
			}, nil
		}),
	}

	whClient := inventory.NewWebhookClient(client)
	dispatcher := webhook.NewDispatcher(
		whClient,
		logger,
		webhook.WithWorkerCount(1),
		webhook.WithBaseBackoff(5*time.Millisecond),
		webhook.WithMaxBackoff(15*time.Millisecond),
		webhook.WithHTTPClient(mockHTTP),
		webhook.WithSiteURLProvider(func(context.Context) string { return "https://example.test" }),
	)
	t.Cleanup(func() { dispatcher.Shutdown(context.Background()) })

	mailer := &mockEmailDriver{}
	baseDep := &extTestDep{
		client:     client,
		hasher:     hasher,
		logger:     logger,
		kv:         kv,
		locks:      lock.NewMemLS(hasher, logger),
		dispatcher: dispatcher,
		emailCli:   mailer,
	}
	settings := &m3cSettings{}
	dep := &m3cTestDep{extTestDep: baseDep, settings: settings}

	var actorMu sync.RWMutex
	var currentActor *ent.User

	r := gin.New()
	r.ContextWithFallback = true
	r.Use(func(c *gin.Context) {
		actorMu.RLock()
		actor := currentActor
		actorMu.RUnlock()

		reqCtx := context.WithValue(c.Request.Context(), dependency.DepCtx{}, dep)
		reqCtx = context.WithValue(reqCtx, logging.LoggerCtx{}, logger)
		if actor != nil {
			reqCtx = context.WithValue(reqCtx, inventory.UserCtx{}, actor)
		} else {
			reqCtx = context.WithValue(reqCtx, inventory.UserCtx{}, &ent.User{
				ID: 0,
				Edges: ent.UserEdges{
					Group: anonGroup,
				},
			})
		}
		c.Request = c.Request.WithContext(reqCtx)
		c.Next()
	})

	optAuth := r.Group("/api/ext/v1", middleware.CacheControl())
	optAuth.GET("shares/:id/delivery-public", controllers.EXTGetPublicShareDelivery)

	extAuth := r.Group("/api/ext/v1", middleware.CacheControl(), middleware.LoginRequired())
	{
		extAuth.GET("spaces", controllers.EXTListSpaces)
		extAuth.POST("spaces", controllers.EXTCreateSpace)
		extAuth.GET("spaces/:id", controllers.EXTGetSpace)
		extAuth.PATCH("spaces/:id", controllers.EXTUpdateSpace)
		extAuth.DELETE("spaces/:id", controllers.EXTDeleteSpace)

		extAuth.GET("spaces/:id/members", controllers.EXTListSpaceMembers)
		extAuth.POST("spaces/:id/members", controllers.EXTAddSpaceMember)
		extAuth.PATCH("spaces/:id/members/:userId", controllers.EXTUpdateSpaceMemberRole)
		extAuth.DELETE("spaces/:id/members/:userId", controllers.EXTRemoveSpaceMember)

		extAuth.GET("spaces/:id/files", controllers.EXTListSpaceFiles)
		extAuth.POST("spaces/:id/folders", controllers.EXTCreateSpaceFolder)
		extAuth.POST("spaces/:id/upload", controllers.EXTSpaceUpload)
		extAuth.GET("spaces/:id/download/:fileId", controllers.EXTSpaceDownloadFile)
		extAuth.PATCH("spaces/:id/files/:fileId", controllers.EXTRenameSpaceFile)
		extAuth.DELETE("spaces/:id/files/:fileId", controllers.EXTDeleteSpaceFile)

		extAuth.GET("shares/:id/delivery", controllers.EXTGetShareDelivery)
		extAuth.PATCH("shares/:id/delivery", controllers.EXTUpdateShareDelivery)
		extAuth.GET("shares/:id/analytics", controllers.EXTGetShareAnalytics)
	}

	r.POST("/api/v4/share",
		middleware.LoginRequired(),
		controllers.FromJSON[share.ShareCreateService](share.ShareCreateParamCtx{}),
		controllers.CreateShare,
	)
	r.GET("/api/v4/share/info/:id",
		middleware.HashID(hashid.ShareID),
		controllers.FromQuery[share.ShareInfoService](share.ShareInfoParamCtx{}),
		controllers.GetShare,
	)
	r.POST("/api/v4/file/url",
		middleware.ContextHint(),
		controllers.FromJSON[explorer.FileURLService](explorer.FileURLParameterCtx{}),
		controllers.FileURL,
	)
	r.GET("/api/v4/file/archive/:sessionID/archive.zip", func(c *gin.Context) {
		svc := &explorer.ArchiveService{ID: c.Param("sessionID")}
		if err := svc.DownloadArchived(c); err != nil {
			if !c.Writer.Written() {
				c.JSON(http.StatusOK, serializer.Err(c, err))
			}
			c.Abort()
		}
	})

	return dep, r, &actorMu, &currentActor, owner, viewer, editor, outsider, policy, mailer, &calls, &callsMu
}

func decodeAPIResp[T any](t *testing.T, w *httptest.ResponseRecorder) (int, T) {
	t.Helper()
	var env struct {
		Code int    `json:"code"`
		Msg  string `json:"msg"`
		Data T      `json:"data"`
	}
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &env), "raw body: %s", w.Body.String())
	return env.Code, env.Data
}

func TestSharedSpacesRoleMatrixAndSecurityBoundaries(t *testing.T) {
	dep, r, actorMu, actorPtr, owner, viewer, editor, outsider, policy, _, _, _ := setupM3CControllerFixture(t)
	ctx := context.Background()
	setActor := func(u *ent.User) {
		actorMu.Lock()
		*actorPtr = u
		actorMu.Unlock()
	}

	// Owner creates a shared space with a tight 60-byte quota and restricted extension policy later tested.
	setActor(owner)
	wCreate := doJSONRequest(r, http.MethodPost, "/api/ext/v1/spaces", map[string]any{
		"name":          "Brand Kit",
		"slug":          "brand-kit",
		"description":   "Editorial guidelines & logos",
		"color":         "#355848",
		"storage_quota": 60,
	})
	code, createdSpace := decodeAPIResp[ext.SpaceDTO](t, wCreate)
	require.Equal(t, 0, code)
	require.Equal(t, "manager", createdSpace.Role)

	// Create a personal file owned by owner AND another isolated space to verify strict subtree boundaries.
	ownerRoot, err := dep.FileClient().Root(ctx, owner)
	if ent.IsNotFound(err) {
		ownerRoot, err = dep.FileClient().CreateFolder(ctx, nil, &inventory.CreateFolderParameters{
			Owner: owner.ID,
			Name:  inventory.RootFolderName,
		})
	}
	require.NoError(t, err)
	personalFile, _, _, err := dep.FileClient().CreateFile(ctx, ownerRoot, &inventory.CreateFileParameters{
		FileType:        types.FileTypeFile,
		Name:            "private-secret.txt",
		StoragePolicyID: policy.ID,
		EntityParameters: &inventory.EntityParameters{
			Importing:       true,
			EntityType:      types.EntityTypeVersion,
			Source:          "personal/secret.txt",
			Size:            10,
			StoragePolicyID: policy.ID,
		},
	})
	require.NoError(t, err)
	personalFileHash := hashid.EncodeFileID(dep.HashIDEncoder(), personalFile.ID)

	wOtherSpace := doJSONRequest(r, http.MethodPost, "/api/ext/v1/spaces", map[string]any{
		"name": "Other Vault",
		"slug": "other-vault",
	})
	otherCode, otherSpace := decodeAPIResp[ext.SpaceDTO](t, wOtherSpace)
	require.Equal(t, 0, otherCode)

	// Manager adds viewer & editor by email.
	wAddViewer := doJSONRequest(r, http.MethodPost, "/api/ext/v1/spaces/"+createdSpace.ID+"/members", map[string]any{
		"email": viewer.Email,
		"role":  "viewer",
	})
	cViewer, _ := decodeAPIResp[ext.SpaceMemberDTO](t, wAddViewer)
	require.Equal(t, 0, cViewer)

	wAddEditor := doJSONRequest(r, http.MethodPost, "/api/ext/v1/spaces/"+createdSpace.ID+"/members", map[string]any{
		"email": editor.Email,
		"role":  "editor",
	})
	cEditor, _ := decodeAPIResp[ext.SpaceMemberDTO](t, wAddEditor)
	require.Equal(t, 0, cEditor)

	// Last manager protection via API.
	ownerHash := hashid.EncodeUserID(dep.HashIDEncoder(), owner.ID)
	wDemoteSole := doJSONRequest(r, http.MethodPatch, "/api/ext/v1/spaces/"+createdSpace.ID+"/members/"+ownerHash, map[string]any{
		"role": "editor",
	})
	cDemote, _ := decodeAPIResp[any](t, wDemoteSole)
	require.Equal(t, serializer.CodeConflict, cDemote)

	wRemoveSole := doJSONRequest(r, http.MethodDelete, "/api/ext/v1/spaces/"+createdSpace.ID+"/members/"+ownerHash, nil)
	cRemove, _ := decodeAPIResp[any](t, wRemoveSole)
	require.Equal(t, serializer.CodeConflict, cRemove)

	// Outsider is denied all access to createdSpace.
	setActor(outsider)
	for _, tc := range []struct {
		method string
		path   string
		body   any
	}{
		{http.MethodGet, "/api/ext/v1/spaces/" + createdSpace.ID, nil},
		{http.MethodGet, "/api/ext/v1/spaces/" + createdSpace.ID + "/files", nil},
		{http.MethodPost, "/api/ext/v1/spaces/" + createdSpace.ID + "/folders", map[string]any{"path": "/", "name": "hack"}},
		{http.MethodGet, "/api/ext/v1/spaces/" + createdSpace.ID + "/members", nil},
	} {
		w := doJSONRequest(r, tc.method, tc.path, tc.body)
		c, _ := decodeAPIResp[any](t, w)
		require.Equal(t, serializer.CodeNoPermissionErr, c, "outsider unexpectedly permitted for %s %s", tc.method, tc.path)
	}

	// Viewer cannot mutate space, members, folders, upload, rename, or delete.
	setActor(viewer)
	wListFiles := doJSONRequest(r, http.MethodGet, "/api/ext/v1/spaces/"+createdSpace.ID+"/files?path=/", nil)
	cList, _ := decodeAPIResp[ext.SpaceFilesResponse](t, wListFiles)
	require.Equal(t, 0, cList)

	for _, tc := range []struct {
		method string
		path   string
		body   any
	}{
		{http.MethodPost, "/api/ext/v1/spaces/" + createdSpace.ID + "/folders", map[string]any{"path": "/", "name": "no"}},
		{http.MethodPatch, "/api/ext/v1/spaces/" + createdSpace.ID, map[string]any{"name": "hijacked"}},
		{http.MethodDelete, "/api/ext/v1/spaces/" + createdSpace.ID, nil},
		{http.MethodPost, "/api/ext/v1/spaces/" + createdSpace.ID + "/members", map[string]any{"email": outsider.Email, "role": "viewer"}},
	} {
		w := doJSONRequest(r, tc.method, tc.path, tc.body)
		c, _ := decodeAPIResp[any](t, w)
		require.Equal(t, serializer.CodeNoPermissionErr, c, "viewer allowed write op %s %s", tc.method, tc.path)
	}
	wViewerUpload := doMultipartUpload(r, "/api/ext/v1/spaces/"+createdSpace.ID+"/upload", "file", "v.txt", []byte("hi"), map[string]string{"path": "/"})
	cViewerUp, _ := decodeAPIResp[any](t, wViewerUpload)
	require.Equal(t, serializer.CodeNoPermissionErr, cViewerUp)

	// Editor can create folders, upload, rename, and delete within space, but cannot edit settings or manage members.
	setActor(editor)
	wEditorSettings := doJSONRequest(r, http.MethodPatch, "/api/ext/v1/spaces/"+createdSpace.ID, map[string]any{"name": "nope"})
	cEditorSettings, _ := decodeAPIResp[any](t, wEditorSettings)
	require.Equal(t, serializer.CodeNoPermissionErr, cEditorSettings)

	wMkdir := doJSONRequest(r, http.MethodPost, "/api/ext/v1/spaces/"+createdSpace.ID+"/folders", map[string]any{
		"path": "/",
		"name": "docs",
	})
	cMkdir, _ := decodeAPIResp[ext.SpaceFileDTO](t, wMkdir)
	require.Equal(t, 0, cMkdir)

	// Path traversal attempts must be strictly blocked.
	wTraversalList := doJSONRequest(r, http.MethodGet, "/api/ext/v1/spaces/"+createdSpace.ID+"/files?path=/docs/../../etc", nil)
	cTravList, _ := decodeAPIResp[any](t, wTraversalList)
	require.Equal(t, serializer.CodeParamErr, cTravList)

	wTraversalMkdir := doJSONRequest(r, http.MethodPost, "/api/ext/v1/spaces/"+createdSpace.ID+"/folders", map[string]any{
		"path": "../escape",
		"name": "evil",
	})
	cTravMkdir, _ := decodeAPIResp[any](t, wTraversalMkdir)
	require.Equal(t, serializer.CodeParamErr, cTravMkdir)

	// Upload a 20-byte file and verify deduplication on identical SHA-256 content inside the same space.
	payload := []byte("0123456789abcdefghij")
	wUp1 := doMultipartUpload(r, "/api/ext/v1/spaces/"+createdSpace.ID+"/upload", "file", "a.txt", payload, map[string]string{"path": "/docs"})
	cUp1, fileA := decodeAPIResp[ext.SpaceFileDTO](t, wUp1)
	require.Equal(t, 0, cUp1)
	require.False(t, fileA.Deduplicated)

	wUp2 := doMultipartUpload(r, "/api/ext/v1/spaces/"+createdSpace.ID+"/upload", "file", "b.txt", payload, map[string]string{"path": "/docs"})
	cUp2, fileB := decodeAPIResp[ext.SpaceFileDTO](t, wUp2)
	require.Equal(t, 0, cUp2)
	require.True(t, fileB.Deduplicated)

	// Space quota enforcement (used = 40/60, uploading 30 bytes exceeds 60).
	wQuota := doMultipartUpload(r, "/api/ext/v1/spaces/"+createdSpace.ID+"/upload", "file", "big.txt", bytes.Repeat([]byte("x"), 30), map[string]string{"path": "/"})
	cQuota, _ := decodeAPIResp[any](t, wQuota)
	require.Equal(t, serializer.CodeInsufficientCapacity, cQuota)

	// Cross-space / personal fileId boundary defense (cannot download, rename, or delete personal file via space API).
	for _, tc := range []struct {
		method string
		path   string
		body   any
	}{
		{http.MethodGet, "/api/ext/v1/spaces/" + createdSpace.ID + "/download/" + personalFileHash, nil},
		{http.MethodPatch, "/api/ext/v1/spaces/" + createdSpace.ID + "/files/" + personalFileHash, map[string]any{"new_name": "pwn.txt"}},
		{http.MethodDelete, "/api/ext/v1/spaces/" + createdSpace.ID + "/files/" + personalFileHash, nil},
	} {
		w := doJSONRequest(r, tc.method, tc.path, tc.body)
		c, _ := decodeAPIResp[any](t, w)
		require.Equal(t, serializer.CodeNotFound, c, "cross-boundary op succeeded for %s %s", tc.method, tc.path)
	}
	// Non-member editor trying to mutate another space gets 403, while a member of otherSpace trying to mutate createdSpace's file gets 404.
	wNonMemCross := doJSONRequest(r, http.MethodPatch, "/api/ext/v1/spaces/"+otherSpace.ID+"/files/"+fileA.ID, map[string]any{"new_name": "cross.txt"})
	cNonMemCross, _ := decodeAPIResp[any](t, wNonMemCross)
	require.Equal(t, serializer.CodeNoPermissionErr, cNonMemCross)

	setActor(owner)
	wOwnerCross := doJSONRequest(r, http.MethodPatch, "/api/ext/v1/spaces/"+otherSpace.ID+"/files/"+fileA.ID, map[string]any{"new_name": "cross.txt"})
	cOwnerCross, _ := decodeAPIResp[any](t, wOwnerCross)
	require.Equal(t, serializer.CodeNotFound, cOwnerCross)

	// Viewer can download fileA from space.
	setActor(viewer)
	wDown := httptest.NewRecorder()
	r.ServeHTTP(wDown, httptest.NewRequest(http.MethodGet, "/api/ext/v1/spaces/"+createdSpace.ID+"/download/"+fileA.ID, nil))
	require.Equal(t, http.StatusOK, wDown.Code)
	require.Equal(t, payload, wDown.Body.Bytes())

	// Editor renames and deletes fileB, then manager deletes space cleanly.
	setActor(editor)
	wRename := doJSONRequest(r, http.MethodPatch, "/api/ext/v1/spaces/"+createdSpace.ID+"/files/"+fileB.ID, map[string]any{
		"new_name": "b-renamed.txt",
	})
	cRen, renamedB := decodeAPIResp[ext.SpaceFileDTO](t, wRename)
	require.Equal(t, 0, cRen)
	require.Equal(t, "b-renamed.txt", renamedB.Name)

	wDelFile := doJSONRequest(r, http.MethodDelete, "/api/ext/v1/spaces/"+createdSpace.ID+"/files/"+fileB.ID, nil)
	cDelFile, _ := decodeAPIResp[any](t, wDelFile)
	require.Equal(t, 0, cDelFile)

	// Archived space blocks edits until unarchived by manager.
	setActor(owner)
	wArchive := doJSONRequest(r, http.MethodPatch, "/api/ext/v1/spaces/"+createdSpace.ID, map[string]any{"archived": true})
	cArch, archivedSpace := decodeAPIResp[ext.SpaceDTO](t, wArchive)
	require.Equal(t, 0, cArch)
	require.True(t, archivedSpace.Archived)

	setActor(editor)
	wArchivedWrite := doJSONRequest(r, http.MethodPost, "/api/ext/v1/spaces/"+createdSpace.ID+"/folders", map[string]any{"path": "/", "name": "blocked"})
	cArchW, _ := decodeAPIResp[any](t, wArchivedWrite)
	require.Equal(t, serializer.CodeNoPermissionErr, cArchW)

	setActor(owner)
	wDelSpace := doJSONRequest(r, http.MethodDelete, "/api/ext/v1/spaces/"+createdSpace.ID, nil)
	cDelSpace, _ := decodeAPIResp[any](t, wDelSpace)
	require.Equal(t, 0, cDelSpace)
}

func TestShareDeliveryV2BurnConcurrencyAnalyticsAndNotifications(t *testing.T) {
	dep, r, actorMu, actorPtr, owner, viewer, _, _, policy, mailer, calls, callsMu := setupM3CControllerFixture(t)
	ctx := context.Background()
	setActor := func(u *ent.User) {
		actorMu.Lock()
		*actorPtr = u
		actorMu.Unlock()
	}

	// Register a webhook for share.downloaded event.
	_, err := inventory.NewWebhookClient(dep.client).Create(ctx, &inventory.CreateWebhookParams{
		Name:   "Share Hook",
		URL:    "https://hooks.example.test/share",
		Secret: "hook-secret-1234",
		Events: []string{inventory.WebhookEventShareDownloaded},
		Enabled: true,
	})
	require.NoError(t, err)

	// Prepare a real backed file for owner.
	ownerRoot, err := dep.FileClient().CreateFolder(ctx, nil, &inventory.CreateFolderParameters{
		Owner: owner.ID,
		Name:  inventory.RootFolderName,
	})
	require.NoError(t, err)

	srcFilePath := filepath.Join(t.TempDir(), "article.md")
	articleBytes := []byte("# Editorial Essay\n\nContent for reading mode.")
	require.NoError(t, os.WriteFile(srcFilePath, articleBytes, 0o600))
	sum := sha256.Sum256(articleBytes)

	sharedFile, _, _, err := dep.FileClient().CreateFile(ctx, ownerRoot, &inventory.CreateFileParameters{
		FileType:        types.FileTypeFile,
		Name:            "article.md",
		StoragePolicyID: policy.ID,
		EntityParameters: &inventory.EntityParameters{
			Importing:       true,
			EntityType:      types.EntityTypeVersion,
			Source:          srcFilePath,
			Size:            int64(len(articleBytes)),
			ContentSHA256:   hex.EncodeToString(sum[:]),
			StoragePolicyID: policy.ID,
		},
	})
	require.NoError(t, err)
	_ = sharedFile

	// Create password-free share with initial delivery settings.
	setActor(owner)
	wShare := doJSONRequest(r, http.MethodPost, "/api/v4/share", map[string]any{
		"uri":        "cloudreve://my/article.md",
		"share_view": true,
		"delivery": map[string]any{
			"delivery_mode":      "reading",
			"watermark_enabled":  true,
			"watermark_text":     "{viewer} · {share_id}",
			"burn_after_reading": true,
			"notify_on_download": true,
		},
	})
	cShare, shareURL := decodeAPIResp[string](t, wShare)
	require.Equal(t, 0, cShare)
	parsedURL, err := url.Parse(shareURL)
	require.NoError(t, err)
	parts := bytes.Split([]byte(parsedURL.Path), []byte("/"))
	shareID := string(parts[len(parts)-1])

	// Non-owner cannot read or modify delivery or analytics.
	setActor(viewer)
	wUnauthDel := doJSONRequest(r, http.MethodGet, "/api/ext/v1/shares/"+shareID+"/delivery", nil)
	cUnauthDel, _ := decodeAPIResp[any](t, wUnauthDel)
	require.Equal(t, serializer.CodeNoPermissionErr, cUnauthDel)

	wUnauthAnalytics := doJSONRequest(r, http.MethodGet, "/api/ext/v1/shares/"+shareID+"/analytics", nil)
	cUnauthAna, _ := decodeAPIResp[any](t, wUnauthAnalytics)
	require.Equal(t, serializer.CodeNoPermissionErr, cUnauthAna)

	// Public share info records view and exposes safe delivery context (watermark rendered).
	wInfo := doJSONRequest(r, http.MethodGet, "/api/v4/share/info/"+shareID+"?count_views=true", nil)
	cInfo, shareInfo := decodeAPIResp[explorer.Share](t, wInfo)
	require.Equal(t, 0, cInfo)
	require.NotNil(t, shareInfo.Delivery)
	require.Equal(t, "reading", shareInfo.Delivery.DeliveryMode)
	require.True(t, shareInfo.Delivery.WatermarkEnabled)
	require.True(t, shareInfo.Delivery.BurnAfterReading)
	require.Contains(t, shareInfo.Delivery.RenderedWatermark, "viewer · "+shareID)
	require.Nil(t, shareInfo.EXTDelivery)

	// Preview URL does NOT burn the share, and records preview event.
	shareFileURI := "cloudreve://" + shareID + "@share/article.md"
	wPreview := doJSONRequest(r, http.MethodPost, "/api/v4/file/url", map[string]any{
		"uris":     []string{shareFileURI},
		"download": false,
	})
	cPrev, prevResp := decodeAPIResp[explorer.FileURLResponse](t, wPreview)
	require.Equal(t, 0, cPrev)
	require.Len(t, prevResp.Urls, 1)

	// Share is still valid after preview; now enable SMTP host and run 6 concurrent downloads -> only 1 wins!
	dep.settings.smtpHost = "smtp.example.test"
	const dlConcurrency = 6
	type dlAttempt struct {
		code int
		body string
	}
	start := make(chan struct{})
	dlResults := make(chan dlAttempt, dlConcurrency)
	for range dlConcurrency {
		go func() {
			<-start
			w := doJSONRequest(r, http.MethodPost, "/api/v4/file/url", map[string]any{
				"uris":     []string{shareFileURI},
				"download": true,
			})
			c, _ := decodeAPIResp[explorer.FileURLResponse](t, w)
			dlResults <- dlAttempt{code: c, body: w.Body.String()}
		}()
	}
	close(start)

	dlOK, dlFail := 0, 0
	var attempts []dlAttempt
	for range dlConcurrency {
		res := <-dlResults
		attempts = append(attempts, res)
		if res.code == 0 {
			dlOK++
		} else {
			dlFail++
		}
	}
	require.Equal(t, 1, dlOK, "expected strictly one download to consume burn-after-reading share, attempts: %+v", attempts)
	require.Equal(t, dlConcurrency-1, dlFail)

	// Subsequent info fetch fails as expired after burn.
	wAfterBurn := doJSONRequest(r, http.MethodGet, "/api/v4/share/info/"+shareID, nil)
	cAfterBurn, _ := decodeAPIResp[any](t, wAfterBurn)
	require.NotEqual(t, 0, cAfterBurn)

	// Owner views analytics and sees exact view/preview/download/burn totals and logs.
	setActor(owner)
	wAnalytics := doJSONRequest(r, http.MethodGet, "/api/ext/v1/shares/"+shareID+"/analytics", nil)
	cAna, analytics := decodeAPIResp[ext.ShareAnalyticsResponse](t, wAnalytics)
	require.Equal(t, 0, cAna)
	require.Equal(t, int64(1), analytics.TotalViews)
	require.Equal(t, int64(1), analytics.TotalPreviews)
	require.Equal(t, int64(1), analytics.TotalDownloads)
	require.Equal(t, int64(1), analytics.TotalBurns)
	require.True(t, analytics.Expired)
	require.Len(t, analytics.RecentLogs, 4)

	// Email notification sent when smtpHost configured; webhook also dispatched.
	sentEmails := mailer.Snapshot()
	require.Len(t, sentEmails, 1)
	require.Equal(t, owner.Email, sentEmails[0].To)
	require.Contains(t, sentEmails[0].Body, "article.md")

	require.Eventually(t, func() bool {
		callsMu.Lock()
		defer callsMu.Unlock()
		return len(*calls) >= 1
	}, 2*time.Second, 20*time.Millisecond)
	callsMu.Lock()
	require.Equal(t, inventory.WebhookEventShareDownloaded, (*calls)[0].Event)
	callsMu.Unlock()

	// Test silent SMTP degradation when smtpHost is blank + burn on archive download.
	dep.settings.smtpHost = ""
	galleryFolder, err := dep.FileClient().CreateFolder(ctx, ownerRoot, &inventory.CreateFolderParameters{
		Owner: owner.ID,
		Name:  "gallery",
	})
	require.NoError(t, err)
	picPath := filepath.Join(t.TempDir(), "pic.png")
	require.NoError(t, os.WriteFile(picPath, []byte("pngdata"), 0o600))
	_, _, _, err = dep.FileClient().CreateFile(ctx, galleryFolder, &inventory.CreateFileParameters{
		FileType:        types.FileTypeFile,
		Name:            "pic.png",
		StoragePolicyID: policy.ID,
		EntityParameters: &inventory.EntityParameters{
			Importing:       true,
			EntityType:      types.EntityTypeVersion,
			Source:          picPath,
			Size:            7,
			StoragePolicyID: policy.ID,
		},
	})
	require.NoError(t, err)

	setActor(owner)
	wFolderShare := doJSONRequest(r, http.MethodPost, "/api/v4/share", map[string]any{
		"uri": "cloudreve://my/gallery",
		"delivery": map[string]any{
			"delivery_mode":      "gallery",
			"burn_after_reading": true,
			"notify_on_download": true,
		},
	})
	cFS, fsURL := decodeAPIResp[string](t, wFolderShare)
	require.Equal(t, 0, cFS)
	fsParsed, err := url.Parse(fsURL)
	require.NoError(t, err)
	fsParts := bytes.Split([]byte(fsParsed.Path), []byte("/"))
	fsID := string(fsParts[len(fsParts)-1])

	// Public delivery check on unlocked share returns gallery mode.
	setActor(viewer)
	wPubDel := doJSONRequest(r, http.MethodGet, "/api/ext/v1/shares/"+fsID+"/delivery-public", nil)
	cPubDel, pubDel := decodeAPIResp[ext.PublicShareDeliveryResponse](t, wPubDel)
	require.Equal(t, 0, cPubDel)
	require.Equal(t, "gallery", pubDel.DeliveryMode)
	require.True(t, pubDel.BurnAfterReading)

	// Archive download succeeds once cleanly with blank SMTP and burns the folder share.
	uObj, err := fs.NewUriFromString("cloudreve://" + fsID + "@share/pic.png")
	require.NoError(t, err)
	session1 := "burn-arch-1"
	session2 := "burn-arch-2"
	require.NoError(t, dep.KV().Set(explorer.ArchiveDownloadSessionPrefix+session1, explorer.ArchiveDownloadSession{
		Uris:        []*fs.URI{uObj},
		RequesterID: viewer.ID,
	}, 60))
	require.NoError(t, dep.KV().Set(explorer.ArchiveDownloadSessionPrefix+session2, explorer.ArchiveDownloadSession{
		Uris:        []*fs.URI{uObj},
		RequesterID: viewer.ID,
	}, 60))

	wArch1 := httptest.NewRecorder()
	r.ServeHTTP(wArch1, httptest.NewRequest(http.MethodGet, "/api/v4/file/archive/"+session1+"/archive.zip", nil))
	require.Equal(t, http.StatusOK, wArch1.Code)
	require.Contains(t, wArch1.Header().Get("Content-Type"), "application/zip", "body: %s", wArch1.Body.String())

	// Second archive download must fail as burned/expired before streaming ZIP bytes.
	wArch2 := httptest.NewRecorder()
	r.ServeHTTP(wArch2, httptest.NewRequest(http.MethodGet, "/api/v4/file/archive/"+session2+"/archive.zip", nil))
	cArch2, _ := decodeAPIResp[any](t, wArch2)
	require.NotEqual(t, 0, cArch2)

	// Email count stays 1 (blank smtpHost degraded silently without error).
	require.Len(t, mailer.Snapshot(), 1)
}
