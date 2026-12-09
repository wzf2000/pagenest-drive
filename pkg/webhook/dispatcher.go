package webhook

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"sync"
	"sync/atomic"
	"time"

	"github.com/cloudreve/Cloudreve/v4/ent"
	"github.com/cloudreve/Cloudreve/v4/ent/webhookdelivery"
	"github.com/cloudreve/Cloudreve/v4/inventory"
	"github.com/cloudreve/Cloudreve/v4/pkg/logging"
	"github.com/gofrs/uuid"
)

const (
	defaultWorkerCount    = 4
	defaultQueueSize      = 512
	defaultBaseBackoff    = 1 * time.Second
	defaultMaxBackoff     = 30 * time.Second
	defaultRequestTimeout = 10 * time.Second
	maxResponseBodyBytes  = 4096
	maxErrorMessageBytes  = 1024
)

type (
	Dispatcher interface {
		Emit(ctx context.Context, event string, data any)
		SendTest(ctx context.Context, webhookID int) (*ent.WebhookDelivery, error)
		Shutdown(ctx context.Context)
	}

	Envelope struct {
		ID        string    `json:"id"`
		Event     string    `json:"event"`
		Timestamp time.Time `json:"timestamp"`
		SiteURL   string    `json:"site_url,omitempty"`
		Data      any       `json:"data"`
	}

	Option func(*dispatcherOptions)

	dispatcherOptions struct {
		workerCount     int
		queueSize       int
		baseBackoff     time.Duration
		maxBackoff      time.Duration
		requestTimeout  time.Duration
		ssrfPolicy      SSRFPolicy
		httpClient      *http.Client
		siteURLProvider func(context.Context) string
	}

	deliveryJob struct {
		webhook       *ent.Webhook
		deliveryRowID int
		deliveryID    string
		event         string
		payload       []byte
	}

	dispatcher struct {
		client  inventory.WebhookClient
		logger  logging.Logger
		opts    dispatcherOptions
		httpCli *http.Client

		ctx      context.Context
		cancel   context.CancelFunc
		jobs     chan deliveryJob
		wg       sync.WaitGroup
		stopOnce sync.Once
		closed   atomic.Bool
		mu       sync.RWMutex
	}
)

func WithWorkerCount(n int) Option {
	return func(o *dispatcherOptions) {
		if n > 0 {
			o.workerCount = n
		}
	}
}

func WithQueueSize(n int) Option {
	return func(o *dispatcherOptions) {
		if n > 0 {
			o.queueSize = n
		}
	}
}

func WithBaseBackoff(d time.Duration) Option {
	return func(o *dispatcherOptions) {
		if d > 0 {
			o.baseBackoff = d
		}
	}
}

func WithMaxBackoff(d time.Duration) Option {
	return func(o *dispatcherOptions) {
		if d > 0 {
			o.maxBackoff = d
		}
	}
}

func WithRequestTimeout(d time.Duration) Option {
	return func(o *dispatcherOptions) {
		if d > 0 {
			o.requestTimeout = d
		}
	}
}

func WithSSRFPolicy(p SSRFPolicy) Option {
	return func(o *dispatcherOptions) {
		o.ssrfPolicy = p
	}
}

func WithHTTPClient(c *http.Client) Option {
	return func(o *dispatcherOptions) {
		o.httpClient = c
	}
}

func WithSiteURLProvider(fn func(context.Context) string) Option {
	return func(o *dispatcherOptions) {
		o.siteURLProvider = fn
	}
}

func NewDispatcher(client inventory.WebhookClient, l logging.Logger, opts ...Option) Dispatcher {
	o := dispatcherOptions{
		workerCount:    defaultWorkerCount,
		queueSize:      defaultQueueSize,
		baseBackoff:    defaultBaseBackoff,
		maxBackoff:     defaultMaxBackoff,
		requestTimeout: defaultRequestTimeout,
	}
	for _, opt := range opts {
		opt(&o)
	}
	httpCli := o.httpClient
	if httpCli == nil {
		httpCli = NewSafeHTTPClient(o.requestTimeout, o.ssrfPolicy)
	}
	ctx, cancel := context.WithCancel(context.Background())
	d := &dispatcher{
		client:  client,
		logger:  l,
		opts:    o,
		httpCli: httpCli,
		ctx:     ctx,
		cancel:  cancel,
		jobs:    make(chan deliveryJob, o.queueSize),
	}
	for i := 0; i < o.workerCount; i++ {
		d.wg.Add(1)
		go d.worker()
	}
	return d
}

func (d *dispatcher) worker() {
	defer d.wg.Done()
	for job := range d.jobs {
		d.deliverWithRetry(d.ctx, job)
	}
}

