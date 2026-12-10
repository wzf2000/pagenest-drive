package ext

import (
	"context"
	"errors"
	"strconv"
	"strings"
	"time"

	"github.com/wzf2000/pagenest-drive/application/dependency"
	"github.com/wzf2000/pagenest-drive/ent"
	"github.com/wzf2000/pagenest-drive/ent/auditlog"
	"github.com/wzf2000/pagenest-drive/inventory"
	"github.com/wzf2000/pagenest-drive/pkg/audit"
	"github.com/wzf2000/pagenest-drive/pkg/hashid"
	"github.com/wzf2000/pagenest-drive/pkg/security/riskcontrol"
	"github.com/wzf2000/pagenest-drive/pkg/serializer"
)

type (
	SessionDTO struct {
		ID            string `json:"id"`
		UserID        string `json:"user_id,omitempty"`
		UserNumericID int    `json:"user_numeric_id,omitempty"`
		UserEmail     string `json:"user_email,omitempty"`
		UserNick      string `json:"user_nick,omitempty"`
		IP            string `json:"ip"`
		UserAgent     string `json:"user_agent"`
		DeviceLabel   string `json:"device_label"`
		LoginMethod   string `json:"login_method"`
		CreatedAt     int64  `json:"created_at"`
		LastSeenAt    int64  `json:"last_seen_at"`
		ExpiresAt     int64  `json:"expires_at"`
		RevokedAt     int64  `json:"revoked_at,omitempty"`
		IsCurrent     bool   `json:"is_current"`
	}

	UserSessionListResponse struct {
		Items              []SessionDTO `json:"items"`
		CurrentRootTokenID string       `json:"current_root_token_id,omitempty"`
	}

	AdminSessionListResponse struct {
		Items      []SessionDTO                 `json:"items"`
		Pagination *inventory.PaginationResults `json:"pagination"`
	}

	RevokeSessionResult struct {
		Revoked   bool `json:"revoked"`
		IsCurrent bool `json:"is_current"`
	}

	RevokeManySessionsResult struct {
		RevokedCount int `json:"revoked_count"`
	}

	AdminSessionFilterInput struct {
		Query          string
		UserIDRaw      string
		IP             string
		IncludeRevoked bool
		Page           int
		PageSize       int
	}

	AdminRiskControlResponse struct {
		Config       riskcontrol.Config `json:"config"`
		RecentEvents []AuditLogDTO      `json:"recent_events"`
	}

	TestRiskControlInput struct {
		Referer   string              `json:"referer"`
		UserAgent string              `json:"user_agent"`
		SiteHost  string              `json:"site_host"`
		Config    *riskcontrol.Config `json:"config"`
	}
)

func buildSessionDTO(rec *inventory.UserSessionRecord, hasher hashid.Encoder, currentRootID string, includeUser bool) SessionDTO {
	dto := SessionDTO{
		ID:          rec.ID,
		IP:          rec.IP,
		UserAgent:   rec.UserAgent,
		DeviceLabel: rec.DeviceLabel,
		LoginMethod: rec.LoginMethod,
		CreatedAt:   rec.CreatedAt,
		LastSeenAt:  rec.LastSeenAt,
		ExpiresAt:   rec.ExpiresAt,
		RevokedAt:   rec.RevokedAt,
		IsCurrent:   currentRootID != "" && rec.RootTokenID == currentRootID,
	}
	if includeUser {
		dto.UserNumericID = rec.UserID
		if hasher != nil {
			dto.UserID = hashid.EncodeUserID(hasher, rec.UserID)
		}
		dto.UserEmail = rec.UserEmail
		dto.UserNick = rec.UserNick
	}
	return dto
}

func resolveUserIDParam(raw string, hasher hashid.Encoder) (int, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return 0, serializer.NewError(serializer.CodeParamErr, "User ID is required", nil)
	}
	if id, err := strconv.Atoi(trimmed); err == nil && id > 0 {
		return id, nil
	}
	if hasher != nil {
		if id, err := hasher.Decode(trimmed, hashid.UserID); err == nil && id > 0 {
			return id, nil
		}
	}
	return 0, serializer.NewError(serializer.CodeParamErr, "Invalid user ID", nil)
}

