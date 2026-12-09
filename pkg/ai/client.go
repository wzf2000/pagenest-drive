package ai

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/wzf2000/pagenest-drive/pkg/webhook"
)

const (
	// DefaultTimeoutSec bounds outbound OpenAI-compatible HTTP calls when unconfigured.
	DefaultTimeoutSec = 30
	// MaxTimeoutSec caps admin-configured AI HTTP request timeouts.
	MaxTimeoutSec = 120
	// DefaultMaxContextRunes limits document text sent to an LLM to keep requests fast without vector stores.
	DefaultMaxContextRunes = 16000
	maxAIResponseBytes     = 2 * 1024 * 1024
)

var (
	// ErrInvalidConfig indicates missing or invalid AI provider configuration.
	ErrInvalidConfig = errors.New("ai configuration is incomplete or invalid")
	// ErrRateLimited indicates a user exceeded the interactive AI request quota.
	ErrRateLimited = errors.New("ai request rate limit exceeded")
)

// Config holds validated runtime configuration for an OpenAI-compatible endpoint.
type Config struct {
	BaseURL             string
	APIKey              string
	Model               string
	Timeout             time.Duration
	AllowPrivateNetwork bool
	LookupIP            func(ctx context.Context, host string) ([]net.IP, error)
}

// ChatMessage represents a single role/content turn in OpenAI Chat Completions format.
type ChatMessage struct {
	Role    string `json:"role"`
	Content string `json:"content"`
}

// ChatOptions customizes generation parameters for a Chat Completions call.
type ChatOptions struct {
	Temperature *float64
	MaxTokens   int
}

// ChatResponse returns the assistant text and resolved model identifier.
type ChatResponse struct {
	Content string
	Model   string
}

// Client invokes an OpenAI-compatible /chat/completions API with SSRF and timeout enforcement.
type Client struct {
	cfg Config
}

// NewClient constructs a bounded OpenAI-compatible client after checking configuration basics.
func NewClient(cfg Config) (*Client, error) {
	base := strings.TrimSpace(cfg.BaseURL)
	if base == "" {
		return nil, fmt.Errorf("%w: base URL is required", ErrInvalidConfig)
	}
	if strings.TrimSpace(cfg.Model) == "" {
		return nil, fmt.Errorf("%w: model is required", ErrInvalidConfig)
	}
	timeout := cfg.Timeout
	if timeout <= 0 {
		timeout = DefaultTimeoutSec * time.Second
	}
	if timeout > MaxTimeoutSec*time.Second {
		timeout = MaxTimeoutSec * time.Second
	}
	cfg.BaseURL = base
	cfg.Model = strings.TrimSpace(cfg.Model)
	cfg.APIKey = strings.TrimSpace(cfg.APIKey)
	cfg.Timeout = timeout
	return &Client{cfg: cfg}, nil
}

// ResolveChatCompletionsURL normalizes a configured base URL into a /chat/completions endpoint.
func ResolveChatCompletionsURL(baseURL string) string {
	trimmed := strings.TrimRight(strings.TrimSpace(baseURL), "/")
	if trimmed == "" {
		return ""
	}
	if strings.HasSuffix(strings.ToLower(trimmed), "/chat/completions") {
		return trimmed
	}
	return trimmed + "/chat/completions"
}

// ResolveModelsURL normalizes a configured base URL into a /models endpoint for connectivity checks.
func ResolveModelsURL(baseURL string) string {
	trimmed := strings.TrimRight(strings.TrimSpace(baseURL), "/")
	if trimmed == "" {
		return ""
	}
	lower := strings.ToLower(trimmed)
	if strings.HasSuffix(lower, "/chat/completions") {
		trimmed = trimmed[:len(trimmed)-len("/chat/completions")]
	}
	if strings.HasSuffix(strings.ToLower(trimmed), "/models") {
		return trimmed
	}
	return trimmed + "/models"
}

func (c *Client) ssrfPolicy() webhook.SSRFPolicy {
	return webhook.SSRFPolicy{
		AllowPrivateForTest: c.cfg.AllowPrivateNetwork,
		LookupIP:            c.cfg.LookupIP,
	}
}

type chatCompletionRequest struct {
	Model       string        `json:"model"`
	Messages    []ChatMessage `json:"messages"`
	Temperature *float64      `json:"temperature,omitempty"`
	MaxTokens   int           `json:"max_tokens,omitempty"`
}

type chatCompletionEnvelope struct {
	Model   string `json:"model"`
	Choices []struct {
		Message struct {
			Content string `json:"content"`
		} `json:"message"`
	} `json:"choices"`
	Error *struct {
		Message string `json:"message"`
		Type    string `json:"type"`
	} `json:"error,omitempty"`
}

