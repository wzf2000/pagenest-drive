package controllers

import (
	"net/http"

	"github.com/cloudreve/Cloudreve/v4/inventory/types"
	"github.com/cloudreve/Cloudreve/v4/pkg/serializer"
	"github.com/cloudreve/Cloudreve/v4/service/ext"
	"github.com/gin-gonic/gin"
)

type extPreviewSmartViewBody struct {
	Query *types.SmartViewQuery `json:"query"`
}

func EXTListSmartViews(c *gin.Context) {
	res, err := ext.ListSmartViews(c.Request.Context())
	if err != nil {
		c.JSON(http.StatusOK, serializer.Err(c, err))
		return
	}
	c.JSON(http.StatusOK, serializer.Response{Data: res})
}

func EXTCreateSmartView(c *gin.Context) {
	var req ext.CreateSmartViewInput
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusOK, serializer.Err(c, serializer.NewError(serializer.CodeParamErr, "Invalid smart view payload", err)))
		return
	}
	res, err := ext.CreateSmartView(c.Request.Context(), &req)
	if err != nil {
		c.JSON(http.StatusOK, serializer.Err(c, err))
		return
	}
	c.JSON(http.StatusOK, serializer.Response{Data: res})
}

func EXTUpdateSmartView(c *gin.Context) {
	var req ext.UpdateSmartViewInput
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusOK, serializer.Err(c, serializer.NewError(serializer.CodeParamErr, "Invalid smart view update payload", err)))
		return
	}
	res, err := ext.UpdateSmartView(c.Request.Context(), c.Param("id"), &req)
	if err != nil {
		c.JSON(http.StatusOK, serializer.Err(c, err))
		return
	}
	c.JSON(http.StatusOK, serializer.Response{Data: res})
}

func EXTDeleteSmartView(c *gin.Context) {
	if err := ext.DeleteSmartView(c.Request.Context(), c.Param("id")); err != nil {
		c.JSON(http.StatusOK, serializer.Err(c, err))
		return
	}
	c.JSON(http.StatusOK, serializer.Response{})
}

func EXTListSmartViewFiles(c *gin.Context) {
	page, pageSize := parseEXTPagination(c)
	res, err := ext.ListSmartViewFiles(c.Request.Context(), c.Param("id"), page, pageSize)
	if err != nil {
		c.JSON(http.StatusOK, serializer.Err(c, err))
		return
	}
	c.JSON(http.StatusOK, serializer.Response{Data: res})
}

func EXTPreviewSmartViewFiles(c *gin.Context) {
	page, pageSize := parseEXTPagination(c)
	var body extPreviewSmartViewBody
	if err := c.ShouldBindJSON(&body); err != nil {
		c.JSON(http.StatusOK, serializer.Err(c, serializer.NewError(serializer.CodeParamErr, "Invalid smart view preview payload", err)))
		return
	}
	res, err := ext.PreviewSmartViewFiles(c.Request.Context(), body.Query, page, pageSize)
	if err != nil {
		c.JSON(http.StatusOK, serializer.Err(c, err))
		return
	}
	c.JSON(http.StatusOK, serializer.Response{Data: res})
}
