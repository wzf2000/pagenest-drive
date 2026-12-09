package controllers

import (
	"net/http"

	"github.com/wzf2000/pagenest-drive/pkg/serializer"
	"github.com/wzf2000/pagenest-drive/service/ext"
	"github.com/gin-gonic/gin"
)

// EXTListPATScopes returns supported fine-grained PAT permission scopes.
func EXTListPATScopes(c *gin.Context) {
	c.JSON(http.StatusOK, serializer.Response{Data: ext.ListPATScopes()})
}

// EXTListPATs lists the authenticated user's masked Personal Access Tokens.
func EXTListPATs(c *gin.Context) {
	res, err := ext.ListUserPATs(c.Request.Context())
	if err != nil {
		c.JSON(http.StatusOK, serializer.Err(c, err))
		return
	}
	c.JSON(http.StatusOK, serializer.Response{Data: res})
}

// EXTCreatePAT creates a new fine-grained PAT and returns its plaintext secret once.
func EXTCreatePAT(c *gin.Context) {
	var req ext.CreatePATInput
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusOK, serializer.Err(c, serializer.NewError(serializer.CodeParamErr, "Invalid token payload", err)))
		return
	}
	res, err := ext.CreateUserPAT(c.Request.Context(), &req)
	if err != nil {
		c.JSON(http.StatusOK, serializer.Err(c, err))
		return
	}
	c.JSON(http.StatusOK, serializer.Response{Data: res})
}

// EXTRevokePAT revokes an existing PAT owned by the current session user.
func EXTRevokePAT(c *gin.Context) {
	res, err := ext.RevokeUserPAT(c.Request.Context(), c.Param("id"))
	if err != nil {
		c.JSON(http.StatusOK, serializer.Err(c, err))
		return
	}
	c.JSON(http.StatusOK, serializer.Response{Data: res})
}