func ListUserSessions(ctx context.Context, userID int, currentRootTokenID string) (*UserSessionListResponse, error) {
	dep := dependency.FromContext(ctx)
	store := inventory.NewSessionStore(dep.DBClient())
	records, err := store.ListActiveByUser(ctx, userID, time.Now().Unix())
	if err != nil {
		return nil, serializer.NewError(serializer.CodeDBError, "Failed to list active sessions", err)
	}
	items := make([]SessionDTO, 0, len(records))
	for _, rec := range records {
		items = append(items, buildSessionDTO(rec, dep.HashIDEncoder(), currentRootTokenID, false))
	}
	return &UserSessionListResponse{
		Items:              items,
		CurrentRootTokenID: currentRootTokenID,
	}, nil
}

func RevokeUserSession(ctx context.Context, actor *ent.User, currentRootTokenID, sessionID string) (*RevokeSessionResult, error) {
	dep := dependency.FromContext(ctx)
	if actor == nil || actor.ID <= 0 {
		return nil, serializer.NewError(serializer.CodeCheckLogin, "Login required", nil)
	}
	sid := strings.TrimSpace(sessionID)
	if sid == "" {
		return nil, serializer.NewError(serializer.CodeParamErr, "Invalid session ID", nil)
	}

	store := inventory.NewSessionStore(dep.DBClient())
	rec, err := store.GetByID(ctx, sid)
	if err != nil {
		if errors.Is(err, inventory.ErrSessionNotFound) {
			return nil, serializer.NewError(serializer.CodeNotFound, "Session not found", err)
		}
		return nil, serializer.NewError(serializer.CodeDBError, "Failed to load session", err)
	}
	if rec.UserID != actor.ID {
		return nil, serializer.NewError(serializer.CodeNoPermissionErr, "Cannot revoke another user's session", nil)
	}

	now := time.Now().Unix()
	if err := inventory.RevokeSessionToken(ctx, dep.DBClient(), dep.KV(), rec.RootTokenID, rec.ExpiresAt, now); err != nil {
		return nil, serializer.NewError(serializer.CodeDBError, "Failed to revoke session", err)
	}

	isCurrent := currentRootTokenID != "" && rec.RootTokenID == currentRootTokenID
	uid := actor.ID
	RecordAudit(ctx, audit.Entry{
		ActorUserID: &uid,
		ActorEmail:  actor.Email,
		Category:    "auth",
		Action:      "session.revoked",
		TargetType:  "session",
		TargetID:    rec.ID,
		TargetName:  rec.DeviceLabel,
		Outcome:     auditlog.OutcomeSuccess,
		Details: map[string]any{
			"ip":           rec.IP,
			"login_method": rec.LoginMethod,
			"self_revoke":  isCurrent,
		},
	})

	return &RevokeSessionResult{
		Revoked:   true,
		IsCurrent: isCurrent,
	}, nil
}

func RevokeOtherUserSessions(ctx context.Context, actor *ent.User, currentRootTokenID string) (*RevokeManySessionsResult, error) {
	dep := dependency.FromContext(ctx)
	if actor == nil || actor.ID <= 0 {
		return nil, serializer.NewError(serializer.CodeCheckLogin, "Login required", nil)
	}
	if strings.TrimSpace(currentRootTokenID) == "" {
		return nil, serializer.NewError(serializer.CodeParamErr, "Current session cannot be identified; please sign in again", nil)
	}

	now := time.Now().Unix()
	store := inventory.NewSessionStore(dep.DBClient())
	revoked, err := store.RevokeOthersForUser(ctx, actor.ID, currentRootTokenID, now)
	if err != nil {
		return nil, serializer.NewError(serializer.CodeDBError, "Failed to revoke other sessions", err)
	}

	for _, rec := range revoked {
		if err := inventory.RevokeSessionToken(ctx, nil, dep.KV(), rec.RootTokenID, rec.ExpiresAt, now); err != nil {
			return nil, serializer.NewError(serializer.CodeInternalSetting, "Failed to publish session revocation", err)
		}
	}

	uid := actor.ID
	RecordAudit(ctx, audit.Entry{
		ActorUserID: &uid,
		ActorEmail:  actor.Email,
		Category:    "auth",
		Action:      "session.revoke_others",
		TargetType:  "user",
		TargetID:    hashid.EncodeUserID(dep.HashIDEncoder(), actor.ID),
		TargetName:  actor.Email,
		Outcome:     auditlog.OutcomeSuccess,
		Details: map[string]any{
			"revoked_count": len(revoked),
		},
	})

	return &RevokeManySessionsResult{RevokedCount: len(revoked)}, nil
}

