package ext

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/wzf2000/pagenest-drive/application/dependency"
	"github.com/wzf2000/pagenest-drive/ent"
	"github.com/wzf2000/pagenest-drive/ent/file"
	"github.com/wzf2000/pagenest-drive/ent/filesearchindex"
	entsetting "github.com/wzf2000/pagenest-drive/ent/setting"
	"github.com/wzf2000/pagenest-drive/inventory/types"
	"github.com/wzf2000/pagenest-drive/pkg/ai"
	"github.com/wzf2000/pagenest-drive/pkg/audit"
	"github.com/wzf2000/pagenest-drive/pkg/cache"
	"github.com/wzf2000/pagenest-drive/pkg/filemanager/manager"
	"github.com/wzf2000/pagenest-drive/pkg/hashid"
	"github.com/wzf2000/pagenest-drive/pkg/pat"
	"github.com/wzf2000/pagenest-drive/pkg/search/extract"
	"github.com/wzf2000/pagenest-drive/pkg/serializer"
	"github.com/wzf2000/pagenest-drive/pkg/webhook"
)

const (
	SettingAIEnabled             = "ext_ai_enabled"
	SettingAIBaseURL             = "ext_ai_base_url"
	SettingAIAPIKey              = "ext_ai_api_key"
	SettingAIModel               = "ext_ai_model"
	SettingAITimeoutSec          = "ext_ai_timeout_sec"
	SettingAIAllowPrivateNetwork = "ext_ai_allow_private_network"

	SettingOCREnabled             = "ext_ocr_enabled"
	SettingOCRMode                = "ext_ocr_mode"
	SettingOCREndpoint            = "ext_ocr_endpoint"
	SettingOCRToken               = "ext_ocr_token"
	SettingOCRCommand             = "ext_ocr_command"
	SettingOCRTimeoutSec          = "ext_ocr_timeout_sec"
	SettingOCRMaxSizeMB           = "ext_ocr_max_size_mb"
	SettingOCRAllowPrivateNetwork = "ext_ocr_allow_private_network"

	maxAskQuestionRunes = 2000
	maxAskHistoryTurns  = 6
)

var intelligenceSettingKeys = []string{
	SettingAIEnabled,
	SettingAIBaseURL,
	SettingAIAPIKey,
	SettingAIModel,
	SettingAITimeoutSec,
	SettingAIAllowPrivateNetwork,
	SettingOCREnabled,
	SettingOCRMode,
	SettingOCREndpoint,
	SettingOCRToken,
	SettingOCRCommand,
	SettingOCRTimeoutSec,
	SettingOCRMaxSizeMB,
	SettingOCRAllowPrivateNetwork,
}

var aiUserRateLimiter = ai.NewUserRateLimiter(12, time.Minute)

