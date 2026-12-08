package routers

import (
	"net/http"

	"github.com/cloudreve/Cloudreve/v4/application/constants"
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
