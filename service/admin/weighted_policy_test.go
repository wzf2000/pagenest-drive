package admin

import (
	"context"
	"errors"
	"net/http/httptest"
	"testing"

	"github.com/wzf2000/pagenest-drive/ent"
	"github.com/wzf2000/pagenest-drive/inventory"
	"github.com/wzf2000/pagenest-drive/pkg/boolset"
	"github.com/wzf2000/pagenest-drive/pkg/serializer"
	"github.com/gin-gonic/gin"
)

func TestEXTWeightedPolicyGroupConfigurationRequiresAdministrator(t *testing.T) {
	for _, admin := range []bool{false, true} {
		t.Run(map[bool]string{false: "ordinary-cannot-change-or-clear", true: "administrator-empty-legacy-settings"}[admin], func(t *testing.T) {
			permissions := &boolset.BooleanSet{}
			boolset.Set(0, admin, permissions)
			actor := &ent.User{ID: 17, Edges: ent.UserEdges{Group: &ent.Group{Permissions: permissions}}}
			r := gin.New()
			r.ContextWithFallback = true
			var got error
			r.POST("/test", func(c *gin.Context) {
				// No client is provided: denied callers must never reach inventory.
				got = validateEXTGroupPolicySettings(c, nil, &ent.Group{ID: 4})
			})
			request := httptest.NewRequest("POST", "/test", nil).WithContext(context.WithValue(context.Background(), inventory.UserCtx{}, actor))
			r.ServeHTTP(httptest.NewRecorder(), request)
			if admin {
				if got != nil {
					t.Fatal(got)
				}
			} else {
				var app serializer.AppError
				if !errors.As(got, &app) || app.ErrCode() != serializer.CodeNoPermissionErr {
					t.Fatal("ordinary group configuration was not rejected", got)
				}
			}
		})
	}
}
