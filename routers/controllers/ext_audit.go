package controllers

import (
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/wzf2000/pagenest-drive/pkg/serializer"
	"github.com/wzf2000/pagenest-drive/service/ext"
	"github.com/gin-gonic/gin"
)

func parseAuditTimeBound(raw string, endOfDay bool) (*time.Time, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return nil, nil
	}
	if ts, err := time.Parse(time.RFC3339, trimmed); err == nil {
		utc := ts.UTC()
		return &utc, nil
	}
	if ts, err := time.Parse("2006-01-02", trimmed); err == nil {
		utc := ts.UTC()
		if endOfDay {
			utc = utc.Add(24*time.Hour - time.Nanosecond)
		}
		return &utc, nil
	}
	return nil, fmt.Errorf("invalid timestamp format: %q", trimmed)
}

func parseAuditFilter(c *gin.Context) (*ext.AuditLogFilterInput, error) {
	page, pageSize := parseEXTPagination(c)
	filter := &ext.AuditLogFilterInput{
		Query:    strings.TrimSpace(c.Query("q")),
		Category: strings.TrimSpace(c.Query("category")),
		Action:   strings.TrimSpace(c.Query("action")),
		Outcome:  strings.TrimSpace(c.Query("outcome")),
		Page:     page,
		PageSize: pageSize,
	}
	if rawUID := strings.TrimSpace(c.Query("actor_user_id")); rawUID != "" {
		uid, err := strconv.Atoi(rawUID)
		if err != nil || uid <= 0 {
			return nil, serializer.NewError(serializer.CodeParamErr, "Invalid actor_user_id parameter", err)
		}
		filter.ActorUserID = &uid
	}
	from, err := parseAuditTimeBound(c.Query("from"), false)
	if err != nil {
		return nil, serializer.NewError(serializer.CodeParamErr, "Invalid from timestamp", err)
	}
	filter.From = from

	to, err := parseAuditTimeBound(c.Query("to"), true)
	if err != nil {
		return nil, serializer.NewError(serializer.CodeParamErr, "Invalid to timestamp", err)
	}
	filter.To = to
	return filter, nil
}

func EXTAdminListAuditLogs(c *gin.Context) {
	filter, err := parseAuditFilter(c)
	if err != nil {
		c.JSON(http.StatusOK, serializer.Err(c, err))
		return
	}
	res, err := ext.ListAuditLogs(c.Request.Context(), filter)
	if err != nil {
		c.JSON(http.StatusOK, serializer.Err(c, err))
		return
	}
	c.JSON(http.StatusOK, serializer.Response{Data: res})
}

func EXTAdminExportAuditLogs(c *gin.Context) {
	filter, err := parseAuditFilter(c)
	if err != nil {
		c.JSON(http.StatusOK, serializer.Err(c, err))
		return
	}
	format := strings.ToLower(strings.TrimSpace(c.DefaultQuery("format", "csv")))
	switch format {
	case "csv":
		c.Header("Content-Type", "text/csv; charset=utf-8")
		c.Header("Content-Disposition", `attachment; filename="audit-logs.csv"`)
	case "json":
		c.Header("Content-Type", "application/json; charset=utf-8")
		c.Header("Content-Disposition", `attachment; filename="audit-logs.json"`)
	default:
		c.JSON(http.StatusOK, serializer.Err(c, serializer.NewError(serializer.CodeParamErr, "Unsupported export format", nil)))
		return
	}
	c.Header("Cache-Control", "no-store")
	c.Header("X-Content-Type-Options", "nosniff")
	c.Status(http.StatusOK)
	if err := ext.StreamAuditLogsExport(c.Request.Context(), c.Writer, filter, format); err != nil {
		// Response headers already committed for streaming export.
		_ = c.Error(err)
	}
}
