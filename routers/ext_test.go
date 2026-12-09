package routers

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/cloudreve/Cloudreve/v4/middleware"
	"github.com/cloudreve/Cloudreve/v4/pkg/serializer"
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
	} {
		if !result.Capabilities[feature] {
			t.Errorf("missing implemented capability %s", feature)
		}
	}
	for _, feature := range []string{"oidc_login"} {
		if result.Capabilities[feature] {
			t.Errorf("unimplemented capability %s was advertised", feature)
		}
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
