//go:build linux && go1.24

package routers

import (
	"bytes"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
)

func TestReloadRoutesAreAbsentWithoutExplicitEnable(t *testing.T) {
	t.Setenv(reloadRootEnvironment, "")
	if err := os.Unsetenv(reloadRootEnvironment); err != nil {
		t.Fatal(err)
	}
	router := gin.New()
	registerEXTReloadUpload(nil, router.Group("/file")) // must not use DB or dependencies
	if routes := router.Routes(); len(routes) != 0 {
		t.Fatalf("default-off feature registered %v", routes)
	}
}

func TestReloadJSONBoundsAndDoesNotEchoInternalFailures(t *testing.T) {
	input := func(raw, mime string) bool {
		c, _ := gin.CreateTestContext(httptest.NewRecorder())
		c.Request = httptest.NewRequest(http.MethodPost, "/private", strings.NewReader(raw))
		c.Request.Header.Set("Content-Type", mime)
		var target struct {
			N int `json:"n"`
		}
		return decodeReloadJSON(c, &target, 64) && target.N == 21
	}
	if !input(`{"n":21}`, "application/json; charset=UTF-8") {
		t.Fatal("exact command was refused")
	}
	for _, invalid := range []string{`{"n":21,"foreign":true}`, `{"n":21}{}`, "\u003c/html\u003e", `{"n":21}` + strings.Repeat(" ", 65)} {
		if input(invalid, "application/json") {
			t.Fatalf("invalid body accepted: %.64s", invalid)
		}
	}
	if input(`{"n":21}`, "text/plain") {
		t.Fatal("unexpected content type admitted")
	}
	out := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(out)
	reloadReply(c, map[string]string{"private": "secret-data"}, errors.New("directory-or-db-error-must-not-escape"))
	if out.Code != 200 || !bytes.Contains(out.Body.Bytes(), []byte(`"code":40011`)) || bytes.Contains(out.Body.Bytes(), []byte("secret-data")) ||
		bytes.Contains(out.Body.Bytes(), []byte("must-not-escape")) {
		t.Fatalf("bad public refusal %s", out.Body.String())
	}
}
