package webhook

import (
	"bytes"
	"context"
	stdsql "database/sql"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"entgo.io/ent/dialect/sql"
	"github.com/cloudreve/Cloudreve/v4/ent"
	"github.com/cloudreve/Cloudreve/v4/ent/webhookdelivery"
	"github.com/cloudreve/Cloudreve/v4/inventory"
	"github.com/cloudreve/Cloudreve/v4/pkg/logging"
	"github.com/stretchr/testify/require"
)

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(req *http.Request) (*http.Response, error) {
	return f(req)
}

func openWebhookTestEntClient(t *testing.T) *ent.Client {
	t.Helper()
	db, err := stdsql.Open("sqlite3", ":memory:")
	require.NoError(t, err)
	// Keep SQLite in-memory database on a single connection for concurrency safety.
	db.SetMaxOpenConns(1)
	t.Cleanup(func() { _ = db.Close() })

	drv := sql.OpenDB("sqlite3", db)
	client := ent.NewClient(ent.Driver(drv))
	require.NoError(t, client.Schema.Create(context.Background()))
	return client
}

func TestHMACSigningAndVerification(t *testing.T) {
	secret := "test-webhook-secret-key"
	payload := []byte(`{"event":"upload.completed","data":{"file_name":"notes.md"}}`)

	sig := SignPayload(secret, payload)
	require.True(t, VerifySignature(secret, payload, sig))
	require.False(t, VerifySignature("wrong-secret", payload, sig))
	require.False(t, VerifySignature(secret, []byte(`{"event":"tampered"}`), sig))
	require.False(t, VerifySignature(secret, payload, "invalid-prefix"))
	require.False(t, VerifySignature("", payload, sig))
}

func TestSSRFProtectionBlocksInternalTargetsAndRedirects(t *testing.T) {
	ctx := context.Background()
	blockedURLs := []string{
		"http://127.0.0.1:8080/hook",
		"http://localhost/hook",
		"http://sub.localhost/hook",
		"http://service.internal/hook",
		"http://nas.local/hook",
		"http://10.0.0.5/hook",
		"http://172.16.4.2/hook",
		"http://192.168.1.10/hook",
		"http://169.254.169.254/latest/meta-data/",
		"http://100.64.0.1/hook",
		"http://0.0.0.0/hook",
		"http://[::1]/hook",
		"http://[fc00::1]/hook",
		"http://[fe80::1]/hook",
		"http://[::ffff:127.0.0.1]/hook",
		"file:///etc/passwd",
		"ftp://example.com/hook",
	}

	for _, raw := range blockedURLs {
		_, err := ValidateTargetURL(ctx, raw, SSRFPolicy{})
		require.Error(t, err, "expected SSRF block for %s", raw)
		require.ErrorIs(t, err, ErrSSRFBlocked, "expected ErrSSRFBlocked for %s", raw)
	}

	for _, okURL := range []string{"https://example.com/webhooks/pagenest", "http://example.test/events"} {
		parsed, err := ValidateTargetURL(ctx, okURL, SSRFPolicy{})
		require.NoError(t, err)
		require.NotNil(t, parsed)
	}

	// DNS resolution pointing to a private/loopback IP must fail at dial time.
	clientWithPrivateDNS := NewSafeHTTPClient(2*time.Second, SSRFPolicy{
		LookupIP: func(ctx context.Context, host string) ([]net.IP, error) {
			return []net.IP{net.ParseIP("127.0.0.1")}, nil
		},
	})
	resp, err := clientWithPrivateDNS.Post("https://example.test/hook", "application/json", nil)
	if resp != nil {
		_ = resp.Body.Close()
	}
	require.Error(t, err)
	require.ErrorIs(t, err, ErrSSRFBlocked)

	// Redirecting from an allowed host to loopback must be blocked by NewSafeHTTPClient's CheckRedirect.
	safeClient := NewSafeHTTPClient(2*time.Second, SSRFPolicy{})
	redirectClient := &http.Client{
		Timeout:       2 * time.Second,
		CheckRedirect: safeClient.CheckRedirect,
		Transport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
			if req.URL.Host == "example.com" {
				return &http.Response{
					StatusCode: http.StatusFound,
					Header:     http.Header{"Location": []string{"http://127.0.0.1:9/secret"}},
					Body:       io.NopCloser(bytes.NewReader(nil)),
					Request:    req,
				}, nil
			}
			return nil, errors.New("unexpected dial after redirect")
		}),
	}
	rResp, rErr := redirectClient.Get("https://example.com/start")
	if rResp != nil {
		_ = rResp.Body.Close()
	}
	require.Error(t, rErr)
	require.ErrorIs(t, rErr, ErrSSRFBlocked)
}