type (
	AdminIntelligenceConfigDTO struct {
		AIEnabled             bool   `json:"ai_enabled"`
		AIBaseURL             string `json:"ai_base_url"`
		HasAIAPIKey           bool   `json:"has_ai_api_key"`
		AIAPIKeyPreview       string `json:"ai_api_key_preview,omitempty"`
		AIModel               string `json:"ai_model"`
		AITimeoutSec          int    `json:"ai_timeout_sec"`
		AIAllowPrivateNetwork bool   `json:"ai_allow_private_network"`

		OCREnabled             bool   `json:"ocr_enabled"`
		OCRMode                string `json:"ocr_mode"`
		OCREndpoint            string `json:"ocr_endpoint"`
		HasOCRToken            bool   `json:"has_ocr_token"`
		OCRTokenPreview        string `json:"ocr_token_preview,omitempty"`
		OCRCommand             string `json:"ocr_command"`
		OCRTimeoutSec          int    `json:"ocr_timeout_sec"`
		OCRMaxSizeMB           int    `json:"ocr_max_size_mb"`
		OCRAllowPrivateNetwork bool   `json:"ocr_allow_private_network"`
	}

	UpdateAdminIntelligenceConfigInput struct {
		AIEnabled             *bool   `json:"ai_enabled"`
		AIBaseURL             *string `json:"ai_base_url"`
		AIAPIKey              *string `json:"ai_api_key"`
		ClearAIAPIKey         bool    `json:"clear_ai_api_key"`
		AIModel               *string `json:"ai_model"`
		AITimeoutSec          *int    `json:"ai_timeout_sec"`
		AIAllowPrivateNetwork *bool   `json:"ai_allow_private_network"`

		OCREnabled             *bool   `json:"ocr_enabled"`
		OCRMode                *string `json:"ocr_mode"`
		OCREndpoint            *string `json:"ocr_endpoint"`
		OCRToken               *string `json:"ocr_token"`
		ClearOCRToken          bool    `json:"clear_ocr_token"`
		OCRCommand             *string `json:"ocr_command"`
		OCRTimeoutSec          *int    `json:"ocr_timeout_sec"`
		OCRMaxSizeMB           *int    `json:"ocr_max_size_mb"`
		OCRAllowPrivateNetwork *bool   `json:"ocr_allow_private_network"`
	}

	TestAdminIntelligenceInput struct {
		Target string `json:"target" binding:"required"` // "ai" | "ocr"
	}

	TestAdminIntelligenceResponse struct {
		OK      bool   `json:"ok"`
		Target  string `json:"target"`
		Detail  string `json:"detail"`
		Model   string `json:"model,omitempty"`
		Elapsed int64  `json:"elapsed_ms"`
	}

	IntelligenceRuntimeStatusDTO struct {
		AIAssistantEnabled   bool   `json:"ai_assistant_enabled"`
		AIAssistantAvailable bool   `json:"ai_assistant_available"`
		OCREnabled           bool   `json:"ocr_enabled"`
		Model                string `json:"model,omitempty"`
	}

	AISummarizeInput struct {
		FileID   string `json:"file_id" binding:"required"`
		Language string `json:"language"`
	}

	AISummarizeResponse struct {
		FileID      string `json:"file_id"`
		FileName    string `json:"file_name"`
		Summary     string `json:"summary"`
		Model       string `json:"model"`
		Truncated   bool   `json:"truncated"`
		SourceChars int    `json:"source_chars"`
	}

	AITagsInput struct {
		FileID   string `json:"file_id" binding:"required"`
		MaxTags  int    `json:"max_tags"`
		Language string `json:"language"`
	}

	AITagsResponse struct {
		FileID    string   `json:"file_id"`
		FileName  string   `json:"file_name"`
		Tags      []string `json:"tags"`
		Model     string   `json:"model"`
		Truncated bool     `json:"truncated"`
	}

	AIAskHistoryTurn struct {
		Role    string `json:"role"`
		Content string `json:"content"`
	}

	AIAskInput struct {
		FileID   string             `json:"file_id" binding:"required"`
		Question string             `json:"question" binding:"required"`
		History  []AIAskHistoryTurn `json:"history"`
		Language string             `json:"language"`
	}

	AIAskResponse struct {
		FileID      string `json:"file_id"`
		FileName    string `json:"file_name"`
		Answer      string `json:"answer"`
		Model       string `json:"model"`
		Truncated   bool   `json:"truncated"`
		SourceChars int    `json:"source_chars"`
	}
)

type rawIntelligenceSettings struct {
	aiEnabled             bool
	aiBaseURL             string
	aiAPIKey              string
	aiModel               string
	aiTimeoutSec          int
	aiAllowPrivateNetwork bool

	ocrEnabled             bool
	ocrMode                string
	ocrEndpoint            string
	ocrToken               string
	ocrCommand             string
	ocrTimeoutSec          int
	ocrMaxSizeMB           int
	ocrAllowPrivateNetwork bool
}

func loadRawIntelligenceSettings(ctx context.Context, dep dependency.Dep) rawIntelligenceSettings {
	out := rawIntelligenceSettings{
		aiTimeoutSec: ai.DefaultTimeoutSec,
		ocrMode:      "http",
		ocrTimeoutSec: extract.DefaultOCRTimeoutSec,
		ocrMaxSizeMB:  int(extract.DefaultOCRMaxPDFBytes / (1024 * 1024)),
	}
	if dep == nil {
		return out
	}
	var vals map[string]string
	if sc := dep.SettingClient(); sc != nil {
		vals, _ = sc.Gets(ctx, intelligenceSettingKeys)
	} else if db := dep.DBClient(); db != nil {
		rows, err := db.Setting.Query().Where(entsetting.NameIn(intelligenceSettingKeys...)).All(ctx)
		if err == nil {
			vals = make(map[string]string, len(rows))
			for _, r := range rows {
				vals[r.Name] = r.Value
			}
		}
	}
	if len(vals) == 0 {
		return out
	}

	out.aiEnabled = parseBoolSetting(vals[SettingAIEnabled])
	out.aiBaseURL = strings.TrimSpace(vals[SettingAIBaseURL])
	out.aiAPIKey = strings.TrimSpace(vals[SettingAIAPIKey])
	out.aiModel = strings.TrimSpace(vals[SettingAIModel])
	if sec, err := strconv.Atoi(strings.TrimSpace(vals[SettingAITimeoutSec])); err == nil && sec > 0 {
		out.aiTimeoutSec = clampInt(sec, 5, ai.MaxTimeoutSec)
	}
	out.aiAllowPrivateNetwork = parseBoolSetting(vals[SettingAIAllowPrivateNetwork])

	out.ocrEnabled = parseBoolSetting(vals[SettingOCREnabled])
	if mode := strings.ToLower(strings.TrimSpace(vals[SettingOCRMode])); mode == "command" || mode == "http" {
		out.ocrMode = mode
	}
	out.ocrEndpoint = strings.TrimSpace(vals[SettingOCREndpoint])
	out.ocrToken = strings.TrimSpace(vals[SettingOCRToken])
	out.ocrCommand = strings.TrimSpace(vals[SettingOCRCommand])
	if sec, err := strconv.Atoi(strings.TrimSpace(vals[SettingOCRTimeoutSec])); err == nil && sec > 0 {
		out.ocrTimeoutSec = clampInt(sec, 5, extract.MaxOCRTimeoutSec)
	}
	if mb, err := strconv.Atoi(strings.TrimSpace(vals[SettingOCRMaxSizeMB])); err == nil && mb > 0 {
		out.ocrMaxSizeMB = clampInt(mb, 1, int(extract.MaxOCRMaxPDFBytes/(1024*1024)))
	}
	out.ocrAllowPrivateNetwork = parseBoolSetting(vals[SettingOCRAllowPrivateNetwork])
	return out
}

