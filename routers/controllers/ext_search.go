package controllers

import (
	"net/http"
	"strconv"

	"github.com/wzf2000/pagenest-drive/pkg/serializer"
	"github.com/wzf2000/pagenest-drive/service/ext"
	"github.com/gin-gonic/gin"
)

func EXTFullTextSearch(c *gin.Context) {
	page, pageSize := parseEXTPagination(c)
	minSize, _ := strconv.ParseInt(c.Query("min_size"), 10, 64)
	maxSize, _ := strconv.ParseInt(c.Query("max_size"), 10, 64)
	days, _ := strconv.Atoi(c.Query("days"))

	var starredPtr *bool
	switch c.Query("starred") {
	case "true", "1":
		v := true
		starredPtr = &v
	case "false", "0":
		v := false
		starredPtr = &v
	}

	res, err := ext.FullTextSearch(c.Request.Context(), &ext.FullTextSearchInput{
		Query:            c.Query("q"),
		Extensions:       c.QueryArray("ext"),
		MinSize:          minSize,
		MaxSize:          maxSize,
		Days:             days,
		FilterPathPrefix: c.Query("in"),
		Starred:          starredPtr,
		After:            c.Query("after"),
		Before:           c.Query("before"),
		Page:             page,
		PageSize:         pageSize,
	})
	if err != nil {
		c.JSON(http.StatusOK, serializer.Err(c, err))
		return
	}
	c.JSON(http.StatusOK, serializer.Response{Data: res})
}

func EXTTriggerSearchReindex(c *gin.Context) {
	res, err := ext.TriggerSearchReindex(c.Request.Context())
	if err != nil {
		c.JSON(http.StatusOK, serializer.Err(c, err))
		return
	}
	c.JSON(http.StatusOK, serializer.Response{Data: res})
}

func EXTGetSearchStats(c *gin.Context) {
	res, err := ext.GetSearchStats(c.Request.Context())
	if err != nil {
		c.JSON(http.StatusOK, serializer.Err(c, err))
		return
	}
	c.JSON(http.StatusOK, serializer.Response{Data: res})
}
