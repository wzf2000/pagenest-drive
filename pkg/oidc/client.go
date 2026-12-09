package oidc

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"sort"
	"strconv"
	"strings"
)

const maxTokenAndUserinfoBytes = 2 << 20

// GenerateRandomToken returns n random bytes encoded as raw URL-safe base64.
func GenerateRandomToken(byteLen int) (string, error) {
	if byteLen < 16 {
		byteLen = 16
	}
	buf := make([]byte, byteLen)
	if _, err := rand.Read(buf); err != nil {
		return "", fmt.Errorf("generate random token: %w", err)
	}
	return base64.RawURLEncoding.EncodeToString(buf), nil
}

// GeneratePKCE produces a cryptographic PKCE verifier and S256 challenge.
func GeneratePKCE() (PKCEPair, error) {
	verifier, err := GenerateRandomToken(32)
	if err != nil {
		return PKCEPair{}, err
	}
	sum := sha256.Sum256([]byte(verifier))
	challenge := base64.RawURLEncoding.EncodeToString(sum[:])
	return PKCEPair{
		Verifier:  verifier,
		Challenge: challenge,
		Method:    "S256",
	}, nil
}

// BuildAuthURL constructs the OAuth2/OIDC authorization redirect URL with state, PKCE, and optional nonce.
func BuildAuthURL(cfg ProviderConfig, redirectURI, state, nonce, codeChallenge string) (string, error) {
	cfg = ApplyPresetDefaults(cfg)
	if cfg.AuthURL == "" {
		return "", fmt.Errorf("auth_url is required")
	}
	if cfg.ClientID == "" {
		return "", fmt.Errorf("client_id is required")
	}
	if err := validateAuthEndpointURL(cfg.AuthURL); err != nil {
		return "", fmt.Errorf("invalid auth_url: %w", err)
	}
	parsed, err := url.Parse(cfg.AuthURL)
	if err != nil {
		return "", err
	}
	q := parsed.Query()
	q.Set("response_type", "code")
	q.Set("client_id", cfg.ClientID)
	q.Set("redirect_uri", redirectURI)
	q.Set("scope", cfg.Scopes)
	q.Set("state", state)
	if codeChallenge != "" {
		q.Set("code_challenge", codeChallenge)
		q.Set("code_challenge_method", "S256")
	}
	if cfg.ProviderType != ProviderGitHub && nonce != "" {
		q.Set("nonce", nonce)
	}
	parsed.RawQuery = q.Encode()
	return parsed.String(), nil
}

// ExchangeCode exchanges an authorization code + PKCE verifier at the provider's token endpoint.
func ExchangeCode(ctx context.Context, cfg ProviderConfig, code, redirectURI, codeVerifier string, opts ClientOptions) (*TokenResponse, error) {
	cfg = ApplyPresetDefaults(cfg)
	if cfg.TokenURL == "" {
		return nil, fmt.Errorf("token_url is required")
	}
	if _, err := ValidateOutboundURL(ctx, cfg.TokenURL, opts); err != nil {
		return nil, fmt.Errorf("invalid token_url: %w", err)
	}

	form := url.Values{}
	form.Set("grant_type", "authorization_code")
	form.Set("code", code)
	form.Set("redirect_uri", redirectURI)
	form.Set("client_id", cfg.ClientID)
	if cfg.ClientSecret != "" {
		form.Set("client_secret", cfg.ClientSecret)
	}
	if codeVerifier != "" {
		form.Set("code_verifier", codeVerifier)
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, cfg.TokenURL, strings.NewReader(form.Encode()))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Accept", "application/json")
	req.Header.Set("User-Agent", "PageNest-OIDC/1.0")

	resp, err := httpClientForOptions(opts).Do(req)
	if err != nil {
		return nil, fmt.Errorf("exchange authorization code: %w", err)
	}
	defer resp.Body.Close()

	body, err := io.ReadAll(io.LimitReader(resp.Body, maxTokenAndUserinfoBytes))
	if err != nil {
		return nil, fmt.Errorf("read token response: %w", err)
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, fmt.Errorf("token endpoint returned HTTP %d", resp.StatusCode)
	}

	var tok TokenResponse
	if strings.Contains(strings.ToLower(resp.Header.Get("Content-Type")), "application/x-www-form-urlencoded") {
		vals, parseErr := url.ParseQuery(string(body))
		if parseErr != nil {
			return nil, fmt.Errorf("decode form token response: %w", parseErr)
		}
		if errMsg := vals.Get("error"); errMsg != "" {
			return nil, fmt.Errorf("token endpoint error %q: %s", errMsg, vals.Get("error_description"))
		}
		tok.AccessToken = vals.Get("access_token")
		tok.TokenType = vals.Get("token_type")
		tok.Scope = vals.Get("scope")
		tok.IDToken = vals.Get("id_token")
		tok.RefreshToken = vals.Get("refresh_token")
	} else {
		var errPayload struct {
			Error            string `json:"error"`
			ErrorDescription string `json:"error_description"`
		}
		_ = json.Unmarshal(body, &errPayload)
		if errPayload.Error != "" {
			return nil, fmt.Errorf("token endpoint error %q: %s", errPayload.Error, errPayload.ErrorDescription)
		}
		if err := json.Unmarshal(body, &tok); err != nil {
			return nil, fmt.Errorf("decode token response: %w", err)
		}
	}

	if tok.AccessToken == "" && tok.IDToken == "" {
		return nil, fmt.Errorf("token response missing access_token and id_token")
	}
	return &tok, nil
}

