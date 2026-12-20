package controllers

import (
	"fmt"
	"io"
	"net/http"

	"github.com/gin-gonic/gin"
	"github.com/wzf2000/pagenest-drive/pkg/serializer"
	"github.com/wzf2000/pagenest-drive/service/ext"
)

func EXTExportKnowledgeVault(c *gin.Context) {
	var req ext.ExportKnowledgeVaultInput
	if err := c.ShouldBindJSON(&req); err != nil && err != io.EOF {
		c.JSON(http.StatusOK, serializer.Err(c, serializer.NewError(serializer.CodeParamErr, "Invalid knowledge export payload", err)))
		return
	}

	plan, err := ext.PrepareKnowledgeVaultExport(c.Request.Context(), &req)
	if err != nil {
		c.JSON(http.StatusOK, serializer.Err(c, err))
		return
	}

	c.Header("Content-Type", "application/zip")
	c.Header("Content-Disposition", fmt.Sprintf(`attachment; filename="%s"`, plan.Filename))
	c.Header("Cache-Control", "private, no-store")
	c.Header("X-Content-Type-Options", "nosniff")
	c.Header("X-PageNest-Export-Notes", fmt.Sprintf("%d", len(plan.Notes)))
	c.Header("X-PageNest-Export-Highlights", fmt.Sprintf("%d", plan.HighlightsCount))
	c.Status(http.StatusOK)

	_, _ = ext.StreamKnowledgeVaultZip(c.Request.Context(), c.Writer, plan)
}
