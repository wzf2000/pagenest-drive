package controllers

import (
	"net/http"
	"strings"

	"github.com/gin-gonic/gin"
	"github.com/wzf2000/pagenest-drive/pkg/serializer"
	"github.com/wzf2000/pagenest-drive/service/ext"
)

func EXTListFilingRules(c *gin.Context) {
	folderURI := strings.TrimSpace(c.Query("folder_uri"))
	res, err := ext.ListFilingRules(c.Request.Context(), folderURI)
	if err != nil {
		c.JSON(http.StatusOK, serializer.Err(c, err))
		return
	}
	c.JSON(http.StatusOK, serializer.Response{Data: res})
}

func EXTCreateFilingRule(c *gin.Context) {
	var req ext.CreateFilingRuleInput
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusOK, serializer.Err(c, serializer.NewError(serializer.CodeParamErr, "Invalid filing rule payload", err)))
		return
	}
	res, err := ext.CreateFilingRule(c.Request.Context(), &req)
	if err != nil {
		c.JSON(http.StatusOK, serializer.Err(c, err))
		return
	}
	c.JSON(http.StatusOK, serializer.Response{Data: res})
}

func EXTUpdateFilingRule(c *gin.Context) {
	var req ext.UpdateFilingRuleInput
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusOK, serializer.Err(c, serializer.NewError(serializer.CodeParamErr, "Invalid filing rule update payload", err)))
		return
	}
	res, err := ext.UpdateFilingRule(c.Request.Context(), c.Param("id"), &req)
	if err != nil {
		c.JSON(http.StatusOK, serializer.Err(c, err))
		return
	}
	c.JSON(http.StatusOK, serializer.Response{Data: res})
}

func EXTDeleteFilingRule(c *gin.Context) {
	if err := ext.DeleteFilingRule(c.Request.Context(), c.Param("id")); err != nil {
		c.JSON(http.StatusOK, serializer.Err(c, err))
		return
	}
	c.JSON(http.StatusOK, serializer.Response{})
}

func EXTPreviewFilingRule(c *gin.Context) {
	var req ext.PreviewFilingRuleInput
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusOK, serializer.Err(c, serializer.NewError(serializer.CodeParamErr, "Invalid filing rule preview payload", err)))
		return
	}
	res, err := ext.PreviewFilingRule(c.Request.Context(), &req)
	if err != nil {
		c.JSON(http.StatusOK, serializer.Err(c, err))
		return
	}
	c.JSON(http.StatusOK, serializer.Response{Data: res})
}
