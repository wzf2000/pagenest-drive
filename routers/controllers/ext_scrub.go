package controllers

import (
	"errors"
	"io"
	"net/http"

	"github.com/cloudreve/Cloudreve/v4/pkg/serializer"
	"github.com/cloudreve/Cloudreve/v4/service/ext"
	"github.com/gin-gonic/gin"
)

func EXTAdminTriggerScrub(c *gin.Context) {
	var req ext.TriggerScrubInput
	if err := c.ShouldBindJSON(&req); err != nil && !errors.Is(err, io.EOF) {
		c.JSON(http.StatusOK, serializer.Err(c, serializer.NewError(serializer.CodeParamErr, "Invalid scrub payload", err)))
		return
	}
	res, err := ext.TriggerScrub(c.Request.Context(), &req)
	if err != nil {
		c.JSON(http.StatusOK, serializer.Err(c, err))
		return
	}
	c.JSON(http.StatusOK, serializer.Response{Data: res})
}

func EXTAdminListScrubRuns(c *gin.Context) {
	page, pageSize := parseEXTPagination(c)
	res, err := ext.ListScrubRuns(c.Request.Context(), page, pageSize)
	if err != nil {
		c.JSON(http.StatusOK, serializer.Err(c, err))
		return
	}
	c.JSON(http.StatusOK, serializer.Response{Data: res})
}

func EXTAdminGetScrubRun(c *gin.Context) {
	res, err := ext.GetScrubRun(c.Request.Context(), c.Param("id"))
	if err != nil {
		c.JSON(http.StatusOK, serializer.Err(c, err))
		return
	}
	c.JSON(http.StatusOK, serializer.Response{Data: res})
}
