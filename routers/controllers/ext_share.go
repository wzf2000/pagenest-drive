package controllers

import (
	"net/http"

	"github.com/cloudreve/Cloudreve/v4/pkg/serializer"
	"github.com/cloudreve/Cloudreve/v4/service/share"
	"github.com/gin-gonic/gin"
)

// EXTShareRecipient is registered by the independent authenticated route group.
// POST /api/ext/v1/share/recipient accepts {"uri": "...", "email": "..."}.
func EXTShareRecipient(c *gin.Context) {
	var request share.EXTShareRecipientService
	if err := c.ShouldBindJSON(&request); err != nil {
		c.JSON(http.StatusOK, serializer.Err(c, serializer.NewError(serializer.CodeParamErr, "Invalid recipient request", nil)))
		return
	}
	response, err := request.Resolve(c)
	if err != nil {
		c.JSON(http.StatusOK, serializer.Err(c, err))
		return
	}
	c.JSON(http.StatusOK, serializer.Response{Data: response})
}
