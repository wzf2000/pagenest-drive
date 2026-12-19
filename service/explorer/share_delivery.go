package explorer

import (
	"context"
	"fmt"
	"html"
	"net/url"
	"strings"
	"time"

	"github.com/wzf2000/pagenest-drive/application/constants"
	"github.com/wzf2000/pagenest-drive/application/dependency"
	"github.com/wzf2000/pagenest-drive/ent"
	"github.com/wzf2000/pagenest-drive/ent/shareaccesslog"
	"github.com/wzf2000/pagenest-drive/inventory"
	"github.com/wzf2000/pagenest-drive/inventory/types"
	"github.com/wzf2000/pagenest-drive/pkg/cluster/routes"
	"github.com/wzf2000/pagenest-drive/pkg/filemanager/fs"
	"github.com/wzf2000/pagenest-drive/pkg/hashid"
	"github.com/wzf2000/pagenest-drive/pkg/serializer"
	"github.com/wzf2000/pagenest-drive/pkg/webhook"
	"github.com/gin-gonic/gin"
)

const defaultWatermarkTemplate = "{viewer} · {ip} · {date}"

type (
	// ShareDeliveryDTO represents full owner-manageable delivery settings for a share.
	ShareDeliveryDTO struct {
		DeliveryMode        string `json:"delivery_mode"`
		WatermarkEnabled    bool   `json:"watermark_enabled"`
		WatermarkText       string `json:"watermark_text"`
		BurnAfterReading    bool   `json:"burn_after_reading"`
		NotifyOnDownload    bool   `json:"notify_on_download"`
		AllowReviewComments bool   `json:"allow_review_comments"`
		AllowPicks          bool   `json:"allow_picks"`
	}

	// ShareDeliveryPublicDTO exposes non-sensitive delivery flags and rendered watermark to share visitors.
	ShareDeliveryPublicDTO struct {
		DeliveryMode        string `json:"delivery_mode"`
		WatermarkEnabled    bool   `json:"watermark_enabled"`
		RenderedWatermark   string `json:"rendered_watermark,omitempty"`
		BurnAfterReading    bool   `json:"burn_after_reading"`
		AllowReviewComments bool   `json:"allow_review_comments"`
		AllowPicks          bool   `json:"allow_picks"`
	}

	// ShareDeliveryConfigInput binds Share Delivery V2 configuration payloads.
	ShareDeliveryConfigInput struct {
		DeliveryMode        string `json:"delivery_mode"`
		WatermarkEnabled    bool   `json:"watermark_enabled"`
		WatermarkText       string `json:"watermark_text" binding:"max=255"`
		BurnAfterReading    bool   `json:"burn_after_reading"`
		NotifyOnDownload    bool   `json:"notify_on_download"`
		AllowReviewComments bool   `json:"allow_review_comments"`
		AllowPicks          bool   `json:"allow_picks"`
	}
)

// NormalizeShareDeliveryMode canonicalizes unsupported or empty delivery modes to "default".
func NormalizeShareDeliveryMode(mode string) string {
	switch strings.ToLower(strings.TrimSpace(mode)) {
	case types.ShareDeliveryModeGallery:
		return types.ShareDeliveryModeGallery
	case types.ShareDeliveryModeReading:
		return types.ShareDeliveryModeReading
	default:
		return types.ShareDeliveryModeDefault
	}
}

// ValidateShareDeliveryMode checks whether a user-supplied delivery mode is valid.
func ValidateShareDeliveryMode(mode string) error {
	switch strings.ToLower(strings.TrimSpace(mode)) {
	case "", types.ShareDeliveryModeDefault, types.ShareDeliveryModeGallery, types.ShareDeliveryModeReading:
		return nil
	default:
		return fmt.Errorf("invalid delivery mode %q", mode)
	}
}

// BuildShareDeliveryDTO builds owner-visible delivery configuration from Share Props.
func BuildShareDeliveryDTO(s *ent.Share) *ShareDeliveryDTO {
	if s == nil || s.Props == nil {
		return &ShareDeliveryDTO{DeliveryMode: types.ShareDeliveryModeDefault}
	}
	return &ShareDeliveryDTO{
		DeliveryMode:        NormalizeShareDeliveryMode(s.Props.DeliveryMode),
		WatermarkEnabled:    s.Props.WatermarkEnabled,
		WatermarkText:       s.Props.WatermarkText,
		BurnAfterReading:    s.Props.BurnAfterReading,
		NotifyOnDownload:    s.Props.NotifyOnDownload,
		AllowReviewComments: s.Props.AllowReviewComments,
		AllowPicks:          s.Props.AllowPicks,
	}
}

