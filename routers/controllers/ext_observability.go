package controllers

import (
	"net/http"

	"github.com/cloudreve/Cloudreve/v4/application/dependency"
	"github.com/cloudreve/Cloudreve/v4/ent"
	"github.com/cloudreve/Cloudreve/v4/inventory"
	"github.com/cloudreve/Cloudreve/v4/inventory/types"
	"github.com/cloudreve/Cloudreve/v4/pkg/serializer"
	"github.com/cloudreve/Cloudreve/v4/service/ext"
	"github.com/gin-gonic/gin"
)

const prometheusContentType = "text/plain; version=0.0.4; charset=utf-8"

func PrometheusMetricsHandler(dep dependency.Dep) gin.HandlerFunc {
	return func(c *gin.Context) {
		ctx := c.Request.Context()
		authHeader := c.GetHeader("Authorization")
		if ext.VerifyMetricsBearerToken(ctx, authHeader) {
			renderPrometheusText(c)
			return
		}

		u := inventory.UserFromContext(c)
		if u == nil {
			u = resolveMetricsUserFromJWT(c, dep)
		}
		if u == nil || inventory.IsAnonymousUser(u) {
			c.AbortWithStatusJSON(http.StatusUnauthorized, serializer.ErrWithDetails(c, serializer.CodeCheckLogin, "Unauthorized", nil))
			return
		}
		if u.Edges.Group == nil || u.Edges.Group.Permissions == nil ||
			!u.Edges.Group.Permissions.Enabled(int(types.GroupPermissionIsAdmin)) {
			c.AbortWithStatusJSON(http.StatusForbidden, serializer.ErrWithDetails(c, serializer.CodeNoPermissionErr, "Admin permission required", nil))
			return
		}

		renderPrometheusText(c)
	}
}

func resolveMetricsUserFromJWT(c *gin.Context, dep dependency.Dep) *ent.User {
	if dep == nil || dep.TokenAuth() == nil || dep.UserClient() == nil {
		return nil
	}
	_, err := dep.TokenAuth().VerifyAndRetrieveUser(c)
	if err != nil {
		return nil
	}
	uid := inventory.UserIDFromContext(c)
	if uid <= 0 {
		return nil
	}
	u, err := dep.UserClient().GetLoginUserByID(c.Request.Context(), uid)
	if err != nil {
		return nil
	}
	return u
}

func renderPrometheusText(c *gin.Context) {
	body, err := ext.CollectPrometheusMetrics(c.Request.Context())
	if err != nil {
		c.AbortWithStatusJSON(http.StatusInternalServerError, serializer.Err(c, err))
		return
	}
	c.Header("Cache-Control", "no-store")
	c.Header("X-Content-Type-Options", "nosniff")
	c.Data(http.StatusOK, prometheusContentType, []byte(body))
}

func EXTAdminPrometheusMetrics(c *gin.Context) {
	renderPrometheusText(c)
}

func EXTAdminObservabilitySummary(c *gin.Context) {
	res, err := ext.GetObservabilitySummary(c.Request.Context())
	if err != nil {
		c.JSON(http.StatusOK, serializer.Err(c, err))
		return
	}
	c.JSON(http.StatusOK, serializer.Response{Data: res})
}

func EXTAdminRotateMetricsToken(c *gin.Context) {
	var req ext.MetricsTokenInput
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusOK, serializer.Err(c, serializer.NewError(serializer.CodeParamErr, "Invalid metrics token payload", err)))
		return
	}
	res, err := ext.UpdateMetricsToken(c.Request.Context(), req.Action)
	if err != nil {
		c.JSON(http.StatusOK, serializer.Err(c, err))
		return
	}
	c.Header("Cache-Control", "no-store")
	c.JSON(http.StatusOK, serializer.Response{Data: res})
}

func EXTAdminListDeadLetters(c *gin.Context) {
	page, pageSize := parseEXTPagination(c)
	res, err := ext.ListDeadLetterTasks(c.Request.Context(), page, pageSize, c.Query("type"), c.Query("status"))
	if err != nil {
		c.JSON(http.StatusOK, serializer.Err(c, err))
		return
	}
	c.JSON(http.StatusOK, serializer.Response{Data: res})
}

func EXTAdminRetryDeadLetter(c *gin.Context) {
	res, err := ext.RetryDeadLetterTask(c.Request.Context(), c.Param("id"))
	if err != nil {
		c.JSON(http.StatusOK, serializer.Err(c, err))
		return
	}
	c.JSON(http.StatusOK, serializer.Response{Data: res})
}

func EXTAdminRetryDeadLettersBatch(c *gin.Context) {
	var req ext.RetryDeadLettersBatchInput
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusOK, serializer.Err(c, serializer.NewError(serializer.CodeParamErr, "Invalid retry batch payload", err)))
		return
	}
	res, err := ext.RetryDeadLetterTasksBatch(c.Request.Context(), req.IDs)
	if err != nil {
		c.JSON(http.StatusOK, serializer.Err(c, err))
		return
	}
	c.JSON(http.StatusOK, serializer.Response{Data: res})
}

func EXTAdminDeleteDeadLetter(c *gin.Context) {
	if err := ext.DeleteDeadLetterTask(c.Request.Context(), c.Param("id")); err != nil {
		c.JSON(http.StatusOK, serializer.Err(c, err))
		return
	}
	c.JSON(http.StatusOK, serializer.Response{})
}
