package controllers_test

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"testing"
	"time"

	"github.com/wzf2000/pagenest-drive/ent/file"
	"github.com/wzf2000/pagenest-drive/inventory/types"
	"github.com/wzf2000/pagenest-drive/pkg/pat"
	"github.com/wzf2000/pagenest-drive/pkg/serializer"
	"github.com/wzf2000/pagenest-drive/service/ext"
	"github.com/stretchr/testify/require"
)

func TestM15FullTextSearchStructuredSyntax(t *testing.T) {
	dep, r, currentUser, owner, other, policy, storageDir := setupExtSearchSmartViewDedupFixture(t)
	ctx := context.Background()

	ownerRoot, err := dep.client.File.Query().
		Where(file.OwnerID(owner.ID), file.Type(int(types.FileTypeFolder)), file.Name("")).
		Only(ctx)
	require.NoError(t, err)
	otherRoot, err := dep.client.File.Query().
		Where(file.OwnerID(other.ID), file.Type(int(types.FileTypeFolder)), file.Name("")).
		Only(ctx)
	require.NoError(t, err)

	researchFolder, err := dep.client.File.Create().
		SetName("Research").
		SetType(int(types.FileTypeFolder)).
		SetOwner(owner).
		SetFileChildren(ownerRoot.ID).
		Save(ctx)
	require.NoError(t, err)

	research2Folder, err := dep.client.File.Create().
		SetName("Research2").
		SetType(int(types.FileTypeFolder)).
		SetOwner(owner).
		SetFileChildren(ownerRoot.ID).
		Save(ctx)
	require.NoError(t, err)

	booksFolder, err := dep.client.File.Create().
		SetName("Books").
		SetType(int(types.FileTypeFolder)).
		SetOwner(owner).
		SetFileChildren(ownerRoot.ID).
		Save(ctx)
	require.NoError(t, err)

	fStarredPdf := seedDiskFile(t, ctx, dep, owner, researchFolder, policy, storageDir, "r/attn.pdf", "attention.pdf", bytes.Repeat([]byte("A"), 2048))
	fStarredMd := seedDiskFile(t, ctx, dep, owner, researchFolder, policy, storageDir, "r/notes.md", "attention-notes.md", []byte("# Attention\nKey insight about transformers."))
	fSiblingMd := seedDiskFile(t, ctx, dep, owner, research2Folder, policy, storageDir, "r2/other.md", "attention-sibling.md", []byte("Should not match in:/Research"))
	fLargeBook := seedDiskFile(t, ctx, dep, owner, booksFolder, policy, storageDir, "b/handbook.pdf", "handbook.pdf", bytes.Repeat([]byte("B"), 12*1024))
	fOtherStarredPdf := seedDiskFile(t, ctx, dep, other, otherRoot, policy, storageDir, "o/secret.pdf", "secret.pdf", bytes.Repeat([]byte("C"), 2048))

	// Explicitly set distinct updated_at timestamps for date filter verification.
	oldTime := time.Date(2025, 3, 15, 10, 0, 0, 0, time.UTC)
	newTime := time.Date(2026, 6, 10, 10, 0, 0, 0, time.UTC)
	require.NoError(t, dep.client.File.UpdateOneID(fStarredPdf.ID).SetUpdatedAt(newTime).Exec(ctx))
	require.NoError(t, dep.client.File.UpdateOneID(fStarredMd.ID).SetUpdatedAt(newTime).Exec(ctx))
	require.NoError(t, dep.client.File.UpdateOneID(fSiblingMd.ID).SetUpdatedAt(newTime).Exec(ctx))
	require.NoError(t, dep.client.File.UpdateOneID(fLargeBook.ID).SetUpdatedAt(oldTime).Exec(ctx))
	require.NoError(t, dep.client.File.UpdateOneID(fOtherStarredPdf.ID).SetUpdatedAt(newTime).Exec(ctx))

	// Star owner files and other user's file.
	for _, pair := range []struct {
		fid int
	}{
		{fStarredPdf.ID},
		{fStarredMd.ID},
		{fSiblingMd.ID},
		{fOtherStarredPdf.ID},
	} {
		_, err = dep.client.Metadata.Create().
			SetName(ext.StarredMetadataKey).
			SetValue(ext.StarredMetadataValue).
			SetIsPublic(true).
			SetFileID(pair.fid).
			Save(ctx)
		require.NoError(t, err)
	}

	// Verify filter-only query: starred:true ext:pdf
	*currentUser = owner
	querySearch := func(q string, patCtx *pat.AuthContext) ext.FullTextSearchResponse {
		t.Helper()
		req := httptest.NewRequest(http.MethodGet, "/api/ext/v1/search/fulltext?q="+url.QueryEscape(q), nil)
		if patCtx != nil {
			req = req.WithContext(pat.WithContext(req.Context(), patCtx))
		}
		w := httptest.NewRecorder()
		r.ServeHTTP(w, req)
		require.Equal(t, http.StatusOK, w.Code)
		var env struct {
			Code int                        `json:"code"`
			Msg  string                     `json:"msg"`
			Data ext.FullTextSearchResponse `json:"data"`
		}
		require.NoError(t, json.Unmarshal(w.Body.Bytes(), &env))
		require.Equal(t, 0, env.Code, "unexpected error: %s", env.Msg)
		return env.Data
	}

	res := querySearch("starred:true ext:pdf", nil)
	require.Equal(t, 1, res.Total)
	require.Equal(t, "attention.pdf", res.Items[0].Name)
	require.NotNil(t, res.ParsedFilters)
	require.Equal(t, []string{"pdf"}, res.ParsedFilters.Extensions)
	require.NotNil(t, res.ParsedFilters.Starred)
	require.True(t, *res.ParsedFilters.Starred)

	// Path prefix must not bleed /Research into /Research2.
	resIn := querySearch("in:/Research ext:md,pdf", nil)
	require.Equal(t, 2, resIn.Total)
	names := []string{resIn.Items[0].Name, resIn.Items[1].Name}
	require.ElementsMatch(t, []string{"attention.pdf", "attention-notes.md"}, names)

	// Size bounds (12KB handbook vs 2KB attention.pdf).
	resLarge := querySearch("ext:pdf size:>5kb", nil)
	require.Equal(t, 1, resLarge.Total)
	require.Equal(t, "handbook.pdf", resLarge.Items[0].Name)

	resSmall := querySearch("ext:pdf size:<5kb", nil)
	require.Equal(t, 1, resSmall.Total)
	require.Equal(t, "attention.pdf", resSmall.Items[0].Name)

	// Date bounds (2025 vs 2026).
	resAfter := querySearch("ext:pdf after:2026-01-01", nil)
	require.Equal(t, 1, resAfter.Total)
	require.Equal(t, "attention.pdf", resAfter.Items[0].Name)

	resBefore := querySearch("ext:pdf before:2025-12-31", nil)
	require.Equal(t, 1, resBefore.Total)
	require.Equal(t, "handbook.pdf", resBefore.Items[0].Name)

	// Mixed keyword + syntax filter.
	resMix := querySearch("attention is:starred in:/Research ext:md", nil)
	require.Equal(t, 1, resMix.Total)
	require.Equal(t, "attention-notes.md", resMix.Items[0].Name)

	// PAT path_prefix security boundary must always override user-supplied in: filter.
	scopedPAT := &pat.AuthContext{
		Scopes:     map[string]struct{}{pat.ScopeSearchRead: {}},
		PathPrefix: "/Books",
	}
	resPAT := querySearch("in:/Research ext:pdf,md", scopedPAT)
	require.Equal(t, 0, resPAT.Total)

	resPATAllowed := querySearch("in:/ ext:pdf", scopedPAT)
	require.Equal(t, 1, resPATAllowed.Total)
	require.Equal(t, "handbook.pdf", resPATAllowed.Items[0].Name)

	// Invalid date range must return parameter error cleanly.
	reqBad := httptest.NewRequest(http.MethodGet, "/api/ext/v1/search/fulltext?q="+url.QueryEscape("after:2026-12-31 before:2026-01-01"), nil)
	wBad := httptest.NewRecorder()
	r.ServeHTTP(wBad, reqBad)
	var badEnv struct {
		Code int `json:"code"`
	}
	require.NoError(t, json.Unmarshal(wBad.Body.Bytes(), &badEnv))
	require.Equal(t, serializer.CodeParamErr, badEnv.Code)
}
