package share

import (
	"github.com/cloudreve/Cloudreve/v4/application/dependency"
	"github.com/cloudreve/Cloudreve/v4/inventory"
	"github.com/cloudreve/Cloudreve/v4/pkg/filemanager/fs"
	"github.com/cloudreve/Cloudreve/v4/pkg/filemanager/manager"
	"github.com/cloudreve/Cloudreve/v4/pkg/serializer"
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
