package controllers

import (
	"github.com/cloudreve/Cloudreve/v4/pkg/serializer"
	"github.com/cloudreve/Cloudreve/v4/service/share"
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
