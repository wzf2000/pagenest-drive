package oidc

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/wzf2000/pagenest-drive/pkg/webhook"
)

const (
	defaultHTTPTimeout = 10 * time.Second
	maxDiscoveryBytes  = 1 << 20
)

// BuildDiscoveryURL normalizes an issuer URL into its .well-known/openid-configuration URL.
func BuildDiscoveryURL(issuerURL string) (string, error) {
	trimmed := strings.TrimSpace(issuerURL)
	if trimmed == "" {
		return "", fmt.Errorf("issuer URL is required")
	}
	parsed, err := url.Parse(trimmed)
	if err != nil {
		return "", fmt.Errorf("invalid issuer URL: %w", err)
	}
	if !strings.EqualFold(parsed.Scheme, "https") && !strings.EqualFold(parsed.Scheme, "http") {
		return "", fmt.Errorf("issuer URL must use http or https")
	}
	if parsed.Host == "" {
		return "", fmt.Errorf("issuer URL must contain a host")
	}
	if strings.HasSuffix(strings.TrimSuffix(parsed.Path, "/"), "/.well-known/openid-configuration") {
		return parsed.String(), nil
	}
	parsed.Path = strings.TrimRight(parsed.Path, "/") + "/.well-known/openid-configuration"
	return parsed.String(), nil
}

// ValidateOutboundURL verifies that rawURL uses http/https and satisfies the active SSRF policy.
func ValidateOutboundURL(ctx context.Context, rawURL string, opts ClientOptions) (*url.URL, error) {
	policy := webhook.SSRFPolicy{AllowPrivateForTest: opts.AllowPrivateNetwork}
	return webhook.ValidateTargetURL(ctx, rawURL, policy)
}

func httpClientForOptions(opts ClientOptions) *http.Client {
	if opts.HTTPClient != nil {
		return opts.HTTPClient
	}
	timeout := opts.Timeout
	if timeout <= 0 {
		timeout = defaultHTTPTimeout
	}
	return webhook.NewSafeHTTPClient(timeout, webhook.SSRFPolicy{
		AllowPrivateForTest: opts.AllowPrivateNetwork,
	})
}

// Discover fetches and validates an OIDC provider's OpenID Connect discovery metadata.
func Discover(ctx context.Context, issuerURL string, opts ClientOptions) (*DiscoveryDocument, error) {
	discoveryURL, err := BuildDiscoveryURL(issuerURL)
	if err != nil {
		return nil, err
	}
	if _, err := ValidateOutboundURL(ctx, discoveryURL, opts); err != nil {
		return nil, err
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, discoveryURL, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Accept", "application/json")
	req.Header.Set("User-Agent", "PageNest-OIDC/1.0")

	resp, err := httpClientForOptions(opts).Do(req)
	if err != nil {
		return nil, fmt.Errorf("fetch discovery document: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, fmt.Errorf("discovery endpoint returned HTTP %d", resp.StatusCode)
	}

	body, err := io.ReadAll(io.LimitReader(resp.Body, maxDiscoveryBytes))
	if err != nil {
		return nil, fmt.Errorf("read discovery document: %w", err)
	}

	var doc DiscoveryDocument
	if err := json.Unmarshal(body, &doc); err != nil {
		return nil, fmt.Errorf("decode discovery document: %w", err)
	}
	if strings.TrimSpace(doc.AuthorizationEndpoint) == "" {
		return nil, fmt.Errorf("discovery document missing authorization_endpoint")
	}
	if strings.TrimSpace(doc.TokenEndpoint) == "" {
		return nil, fmt.Errorf("discovery document missing token_endpoint")
	}
	if err := validateAuthEndpointURL(doc.AuthorizationEndpoint); err != nil {
		return nil, fmt.Errorf("invalid authorization_endpoint: %w", err)
	}
	if _, err := ValidateOutboundURL(ctx, doc.TokenEndpoint, opts); err != nil {
		return nil, fmt.Errorf("invalid token_endpoint: %w", err)
	}
	if doc.UserinfoEndpoint != "" {
		if _, err := ValidateOutboundURL(ctx, doc.UserinfoEndpoint, opts); err != nil {
			return nil, fmt.Errorf("invalid userinfo_endpoint: %w", err)
		}
	}
	if doc.JWKSURI != "" {
		if _, err := ValidateOutboundURL(ctx, doc.JWKSURI, opts); err != nil {
			return nil, fmt.Errorf("invalid jwks_uri: %w", err)
		}
	}
	return &doc, nil
}

func validateAuthEndpointURL(rawURL string) error {
	parsed, err := url.Parse(strings.TrimSpace(rawURL))
	if err != nil {
		return err
	}
	scheme := strings.ToLower(parsed.Scheme)
	if scheme != "http" && scheme != "https" {
		return fmt.Errorf("unsupported scheme %q", parsed.Scheme)
	}
	if parsed.Hostname() == "" {
		return fmt.Errorf("missing host")
	}
	return nil
}