// BuildShareDeliveryPublicDTO builds safe visitor-facing delivery context without leaking raw templates or notification flags.
func BuildShareDeliveryPublicDTO(s *ent.Share, shareHashID string, viewer *ent.User, clientIP string) *ShareDeliveryPublicDTO {
	if s == nil || s.Props == nil {
		return &ShareDeliveryPublicDTO{DeliveryMode: types.ShareDeliveryModeDefault}
	}
	out := &ShareDeliveryPublicDTO{
		DeliveryMode:        NormalizeShareDeliveryMode(s.Props.DeliveryMode),
		WatermarkEnabled:    s.Props.WatermarkEnabled,
		BurnAfterReading:    s.Props.BurnAfterReading,
		AllowReviewComments: s.Props.AllowReviewComments,
		AllowPicks:          s.Props.AllowPicks,
	}
	if out.WatermarkEnabled {
		out.RenderedWatermark = RenderWatermarkText(s.Props.WatermarkText, shareHashID, viewer, clientIP, time.Now().UTC())
	}
	return out
}

// RenderWatermarkText expands supported template tokens for dynamic watermarks.
func RenderWatermarkText(templateStr, shareHashID string, viewer *ent.User, clientIP string, now time.Time) string {
	tmpl := strings.TrimSpace(templateStr)
	if tmpl == "" {
		tmpl = defaultWatermarkTemplate
	}

	viewerLabel := "Guest"
	viewerEmail := "guest"
	if viewer != nil && !inventory.IsAnonymousUser(viewer) {
		if strings.TrimSpace(viewer.Nick) != "" {
			viewerLabel = strings.TrimSpace(viewer.Nick)
		} else if strings.TrimSpace(viewer.Email) != "" {
			viewerLabel = strings.TrimSpace(viewer.Email)
		}
		if strings.TrimSpace(viewer.Email) != "" {
			viewerEmail = strings.TrimSpace(viewer.Email)
		}
	}

	ipLabel := strings.TrimSpace(clientIP)
	if ipLabel == "" {
		ipLabel = "visitor"
	}
	if now.IsZero() {
		now = time.Now().UTC()
	}

	replacer := strings.NewReplacer(
		"{viewer}", viewerLabel,
		"{user}", viewerLabel,
		"{email}", viewerEmail,
		"{ip}", ipLabel,
		"{date}", now.UTC().Format("2006-01-02"),
		"{datetime}", now.UTC().Format("2006-01-02 15:04 UTC"),
		"{share_id}", shareHashID,
	)
	rendered := strings.TrimSpace(replacer.Replace(tmpl))
	if rendered == "" {
		return viewerLabel
	}
	return rendered
}

// RecordShareAccessEvent writes a single share_access_logs record without failing user flows.
func RecordShareAccessEvent(
	ctx context.Context,
	dep dependency.Dep,
	shareID int,
	eventType shareaccesslog.EventType,
	clientIP string,
	userAgent string,
	viewer *ent.User,
	fileName string,
) {
	if dep == nil || shareID <= 0 {
		return
	}
	logClient := dep.ShareAccessLogClient()
	if logClient == nil {
		return
	}
	var viewerID *int
	if viewer != nil && !inventory.IsAnonymousUser(viewer) && viewer.ID > 0 {
		id := viewer.ID
		viewerID = &id
	}
	if err := logClient.Record(ctx, &inventory.RecordShareAccessParams{
		ShareID:      shareID,
		EventType:    eventType,
		VisitorIP:    clientIP,
		UserAgent:    userAgent,
		ViewerUserID: viewerID,
		FileName:     fileName,
	}); err != nil && dep.Logger() != nil {
		dep.Logger().Warning("Failed to record share access event %q for share %d: %s", eventType, shareID, err)
	}
}

