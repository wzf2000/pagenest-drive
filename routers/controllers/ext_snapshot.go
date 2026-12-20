package controllers

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/wzf2000/pagenest-drive/inventory"
	"github.com/wzf2000/pagenest-drive/pkg/serializer"
	"github.com/wzf2000/pagenest-drive/service/ext"
)

func respondSnapshotError(c *gin.Context, err error) {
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
		}
	}
	c.JSON(status, serializer.Err(c, err))
}

// EXTAdminExportSnapshot exports a secret-redacted configuration snapshot JSON attachment.
// Strictly session-only admin endpoint (PAT forbidden).
func EXTAdminExportSnapshot(c *gin.Context) {
	actor := inventory.UserFromContext(c.Request.Context())
	snap, err := ext.ExportConfigSnapshot(c.Request.Context(), actor)
	if err != nil {
		respondSnapshotError(c, err)
		return
	}
	payload, err := json.MarshalIndent(snap, "", "  ")
	if err != nil {
		respondSnapshotError(c, serializer.NewError(serializer.CodeInternalSetting, "Failed to encode snapshot", err))
		return
	}
	filename := fmt.Sprintf("pagenest-config-snapshot-%s.json", time.Now().UTC().Format("20060102-150405"))
	c.Header("Content-Type", "application/json; charset=utf-8")
	c.Header("Content-Disposition", fmt.Sprintf(`attachment; filename="%s"`, filename))
	c.Header("Cache-Control", "no-store")
	c.Header("X-Content-Type-Options", "nosniff")
	c.Data(http.StatusOK, "application/json; charset=utf-8", payload)
}

// EXTAdminDiffSnapshot accepts an uploaded historical snapshot JSON (<= 5 MiB) and returns
// a read-only structural diff against the current configuration. Never mutates state.
func EXTAdminDiffSnapshot(c *gin.Context) {
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, ext.MaxSnapshotUploadBytes)
	raw, err := io.ReadAll(c.Request.Body)
	if err != nil {
		var maxErr *http.MaxBytesError
		if errors.As(err, &maxErr) {
			respondSnapshotError(c, serializer.NewError(serializer.CodeParamErr, "Snapshot JSON exceeds 5 MiB limit", err))
			return
		}
		respondSnapshotError(c, serializer.NewError(serializer.CodeParamErr, "Failed to read snapshot payload", err))
		return
	}
	diff, err := ext.ParseAndDiffConfigSnapshot(c.Request.Context(), raw)
	if err != nil {
		respondSnapshotError(c, err)
		return
	}
	c.JSON(http.StatusOK, serializer.Response{Data: diff})
}

// EXTAdminSnapshotHealth returns database dialect, schema revision, integrity check result,
// core table row counts, and storage policy usage summaries.
func EXTAdminSnapshotHealth(c *gin.Context) {
	res, err := ext.GetAdminSnapshotHealth(c.Request.Context())
	if err != nil {
		respondSnapshotError(c, err)
		return
	}
	c.JSON(http.StatusOK, serializer.Response{Data: res})
}