// ChatCompletion executes a non-streaming /chat/completions request.
func (c *Client) ChatCompletion(ctx context.Context, messages []ChatMessage, opts *ChatOptions) (*ChatResponse, error) {
	if len(messages) == 0 {
		return nil, fmt.Errorf("%w: at least one message is required", ErrInvalidConfig)
	}
	endpoint := ResolveChatCompletionsURL(c.cfg.BaseURL)
	policy := c.ssrfPolicy()
	if _, err := webhook.ValidateTargetURL(ctx, endpoint, policy); err != nil {
		return nil, err
	}

	reqBody := chatCompletionRequest{
		Model:    c.cfg.Model,
		Messages: messages,
	}
	if opts != nil {
		reqBody.Temperature = opts.Temperature
		if opts.MaxTokens > 0 {
			reqBody.MaxTokens = opts.MaxTokens
		}
	}

	rawReq, err := json.Marshal(reqBody)
	if err != nil {
		return nil, fmt.Errorf("encode chat request: %w", err)
	}

	reqCtx, cancel := context.WithTimeout(ctx, c.cfg.Timeout)
	defer cancel()

	req, err := http.NewRequestWithContext(reqCtx, http.MethodPost, endpoint, bytes.NewReader(rawReq))
	if err != nil {
		return nil, fmt.Errorf("build chat request: %w", err)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json")
	if c.cfg.APIKey != "" {
		req.Header.Set("Authorization", "Bearer "+c.cfg.APIKey)
	}

	httpClient := webhook.NewSafeHTTPClient(c.cfg.Timeout, policy)
	resp, err := httpClient.Do(req)
	if err != nil {
		return nil, fmt.Errorf("ai upstream request failed: %w", err)
	}
	defer resp.Body.Close()

	body, err := io.ReadAll(io.LimitReader(resp.Body, maxAIResponseBytes))
	if err != nil {
		return nil, fmt.Errorf("read ai upstream response: %w", err)
	}

	var parsed chatCompletionEnvelope
	_ = json.Unmarshal(body, &parsed)

	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		errMsg := fmt.Sprintf("HTTP %d", resp.StatusCode)
		if parsed.Error != nil && strings.TrimSpace(parsed.Error.Message) != "" {
			errMsg = fmt.Sprintf("HTTP %d: %s", resp.StatusCode, strings.TrimSpace(parsed.Error.Message))
		}
		return nil, fmt.Errorf("ai provider returned %s", errMsg)
	}

	if len(parsed.Choices) == 0 {
		return nil, errors.New("ai provider returned no completion choices")
	}
	content := strings.TrimSpace(parsed.Choices[0].Message.Content)
	if content == "" {
		return nil, errors.New("ai provider returned empty completion content")
	}
	model := strings.TrimSpace(parsed.Model)
	if model == "" {
		model = c.cfg.Model
	}
	return &ChatResponse{
		Content: content,
		Model:   model,
	}, nil
}

// TestConnectivity probes /models (falling back to a tiny 1-token completion if /models is unsupported).
func (c *Client) TestConnectivity(ctx context.Context) (*ChatResponse, error) {
	modelsURL := ResolveModelsURL(c.cfg.BaseURL)
	policy := c.ssrfPolicy()
	if _, err := webhook.ValidateTargetURL(ctx, modelsURL, policy); err != nil {
		return nil, err
	}

	reqCtx, cancel := context.WithTimeout(ctx, minDuration(c.cfg.Timeout, 15*time.Second))
	defer cancel()

	req, err := http.NewRequestWithContext(reqCtx, http.MethodGet, modelsURL, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Accept", "application/json")
	if c.cfg.APIKey != "" {
		req.Header.Set("Authorization", "Bearer "+c.cfg.APIKey)
	}

	httpClient := webhook.NewSafeHTTPClient(minDuration(c.cfg.Timeout, 15*time.Second), policy)
	resp, err := httpClient.Do(req)
	if err == nil {
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 64*1024))
		_ = resp.Body.Close()
		if resp.StatusCode >= 200 && resp.StatusCode < 300 {
			return &ChatResponse{Model: c.cfg.Model, Content: "models endpoint reachable"}, nil
		}
		if resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden {
			return nil, fmt.Errorf("ai provider authentication failed (HTTP %d)", resp.StatusCode)
		}
	}

	// Some OpenAI-compatible proxies omit /models; try a minimal completion check.
	return c.ChatCompletion(ctx, []ChatMessage{
		{Role: "user", Content: "Reply with OK."},
	}, &ChatOptions{MaxTokens: 8})
}

func minDuration(a, b time.Duration) time.Duration {
	if a > 0 && a < b {
		return a
	}
	return b
}

