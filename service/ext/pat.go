package ext

import (
	"context"
	"strings"
	"time"

	"github.com/cloudreve/Cloudreve/v4/ent"
	"github.com/cloudreve/Cloudreve/v4/pkg/audit"
	"github.com/cloudreve/Cloudreve/v4/pkg/hashid"
	"github.com/cloudreve/Cloudreve/v4/pkg/pat"
	"github.com/cloudreve/Cloudreve/v4/pkg/serializer"
)

const maxPATExpiryDays = 3650

type (
	CreatePATInput struct {
		Name          string     `json:"name"`
		Scopes        []string   `json:"scopes"`
		PathPrefix    string     `json:"path_prefix"`
		ExpiresInDays *int       `json:"expires_in_days,omitempty"`
		ExpiresAt     *time.Time `json:"expires_at,omitempty"`
	}

	PATDTO struct {
		ID          string     `json:"id"`
		Name        string     `json:"name"`
		TokenPrefix string     `json:"token_prefix"`
		Scopes      []string   `json:"scopes"`
		PathPrefix  string     `json:"path_prefix"`
		ExpiresAt   *time.Time `json:"expires_at,omitempty"`
		LastUsedAt  *time.Time `json:"last_used_at,omitempty"`
		LastUsedIP  string     `json:"last_used_ip,omitempty"`
		RevokedAt   *time.Time `json:"revoked_at,omitempty"`
		Expired     bool       `json:"expired"`
		Active      bool       `json:"active"`
		CreatedAt   time.Time  `json:"created_at"`
	}

	CreatePATResponse struct {
		Token      PATDTO `json:"token"`
		PlainToken string `json:"plain_token"`
	}

	RevokePATResponse struct {
		Revoked bool   `json:"revoked"`
		Token   PATDTO `json:"token"`
	}
)

func requireSessionActorForTokens(c context.Context) (*ent.User, error) {
	if pat.FromContext(c) != nil {
		return nil, serializer.NewError(serializer.CodeNoPermissionErr, "Personal access tokens cannot manage tokens", nil)
	}
	_, actor, err := requireAuthenticatedUser(c)
	return actor, err
}

func buildPATDTO(hasher hashid.Encoder, row *ent.PersonalAccessToken, now time.Time) PATDTO {
	scopes := make([]string, len(row.Scopes))
	copy(scopes, row.Scopes)
	expired := row.ExpiresAt != nil && !row.ExpiresAt.After(now)
	active := row.RevokedAt == nil && !expired
	return PATDTO{
		ID:          hashid.EncodePersonalAccessTokenID(hasher, row.ID),
		Name:        row.Name,
		TokenPrefix: row.TokenPrefix,
		Scopes:      scopes,
		PathPrefix:  row.PathPrefix,
		ExpiresAt:   row.ExpiresAt,
		LastUsedAt:  row.LastUsedAt,
		LastUsedIP:  row.LastUsedIP,
		RevokedAt:   row.RevokedAt,
		Expired:     expired,
		Active:      active,
		CreatedAt:   row.CreatedAt,
	}
}

// ListPATScopes returns all supported fine-grained PAT scopes.
func ListPATScopes() []pat.ScopeDefinition {
	return pat.SupportedScopes()
}

// ListUserPATs lists masked PAT metadata belonging to the authenticated session user.
func ListUserPATs(ctx context.Context) ([]PATDTO, error) {
	actor, err := requireSessionActorForTokens(ctx)
	if err != nil {
		return nil, err
	}
	dep, _, _ := requireAuthenticatedUser(ctx)
	rows, err := dep.PATClient().ListByUser(ctx, actor.ID)
	if err != nil {
		return nil, serializer.NewError(serializer.CodeDBError, "Failed to list personal access tokens", err)
	}
	now := time.Now().UTC()
	hasher := dep.HashIDEncoder()
	out := make([]PATDTO, 0, len(rows))
	for _, row := range rows {
		out = append(out, buildPATDTO(hasher, row, now))
	}
	return out, nil
}