func (s rawIntelligenceSettings) isAIActive() bool {
	return s.aiEnabled && s.aiBaseURL != "" && s.aiModel != ""
}

func (s rawIntelligenceSettings) isOCRActive() bool {
	if !s.ocrEnabled {
		return false
	}
	if s.ocrMode == "command" {
		return s.ocrCommand != ""
	}
	return s.ocrEndpoint != ""
}

func (s rawIntelligenceSettings) toAdminDTO() AdminIntelligenceConfigDTO {
	return AdminIntelligenceConfigDTO{
		AIEnabled:             s.aiEnabled,
		AIBaseURL:             s.aiBaseURL,
		HasAIAPIKey:           s.aiAPIKey != "",
		AIAPIKeyPreview:       maskSecretPreview(s.aiAPIKey),
		AIModel:               s.aiModel,
		AITimeoutSec:          s.aiTimeoutSec,
		AIAllowPrivateNetwork: s.aiAllowPrivateNetwork,

		OCREnabled:             s.ocrEnabled,
		OCRMode:                s.ocrMode,
		OCREndpoint:            s.ocrEndpoint,
		HasOCRToken:            s.ocrToken != "",
		OCRTokenPreview:        maskSecretPreview(s.ocrToken),
		OCRCommand:             s.ocrCommand,
		OCRTimeoutSec:          s.ocrTimeoutSec,
		OCRMaxSizeMB:           s.ocrMaxSizeMB,
		OCRAllowPrivateNetwork: s.ocrAllowPrivateNetwork,
	}
}

func maskSecretPreview(secret string) string {
	s := strings.TrimSpace(secret)
	if s == "" {
		return ""
	}
	if len(s) <= 6 {
		return "••••"
	}
	return "••••" + s[len(s)-4:]
}

func parseBoolSetting(v string) bool {
	s := strings.ToLower(strings.TrimSpace(v))
	return s == "true" || s == "1" || s == "yes" || s == "on"
}

func clampInt(v, minV, maxV int) int {
	if v < minV {
		return minV
	}
	if v > maxV {
		return maxV
	}
	return v
}

// IsAIAssistantEnabled reports whether opt-in OpenAI-compatible intelligence is actively enabled and configured.
// Safe to call when ctx has no dependency (returns false).
func IsAIAssistantEnabled(ctx context.Context) bool {
	if ctx == nil {
		return false
	}
	rawDep := ctx.Value(dependency.DepCtx{})
	dep, ok := rawDep.(dependency.Dep)
	if !ok || dep == nil {
		return false
	}
	return loadRawIntelligenceSettings(ctx, dep).isAIActive()
}

// GetIntelligenceRuntimeStatus returns non-sensitive AI/OCR capability flags for the UI.
func GetIntelligenceRuntimeStatus(ctx context.Context) (*IntelligenceRuntimeStatusDTO, error) {
	dep, _, err := requireAuthenticatedUser(ctx)
	if err != nil {
		return nil, err
	}
	cfg := loadRawIntelligenceSettings(ctx, dep)
	dto := &IntelligenceRuntimeStatusDTO{
		AIAssistantEnabled:   cfg.isAIActive(),
		AIAssistantAvailable: true,
		OCREnabled:           cfg.isOCRActive(),
	}
	if dto.AIAssistantEnabled {
		dto.Model = cfg.aiModel
	}
	return dto, nil
}

// GetAdminIntelligenceConfig returns masked AI & OCR configuration for admins.
func GetAdminIntelligenceConfig(ctx context.Context) (*AdminIntelligenceConfigDTO, error) {
	dep := dependency.FromContext(ctx)
	if dep == nil {
		return nil, serializer.NewError(serializer.CodeInternalSetting, "Dependency unavailable", nil)
	}
	dto := loadRawIntelligenceSettings(ctx, dep).toAdminDTO()
	return &dto, nil
}

