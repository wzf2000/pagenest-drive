package routers

import (
	"net/http"

	"github.com/wzf2000/pagenest-drive/application/constants"
	"github.com/wzf2000/pagenest-drive/application/dependency"
	"github.com/wzf2000/pagenest-drive/middleware"
	"github.com/wzf2000/pagenest-drive/pkg/pat"
	"github.com/wzf2000/pagenest-drive/routers/controllers"
	"github.com/gin-gonic/gin"
)

// registerEXTDevelopmentRoutes owns the local extension namespace. It does not
// wrap the upstream transfer handlers or change their buffering, auth or limits.
func registerEXTDevelopmentRoutes(r *gin.Engine) {
	r.GET("/api/ext/v1/build", func(c *gin.Context) {
		c.Header("Cache-Control", "no-store")
		c.JSON(http.StatusOK, gin.H{
			"project":           "PageNest",
			"license":           "GPL-3.0-only",
			"upstream_version":  constants.BackendVersion,
			"upstream_commit":   constants.LastCommit,
			"pro":               constants.IsProBool,
			"extension_api":     1,
			"capability_schema": 1,
			// Independent GPL-fork implementations, not a commercial-edition
			// license signal. Unimplemented capabilities must remain false.
			"capabilities": gin.H{
				"storage_policy_weights":  true,
				"scoped_import":           true,
				"retained_import_sources": true,
				"saved_share_shortcuts":   true,
				"restricted_shares":       true,
				"file_requests":           true,
				"webhooks":                true,
				"fulltext_search":         true,
				"smart_views":             true,
				"duplicate_cleaner":       true,
				"collaboration_acl":       true,
				"shared_spaces":           true,
				"share_delivery_v2":       true,
				"oidc_login":              true,
				"audit_log":              true,
				"storage_scrub":          true,
				"prometheus_metrics":     true,
				"personal_access_tokens":   true,
				"developer_cli_api":        true,
				"reading_sync_annotations": true,
				"docs_backlinks":           true,
				"folder_filing_rules":      true,
				"media_timeline_map":       true,
				"video_resume_subtitles":   true,
				"optional_ai_ocr":          true,
				"ai_assistant_available":   true,
				"ai_assistant_enabled":     controllers.EXTIsAIAssistantEnabled(c.Request.Context()),
				"zero_knowledge_vault":     true,
				"file_clipboard":           true,
				"miller_columns":           true,
				"session_management":       true,
				"anti_hotlink_risk_control": true,
				"knowledge_hub":             true,
				"file_stars":                true,
				"docs_graph":                true,
				"file_comments":             true,
				"space_activities":          true,
				"share_review_mode":         true,
				"persistent_audio_player":   true,
				"lifecycle_engine":          true,
				"cli_pull_diff":             true,
				"pdf_inline_highlights":     true,
				"folder_view_presets":       true,
				"metadata_templates":        true,
				"offline_reading_pack":      true,
				"custom_keybindings":        true,
				"admin_config_snapshot":     true,
				"photo_exif_histogram":      true,
				"split_side_by_side_reader": true,
				"advanced_search_syntax":    true,
				"portable_knowledge_export": true,
				"pinned_quick_access":       true,
				"optimized_chunk_splitting": true,
				"storage_insights":          true,
				"batch_image_optimizer":     true,
				"share_qr_card":             true,
			},
		})
	})
}

// registerEXTSharingRoutes requires an authenticated group supplied by the
// master router. These independent, read-only sharing extensions do not grant
// foreign-file write access or change the upstream edition flag.
func registerEXTSharingRoutes(auth *gin.RouterGroup) {
	auth.POST("share/recipient", controllers.EXTShareRecipient)
	auth.POST("share/shortcut", controllers.EXTShareShortcut)
}