// CreateUserPAT mints a new fine-grained PAT and returns its plaintext secret exactly once.
func CreateUserPAT(ctx context.Context, input *CreatePATInput) (*CreatePATResponse, error) {
	actor, err := requireSessionActorForTokens(ctx)
	if err != nil {
		return nil, err
	}
	dep, _, _ := requireAuthenticatedUser(ctx)
	if input == nil {
		return nil, serializer.NewError(serializer.CodeParamErr, "Token payload is required", nil)
	}

	name := strings.TrimSpace(input.Name)
	if name == "" || len(name) > 128 {
		return nil, serializer.NewError(serializer.CodeParamErr, "Token name must be 1 to 128 characters", nil)
	}

	scopes, err := pat.NormalizeAndValidateScopes(input.Scopes)
	if err != nil {
		return nil, serializer.NewError(serializer.CodeParamErr, "Invalid token scopes", err)
	}

	pathPrefix, err := pat.NormalizePathPrefix(input.PathPrefix)
	if err != nil {
		return nil, serializer.NewError(serializer.CodeParamErr, "Invalid path_prefix", err)
	}

	now := time.Now().UTC()
	var expiresAt *time.Time
	if input.ExpiresAt != nil {
		expUTC := input.ExpiresAt.UTC()
		if !expUTC.After(now) {
			return nil, serializer.NewError(serializer.CodeParamErr, "expires_at must be in the future", nil)
		}
		expiresAt = &expUTC
	} else if input.ExpiresInDays != nil {
		days := *input.ExpiresInDays
		if days < 0 || days > maxPATExpiryDays {
			return nil, serializer.NewError(serializer.CodeParamErr, "expires_in_days must be between 0 and 3650", nil)
		}
		if days > 0 {
			expUTC := now.Add(time.Duration(days) * 24 * time.Hour)
			expiresAt = &expUTC
		}
	}

	generated, err := pat.GenerateToken()
	if err != nil {
		return nil, serializer.NewError(serializer.CodeInternalSetting, "Failed to generate token", err)
	}

	created, err := dep.PATClient().Create(ctx, inventoryCreatePATParams(actor.ID, name, generated, scopes, pathPrefix, expiresAt))
	if err != nil {
		return nil, serializer.NewError(serializer.CodeDBError, "Failed to persist personal access token", err)
	}

	dto := buildPATDTO(dep.HashIDEncoder(), created, now)
	if rec := dep.AuditRecorder(); rec != nil {
		rec.Record(ctx, audit.Entry{
			Action:     "pat.create",
			Category:   "pat",
			TargetType: "personal_access_token",
			TargetID:   dto.ID,
			TargetName: dto.Name,
			Details: map[string]any{
				"token_prefix": dto.TokenPrefix,
				"scopes":       dto.Scopes,
				"path_prefix":  dto.PathPrefix,
				"expires_at":   dto.ExpiresAt,
			},
		})
	}

	return &CreatePATResponse{
		Token:      dto,
		PlainToken: generated.PlainToken,
	}, nil
}

// RevokeUserPAT revokes a PAT owned by the current session user and logs an audit entry.
func RevokeUserPAT(ctx context.Context, rawID string) (*RevokePATResponse, error) {
	actor, err := requireSessionActorForTokens(ctx)
	if err != nil {
		return nil, err
	}
	dep, _, _ := requireAuthenticatedUser(ctx)
	hasher := dep.HashIDEncoder()
	id, err := hasher.Decode(strings.TrimSpace(rawID), hashid.PersonalAccessTokenID)
	if err != nil || id <= 0 {
		return nil, serializer.NewError(serializer.CodeNotFound, "Personal access token not found", err)
	}

	now := time.Now().UTC()
	revoked, err := dep.PATClient().Revoke(ctx, id, actor.ID, now)
	if err != nil {
		return nil, serializer.NewError(serializer.CodeNotFound, "Personal access token not found", err)
	}

	dto := buildPATDTO(hasher, revoked, now)
	if rec := dep.AuditRecorder(); rec != nil {
		rec.Record(ctx, audit.Entry{
			Action:     "pat.revoke",
			Category:   "pat",
			TargetType: "personal_access_token",
			TargetID:   dto.ID,
			TargetName: dto.Name,
			Details: map[string]any{
				"token_prefix": dto.TokenPrefix,
				"path_prefix":  dto.PathPrefix,
			},
		})
	}

	return &RevokePATResponse{
		Revoked: true,
		Token:   dto,
	}, nil
}
