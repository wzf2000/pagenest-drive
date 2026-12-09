package controllers

import (
	"context"
	"net/http"

	"github.com/gin-gonic/gin"
	"github.com/wzf2000/pagenest-drive/pkg/serializer"
	"github.com/wzf2000/pagenest-drive/service/ext"
)

// EXTIsAIAssistantEnabled reports whether opt-in OpenAI-compatible intelligence is active.
func EXTIsAIAssistantEnabled(ctx context.Context) bool {
	return ext.IsAIAssistantEnabled(ctx)
}

func EXTGetAIStatus(c *gin.Context) {
	res, err := ext.GetIntelligenceRuntimeStatus(c.Request.Context())
	if err != nil {
		c.JSON(http.StatusOK, serializer.Err(c, err))
		return
	}
	c.JSON(http.StatusOK, serializer.Response{Data: res})
}

func EXTAISummarize(c *gin.Context) {
	var req ext.AISummarizeInput
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusOK, serializer.Err(c, serializer.NewError(serializer.CodeParamErr, "Invalid AI summarize payload", err)))
		return
	}
	res, err := ext.SummarizeDocument(c.Request.Context(), &req)
	if err != nil {
		c.JSON(http.StatusOK, serializer.Err(c, err))
		return
	}
	c.JSON(http.StatusOK, serializer.Response{Data: res})
}

func EXTAISuggestTags(c *gin.Context) {
	var req ext.AITagsInput
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusOK, serializer.Err(c, serializer.NewError(serializer.CodeParamErr, "Invalid AI tag suggestion payload", err)))
		return
	}
	res, err := ext.SuggestDocumentTags(c.Request.Context(), &req)
	if err != nil {
		c.JSON(http.StatusOK, serializer.Err(c, err))
		return
	}
	c.JSON(http.StatusOK, serializer.Response{Data: res})
}

func EXTAIAsk(c *gin.Context) {
	var req ext.AIAskInput
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusOK, serializer.Err(c, serializer.NewError(serializer.CodeParamErr, "Invalid AI ask payload", err)))
		return
	}
	res, err := ext.AskDocument(c.Request.Context(), &req)
	if err != nil {
		c.JSON(http.StatusOK, serializer.Err(c, err))
		return
	}
	c.JSON(http.StatusOK, serializer.Response{Data: res})
}

func EXTAdminGetIntelligenceConfig(c *gin.Context) {
	res, err := ext.GetAdminIntelligenceConfig(c.Request.Context())
	if err != nil {
		c.JSON(http.StatusOK, serializer.Err(c, err))
		return
	}
	c.Header("Cache-Control", "no-store")
	c.JSON(http.StatusOK, serializer.Response{Data: res})
}

func EXTAdminUpdateIntelligenceConfig(c *gin.Context) {
	var req ext.UpdateAdminIntelligenceConfigInput
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusOK, serializer.Err(c, serializer.NewError(serializer.CodeParamErr, "Invalid intelligence settings payload", err)))
		return
	}
	res, err := ext.UpdateAdminIntelligenceConfig(c.Request.Context(), &req)
	if err != nil {
		c.JSON(http.StatusOK, serializer.Err(c, err))
		return
	}
	c.Header("Cache-Control", "no-store")
	c.JSON(http.StatusOK, serializer.Response{Data: res})
}

func EXTAdminTestIntelligenceConfig(c *gin.Context) {
	var req ext.TestAdminIntelligenceInput
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusOK, serializer.Err(c, serializer.NewError(serializer.CodeParamErr, "Invalid intelligence test payload", err)))
		return
	}
	res, err := ext.TestAdminIntelligenceConfig(c.Request.Context(), &req)
	if err != nil {
		c.JSON(http.StatusOK, serializer.Err(c, err))
		return
	}
	c.JSON(http.StatusOK, serializer.Response{Data: res})
}
