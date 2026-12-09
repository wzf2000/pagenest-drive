package webhook

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"strings"
	"time"
)

var (
	// ErrSSRFBlocked indicates a target URL or resolved IP violates SSRF policy.
	ErrSSRFBlocked = errors.New("webhook target blocked by SSRF policy")

	_, cgnatNet, _   = net.ParseCIDR("100.64.0.0/10")
	_, thisNet, _    = net.ParseCIDR("0.0.0.0/8")
	_, ietfProto, _  = net.ParseCIDR("192.0.0.0/24")
	_, nat64Net, _   = net.ParseCIDR("64:ff9b::/96")
	_, nat64Local, _ = net.ParseCIDR("64:ff9b:1::/48")
)

// SSRFPolicy configures SSRF validation for outbound webhook requests.
// AllowPrivateForTest and LookupIP are for automated tests only.
type SSRFPolicy struct {
	AllowPrivateForTest bool
	LookupIP            func(ctx context.Context, host string) ([]net.IP, error)
}

// IsBlockedIP reports whether ip belongs to loopback, private, link-local,
// CGNAT, multicast, unspecified, or otherwise non-global-unicast address space.
func IsBlockedIP(ip net.IP) bool {
	if ip == nil {
		return true
	}
	if ip4 := ip.To4(); ip4 != nil {
		ip = ip4
	}
	if !ip.IsGlobalUnicast() ||
		ip.IsLoopback() ||
		ip.IsPrivate() ||
		ip.IsLinkLocalUnicast() ||
		ip.IsLinkLocalMulticast() ||
		ip.IsInterfaceLocalMulticast() ||
		ip.IsMulticast() ||
		ip.IsUnspecified() {
		return true
	}
	if ip.To4() != nil {
		if (cgnatNet != nil && cgnatNet.Contains(ip)) ||
			(thisNet != nil && thisNet.Contains(ip)) ||
			(ietfProto != nil && ietfProto.Contains(ip)) {
			return true
		}
	} else {
		if (nat64Net != nil && nat64Net.Contains(ip)) ||
			(nat64Local != nil && nat64Local.Contains(ip)) {
			return true
		}
	}
	return false
}

// ValidateTargetURL checks scheme, hostname, and (unless AllowPrivateForTest is set)
// ensures the host does not target local/internal domains or blocked IP literals.
func ValidateTargetURL(ctx context.Context, rawURL string, policy SSRFPolicy) (*url.URL, error) {
	trimmed := strings.TrimSpace(rawURL)
	if trimmed == "" {
		return nil, fmt.Errorf("webhook URL is required")
	}
	parsed, err := url.Parse(trimmed)
	if err != nil {
		return nil, fmt.Errorf("invalid webhook URL: %w", err)
	}
	scheme := strings.ToLower(parsed.Scheme)
	if scheme != "http" && scheme != "https" {
		return nil, fmt.Errorf("%w: unsupported scheme %q", ErrSSRFBlocked, parsed.Scheme)
	}
	host := strings.ToLower(strings.TrimSuffix(parsed.Hostname(), "."))
	if host == "" {
		return nil, fmt.Errorf("webhook URL must contain a host")
	}
	if policy.AllowPrivateForTest {
		return parsed, nil
	}
	if host == "localhost" ||
		strings.HasSuffix(host, ".localhost") ||
		strings.HasSuffix(host, ".local") ||
		strings.HasSuffix(host, ".internal") {
		return nil, fmt.Errorf("%w: host %q is not allowed", ErrSSRFBlocked, host)
	}
	if ip := net.ParseIP(host); ip != nil && IsBlockedIP(ip) {
		return nil, fmt.Errorf("%w: ip %s is not allowed", ErrSSRFBlocked, ip.String())
	}
	return parsed, nil
}

// NewSafeHTTPClient returns an HTTP client whose DialContext validates all
// resolved IP addresses before dialing the verified IP directly (preventing DNS
// rebinding) and whose CheckRedirect re-validates every redirect hop.
func NewSafeHTTPClient(timeout time.Duration, policy SSRFPolicy) *http.Client {
	if timeout <= 0 {
		timeout = 10 * time.Second
	}
	dialer := &net.Dialer{
		Timeout:   minDuration(timeout, 5*time.Second),
		KeepAlive: 30 * time.Second,
	}
	transport := &http.Transport{
		ForceAttemptHTTP2:     true,
		MaxIdleConns:          32,
		IdleConnTimeout:       30 * time.Second,
		TLSHandshakeTimeout:   minDuration(timeout, 5*time.Second),
		ExpectContinueTimeout: 1 * time.Second,
		DialContext: func(ctx context.Context, network, addr string) (net.Conn, error) {
			if policy.AllowPrivateForTest {
				return dialer.DialContext(ctx, network, addr)
			}
			host, port, err := net.SplitHostPort(addr)
			if err != nil {
				return nil, fmt.Errorf("%w: invalid dial target %q", ErrSSRFBlocked, addr)
			}
			ips, err := resolveAndVerifyHost(ctx, host, policy)
			if err != nil {
				return nil, err
			}
			var lastErr error
			for _, ip := range ips {
				conn, dialErr := dialer.DialContext(ctx, network, net.JoinHostPort(ip.String(), port))
				if dialErr == nil {
					return conn, nil
				}
				lastErr = dialErr
			}
			if lastErr != nil {
				return nil, lastErr
			}
			return nil, fmt.Errorf("%w: no reachable IP for %q", ErrSSRFBlocked, host)
		},
	}
	return &http.Client{
		Timeout:   timeout,
		Transport: transport,
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if len(via) >= 5 {
				return fmt.Errorf("%w: too many redirects", ErrSSRFBlocked)
			}
			if _, err := ValidateTargetURL(req.Context(), req.URL.String(), policy); err != nil {
				return err
			}
			return nil
		},
	}
}

func resolveAndVerifyHost(ctx context.Context, host string, policy SSRFPolicy) ([]net.IP, error) {
	if ip := net.ParseIP(host); ip != nil {
		if IsBlockedIP(ip) {
			return nil, fmt.Errorf("%w: ip %s is blocked", ErrSSRFBlocked, ip.String())
		}
		return []net.IP{ip}, nil
	}

	var ips []net.IP
	var err error
	if policy.LookupIP != nil {
		ips, err = policy.LookupIP(ctx, host)
	} else {
		ips, err = net.DefaultResolver.LookupIP(ctx, "ip", host)
	}
	if err != nil {
		return nil, fmt.Errorf("resolve host %q: %w", host, err)
	}
	if len(ips) == 0 {
		return nil, fmt.Errorf("%w: host %q resolved to no addresses", ErrSSRFBlocked, host)
	}
	for _, ip := range ips {
		if IsBlockedIP(ip) {
			return nil, fmt.Errorf("%w: host %q resolved to blocked ip %s", ErrSSRFBlocked, host, ip.String())
		}
	}
	return ips, nil
}

func minDuration(a, b time.Duration) time.Duration {
	if a < b {
		return a
	}
	return b
}
