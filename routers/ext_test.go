package routers

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/wzf2000/pagenest-drive/middleware"
	"github.com/wzf2000/pagenest-drive/pkg/serializer"
	"github.com/gin-gonic/gin"
)

func TestEXTBuildNamespace(t *testing.T) {
	gin.SetMode(gin.TestMode)
	r := gin.New()
	registerEXTDevelopmentRoutes(r)
	w := httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/api/ext/v1/build", nil))
	if w.Code != http.StatusOK || w.Header().Get("Cache-Control") != "no-store" {
		t.Fatalf("unexpected response status/cache policy: %d", w.Code)
	}
	var result map[string]interface{}
	if err := json.Unmarshal(w.Body.Bytes(), &result); err != nil {
		t.Fatal(err)
	}
	if result["project"] != "PageNest" || result["pro"] != false {
		t.Fatalf("wrong fork identity or edition")
	}
}

func TestEXTSharingRoutesRequireLogin(t *testing.T) {
	gin.SetMode(gin.TestMode)
	r := gin.New()
	registerEXTSharingRoutes(r.Group("/api/ext/v1", middleware.LoginRequired()))
	for _, path := range []string{"/api/ext/v1/share/recipient", "/api/ext/v1/share/shortcut"} {
		w := httptest.NewRecorder()
		r.ServeHTTP(w, httptest.NewRequest(http.MethodPost, path, nil))
		var response struct {
			Code int `json:"code"`
		}
		if err := json.Unmarshal(w.Body.Bytes(), &response); err != nil {
			t.Fatal(err)
		}
		if w.Code != http.StatusOK || response.Code != serializer.CodeCheckLogin {
			t.Fatalf("anonymous sharing extension request did not fail closed: %s, HTTP %d, API %d", path, w.Code, response.Code)
		}
	}
}