// FetchUserInfo fetches identity claims from OIDC userinfo or GitHub /user + /user/emails.
func FetchUserInfo(ctx context.Context, cfg ProviderConfig, accessToken string, opts ClientOptions) (*UserClaims, error) {
	cfg = ApplyPresetDefaults(cfg)
	if cfg.UserinfoURL == "" {
		return nil, fmt.Errorf("userinfo_url is required")
	}
	if _, err := ValidateOutboundURL(ctx, cfg.UserinfoURL, opts); err != nil {
		return nil, fmt.Errorf("invalid userinfo_url: %w", err)
	}

	if cfg.ProviderType == ProviderGitHub {
		return fetchGitHubUser(ctx, cfg, accessToken, opts)
	}

	raw, err := getJSONMap(ctx, cfg.UserinfoURL, accessToken, "application/json", opts)
	if err != nil {
		return nil, err
	}
	return claimsFromMap(raw, cfg.GroupClaim), nil
}

func fetchGitHubUser(ctx context.Context, cfg ProviderConfig, accessToken string, opts ClientOptions) (*UserClaims, error) {
	raw, err := getJSONMap(ctx, cfg.UserinfoURL, accessToken, "application/vnd.github+json", opts)
	if err != nil {
		return nil, err
	}

	claims := claimsFromMap(raw, cfg.GroupClaim)
	if claims.Subject == "" {
		switch idVal := raw["id"].(type) {
		case float64:
			claims.Subject = strconv.FormatInt(int64(idVal), 10)
		case json.Number:
			claims.Subject = idVal.String()
		case string:
			claims.Subject = strings.TrimSpace(idVal)
		}
	}
	if claims.PreferredUsername == "" {
		if login, ok := raw["login"].(string); ok {
			claims.PreferredUsername = strings.TrimSpace(login)
		}
	}
	if claims.Name == "" {
		claims.Name = claims.PreferredUsername
	}
	if claims.Picture == "" {
		if avatar, ok := raw["avatar_url"].(string); ok {
			claims.Picture = strings.TrimSpace(avatar)
		}
	}

	if emailsURL := deriveGitHubEmailsURL(cfg.UserinfoURL); emailsURL != "" {
		if _, vErr := ValidateOutboundURL(ctx, emailsURL, opts); vErr == nil {
			if email, verified, eErr := fetchGitHubPrimaryVerifiedEmail(ctx, emailsURL, accessToken, opts); eErr == nil && email != "" {
				claims.Email = email
				claims.EmailVerified = &verified
			} else if eErr == nil && claims.Email != "" {
				unverified := false
				claims.EmailVerified = &unverified
			}
		}
	}
	return claims, nil
}

func deriveGitHubEmailsURL(userinfoURL string) string {
	parsed, err := url.Parse(strings.TrimSpace(userinfoURL))
	if err != nil {
		return ""
	}
	trimmedPath := strings.TrimRight(parsed.Path, "/")
	if strings.HasSuffix(trimmedPath, "/user") {
		parsed.Path = trimmedPath + "/emails"
		return parsed.String()
	}
	return ""
}

func fetchGitHubPrimaryVerifiedEmail(ctx context.Context, emailsURL, accessToken string, opts ClientOptions) (string, bool, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, emailsURL, nil)
	if err != nil {
		return "", false, err
	}
	req.Header.Set("Authorization", "Bearer "+accessToken)
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("User-Agent", "PageNest-OIDC/1.0")

	resp, err := httpClientForOptions(opts).Do(req)
	if err != nil {
		return "", false, err
	}
	defer resp.Body.Close()

	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return "", false, fmt.Errorf("github emails endpoint returned HTTP %d", resp.StatusCode)
	}

	body, err := io.ReadAll(io.LimitReader(resp.Body, maxTokenAndUserinfoBytes))
	if err != nil {
		return "", false, err
	}
	var records []struct {
		Email    string `json:"email"`
		Primary  bool   `json:"primary"`
		Verified bool   `json:"verified"`
	}
	if err := json.Unmarshal(body, &records); err != nil {
		return "", false, err
	}
	for _, r := range records {
		if r.Primary && r.Verified && strings.TrimSpace(r.Email) != "" {
			return strings.TrimSpace(r.Email), true, nil
		}
	}
	for _, r := range records {
		if r.Verified && strings.TrimSpace(r.Email) != "" {
			return strings.TrimSpace(r.Email), true, nil
		}
	}
	return "", false, nil
}

