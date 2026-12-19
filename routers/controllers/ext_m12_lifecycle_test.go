package controllers_test

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/require"
	"github.com/wzf2000/pagenest-drive/ent"
	"github.com/wzf2000/pagenest-drive/inventory"
	"github.com/wzf2000/pagenest-drive/middleware"
	"github.com/wzf2000/pagenest-drive/pkg/logging"
	"github.com/wzf2000/pagenest-drive/pkg/pat"
	"github.com/wzf2000/pagenest-drive/routers/controllers"
	"github.com/wzf2000/pagenest-drive/service/ext"
)

func TestHTTP_M12AdminLifecycleEndpointsAuthAndDryRun(t *testing.T) {
	dep, r, actorMu, actorPtr, owner, viewer, _, _, _, _, _, _ := setupM3CControllerFixture(t)
	ctx := context.Background()
	require.NoError(t, inventory.EnsureLifecycleSchemaExtensions(ctx, logging.NewConsoleLogger(logging.LevelError), dep.DBClient()))

	// Mark owner as admin group for this controller test.
	adminGroup := owner.Edges.Group
	require.NotNil(t, adminGroup)
	owner.Edges.Group = adminGroup

	adminGrp := r.Group("/api/ext/v1/admin/lifecycle", middleware.CacheControl(), middleware.LoginRequired(), middleware.RejectPAT())
	adminGrp.GET("policies", controllers.EXTAdminListLifecyclePolicies)
	adminGrp.POST("policies", controllers.EXTAdminCreateLifecyclePolicy)
	adminGrp.PUT("policies/:id", controllers.EXTAdminUpdateLifecyclePolicy)
	adminGrp.DELETE("policies/:id", controllers.EXTAdminDeleteLifecyclePolicy)
	adminGrp.POST("policies/:id/dry-run", controllers.EXTAdminDryRunLifecyclePolicy)
	adminGrp.POST("policies/:id/run", controllers.EXTAdminRunLifecyclePolicy)
	adminGrp.GET("runs", controllers.EXTAdminListLifecycleRuns)

	setActor := func(u *ent.User) {
		actorMu.Lock()
		*actorPtr = u
		actorMu.Unlock()
	}

	// 1. PAT must be rejected on admin lifecycle endpoints.
	setActor(owner)
	patReq := httptest.NewRequest(http.MethodGet, "/api/ext/v1/admin/lifecycle/policies", nil)
	patReq = patReq.WithContext(pat.WithContext(patReq.Context(), &pat.AuthContext{
		TokenID:    99,
		Scopes:     map[string]struct{}{pat.ScopeFilesRead: {}},
		PathPrefix: "/",
	}))
	patW := httptest.NewRecorder()
	r.ServeHTTP(patW, patReq)
	var patEnv struct {
		Code int `json:"code"`
	}
	require.NoError(t, json.Unmarshal(patW.Body.Bytes(), &patEnv))
	require.NotEqual(t, 0, patEnv.Code)

	// 2. Create policy -> Dry-run -> List runs -> Update -> Delete.
	body, _ := json.Marshal(ext.UpsertLifecyclePolicyInput{
		Name:     "Expired shares preview",
		Enabled:  false,
		RuleType: inventory.LifecycleRuleExpiredShareCleanup,
		Filter:   ext.LifecycleFilter{IncludeExhaustedShares: true},
	})
	createW := httptest.NewRecorder()
	createReq := httptest.NewRequest(http.MethodPost, "/api/ext/v1/admin/lifecycle/policies", bytes.NewReader(body))
	createReq.Header.Set("Content-Type", "application/json")
	r.ServeHTTP(createW, createReq)
	require.Equal(t, http.StatusOK, createW.Code, createW.Body.String())

	var createdEnv struct {
		Code int                     `json:"code"`
		Data ext.LifecyclePolicyDTO  `json:"data"`
	}
	require.NoError(t, json.Unmarshal(createW.Body.Bytes(), &createdEnv))
	require.Equal(t, 0, createdEnv.Code)
	require.NotEmpty(t, createdEnv.Data.ID)

	dryW := httptest.NewRecorder()
	r.ServeHTTP(dryW, httptest.NewRequest(http.MethodPost, "/api/ext/v1/admin/lifecycle/policies/"+createdEnv.Data.ID+"/dry-run", nil))
	require.Equal(t, http.StatusOK, dryW.Code, dryW.Body.String())
	var dryEnv struct {
		Code int                 `json:"code"`
		Data ext.LifecycleRunDTO `json:"data"`
	}
	require.NoError(t, json.Unmarshal(dryW.Body.Bytes(), &dryEnv))
	require.Equal(t, 0, dryEnv.Code)
	require.True(t, dryEnv.Data.DryRun)
	require.Equal(t, inventory.LifecycleRunStatusCompleted, dryEnv.Data.Status)

	runsW := httptest.NewRecorder()
	r.ServeHTTP(runsW, httptest.NewRequest(http.MethodGet, "/api/ext/v1/admin/lifecycle/runs?policy_id="+createdEnv.Data.ID, nil))
	require.Equal(t, http.StatusOK, runsW.Code)
	var runsEnv struct {
		Code int                          `json:"code"`
		Data ext.LifecycleRunListResponse `json:"data"`
	}
	require.NoError(t, json.Unmarshal(runsW.Body.Bytes(), &runsEnv))
	require.Equal(t, 1, runsEnv.Data.Pagination.TotalItems)

	// Update policy.
	updBody, _ := json.Marshal(ext.UpsertLifecyclePolicyInput{
		Name:     "Expired shares updated",
		Enabled:  true,
		RuleType: inventory.LifecycleRuleExpiredShareCleanup,
		Filter:   ext.LifecycleFilter{OlderThanDays: 7, IncludeExhaustedShares: true},
	})
	updW := httptest.NewRecorder()
	updReq := httptest.NewRequest(http.MethodPut, "/api/ext/v1/admin/lifecycle/policies/"+createdEnv.Data.ID, bytes.NewReader(updBody))
	updReq.Header.Set("Content-Type", "application/json")
	r.ServeHTTP(updW, updReq)
	require.Equal(t, http.StatusOK, updW.Code)

	// Invalid target_policy_id must return HTTP 400 (not 500).
	badBody, _ := json.Marshal(ext.UpsertLifecyclePolicyInput{
		Name:     "Missing policy",
		Enabled:  false,
		RuleType: inventory.LifecycleRuleStorageTierMigrate,
		Filter:   ext.LifecycleFilter{TargetPolicyID: 99999},
	})
	badW := httptest.NewRecorder()
	badReq := httptest.NewRequest(http.MethodPost, "/api/ext/v1/admin/lifecycle/policies", bytes.NewReader(badBody))
	badReq.Header.Set("Content-Type", "application/json")
	r.ServeHTTP(badW, badReq)
	require.Equal(t, http.StatusBadRequest, badW.Code, badW.Body.String())

	// Delete policy.
	delW := httptest.NewRecorder()
	r.ServeHTTP(delW, httptest.NewRequest(http.MethodDelete, "/api/ext/v1/admin/lifecycle/policies/"+createdEnv.Data.ID, nil))
	require.Equal(t, http.StatusOK, delW.Code)

	// Unauthenticated fails closed.
	setActor(nil)
	unauthW := httptest.NewRecorder()
	r.ServeHTTP(unauthW, httptest.NewRequest(http.MethodGet, "/api/ext/v1/admin/lifecycle/policies", nil))
	var unauthEnv struct {
		Code int `json:"code"`
	}
	require.NoError(t, json.Unmarshal(unauthW.Body.Bytes(), &unauthEnv))
	require.NotEqual(t, 0, unauthEnv.Code)
	_ = viewer
}
