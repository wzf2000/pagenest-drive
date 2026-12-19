package ext

import (
	"context"
	"time"

	"github.com/wzf2000/pagenest-drive/application/dependency"
	"github.com/wzf2000/pagenest-drive/ent"
	"github.com/wzf2000/pagenest-drive/inventory"
	"github.com/wzf2000/pagenest-drive/inventory/types"
	"github.com/wzf2000/pagenest-drive/pkg/hashid"
	"github.com/wzf2000/pagenest-drive/pkg/pat"
	"github.com/wzf2000/pagenest-drive/pkg/serializer"
	"github.com/wzf2000/pagenest-drive/service/explorer"
	"github.com/gin-gonic/gin"
)

type (
	ShareAccessLogItemDTO struct {
		ID        string    `json:"id"`
		EventType string    `json:"event_type"`
		VisitorIP string    `json:"visitor_ip,omitempty"`
		UserAgent string    `json:"user_agent,omitempty"`
		FileName  string    `json:"file_name,omitempty"`
		CreatedAt time.Time `json:"created_at"`
	}

	ShareAnalyticsResponse struct {
		ShareID         string                    `json:"share_id"`
		TotalViews      int64                     `json:"total_views"`
		TotalDownloads  int64                     `json:"total_downloads"`
		TotalPreviews   int64                     `json:"total_previews"`
		TotalBurns      int64                     `json:"total_burns"`
		UniqueIPs       int64                     `json:"unique_ips"`
		DailyTrend      []inventory.ShareDailyTrend `json:"daily_trend"`
		RecentLogs      []ShareAccessLogItemDTO   `json:"recent_logs"`
		RemainDownloads *int                      `json:"remain_downloads,omitempty"`
		Downloads       int                       `json:"downloads"`
		Views           int                       `json:"views"`
		Expired         bool                      `json:"expired"`
	}

	PublicShareDeliveryResponse struct {
		*explorer.ShareDeliveryPublicDTO
		Unlocked  bool   `json:"unlocked"`
		Expired   bool   `json:"expired"`
		ShareName string `json:"share_name,omitempty"`
	}
)

func resolveAuthorizedManageShare(ctx context.Context, dep dependency.Dep, u *ent.User, rawShareID string) (*ent.Share, bool, error) {
	if u == nil || inventory.IsAnonymousUser(u) {
		return nil, false, serializer.NewError(serializer.CodeCheckLogin, "Login required", nil)
	}
	shareID, err := dep.HashIDEncoder().Decode(rawShareID, hashid.ShareID)
	if err != nil {
		return nil, false, serializer.NewError(serializer.CodeNotFound, "Share not found", err)
	}

	loadCtx := context.WithValue(ctx, inventory.LoadShareUser{}, true)
	loadCtx = context.WithValue(loadCtx, inventory.LoadShareFile{}, true)
	s, err := dep.ShareClient().GetByID(loadCtx, shareID)
	if err != nil {
		if ent.IsNotFound(err) {
			return nil, false, serializer.NewError(serializer.CodeNotFound, "Share not found", err)
		}
		return nil, false, serializer.NewError(serializer.CodeDBError, "Failed to load share", err)
	}

	if ac := pat.FromContext(ctx); ac != nil && ac.PathPrefix != "/" {
		return nil, false, serializer.NewError(serializer.CodeNoPermissionErr, "Path-scoped personal access tokens cannot manage shares directly", nil)
	}
	isAdmin := pat.FromContext(ctx) == nil && u.Edges.Group != nil && u.Edges.Group.Permissions.Enabled(int(types.GroupPermissionIsAdmin))
	isOwner := s.Edges.User != nil && s.Edges.User.ID == u.ID
	if !isOwner && !isAdmin {
		return nil, false, serializer.NewError(serializer.CodeNoPermissionErr, "Permission denied", nil)
	}
	return s, isAdmin, nil
}

// GetShareDelivery returns owner/admin editable delivery settings for a share.
func GetShareDelivery(ctx context.Context, rawShareID string) (*explorer.ShareDeliveryDTO, error) {
	dep := dependency.FromContext(ctx)
	u := inventory.UserFromContext(ctx)
	s, _, err := resolveAuthorizedManageShare(ctx, dep, u, rawShareID)
	if err != nil {
		return nil, err
	}
	return explorer.BuildShareDeliveryDTO(s), nil
}

