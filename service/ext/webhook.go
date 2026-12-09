package ext

import (
	"context"
	"errors"
	"strings"
	"time"

	"github.com/cloudreve/Cloudreve/v4/application/dependency"
	"github.com/cloudreve/Cloudreve/v4/ent"
	"github.com/cloudreve/Cloudreve/v4/inventory"
	"github.com/cloudreve/Cloudreve/v4/pkg/audit"
	"github.com/cloudreve/Cloudreve/v4/pkg/hashid"
	"github.com/cloudreve/Cloudreve/v4/pkg/serializer"
	"github.com/cloudreve/Cloudreve/v4/pkg/util"
	"github.com/cloudreve/Cloudreve/v4/pkg/webhook"
)

type (
	WebhookDTO struct {
		ID              string     `json:"id"`
		Name            string     `json:"name"`
		URL             string     `json:"url"`
		HasSecret       bool       `json:"has_secret"`
		SecretPreview   string     `json:"secret_preview,omitempty"`
		GeneratedSecret string     `json:"generated_secret,omitempty"`
		Events          []string   `json:"events"`
		Enabled         bool       `json:"enabled"`
		MaxRetries      int        `json:"max_retries"`
		LastStatusCode  *int       `json:"last_status_code,omitempty"`
		LastError       string     `json:"last_error,omitempty"`
		LastDeliveredAt *time.Time `json:"last_delivered_at,omitempty"`
		CreatedAt       time.Time  `json:"created_at"`
		UpdatedAt       time.Time  `json:"updated_at"`
	}

	WebhookListResponse struct {
		Items           []WebhookDTO                 `json:"items"`
		AvailableEvents []string                     `json:"available_events"`
		Pagination      *inventory.PaginationResults `json:"pagination"`
	}

	WebhookDeliveryDTO struct {
		ID           string     `json:"id"`
		DeliveryID   string     `json:"delivery_id"`
		Event        string     `json:"event"`
		Payload      string     `json:"payload"`
		Status       string     `json:"status"`
		AttemptCount int        `json:"attempt_count"`
		HTTPStatus   *int       `json:"http_status,omitempty"`
		ResponseBody string     `json:"response_body,omitempty"`
		ErrorMessage string     `json:"error_message,omitempty"`
		DurationMS   int64      `json:"duration_ms"`
		DeliveredAt  *time.Time `json:"delivered_at,omitempty"`
		CreatedAt    time.Time  `json:"created_at"`
	}

	WebhookDeliveryListResponse struct {
		Items      []WebhookDeliveryDTO         `json:"items"`
		Pagination *inventory.PaginationResults `json:"pagination"`
	}

	CreateWebhookInput struct {
		Name       string   `json:"name" binding:"required,min=1,max=128"`
		URL        string   `json:"url" binding:"required,max=2048"`
		Secret     string   `json:"secret" binding:"max=256"`
		Events     []string `json:"events" binding:"required,min=1"`
		Enabled    *bool    `json:"enabled"`
		MaxRetries *int     `json:"max_retries" binding:"omitempty,min=0,max=10"`
	}

	UpdateWebhookInput struct {
		Name       *string   `json:"name" binding:"omitempty,min=1,max=128"`
		URL        *string   `json:"url" binding:"omitempty,max=2048"`
		Secret     *string   `json:"secret" binding:"omitempty,max=256"`
		Events     *[]string `json:"events" binding:"omitempty,min=1"`
		Enabled    *bool     `json:"enabled"`
		MaxRetries *int      `json:"max_retries" binding:"omitempty,min=0,max=10"`
	}
)

func ListWebhooks(c context.Context, page, pageSize int) (*WebhookListResponse, error) {
	dep := dependency.FromContext(c)
	items, pagination, err := dep.WebhookClient().List(c, page, pageSize)
	if err != nil {
		return nil, serializer.NewError(serializer.CodeDBError, "Failed to list webhooks", err)
	}
	hasher := dep.HashIDEncoder()
	dtos := make([]WebhookDTO, 0, len(items))
	for _, item := range items {
		dtos = append(dtos, buildWebhookDTO(item, hasher, ""))
	}
	return &WebhookListResponse{
		Items:           dtos,
		AvailableEvents: append([]string(nil), inventory.AllWebhookEvents...),
		Pagination:      pagination,
	}, nil
}