// UpdateAdminIntelligenceConfig validates, persists into settings table, invalidates cache, and records audit.
func UpdateAdminIntelligenceConfig(ctx context.Context, input *UpdateAdminIntelligenceConfigInput) (*AdminIntelligenceConfigDTO, error) {
	dep, actor, err := requireAuthenticatedUser(ctx)
	if err != nil {
		return nil, err
	}
	if input == nil {
		return nil, serializer.NewError(serializer.CodeParamErr, "Missing configuration payload", nil)
	}
	db := dep.DBClient()
	if db == nil {
		return nil, serializer.NewError(serializer.CodeInternalSetting, "Database client unavailable", nil)
	}

	cur := loadRawIntelligenceSettings(ctx, dep)
	next := cur

	if input.AIEnabled != nil {
		next.aiEnabled = *input.AIEnabled
	}
	if input.AIBaseURL != nil {
		u := strings.TrimSpace(*input.AIBaseURL)
		if u != "" {
			if err := validateHTTPURLSyntax(u); err != nil {
				return nil, serializer.NewError(serializer.CodeParamErr, "Invalid AI base URL: "+err.Error(), err)
			}
		}
		next.aiBaseURL = u
	}
	if input.ClearAIAPIKey {
		next.aiAPIKey = ""
	} else if input.AIAPIKey != nil {
		if k := strings.TrimSpace(*input.AIAPIKey); k != "" {
			next.aiAPIKey = k
		}
	}
	if input.AIModel != nil {
		next.aiModel = strings.TrimSpace(*input.AIModel)
	}
	if input.AITimeoutSec != nil {
		next.aiTimeoutSec = clampInt(*input.AITimeoutSec, 5, ai.MaxTimeoutSec)
	}
	if input.AIAllowPrivateNetwork != nil {
		next.aiAllowPrivateNetwork = *input.AIAllowPrivateNetwork
	}

	if next.aiEnabled {
		if next.aiBaseURL == "" {
			return nil, serializer.NewError(serializer.CodeParamErr, "AI base URL is required when enabling AI assistant", nil)
		}
		if next.aiModel == "" {
			return nil, serializer.NewError(serializer.CodeParamErr, "AI model is required when enabling AI assistant", nil)
		}
	}

	if input.OCREnabled != nil {
		next.ocrEnabled = *input.OCREnabled
	}
	if input.OCRMode != nil {
		m := strings.ToLower(strings.TrimSpace(*input.OCRMode))
		if m != "http" && m != "command" {
			return nil, serializer.NewError(serializer.CodeParamErr, "OCR mode must be 'http' or 'command'", nil)
		}
		next.ocrMode = m
	}
	if input.OCREndpoint != nil {
		ep := strings.TrimSpace(*input.OCREndpoint)
		if ep != "" {
			if err := validateHTTPURLSyntax(ep); err != nil {
				return nil, serializer.NewError(serializer.CodeParamErr, "Invalid OCR endpoint URL: "+err.Error(), err)
			}
		}
		next.ocrEndpoint = ep
	}
	if input.ClearOCRToken {
		next.ocrToken = ""
	} else if input.OCRToken != nil {
		if tok := strings.TrimSpace(*input.OCRToken); tok != "" {
			next.ocrToken = tok
		}
	}
	if input.OCRCommand != nil {
		cmdStr := strings.TrimSpace(*input.OCRCommand)
		if cmdStr != "" {
			if _, _, cmdErr := extract.ParseControlledOCRCommand(cmdStr); cmdErr != nil {
				return nil, serializer.NewError(serializer.CodeParamErr, cmdErr.Error(), cmdErr)
			}
		}
		next.ocrCommand = cmdStr
	}
	if input.OCRTimeoutSec != nil {
		next.ocrTimeoutSec = clampInt(*input.OCRTimeoutSec, 5, extract.MaxOCRTimeoutSec)
	}
	if input.OCRMaxSizeMB != nil {
		next.ocrMaxSizeMB = clampInt(*input.OCRMaxSizeMB, 1, int(extract.MaxOCRMaxPDFBytes/(1024*1024)))
	}
	if input.OCRAllowPrivateNetwork != nil {
		next.ocrAllowPrivateNetwork = *input.OCRAllowPrivateNetwork
	}

	if next.ocrEnabled {
		if next.ocrMode == "http" && next.ocrEndpoint == "" {
			return nil, serializer.NewError(serializer.CodeParamErr, "OCR HTTP endpoint is required when OCR HTTP mode is enabled", nil)
		}
		if next.ocrMode == "command" {
			if _, _, cmdErr := extract.ParseControlledOCRCommand(next.ocrCommand); cmdErr != nil {
				return nil, serializer.NewError(serializer.CodeParamErr, "Valid OCR command hook is required when OCR command mode is enabled", cmdErr)
			}
		}
	}

	updates := map[string]string{
		SettingAIEnabled:              strconv.FormatBool(next.aiEnabled),
		SettingAIBaseURL:              next.aiBaseURL,
		SettingAIAPIKey:               next.aiAPIKey,
		SettingAIModel:                next.aiModel,
		SettingAITimeoutSec:           strconv.Itoa(next.aiTimeoutSec),
		SettingAIAllowPrivateNetwork:  strconv.FormatBool(next.aiAllowPrivateNetwork),
		SettingOCREnabled:             strconv.FormatBool(next.ocrEnabled),
		SettingOCRMode:                next.ocrMode,
		SettingOCREndpoint:            next.ocrEndpoint,
		SettingOCRToken:               next.ocrToken,
		SettingOCRCommand:             next.ocrCommand,
		SettingOCRTimeoutSec:          strconv.Itoa(next.ocrTimeoutSec),
		SettingOCRMaxSizeMB:           strconv.Itoa(next.ocrMaxSizeMB),
		SettingOCRAllowPrivateNetwork: strconv.FormatBool(next.ocrAllowPrivateNetwork),
	}

	if err := upsertSettingValues(ctx, db, dep.KV(), updates); err != nil {
		return nil, serializer.NewError(serializer.CodeDBError, "Failed to save intelligence settings", err)
	}

	actorID := actor.ID
	RecordAudit(ctx, audit.Entry{
		Category:    "admin",
		Action:      "admin.intelligence_config",
		Outcome:     "success",
		ActorUserID: &actorID,
		ActorEmail:  actor.Email,
		TargetType:  "setting",
		TargetID:    "intelligence",
		Details: map[string]any{
			"ai_enabled":  next.aiEnabled,
			"ai_model":    next.aiModel,
			"ocr_enabled": next.ocrEnabled,
			"ocr_mode":    next.ocrMode,
		},
	})

	dto := next.toAdminDTO()
	return &dto, nil
}

