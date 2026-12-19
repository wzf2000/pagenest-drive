package controllers

import (
	"net/http"
	"strings"

	"github.com/gin-gonic/gin"
	"github.com/wzf2000/pagenest-drive/pkg/serializer"
	"github.com/wzf2000/pagenest-drive/service/ext"
)

func EXTGetDocumentBacklinks(c *gin.Context) {
	fileID := strings.TrimSpace(c.Query("file_id"))
	res, err := ext.GetDocumentBacklinks(c.Request.Context(), fileID)
	if err != nil {
		c.JSON(http.StatusOK, serializer.Err(c, err))
		return
	}
	c.JSON(http.StatusOK, serializer.Response{Data: res})
}

func EXTResolveDocumentLink(c *gin.Context) {
	query := strings.TrimSpace(c.Query("target"))
	if query == "" {
		query = strings.TrimSpace(c.Query("q"))
	}
	fromURI := strings.TrimSpace(c.Query("from_uri"))
	res, err := ext.ResolveDocumentLink(c.Request.Context(), query, fromURI)
	if err != nil {
		c.JSON(http.StatusOK, serializer.Err(c, err))
		return
	}
	c.JSON(http.StatusOK, serializer.Response{Data: res})
}

func EXTGetDocumentGraph(c *gin.Context) {
	res, err := ext.GetDocumentGraph(c.Request.Context())
	if err != nil {
		c.JSON(http.StatusOK, serializer.Err(c, err))
		return
	}
	c.JSON(http.StatusOK, serializer.Response{Data: res})
}