func getJSONMap(ctx context.Context, targetURL, accessToken, accept string, opts ClientOptions) (map[string]any, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, targetURL, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", "Bearer "+accessToken)
	req.Header.Set("Accept", accept)
	req.Header.Set("User-Agent", "PageNest-OIDC/1.0")

	resp, err := httpClientForOptions(opts).Do(req)
	if err != nil {
		return nil, fmt.Errorf("fetch userinfo: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, fmt.Errorf("userinfo endpoint returned HTTP %d", resp.StatusCode)
	}

	body, err := io.ReadAll(io.LimitReader(resp.Body, maxTokenAndUserinfoBytes))
	if err != nil {
		return nil, fmt.Errorf("read userinfo: %w", err)
	}

	var raw map[string]any
	if err := json.Unmarshal(body, &raw); err != nil {
		return nil, fmt.Errorf("decode userinfo: %w", err)
	}
	return raw, nil
}

func claimsFromMap(raw map[string]any, groupClaim string) *UserClaims {
	out := &UserClaims{
		Raw: raw,
	}
	if v, ok := raw["sub"].(string); ok {
		out.Subject = strings.TrimSpace(v)
	}
	if v, ok := raw["email"].(string); ok {
		out.Email = strings.TrimSpace(v)
	}
	if v, ok := raw["email_verified"].(bool); ok {
		b := v
		out.EmailVerified = &b
	}
	if v, ok := raw["name"].(string); ok {
		out.Name = strings.TrimSpace(v)
	}
	if v, ok := raw["preferred_username"].(string); ok {
		out.PreferredUsername = strings.TrimSpace(v)
	}
	if v, ok := raw["picture"].(string); ok {
		out.Picture = strings.TrimSpace(v)
	}
	out.Groups = ExtractGroups(raw, groupClaim)
	return out
}

// ExtractGroups extracts a deduplicated list of group names from an OIDC claim value.
func ExtractGroups(raw map[string]any, claimName string) []string {
	if len(raw) == 0 {
		return nil
	}
	claimName = strings.TrimSpace(claimName)
	if claimName == "" {
		claimName = DefaultGroupClaim
	}
	val, exists := raw[claimName]
	if !exists || val == nil {
		return nil
	}
	seen := make(map[string]struct{})
	var groups []string
	add := func(item string) {
		trimmed := strings.TrimSpace(item)
		if trimmed == "" {
			return
		}
		if _, dup := seen[trimmed]; dup {
			return
		}
		seen[trimmed] = struct{}{}
		groups = append(groups, trimmed)
	}

	switch typed := val.(type) {
	case []string:
		for _, g := range typed {
			add(g)
		}
	case []any:
		for _, elem := range typed {
			if s, ok := elem.(string); ok {
				add(s)
			}
		}
	case string:
		for _, part := range strings.FieldsFunc(typed, func(r rune) bool {
			return r == ','
		}) {
			add(part)
		}
	}
	return groups
}

// MergeClaims combines validated ID token claims and userinfo claims safely.
func MergeClaims(idClaims, userinfoClaims *UserClaims) (*UserClaims, error) {
	if idClaims == nil && userinfoClaims == nil {
		return nil, fmt.Errorf("no identity claims available")
	}
	if idClaims == nil {
		if userinfoClaims.Subject == "" {
			return nil, fmt.Errorf("userinfo missing subject")
		}
		return userinfoClaims, nil
	}
	if userinfoClaims == nil {
		return idClaims, nil
	}
	if userinfoClaims.Subject != "" && userinfoClaims.Subject != idClaims.Subject {
		return nil, fmt.Errorf("userinfo subject %q does not match id_token subject %q", userinfoClaims.Subject, idClaims.Subject)
	}

	merged := *idClaims
	if merged.Email == "" && userinfoClaims.Email != "" {
		merged.Email = userinfoClaims.Email
		merged.EmailVerified = userinfoClaims.EmailVerified
	} else if merged.EmailVerified == nil && userinfoClaims.EmailVerified != nil {
		merged.EmailVerified = userinfoClaims.EmailVerified
	}
	if merged.Name == "" {
		merged.Name = userinfoClaims.Name
	}
	if merged.PreferredUsername == "" {
		merged.PreferredUsername = userinfoClaims.PreferredUsername
	}
	if merged.Picture == "" {
		merged.Picture = userinfoClaims.Picture
	}

	groupSet := make(map[string]struct{}, len(merged.Groups)+len(userinfoClaims.Groups))
	for _, g := range merged.Groups {
		groupSet[g] = struct{}{}
	}
	for _, g := range userinfoClaims.Groups {
		if _, ok := groupSet[g]; !ok {
			groupSet[g] = struct{}{}
			merged.Groups = append(merged.Groups, g)
		}
	}
	sort.Strings(merged.Groups)
	return &merged, nil
}