func (d *dispatcher) Emit(ctx context.Context, event string, data any) {
	if d.closed.Load() || !inventory.IsValidWebhookEvent(event) || d.client == nil {
		return
	}
	queryCtx := context.WithoutCancel(ctx)
	hooks, err := d.client.ListEnabledForEvent(queryCtx, event)
	if err != nil {
		if d.logger != nil {
			d.logger.Warning("Webhook: failed to list hooks for event %q: %s", event, err)
		}
		return
	}
	if len(hooks) == 0 {
		return
	}

	siteURL := ""
	if d.opts.siteURLProvider != nil {
		siteURL = d.opts.siteURLProvider(queryCtx)
	}
	now := time.Now().UTC()

	for _, hook := range hooks {
		deliveryID := uuid.Must(uuid.NewV4()).String()
		payloadBytes, err := json.Marshal(Envelope{
			ID:        deliveryID,
			Event:     event,
			Timestamp: now,
			SiteURL:   siteURL,
			Data:      data,
		})
		if err != nil {
			if d.logger != nil {
				d.logger.Warning("Webhook: failed to marshal payload for hook %d: %s", hook.ID, err)
			}
			continue
		}

		row, err := d.client.CreateDelivery(queryCtx, &inventory.CreateWebhookDeliveryParams{
			WebhookID:  hook.ID,
			DeliveryID: deliveryID,
			Event:      event,
			Payload:    string(payloadBytes),
		})
		if err != nil {
			if d.logger != nil {
				d.logger.Warning("Webhook: failed to create delivery log for hook %d: %s", hook.ID, err)
			}
			continue
		}

		d.mu.RLock()
		if d.closed.Load() {
			d.mu.RUnlock()
			_ = d.client.UpdateDeliveryResult(queryCtx, row.ID, hook.ID, &inventory.UpdateWebhookDeliveryResultParams{
				Status:       webhookdelivery.StatusFailed,
				ErrorMessage: "webhook dispatcher shutting down",
			})
			continue
		}
		job := deliveryJob{
			webhook:       hook,
			deliveryRowID: row.ID,
			deliveryID:    deliveryID,
			event:         event,
			payload:       payloadBytes,
		}
		select {
		case d.jobs <- job:
			d.mu.RUnlock()
		default:
			d.mu.RUnlock()
			if d.logger != nil {
				d.logger.Warning("Webhook: queue full, dropping delivery %s for hook %d", deliveryID, hook.ID)
			}
			_ = d.client.UpdateDeliveryResult(queryCtx, row.ID, hook.ID, &inventory.UpdateWebhookDeliveryResultParams{
				Status:       webhookdelivery.StatusFailed,
				ErrorMessage: "webhook delivery queue saturated",
			})
		}
	}
}

func (d *dispatcher) SendTest(ctx context.Context, webhookID int) (*ent.WebhookDelivery, error) {
	hook, err := d.client.GetByID(ctx, webhookID)
	if err != nil {
		return nil, err
	}
	siteURL := ""
	if d.opts.siteURLProvider != nil {
		siteURL = d.opts.siteURLProvider(ctx)
	}
	deliveryID := uuid.Must(uuid.NewV4()).String()
	testEvent := inventory.WebhookEventUploadCompleted
	if len(hook.Events) > 0 && inventory.IsValidWebhookEvent(hook.Events[0]) {
		testEvent = hook.Events[0]
	}
	payloadBytes, err := json.Marshal(Envelope{
		ID:        deliveryID,
		Event:     testEvent,
		Timestamp: time.Now().UTC(),
		SiteURL:   siteURL,
		Data: map[string]any{
			"test":       true,
			"webhook_id": hook.ID,
			"name":       hook.Name,
		},
	})
	if err != nil {
		return nil, err
	}
	row, err := d.client.CreateDelivery(ctx, &inventory.CreateWebhookDeliveryParams{
		WebhookID:  hook.ID,
		DeliveryID: deliveryID,
		Event:      testEvent,
		Payload:    string(payloadBytes),
	})
	if err != nil {
		return nil, err
	}

	// Perform single synchronous attempt for immediate admin feedback without blocking on long retry loops.
	singleHook := *hook
	singleHook.MaxRetries = 0
	d.deliverWithRetry(ctx, deliveryJob{
		webhook:       &singleHook,
		deliveryRowID: row.ID,
		deliveryID:    deliveryID,
		event:         testEvent,
		payload:       payloadBytes,
	})
	return d.client.GetClient().WebhookDelivery.Get(ctx, row.ID)
}