// HandleShareURITelemetryAndNotify records download/preview/burn logs and sends download notifications for share URIs.
func HandleShareURITelemetryAndNotify(
	c *gin.Context,
	dep dependency.Dep,
	requester *ent.User,
	uris []*fs.URI,
	downloadType string,
	isDownload bool,
	preloadedShares map[string]*ent.Share,
) {
	if dep == nil || len(uris) == 0 {
		return
	}
	byShare := make(map[string][]string)
	shareOrder := make([]string, 0, len(uris))
	for _, u := range uris {
		if u == nil || u.FileSystem() != constants.FileSystemShare {
			continue
		}
		sid := u.ID("")
		if sid == "" {
			continue
		}
		if _, seen := byShare[sid]; !seen {
			shareOrder = append(shareOrder, sid)
		}
		name := u.Name()
		if name == "" {
			name = sid
		}
		byShare[sid] = append(byShare[sid], name)
	}
	if len(shareOrder) == 0 {
		return
	}

	reqCtx := context.Background()
	clientIP := ""
	userAgent := ""
	if c != nil && c.Request != nil {
		reqCtx = c.Request.Context()
		clientIP = c.ClientIP()
		userAgent = c.Request.UserAgent()
	}

	shareClient := dep.ShareClient()
	hasher := dep.HashIDEncoder()
	for _, sid := range shareOrder {
		names := byShare[sid]
		fileLabel := strings.Join(names, ", ")

		var shareObj *ent.Share
		if preloadedShares != nil {
			shareObj = preloadedShares[sid]
		}
		if shareObj == nil && shareClient != nil && hasher != nil {
			if decodedID, err := hasher.Decode(sid, hashid.ShareID); err == nil {
				loadCtx := context.WithValue(reqCtx, inventory.LoadShareUser{}, true)
				loadCtx = context.WithValue(loadCtx, inventory.LoadShareFile{}, true)
				if loaded, err := shareClient.GetByID(loadCtx, decodedID); err == nil {
					shareObj = loaded
				}
			}
		}

		if shareObj != nil {
			if !isDownload {
				RecordShareAccessEvent(reqCtx, dep, shareObj.ID, shareaccesslog.EventTypePreview, clientIP, userAgent, requester, fileLabel)
				continue
			}
			RecordShareAccessEvent(reqCtx, dep, shareObj.ID, shareaccesslog.EventTypeDownload, clientIP, userAgent, requester, fileLabel)
			if shareObj.Props != nil && shareObj.Props.BurnAfterReading {
				RecordShareAccessEvent(reqCtx, dep, shareObj.ID, shareaccesslog.EventTypeBurn, clientIP, userAgent, requester, fileLabel)
			}
		}

		if isDownload {
			NotifyShareDownload(reqCtx, dep, sid, shareObj, requester, downloadType, names)
		}
	}
}

// ConsumeArchiveShareAccess enforces single-use burn-after-reading and share allowance before archive streaming begins.
func ConsumeArchiveShareAccess(c *gin.Context, dep dependency.Dep, requester *ent.User, uris []*fs.URI) (map[string]*ent.Share, error) {
	result := make(map[string]*ent.Share)
	if dep == nil || len(uris) == 0 {
		return result, nil
	}

	reqCtx := c.Request.Context()
	shareClient := dep.ShareClient()
	hasher := dep.HashIDEncoder()

	seen := make(map[string]struct{})
	for _, u := range uris {
		if u == nil || u.FileSystem() != constants.FileSystemShare {
			continue
		}
		sid := u.ID("")
		if sid == "" {
			continue
		}
		if _, ok := seen[sid]; ok {
			continue
		}
		seen[sid] = struct{}{}

		decodedID, err := hasher.Decode(sid, hashid.ShareID)
		if err != nil {
			return nil, serializer.NewError(serializer.CodeNotFound, "Share not found", err)
		}
		loadCtx := context.WithValue(reqCtx, inventory.LoadShareUser{}, true)
		loadCtx = context.WithValue(loadCtx, inventory.LoadShareFile{}, true)
		shareObj, err := shareClient.GetByID(loadCtx, decodedID)
		if err != nil {
			return nil, serializer.NewError(serializer.CodeNotFound, "Share not found", err)
		}
		if err := inventory.IsValidShare(shareObj); err != nil {
			return nil, serializer.NewError(serializer.CodeNotFound, "Share link expired", err)
		}
		if err := inventory.CheckEXTShareAccess(reqCtx, shareClient.GetClient(), shareObj, requester); err != nil {
			return nil, serializer.NewError(serializer.CodeNotFound, "Share not found", err)
		}
		if shareObj.Password != "" {
			isOwner := requester != nil && shareObj.Edges.User != nil && requester.ID == shareObj.Edges.User.ID
			if !isOwner && u.Password() != shareObj.Password {
				return nil, serializer.NewError(serializer.CodeNoPermissionErr, "Share password required", nil)
			}
		}

		if shareObj.Props != nil && shareObj.Props.BurnAfterReading {
			if err := shareClient.ConsumeBurnDownload(reqCtx, shareObj); err != nil {
				return nil, serializer.NewError(serializer.CodeNotFound, "Share link expired", err)
			}
		} else if shareObj.Edges.File != nil && shareObj.Edges.File.Type == int(types.FileTypeFile) {
			if err := shareClient.Downloaded(reqCtx, shareObj); err != nil {
				return nil, serializer.NewError(serializer.CodeNotFound, "Share link expired", err)
			}
		}

		result[sid] = shareObj
	}
	return result, nil
}

