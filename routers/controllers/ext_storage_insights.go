package controllers

import (
	"net/http"
	"strconv"
	"strings"

	"github.com/gin-gonic/gin"
	"github.com/wzf2000/pagenest-drive/pkg/serializer"
	"github.com/wzf2000/pagenest-drive/service/ext"
)

func EXTGetStorageInsights(c *gin.Context) {
	var opts ext.StorageInsightsOptions

	if rawDays := strings.TrimSpace(c.Query("cold_days")); rawDays != "" {
		days, err := strconv.Atoi(rawDays)
		if err != nil || days <= 0 {
			c.JSON(http.StatusOK, serializer.Err(c, serializer.NewError(serializer.CodeParamErr, "Invalid cold_days parameter", err)))
			return
		}
		opts.ColdDays = days
	}

	if rawMin := strings.TrimSpace(c.Query("cold_min_bytes")); rawMin != "" {
		minBytes, err := strconv.ParseInt(rawMin, 10, 64)
		if err != nil || minBytes < 0 {
			c.JSON(http.StatusOK, serializer.Err(c, serializer.NewError(serializer.CodeParamErr, "Invalid cold_min_bytes parameter", err)))
			return
		}
		opts.ColdMinBytes = minBytes
		opts.HasMinBytes = true
	}

	res, err := ext.GetStorageInsights(c.Request.Context(), opts)
	if err != nil {
		c.JSON(http.StatusOK, serializer.Err(c, err))
		return
	}

	c.JSON(http.StatusOK, serializer.Response{Data: res})
}