func AdminListSessions(ctx context.Context, input *AdminSessionFilterInput, currentRootTokenID string) (*AdminSessionListResponse, error) {
	dep := dependency.FromContext(ctx)
	var filterUID *int
	if strings.TrimSpace(input.UserIDRaw) != "" {
		uid, err := resolveUserIDParam(input.UserIDRaw, dep.HashIDEncoder())
		if err != nil {
			return nil, err
		}
		filterUID = &uid
	}

	store := inventory.NewSessionStore(dep.DBClient())
	records, pagination, err := store.ListAdmin(ctx, inventory.SessionListFilter{
		UserID:         filterUID,
		Query:          input.Query,
		IP:             input.IP,
		IncludeRevoked: input.IncludeRevoked,
		Page:           input.Page,
		PageSize:       input.PageSize,
		NowUnix:        time.Now().Unix(),
	})
	if err != nil {
		return nil, serializer.NewError(serializer.CodeDBError, "Failed to list sessions", err)
	}

	hasher := dep.HashIDEncoder()
	items := make([]SessionDTO, 0, len(records))
	for _, rec := range records {
		items = append(items, buildSessionDTO(rec, hasher, currentRootTokenID, true))
	}

	return &AdminSessionListResponse{
		Items:      items,
		Pagination: pagination,
	}, nil
}

func AdminRevokeSession(ctx context.Context, adminUser *ent.User, currentRootTokenID, sessionID string) (*RevokeSessionResult, error) {
	dep := dependency.FromContext(ctx)
	sid := strings.TrimSpace(sessionID)
	if sid == "" {
		return nil, serializer.NewError(serializer.CodeParamErr, "Invalid session ID", nil)
	}

	store := inventory.NewSessionStore(dep.DBClient())
	rec, err := store.GetByID(ctx, sid)
	if err != nil {
		if errors.Is(err, inventory.ErrSessionNotFound) {
			return nil, serializer.NewError(serializer.CodeNotFound, "Session not found", err)
		}
		return nil, serializer.NewError(serializer.CodeDBError, "Failed to load session", err)
	}

	now := time.Now().Unix()
	if err := inventory.RevokeSessionToken(ctx, dep.DBClient(), dep.KV(), rec.RootTokenID, rec.ExpiresAt, now); err != nil {
		return nil, serializer.NewError(serializer.CodeDBError, "Failed to revoke session", err)
	}

	if adminUser != nil {
		uid := adminUser.ID
		RecordAudit(ctx, audit.Entry{
			ActorUserID: &uid,
			ActorEmail:  adminUser.Email,
			Category:    "admin",
			Action:      "admin.session_revoked",
			TargetType:  "session",
			TargetID:    rec.ID,
			TargetName:  rec.UserEmail,
			Outcome:     auditlog.OutcomeSuccess,
			Details: map[string]any{
				"target_user_id": rec.UserID,
				"device_label":   rec.DeviceLabel,
				"ip":             rec.IP,
			},
		})
	}

	return &RevokeSessionResult{
		Revoked:   true,
		IsCurrent: currentRootTokenID != "" && rec.RootTokenID == currentRootTokenID,
	}, nil
}

