package inventory

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"entgo.io/ent/dialect/sql"
	"github.com/wzf2000/pagenest-drive/ent"
	"github.com/wzf2000/pagenest-drive/ent/webhook"
	"github.com/wzf2000/pagenest-drive/ent/webhookdelivery"
)

const (
	WebhookEventUploadCompleted         = "upload.completed"
	WebhookEventFileRequestSubmitted    = "file_request.submitted"
	WebhookEventShareDownloaded         = "share.downloaded"
	WebhookEventShareCommented          = "share.commented"
	WebhookEventQuotaWarning            = "quota.warning"
	WebhookEventSecurityDownloadAnomaly = "security.download_anomaly"
)

var (
	AllWebhookEvents = []string{
		WebhookEventUploadCompleted,
		WebhookEventFileRequestSubmitted,
		WebhookEventShareDownloaded,
		WebhookEventShareCommented,
		WebhookEventQuotaWarning,
		WebhookEventSecurityDownloadAnomaly,
	}

	ErrWebhookNotFound = errors.New("webhook not found")
)

type (
	WebhookClient interface {
		TxOperator
		Create(ctx context.Context, params *CreateWebhookParams) (*ent.Webhook, error)
		Update(ctx context.Context, id int, params *UpdateWebhookParams) (*ent.Webhook, error)
		Delete(ctx context.Context, id int) error
		GetByID(ctx context.Context, id int) (*ent.Webhook, error)
		List(ctx context.Context, page, pageSize int) ([]*ent.Webhook, *PaginationResults, error)
		ListEnabledForEvent(ctx context.Context, event string) ([]*ent.Webhook, error)
		CreateDelivery(ctx context.Context, params *CreateWebhookDeliveryParams) (*ent.WebhookDelivery, error)
		UpdateDeliveryResult(ctx context.Context, deliveryRowID, webhookID int, params *UpdateWebhookDeliveryResultParams) error
		ListDeliveries(ctx context.Context, webhookID, page, pageSize int) ([]*ent.WebhookDelivery, *PaginationResults, error)
	}

	CreateWebhookParams struct {
		Name       string
		URL        string
		Secret     string
		Events     []string
		Enabled    bool
		MaxRetries int
	}

	UpdateWebhookParams struct {
		Name       *string
		URL        *string
		Secret     *string
		Events     *[]string
		Enabled    *bool
		MaxRetries *int
	}

	CreateWebhookDeliveryParams struct {
		WebhookID  int
		DeliveryID string
		Event      string
		Payload    string
	}

	UpdateWebhookDeliveryResultParams struct {
		Status       webhookdelivery.Status
		AttemptCount int
		HTTPStatus   *int
		ResponseBody string
		ErrorMessage string
		DurationMS   int64
		DeliveredAt  *time.Time
	}
)

func IsValidWebhookEvent(ev string) bool {
	for _, candidate := range AllWebhookEvents {
		if ev == candidate {
			return true
		}
	}
	return false
}

func NormalizeWebhookEvents(events []string) ([]string, error) {
	if len(events) == 0 {
		return nil, fmt.Errorf("at least one webhook event is required")
	}
	seen := make(map[string]struct{}, len(events))
	out := make([]string, 0, len(events))
	for _, raw := range events {
		ev := strings.TrimSpace(raw)
		if ev == "" {
			continue
		}
		if !IsValidWebhookEvent(ev) {
			return nil, fmt.Errorf("unsupported webhook event %q", ev)
		}
		if _, ok := seen[ev]; ok {
			continue
		}
		seen[ev] = struct{}{}
		out = append(out, ev)
	}
	if len(out) == 0 {
		return nil, fmt.Errorf("at least one webhook event is required")
	}
	return out, nil
}

func NewWebhookClient(client *ent.Client) WebhookClient {
	return &webhookClient{client: client}
}

type webhookClient struct {
	client *ent.Client
}

func (c *webhookClient) SetClient(newClient *ent.Client) TxOperator {
	return &webhookClient{client: newClient}
}

func (c *webhookClient) GetClient() *ent.Client {
	return c.client
}

func (c *webhookClient) Create(ctx context.Context, params *CreateWebhookParams) (*ent.Webhook, error) {
	maxRetries := params.MaxRetries
	if maxRetries < 0 {
		maxRetries = 0
	}
	if maxRetries > 10 {
		maxRetries = 10
	}
	return c.client.Webhook.Create().
		SetName(params.Name).
		SetURL(params.URL).
		SetSecret(params.Secret).
		SetEvents(params.Events).
		SetEnabled(params.Enabled).
		SetMaxRetries(maxRetries).
		Save(ctx)
}

