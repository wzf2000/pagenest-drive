package controllers

import (
	"net/http"
	"strings"

	"github.com/gin-gonic/gin"
	"github.com/wzf2000/pagenest-drive/pkg/serializer"
	"github.com/wzf2000/pagenest-drive/service/ext"
)

func EXTListPinnedFolders(c *gin.Context) {
	res, err := ext.ListPinnedFolders(c.Request.Context())
	if err != nil {
		c.JSON(http.StatusOK, serializer.Err(c, err))
		return
	}
	c.JSON(http.StatusOK, serializer.Response{Data: res})
}

func EXTPinFolders(c *gin.Context) {
	var req ext.FolderPinInput
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusOK, serializer.Err(c, serializer.NewError(serializer.CodeParamErr, "Invalid folder pin payload", err)))
		return
	}
	res, err := ext.PinFolders(c.Request.Context(), &req)
	if err != nil {
		c.JSON(http.StatusOK, serializer.Err(c, err))
		return
	}
	c.JSON(http.StatusOK, serializer.Response{Data: res})
}

func EXTUnpinFolders(c *gin.Context) {
	var req ext.FolderPinInput
	if err := c.ShouldBindJSON(&req); err != nil {
		req = ext.FolderPinInput{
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
			c.JSON(http.StatusOK, serializer.Err(c, serializer.NewError(serializer.CodeParamErr, "Invalid folder unpin payload", err)))
			return
		}
	}
	res, err := ext.UnpinFolders(c.Request.Context(), &req)
	if err != nil {
		c.JSON(http.StatusOK, serializer.Err(c, err))
		return
	}
	c.JSON(http.StatusOK, serializer.Response{Data: res})
}