func AdminRevokeUserSessions(ctx context.Context, adminUser *ent.User, targetUIDRaw string) (*RevokeManySessionsResult, error) {
	dep := dependency.FromContext(ctx)
	targetUID, err := resolveUserIDParam(targetUIDRaw, dep.HashIDEncoder())
	if err != nil {
		return nil, err
	}

	if dep.UserClient() != nil {
		if _, uErr := dep.UserClient().GetByID(ctx, targetUID); uErr != nil {
			return nil, serializer.NewError(serializer.CodeUserNotFound, "Target user not found", uErr)
		}
	}

	now := time.Now().Unix()
	store := inventory.NewSessionStore(dep.DBClient())
	revoked, err := store.RevokeAllForUser(ctx, targetUID, now)
	if err != nil {
		return nil, serializer.NewError(serializer.CodeDBError, "Failed to revoke user sessions", err)
	}

	for _, rec := range revoked {
		if err := inventory.RevokeSessionToken(ctx, nil, dep.KV(), rec.RootTokenID, rec.ExpiresAt, now); err != nil {
			return nil, serializer.NewError(serializer.CodeInternalSetting, "Failed to publish session revocation", err)
		}
	}

	if adminUser != nil {
		uid := adminUser.ID
		RecordAudit(ctx, audit.Entry{
			ActorUserID: &uid,
			ActorEmail:  adminUser.Email,
			Category:    "admin",
			Action:      "admin.user_sessions_revoked",
			TargetType:  "user",
			TargetID:    hashid.EncodeUserID(dep.HashIDEncoder(), targetUID),
			Outcome:     auditlog.OutcomeSuccess,
			Details: map[string]any{
				"target_user_id": targetUID,
				"revoked_count":  len(revoked),
			},
		})
	}

	return &RevokeManySessionsResult{RevokedCount: len(revoked)}, nil
}

func AdminGetRiskControl(ctx context.Context) (*AdminRiskControlResponse, error) {
	dep := dependency.FromContext(ctx)
	cfg := riskcontrol.LoadConfig(ctx, dep.SettingClient(), dep.DBClient())

	events := make([]AuditLogDTO, 0)
	if dep.DBClient() != nil {
		if alc := inventory.NewAuditLogClient(dep.DBClient()); alc != nil {
			if list, _, err := alc.List(ctx, &inventory.ListAuditLogArgs{
				Category: "security",
				Page:     1,
				PageSize: 15,
			}); err == nil {
				hasher := dep.HashIDEncoder()
				for _, item := range list {
					events = append(events, buildAuditLogDTO(item, hasher))
				}
			}
		}
	}

	return &AdminRiskControlResponse{
		Config:       cfg,
		RecentEvents: events,
	}, nil
}

func AdminUpdateRiskControl(ctx context.Context, adminUser *ent.User, input riskcontrol.Config) (*riskcontrol.Config, error) {
	dep := dependency.FromContext(ctx)
	saved, err := riskcontrol.SaveConfig(ctx, dep.SettingClient(), dep.DBClient(), input)
	if err != nil {
		return nil, serializer.NewError(serializer.CodeDBError, "Failed to save risk-control configuration", err)
	}

	if adminUser != nil {
		uid := adminUser.ID
		RecordAudit(ctx, audit.Entry{
			ActorUserID: &uid,
			ActorEmail:  adminUser.Email,
			Category:    "admin",
			Action:      "security.risk_control_updated",
			TargetType:  "setting",
			TargetID:    riskcontrol.SettingKeyRiskControl,
			Outcome:     auditlog.OutcomeSuccess,
			Details: map[string]any{
				"hotlink_enabled":       saved.HotlinkEnabled,
				"allow_empty_referer":   saved.AllowEmptyReferer,
				"allowlist_count":       len(saved.RefererAllowlist),
				"denylist_count":        len(saved.RefererDenylist),
				"ua_denylist_count":     len(saved.UADenylist),
				"bulk_download_enabled": saved.BulkDownloadEnabled,
				"bulk_action":           string(saved.BulkAction),
				"bulk_max_downloads":    saved.BulkMaxDownloads,
				"bulk_max_bytes_mb":     saved.BulkMaxBytesMB,
			},
		})
	}

	return &saved, nil
}

func AdminTestRiskControl(ctx context.Context, input *TestRiskControlInput, fallbackHost string) riskcontrol.HotlinkDecision {
	dep := dependency.FromContext(ctx)
	var cfg riskcontrol.Config
	if input.Config != nil {
		cfg = riskcontrol.NormalizeConfig(*input.Config)
	} else {
		cfg = riskcontrol.LoadConfig(ctx, dep.SettingClient(), dep.DBClient())
	}

	siteHost := strings.TrimSpace(input.SiteHost)
	if siteHost == "" && dep != nil && dep.SettingProvider() != nil {
		if su := dep.SettingProvider().SiteURL(ctx); su != nil && su.Host != "" {
			siteHost = su.Host
		}
	}
	if siteHost == "" {
		siteHost = fallbackHost
	}

	return riskcontrol.EvaluateHotlink(cfg, input.Referer, input.UserAgent, siteHost)
}