// TestAdminIntelligenceConfig checks connectivity/readiness of configured AI or OCR hook.
func TestAdminIntelligenceConfig(ctx context.Context, input *TestAdminIntelligenceInput) (*TestAdminIntelligenceResponse, error) {
	dep := dependency.FromContext(ctx)
	if dep == nil {
		return nil, serializer.NewError(serializer.CodeInternalSetting, "Dependency unavailable", nil)
	}
	if input == nil {
		return nil, serializer.NewError(serializer.CodeParamErr, "Missing test target", nil)
	}

	target := strings.ToLower(strings.TrimSpace(input.Target))
	cfg := loadRawIntelligenceSettings(ctx, dep)
	start := time.Now()

	switch target {
	case "ai":
		cli, err := ai.NewClient(ai.Config{
			BaseURL:             cfg.aiBaseURL,
			APIKey:              cfg.aiAPIKey,
			Model:               cfg.aiModel,
			Timeout:             time.Duration(cfg.aiTimeoutSec) * time.Second,
			AllowPrivateNetwork: cfg.aiAllowPrivateNetwork,
		})
		if err != nil {
			return nil, serializer.NewError(serializer.CodeParamErr, err.Error(), err)
		}
		res, err := cli.TestConnectivity(ctx)
		if err != nil {
			return nil, serializer.NewError(serializer.CodeParamErr, "AI connectivity test failed: "+err.Error(), err)
		}
		return &TestAdminIntelligenceResponse{
			OK:      true,
			Target:  "ai",
			Detail:  res.Content,
			Model:   res.Model,
			Elapsed: time.Since(start).Milliseconds(),
		}, nil

	case "ocr":
		if cfg.ocrMode == "command" {
			bin, args, err := extract.ParseControlledOCRCommand(cfg.ocrCommand)
			if err != nil {
				return nil, serializer.NewError(serializer.CodeParamErr, err.Error(), err)
			}
			return &TestAdminIntelligenceResponse{
				OK:      true,
				Target:  "ocr",
				Detail:  fmt.Sprintf("Controlled command validated: %s (%d arg(s))", bin, len(args)),
				Elapsed: time.Since(start).Milliseconds(),
			}, nil
		}
		policy := webhook.SSRFPolicy{AllowPrivateForTest: cfg.ocrAllowPrivateNetwork}
		if _, err := webhook.ValidateTargetURL(ctx, cfg.ocrEndpoint, policy); err != nil {
			return nil, serializer.NewError(serializer.CodeParamErr, "OCR endpoint blocked or invalid: "+err.Error(), err)
		}
		return &TestAdminIntelligenceResponse{
			OK:      true,
			Target:  "ocr",
			Detail:  "OCR HTTP endpoint passed URL & SSRF policy validation",
			Elapsed: time.Since(start).Milliseconds(),
		}, nil

	default:
		return nil, serializer.NewError(serializer.CodeParamErr, "Target must be 'ai' or 'ocr'", nil)
	}
}

