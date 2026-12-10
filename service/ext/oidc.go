package ext

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"regexp"
	"sort"
	"strings"
	"time"

	"github.com/wzf2000/pagenest-drive/application/dependency"
	"github.com/wzf2000/pagenest-drive/ent"
	"github.com/wzf2000/pagenest-drive/ent/auditlog"
	"github.com/wzf2000/pagenest-drive/ent/oidcprovider"
	"github.com/wzf2000/pagenest-drive/ent/user"
	"github.com/wzf2000/pagenest-drive/inventory"
	"github.com/wzf2000/pagenest-drive/inventory/types"
	"github.com/wzf2000/pagenest-drive/pkg/audit"
	"github.com/wzf2000/pagenest-drive/pkg/auth/requestinfo"
	"github.com/wzf2000/pagenest-drive/pkg/cache"
	"github.com/wzf2000/pagenest-drive/pkg/hashid"
	"github.com/wzf2000/pagenest-drive/pkg/oidc"
	"github.com/wzf2000/pagenest-drive/pkg/serializer"
	usersvc "github.com/wzf2000/pagenest-drive/service/user"
)

const (
	oidcStateCachePrefix    = "oidc_state_"
	oidcExchangeCachePrefix = "oidc_exchange_"
	oidcStateTTLSeconds     = 600
	oidcExchangeTTLSeconds  = 60
)

