package routers

import (
	"net/http"

	"github.com/cloudreve/Cloudreve/v4/application/constants"
	"github.com/cloudreve/Cloudreve/v4/middleware"
	"github.com/cloudreve/Cloudreve/v4/routers/controllers"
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
				"collaboration_acl":       false,
				"oidc_login":              false,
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

	fr := auth.Group("file-requests")
	{
		fr.GET("", controllers.EXTListFileRequests)
		fr.POST("", controllers.EXTCreateFileRequest)
		fr.GET(":id", controllers.EXTGetFileRequest)
		fr.PATCH(":id", controllers.EXTUpdateFileRequest)
		fr.DELETE(":id", controllers.EXTDeleteFileRequest)
		fr.GET(":id/submissions", controllers.EXTListFileRequestSubmissions)
	}

	adminHooks := auth.Group("admin/webhooks", middleware.IsAdmin())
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
func registerEXTSearchSmartViewsAndDedupRoutes(auth *gin.RouterGroup) {
	searchGroup := auth.Group("search")
	{
		searchGroup.GET("fulltext", controllers.EXTFullTextSearch)
		searchGroup.POST("reindex", controllers.EXTTriggerSearchReindex)
		searchGroup.GET("stats", controllers.EXTGetSearchStats)
	}

	smartViews := auth.Group("smart-views")
	{
		smartViews.GET("", controllers.EXTListSmartViews)
		smartViews.POST("", controllers.EXTCreateSmartView)
		smartViews.POST("preview", controllers.EXTPreviewSmartViewFiles)
		smartViews.PATCH(":id", controllers.EXTUpdateSmartView)
		smartViews.DELETE(":id", controllers.EXTDeleteSmartView)
		smartViews.GET(":id/files", controllers.EXTListSmartViewFiles)
	}

	duplicates := auth.Group("duplicates")
	{
		duplicates.GET("", controllers.EXTListDuplicates)
		duplicates.POST("clean", controllers.EXTCleanDuplicates)
	}
}