func CreateWebhook(c context.Context, req *CreateWebhookInput) (*WebhookDTO, error) {
	dep := dependency.FromContext(c)
	targetURL := strings.TrimSpace(req.URL)
	if _, err := webhook.ValidateTargetURL(c, targetURL, webhook.SSRFPolicy{}); err != nil {
		return nil, serializer.NewError(serializer.CodeParamErr, err.Error(), err)
	}

	events, err := inventory.NormalizeWebhookEvents(req.Events)
	if err != nil {
		return nil, serializer.NewError(serializer.CodeParamErr, err.Error(), err)
	}

	secret := strings.TrimSpace(req.Secret)
	generated := ""
	if secret == "" {
		raw, err := util.SecureRandomString(32)
		if err != nil {
			return nil, serializer.NewError(serializer.CodeInternalSetting, "Failed to generate webhook secret", err)
		}
		secret = "whsec_" + raw
		generated = secret
	}

	enabled := true
	if req.Enabled != nil {
		enabled = *req.Enabled
	}
	maxRetries := 3
	if req.MaxRetries != nil {
		maxRetries = *req.MaxRetries
	}

	created, err := dep.WebhookClient().Create(c, &inventory.CreateWebhookParams{
		Name:       strings.TrimSpace(req.Name),
		URL:        targetURL,
		Secret:     secret,
		Events:     events,
		Enabled:    enabled,
		MaxRetries: maxRetries,
	})
	if err != nil {
		return nil, serializer.NewError(serializer.CodeDBError, "Failed to create webhook", err)
	}
	dto := buildWebhookDTO(created, dep.HashIDEncoder(), generated)
	RecordAudit(c, audit.Entry{
		Action:     "admin.webhook_create",
		Category:   "admin",
		TargetType: "webhook",
		TargetID:   dto.ID,
		TargetName: dto.Name,
		Details:    map[string]any{"events": dto.Events, "enabled": dto.Enabled},
	})
	return &dto, nil
}

func GetWebhook(c context.Context, rawID string) (*WebhookDTO, error) {
	dep := dependency.FromContext(c)
	id, err := dep.HashIDEncoder().Decode(rawID, hashid.WebhookID)
	if err != nil {
		return nil, serializer.NewError(serializer.CodeNotFound, "Webhook not found", err)
	}
	item, err := dep.WebhookClient().GetByID(c, id)
	if err != nil {
		if ent.IsNotFound(err) {
			return nil, serializer.NewError(serializer.CodeNotFound, "Webhook not found", err)
		}
		return nil, serializer.NewError(serializer.CodeDBError, "Failed to load webhook", err)
	}
	dto := buildWebhookDTO(item, dep.HashIDEncoder(), "")
	return &dto, nil
}

func UpdateWebhook(c context.Context, rawID string, req *UpdateWebhookInput) (*WebhookDTO, error) {
	dep := dependency.FromContext(c)
	id, err := dep.HashIDEncoder().Decode(rawID, hashid.WebhookID)
	if err != nil {
		return nil, serializer.NewError(serializer.CodeNotFound, "Webhook not found", err)
	}

	params := &inventory.UpdateWebhookParams{
		Enabled:    req.Enabled,
		MaxRetries: req.MaxRetries,
	}
	if req.Name != nil {
		trimmed := strings.TrimSpace(*req.Name)
		if trimmed == "" {
			return nil, serializer.NewError(serializer.CodeParamErr, "Webhook name cannot be empty", nil)
		}
		params.Name = &trimmed
	}
	if req.URL != nil {
		trimmed := strings.TrimSpace(*req.URL)
		if _, err := webhook.ValidateTargetURL(c, trimmed, webhook.SSRFPolicy{}); err != nil {
			return nil, serializer.NewError(serializer.CodeParamErr, err.Error(), err)
		}
		params.URL = &trimmed
	}
	if req.Secret != nil && strings.TrimSpace(*req.Secret) != "" {
		trimmed := strings.TrimSpace(*req.Secret)
		params.Secret = &trimmed
	}
	if req.Events != nil {
		events, err := inventory.NormalizeWebhookEvents(*req.Events)
		if err != nil {
			return nil, serializer.NewError(serializer.CodeParamErr, err.Error(), err)
		}
		params.Events = &events
	}

	updated, err := dep.WebhookClient().Update(c, id, params)
	if err != nil {
		if ent.IsNotFound(err) {
			return nil, serializer.NewError(serializer.CodeNotFound, "Webhook not found", err)
		}
		return nil, serializer.NewError(serializer.CodeDBError, "Failed to update webhook", err)
	}
	dto := buildWebhookDTO(updated, dep.HashIDEncoder(), "")
	RecordAudit(c, audit.Entry{
		Action:     "admin.webhook_update",
		Category:   "admin",
		TargetType: "webhook",
		TargetID:   dto.ID,
		TargetName: dto.Name,
		Details:    map[string]any{"events": dto.Events, "enabled": dto.Enabled},
	})
	return &dto, nil
}

