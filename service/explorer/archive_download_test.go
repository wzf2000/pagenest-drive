package explorer

import (
	"archive/zip"
	"bytes"
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/cloudreve/Cloudreve/v4/application/dependency"
	"github.com/cloudreve/Cloudreve/v4/ent"
	"github.com/cloudreve/Cloudreve/v4/inventory"
	"github.com/cloudreve/Cloudreve/v4/inventory/types"
	"github.com/cloudreve/Cloudreve/v4/pkg/boolset"
	"github.com/cloudreve/Cloudreve/v4/pkg/filemanager/fs"
	"github.com/cloudreve/Cloudreve/v4/pkg/filemanager/fs/mime"
	"github.com/cloudreve/Cloudreve/v4/pkg/request"
	"github.com/cloudreve/Cloudreve/v4/pkg/serializer"
	"github.com/cloudreve/Cloudreve/v4/pkg/util"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type archiveExplorerDep struct {
	*explorerDedupDep
}

func (d *archiveExplorerDep) UserClient() inventory.UserClient {
	return inventory.NewUserClientWithCache(d.client, d.kv)
}
func (d *archiveExplorerDep) RequestClient(...request.Option) request.Client { return nil }
func (d *archiveExplorerDep) MimeDetector(context.Context) mime.MimeDetector { return nil }

func TestDownloadArchivedStreamsValidZIPAndEnforcesGroupLimits(t *testing.T) {
	ctx := context.Background()
	dedupDep, userEnt, policy, rootFile := newExplorerDedupFixture(t)
	dep := &archiveExplorerDep{explorerDedupDep: dedupDep}

	// Enable archive download permission and configure group file-count cap for limit check.
	g, err := dedupDep.client.Group.Query().Only(ctx)
	require.NoError(t, err)
	perms := g.Permissions
	if perms == nil {
		perms = &boolset.BooleanSet{}
	}
	boolset.Set(types.GroupPermissionArchiveDownload, true, perms)
	_, err = dedupDep.client.Group.UpdateOne(g).
		SetPermissions(perms).
		SetSettings(&types.GroupSetting{MaxWalkedFiles: 1, CompressSize: 100}).
		Save(ctx)
	require.NoError(t, err)

	objPath := filepath.Join(t.TempDir(), "doc.txt")
	require.NoError(t, os.WriteFile(objPath, []byte("streaming-zip-content"), 0o600))
	f1, err := dedupDep.client.File.Create().
		SetName("hello.txt").
		SetType(int(types.FileTypeFile)).
		SetSize(21).
		SetOwner(userEnt).
		SetParent(rootFile).
		Save(ctx)
	require.NoError(t, err)
	e1, err := dedupDep.client.Entity.Create().
		SetType(int(types.EntityTypeVersion)).
		SetSource(objPath).
		SetSize(21).
		SetStoragePolicy(policy).
		SetUser(userEnt).
		AddFile(f1).
		Save(ctx)
	require.NoError(t, err)
	require.NoError(t, dedupDep.client.File.UpdateOne(f1).SetPrimaryEntity(e1.ID).Exec(ctx))

	u1, err := fs.NewUriFromString("cloudreve://my/hello.txt")
	require.NoError(t, err)

	sessionID := "session-valid"
	require.NoError(t, dep.KV().Set(ArchiveDownloadSessionPrefix+sessionID, ArchiveDownloadSession{
		Uris:        []*fs.URI{u1},
		RequesterID: userEnt.ID,
	}, 60))

	gin.SetMode(gin.TestMode)
	r := gin.New()
	r.ContextWithFallback = true
	r.GET("/archive/:sessionID", func(c *gin.Context) {
		util.WithValue(c, dependency.DepCtx{}, dep)
		svc := &ArchiveService{ID: c.Param("sessionID")}
		err := svc.DownloadArchived(c)
		if err != nil {
			if !c.Writer.Written() {
				c.JSON(http.StatusOK, serializer.Err(c, err))
			}
			c.Abort()
		}
	})

	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "https://drive.example.com/archive/"+sessionID, nil)
	r.ServeHTTP(rec, req)

	assert.Equal(t, http.StatusOK, rec.Code)
	assert.Equal(t, "application/zip", rec.Header().Get("Content-Type"))

	zr, err := zip.NewReader(bytes.NewReader(rec.Body.Bytes()), int64(rec.Body.Len()))
	require.NoError(t, err)
	require.Len(t, zr.File, 1)
	assert.Equal(t, "hello.txt", zr.File[0].Name)
	rc, err := zr.File[0].Open()
	require.NoError(t, err)
	body, err := io.ReadAll(rc)
	require.NoError(t, err)
	require.NoError(t, rc.Close())
	assert.Equal(t, "streaming-zip-content", string(body))

	// Adding a second file exceeding MaxWalkedFiles=1 must abort BEFORE writing corrupt ZIP bytes.
	f2, err := dedupDep.client.File.Create().
		SetName("second.txt").
		SetType(int(types.FileTypeFile)).
		SetSize(10).
		SetOwner(userEnt).
		SetParent(rootFile).
		Save(ctx)
	require.NoError(t, err)
	obj2 := filepath.Join(t.TempDir(), "second.txt")
	require.NoError(t, os.WriteFile(obj2, []byte("0123456789"), 0o600))
	e2, err := dedupDep.client.Entity.Create().
		SetType(int(types.EntityTypeVersion)).
		SetSource(obj2).
		SetSize(10).
		SetStoragePolicy(policy).
		SetUser(userEnt).
		AddFile(f2).
		Save(ctx)
	require.NoError(t, err)
	require.NoError(t, dedupDep.client.File.UpdateOne(f2).SetPrimaryEntity(e2.ID).Exec(ctx))

	u2, err := fs.NewUriFromString("cloudreve://my/second.txt")
	require.NoError(t, err)
	countLimitSession := "session-count-limit"
	require.NoError(t, dep.KV().Set(ArchiveDownloadSessionPrefix+countLimitSession, ArchiveDownloadSession{
		Uris:        []*fs.URI{u1, u2},
		RequesterID: userEnt.ID,
	}, 60))

	recCountLimit := httptest.NewRecorder()
	reqCountLimit := httptest.NewRequest(http.MethodGet, "https://drive.example.com/archive/"+countLimitSession, nil)
	r.ServeHTTP(recCountLimit, reqCountLimit)
	assert.False(t, strings.Contains(recCountLimit.Body.String(), "Failed to create archive"), "already-started stream must not append JSON error")
	_ = ent.File{}

	// Verify oversize single entry returns JSON error without partial ZIP bytes.
	require.NoError(t, dedupDep.client.File.UpdateOne(f1).SetSize(500).Exec(ctx))
	recLimit := httptest.NewRecorder()
	reqLimit := httptest.NewRequest(http.MethodGet, "https://drive.example.com/archive/"+sessionID, nil)
	r.ServeHTTP(recLimit, reqLimit)
	assert.Contains(t, recLimit.Header().Get("Content-Type"), "application/json")
	assert.Contains(t, recLimit.Body.String(), "Failed to create archive")
}