// registerEXTFileRequestAndWebhookRoutes registers owner-authenticated File
// Request endpoints, anonymous write-only drop endpoints, and admin webhook endpoints.
func registerEXTFileRequestAndWebhookRoutes(public *gin.RouterGroup, auth *gin.RouterGroup) {
	collect := public.Group("collect/:token")
	{
		collect.GET("", controllers.EXTGetPublicCollect)
		collect.POST("unlock", controllers.EXTUnlockPublicCollect)
		collect.POST("upload", controllers.EXTPublicCollectUpload)
	}

	fr := auth.Group("file-requests", middleware.RequirePATScope(pat.ScopeRequestsWrite))
	{
		fr.GET("", controllers.EXTListFileRequests)
		fr.POST("", controllers.EXTCreateFileRequest)
		fr.GET(":id", controllers.EXTGetFileRequest)
		fr.PATCH(":id", controllers.EXTUpdateFileRequest)
		fr.DELETE(":id", controllers.EXTDeleteFileRequest)
		fr.GET(":id/submissions", controllers.EXTListFileRequestSubmissions)
	}

	adminHooks := auth.Group("admin/webhooks", middleware.RejectPAT(), middleware.IsAdmin())
	{
		adminHooks.GET("", controllers.EXTAdminListWebhooks)
		adminHooks.POST("", controllers.EXTAdminCreateWebhook)
		adminHooks.GET(":id", controllers.EXTAdminGetWebhook)
		adminHooks.PATCH(":id", controllers.EXTAdminUpdateWebhook)
		adminHooks.DELETE(":id", controllers.EXTAdminDeleteWebhook)
		adminHooks.POST(":id/test", controllers.EXTAdminSendTestWebhook)
		adminHooks.GET(":id/deliveries", controllers.EXTAdminListWebhookDeliveries)
	}
}

// registerEXTSearchSmartViewsAndDedupRoutes registers full-text search, smart views,
// and duplicate cleaner endpoints for authenticated users.
func registerEXTSearchSmartViewsAndDedupRoutes(auth *gin.RouterGroup, searchAuths ...*gin.RouterGroup) {
	searchTarget := auth
	if len(searchAuths) > 0 && searchAuths[0] != nil {
		searchTarget = searchAuths[0]
	}
	searchGroup := searchTarget.Group("search", middleware.RequirePATScope(pat.ScopeSearchRead))
	{
		searchGroup.GET("fulltext", controllers.EXTFullTextSearch)
		searchGroup.POST("reindex", controllers.EXTTriggerSearchReindex)
		searchGroup.GET("stats", controllers.EXTGetSearchStats)
	}

	smartViews := auth.Group("smart-views", middleware.RejectPAT())
	{
		smartViews.GET("", controllers.EXTListSmartViews)
		smartViews.POST("", controllers.EXTCreateSmartView)
		smartViews.POST("preview", controllers.EXTPreviewSmartViewFiles)
		smartViews.PATCH(":id", controllers.EXTUpdateSmartView)
		smartViews.DELETE(":id", controllers.EXTDeleteSmartView)
		smartViews.GET(":id/files", controllers.EXTListSmartViewFiles)
	}

	duplicates := auth.Group("duplicates", middleware.RejectPAT())
	{
		duplicates.GET("", controllers.EXTListDuplicates)
		duplicates.POST("clean", controllers.EXTCleanDuplicates)
	}
}

// registerEXTSpacesAndShareDeliveryRoutes registers Shared Spaces and Share Delivery V2 endpoints.
func registerEXTSpacesAndShareDeliveryRoutes(optionalAuth *gin.RouterGroup, auth *gin.RouterGroup) {
	if optionalAuth != nil {
		optionalAuth.GET("shares/:id/delivery-public", controllers.EXTGetPublicShareDelivery)
	}

	spaces := auth.Group("spaces", middleware.RequirePATScopeByMethod(pat.ScopeSpacesRead, pat.ScopeSpacesWrite))
	{
		spaces.GET("", controllers.EXTListSpaces)
		spaces.POST("", controllers.EXTCreateSpace)
		spaces.GET(":id", controllers.EXTGetSpace)
		spaces.PATCH(":id", controllers.EXTUpdateSpace)
		spaces.DELETE(":id", controllers.EXTDeleteSpace)

		spaces.GET(":id/members", controllers.EXTListSpaceMembers)
		spaces.POST(":id/members", controllers.EXTAddSpaceMember)
		spaces.PATCH(":id/members/:userId", controllers.EXTUpdateSpaceMemberRole)
		spaces.DELETE(":id/members/:userId", controllers.EXTRemoveSpaceMember)

		spaces.GET(":id/files", controllers.EXTListSpaceFiles)
		spaces.POST(":id/folders", controllers.EXTCreateSpaceFolder)
		spaces.POST(":id/upload", controllers.EXTSpaceUpload)
		spaces.GET(":id/download/:fileId", controllers.EXTSpaceDownloadFile)
		spaces.PATCH(":id/files/:fileId", controllers.EXTRenameSpaceFile)
		spaces.DELETE(":id/files/:fileId", controllers.EXTDeleteSpaceFile)
	}

	shares := auth.Group("shares", middleware.RequirePATScopeByMethod(pat.ScopeSharesRead, pat.ScopeSharesWrite))
	{
		shares.GET(":id/delivery", controllers.EXTGetShareDelivery)
		shares.PATCH(":id/delivery", controllers.EXTUpdateShareDelivery)
		shares.GET(":id/analytics", controllers.EXTGetShareAnalytics)
	}
}

