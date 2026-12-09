package controllers

import (
	"net/http"
	"strconv"

	"github.com/wzf2000/pagenest-drive/pkg/serializer"
	"github.com/wzf2000/pagenest-drive/service/ext"
	"github.com/gin-gonic/gin"
)

func EXTListDuplicates(c *gin.Context) {
	page, pageSize := parseEXTPagination(c)
	minSize, _ := strconv.ParseInt(c.Query("min_size"), 10, 64)
	res, err := ext.ListDuplicates(c.Request.Context(), page, pageSize, minSize)
	if err != nil {
		c.JSON(http.StatusOK, serializer.Err(c, err))
		return
	}
	c.JSON(http.StatusOK, serializer.Response{Data: res})
}

func EXTCleanDuplicates(c *gin.Context) {
	var req ext.CleanDuplicatesInput
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusOK, serializer.Err(c, serializer.NewError(serializer.CodeParamErr, "Invalid duplicate cleanup payload", err)))
		return
	}
	res, err := ext.CleanDuplicates(c.Request.Context(), &req)
	if err != nil {
		c.JSON(http.StatusOK, serializer.Err(c, err))
		return
	}
	c.JSON(http.StatusOK, serializer.Response{Data: res})
}