// SummarizeDocument generates a concise single-document summary via the opt-in OpenAI-compatible API.
func SummarizeDocument(ctx context.Context, input *AISummarizeInput) (*AISummarizeResponse, error) {
	if input == nil || strings.TrimSpace(input.FileID) == "" {
		return nil, serializer.NewError(serializer.CodeParamErr, "file_id is required", nil)
	}
	dep, actor, cfg, cli, err := prepareAICall(ctx)
	if err != nil {
		return nil, err
	}
	fi, text, err := extractOwnedDocumentText(ctx, dep, actor, input.FileID, cfg)
	if err != nil {
		return nil, err
	}
	excerpt, truncated := ai.TruncateContext(text, ai.DefaultMaxContextRunes)
	langInstruction := resolveAILanguageInstruction(input.Language)

	res, err := cli.ChatCompletion(ctx, []ai.ChatMessage{
		{
			Role:    "system",
			Content: "You are a concise document assistant. Summarize only from the provided document excerpt without inventing facts. " + langInstruction,
		},
		{
			Role: "user",
			Content: fmt.Sprintf(
				"File: %s\n\nPlease summarize this document in a brief overview paragraph followed by 3 to 5 concise bullet points of key takeaways.\n\nDocument content:\n%s",
				fi.Name, excerpt,
			),
		},
	}, &ai.ChatOptions{MaxTokens: 900})
	if err != nil {
		return nil, serializer.NewError(serializer.CodeInternalSetting, "AI summarize failed: "+err.Error(), err)
	}

	return &AISummarizeResponse{
		FileID:      hashid.EncodeFileID(dep.HashIDEncoder(), fi.ID),
		FileName:    fi.Name,
		Summary:     res.Content,
		Model:       res.Model,
		Truncated:   truncated,
		SourceChars: utf8.RuneCountInString(text),
	}, nil
}

// SuggestDocumentTags recommends concise tags for an owned document using the opt-in OpenAI-compatible API.
func SuggestDocumentTags(ctx context.Context, input *AITagsInput) (*AITagsResponse, error) {
	if input == nil || strings.TrimSpace(input.FileID) == "" {
		return nil, serializer.NewError(serializer.CodeParamErr, "file_id is required", nil)
	}
	dep, actor, cfg, cli, err := prepareAICall(ctx)
	if err != nil {
		return nil, err
	}
	maxTags := input.MaxTags
	if maxTags <= 0 || maxTags > 8 {
		maxTags = 5
	}

	fi, text, err := extractOwnedDocumentText(ctx, dep, actor, input.FileID, cfg)
	if err != nil {
		return nil, err
	}
	excerpt, truncated := ai.TruncateContext(text, ai.DefaultMaxContextRunes)
	langInstruction := resolveAILanguageInstruction(input.Language)

	res, err := cli.ChatCompletion(ctx, []ai.ChatMessage{
		{
			Role:    "system",
			Content: "You generate concise metadata tags for documents. Respond ONLY with a JSON array of short tag strings (no prose). " + langInstruction,
		},
		{
			Role: "user",
			Content: fmt.Sprintf(
				"File: %s\n\nReturn a JSON array of up to %d concise, topical tags (each 1-3 words).\n\nDocument content:\n%s",
				fi.Name, maxTags, excerpt,
			),
		},
	}, &ai.ChatOptions{MaxTokens: 250})
	if err != nil {
		return nil, serializer.NewError(serializer.CodeInternalSetting, "AI tag suggestion failed: "+err.Error(), err)
	}

	tags := ai.ParseSuggestedTags(res.Content, maxTags)
	if tags == nil {
		tags = []string{}
	}
	return &AITagsResponse{
		FileID:    hashid.EncodeFileID(dep.HashIDEncoder(), fi.ID),
		FileName:  fi.Name,
		Tags:      tags,
		Model:     res.Model,
		Truncated: truncated,
	}, nil
}