// TruncateContext trims document text cleanly on UTF-8 rune boundaries to stay within maxRunes.
func TruncateContext(text string, maxRunes int) (string, bool) {
	clean := strings.TrimSpace(text)
	if maxRunes <= 0 {
		maxRunes = DefaultMaxContextRunes
	}
	if utf8.RuneCountInString(clean) <= maxRunes {
		return clean, false
	}

	var b strings.Builder
	b.Grow(len(clean) / 2)
	count := 0
	for _, r := range clean {
		if count >= maxRunes {
			break
		}
		b.WriteRune(r)
		count++
	}
	return strings.TrimSpace(b.String()), true
}

// ParseSuggestedTags extracts clean, deduplicated tag names from an LLM JSON or delimited response.
func ParseSuggestedTags(raw string, maxTags int) []string {
	if maxTags <= 0 {
		maxTags = 6
	}
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return nil
	}

	// Strip markdown code fences if wrapped.
	if strings.HasPrefix(trimmed, "```") {
		lines := strings.Split(trimmed, "\n")
		if len(lines) >= 2 {
			lines = lines[1:]
			if len(lines) > 0 && strings.HasPrefix(strings.TrimSpace(lines[len(lines)-1]), "```") {
				lines = lines[:len(lines)-1]
			}
			trimmed = strings.TrimSpace(strings.Join(lines, "\n"))
		}
	}

	var candidates []string
	var arr []string
	if err := json.Unmarshal([]byte(trimmed), &arr); err == nil && len(arr) > 0 {
		candidates = arr
	} else {
		var obj struct {
			Tags []string `json:"tags"`
		}
		if err := json.Unmarshal([]byte(trimmed), &obj); err == nil && len(obj.Tags) > 0 {
			candidates = obj.Tags
		}
	}

	// Try locating an embedded JSON array inside prose if direct parse failed.
	if len(candidates) == 0 {
		if start := strings.Index(trimmed, "["); start >= 0 {
			if end := strings.LastIndex(trimmed, "]"); end > start {
				if err := json.Unmarshal([]byte(trimmed[start:end+1]), &arr); err == nil && len(arr) > 0 {
					candidates = arr
				}
			}
		}
	}

	if len(candidates) == 0 {
		normalized := strings.NewReplacer("\r\n", ",", "\n", ",", "、", ",", "，", ",", ";", ",").Replace(trimmed)
		candidates = strings.Split(normalized, ",")
	}

	seen := make(map[string]struct{}, maxTags)
	out := make([]string, 0, maxTags)
	for _, c := range candidates {
		tag := sanitizeTagToken(c)
		if tag == "" {
			continue
		}
		key := strings.ToLower(tag)
		if _, exists := seen[key]; exists {
			continue
		}
		seen[key] = struct{}{}
		out = append(out, tag)
		if len(out) >= maxTags {
			break
		}
	}
	return out
}

func sanitizeTagToken(raw string) string {
	s := strings.TrimSpace(raw)
	s = strings.TrimLeft(s, "-*•0123456789.) ")
	s = strings.TrimSpace(s)
	s = strings.Trim(s, `"'`+"`#")
	s = strings.TrimSpace(s)
	if s == "" {
		return ""
	}
	// Collapse internal whitespace and keep tags concise (<= 24 runes).
	s = strings.Join(strings.Fields(s), " ")
	if utf8.RuneCountInString(s) > 24 {
		runes := []rune(s)
		s = strings.TrimSpace(string(runes[:24]))
	}
	return s
}

// UserRateLimiter enforces a bounded sliding-window rate limit per user ID.
type UserRateLimiter struct {
	mu     sync.Mutex
	limit  int
	window time.Duration
	hits   map[int][]time.Time
}

// NewUserRateLimiter creates a thread-safe per-user sliding-window limiter.
func NewUserRateLimiter(limit int, window time.Duration) *UserRateLimiter {
	if limit <= 0 {
		limit = 12
	}
	if window <= 0 {
		window = time.Minute
	}
	return &UserRateLimiter{
		limit:  limit,
		window: window,
		hits:   make(map[int][]time.Time),
	}
}

// Allow records an attempt at now and returns true if userID is within quota.
func (l *UserRateLimiter) Allow(userID int, now time.Time) bool {
	if l == nil || userID <= 0 {
		return false
	}
	l.mu.Lock()
	defer l.mu.Unlock()

	cutoff := now.Add(-l.window)
	prev := l.hits[userID]
	kept := prev[:0]
	for _, ts := range prev {
		if ts.After(cutoff) {
			kept = append(kept, ts)
		}
	}
	if len(kept) >= l.limit {
		l.hits[userID] = kept
		return false
	}
	kept = append(kept, now)
	l.hits[userID] = kept

	// Opportunistically prune idle user entries when map grows.
	if len(l.hits) > 512 {
		for uid, entries := range l.hits {
			if len(entries) == 0 || !entries[len(entries)-1].After(cutoff) {
				delete(l.hits, uid)
			}
		}
	}
	return true
}