func DeleteWebhook(c context.Context, rawID string) error {
	dep := dependency.FromContext(c)
	id, err := dep.HashIDEncoder().Decode(rawID, hashid.WebhookID)
	if err != nil {
		return serializer.NewError(serializer.CodeNotFound, "Webhook not found", err)
	}
	if err := dep.WebhookClient().Delete(c, id); err != nil {
		if errors.Is(err, inventory.ErrWebhookNotFound) || ent.IsNotFound(err) {
			return serializer.NewError(serializer.CodeNotFound, "Webhook not found", err)
		}
		return serializer.NewError(serializer.CodeDBError, "Failed to delete webhook", err)
	}
	RecordAudit(c, audit.Entry{
		Action:     "admin.webhook_delete",
		Category:   "admin",
		TargetType: "webhook",
		TargetID:   rawID,
	})
	return nil
}

func SendTestWebhook(c context.Context, rawID string) (*WebhookDeliveryDTO, error) {
	dep := dependency.FromContext(c)
	hasher := dep.HashIDEncoder()
	id, err := hasher.Decode(rawID, hashid.WebhookID)
	if err != nil {
		return nil, serializer.NewError(serializer.CodeNotFound, "Webhook not found", err)
	}
	dispatcher := dep.WebhookDispatcher()
	if dispatcher == nil {
		return nil, serializer.NewError(serializer.CodeInternalSetting, "Webhook dispatcher unavailable", nil)
	}
	delivery, err := dispatcher.SendTest(c, id)
	if err != nil {
		if ent.IsNotFound(err) {
			return nil, serializer.NewError(serializer.CodeNotFound, "Webhook not found", err)
		}
		return nil, serializer.NewError(serializer.CodeDBError, "Failed to dispatch test webhook", err)
	}
	dto := buildWebhookDeliveryDTO(delivery, hasher)
	return &dto, nil
}

func ListWebhookDeliveries(c context.Context, rawID string, page, pageSize int) (*WebhookDeliveryListResponse, error) {
	dep := dependency.FromContext(c)
	hasher := dep.HashIDEncoder()
	id, err := hasher.Decode(rawID, hashid.WebhookID)
	if err != nil {
		return nil, serializer.NewError(serializer.CodeNotFound, "Webhook not found", err)
	}
	items, pagination, err := dep.WebhookClient().ListDeliveries(c, id, page, pageSize)
	if err != nil {
		if errors.Is(err, inventory.ErrWebhookNotFound) {
			return nil, serializer.NewError(serializer.CodeNotFound, "Webhook not found", err)
		}
		return nil, serializer.NewError(serializer.CodeDBError, "Failed to list webhook deliveries", err)
	}
	dtos := make([]WebhookDeliveryDTO, 0, len(items))
	for _, item := range items {
		dtos = append(dtos, buildWebhookDeliveryDTO(item, hasher))
	}
	return &WebhookDeliveryListResponse{
		Items:      dtos,
		Pagination: pagination,
	}, nil
}

func buildWebhookDTO(w *ent.Webhook, hasher hashid.Encoder, generatedSecret string) WebhookDTO {
	events := w.Events
	if events == nil {
		events = []string{}
	}
	preview := ""
	if len(w.Secret) > 4 {
		preview = "••••" + w.Secret[len(w.Secret)-4:]
	} else if len(w.Secret) > 0 {
		preview = "••••"
	}
	return WebhookDTO{
		ID:              hashid.EncodeWebhookID(hasher, w.ID),
		Name:            w.Name,
		URL:             w.URL,
		HasSecret:       w.Secret != "",
		SecretPreview:   preview,
		GeneratedSecret: generatedSecret,
		Events:          events,
		Enabled:         w.Enabled,
		MaxRetries:      w.MaxRetries,
		LastStatusCode:  w.LastStatusCode,
		LastError:       w.LastError,
		LastDeliveredAt: w.LastDeliveredAt,
		CreatedAt:       w.CreatedAt,
		UpdatedAt:       w.UpdatedAt,
	}
}

func buildWebhookDeliveryDTO(d *ent.WebhookDelivery, hasher hashid.Encoder) WebhookDeliveryDTO {
	return WebhookDeliveryDTO{
		ID:           hashid.EncodeWebhookDeliveryID(hasher, d.ID),
		DeliveryID:   d.DeliveryID,
		Event:        d.Event,
		Payload:      d.Payload,
		Status:       string(d.Status),
		AttemptCount: d.AttemptCount,
		HTTPStatus:   d.HTTPStatus,
		ResponseBody: d.ResponseBody,
		ErrorMessage: d.ErrorMessage,
		DurationMS:   d.DurationMs,
		DeliveredAt:  d.DeliveredAt,
		CreatedAt:    d.CreatedAt,
	}
}
