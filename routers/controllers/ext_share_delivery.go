package controllers

import (
	"net/http"
	"strconv"

	"github.com/cloudreve/Cloudreve/v4/pkg/serializer"
	"github.com/cloudreve/Cloudreve/v4/service/explorer"
	"github.com/cloudreve/Cloudreve/v4/service/ext"
	"github.com/gin-gonic/gin"
)

func EXTGetShareDelivery(c *gin.Context) {
	res, err := ext.GetShareDelivery(c.Request.Context(), c.Param("id"))
	if err != nil {
		c.JSON(http.StatusOK, serializer.Err(c, err))
		return
	}
	c.JSON(http.StatusOK, serializer.Response{Data: res})
}

func EXTUpdateShareDelivery(c *gin.Context) {
	var req explorer.ShareDeliveryConfigInput
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusOK, serializer.Err(c, serializer.NewError(serializer.CodeParamErr, "Invalid delivery configuration", err)))
		return
	}
	res, err := ext.UpdateShareDelivery(c.Request.Context(), c.Param("id"), &req)
	if err != nil {
		c.JSON(http.StatusOK, serializer.Err(c, err))
		return
	}
	c.JSON(http.StatusOK, serializer.Response{Data: res})
}

func EXTGetShareAnalytics(c *gin.Context) {
	days, _ := strconv.Atoi(c.DefaultQuery("days", "14"))
	recent, _ := strconv.Atoi(c.DefaultQuery("recent", "50"))
	res, err := ext.GetShareAnalytics(c.Request.Context(), c.Param("id"), days, recent)
	if err != nil {
		c.JSON(http.StatusOK, serializer.Err(c, err))
		return
	}
	c.JSON(http.StatusOK, serializer.Response{Data: res})
}

func EXTGetPublicShareDelivery(c *gin.Context) {
	res, err := ext.GetPublicShareDelivery(c, c.Param("id"), c.Query("password"))
	if err != nil {
		c.JSON(http.StatusOK, serializer.Err(c, err))
		return
	}
	c.JSON(http.StatusOK, serializer.Response{Data: res})
}