// NotifyShareDownload emits webhooks and optionally sends SMTP download notification to the share owner.
func NotifyShareDownload(
	ctx context.Context,
	dep dependency.Dep,
	shareHashID string,
	shareObj *ent.Share,
	downloader *ent.User,
	downloadType string,
	fileNames []string,
) {
	if dep == nil {
		return
	}
	if dispatcher := dep.WebhookDispatcher(); dispatcher != nil {
		webhook.EmitShareDownloaded(ctx, dispatcher, shareHashID, downloader, downloadType, fileNames)
	}
	if shareObj == nil || shareObj.Props == nil || !shareObj.Props.NotifyOnDownload {
		return
	}
	owner := shareObj.Edges.User
	if owner == nil || strings.TrimSpace(owner.Email) == "" {
		return
	}
	if !canSendShareDownloadEmail(ctx, dep) {
		return
	}

	mailer := dep.EmailClient(ctx)
	if mailer == nil {
		return
	}

	shareName := shareHashID
	if shareObj.Edges.File != nil && strings.TrimSpace(shareObj.Edges.File.Name) != "" {
		shareName = shareObj.Edges.File.Name
	}
	actorLabel := "Guest"
	if downloader != nil && !inventory.IsAnonymousUser(downloader) {
		if strings.TrimSpace(downloader.Nick) != "" {
			actorLabel = downloader.Nick
		} else if strings.TrimSpace(downloader.Email) != "" {
			actorLabel = downloader.Email
		}
	}

	var shareURL string
	if settings := dep.SettingProvider(); settings != nil {
		var base *url.URL
		func() {
			defer func() { _ = recover() }()
			base = settings.SiteURL(ctx)
		}()
		if base != nil {
			shareURL = routes.MasterShareUrl(base, shareHashID, shareObj.Password).String()
		}
	}

	subject := fmt.Sprintf("[PageNest] Share downloaded: %s", shareName)
	body := fmt.Sprintf(
		"<p>Your shared item <strong>%s</strong> (%s) was downloaded by <strong>%s</strong> (%s).</p><p>Files: %s</p>",
		html.EscapeString(shareName),
		html.EscapeString(shareHashID),
		html.EscapeString(actorLabel),
		html.EscapeString(downloadType),
		html.EscapeString(strings.Join(fileNames, ", ")),
	)
	if shareURL != "" {
		body += fmt.Sprintf(`<p><a href="%s">Open share</a></p>`, html.EscapeString(shareURL))
	}

	if err := mailer.Send(ctx, owner.Email, subject, body); err != nil && dep.Logger() != nil {
		dep.Logger().Warning("Failed to send share download email for share %s: %s", shareHashID, err)
	}
}

func canSendShareDownloadEmail(ctx context.Context, dep dependency.Dep) bool {
	if dep == nil {
		return false
	}
	if sc := dep.SettingClient(); sc != nil {
		if val, err := sc.Get(ctx, "smtpHost"); err == nil && strings.TrimSpace(val) != "" {
			return true
		}
	}
	provider := dep.SettingProvider()
	if provider == nil {
		return false
	}
	var host string
	func() {
		defer func() { _ = recover() }()
		if cfg := provider.SMTP(ctx); cfg != nil {
			host = strings.TrimSpace(cfg.Host)
		}
	}()
	return host != ""
}
