package inventory

import (
	"context"
	"fmt"
	"sort"
	"strings"
	"time"

	"entgo.io/ent/dialect/sql"
	"github.com/cloudreve/Cloudreve/v4/ent"
	"github.com/cloudreve/Cloudreve/v4/ent/shareaccesslog"
	"github.com/cloudreve/Cloudreve/v4/pkg/conf"
)

const (
	defaultAnalyticsDays   = 14
	defaultAnalyticsRecent = 50
	maxAnalyticsRecent     = 100
)

type (
	ShareAccessLogClient interface {
		TxOperator
		Record(ctx context.Context, params *RecordShareAccessParams) error
		GetAnalytics(ctx context.Context, shareID, days, recentLimit int) (*ShareAnalytics, error)
	}

	RecordShareAccessParams struct {
		ShareID      int
		EventType    shareaccesslog.EventType
		VisitorIP    string
		UserAgent    string
		ViewerUserID *int
		FileName     string
	}

	ShareDailyTrend struct {
		Date      string `json:"date"`
		Views     int64  `json:"views"`
		Downloads int64  `json:"downloads"`
		Previews  int64  `json:"previews"`
	}

	ShareAnalytics struct {
		TotalViews     int64                 `json:"total_views"`
		TotalDownloads int64                 `json:"total_downloads"`
		TotalPreviews  int64                 `json:"total_previews"`
		TotalBurns     int64                 `json:"total_burns"`
		UniqueIPs      int64                 `json:"unique_ips"`
		DailyTrend     []ShareDailyTrend     `json:"daily_trend"`
		RecentLogs     []*ent.ShareAccessLog `json:"recent_logs"`
	}
)

// NewShareAccessLogClient constructs a ShareAccessLogClient backed by Ent.
func NewShareAccessLogClient(client *ent.Client, dbType conf.DBType) ShareAccessLogClient {
	return &shareAccessLogClient{
		client:      client,
		maxSQLParam: sqlParamLimit(dbType),
	}
}

type shareAccessLogClient struct {
	client      *ent.Client
	maxSQLParam int
}

func (c *shareAccessLogClient) SetClient(newClient *ent.Client) TxOperator {
	return &shareAccessLogClient{client: newClient, maxSQLParam: c.maxSQLParam}
}

func (c *shareAccessLogClient) GetClient() *ent.Client {
	return c.client
}

func (c *shareAccessLogClient) Record(ctx context.Context, params *RecordShareAccessParams) error {
	if params == nil || params.ShareID <= 0 {
		return nil
	}
	if !isValidShareEventType(params.EventType) {
		return fmt.Errorf("invalid share access event type: %q", params.EventType)
	}
	q := c.client.ShareAccessLog.Create().
		SetShareID(params.ShareID).
		SetEventType(params.EventType)
	if ip := trimMaxRunes(strings.TrimSpace(params.VisitorIP), 64); ip != "" {
		q.SetVisitorIP(ip)
	}
	if ua := trimMaxRunes(strings.TrimSpace(params.UserAgent), 255); ua != "" {
		q.SetUserAgent(ua)
	}
	if params.ViewerUserID != nil && *params.ViewerUserID > 0 {
		q.SetViewerUserID(*params.ViewerUserID)
	}
	if fn := trimMaxRunes(strings.TrimSpace(params.FileName), 255); fn != "" {
		q.SetFileName(fn)
	}
	return q.Exec(ctx)
}

func (c *shareAccessLogClient) GetAnalytics(ctx context.Context, shareID, days, recentLimit int) (*ShareAnalytics, error) {
	if days <= 0 || days > 90 {
		days = defaultAnalyticsDays
	}
	if recentLimit <= 0 {
		recentLimit = defaultAnalyticsRecent
	}
	if recentLimit > maxAnalyticsRecent {
		recentLimit = maxAnalyticsRecent
	}

	logs, err := c.client.ShareAccessLog.Query().
		Where(shareaccesslog.ShareID(shareID)).
		Order(shareaccesslog.ByCreatedAt(sql.OrderDesc()), shareaccesslog.ByID(sql.OrderDesc())).
		All(ctx)
	if err != nil {
		return nil, err
	}

	now := time.Now().UTC()
	startDay := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, time.UTC).AddDate(0, 0, -(days - 1))

	trendByDay := make(map[string]*ShareDailyTrend, days)
	trendKeys := make([]string, 0, days)
	for i := 0; i < days; i++ {
		d := startDay.AddDate(0, 0, i).Format("2006-01-02")
		trendByDay[d] = &ShareDailyTrend{Date: d}
		trendKeys = append(trendKeys, d)
	}

	out := &ShareAnalytics{
		RecentLogs: make([]*ent.ShareAccessLog, 0, min(len(logs), recentLimit)),
	}
	uniqueIPs := make(map[string]struct{})
	for i, item := range logs {
		if i < recentLimit {
			out.RecentLogs = append(out.RecentLogs, item)
		}
		if item.VisitorIP != "" {
			uniqueIPs[item.VisitorIP] = struct{}{}
		}
		switch item.EventType {
		case shareaccesslog.EventTypeView:
			out.TotalViews++
		case shareaccesslog.EventTypeDownload:
			out.TotalDownloads++
		case shareaccesslog.EventTypePreview:
			out.TotalPreviews++
		case shareaccesslog.EventTypeBurn:
			out.TotalBurns++
		}
		dayKey := item.CreatedAt.UTC().Format("2006-01-02")
		if bucket, ok := trendByDay[dayKey]; ok {
			switch item.EventType {
			case shareaccesslog.EventTypeView:
				bucket.Views++
			case shareaccesslog.EventTypeDownload:
				bucket.Downloads++
			case shareaccesslog.EventTypePreview:
				bucket.Previews++
			}
		}
	}
	out.UniqueIPs = int64(len(uniqueIPs))
	sort.Strings(trendKeys)
	out.DailyTrend = make([]ShareDailyTrend, 0, len(trendKeys))
	for _, k := range trendKeys {
		out.DailyTrend = append(out.DailyTrend, *trendByDay[k])
	}
	return out, nil
}

func isValidShareEventType(et shareaccesslog.EventType) bool {
	switch et {
	case shareaccesslog.EventTypeView,
		shareaccesslog.EventTypeDownload,
		shareaccesslog.EventTypePreview,
		shareaccesslog.EventTypeBurn:
		return true
	default:
		return false
	}
}

func trimMaxRunes(s string, maxLen int) string {
	r := []rune(s)
	if len(r) <= maxLen {
		return s
	}
	return string(r[:maxLen])
}
