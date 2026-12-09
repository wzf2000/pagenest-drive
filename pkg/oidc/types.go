package oidc

import (
	"net/http"
	"strings"
	"time"
)

const (
	ProviderGeneric   = "oidc"
	ProviderGitHub    = "github"
	ProviderAuthentik = "authentik"
	ProviderAuthelia  = "authelia"
	ProviderKeycloak  = "keycloak"

	DefaultScopes     = "openid profile email"
	GitHubScopes      = "read:user user:email"
	DefaultGroupClaim = "groups"
)

// ProviderConfig holds the resolved endpoint and credential configuration for an OIDC/OAuth2 provider.
type ProviderConfig struct {
	Slug         string
	Name         string
	ProviderType string
	IssuerURL    string
	AuthURL      string
	TokenURL     string
	UserinfoURL  string
	JWKSURL      string
	ClientID     string
	ClientSecret string
	Scopes       string
	GroupClaim   string
}

// DiscoveryDocument represents the subset of OIDC discovery metadata needed by PageNest.
type DiscoveryDocument struct {
	Issuer                 string   `json:"issuer"`
	AuthorizationEndpoint  string   `json:"authorization_endpoint"`
	TokenEndpoint          string   `json:"token_endpoint"`
	UserinfoEndpoint       string   `json:"userinfo_endpoint"`
	JWKSURI                string   `json:"jwks_uri"`
	ScopesSupported        []string `json:"scopes_supported,omitempty"`
	ClaimsSupported        []string `json:"claims_supported,omitempty"`
	ResponseTypesSupported []string `json:"response_types_supported,omitempty"`
}

// TokenResponse represents the OAuth2/OIDC token endpoint JSON payload.
type TokenResponse struct {
	AccessToken  string `json:"access_token"`
	TokenType    string `json:"token_type"`
	ExpiresIn    int    `json:"expires_in"`
	RefreshToken string `json:"refresh_token"`
	IDToken      string `json:"id_token"`
	Scope        string `json:"scope"`
}

// UserClaims holds normalized user identity fields extracted from ID token and/or userinfo.
type UserClaims struct {
	Subject           string         `json:"sub"`
	Email             string         `json:"email"`
	EmailVerified     *bool          `json:"email_verified,omitempty"`
	Name              string         `json:"name"`
	PreferredUsername string         `json:"preferred_username"`
	Picture           string         `json:"picture"`
	Groups            []string       `json:"groups,omitempty"`
	Raw               map[string]any `json:"-"`
}

// PKCEPair holds a generated PKCE S256 verifier and challenge.
type PKCEPair struct {
	Verifier  string
	Challenge string
	Method    string
}

// ClientOptions controls outbound HTTP behavior and SSRF policy for OIDC requests.
type ClientOptions struct {
	AllowPrivateNetwork bool
	HTTPClient          *http.Client
	Timeout             time.Duration
}

// IsValidProviderType reports whether providerType is supported.
func IsValidProviderType(providerType string) bool {
	switch strings.ToLower(strings.TrimSpace(providerType)) {
	case ProviderGeneric, ProviderGitHub, ProviderAuthentik, ProviderAuthelia, ProviderKeycloak:
		return true
	default:
		return false
	}
}

// ApplyPresetDefaults fills built-in endpoint and scope defaults for preset providers.
func ApplyPresetDefaults(cfg ProviderConfig) ProviderConfig {
	cfg.ProviderType = strings.ToLower(strings.TrimSpace(cfg.ProviderType))
	if cfg.ProviderType == "" {
		cfg.ProviderType = ProviderGeneric
	}
	cfg.IssuerURL = strings.TrimSpace(cfg.IssuerURL)
	cfg.AuthURL = strings.TrimSpace(cfg.AuthURL)
	cfg.TokenURL = strings.TrimSpace(cfg.TokenURL)
	cfg.UserinfoURL = strings.TrimSpace(cfg.UserinfoURL)
	cfg.JWKSURL = strings.TrimSpace(cfg.JWKSURL)
	cfg.Scopes = strings.TrimSpace(cfg.Scopes)
	cfg.GroupClaim = strings.TrimSpace(cfg.GroupClaim)

	if cfg.ProviderType == ProviderGitHub {
		if cfg.AuthURL == "" {
			cfg.AuthURL = "https://github.com/login/oauth/authorize"
		}
		if cfg.TokenURL == "" {
			cfg.TokenURL = "https://github.com/login/oauth/access_token"
		}
		if cfg.UserinfoURL == "" {
			cfg.UserinfoURL = "https://api.github.com/user"
		}
		if cfg.Scopes == "" {
			cfg.Scopes = GitHubScopes
		}
	} else {
		if cfg.Scopes == "" {
			cfg.Scopes = DefaultScopes
		}
	}

	if cfg.GroupClaim == "" {
		cfg.GroupClaim = DefaultGroupClaim
	}
	return cfg
}
