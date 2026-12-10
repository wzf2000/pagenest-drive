package controllers

import (
	"net/http"
	"strconv"

	"github.com/gin-gonic/gin"
	"github.com/wzf2000/pagenest-drive/inventory"
	"github.com/wzf2000/pagenest-drive/pkg/auth"
	"github.com/wzf2000/pagenest-drive/pkg/security/riskcontrol"
	"github.com/wzf2000/pagenest-drive/pkg/serializer"
	"github.com/wzf2000/pagenest-drive/service/ext"
)

func EXTListMySessions(c *gin.Context) {
	u := inventory.UserFromContext(c)
	if u == nil || inventory.IsAnonymousUser(u) {
		c.JSON(http.StatusOK, serializer.Err(c, serializer.NewError(serializer.CodeCheckLogin, "Login required", nil)))
		return
	}
	rootID := auth.RootTokenIDFromContext(c.Request.Context())
	res, err := ext.ListUserSessions(c.Request.Context(), u.ID, rootID)
	if err != nil {
		c.JSON(http.StatusOK, serializer.Err(c, err))
		return
	}
	c.JSON(http.StatusOK, serializer.Response{Data: res})
}

func EXTRevokeMySession(c *gin.Context) {
	u := inventory.UserFromContext(c)
	rootID := auth.RootTokenIDFromContext(c.Request.Context())
	res, err := ext.RevokeUserSession(c.Request.Context(), u, rootID, c.Param("id"))
	if err != nil {
		c.JSON(http.StatusOK, serializer.Err(c, err))
		return
	}
	c.JSON(http.StatusOK, serializer.Response{Data: res})
}

func EXTRevokeOtherMySessions(c *gin.Context) {
	u := inventory.UserFromContext(c)
	rootID := auth.RootTokenIDFromContext(c.Request.Context())
	res, err := ext.RevokeOtherUserSessions(c.Request.Context(), u, rootID)
	if err != nil {
		c.JSON(http.StatusOK, serializer.Err(c, err))
		return
	}
	c.JSON(http.StatusOK, serializer.Response{Data: res})
}

func EXTAdminListSessions(c *gin.Context) {
	page, _ := strconv.Atoi(c.DefaultQuery("page", "1"))
	pageSize, _ := strconv.Atoi(c.DefaultQuery("page_size", "20"))
	includeRevoked := c.Query("include_revoked") == "true" || c.Query("include_revoked") == "1"

	rootID := auth.RootTokenIDFromContext(c.Request.Context())
	res, err := ext.AdminListSessions(c.Request.Context(), &ext.AdminSessionFilterInput{
		Query:          c.Query("q"),
		UserIDRaw:      c.Query("user_id"),
		IP:             c.Query("ip"),
		IncludeRevoked: includeRevoked,
		Page:           page,
		PageSize:       pageSize,
	}, rootID)
	if err != nil {
		c.JSON(http.StatusOK, serializer.Err(c, err))
		return
	}
	c.JSON(http.StatusOK, serializer.Response{Data: res})
}

func EXTAdminRevokeSession(c *gin.Context) {
	adminUser := inventory.UserFromContext(c)
	rootID := auth.RootTokenIDFromContext(c.Request.Context())
	res, err := ext.AdminRevokeSession(c.Request.Context(), adminUser, rootID, c.Param("id"))
	if err != nil {
		c.JSON(http.StatusOK, serializer.Err(c, err))
		return
	}
	c.JSON(http.StatusOK, serializer.Response{Data: res})
}

func EXTAdminRevokeUserSessions(c *gin.Context) {
	adminUser := inventory.UserFromContext(c)
	res, err := ext.AdminRevokeUserSessions(c.Request.Context(), adminUser, c.Param("uid"))
	if err != nil {
		c.JSON(http.StatusOK, serializer.Err(c, err))
		return
	}
	c.JSON(http.StatusOK, serializer.Response{Data: res})
}

func EXTAdminGetRiskControl(c *gin.Context) {
	res, err := ext.AdminGetRiskControl(c.Request.Context())
	if err != nil {
		c.JSON(http.StatusOK, serializer.Err(c, err))
		return
	}
	c.JSON(http.StatusOK, serializer.Response{Data: res})
}

func EXTAdminUpdateRiskControl(c *gin.Context) {
	var req riskcontrol.Config
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusOK, serializer.Err(c, serializer.NewError(serializer.CodeParamErr, "Invalid risk-control configuration", err)))
		return
	}
	adminUser := inventory.UserFromContext(c)
	res, err := ext.AdminUpdateRiskControl(c.Request.Context(), adminUser, req)
	if err != nil {
		c.JSON(http.StatusOK, serializer.Err(c, err))
		return
	}
	c.JSON(http.StatusOK, serializer.Response{Data: res})
}

func EXTAdminTestRiskControl(c *gin.Context) {
	var req ext.TestRiskControlInput
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusOK, serializer.Err(c, serializer.NewError(serializer.CodeParamErr, "Invalid test payload", err)))
		return
	}
	res := ext.AdminTestRiskControl(c.Request.Context(), &req, c.Request.Host)
	c.JSON(http.StatusOK, serializer.Response{Data: res})
}