// registerEXTMilestone4ARoutes registers native OIDC/OAuth2 auth, admin OIDC management,
// structured audit logs, storage scrub runs, observability/dead-letter queue APIs, and /metrics.
func registerEXTMilestone4ARoutes(r *gin.Engine, public *gin.RouterGroup, auth *gin.RouterGroup, dep dependency.Dep) {
	if public != nil {
		authOIDC := public.Group("auth/oidc")
		{
			authOIDC.GET("providers", controllers.EXTListPublicOIDCProviders)
			authOIDC.GET(":slug/start", controllers.EXTStartOIDCLogin)
			authOIDC.GET(":slug/callback", controllers.EXTOIDCCallback)
			authOIDC.POST("exchange", controllers.EXTExchangeOIDCCode)
		}
	}

	if auth != nil {
		adminM4A := auth.Group("admin", middleware.RejectPAT(), middleware.IsAdmin())
		{
			oidcAdmin := adminM4A.Group("oidc")
			{
				oidcAdmin.GET("providers", controllers.EXTAdminListOIDCProviders)
				oidcAdmin.POST("providers", controllers.EXTAdminCreateOIDCProvider)
				oidcAdmin.PATCH("providers/:id", controllers.EXTAdminUpdateOIDCProvider)
				oidcAdmin.DELETE("providers/:id", controllers.EXTAdminDeleteOIDCProvider)
				oidcAdmin.POST("discover", controllers.EXTAdminDiscoverOIDC)
			}

			adminM4A.GET("audit-logs", controllers.EXTAdminListAuditLogs)
			adminM4A.GET("audit-logs/export", controllers.EXTAdminExportAuditLogs)

			adminM4A.POST("storage/scrub", controllers.EXTAdminTriggerScrub)
			adminM4A.GET("storage/scrub/runs", controllers.EXTAdminListScrubRuns)
			adminM4A.GET("storage/scrub/runs/:id", controllers.EXTAdminGetScrubRun)

			adminM4A.GET("metrics", controllers.EXTAdminPrometheusMetrics)
			obs := adminM4A.Group("observability")
			{
				obs.GET("summary", controllers.EXTAdminObservabilitySummary)
				obs.POST("metrics-token", controllers.EXTAdminRotateMetricsToken)
				obs.GET("dead-letters", controllers.EXTAdminListDeadLetters)
				obs.POST("dead-letters/:id/retry", controllers.EXTAdminRetryDeadLetter)
				obs.POST("dead-letters/retry-batch", controllers.EXTAdminRetryDeadLettersBatch)
				obs.DELETE("dead-letters/:id", controllers.EXTAdminDeleteDeadLetter)
			}
		}
	}

	if r != nil {
		r.GET("/metrics", controllers.PrometheusMetricsHandler(dep))
	}
}

// registerEXTMilestone4BRoutes registers session-only Personal Access Token management
// and PAT/session-compatible developer CLI endpoints.
func registerEXTMilestone4BRoutes(sessionAuth *gin.RouterGroup, patAuth *gin.RouterGroup) {
	if sessionAuth != nil {
		tokens := sessionAuth.Group("tokens", middleware.RejectPAT())
		{
			tokens.GET("", controllers.EXTListPATs)
			tokens.POST("", controllers.EXTCreatePAT)
			tokens.DELETE(":id", controllers.EXTRevokePAT)
			tokens.GET("scopes", controllers.EXTListPATScopes)
		}
	}

	if patAuth != nil {
		cli := patAuth.Group("cli")
		{
			cli.GET("whoami", controllers.EXTCLIWhoAmI)
			cli.GET("ls", middleware.RequirePATScope(pat.ScopeFilesRead), controllers.EXTCLILs)
			cli.POST("mkdir", middleware.RequirePATScope(pat.ScopeFilesWrite), controllers.EXTCLIMkdir)
			cli.POST("upload", middleware.RequirePATScope(pat.ScopeFilesWrite), controllers.EXTCLIUpload)
			cli.GET("download", middleware.RequirePATScope(pat.ScopeFilesRead), controllers.EXTCLIDownload)
			cli.DELETE("rm", middleware.RequirePATScope(pat.ScopeFilesDelete), controllers.EXTCLIRm)
			cli.POST("share", middleware.RequirePATScope(pat.ScopeSharesWrite), controllers.EXTCLIShare)
		}
	}
}