func TestDispatcherRetriesSignedDeliveryAndPersistsLogs(t *testing.T) {
	ctx := context.Background()
	client := openWebhookTestEntClient(t)
	whClient := inventory.NewWebhookClient(client)
	logger := logging.NewConsoleLogger(logging.LevelError)

	var attempts atomic.Int32
	var mu sync.Mutex
	var receivedHeaders []http.Header
	var receivedBodies [][]byte

	mockClient := &http.Client{
		Timeout: 2 * time.Second,
		Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
			body, _ := io.ReadAll(r.Body)
			mu.Lock()
			receivedHeaders = append(receivedHeaders, r.Header.Clone())
			receivedBodies = append(receivedBodies, body)
			mu.Unlock()

			n := attempts.Add(1)
			if n < 3 {
				return &http.Response{
					StatusCode: http.StatusServiceUnavailable,
					Body:       io.NopCloser(bytes.NewBufferString("temporary error")),
					Header:     make(http.Header),
				}, nil
			}
			return &http.Response{
				StatusCode: http.StatusOK,
				Body:       io.NopCloser(bytes.NewBufferString(`{"ok":true}`)),
				Header:     make(http.Header),
			}, nil
		}),
	}

	secret := "super-secret-signing-key"
	hook, err := whClient.Create(ctx, &inventory.CreateWebhookParams{
		Name:       "CI Notification",
		URL:        "https://example.com/webhooks/ci",
		Secret:     secret,
		Events:     []string{inventory.WebhookEventUploadCompleted},
		Enabled:    true,
		MaxRetries: 3,
	})
	require.NoError(t, err)

	dispatcher := NewDispatcher(
		whClient,
		logger,
		WithWorkerCount(2),
		WithBaseBackoff(5*time.Millisecond),
		WithMaxBackoff(20*time.Millisecond),
		WithHTTPClient(mockClient),
		WithSiteURLProvider(func(context.Context) string { return "https://example.com" }),
	)

	// Emit should return immediately while worker retries asynchronously.
	start := time.Now()
	dispatcher.Emit(ctx, inventory.WebhookEventUploadCompleted, map[string]any{
		"file_name": "budget.xlsx",
		"size":      2048,
	})
	require.Less(t, time.Since(start), 500*time.Millisecond)

	// Wait for all 3 attempts and DB persistence.
	require.Eventually(t, func() bool {
		deliveries, _, err := whClient.ListDeliveries(ctx, hook.ID, 1, 10)
		if err != nil || len(deliveries) != 1 {
			return false
		}
		return deliveries[0].Status == webhookdelivery.StatusSuccess
	}, 3*time.Second, 15*time.Millisecond)

	dispatcher.Shutdown(ctx)

	deliveries, _, err := whClient.ListDeliveries(ctx, hook.ID, 1, 10)
	require.NoError(t, err)
	require.Len(t, deliveries, 1)
	d := deliveries[0]
	require.Equal(t, 3, d.AttemptCount)
	require.NotNil(t, d.HTTPStatus)
	require.Equal(t, http.StatusOK, *d.HTTPStatus)
	require.Equal(t, `{"ok":true}`, d.ResponseBody)
	require.Empty(t, d.ErrorMessage)

	mu.Lock()
	require.Len(t, receivedBodies, 3)
	lastHeader := receivedHeaders[2]
	lastBody := receivedBodies[2]
	mu.Unlock()

	require.Equal(t, inventory.WebhookEventUploadCompleted, lastHeader.Get(EventHeader))
	require.Equal(t, d.DeliveryID, lastHeader.Get(DeliveryHeader))
	require.True(t, VerifySignature(secret, lastBody, lastHeader.Get(SignatureHeader)))

	var env Envelope
	require.NoError(t, json.Unmarshal(lastBody, &env))
	require.Equal(t, "https://example.com", env.SiteURL)
	require.Equal(t, inventory.WebhookEventUploadCompleted, env.Event)

	updatedHook, err := whClient.GetByID(ctx, hook.ID)
	require.NoError(t, err)
	require.NotNil(t, updatedHook.LastStatusCode)
	require.Equal(t, http.StatusOK, *updatedHook.LastStatusCode)
	require.NotNil(t, updatedHook.LastDeliveredAt)
}

func TestDispatcherRecordsFailureAndDoesNotRetrySSRF(t *testing.T) {
	ctx := context.Background()
	client := openWebhookTestEntClient(t)
	whClient := inventory.NewWebhookClient(client)
	logger := logging.NewConsoleLogger(logging.LevelError)

	// Hook targeting loopback with SSRF enforcement enabled (no AllowPrivateForTest).
	hook, err := whClient.Create(ctx, &inventory.CreateWebhookParams{
		Name:       "Blocked Local",
		URL:        "http://127.0.0.1:9999/internal",
		Secret:     "sec",
		Events:     []string{inventory.WebhookEventShareDownloaded},
		Enabled:    true,
		MaxRetries: 3,
	})
	require.NoError(t, err)

	dispatcher := NewDispatcher(whClient, logger, WithWorkerCount(1), WithBaseBackoff(5*time.Millisecond))
	defer dispatcher.Shutdown(ctx)

	del, err := dispatcher.SendTest(ctx, hook.ID)
	require.NoError(t, err)
	require.Equal(t, webhookdelivery.StatusFailed, del.Status)
	require.Equal(t, 1, del.AttemptCount)
	require.Contains(t, del.ErrorMessage, "SSRF")
}