// AskDocument answers a question grounded strictly in a single owned document without any external vector store.
func AskDocument(ctx context.Context, input *AIAskInput) (*AIAskResponse, error) {
	if input == nil || strings.TrimSpace(input.FileID) == "" {
		return nil, serializer.NewError(serializer.CodeParamErr, "file_id is required", nil)
	}
	question := strings.TrimSpace(input.Question)
	if question == "" {
		return nil, serializer.NewError(serializer.CodeParamErr, "question is required", nil)
	}
	if utf8.RuneCountInString(question) > maxAskQuestionRunes {
		return nil, serializer.NewError(serializer.CodeParamErr, "question exceeds maximum length", nil)
	}

	dep, actor, cfg, cli, err := prepareAICall(ctx)
	if err != nil {
		return nil, err
	}
	fi, text, err := extractOwnedDocumentText(ctx, dep, actor, input.FileID, cfg)
	if err != nil {
		return nil, err
	}
	excerpt, truncated := ai.TruncateContext(text, ai.DefaultMaxContextRunes)
	langInstruction := resolveAILanguageInstruction(input.Language)

	messages := []ai.ChatMessage{
		{
			Role: "system",
			Content: fmt.Sprintf(
				"You answer questions strictly based on the following document excerpt from %q. If the excerpt does not contain the answer, clearly state that it is not covered in the document. %s\n\nDocument excerpt:\n%s",
				fi.Name, langInstruction, excerpt,
			),
		},
	}

	history := input.History
	if len(history) > maxAskHistoryTurns {
		history = history[len(history)-maxAskHistoryTurns:]
	}
	for _, turn := range history {
		role := strings.ToLower(strings.TrimSpace(turn.Role))
		content := strings.TrimSpace(turn.Content)
		if (role == "user" || role == "assistant") && content != "" {
			turnText, _ := ai.TruncateContext(content, 1500)
			messages = append(messages, ai.ChatMessage{Role: role, Content: turnText})
		}
	}
	messages = append(messages, ai.ChatMessage{Role: "user", Content: question})

	res, err := cli.ChatCompletion(ctx, messages, &ai.ChatOptions{MaxTokens: 1200})
	if err != nil {
		return nil, serializer.NewError(serializer.CodeInternalSetting, "AI question answering failed: "+err.Error(), err)
	}

	return &AIAskResponse{
		FileID:      hashid.EncodeFileID(dep.HashIDEncoder(), fi.ID),
		FileName:    fi.Name,
		Answer:      res.Content,
		Model:       res.Model,
		Truncated:   truncated,
		SourceChars: utf8.RuneCountInString(text),
	}, nil
}

func prepareAICall(ctx context.Context) (dependency.Dep, *ent.User, rawIntelligenceSettings, *ai.Client, error) {
	dep, actor, err := requireAuthenticatedUser(ctx)
	if err != nil {
		return nil, nil, rawIntelligenceSettings{}, nil, err
	}
	if pat.FromContext(ctx) != nil {
		return nil, nil, rawIntelligenceSettings{}, nil, serializer.NewError(serializer.CodeNoPermissionErr, "AI endpoints require an interactive user session", nil)
	}
	cfg := loadRawIntelligenceSettings(ctx, dep)
	if !cfg.isAIActive() {
		return nil, nil, cfg, nil, serializer.NewError(serializer.CodeFeatureNotEnabled, "AI assistant is disabled", nil)
	}
	if !aiUserRateLimiter.Allow(actor.ID, time.Now()) {
		return nil, nil, cfg, nil, serializer.NewError(serializer.CodeParamErr, "AI rate limit exceeded, please wait a moment", ai.ErrRateLimited)
	}
	cli, err := ai.NewClient(ai.Config{
		BaseURL:             cfg.aiBaseURL,
		APIKey:              cfg.aiAPIKey,
		Model:               cfg.aiModel,
		Timeout:             time.Duration(cfg.aiTimeoutSec) * time.Second,
		AllowPrivateNetwork: cfg.aiAllowPrivateNetwork,
	})
	if err != nil {
		return nil, nil, cfg, nil, serializer.NewError(serializer.CodeInternalSetting, err.Error(), err)
	}
	return dep, actor, cfg, cli, nil
}

