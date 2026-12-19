package controllers

import (
	"net/http"
	"strconv"
	"strings"

	"github.com/gin-gonic/gin"
	"github.com/wzf2000/pagenest-drive/pkg/serializer"
	"github.com/wzf2000/pagenest-drive/service/ext"
)

func EXTStarFiles(c *gin.Context) {
	var req ext.StarFilesInput
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusOK, serializer.Err(c, serializer.NewError(serializer.CodeParamErr, "Invalid star payload", err)))
		return
	}
	res, err := ext.StarFiles(c.Request.Context(), &req)
	if err != nil {
		c.JSON(http.StatusOK, serializer.Err(c, err))
		return
	}
	c.JSON(http.StatusOK, serializer.Response{Data: res})
}

func EXTUnstarFiles(c *gin.Context) {
	var req ext.StarFilesInput
	if err := c.ShouldBindJSON(&req); err != nil {
		// Allow query parameters fallback for DELETE clients that omit JSON bodies.
		req = ext.StarFilesInput{
			FileID: strings.TrimSpace(c.Query("file_id")),
			URI:    strings.TrimSpace(c.Query("uri")),
		}
		if rawIDs := strings.TrimSpace(c.Query("file_ids")); rawIDs != "" {
			req.FileIDs = strings.Split(rawIDs, ",")
		}
		if rawURIs := strings.TrimSpace(c.Query("uris")); rawURIs != "" {
			req.URIs = strings.Split(rawURIs, ",")
		}
		if req.FileID == "" && len(req.FileIDs) == 0 && req.URI == "" && len(req.URIs) == 0 {
			c.JSON(http.StatusOK, serializer.Err(c, serializer.NewError(serializer.CodeParamErr, "Invalid unstar payload", err)))
			return
		}
	}
	res, err := ext.UnstarFiles(c.Request.Context(), &req)
	if err != nil {
		c.JSON(http.StatusOK, serializer.Err(c, err))
		return
	}
	c.JSON(http.StatusOK, serializer.Response{Data: res})
}

func EXTListStarredFiles(c *gin.Context) {
	page, _ := strconv.Atoi(c.Query("page"))
	pageSize, _ := strconv.Atoi(c.Query("page_size"))
	sortBy := strings.TrimSpace(c.Query("sort"))
	order := strings.TrimSpace(c.Query("order"))
	res, err := ext.ListStarredFiles(c.Request.Context(), page, pageSize, sortBy, order)
	if err != nil {
		c.JSON(http.StatusOK, serializer.Err(c, err))
		return
	}
	c.JSON(http.StatusOK, serializer.Response{Data: res})
}