func (d *dispatcher) deliverWithRetry(ctx context.Context, job deliveryJob) {
	maxAttempts := 1 + max(0, job.webhook.MaxRetries)
	if maxAttempts > 11 {
		maxAttempts = 11
	}

	var (
		lastStatus   *int
		lastBody     string
		lastErrMsg   string
		totalElapsed int64
		succeeded    bool
		attemptsDone int
	)

	for attempt := 0; attempt < maxAttempts; attempt++ {
		attemptsDone = attempt + 1
		start := time.Now()
		statusCode, respBody, err := d.sendOnce(ctx, job)
		elapsed := time.Since(start).Milliseconds()
		totalElapsed += elapsed
		if statusCode > 0 {
			sc := statusCode
			lastStatus = &sc
		}
		if respBody != "" {
			lastBody = respBody
		}
		if err == nil && statusCode >= 200 && statusCode < 300 {
			lastErrMsg = ""
			succeeded = true
			break
		}
		if err != nil {
			lastErrMsg = truncateString(err.Error(), maxErrorMessageBytes)
		} else {
			lastErrMsg = fmt.Sprintf("unexpected HTTP status %d", statusCode)
		}

		// Do not retry blocked SSRF destinations or shutdown cancellations.
		if errors.Is(err, ErrSSRFBlocked) || ctx.Err() != nil {
			break
		}
		if attempt+1 >= maxAttempts {
			break
		}
		delay := d.backoffForAttempt(attempt)
		timer := time.NewTimer(delay)
		select {
		case <-ctx.Done():
			timer.Stop()
			lastErrMsg = truncateString(ctx.Err().Error(), maxErrorMessageBytes)
			goto finish
		case <-timer.C:
		}
	}

finish:
	now := time.Now().UTC()
	status := webhookdelivery.StatusFailed
	if succeeded {
		status = webhookdelivery.StatusSuccess
	}
	updateCtx := context.WithoutCancel(ctx)
	if err := d.client.UpdateDeliveryResult(updateCtx, job.deliveryRowID, job.webhook.ID, &inventory.UpdateWebhookDeliveryResultParams{
		Status:       status,
		AttemptCount: attemptsDone,
		HTTPStatus:   lastStatus,
		ResponseBody: lastBody,
		ErrorMessage: lastErrMsg,
		DurationMS:   totalElapsed,
		DeliveredAt:  &now,
	}); err != nil && d.logger != nil {
		d.logger.Warning("Webhook: failed to persist delivery result %d: %s", job.deliveryRowID, err)
	}
}

func (d *dispatcher) sendOnce(ctx context.Context, job deliveryJob) (int, string, error) {
	if _, err := ValidateTargetURL(ctx, job.webhook.URL, d.opts.ssrfPolicy); err != nil {
		return 0, "", err
	}
	reqCtx, cancel := context.WithTimeout(ctx, d.opts.requestTimeout)
	defer cancel()

	req, err := http.NewRequestWithContext(reqCtx, http.MethodPost, job.webhook.URL, bytes.NewReader(job.payload))
	if err != nil {
		return 0, "", err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("User-Agent", "PageNest-Webhook/1.0")
	req.Header.Set(EventHeader, job.event)
	req.Header.Set(DeliveryHeader, job.deliveryID)
	if job.webhook.Secret != "" {
		req.Header.Set(SignatureHeader, SignPayload(job.webhook.Secret, job.payload))
	}

	resp, err := d.httpCli.Do(req)
	if err != nil {
		return 0, "", err
	}
	defer resp.Body.Close()

	bodyBytes, _ := io.ReadAll(io.LimitReader(resp.Body, maxResponseBodyBytes))
	return resp.StatusCode, string(bodyBytes), nil
}

func (d *dispatcher) backoffForAttempt(attempt int) time.Duration {
	delay := d.opts.baseBackoff
	for i := 0; i < attempt; i++ {
		if delay >= d.opts.maxBackoff/2 {
			return d.opts.maxBackoff
		}
		delay *= 2
	}
	if delay > d.opts.maxBackoff {
		return d.opts.maxBackoff
	}
	return delay
}

func (d *dispatcher) Shutdown(ctx context.Context) {
	d.stopOnce.Do(func() {
		d.mu.Lock()
		d.closed.Store(true)
		close(d.jobs)
		d.mu.Unlock()
		d.cancel()

		done := make(chan struct{})
		go func() {
			defer close(done)
			d.wg.Wait()
		}()
		select {
		case <-done:
		case <-ctx.Done():
		}
	})
}

func truncateString(s string, maxLen int) string {
	if len(s) <= maxLen {
		return s
	}
	return s[:maxLen]
}
