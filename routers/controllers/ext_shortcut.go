package controllers

import (
	"github.com/wzf2000/pagenest-drive/pkg/serializer"
	"github.com/wzf2000/pagenest-drive/service/share"
	"github.com/gin-gonic/gin"
)

func EXTShareShortcut(c *gin.Context) {
	var request share.EXTShareShortcutService
	if err := c.ShouldBindJSON(&request); err != nil {
		c.JSON(200, serializer.Err(c, serializer.NewError(serializer.CodeParamErr, "Invalid shortcut request", nil)))
		return
	}
	result, err := request.Save(c)
	if err != nil {
		c.JSON(200, serializer.Err(c, err))
		return
	}
	c.JSON(200, serializer.Response{Data: result})
}