func (c *webhookClient) Update(ctx context.Context, id int, params *UpdateWebhookParams) (*ent.Webhook, error) {
	u := c.client.Webhook.UpdateOneID(id)
	if params.Name != nil {
		u.SetName(*params.Name)
	}
	if params.URL != nil {
		u.SetURL(*params.URL)
	}
	if params.Secret != nil && *params.Secret != "" {
		u.SetSecret(*params.Secret)
	}
	if params.Events != nil {
		u.SetEvents(*params.Events)
	}
	if params.Enabled != nil {
		u.SetEnabled(*params.Enabled)
	}
	if params.MaxRetries != nil {
		mr := *params.MaxRetries
		if mr < 0 {
			mr = 0
		}
		if mr > 10 {
			mr = 10
		}
		u.SetMaxRetries(mr)
	}
	return u.Save(ctx)
}

func (c *webhookClient) Delete(ctx context.Context, id int) error {
	affected, err := c.client.Webhook.Delete().Where(webhook.ID(id)).Exec(ctx)
	if err != nil {
		return err
	}
	if affected == 0 {
		return ErrWebhookNotFound
	}
	return nil
}

func (c *webhookClient) GetByID(ctx context.Context, id int) (*ent.Webhook, error) {
	return c.client.Webhook.Get(ctx, id)
}

func (c *webhookClient) List(ctx context.Context, page, pageSize int) ([]*ent.Webhook, *PaginationResults, error) {
	if page < 1 {
		page = 1
	}
	if pageSize <= 0 {
		pageSize = 20
	}
	if pageSize > 100 {
		pageSize = 100
	}
	q := c.client.Webhook.Query()
	total, err := q.Clone().Count(ctx)
	if err != nil {
		return nil, nil, err
	}
	items, err := q.Order(webhook.ByID(sql.OrderDesc())).
		Offset((page - 1) * pageSize).
		Limit(pageSize).
		All(ctx)
	if err != nil {
		return nil, nil, err
	}
	return items, &PaginationResults{
		Page:       page,
		PageSize:   pageSize,
		TotalItems: total,
	}, nil
}

func (c *webhookClient) ListEnabledForEvent(ctx context.Context, event string) ([]*ent.Webhook, error) {
	items, err := c.client.Webhook.Query().
		Where(webhook.Enabled(true)).
		Order(webhook.ByID(sql.OrderAsc())).
		All(ctx)
	if err != nil {
		return nil, err
	}
	matched := make([]*ent.Webhook, 0, len(items))
	for _, item := range items {
		for _, subscribed := range item.Events {
			if subscribed == event {
				matched = append(matched, item)
				break
			}
		}
	}
	return matched, nil
}

func (c *webhookClient) CreateDelivery(ctx context.Context, params *CreateWebhookDeliveryParams) (*ent.WebhookDelivery, error) {
	return c.client.WebhookDelivery.Create().
		SetWebhookID(params.WebhookID).
		SetDeliveryID(params.DeliveryID).
		SetEvent(params.Event).
		SetPayload(params.Payload).
		SetStatus(webhookdelivery.StatusPending).
		Save(ctx)
}

func (c *webhookClient) UpdateDeliveryResult(ctx context.Context, deliveryRowID, webhookID int, params *UpdateWebhookDeliveryResultParams) error {
	du := c.client.WebhookDelivery.UpdateOneID(deliveryRowID).
		SetStatus(params.Status).
		SetAttemptCount(params.AttemptCount).
		SetResponseBody(params.ResponseBody).
		SetErrorMessage(params.ErrorMessage).
		SetDurationMs(params.DurationMS)
	if params.HTTPStatus != nil {
		du.SetHTTPStatus(*params.HTTPStatus)
	}
	if params.DeliveredAt != nil {
		du.SetDeliveredAt(*params.DeliveredAt)
	}
	if err := du.Exec(ctx); err != nil {
		return err
	}

	wu := c.client.Webhook.UpdateOneID(webhookID).
		SetLastError(params.ErrorMessage)
	if params.HTTPStatus != nil {
		wu.SetLastStatusCode(*params.HTTPStatus)
	} else {
		wu.ClearLastStatusCode()
	}
	if params.DeliveredAt != nil {
		wu.SetLastDeliveredAt(*params.DeliveredAt)
	}
	return wu.Exec(ctx)
}

func (c *webhookClient) ListDeliveries(ctx context.Context, webhookID, page, pageSize int) ([]*ent.WebhookDelivery, *PaginationResults, error) {
	exists, err := c.client.Webhook.Query().Where(webhook.ID(webhookID)).Exist(ctx)
	if err != nil {
		return nil, nil, err
	}
	if !exists {
		return nil, nil, ErrWebhookNotFound
	}
	if page < 1 {
		page = 1
	}
	if pageSize <= 0 {
		pageSize = 20
	}
	if pageSize > 100 {
		pageSize = 100
	}
	q := c.client.WebhookDelivery.Query().
		Where(webhookdelivery.WebhookID(webhookID))
	total, err := q.Clone().Count(ctx)
	if err != nil {
		return nil, nil, err
	}
	items, err := q.Order(webhookdelivery.ByID(sql.OrderDesc())).
		Offset((page - 1) * pageSize).
		Limit(pageSize).
		All(ctx)
	if err != nil {
		return nil, nil, err
	}
	return items, &PaginationResults{
		Page:       page,
		PageSize:   pageSize,
		TotalItems: total,
	}, nil
}
