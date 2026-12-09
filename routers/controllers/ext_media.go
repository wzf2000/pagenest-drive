package controllers

import (
	"net/http"
	"strconv"
	"strings"

	"github.com/gin-gonic/gin"
	"github.com/wzf2000/pagenest-drive/pkg/serializer"
	"github.com/wzf2000/pagenest-drive/service/ext"
)

func EXTGetMediaTimeline(c *gin.Context) {
	var recPtr *bool
	if rawRec := strings.TrimSpace(c.Query("recursive")); rawRec != "" {
		b := rawRec == "1" || strings.EqualFold(rawRec, "true")
		recPtr = &b
	}
	limit, _ := strconv.Atoi(c.Query("limit"))
	res, err := ext.GetMediaTimeline(c.Request.Context(), &ext.MediaTimelineInput{
		Path:      c.Query("path"),
		Recursive: recPtr,
		Limit:     limit,
	})
	if err != nil {
		c.JSON(http.StatusOK, serializer.Err(c, err))
		return
	}
	c.JSON(http.StatusOK, serializer.Response{Data: res})
}

func EXTGetMediaMapPoints(c *gin.Context) {
	zoom, _ := strconv.Atoi(c.Query("zoom"))
	limit, _ := strconv.Atoi(c.Query("limit"))
	res, err := ext.GetMediaMapPoints(c.Request.Context(), &ext.MediaMapPointsInput{
		Path:   c.Query("path"),
		Zoom:   zoom,
		MinLat: parseOptionalFloatQuery(c.Query("min_lat")),
		MaxLat: parseOptionalFloatQuery(c.Query("max_lat")),
		MinLng: parseOptionalFloatQuery(c.Query("min_lng")),
		MaxLng: parseOptionalFloatQuery(c.Query("max_lng")),
		Limit:  limit,
	})
	if err != nil {
		c.JSON(http.StatusOK, serializer.Err(c, err))
		return
	}
	c.JSON(http.StatusOK, serializer.Response{Data: res})
}

func parseOptionalFloatQuery(raw string) *float64 {
	s := strings.TrimSpace(raw)
	if s == "" {
		return nil
	}
	v, err := strconv.ParseFloat(s, 64)
	if err != nil {
		return nil
	}
	return &v
}
