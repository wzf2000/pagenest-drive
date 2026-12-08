//go:build linux && go1.24

package routers

import (
	"errors"
	"os"

	"github.com/cloudreve/Cloudreve/v4/application/dependency"
	"github.com/cloudreve/Cloudreve/v4/pkg/conf"
	"github.com/cloudreve/Cloudreve/v4/pkg/filemanager/manager"
	"github.com/gin-gonic/gin"
)

var ErrRetainedRouterUnavailable = errors.New("explicit retained router runtime is unavailable")

// InitRetainedRouter composes the same master route tree using a caller-owned
// retained runtime. It never opens, starts, or closes that runtime, consults a
// ticket from a request, or falls back to the legacy environment selector.
// A caller must own successful runtime composition, listener lifecycle and
// scheduling. Do not call both router constructors for the same listener.
func InitRetainedRouter(dep dependency.Dep, runtime *manager.ReloadRuntime) (*gin.Engine, error) {
	if dep == nil || runtime == nil {
		return nil, ErrRetainedRouterUnavailable
	}
	if _, legacy := os.LookupEnv(reloadRootEnvironment); legacy {
		// os.LookupEnv is deliberate: an empty legacy opt-in is also a
		// request for a different runtime, not permission to fall back.
		return nil, ErrRetainedRouterUnavailable
	}
	if err := runtime.VerifyRetainedRouterDependency(dep); err != nil {
		return nil, ErrRetainedRouterUnavailable
	}
	if cfg := dep.ConfigProvider(); cfg == nil || cfg.System() == nil || cfg.System().Mode != conf.MasterMode {
		return nil, ErrRetainedRouterUnavailable
	}
	if !runtime.RetainedRouterReady() {
		return nil, ErrRetainedRouterUnavailable
	}
	router := initMasterRouterWithReload(dep, retainedRouterRegistrar(runtime, runtime.RetainedRouterReady))
	if !runtime.RetainedRouterReady() {
		return nil, ErrRetainedRouterUnavailable
	}
	return router, nil
}

func retainedRouterRegistrar(runtime *manager.ReloadRuntime, ready func() bool) func(*gin.RouterGroup) {
	return func(file *gin.RouterGroup) {
		registerEXTReloadUploadRuntime(file, runtime, func() error {
			if runtime == nil || ready == nil || !ready() {
				return ErrRetainedRouterUnavailable
			}
			return nil
		})
	}
}
