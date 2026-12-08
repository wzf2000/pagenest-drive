package routers

import (
	"testing"

	"github.com/gin-gonic/gin"
)

func TestStandardCandidateNeverRegistersLegacyReload(t *testing.T) {
	for _, value := range []string{"", "/test-do-not-open-legacy-root"} {
		t.Setenv(reloadRootEnvironment, value)
		router := gin.New()
		// A nil dependency ensures the registrar cannot touch SQL, storage,
		// authentication, diagnostics, or request middleware to pass the test.
		registerEXTReloadUpload(nil, router.Group("/file"))
		if len(router.Routes()) != 0 {
			t.Fatal("legacy upload routes registered in the default-off candidate")
		}
	}
}
