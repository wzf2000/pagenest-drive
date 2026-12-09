package controllers

import (
	"net/http"
	"strconv"
	"strings"

	"github.com/gin-gonic/gin"
	"github.com/wzf2000/pagenest-drive/pkg/serializer"
	"github.com/wzf2000/pagenest-drive/service/ext"
)

func EXTGetReadingProgress(c *gin.Context) {
	fileID := strings.TrimSpace(c.Query("file_id"))
	var fileIDs []string
	if raw := strings.TrimSpace(c.Query("file_ids")); raw != "" {
		fileIDs = strings.Split(raw, ",")
	}
	limit, _ := strconv.Atoi(c.Query("limit"))
	res, err := ext.GetReadingProgress(c.Request.Context(), fileID, fileIDs, limit)
	if err != nil {
		c.JSON(http.StatusOK, serializer.Err(c, err))
		return
	}
	c.JSON(http.StatusOK, serializer.Response{Data: res})
}

func EXTUpsertReadingProgress(c *gin.Context) {
	var req ext.UpsertReadingProgressInput
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusOK, serializer.Err(c, serializer.NewError(serializer.CodeParamErr, "Invalid reading progress payload", err)))
		return
	}
	res, err := ext.UpsertReadingProgress(c.Request.Context(), &req)
	if err != nil {
		c.JSON(http.StatusOK, serializer.Err(c, err))
		return
	}
	c.JSON(http.StatusOK, serializer.Response{Data: res})
}

func EXTListReadingAnnotations(c *gin.Context) {
	fileID := strings.TrimSpace(c.Query("file_id"))
	keyword := strings.TrimSpace(c.Query("q"))
	limit, _ := strconv.Atoi(c.Query("limit"))
	res, err := ext.ListReadingAnnotations(c.Request.Context(), fileID, keyword, limit)
	if err != nil {
		c.JSON(http.StatusOK, serializer.Err(c, err))
		return
	}
	c.JSON(http.StatusOK, serializer.Response{Data: res})
}

func EXTCreateReadingAnnotation(c *gin.Context) {
	var req ext.CreateReadingAnnotationInput
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusOK, serializer.Err(c, serializer.NewError(serializer.CodeParamErr, "Invalid annotation payload", err)))
		return
	}
	res, err := ext.CreateReadingAnnotation(c.Request.Context(), &req)
	if err != nil {
		c.JSON(http.StatusOK, serializer.Err(c, err))
		return
	}
	c.JSON(http.StatusOK, serializer.Response{Data: res})
}

func EXTUpdateReadingAnnotation(c *gin.Context) {
	var req ext.UpdateReadingAnnotationInput
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusOK, serializer.Err(c, serializer.NewError(serializer.CodeParamErr, "Invalid annotation update payload", err)))
		return
	}
	res, err := ext.UpdateReadingAnnotation(c.Request.Context(), c.Param("id"), &req)
	if err != nil {
		c.JSON(http.StatusOK, serializer.Err(c, err))
		return
	}
	c.JSON(http.StatusOK, serializer.Response{Data: res})
}

func EXTDeleteReadingAnnotation(c *gin.Context) {
	if err := ext.DeleteReadingAnnotation(c.Request.Context(), c.Param("id")); err != nil {
		c.JSON(http.StatusOK, serializer.Err(c, err))
		return
	}
	c.JSON(http.StatusOK, serializer.Response{})
}

func EXTExportReadingAnnotations(c *gin.Context) {
	var req ext.ExportReadingAnnotationsInput
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusOK, serializer.Err(c, serializer.NewError(serializer.CodeParamErr, "Invalid export payload", err)))
		return
	}
	res, err := ext.ExportReadingAnnotations(c.Request.Context(), &req)
	if err != nil {
		c.JSON(http.StatusOK, serializer.Err(c, err))
		return
	}
	c.JSON(http.StatusOK, serializer.Response{Data: res})
}