// registerEXTMilestone5ARoutes registers cross-device reading progress sync,
// structured bookmarks/highlights/notes, and Frontmatter Markdown export endpoints.
func registerEXTMilestone5ARoutes(sessionAuth *gin.RouterGroup) {
	if sessionAuth == nil {
		return
	}
	reading := sessionAuth.Group("reading", middleware.RejectPAT())
	{
		reading.GET("progress", controllers.EXTGetReadingProgress)
		reading.PUT("progress", controllers.EXTUpsertReadingProgress)
		reading.GET("hub", controllers.EXTGetReadingHub)
		reading.GET("annotations", controllers.EXTListReadingAnnotations)
		reading.GET("annotations/all", controllers.EXTListAllReadingAnnotations)
		reading.POST("annotations", controllers.EXTCreateReadingAnnotation)
		reading.PATCH("annotations/:id", controllers.EXTUpdateReadingAnnotation)
		reading.DELETE("annotations/:id", controllers.EXTDeleteReadingAnnotation)
		reading.POST("annotations/export", controllers.EXTExportReadingAnnotations)
		reading.POST("annotations/export-all", controllers.EXTExportAllReadingAnnotations)
	}
}

// registerEXTMilestone6Routes registers Markdown document backlink & link-resolution APIs
// and opt-in folder auto-filing rule endpoints.
func registerEXTMilestone6Routes(auth *gin.RouterGroup) {
	if auth == nil {
		return
	}
	docs := auth.Group("docs", middleware.RequirePATScope(pat.ScopeFilesRead))
	{
		docs.GET("backlinks", controllers.EXTGetDocumentBacklinks)
		docs.GET("resolve", controllers.EXTResolveDocumentLink)
		docs.GET("graph", controllers.EXTGetDocumentGraph)
	}

	filing := auth.Group("filing-rules", middleware.RequirePATScopeByMethod(pat.ScopeFilesRead, pat.ScopeFilesWrite))
	{
		filing.GET("", controllers.EXTListFilingRules)
		filing.POST("", controllers.EXTCreateFilingRule)
		filing.POST("preview", controllers.EXTPreviewFilingRule)
		filing.PATCH(":id", controllers.EXTUpdateFilingRule)
		filing.DELETE(":id", controllers.EXTDeleteFilingRule)
	}
}

// registerEXTMilestone7Routes registers media timeline & map footprint endpoints
// alongside strictly opt-in OpenAI-compatible AI & OCR admin/user endpoints.
func registerEXTMilestone7Routes(sessionAuth *gin.RouterGroup, auth *gin.RouterGroup) {
	if auth != nil {
		media := auth.Group("media", middleware.RequirePATScope(pat.ScopeFilesRead))
		{
			media.GET("timeline", controllers.EXTGetMediaTimeline)
			media.GET("map-points", controllers.EXTGetMediaMapPoints)
		}
	}

	if sessionAuth != nil {
		aiGroup := sessionAuth.Group("ai", middleware.RejectPAT())
		{
			aiGroup.GET("status", controllers.EXTGetAIStatus)
			aiGroup.POST("summarize", controllers.EXTAISummarize)
			aiGroup.POST("tags", controllers.EXTAISuggestTags)
			aiGroup.POST("ask", controllers.EXTAIAsk)
		}

		adminIntel := sessionAuth.Group("admin/intelligence", middleware.RejectPAT(), middleware.IsAdmin())
		{
			adminIntel.GET("", controllers.EXTAdminGetIntelligenceConfig)
			adminIntel.PUT("", controllers.EXTAdminUpdateIntelligenceConfig)
			adminIntel.POST("test", controllers.EXTAdminTestIntelligenceConfig)
		}
	}
}

