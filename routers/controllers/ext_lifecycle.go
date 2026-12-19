package controllers

import (
	"errors"
	"net/http"
	"strconv"

	"github.com/gin-gonic/gin"
	"github.com/wzf2000/pagenest-drive/pkg/serializer"
	"github.com/wzf2000/pagenest-drive/service/ext"
)

func respondLifecycleError(c *gin.Context, err error) {
	status := http.StatusInternalServerError
	var appErr serializer.AppError
	if errors.As(err, &appErr) {
		switch appErr.Code {
		case serializer.CodeParamErr:
			status = http.StatusBadRequest
		case serializer.CodeCheckLogin:
			status = http.StatusUnauthorized
		case serializer.CodeNoPermissionErr:
			status = http.StatusForbidden
		case serializer.CodeNotFound:
			status = http.StatusNotFound
		case serializer.CodeConflict:
			status = http.StatusConflict
		}
	}
	c.JSON(status, serializer.Err(c, err))
}

// EXTAdminListLifecyclePolicies lists all lifecycle policies and aggregate governance KPIs.
func EXTAdminListLifecyclePolicies(c *gin.Context) {
	res, err := ext.ListLifecyclePolicies(c.Request.Context())
	if err != nil {
		respondLifecycleError(c, err)
		return
	}
	c.JSON(http.StatusOK, serializer.Response{Data: res})
}

// EXTAdminCreateLifecyclePolicy creates a new lifecycle governance policy.
func EXTAdminCreateLifecyclePolicy(c *gin.Context) {
	var req ext.UpsertLifecyclePolicyInput
	if err := c.ShouldBindJSON(&req); err != nil {
		respondLifecycleError(c, serializer.NewError(serializer.CodeParamErr, "Invalid lifecycle policy payload", err))
		return
	}
	res, err := ext.CreateLifecyclePolicy(c.Request.Context(), &req)
	if err != nil {
		respondLifecycleError(c, err)
		return
	}
	c.JSON(http.StatusOK, serializer.Response{Data: res})
}

// EXTAdminUpdateLifecyclePolicy updates an existing lifecycle governance policy.
func EXTAdminUpdateLifecyclePolicy(c *gin.Context) {
	var req ext.UpsertLifecyclePolicyInput
	if err := c.ShouldBindJSON(&req); err != nil {
		respondLifecycleError(c, serializer.NewError(serializer.CodeParamErr, "Invalid lifecycle policy payload", err))
		return
	}
	res, err := ext.UpdateLifecyclePolicy(c.Request.Context(), c.Param("id"), &req)
	if err != nil {
		respondLifecycleError(c, err)
		return
	}
	c.JSON(http.StatusOK, serializer.Response{Data: res})
}

// EXTAdminDeleteLifecyclePolicy deletes a lifecycle governance policy while retaining run history.
func EXTAdminDeleteLifecyclePolicy(c *gin.Context) {
	if err := ext.DeleteLifecyclePolicy(c.Request.Context(), c.Param("id")); err != nil {
		respondLifecycleError(c, err)
		return
	}
	c.JSON(http.StatusOK, serializer.Response{Data: gin.H{"deleted": true}})
}

// EXTAdminDryRunLifecyclePolicy evaluates a policy without mutating files or database records.
func EXTAdminDryRunLifecyclePolicy(c *gin.Context) {
	res, err := ext.ExecuteLifecyclePolicy(c.Request.Context(), c.Param("id"), true)
	if err != nil {
		respondLifecycleError(c, err)
		return
	}
	c.JSON(http.StatusOK, serializer.Response{Data: res})
}

// EXTAdminRunLifecyclePolicy executes a lifecycle policy with full audit logging and run tracking.
func EXTAdminRunLifecyclePolicy(c *gin.Context) {
	res, err := ext.ExecuteLifecyclePolicy(c.Request.Context(), c.Param("id"), false)
	if err != nil {
		respondLifecycleError(c, err)
		return
	}
	c.JSON(http.StatusOK, serializer.Response{Data: res})
}

// EXTAdminListLifecycleRuns returns paginated lifecycle execution history.
func EXTAdminListLifecycleRuns(c *gin.Context) {
	page, _ := strconv.Atoi(c.Query("page"))
	pageSize, _ := strconv.Atoi(c.Query("page_size"))
	res, err := ext.ListLifecycleRuns(c.Request.Context(), c.Query("policy_id"), page, pageSize)
	if err != nil {
		respondLifecycleError(c, err)
		return
	}
	c.JSON(http.StatusOK, serializer.Response{Data: res})
}
