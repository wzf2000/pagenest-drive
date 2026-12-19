package webhook

import (
	"context"
	"fmt"
	"time"

	"github.com/wzf2000/pagenest-drive/ent"
	"github.com/wzf2000/pagenest-drive/inventory"
	"github.com/wzf2000/pagenest-drive/pkg/cache"
)

const quotaWarningThresholdPercent = 85

// QuotaWarningCooldown prevents spamming quota.warning on every uploaded file.
const quotaWarningCooldownSeconds = 3600

// EmitUploadCompleted dispatches an upload.completed webhook event.
func EmitUploadCompleted(ctx context.Context, d Dispatcher, owner *ent.User, fileName string, fileSize int64, fileHashID string, source string) {
	if d == nil {
		return
	}
	data := map[string]any{
		"file_id":   fileHashID,
		"file_name": fileName,
		"size":      fileSize,
		"source":    source,
	}
	if owner != nil {
		data["user_nick"] = owner.Nick
		data["user_email"] = owner.Email
	}
	d.Emit(ctx, inventory.WebhookEventUploadCompleted, data)
}

// EmitFileRequestSubmitted dispatches a file_request.submitted webhook event.
func EmitFileRequestSubmitted(ctx context.Context, d Dispatcher, fr *ent.FileRequest, sub *ent.FileRequestSubmission) {
	if d == nil || fr == nil || sub == nil {
		return
	}
	d.Emit(ctx, inventory.WebhookEventFileRequestSubmitted, map[string]any{
		"file_request_token": fr.Token,
		"title":              fr.Title,
		"file_name":          sub.FileName,
		"file_size":          sub.FileSize,
		"submitter_name":     sub.SubmitterName,
		"submitter_note":     sub.SubmitterNote,
		"target_subpath":     sub.TargetSubpath,
		"submitted_count":    fr.SubmittedCount + 1,
	})
}

// EmitShareDownloaded dispatches a share.downloaded webhook event.
func EmitShareDownloaded(ctx context.Context, d Dispatcher, shareHashID string, downloader *ent.User, downloadType string, fileNames []string) {
	if d == nil {
		return
	}
	data := map[string]any{
		"share_id":      shareHashID,
		"download_type": downloadType,
		"files":         fileNames,
	}
	if downloader != nil && !inventory.IsAnonymousUser(downloader) {
		data["downloader_nick"] = downloader.Nick
	} else {
		data["downloader_nick"] = "anonymous"
	}
	d.Emit(ctx, inventory.WebhookEventShareDownloaded, data)
}

// EmitShareCommented dispatches a share.commented webhook event when a visitor leaves a review comment on a share.
func EmitShareCommented(ctx context.Context, d Dispatcher, shareHashID, shareName, fileName, guestName, commentID, bodyPreview string) {
	if d == nil {
		return
	}
	d.Emit(ctx, inventory.WebhookEventShareCommented, map[string]any{
		"share_id":     shareHashID,
		"share_name":   shareName,
		"file_name":    fileName,
		"guest_name":   guestName,
		"comment_id":   commentID,
		"body_preview": bodyPreview,
	})
}

// MaybeEmitQuotaWarning emits quota.warning when used/total >= 85% with optional KV cooldown deduplication.
func MaybeEmitQuotaWarning(ctx context.Context, d Dispatcher, kv cache.Driver, owner *ent.User, used, total int64) {
	if d == nil || owner == nil || total <= 0 {
		return
	}
	if used*100 < total*quotaWarningThresholdPercent {
		return
	}
	if kv != nil {
		key := fmt.Sprintf("webhook_quota_warn_%d", owner.ID)
		if _, exists := kv.Get(key); exists {
			return
		}
		_ = kv.Set(key, time.Now().Unix(), quotaWarningCooldownSeconds)
	}
	percent := float64(used) * 100.0 / float64(total)
	d.Emit(ctx, inventory.WebhookEventQuotaWarning, map[string]any{
		"user_id":      owner.ID,
		"user_nick":    owner.Nick,
		"used_bytes":   used,
		"total_bytes":  total,
		"used_percent": percent,
	})
}

// CheckQuotaWarningForUser reloads the target user's persisted storage & group quota
// before evaluating MaybeEmitQuotaWarning, avoiding stale pre-upload snapshots.
func CheckQuotaWarningForUser(ctx context.Context, d Dispatcher, kv cache.Driver, uc inventory.UserClient, userID int) {
	if d == nil || uc == nil || userID <= 0 {
		return
	}
	freshUser, err := uc.GetByID(context.WithValue(ctx, inventory.LoadUserGroup{}, true), userID)
	if err != nil || freshUser == nil || freshUser.Edges.Group == nil {
		return
	}
	MaybeEmitQuotaWarning(ctx, d, kv, freshUser, freshUser.Storage, freshUser.Edges.Group.MaxStorage)
}

// EmitSecurityDownloadAnomaly dispatches a security.download_anomaly webhook event.
func EmitSecurityDownloadAnomaly(
	ctx context.Context,
	d Dispatcher,
	actor string,
	ip string,
	userAgent string,
	target string,
	windowCount int,
	windowBytes int64,
	action string,
	trigger string,
) {
	if d == nil {
		return
	}
	d.Emit(ctx, inventory.WebhookEventSecurityDownloadAnomaly, map[string]any{
		"actor":        actor,
		"ip":           ip,
		"user_agent":   userAgent,
		"target":       target,
		"window_count": windowCount,
		"window_bytes": windowBytes,
		"action":       action,
		"trigger":      trigger,
	})
}