var oidcSlugPattern = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{0,62}$`)

type oidcHTTPClientCtxKey struct{}

// WithOIDCHTTPClient injects a custom HTTP client (e.g. RoundTripper transport in tests) into ctx.
func WithOIDCHTTPClient(ctx context.Context, client *http.Client) context.Context {
	return context.WithValue(ctx, oidcHTTPClientCtxKey{}, client)
}

type (
	PublicOIDCProviderDTO struct {
		Slug         string `json:"slug"`
		Name         string `json:"name"`
		ProviderType string `json:"provider_type"`
		Icon         string `json:"icon,omitempty"`
	}

	AdminOIDCProviderDTO struct {
		ID               string         `json:"id"`
		Slug             string         `json:"slug"`
		Name             string         `json:"name"`
		ProviderType     string         `json:"provider_type"`
		Enabled          bool           `json:"enabled"`
		IssuerURL        string         `json:"issuer_url,omitempty"`
		AuthURL          string         `json:"auth_url,omitempty"`
		TokenURL         string         `json:"token_url,omitempty"`
		UserinfoURL      string         `json:"userinfo_url,omitempty"`
		JWKSURL          string         `json:"jwks_url,omitempty"`
		ClientID         string         `json:"client_id"`
		HasSecret        bool           `json:"has_secret"`
		SecretPreview    string         `json:"secret_preview,omitempty"`
		Scopes           string         `json:"scopes"`
		AutoRegister     bool           `json:"auto_register"`
		AllowLinkByEmail bool           `json:"allow_link_by_email"`
		DefaultGroupID   *int           `json:"default_group_id,omitempty"`
		GroupClaim       string         `json:"group_claim"`
		GroupMapping     map[string]int `json:"group_mapping,omitempty"`
		Icon             string         `json:"icon,omitempty"`
		SortOrder        int            `json:"sort_order"`
		CreatedAt        time.Time      `json:"created_at"`
		UpdatedAt        time.Time      `json:"updated_at"`
	}

	CreateOIDCProviderInput struct {
		Slug             string         `json:"slug" binding:"required,min=1,max=64"`
		Name             string         `json:"name" binding:"required,min=1,max=128"`
		ProviderType     string         `json:"provider_type" binding:"required"`
		Enabled          *bool          `json:"enabled"`
		IssuerURL        string         `json:"issuer_url" binding:"max=512"`
		AuthURL          string         `json:"auth_url" binding:"max=512"`
		TokenURL         string         `json:"token_url" binding:"max=512"`
		UserinfoURL      string         `json:"userinfo_url" binding:"max=512"`
		JWKSURL          string         `json:"jwks_url" binding:"max=512"`
		ClientID         string         `json:"client_id" binding:"required,max=255"`
		ClientSecret     string         `json:"client_secret" binding:"max=512"`
		Scopes           string         `json:"scopes" binding:"max=512"`
		AutoRegister     *bool          `json:"auto_register"`
		AllowLinkByEmail *bool          `json:"allow_link_by_email"`
		DefaultGroupID   *int           `json:"default_group_id"`
		GroupClaim       string         `json:"group_claim" binding:"max=128"`
		GroupMapping     map[string]int `json:"group_mapping"`
		Icon             string         `json:"icon" binding:"max=64"`
		SortOrder        *int           `json:"sort_order"`
	}

	UpdateOIDCProviderInput struct {
		Slug             *string         `json:"slug" binding:"omitempty,min=1,max=64"`
		Name             *string         `json:"name" binding:"omitempty,min=1,max=128"`
		ProviderType     *string         `json:"provider_type"`
		Enabled          *bool           `json:"enabled"`
		IssuerURL        *string         `json:"issuer_url" binding:"omitempty,max=512"`
		AuthURL          *string         `json:"auth_url" binding:"omitempty,max=512"`
		TokenURL         *string         `json:"token_url" binding:"omitempty,max=512"`
		UserinfoURL      *string         `json:"userinfo_url" binding:"omitempty,max=512"`
		JWKSURL          *string         `json:"jwks_url" binding:"omitempty,max=512"`
		ClientID         *string         `json:"client_id" binding:"omitempty,max=255"`
		ClientSecret     *string         `json:"client_secret" binding:"omitempty,max=512"`
		Scopes           *string         `json:"scopes" binding:"omitempty,max=512"`
		AutoRegister     *bool           `json:"auto_register"`
		AllowLinkByEmail *bool           `json:"allow_link_by_email"`
		DefaultGroupID   *int            `json:"default_group_id"`
		ClearDefaultGrp  bool            `json:"clear_default_group"`
		GroupClaim       *string         `json:"group_claim" binding:"omitempty,max=128"`
		GroupMapping     *map[string]int `json:"group_mapping"`
		Icon             *string         `json:"icon" binding:"omitempty,max=64"`
		SortOrder        *int            `json:"sort_order"`
	}

	DiscoverOIDCInput struct {
		IssuerURL string `json:"issuer_url" binding:"required,max=512"`
	}

	oidcStateSession struct {
		ProviderID   int       `json:"provider_id"`
		Slug         string    `json:"slug"`
		CodeVerifier string    `json:"code_verifier"`
		Nonce        string    `json:"nonce"`
		Redirect     string    `json:"redirect"`
		CreatedAt    time.Time `json:"created_at"`
	}

	OIDCCallbackResult struct {
		Login        usersvc.BuiltinLoginResponse `json:"login"`
		Redirect     string                       `json:"redirect"`
		ExchangeCode string                       `json:"exchange_code,omitempty"`
	}

	OIDCExchangeInput struct {
		Code string `json:"code" binding:"required"`
	}

	OIDCExchangeResponse struct {
		usersvc.BuiltinLoginResponse
		Redirect string `json:"redirect"`
	}
)

func oidcClientOptions(ctx context.Context, dep dependency.Dep) oidc.ClientOptions {
	opts := oidc.ClientOptions{}
	if httpCli, ok := ctx.Value(oidcHTTPClientCtxKey{}).(*http.Client); ok && httpCli != nil {
		opts.HTTPClient = httpCli
		opts.AllowPrivateNetwork = true
		return opts
	}
	if sp := dep.SettingProvider(); sp != nil {
		if getter, ok := sp.(interface {
			OIDCAllowPrivateNetwork(context.Context) bool
		}); ok {
			opts.AllowPrivateNetwork = getter.OIDCAllowPrivateNetwork(ctx)
		}
	}
	return opts
}

func SanitizeOIDCRedirect(raw string) string {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" || !strings.HasPrefix(trimmed, "/") || strings.HasPrefix(trimmed, "//") || strings.ContainsAny(trimmed, "\\\r\n\x00") {
		return "/home"
	}
	parsed, err := url.Parse(trimmed)
	if err != nil || parsed.Scheme != "" || parsed.Host != "" {
		return "/home"
	}
	return trimmed
}

func ListEnabledOIDCProviders(ctx context.Context) ([]PublicOIDCProviderDTO, error) {
	dep := dependency.FromContext(ctx)
	items, err := dep.OIDCProviderClient().ListEnabled(ctx)
	if err != nil {
		return nil, serializer.NewError(serializer.CodeDBError, "Failed to list OIDC providers", err)
	}
	out := make([]PublicOIDCProviderDTO, 0, len(items))
	for _, p := range items {
		out = append(out, PublicOIDCProviderDTO{
			Slug:         p.Slug,
			Name:         p.Name,
			ProviderType: string(p.ProviderType),
			Icon:         p.Icon,
		})
	}
	return out, nil
}

func StartOIDCLogin(ctx context.Context, slug, rawRedirect, siteBaseURL string) (string, string, error) {
	dep := dependency.FromContext(ctx)
	provider, err := dep.OIDCProviderClient().GetBySlug(ctx, slug)
	if err != nil {
		if errors.Is(err, inventory.ErrOIDCProviderNotFound) {
			return "", "", serializer.NewError(serializer.CodeNotFound, "OIDC provider not found", err)
		}
		return "", "", serializer.NewError(serializer.CodeDBError, "Failed to load OIDC provider", err)
	}
	if !provider.Enabled {
		return "", "", serializer.NewError(serializer.CodeNoPermissionErr, "OIDC provider is disabled", nil)
	}

	opts := oidcClientOptions(ctx, dep)
	cfg := oidcConfigFromModel(provider)
	if cfg.ProviderType != oidc.ProviderGitHub && cfg.AuthURL == "" && cfg.IssuerURL != "" {
		doc, dErr := oidc.Discover(ctx, cfg.IssuerURL, opts)
		if dErr != nil {
			return "", "", serializer.NewError(serializer.CodeInternalSetting, "Failed to discover OIDC endpoints", dErr)
		}
		cfg.AuthURL = doc.AuthorizationEndpoint
		if cfg.TokenURL == "" {
			cfg.TokenURL = doc.TokenEndpoint
		}
		if cfg.UserinfoURL == "" {
			cfg.UserinfoURL = doc.UserinfoEndpoint
		}
		if cfg.JWKSURL == "" {
			cfg.JWKSURL = doc.JWKSURI
		}
	}

	state, err := oidc.GenerateRandomToken(24)
	if err != nil {
		return "", "", serializer.NewError(serializer.CodeInternalSetting, "Failed to generate OIDC state", err)
	}
	nonce, err := oidc.GenerateRandomToken(24)
	if err != nil {
		return "", "", serializer.NewError(serializer.CodeInternalSetting, "Failed to generate OIDC nonce", err)
	}
	pkce, err := oidc.GeneratePKCE()
	if err != nil {
		return "", "", serializer.NewError(serializer.CodeInternalSetting, "Failed to generate PKCE challenge", err)
	}

	redirectTarget := SanitizeOIDCRedirect(rawRedirect)
	sessionBytes, err := json.Marshal(oidcStateSession{
		ProviderID:   provider.ID,
		Slug:         provider.Slug,
		CodeVerifier: pkce.Verifier,
		Nonce:        nonce,
		Redirect:     redirectTarget,
		CreatedAt:    time.Now().UTC(),
	})
	if err != nil {
		return "", "", serializer.NewError(serializer.CodeInternalSetting, "Failed to serialize OIDC state", err)
	}
	if err := dep.KV().Set(oidcStateCachePrefix+state, string(sessionBytes), oidcStateTTLSeconds); err != nil {
		return "", "", serializer.NewError(serializer.CodeInternalSetting, "Failed to persist OIDC state", err)
	}

	callbackURI := buildOIDCCallbackURL(siteBaseURL, provider.Slug)
	authURL, err := oidc.BuildAuthURL(cfg, callbackURI, state, nonce, pkce.Challenge)
	if err != nil {
		_ = dep.KV().Delete(oidcStateCachePrefix, state)
		return "", "", serializer.NewError(serializer.CodeParamErr, err.Error(), err)
	}
	return authURL, state, nil
}

func HandleOIDCCallback(ctx context.Context, slug, code, state, siteBaseURL string) (*OIDCCallbackResult, error) {
	dep := dependency.FromContext(ctx)
	slug = strings.ToLower(strings.TrimSpace(slug))

	recordLoginFail := func(outcome auditlog.Outcome, reason string, targetName string) {
		RecordAudit(ctx, audit.Entry{
			Category:   "auth",
			Action:     "auth.oidc_login",
			TargetType: "oidc_provider",
			TargetID:   slug,
			TargetName: targetName,
			Outcome:    outcome,
			Details:    map[string]any{"reason": reason},
		})
	}

	if strings.TrimSpace(code) == "" || strings.TrimSpace(state) == "" {
		recordLoginFail(auditlog.OutcomeDenied, "missing_code_or_state", slug)
		return nil, serializer.NewError(serializer.CodeParamErr, "Missing OIDC code or state", nil)
	}

	rawSession, ok, consumeErr := cache.ConsumeOnce(dep.KV(), oidcStateCachePrefix+state)
	if consumeErr != nil || !ok {
		recordLoginFail(auditlog.OutcomeDenied, "invalid_or_replayed_state", slug)
		return nil, serializer.NewError(serializer.CodeCredentialInvalid, "Invalid or expired OIDC state", consumeErr)
	}
	sessionStr, ok := rawSession.(string)
	if !ok {
		recordLoginFail(auditlog.OutcomeError, "corrupt_state", slug)
		return nil, serializer.NewError(serializer.CodeCredentialInvalid, "Invalid OIDC state payload", nil)
	}
	var session oidcStateSession
	if err := json.Unmarshal([]byte(sessionStr), &session); err != nil || session.Slug != slug {
		recordLoginFail(auditlog.OutcomeDenied, "state_slug_mismatch", slug)
		return nil, serializer.NewError(serializer.CodeCredentialInvalid, "OIDC state does not match provider", err)
	}

	provider, err := dep.OIDCProviderClient().GetByID(ctx, session.ProviderID)
	if err != nil || !provider.Enabled {
		recordLoginFail(auditlog.OutcomeDenied, "provider_unavailable", slug)
		return nil, serializer.NewError(serializer.CodeNoPermissionErr, "OIDC provider unavailable", err)
	}

	opts := oidcClientOptions(ctx, dep)
	cfg := oidcConfigFromModel(provider)
	if cfg.ProviderType != oidc.ProviderGitHub && cfg.IssuerURL != "" &&
		(cfg.TokenURL == "" || cfg.JWKSURL == "" || cfg.UserinfoURL == "") {
		if doc, dErr := oidc.Discover(ctx, cfg.IssuerURL, opts); dErr == nil {
			if cfg.TokenURL == "" {
				cfg.TokenURL = doc.TokenEndpoint
			}
			if cfg.UserinfoURL == "" {
				cfg.UserinfoURL = doc.UserinfoEndpoint
			}
			if cfg.JWKSURL == "" {
				cfg.JWKSURL = doc.JWKSURI
			}
		}
	}

	callbackURI := buildOIDCCallbackURL(siteBaseURL, provider.Slug)
	tokResp, err := oidc.ExchangeCode(ctx, cfg, code, callbackURI, session.CodeVerifier, opts)
	if err != nil {
		recordLoginFail(auditlog.OutcomeError, "token_exchange_failed", provider.Name)
		return nil, serializer.NewError(serializer.CodeCredentialInvalid, "OIDC token exchange failed", err)
	}

	var idClaims *oidc.UserClaims
	if tokResp.IDToken != "" {
		idClaims, err = oidc.VerifyIDToken(ctx, tokResp.IDToken, cfg, session.Nonce, opts)
		if err != nil {
			recordLoginFail(auditlog.OutcomeDenied, "id_token_verification_failed", provider.Name)
			return nil, serializer.NewError(serializer.CodeCredentialInvalid, "Invalid OIDC ID token", err)
		}
	} else if cfg.ProviderType != oidc.ProviderGitHub && (cfg.JWKSURL != "" || cfg.UserinfoURL == "") {
		recordLoginFail(auditlog.OutcomeDenied, "missing_id_token", provider.Name)
		return nil, serializer.NewError(serializer.CodeCredentialInvalid, "OIDC provider did not return an id_token", nil)
	}

	var userinfoClaims *oidc.UserClaims
	if cfg.UserinfoURL != "" && tokResp.AccessToken != "" {
		userinfoClaims, err = oidc.FetchUserInfo(ctx, cfg, tokResp.AccessToken, opts)
		if err != nil && idClaims == nil {
			recordLoginFail(auditlog.OutcomeError, "userinfo_failed", provider.Name)
			return nil, serializer.NewError(serializer.CodeCredentialInvalid, "Failed to fetch OIDC userinfo", err)
		}
	}

	claims, err := oidc.MergeClaims(idClaims, userinfoClaims)
	if err != nil || strings.TrimSpace(claims.Subject) == "" {
		recordLoginFail(auditlog.OutcomeError, "missing_subject", provider.Name)
		return nil, serializer.NewError(serializer.CodeCredentialInvalid, "OIDC response missing subject", err)
	}

	targetUser, createdNew, linkedByEmail, err := resolveAndSyncOIDCUser(ctx, dep, provider, claims)
	if err != nil {
		outcome := auditlog.OutcomeDenied
		var appErr serializer.AppError
		if errors.As(err, &appErr) && appErr.Code == serializer.CodeDBError {
			outcome = auditlog.OutcomeError
		}
		recordLoginFail(outcome, err.Error(), provider.Name)
		return nil, err
	}

	token, err := dep.TokenAuth().Issue(ctx, targetUser, nil)
	if err != nil {
		recordLoginFail(auditlog.OutcomeError, "issue_token_failed", provider.Name)
		return nil, serializer.NewError(serializer.CodeEncryptError, "Failed to issue session token", err)
	}

	reqIP, reqUA := "", ""
	if ri := requestinfo.RequestInfoFromContext(ctx); ri != nil {
		reqIP = ri.IP
		reqUA = ri.UserAgent
	}
	inventory.RecordSession(
		ctx,
		dep.DBClient(),
		dep.KV(),
		nil,
		targetUser.ID,
		token.RootTokenID,
		reqIP,
		reqUA,
		"oidc",
		token.RefreshExpires.Unix(),
	)

	loginResp := usersvc.BuiltinLoginResponse{
		User:  usersvc.BuildUser(targetUser, dep.HashIDEncoder()),
		Token: *token,
	}

	exchangeCode, err := oidc.GenerateRandomToken(24)
	if err != nil {
		return nil, serializer.NewError(serializer.CodeInternalSetting, "Failed to create OIDC exchange code", err)
	}
	exchangePayload, err := json.Marshal(OIDCExchangeResponse{
		BuiltinLoginResponse: loginResp,
		Redirect:             SanitizeOIDCRedirect(session.Redirect),
	})
	if err != nil {
		return nil, serializer.NewError(serializer.CodeInternalSetting, "Failed to encode OIDC exchange payload", err)
	}
	if err := dep.KV().Set(oidcExchangeCachePrefix+exchangeCode, string(exchangePayload), oidcExchangeTTLSeconds); err != nil {
		return nil, serializer.NewError(serializer.CodeInternalSetting, "Failed to store OIDC exchange code", err)
	}

	uid := targetUser.ID
	RecordAudit(ctx, audit.Entry{
		ActorUserID: &uid,
		ActorEmail:  targetUser.Email,
		Category:    "auth",
		Action:      "auth.oidc_login",
		TargetType:  "oidc_provider",
		TargetID:    provider.Slug,
		TargetName:  provider.Name,
		Outcome:     auditlog.OutcomeSuccess,
		Details: map[string]any{
			"subject":         claims.Subject,
			"created_user":    createdNew,
			"linked_by_email": linkedByEmail,
			"groups":          claims.Groups,
			"mapped_group_id": targetUser.GroupUsers,
		},
	})

	return &OIDCCallbackResult{
		Login:        loginResp,
		Redirect:     SanitizeOIDCRedirect(session.Redirect),
		ExchangeCode: exchangeCode,
	}, nil
}

func ExchangeOIDCCode(ctx context.Context, code string) (*OIDCExchangeResponse, error) {
	dep := dependency.FromContext(ctx)
	raw, ok, err := cache.ConsumeOnce(dep.KV(), oidcExchangeCachePrefix+strings.TrimSpace(code))
	if err != nil || !ok {
		return nil, serializer.NewError(serializer.CodeTempLinkExpired, "Invalid or expired OIDC exchange code", err)
	}
	rawStr, ok := raw.(string)
	if !ok {
		return nil, serializer.NewError(serializer.CodeCredentialInvalid, "Corrupt OIDC exchange payload", nil)
	}
	var resp OIDCExchangeResponse
	if err := json.Unmarshal([]byte(rawStr), &resp); err != nil {
		return nil, serializer.NewError(serializer.CodeCredentialInvalid, "Failed to decode OIDC exchange payload", err)
	}
	resp.Redirect = SanitizeOIDCRedirect(resp.Redirect)
	return &resp, nil
}

func resolveAndSyncOIDCUser(
	ctx context.Context,
	dep dependency.Dep,
	provider *ent.OIDCProvider,
	claims *oidc.UserClaims,
) (*ent.User, bool, bool, error) {
	oidcClient := dep.OIDCProviderClient()
	userClient := dep.UserClient()
	groupClient := dep.GroupClient()
	userCtx := context.WithValue(ctx, inventory.LoadUserGroup{}, true)

	mappedGroup := resolveMappedGroup(ctx, groupClient, claims.Groups, provider.GroupMapping)

	var (
		targetUser    *ent.User
		createdNew    bool
		linkedByEmail bool
	)

	identity, err := oidcClient.FindIdentity(ctx, provider.ID, claims.Subject)
	if err == nil && identity != nil {
		targetUser, err = userClient.GetByID(userCtx, identity.UserID)
		if err != nil {
			return nil, false, false, serializer.NewError(serializer.CodeUserNotFound, "Linked user account not found", err)
		}
		if err := validateActiveOIDCUser(targetUser); err != nil {
			return nil, false, false, err
		}
		targetUser, err = applyGroupSyncWithAdminProtection(ctx, dep.DBClient(), userClient, targetUser, mappedGroup)
		if err != nil {
			return nil, false, false, err
		}
	} else if err != nil && !ent.IsNotFound(err) {
		return nil, false, false, serializer.NewError(serializer.CodeDBError, "Failed to look up OIDC identity", err)
	}

	if targetUser == nil && provider.AllowLinkByEmail && claims.Email != "" {
		if claims.EmailVerified != nil && !*claims.EmailVerified {
			return nil, false, false, serializer.NewError(serializer.CodeNoPermissionErr, "OIDC email is not verified for account linking", nil)
		}
		existing, emailErr := userClient.GetByEmail(userCtx, claims.Email)
		if emailErr == nil && existing != nil {
			if err := validateActiveOIDCUser(existing); err != nil {
				return nil, false, false, err
			}
			linkedByEmail = true
			targetUser, err = applyGroupSyncWithAdminProtection(ctx, dep.DBClient(), userClient, existing, mappedGroup)
			if err != nil {
				return nil, false, false, err
			}
		} else if emailErr != nil && !ent.IsNotFound(emailErr) {
			return nil, false, false, serializer.NewError(serializer.CodeDBError, "Failed to look up user by email", emailErr)
		}
	}

	if targetUser == nil {
		if !provider.AutoRegister {
			return nil, false, false, serializer.NewError(serializer.CodeNoPermissionErr, "Auto registration is disabled for this OIDC provider", nil)
		}
		initialGroupID := determineInitialOIDCGroupID(ctx, dep, provider, mappedGroup)
		email := normalizeOIDCEmail(claims.Email, provider.Slug, claims.Subject)
		nick := strings.TrimSpace(claims.Name)
		if nick == "" {
			nick = strings.TrimSpace(claims.PreferredUsername)
		}
		if nick == "" {
			nick = strings.Split(email, "@")[0]
		}
		if len(nick) > 100 {
			nick = nick[:100]
		}

		created, createErr := userClient.Create(ctx, &inventory.NewUserArgs{
			Email:   email,
			Nick:    nick,
			Status:  user.StatusActive,
			GroupID: initialGroupID,
			Avatar:  claims.Picture,
		})
		if createErr != nil {
			if errors.Is(createErr, inventory.ErrUserEmailExisted) || errors.Is(createErr, inventory.ErrInactiveUserExisted) {
				return nil, false, false, serializer.NewError(serializer.CodeConflict, "Account with this email already exists and email linking is disabled", createErr)
			}
			return nil, false, false, serializer.NewError(serializer.CodeDBError, "Failed to provision OIDC user", createErr)
		}
		targetUser, err = userClient.GetByID(userCtx, created.ID)
		if err != nil {
			return nil, false, false, serializer.NewError(serializer.CodeDBError, "Failed to reload provisioned OIDC user", err)
		}
		createdNew = true
	}

	displayName := strings.TrimSpace(claims.Name)
	if displayName == "" {
		displayName = strings.TrimSpace(claims.PreferredUsername)
	}
	if _, upsertErr := oidcClient.UpsertIdentity(ctx, &inventory.UpsertOIDCIdentityParams{
		ProviderID:  provider.ID,
		UserID:      targetUser.ID,
		Subject:     claims.Subject,
		Email:       claims.Email,
		DisplayName: displayName,
		RawGroups:   claims.Groups,
		LastLoginAt: time.Now().UTC(),
	}); upsertErr != nil {
		return nil, false, false, serializer.NewError(serializer.CodeDBError, "Failed to persist OIDC identity link", upsertErr)
	}

	return targetUser, createdNew, linkedByEmail, nil
}

func validateActiveOIDCUser(u *ent.User) error {
	if u.Status == user.StatusManualBanned || u.Status == user.StatusSysBanned {
		return serializer.NewError(serializer.CodeUserBaned, "This account has been blocked", nil)
	}
	if u.Status == user.StatusInactive {
		return serializer.NewError(serializer.CodeUserNotActivated, "This account is not activated", nil)
	}
	return nil
}

func isUserAdmin(u *ent.User) bool {
	if u == nil {
		return false
	}
	if u.GroupUsers == 1 {
		return true
	}
	if u.Edges.Group != nil && u.Edges.Group.Permissions != nil {
		return u.Edges.Group.Permissions.Enabled(int(types.GroupPermissionIsAdmin))
	}
	return false
}

func isGroupAdmin(g *ent.Group) bool {
	if g == nil {
		return false
	}
	if g.ID == 1 {
		return true
	}
	return g.Permissions != nil && g.Permissions.Enabled(int(types.GroupPermissionIsAdmin))
}

func resolveMappedGroup(ctx context.Context, groupClient inventory.GroupClient, claimGroups []string, mapping map[string]int) *ent.Group {
	if len(claimGroups) == 0 || len(mapping) == 0 || groupClient == nil {
		return nil
	}
	sortedClaims := append([]string(nil), claimGroups...)
	sort.Strings(sortedClaims)

	var best *ent.Group
	seen := make(map[int]struct{})
	for _, cg := range sortedClaims {
		gid, ok := mapping[cg]
		if !ok || gid <= 0 || gid == inventory.AnonymousGroupID {
			continue
		}
		if _, dup := seen[gid]; dup {
			continue
		}
		seen[gid] = struct{}{}
		g, err := groupClient.GetByID(ctx, gid)
		if err != nil || g == nil {
			continue
		}
		if best == nil {
			best = g
			continue
		}
		// Prefer an explicitly mapped admin group if multiple groups match; otherwise deterministic lowest ID.
		if isGroupAdmin(g) && !isGroupAdmin(best) {
			best = g
		} else if isGroupAdmin(g) == isGroupAdmin(best) && g.ID < best.ID {
			best = g
		}
	}
	return best
}

// applyGroupSyncWithAdminProtection synchronizes user group from OIDC mapping while
// guaranteeing that an existing site administrator is never downgraded to a non-admin group.
func applyGroupSyncWithAdminProtection(
	ctx context.Context,
	db *ent.Client,
	userClient inventory.UserClient,
	u *ent.User,
	mappedGroup *ent.Group,
) (*ent.User, error) {
	if mappedGroup == nil || mappedGroup.ID <= 0 || mappedGroup.ID == inventory.AnonymousGroupID {
		return u, nil
	}
	if mappedGroup.ID == u.GroupUsers {
		return u, nil
	}
	if isUserAdmin(u) && !isGroupAdmin(mappedGroup) {
		// Safety invariant: never allow OIDC claim mapping to downgrade a site administrator.
		return u, nil
	}
	if err := db.User.UpdateOneID(u.ID).SetGroupID(mappedGroup.ID).Exec(ctx); err != nil {
		return nil, serializer.NewError(serializer.CodeDBError, "Failed to sync OIDC user group", err)
	}
	userCtx := context.WithValue(ctx, inventory.LoadUserGroup{}, true)
	reloaded, err := userClient.GetByID(userCtx, u.ID)
	if err != nil {
		return nil, serializer.NewError(serializer.CodeDBError, "Failed to reload user after group sync", err)
	}
	return reloaded, nil
}

func determineInitialOIDCGroupID(ctx context.Context, dep dependency.Dep, provider *ent.OIDCProvider, mappedGroup *ent.Group) int {
	if mappedGroup != nil && mappedGroup.ID > 0 && mappedGroup.ID != inventory.AnonymousGroupID {
		return mappedGroup.ID
	}
	groupClient := dep.GroupClient()
	if provider.DefaultGroupID != nil && *provider.DefaultGroupID > 0 && *provider.DefaultGroupID != inventory.AnonymousGroupID {
		if g, err := groupClient.GetByID(ctx, *provider.DefaultGroupID); err == nil && g != nil {
			return g.ID
		}
	}
	if sp := dep.SettingProvider(); sp != nil {
		if getter, ok := sp.(interface{ DefaultGroup(context.Context) int }); ok {
			if gid := getter.DefaultGroup(ctx); gid > 0 && gid != inventory.AnonymousGroupID {
				return gid
			}
		}
	}
	return 2
}

func normalizeOIDCEmail(rawEmail, slug, subject string) string {
	trimmed := strings.TrimSpace(rawEmail)
	if trimmed != "" && len(trimmed) <= 100 && strings.Contains(trimmed, "@") {
		return trimmed
	}
	sum := sha256.Sum256([]byte(slug + ":" + subject))
	return fmt.Sprintf("oidc-%s@oidc.invalid", hex.EncodeToString(sum[:8]))
}

func buildOIDCCallbackURL(siteBaseURL, slug string) string {
	base := strings.TrimRight(strings.TrimSpace(siteBaseURL), "/")
	return base + "/api/ext/v1/auth/oidc/" + url.PathEscape(slug) + "/callback"
}

func oidcConfigFromModel(p *ent.OIDCProvider) oidc.ProviderConfig {
	return oidc.ApplyPresetDefaults(oidc.ProviderConfig{
		Slug:         p.Slug,
		Name:         p.Name,
		ProviderType: string(p.ProviderType),
		IssuerURL:    p.IssuerURL,
		AuthURL:      p.AuthURL,
		TokenURL:     p.TokenURL,
		UserinfoURL:  p.UserinfoURL,
		JWKSURL:      p.JwksURL,
		ClientID:     p.ClientID,
		ClientSecret: p.ClientSecret,
		Scopes:       p.Scopes,
		GroupClaim:   p.GroupClaim,
	})
}

func ListAdminOIDCProviders(ctx context.Context) ([]AdminOIDCProviderDTO, error) {
	dep := dependency.FromContext(ctx)
	items, err := dep.OIDCProviderClient().List(ctx)
	if err != nil {
		return nil, serializer.NewError(serializer.CodeDBError, "Failed to list OIDC providers", err)
	}
	hasher := dep.HashIDEncoder()
	dtos := make([]AdminOIDCProviderDTO, 0, len(items))
	for _, p := range items {
		dtos = append(dtos, buildAdminOIDCProviderDTO(p, hasher))
	}
	return dtos, nil
}

func CreateOIDCProvider(ctx context.Context, req *CreateOIDCProviderInput) (*AdminOIDCProviderDTO, error) {
	dep := dependency.FromContext(ctx)
	slug := strings.ToLower(strings.TrimSpace(req.Slug))
	if !oidcSlugPattern.MatchString(slug) {
		return nil, serializer.NewError(serializer.CodeParamErr, "OIDC slug must match [a-z0-9][a-z0-9_-]*", nil)
	}
	ptype := strings.ToLower(strings.TrimSpace(req.ProviderType))
	if !oidc.IsValidProviderType(ptype) {
		return nil, serializer.NewError(serializer.CodeParamErr, "Unsupported OIDC provider_type", nil)
	}
	if err := validateOIDCGroupMapping(req.GroupMapping); err != nil {
		return nil, serializer.NewError(serializer.CodeParamErr, err.Error(), err)
	}
	if req.DefaultGroupID != nil && *req.DefaultGroupID == inventory.AnonymousGroupID {
		return nil, serializer.NewError(serializer.CodeParamErr, "Cannot assign anonymous group as default OIDC group", nil)
	}

	preset := oidc.ApplyPresetDefaults(oidc.ProviderConfig{
		Slug:         slug,
		Name:         req.Name,
		ProviderType: ptype,
		IssuerURL:    req.IssuerURL,
		AuthURL:      req.AuthURL,
		TokenURL:     req.TokenURL,
		UserinfoURL:  req.UserinfoURL,
		JWKSURL:      req.JWKSURL,
		ClientID:     req.ClientID,
		ClientSecret: req.ClientSecret,
		Scopes:       req.Scopes,
		GroupClaim:   req.GroupClaim,
	})

	enabled := true
	if req.Enabled != nil {
		enabled = *req.Enabled
	}
	autoRegister := true
	if req.AutoRegister != nil {
		autoRegister = *req.AutoRegister
	}
	allowLink := false
	if req.AllowLinkByEmail != nil {
		allowLink = *req.AllowLinkByEmail
	}
	sortOrder := 0
	if req.SortOrder != nil {
		sortOrder = *req.SortOrder
	}

	created, err := dep.OIDCProviderClient().Create(ctx, &inventory.CreateOIDCProviderParams{
		Slug:             slug,
		Name:             req.Name,
		ProviderType:     oidcprovider.ProviderType(ptype),
		Enabled:          enabled,
		IssuerURL:        preset.IssuerURL,
		AuthURL:          preset.AuthURL,
		TokenURL:         preset.TokenURL,
		UserinfoURL:      preset.UserinfoURL,
		JWKSURL:          preset.JWKSURL,
		ClientID:         req.ClientID,
		ClientSecret:     req.ClientSecret,
		Scopes:           preset.Scopes,
		AutoRegister:     autoRegister,
		AllowLinkByEmail: allowLink,
		DefaultGroupID:   req.DefaultGroupID,
		GroupClaim:       preset.GroupClaim,
		GroupMapping:     req.GroupMapping,
		Icon:             req.Icon,
		SortOrder:        sortOrder,
	})
	if err != nil {
		if errors.Is(err, inventory.ErrOIDCSlugConflict) {
			return nil, serializer.NewError(serializer.CodeParamErr, "OIDC provider slug already exists", err)
		}
		return nil, serializer.NewError(serializer.CodeDBError, "Failed to create OIDC provider", err)
	}

	dto := buildAdminOIDCProviderDTO(created, dep.HashIDEncoder())
	RecordAudit(ctx, audit.Entry{
		Category:   "admin",
		Action:     "admin.oidc_create",
		TargetType: "oidc_provider",
		TargetID:   dto.ID,
		TargetName: dto.Slug,
		Outcome:    auditlog.OutcomeSuccess,
		Details:    map[string]any{"provider_type": dto.ProviderType, "enabled": dto.Enabled},
	})
	return &dto, nil
}

func UpdateOIDCProvider(ctx context.Context, rawID string, req *UpdateOIDCProviderInput) (*AdminOIDCProviderDTO, error) {
	dep := dependency.FromContext(ctx)
	id, err := dep.HashIDEncoder().Decode(rawID, hashid.OIDCProviderID)
	if err != nil {
		return nil, serializer.NewError(serializer.CodeNotFound, "OIDC provider not found", err)
	}

	params := &inventory.UpdateOIDCProviderParams{
		Enabled:          req.Enabled,
		IssuerURL:        req.IssuerURL,
		AuthURL:          req.AuthURL,
		TokenURL:         req.TokenURL,
		UserinfoURL:      req.UserinfoURL,
		JWKSURL:          req.JWKSURL,
		ClientID:         req.ClientID,
		Scopes:           req.Scopes,
		AutoRegister:     req.AutoRegister,
		AllowLinkByEmail: req.AllowLinkByEmail,
		DefaultGroupID:   req.DefaultGroupID,
		ClearDefaultGrp:  req.ClearDefaultGrp,
		GroupClaim:       req.GroupClaim,
		Icon:             req.Icon,
		SortOrder:        req.SortOrder,
	}
	if req.Slug != nil {
		slug := strings.ToLower(strings.TrimSpace(*req.Slug))
		if !oidcSlugPattern.MatchString(slug) {
			return nil, serializer.NewError(serializer.CodeParamErr, "OIDC slug must match [a-z0-9][a-z0-9_-]*", nil)
		}
		params.Slug = &slug
	}
	if req.Name != nil {
		trimmed := strings.TrimSpace(*req.Name)
		if trimmed == "" {
			return nil, serializer.NewError(serializer.CodeParamErr, "OIDC provider name cannot be empty", nil)
		}
		params.Name = &trimmed
	}
	if req.ProviderType != nil {
		ptype := strings.ToLower(strings.TrimSpace(*req.ProviderType))
		if !oidc.IsValidProviderType(ptype) {
			return nil, serializer.NewError(serializer.CodeParamErr, "Unsupported OIDC provider_type", nil)
		}
		pt := oidcprovider.ProviderType(ptype)
		params.ProviderType = &pt
	}
	if req.ClientSecret != nil && strings.TrimSpace(*req.ClientSecret) != "" {
		trimmed := strings.TrimSpace(*req.ClientSecret)
		params.ClientSecret = &trimmed
	}
	if req.GroupMapping != nil {
		if err := validateOIDCGroupMapping(*req.GroupMapping); err != nil {
			return nil, serializer.NewError(serializer.CodeParamErr, err.Error(), err)
		}
		params.GroupMapping = req.GroupMapping
	}
	if req.DefaultGroupID != nil && *req.DefaultGroupID == inventory.AnonymousGroupID {
		return nil, serializer.NewError(serializer.CodeParamErr, "Cannot assign anonymous group as default OIDC group", nil)
	}

	updated, err := dep.OIDCProviderClient().Update(ctx, id, params)
	if err != nil {
		if errors.Is(err, inventory.ErrOIDCProviderNotFound) {
			return nil, serializer.NewError(serializer.CodeNotFound, "OIDC provider not found", err)
		}
		if errors.Is(err, inventory.ErrOIDCSlugConflict) {
			return nil, serializer.NewError(serializer.CodeParamErr, "OIDC provider slug already exists", err)
		}
		return nil, serializer.NewError(serializer.CodeDBError, "Failed to update OIDC provider", err)
	}

	dto := buildAdminOIDCProviderDTO(updated, dep.HashIDEncoder())
	RecordAudit(ctx, audit.Entry{
		Category:   "admin",
		Action:     "admin.oidc_update",
		TargetType: "oidc_provider",
		TargetID:   dto.ID,
		TargetName: dto.Slug,
		Outcome:    auditlog.OutcomeSuccess,
		Details:    map[string]any{"provider_type": dto.ProviderType, "enabled": dto.Enabled},
	})
	return &dto, nil
}

func DeleteOIDCProvider(ctx context.Context, rawID string) error {
	dep := dependency.FromContext(ctx)
	id, err := dep.HashIDEncoder().Decode(rawID, hashid.OIDCProviderID)
	if err != nil {
		return serializer.NewError(serializer.CodeNotFound, "OIDC provider not found", err)
	}
	existing, _ := dep.OIDCProviderClient().GetByID(ctx, id)
	if err := dep.OIDCProviderClient().Delete(ctx, id); err != nil {
		if errors.Is(err, inventory.ErrOIDCProviderNotFound) {
			return serializer.NewError(serializer.CodeNotFound, "OIDC provider not found", err)
		}
		return serializer.NewError(serializer.CodeDBError, "Failed to delete OIDC provider", err)
	}
	name := rawID
	if existing != nil {
		name = existing.Slug
	}
	RecordAudit(ctx, audit.Entry{
		Category:   "admin",
		Action:     "admin.oidc_delete",
		TargetType: "oidc_provider",
		TargetID:   rawID,
		TargetName: name,
		Outcome:    auditlog.OutcomeSuccess,
	})
	return nil
}

func DiscoverOIDCProvider(ctx context.Context, req *DiscoverOIDCInput) (*oidc.DiscoveryDocument, error) {
	dep := dependency.FromContext(ctx)
	doc, err := oidc.Discover(ctx, req.IssuerURL, oidcClientOptions(ctx, dep))
	if err != nil {
		return nil, serializer.NewError(serializer.CodeParamErr, "OIDC discovery failed: "+err.Error(), err)
	}
	return doc, nil
}

func validateOIDCGroupMapping(mapping map[string]int) error {
	for k, gid := range mapping {
		if strings.TrimSpace(k) == "" {
			return fmt.Errorf("group_mapping keys must not be empty")
		}
		if gid <= 0 || gid == inventory.AnonymousGroupID {
			return fmt.Errorf("group_mapping target group %d for %q is invalid", gid, k)
		}
	}
	return nil
}

func buildAdminOIDCProviderDTO(p *ent.OIDCProvider, hasher hashid.Encoder) AdminOIDCProviderDTO {
	preview := ""
	if len(p.ClientSecret) > 4 {
		preview = "••••" + p.ClientSecret[len(p.ClientSecret)-4:]
	} else if len(p.ClientSecret) > 0 {
		preview = "••••"
	}
	return AdminOIDCProviderDTO{
		ID:               hashid.EncodeOIDCProviderID(hasher, p.ID),
		Slug:             p.Slug,
		Name:             p.Name,
		ProviderType:     string(p.ProviderType),
		Enabled:          p.Enabled,
		IssuerURL:        p.IssuerURL,
		AuthURL:          p.AuthURL,
		TokenURL:         p.TokenURL,
		UserinfoURL:      p.UserinfoURL,
		JWKSURL:          p.JwksURL,
		ClientID:         p.ClientID,
		HasSecret:        p.ClientSecret != "",
		SecretPreview:    preview,
		Scopes:           p.Scopes,
		AutoRegister:     p.AutoRegister,
		AllowLinkByEmail: p.AllowLinkByEmail,
		DefaultGroupID:   p.DefaultGroupID,
		GroupClaim:       p.GroupClaim,
		GroupMapping:     p.GroupMapping,
		Icon:             p.Icon,
		SortOrder:        p.SortOrder,
		CreatedAt:        p.CreatedAt,
		UpdatedAt:        p.UpdatedAt,
	}
}
