package share

import (
	"github.com/wzf2000/pagenest-drive/application/dependency"
	"github.com/wzf2000/pagenest-drive/inventory"
	"github.com/wzf2000/pagenest-drive/pkg/filemanager/fs"
	"github.com/wzf2000/pagenest-drive/pkg/filemanager/manager"
	"github.com/wzf2000/pagenest-drive/pkg/serializer"
	"github.com/gin-gonic/gin"
)

type EXTShareShortcutService struct {
	URI string `json:"uri" binding:"required,max=65535"`
}

func (s *EXTShareShortcutService) Save(c *gin.Context) (*manager.EXTShareShortcut, error) {
	uri, err := fs.NewUriFromString(s.URI)
	if err != nil {
		return nil, serializer.NewError(serializer.CodeParamErr, "Invalid share URI", nil)
	}
	return manager.SaveEXTShareShortcut(c, dependency.FromContext(c), inventory.UserFromContext(c), uri)
}