// registerEXTMilestone8Routes registers session-only client-side Zero-Knowledge Vault
// metadata and encrypted ciphertext blob endpoints, strictly forbidding PAT access.
func registerEXTMilestone8Routes(sessionAuth *gin.RouterGroup) {
	if sessionAuth == nil {
		return
	}
	vault := sessionAuth.Group("vault", middleware.RejectPAT())
	{
		vault.GET("", controllers.EXTGetVault)
		vault.POST("", controllers.EXTCreateVault)
		vault.PATCH("keys", controllers.EXTUpdateVaultKeys)
		vault.DELETE("", controllers.EXTDeleteVault)
		vault.GET("items", controllers.EXTListVaultItems)
		vault.POST("folders", controllers.EXTCreateVaultFolder)
		vault.POST("items", controllers.EXTUploadVaultItem)
		vault.GET("items/:id/blob", controllers.EXTDownloadVaultItemBlob)
		vault.PATCH("items/:id", controllers.EXTUpdateVaultItem)
		vault.DELETE("items/:id", controllers.EXTDeleteVaultItem)
	}
}

// registerEXTMilestone9Routes registers session-only active session management
// and admin anti-hotlink / bulk-download risk-control endpoints, strictly forbidding PATs.
func registerEXTMilestone9Routes(sessionAuth *gin.RouterGroup) {
	if sessionAuth == nil {
		return
	}
	sessions := sessionAuth.Group("sessions", middleware.RejectPAT())
	{
		sessions.GET("", controllers.EXTListMySessions)
		sessions.DELETE(":id", controllers.EXTRevokeMySession)
		sessions.POST("revoke-others", controllers.EXTRevokeOtherMySessions)
	}

	adminSec := sessionAuth.Group("admin", middleware.RejectPAT(), middleware.IsAdmin())
	{
		adminSec.GET("sessions", controllers.EXTAdminListSessions)
		adminSec.DELETE("sessions/:id", controllers.EXTAdminRevokeSession)
		adminSec.POST("sessions/revoke-user/:uid", controllers.EXTAdminRevokeUserSessions)

		adminSec.GET("security/risk-control", controllers.EXTAdminGetRiskControl)
		adminSec.PUT("security/risk-control", controllers.EXTAdminUpdateRiskControl)
		adminSec.POST("security/risk-control/test", controllers.EXTAdminTestRiskControl)

		adminLifecycle := adminSec.Group("lifecycle")
		{
			adminLifecycle.GET("policies", controllers.EXTAdminListLifecyclePolicies)
			adminLifecycle.POST("policies", controllers.EXTAdminCreateLifecyclePolicy)
			adminLifecycle.PUT("policies/:id", controllers.EXTAdminUpdateLifecyclePolicy)
			adminLifecycle.DELETE("policies/:id", controllers.EXTAdminDeleteLifecyclePolicy)
			adminLifecycle.POST("policies/:id/dry-run", controllers.EXTAdminDryRunLifecyclePolicy)
			adminLifecycle.POST("policies/:id/run", controllers.EXTAdminRunLifecyclePolicy)
			adminLifecycle.GET("runs", controllers.EXTAdminListLifecycleRuns)
		}
	}
}

// registerEXTMilestone10Routes registers Knowledge Hub file star endpoints backed by
// existing metadata (ext:starred = "1"), respecting PAT files:read/files:write scopes and path_prefix.
func registerEXTMilestone10Routes(patAuth *gin.RouterGroup) {
	if patAuth == nil {
		return
	}
	files := patAuth.Group("files")
	{
		files.POST("star", middleware.RequirePATScope(pat.ScopeFilesWrite), controllers.EXTStarFiles)
		files.DELETE("star", middleware.RequirePATScope(pat.ScopeFilesWrite), controllers.EXTUnstarFiles)
		files.GET("starred", middleware.RequirePATScope(pat.ScopeFilesRead), controllers.EXTListStarredFiles)
	}
}