func extractOwnedDocumentText(
	ctx context.Context,
	dep dependency.Dep,
	actor *ent.User,
	rawFileID string,
	cfg rawIntelligenceSettings,
) (*ent.File, string, error) {
	hasher := dep.HashIDEncoder()
	fileID, err := hasher.Decode(strings.TrimSpace(rawFileID), hashid.FileID)
	if err != nil {
		return nil, "", serializer.NewError(serializer.CodeNotFound, "Document not found", err)
	}
	db := dep.DBClient()
	fi, err := db.File.Query().
		Where(
			file.ID(fileID),
			file.OwnerID(actor.ID),
			file.Type(int(types.FileTypeFile)),
			file.IsSymbolic(false),
			file.FileChildrenNotNil(),
			file.DeletedAtIsNil(),
		).
		WithEntities().
		Only(ctx)
	if err != nil {
		if ent.IsNotFound(err) {
			return nil, "", serializer.NewError(serializer.CodeNotFound, "Document not found", err)
		}
		return nil, "", serializer.NewError(serializer.CodeDBError, "Failed to load document", err)
	}

	activePaths, err := dep.FileClient().ActiveFolderVirtualPaths(ctx, actor.ID)
	if err != nil {
		return nil, "", serializer.NewError(serializer.CodeDBError, "Failed to resolve folder paths", err)
	}
	if _, active := activePaths[fi.FileChildren]; !active {
		return nil, "", serializer.NewError(serializer.CodeNotFound, "Document not found", nil)
	}

	var primary *ent.Entity
	for _, e := range fi.Edges.Entities {
		if e.ID == fi.PrimaryEntity && e.UploadSessionID == nil && e.DeletedAt == nil {
			primary = e
			break
		}
	}
	if primary == nil {
		return nil, "", serializer.NewError(serializer.CodeNotFound, "Document content unavailable", nil)
	}

	// Fast path: reuse indexed full text (including OCR'd PDF text) when content SHA matches.
	if idxRow, idxErr := db.FileSearchIndex.Query().
		Where(
			filesearchindex.FileID(fi.ID),
			filesearchindex.OwnerID(actor.ID),
			filesearchindex.DeletedAtIsNil(),
		).
		Only(ctx); idxErr == nil && idxRow != nil && strings.TrimSpace(idxRow.ContentText) != "" {
		if primary.ContentSha256 == "" || idxRow.ContentSha256 == primary.ContentSha256 {
			return fi, idxRow.ContentText, nil
		}
	}

	if !extract.IsIndexable(fi.Name) {
		return nil, "", serializer.NewError(serializer.CodeParamErr, "File type does not support text extraction", extract.ErrUnsupportedType)
	}

	m := manager.NewFileManager(dep, actor)
	defer m.Recycle()
	src, err := m.GetEntitySource(ctx, primary.ID)
	if err != nil {
		return nil, "", serializer.NewError(serializer.CodeDBError, "Failed to open document stream", err)
	}
	defer src.Close()

	var ocrProv extract.OCRProvider
	var maxOCRBytes int64
	if cfg.isOCRActive() {
		maxOCRBytes = int64(cfg.ocrMaxSizeMB) * 1024 * 1024
		ocrProv, _ = extract.NewOCRProvider(extract.OCRConfig{
			Enabled:             true,
			Mode:                cfg.ocrMode,
			Endpoint:            cfg.ocrEndpoint,
			Token:               cfg.ocrToken,
			Command:             cfg.ocrCommand,
			Timeout:             time.Duration(cfg.ocrTimeoutSec) * time.Second,
			MaxPDFBytes:         maxOCRBytes,
			AllowPrivateNetwork: cfg.ocrAllowPrivateNetwork,
		})
	}

	res, err := extract.ExtractWithOptions(ctx, fi.Name, src, extract.ExtractOptions{
		FileID:      fi.ID,
		OCR:         ocrProv,
		MaxOCRBytes: maxOCRBytes,
	})
	if err != nil {
		if errors.Is(err, extract.ErrUnsupportedType) {
			return nil, "", serializer.NewError(serializer.CodeParamErr, "File type does not support text extraction", err)
		}
		return nil, "", serializer.NewError(serializer.CodeDBError, "Failed to extract document text", err)
	}
	if res == nil || strings.TrimSpace(res.Text) == "" {
		return nil, "", serializer.NewError(serializer.CodeParamErr, "Document contains no extractable text", nil)
	}
	return fi, res.Text, nil
}

func resolveAILanguageInstruction(raw string) string {
	lang := strings.ToLower(strings.TrimSpace(raw))
	switch {
	case strings.HasPrefix(lang, "zh-tw"), strings.HasPrefix(lang, "zh-hk"):
		return "Respond in Traditional Chinese (繁體中文)."
	case strings.HasPrefix(lang, "zh"):
		return "Respond in Simplified Chinese (简体中文)."
	case strings.HasPrefix(lang, "ja"):
		return "Respond in Japanese (日本語)."
	case strings.HasPrefix(lang, "en"):
		return "Respond in English."
	default:
		return "Respond in the same language as the document content or user prompt."
	}
}

func validateHTTPURLSyntax(raw string) error {
	parsed, err := url.Parse(strings.TrimSpace(raw))
	if err != nil {
		return err
	}
	scheme := strings.ToLower(parsed.Scheme)
	if scheme != "http" && scheme != "https" {
		return fmt.Errorf("scheme must be http or https")
	}
	if strings.TrimSpace(parsed.Hostname()) == "" {
		return fmt.Errorf("host is required")
	}
	return nil
}

func upsertSettingValues(ctx context.Context, db *ent.Client, kv cache.Driver, pairs map[string]string) error {
	keys := make([]string, 0, len(pairs))
	for k, v := range pairs {
		affected, err := db.Setting.Update().
			Where(entsetting.Name(k)).
			SetValue(v).
			Save(ctx)
		if err != nil {
			return err
		}
		if affected == 0 {
			if _, createErr := db.Setting.Create().
				SetName(k).
				SetValue(v).
				Save(ctx); createErr != nil {
				// Handle concurrent insert race cleanly with one retry update.
				if _, retryErr := db.Setting.Update().Where(entsetting.Name(k)).SetValue(v).Save(ctx); retryErr != nil {
					return createErr
				}
			}
		}
		keys = append(keys, k)
	}
	if kv != nil && len(keys) > 0 {
		_ = kv.Delete("setting_", keys...)
	}
	return nil
}