// UpdateShareDelivery updates delivery settings for a share (owner or admin only).
func UpdateShareDelivery(ctx context.Context, rawShareID string, input *explorer.ShareDeliveryConfigInput) (*explorer.ShareDeliveryDTO, error) {
	if input == nil {
		return nil, serializer.NewError(serializer.CodeParamErr, "Invalid delivery configuration", nil)
	}
	if err := explorer.ValidateShareDeliveryMode(input.DeliveryMode); err != nil {
		return nil, serializer.NewError(serializer.CodeParamErr, "Invalid delivery mode", err)
	}

	dep := dependency.FromContext(ctx)
	u := inventory.UserFromContext(ctx)
	s, isAdmin, err := resolveAuthorizedManageShare(ctx, dep, u, rawShareID)
	if err != nil {
		return nil, err
	}

	updated, err := dep.ShareClient().UpdateDeliveryProps(ctx, s.ID, u.ID, isAdmin, inventory.UpdateShareDeliveryParams{
		DeliveryMode:        explorer.NormalizeShareDeliveryMode(input.DeliveryMode),
		WatermarkEnabled:    input.WatermarkEnabled,
		WatermarkText:       input.WatermarkText,
		BurnAfterReading:    input.BurnAfterReading,
		NotifyOnDownload:    input.NotifyOnDownload,
		AllowReviewComments: input.AllowReviewComments,
		AllowPicks:          input.AllowPicks,
	})
	if err != nil {
		return nil, serializer.NewError(serializer.CodeDBError, "Failed to update share delivery settings", err)
	}
	return explorer.BuildShareDeliveryDTO(updated), nil
}

// GetShareAnalytics aggregates view/download/preview/burn logs for a share (owner or admin only).
func GetShareAnalytics(ctx context.Context, rawShareID string, days int, recentLimit int) (*ShareAnalyticsResponse, error) {
	dep := dependency.FromContext(ctx)
	u := inventory.UserFromContext(ctx)
	s, _, err := resolveAuthorizedManageShare(ctx, dep, u, rawShareID)
	if err != nil {
		return nil, err
	}

	analytics, err := dep.ShareAccessLogClient().GetAnalytics(ctx, s.ID, days, recentLimit)
	if err != nil {
		return nil, serializer.NewError(serializer.CodeDBError, "Failed to query share analytics", err)
	}

	hasher := dep.HashIDEncoder()
	recentDTOs := make([]ShareAccessLogItemDTO, 0, len(analytics.RecentLogs))
	for _, entry := range analytics.RecentLogs {
		recentDTOs = append(recentDTOs, ShareAccessLogItemDTO{
			ID:        hashid.EncodeShareAccessLogID(hasher, entry.ID),
			EventType: string(entry.EventType),
			VisitorIP: entry.VisitorIP,
			UserAgent: entry.UserAgent,
			FileName:  entry.FileName,
			CreatedAt: entry.CreatedAt,
		})
	}

	return &ShareAnalyticsResponse{
		ShareID:         hashid.EncodeShareID(hasher, s.ID),
		TotalViews:      analytics.TotalViews,
		TotalDownloads:  analytics.TotalDownloads,
		TotalPreviews:   analytics.TotalPreviews,
		TotalBurns:      analytics.TotalBurns,
		UniqueIPs:       analytics.UniqueIPs,
		DailyTrend:      analytics.DailyTrend,
		RecentLogs:      recentDTOs,
		RemainDownloads: s.RemainDownloads,
		Downloads:       s.Downloads,
		Views:           s.Views,
		Expired:         inventory.IsShareExpired(s) != nil,
	}, nil
}

// GetPublicShareDelivery returns safe public delivery flags and rendered watermark for visitors.
func GetPublicShareDelivery(c *gin.Context, rawShareID, password string) (*PublicShareDeliveryResponse, error) {
	dep := dependency.FromContext(c)
	u := inventory.UserFromContext(c)
	if u == nil {
		u = &ent.User{}
	}
	shareClient := dep.ShareClient()

	shareID, err := dep.HashIDEncoder().Decode(rawShareID, hashid.ShareID)
	if err != nil {
		return nil, serializer.NewError(serializer.CodeNotFound, "Share not found", err)
	}

	loadCtx := context.WithValue(c.Request.Context(), inventory.LoadShareUser{}, true)
	loadCtx = context.WithValue(loadCtx, inventory.LoadShareFile{}, true)
	s, err := shareClient.GetByID(loadCtx, shareID)
	if err != nil {
		return nil, serializer.NewError(serializer.CodeNotFound, "Share not found", err)
	}

	if err := inventory.IsValidShare(s); err != nil {
		return nil, serializer.NewError(serializer.CodeNotFound, "Share link expired", err)
	}
	if err := inventory.CheckEXTShareAccess(loadCtx, shareClient.GetClient(), s, u); err != nil {
		return nil, serializer.NewError(serializer.CodeNotFound, "Share not found", err)
	}

	isOwner := !inventory.IsAnonymousUser(u) && s.Edges.User != nil && s.Edges.User.ID == u.ID
	unlocked := s.Password == "" || password == s.Password || isOwner
	if !unlocked {
		return &PublicShareDeliveryResponse{
			ShareDeliveryPublicDTO: &explorer.ShareDeliveryPublicDTO{
				DeliveryMode: types.ShareDeliveryModeDefault,
			},
			Unlocked: false,
			Expired:  false,
		}, nil
	}

	shareName := ""
	if s.Edges.File != nil {
		shareName = s.Edges.File.Name
	}
	return &PublicShareDeliveryResponse{
		ShareDeliveryPublicDTO: explorer.BuildShareDeliveryPublicDTO(s, rawShareID, u, c.ClientIP()),
		Unlocked:               true,
		Expired:                false,
		ShareName:              shareName,
	}, nil
}