// registerEXTMilestone11Routes registers file discussion comments, shared space activity timelines,
// and opt-in public share review comments & client picks endpoints.
func registerEXTMilestone11Routes(optionalAuth *gin.RouterGroup, patAuth *gin.RouterGroup) {
	if optionalAuth != nil {
		pubShares := optionalAuth.Group("shares")
		{
			pubShares.GET(":id/review", controllers.EXTGetPublicShareReview)
			pubShares.POST(":id/comments", controllers.EXTCreatePublicShareComment)
			pubShares.POST(":id/picks", controllers.EXTUpsertPublicSharePick)
			pubShares.DELETE(":id/picks", controllers.EXTDeletePublicSharePick)
		}
	}

	if patAuth != nil {
		files := patAuth.Group("files")
		{
			files.GET(":id/comments", middleware.RequirePATScope(pat.ScopeFilesRead), controllers.EXTListFileComments)
			files.POST(":id/comments", middleware.RequirePATScope(pat.ScopeFilesWrite), controllers.EXTCreateFileComment)
			files.PATCH(":id/comments/:comment_id/resolve", middleware.RequirePATScope(pat.ScopeFilesWrite), controllers.EXTResolveFileComment)
			files.DELETE(":id/comments/:comment_id", middleware.RequirePATScope(pat.ScopeFilesWrite), controllers.EXTDeleteFileComment)
		}

		spaces := patAuth.Group("spaces")
		{
			spaces.GET(":id/activities", middleware.RequirePATScope(pat.ScopeSpacesRead), controllers.EXTListSpaceActivities)
		}

		shares := patAuth.Group("shares")
		{
			shares.GET(":id/picks/summary", middleware.RequirePATScope(pat.ScopeSharesRead), controllers.EXTGetSharePicksSummary)
		}
	}
}

// registerEXTMilestone13Routes registers folder appearance/view preferences and structured
// asset metadata template endpoints backed by public metadata keys (zero schema change),
// enforcing PAT files:write scope and path_prefix boundaries.
func registerEXTMilestone13Routes(patAuth *gin.RouterGroup) {
	if patAuth == nil {
		return
	}
	folders := patAuth.Group("folders")
	{
		folders.PUT("preferences", middleware.RequirePATScope(pat.ScopeFilesWrite), controllers.EXTUpdateFolderPreferences)
	}
	files := patAuth.Group("files")
	{
		files.PUT("metadata-template", middleware.RequirePATScope(pat.ScopeFilesWrite), controllers.EXTUpdateFileMetadataTemplate)
	}
}

// registerEXTMilestone14Routes registers session-only administrator configuration snapshot
// export, read-only diff, and database/storage health inspection endpoints (PAT forbidden).
func registerEXTMilestone14Routes(sessionAuth *gin.RouterGroup) {
	if sessionAuth == nil {
		return
	}
	adminSnap := sessionAuth.Group("admin/snapshot", middleware.RejectPAT(), middleware.IsAdmin())
	{
		adminSnap.GET("export", controllers.EXTAdminExportSnapshot)
		adminSnap.POST("diff", controllers.EXTAdminDiffSnapshot)
		adminSnap.GET("health", controllers.EXTAdminSnapshotHealth)
	}
}

// registerEXTMilestone16Routes registers portable knowledge vault streaming export
// and sidebar quick-access folder pin endpoints (zero schema change), enforcing PAT
// scopes (files:read / files:write) and path_prefix boundaries.
func registerEXTMilestone16Routes(patAuth *gin.RouterGroup) {
	if patAuth == nil {
		return
	}
	knowledge := patAuth.Group("knowledge")
	{
		knowledge.POST("export-vault", middleware.RequirePATScope(pat.ScopeFilesRead), controllers.EXTExportKnowledgeVault)
	}
	folders := patAuth.Group("folders")
	{
		folders.GET("pinned", middleware.RequirePATScope(pat.ScopeFilesRead), controllers.EXTListPinnedFolders)
		folders.POST("pin", middleware.RequirePATScope(pat.ScopeFilesWrite), controllers.EXTPinFolders)
		folders.DELETE("pin", middleware.RequirePATScope(pat.ScopeFilesWrite), controllers.EXTUnpinFolders)
	}
}

// registerEXTMilestone17Routes registers live personal storage insights endpoints
// (zero schema change), enforcing PAT files:read scope and path_prefix boundaries
// while strictly excluding zero-knowledge /vault paths.
func registerEXTMilestone17Routes(patAuth *gin.RouterGroup) {
	if patAuth == nil {
		return
	}
	storage := patAuth.Group("storage")
	{
		storage.GET("insights", middleware.RequirePATScope(pat.ScopeFilesRead), controllers.EXTGetStorageInsights)
	}
}