func TestEXTIndependentCapabilitiesDoNotClaimCommercialEdition(t *testing.T) {
	gin.SetMode(gin.TestMode)
	r := gin.New()
	registerEXTDevelopmentRoutes(r)
	w := httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/api/ext/v1/build", nil))
	var result struct {
		Pro              bool            `json:"pro"`
		CapabilitySchema int             `json:"capability_schema"`
		Capabilities     map[string]bool `json:"capabilities"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &result); err != nil {
		t.Fatal(err)
	}
	if result.Pro || result.CapabilitySchema != 1 {
		t.Fatal("independent features must not change the upstream edition")
	}
	for _, feature := range []string{
		"storage_policy_weights",
		"scoped_import",
		"retained_import_sources",
		"saved_share_shortcuts",
		"restricted_shares",
		"file_requests",
		"webhooks",
		"fulltext_search",
		"smart_views",
		"duplicate_cleaner",
		"collaboration_acl",
		"shared_spaces",
		"share_delivery_v2",
		"oidc_login",
		"audit_log",
		"storage_scrub",
		"prometheus_metrics",
		"personal_access_tokens",
		"developer_cli_api",
		"reading_sync_annotations",
		"docs_backlinks",
		"folder_filing_rules",
		"media_timeline_map",
		"video_resume_subtitles",
		"optional_ai_ocr",
		"ai_assistant_available",
		"zero_knowledge_vault",
		"file_clipboard",
		"miller_columns",
		"session_management",
		"anti_hotlink_risk_control",
		"knowledge_hub",
		"file_stars",
		"docs_graph",
		"file_comments",
		"space_activities",
		"share_review_mode",
		"persistent_audio_player",
		"lifecycle_engine",
		"cli_pull_diff",
	} {
		if !result.Capabilities[feature] {
			t.Errorf("missing implemented capability %s", feature)
		}
	}
	if result.Capabilities["ai_assistant_enabled"] {
		t.Fatal("ai_assistant_enabled must default to false when unconfigured")
	}
}

func TestEXTSearchSmartViewsAndDedupRoutesRequireLogin(t *testing.T) {
	gin.SetMode(gin.TestMode)
	r := gin.New()
	auth := r.Group("/api/ext/v1", middleware.LoginRequired())
	registerEXTSearchSmartViewsAndDedupRoutes(auth)

	cases := []struct {
		method string
		path   string
	}{
		{http.MethodGet, "/api/ext/v1/search/fulltext?q=hello"},
		{http.MethodPost, "/api/ext/v1/search/reindex"},
		{http.MethodGet, "/api/ext/v1/search/stats"},
		{http.MethodGet, "/api/ext/v1/smart-views"},
		{http.MethodPost, "/api/ext/v1/smart-views"},
		{http.MethodPost, "/api/ext/v1/smart-views/preview"},
		{http.MethodGet, "/api/ext/v1/smart-views/preset:recent-docs/files"},
		{http.MethodGet, "/api/ext/v1/duplicates"},
		{http.MethodPost, "/api/ext/v1/duplicates/clean"},
	}

	for _, tc := range cases {
		w := httptest.NewRecorder()
		r.ServeHTTP(w, httptest.NewRequest(tc.method, tc.path, nil))
		var response struct {
			Code int `json:"code"`
		}
		if err := json.Unmarshal(w.Body.Bytes(), &response); err != nil {
			t.Fatalf("%s %s decode failed: %v", tc.method, tc.path, err)
		}
		if w.Code != http.StatusOK || response.Code != serializer.CodeCheckLogin {
			t.Fatalf("anonymous %s %s did not fail closed: HTTP %d, API %d", tc.method, tc.path, w.Code, response.Code)
		}
	}
}

func TestEXTSpacesAndShareDeliveryRequireLogin(t *testing.T) {
	gin.SetMode(gin.TestMode)
	r := gin.New()
	auth := r.Group("/api/ext/v1", middleware.LoginRequired())
	registerEXTSpacesAndShareDeliveryRoutes(nil, auth)

	cases := []struct {
		method string
		path   string
	}{
		{http.MethodGet, "/api/ext/v1/spaces"},
		{http.MethodPost, "/api/ext/v1/spaces"},
		{http.MethodGet, "/api/ext/v1/spaces/abc"},
		{http.MethodGet, "/api/ext/v1/spaces/abc/files"},
		{http.MethodPost, "/api/ext/v1/spaces/abc/folders"},
		{http.MethodPost, "/api/ext/v1/spaces/abc/upload"},
		{http.MethodGet, "/api/ext/v1/spaces/abc/download/xyz"},
		{http.MethodGet, "/api/ext/v1/spaces/abc/members"},
		{http.MethodGet, "/api/ext/v1/shares/abc/delivery"},
		{http.MethodPatch, "/api/ext/v1/shares/abc/delivery"},
		{http.MethodGet, "/api/ext/v1/shares/abc/analytics"},
	}

	for _, tc := range cases {
		w := httptest.NewRecorder()
		r.ServeHTTP(w, httptest.NewRequest(tc.method, tc.path, nil))
		var response struct {
			Code int `json:"code"`
		}
		if err := json.Unmarshal(w.Body.Bytes(), &response); err != nil {
			t.Fatalf("%s %s decode failed: %v", tc.method, tc.path, err)
		}
		if w.Code != http.StatusOK || response.Code != serializer.CodeCheckLogin {
			t.Fatalf("anonymous %s %s did not fail closed: HTTP %d, API %d", tc.method, tc.path, w.Code, response.Code)
		}
	}
}

func TestEXTMilestone6RoutesRequireLogin(t *testing.T) {
	gin.SetMode(gin.TestMode)
	r := gin.New()
	auth := r.Group("/api/ext/v1", middleware.LoginRequired())
	registerEXTMilestone6Routes(auth)

	cases := []struct {
		method string
		path   string
	}{
		{http.MethodGet, "/api/ext/v1/docs/backlinks?file_id=abc"},
		{http.MethodGet, "/api/ext/v1/docs/resolve?target=note"},
		{http.MethodGet, "/api/ext/v1/filing-rules"},
		{http.MethodPost, "/api/ext/v1/filing-rules"},
		{http.MethodPost, "/api/ext/v1/filing-rules/preview"},
		{http.MethodPatch, "/api/ext/v1/filing-rules/rule_1"},
		{http.MethodDelete, "/api/ext/v1/filing-rules/rule_1"},
	}

	for _, tc := range cases {
		w := httptest.NewRecorder()
		r.ServeHTTP(w, httptest.NewRequest(tc.method, tc.path, nil))
		var response struct {
			Code int `json:"code"`
		}
		if err := json.Unmarshal(w.Body.Bytes(), &response); err != nil {
			t.Fatalf("%s %s decode failed: %v", tc.method, tc.path, err)
		}
		if w.Code != http.StatusOK || response.Code != serializer.CodeCheckLogin {
			t.Fatalf("anonymous %s %s did not fail closed: HTTP %d, API %d", tc.method, tc.path, w.Code, response.Code)
		}
	}
}

func TestEXTMilestone7RoutesRequireLogin(t *testing.T) {
	gin.SetMode(gin.TestMode)
	r := gin.New()
	auth := r.Group("/api/ext/v1", middleware.LoginRequired())
	registerEXTMilestone7Routes(auth, auth)

	cases := []struct {
		method string
		path   string
	}{
		{http.MethodGet, "/api/ext/v1/media/timeline"},
		{http.MethodGet, "/api/ext/v1/media/map-points"},
		{http.MethodGet, "/api/ext/v1/ai/status"},
		{http.MethodPost, "/api/ext/v1/ai/summarize"},
		{http.MethodPost, "/api/ext/v1/ai/tags"},
		{http.MethodPost, "/api/ext/v1/ai/ask"},
		{http.MethodGet, "/api/ext/v1/admin/intelligence"},
		{http.MethodPut, "/api/ext/v1/admin/intelligence"},
		{http.MethodPost, "/api/ext/v1/admin/intelligence/test"},
	}

	for _, tc := range cases {
		w := httptest.NewRecorder()
		r.ServeHTTP(w, httptest.NewRequest(tc.method, tc.path, nil))
		var response struct {
			Code int `json:"code"`
		}
		if err := json.Unmarshal(w.Body.Bytes(), &response); err != nil {
			t.Fatalf("%s %s decode failed: %v", tc.method, tc.path, err)
		}
		if w.Code != http.StatusOK || response.Code != serializer.CodeCheckLogin {
			t.Fatalf("anonymous %s %s did not fail closed: HTTP %d, API %d", tc.method, tc.path, w.Code, response.Code)
		}
	}
}

func TestEXTMilestone8RoutesRequireLoginAndRejectPAT(t *testing.T) {
	gin.SetMode(gin.TestMode)
	r := gin.New()
	auth := r.Group("/api/ext/v1", middleware.LoginRequired())
	registerEXTMilestone8Routes(auth)

	cases := []struct {
		method string
		path   string
	}{
		{http.MethodGet, "/api/ext/v1/vault"},
		{http.MethodPost, "/api/ext/v1/vault"},
		{http.MethodPatch, "/api/ext/v1/vault/keys"},
		{http.MethodDelete, "/api/ext/v1/vault?confirm=true"},
		{http.MethodGet, "/api/ext/v1/vault/items"},
		{http.MethodPost, "/api/ext/v1/vault/folders"},
		{http.MethodPost, "/api/ext/v1/vault/items"},
		{http.MethodGet, "/api/ext/v1/vault/items/item_1/blob"},
		{http.MethodPatch, "/api/ext/v1/vault/items/item_1"},
		{http.MethodDelete, "/api/ext/v1/vault/items/item_1"},
	}

	for _, tc := range cases {
		// 1. PAT must be blocked with 403 before login check.
		patReq := httptest.NewRequest(tc.method, tc.path, nil)
		patReq.Header.Set("Authorization", "Bearer pn_pat_testtoken_123456")
		patW := httptest.NewRecorder()
		r.ServeHTTP(patW, patReq)
		if patW.Code != http.StatusForbidden {
			t.Fatalf("PAT %s %s was not rejected with 403: HTTP %d", tc.method, tc.path, patW.Code)
		}

		// 2. Anonymous request must fail closed with CodeCheckLogin.
		anonW := httptest.NewRecorder()
		r.ServeHTTP(anonW, httptest.NewRequest(tc.method, tc.path, nil))
		var response struct {
			Code int `json:"code"`
		}
		if err := json.Unmarshal(anonW.Body.Bytes(), &response); err != nil {
			t.Fatalf("%s %s decode failed: %v", tc.method, tc.path, err)
		}
		if anonW.Code != http.StatusOK || response.Code != serializer.CodeCheckLogin {
			t.Fatalf("anonymous %s %s did not fail closed: HTTP %d, API %d", tc.method, tc.path, anonW.Code, response.Code)
		}
	}
}

func TestEXTMilestone10RoutesRequireLoginAndReadingRejectsPAT(t *testing.T) {
	gin.SetMode(gin.TestMode)
	r := gin.New()
	auth := r.Group("/api/ext/v1",
		middleware.RejectPATOnPrefixes("/api/ext/v1/reading"),
		middleware.LoginRequired(),
	)
	registerEXTMilestone5ARoutes(auth)
	registerEXTMilestone6Routes(auth)
	registerEXTMilestone10Routes(auth)

	patOnlyBlocked := []struct {
		method string
		path   string
	}{
		{http.MethodGet, "/api/ext/v1/reading/hub"},
		{http.MethodGet, "/api/ext/v1/reading/annotations/all"},
		{http.MethodPost, "/api/ext/v1/reading/annotations/export-all"},
	}
	for _, tc := range patOnlyBlocked {
		patReq := httptest.NewRequest(tc.method, tc.path, nil)
		patReq.Header.Set("Authorization", "Bearer pn_pat_testtoken_123456")
		patW := httptest.NewRecorder()
		r.ServeHTTP(patW, patReq)
		if patW.Code != http.StatusForbidden {
			t.Fatalf("PAT %s %s was not rejected with 403: HTTP %d", tc.method, tc.path, patW.Code)
		}

		anonW := httptest.NewRecorder()
		r.ServeHTTP(anonW, httptest.NewRequest(tc.method, tc.path, nil))
		var response struct {
			Code int `json:"code"`
		}
		if err := json.Unmarshal(anonW.Body.Bytes(), &response); err != nil {
			t.Fatalf("%s %s decode failed: %v", tc.method, tc.path, err)
		}
		if anonW.Code != http.StatusOK || response.Code != serializer.CodeCheckLogin {
			t.Fatalf("anonymous %s %s did not fail closed: HTTP %d, API %d", tc.method, tc.path, anonW.Code, response.Code)
		}
	}

	loginRequired := []struct {
		method string
		path   string
	}{
		{http.MethodPost, "/api/ext/v1/files/star"},
		{http.MethodDelete, "/api/ext/v1/files/star"},
		{http.MethodGet, "/api/ext/v1/files/starred"},
		{http.MethodGet, "/api/ext/v1/docs/graph"},
	}
	for _, tc := range loginRequired {
		anonW := httptest.NewRecorder()
		r.ServeHTTP(anonW, httptest.NewRequest(tc.method, tc.path, nil))
		var response struct {
			Code int `json:"code"`
		}
		if err := json.Unmarshal(anonW.Body.Bytes(), &response); err != nil {
			t.Fatalf("%s %s decode failed: %v", tc.method, tc.path, err)
		}
		if anonW.Code != http.StatusOK || response.Code != serializer.CodeCheckLogin {
			t.Fatalf("anonymous %s %s did not fail closed: HTTP %d, API %d", tc.method, tc.path, anonW.Code, response.Code)
		}
	}
}

func TestEXTMilestone11RoutesRequireAuth(t *testing.T) {
	gin.SetMode(gin.TestMode)
	r := gin.New()
	optAuth := r.Group("/api/ext/v1")
	patAuth := r.Group("/api/ext/v1", middleware.LoginRequired())
	registerEXTMilestone11Routes(optAuth, patAuth)

	cases := []struct {
		method string
		path   string
	}{
		{http.MethodGet, "/api/ext/v1/files/abc/comments"},
		{http.MethodPost, "/api/ext/v1/files/abc/comments"},
		{http.MethodPatch, "/api/ext/v1/files/abc/comments/cmt_1/resolve"},
		{http.MethodDelete, "/api/ext/v1/files/abc/comments/cmt_1"},
		{http.MethodGet, "/api/ext/v1/spaces/sp1/activities"},
		{http.MethodGet, "/api/ext/v1/shares/sh1/picks/summary"},
	}
	for _, tc := range cases {
		w := httptest.NewRecorder()
		r.ServeHTTP(w, httptest.NewRequest(tc.method, tc.path, nil))
		var resp struct {
			Code int `json:"code"`
		}
		if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
			t.Fatalf("%s %s decode failed: %v", tc.method, tc.path, err)
		}
		if w.Code != http.StatusOK || resp.Code != serializer.CodeCheckLogin {
			t.Fatalf("anonymous %s %s did not fail closed: HTTP %d, API %d", tc.method, tc.path, w.Code, resp.Code)
		}
	}
}

func TestEXTMilestone13RoutesRequireAuth(t *testing.T) {
	gin.SetMode(gin.TestMode)
	r := gin.New()
	patAuth := r.Group("/api/ext/v1", middleware.LoginRequired())
	registerEXTMilestone13Routes(patAuth)

	cases := []struct {
		method string
		path   string
	}{
		{http.MethodPut, "/api/ext/v1/folders/preferences"},
		{http.MethodPut, "/api/ext/v1/files/metadata-template"},
	}
	for _, tc := range cases {
		w := httptest.NewRecorder()
		r.ServeHTTP(w, httptest.NewRequest(tc.method, tc.path, nil))
		var resp struct {
			Code int `json:"code"`
		}
		if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
			t.Fatalf("%s %s decode failed: %v", tc.method, tc.path, err)
		}
		if w.Code != http.StatusOK || resp.Code != serializer.CodeCheckLogin {
			t.Fatalf("anonymous %s %s did not fail closed: HTTP %d, API %d", tc.method, tc.path, w.Code, resp.Code)
		}
	}
}

func TestEXTMilestone16RoutesRequireAuth(t *testing.T) {
	gin.SetMode(gin.TestMode)
	r := gin.New()
	patAuth := r.Group("/api/ext/v1", middleware.LoginRequired())
	registerEXTMilestone16Routes(patAuth)

	cases := []struct {
		method string
		path   string
	}{
		{http.MethodPost, "/api/ext/v1/knowledge/export-vault"},
		{http.MethodGet, "/api/ext/v1/folders/pinned"},
		{http.MethodPost, "/api/ext/v1/folders/pin"},
		{http.MethodDelete, "/api/ext/v1/folders/pin"},
	}
	for _, tc := range cases {
		w := httptest.NewRecorder()
		r.ServeHTTP(w, httptest.NewRequest(tc.method, tc.path, nil))
		var resp struct {
			Code int `json:"code"`
		}
		if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
			t.Fatalf("%s %s decode failed: %v", tc.method, tc.path, err)
		}
		if w.Code != http.StatusOK || resp.Code != serializer.CodeCheckLogin {
			t.Fatalf("anonymous %s %s did not fail closed: HTTP %d, API %d", tc.method, tc.path, w.Code, resp.Code)
		}
	}
}

func TestEXTMilestone17RoutesRequireAuth(t *testing.T) {
	gin.SetMode(gin.TestMode)
	r := gin.New()
	patAuth := r.Group("/api/ext/v1", middleware.LoginRequired())
	registerEXTMilestone17Routes(patAuth)

	w := httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/api/ext/v1/storage/insights", nil))
	var resp struct {
		Code int `json:"code"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
		t.Fatalf("GET /api/ext/v1/storage/insights decode failed: %v", err)
	}
	if w.Code != http.StatusOK || resp.Code != serializer.CodeCheckLogin {
		t.Fatalf("anonymous GET /api/ext/v1/storage/insights did not fail closed: HTTP %d, API %d", w.Code, resp.Code)
	}
}
