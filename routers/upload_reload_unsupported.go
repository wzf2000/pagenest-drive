//go:build !linux || !go1.24

package routers

import (
	"os"

	"github.com/cloudreve/Cloudreve/v4/application/dependency"
	"github.com/gin-gonic/gin"
)

func registerEXTReloadUpload(dep dependency.Dep, _ *gin.RouterGroup) {
	if _, set := os.LookupEnv("EXT_UPLOAD_RELOAD_LOCAL_ROOT"); set {
		dep.Logger().Panic("Negotiated local upload requires the Linux Go 1.24+ build")
	}
}
