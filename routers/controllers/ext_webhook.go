package controllers

import (
	"net/http"

	"github.com/wzf2000/pagenest-drive/pkg/serializer"
	"github.com/wzf2000/pagenest-drive/service/ext"
	"github.com/gin-gonic/gin"
)

func EXTAdminListWebhooks(c *gin.Context) {
	page, pageSize := parseEXTPagination(c)
	res, err := ext.ListWebhooks(c.Request.Context(), page, pageSize)
	if err != nil {
		c.JSON(http.StatusOK, serializer.Err(c, err))
		return
	}
	c.JSON(http.StatusOK, serializer.Response{Data: res})
}

func EXTAdminCreateWebhook(c *gin.Context) {
	var req ext.CreateWebhookInput
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusOK, serializer.Err(c, serializer.NewError(serializer.CodeParamErr, "Invalid webhook payload", err)))
		return
	}
	res, err := ext.CreateWebhook(c.Request.Context(), &req)
	if err != nil {
		c.JSON(http.StatusOK, serializer.Err(c, err))
		return
	}
	c.JSON(http.StatusOK, serializer.Response{Data: res})
}

func EXTAdminGetWebhook(c *gin.Context) {
	res, err := ext.GetWebhook(c.Request.Context(), c.Param("id"))
	if err != nil {
		c.JSON(http.StatusOK, serializer.Err(c, err))
		return
	}
	c.JSON(http.StatusOK, serializer.Response{Data: res})
}

func EXTAdminUpdateWebhook(c *gin.Context) {
	var req ext.UpdateWebhookInput
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusOK, serializer.Err(c, serializer.NewError(serializer.CodeParamErr, "Invalid webhook update payload", err)))
		return
	}
	res, err := ext.UpdateWebhook(c.Request.Context(), c.Param("id"), &req)
	if err != nil {
		c.JSON(http.StatusOK, serializer.Err(c, err))
		return
	}
	c.JSON(http.StatusOK, serializer.Response{Data: res})
}

func EXTAdminDeleteWebhook(c *gin.Context) {
	if err := ext.DeleteWebhook(c.Request.Context(), c.Param("id")); err != nil {
		c.JSON(http.StatusOK, serializer.Err(c, err))
		return
	}
	c.JSON(http.StatusOK, serializer.Response{})
}

func EXTAdminSendTestWebhook(c *gin.Context) {
	res, err := ext.SendTestWebhook(c.Request.Context(), c.Param("id"))
	if err != nil {
		c.JSON(http.StatusOK, serializer.Err(c, err))
		return
	}
	c.JSON(http.StatusOK, serializer.Response{Data: res})
}

func EXTAdminListWebhookDeliveries(c *gin.Context) {
	page, pageSize := parseEXTPagination(c)
	res, err := ext.ListWebhookDeliveries(c.Request.Context(), c.Param("id"), page, pageSize)
	if err != nil {
		c.JSON(http.StatusOK, serializer.Err(c, err))
		return
	}
	c.JSON(http.StatusOK, serializer.Response{Data: res})
}
