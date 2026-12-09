package user

import (
	"context"
	"github.com/wzf2000/pagenest-drive/application/dependency"
	"github.com/wzf2000/pagenest-drive/ent"
	"github.com/wzf2000/pagenest-drive/inventory"
	"github.com/wzf2000/pagenest-drive/pkg/filemanager/fs"
	"github.com/wzf2000/pagenest-drive/pkg/filemanager/manager"
	"github.com/wzf2000/pagenest-drive/pkg/hashid"
	"github.com/wzf2000/pagenest-drive/pkg/serializer"
	"github.com/gin-gonic/gin"
	"github.com/samber/lo"
)

func GetUser(c *gin.Context) (*ent.User, error) {
	uid := hashid.FromContext(c)
	dep := dependency.FromContext(c)
	userClient := dep.UserClient()
	ctx := context.WithValue(c, inventory.LoadUserGroup{}, true)
	u, err := userClient.GetActiveByID(ctx, uid)
	if ent.IsNotFound(err) {
		// Non-active profiles must have the same public result as missing users.
		return nil, serializer.NewError(serializer.CodeNotFound, "User not found", nil)
	}
	return u, err
}

func GetUserCapacity(c *gin.Context) (*fs.Capacity, error) {
	user := inventory.UserFromContext(c)
	dep := dependency.FromContext(c)
	m := manager.NewFileManager(dep, user)
	defer m.Recycle()

	return m.Capacity(c)
}

type (
	SearchUserService struct {
		Keyword string `form:"keyword" binding:"required,min=2"`
	}
	SearchUserParamCtx struct{}
)

const resultLimit = 10

func (s *SearchUserService) Search(c *gin.Context) ([]*ent.User, error) {
	dep := dependency.FromContext(c)
	userClient := dep.UserClient()
	res, err := userClient.SearchActive(c, resultLimit, s.Keyword)
	if err != nil {
		return nil, serializer.NewError(serializer.CodeDBError, "Failed to search user", err)
	}

	return res, nil
}

// ListAllGroups lists all groups.
func ListAllGroups(c *gin.Context) ([]*ent.Group, error) {
	dep := dependency.FromContext(c)
	groupClient := dep.GroupClient()
	res, err := groupClient.ListAll(c)
	if err != nil {
		return nil, serializer.NewError(serializer.CodeDBError, "Failed to list all groups", err)
	}

	res = lo.Filter(res, func(g *ent.Group, index int) bool {
		return g.ID != inventory.AnonymousGroupID
	})

	return res, nil
}
