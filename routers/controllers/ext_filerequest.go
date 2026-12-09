package controllers

import (
	"net/http"
	"strconv"

	"github.com/cloudreve/Cloudreve/v4/pkg/serializer"
	"github.com/cloudreve/Cloudreve/v4/service/ext"
	"github.com/gin-gonic/gin"
)

func parseEXTPagination(c *gin.Context) (int, int) {
	page, _ := strconv.Atoi(c.DefaultQuery("page", "1"))
	pageSize, _ := strconv.Atoi(c.DefaultQuery("page_size", "20"))
	if page < 1 {
		page = 1
	}
	if pageSize <= 0 || pageSize > 100 {
		pageSize = 20
	}
	return page, pageSize
}

func EXTListFileRequests(c *gin.Context) {
	page, pageSize := parseEXTPagination(c)
	res, err := ext.ListFileRequests(c.Request.Context(), c.Query("file_uri"), page, pageSize)
	if err != nil {
		c.JSON(http.StatusOK, serializer.Err(c, err))
		return
	}
	c.JSON(http.StatusOK, serializer.Response{Data: res})
}

func EXTCreateFileRequest(c *gin.Context) {
	var req ext.CreateFileRequestInput
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusOK, serializer.Err(c, serializer.NewError(serializer.CodeParamErr, "Invalid file request payload", err)))
		return
	}
	res, err := ext.CreateFileRequest(c.Request.Context(), &req)
	if err != nil {
		c.JSON(http.StatusOK, serializer.Err(c, err))
		return
	}
	c.JSON(http.StatusOK, serializer.Response{Data: res})
}

func EXTGetFileRequest(c *gin.Context) {
	res, err := ext.GetFileRequest(c.Request.Context(), c.Param("id"))
	if err != nil {
		c.JSON(http.StatusOK, serializer.Err(c, err))
		return
	}
	c.JSON(http.StatusOK, serializer.Response{Data: res})
}

func EXTUpdateFileRequest(c *gin.Context) {
	var req ext.UpdateFileRequestInput
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusOK, serializer.Err(c, serializer.NewError(serializer.CodeParamErr, "Invalid file request update payload", err)))
		return
	}
	res, err := ext.UpdateFileRequest(c.Request.Context(), c.Param("id"), &req)
	if err != nil {
		c.JSON(http.StatusOK, serializer.Err(c, err))
		return
	}
	c.JSON(http.StatusOK, serializer.Response{Data: res})
}

func EXTDeleteFileRequest(c *gin.Context) {
	if err := ext.DeleteFileRequest(c.Request.Context(), c.Param("id")); err != nil {
		c.JSON(http.StatusOK, serializer.Err(c, err))
		return
	}
	c.JSON(http.StatusOK, serializer.Response{})
}

func EXTListFileRequestSubmissions(c *gin.Context) {
	page, pageSize := parseEXTPagination(c)
	res, err := ext.ListFileRequestSubmissions(c.Request.Context(), c.Param("id"), page, pageSize)
	if err != nil {
		c.JSON(http.StatusOK, serializer.Err(c, err))
		return
	}
	c.JSON(http.StatusOK, serializer.Response{Data: res})
}

func EXTGetPublicCollect(c *gin.Context) {
	res, err := ext.GetPublicFileRequestInfo(c.Request.Context(), c.Param("token"), c.GetHeader("X-Collect-Password"))
	if err != nil {
		c.JSON(http.StatusOK, serializer.Err(c, err))
		return
	}
	c.JSON(http.StatusOK, serializer.Response{Data: res})
}

func EXTUnlockPublicCollect(c *gin.Context) {
	var req ext.UnlockFileRequestInput
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusOK, serializer.Err(c, serializer.NewError(serializer.CodeParamErr, "Password is required", err)))
		return
	}
	res, err := ext.UnlockPublicFileRequest(c.Request.Context(), c.Param("token"), req.Password)
	if err != nil {
		c.JSON(http.StatusOK, serializer.Err(c, err))
		return
	}
	c.JSON(http.StatusOK, serializer.Response{Data: res})
}

func EXTPublicCollectUpload(c *gin.Context) {
	res, err := ext.CollectPublicUpload(c, c.Param("token"))
	if err != nil {
		c.JSON(http.StatusOK, serializer.Err(c, err))
		return
	}
	c.JSON(http.StatusOK, serializer.Response{Data: res})
}
