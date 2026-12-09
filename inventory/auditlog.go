package inventory

import (
	"context"
	"strings"
	"time"

	"entgo.io/ent/dialect/sql"
	"github.com/cloudreve/Cloudreve/v4/ent"
	"github.com/cloudreve/Cloudreve/v4/ent/auditlog"
)

type (
	AuditLogClient interface {
		TxOperator
		Create(ctx context.Context, params *CreateAuditLogParams) (*ent.AuditLog, error)
		List(ctx context.Context, args *ListAuditLogArgs) ([]*ent.AuditLog, *PaginationResults, error)
		ListBatchForExport(ctx context.Context, args *ListAuditLogArgs, beforeID int, limit int) ([]*ent.AuditLog, error)
		CountAll(ctx context.Context) (int, error)
	}

	CreateAuditLogParams struct {
		ActorUserID   *int
		ActorEmail    string
		Action        string
		Category      string
		TargetType    string
		TargetID      string
		TargetName    string
		Outcome       auditlog.Outcome
		IPAddress     string
		UserAgent     string
		CorrelationID string
		Details       map[string]any
	}

	ListAuditLogArgs struct {
		Query       string
		Category    string
		Action      string
		Outcome     string
		ActorUserID *int
		From        *time.Time
		To          *time.Time
		Page        int
		PageSize    int
	}
)

func NewAuditLogClient(client *ent.Client) AuditLogClient {
	return &auditLogClient{client: client}
}

type auditLogClient struct {
	client *ent.Client
}

func (c *auditLogClient) SetClient(newClient *ent.Client) TxOperator {
	return &auditLogClient{client: newClient}
}

func (c *auditLogClient) GetClient() *ent.Client {
	return c.client
}

func truncateAuditStr(s string, maxLen int) string {
	s = strings.TrimSpace(s)
	if maxLen > 0 && len(s) > maxLen {
		return s[:maxLen]
	}
	return s
}

func (c *auditLogClient) Create(ctx context.Context, params *CreateAuditLogParams) (*ent.AuditLog, error) {
	outcome := params.Outcome
	if outcome == "" {
		outcome = auditlog.OutcomeSuccess
	}
	q := c.client.AuditLog.Create().
		SetActorEmail(truncateAuditStr(params.ActorEmail, 255)).
		SetAction(truncateAuditStr(params.Action, 96)).
		SetCategory(truncateAuditStr(params.Category, 32)).
		SetTargetType(truncateAuditStr(params.TargetType, 64)).
		SetTargetID(truncateAuditStr(params.TargetID, 128)).
		SetTargetName(truncateAuditStr(params.TargetName, 255)).
		SetOutcome(outcome).
		SetIPAddress(truncateAuditStr(params.IPAddress, 64)).
		SetUserAgent(truncateAuditStr(params.UserAgent, 255)).
		SetCorrelationID(truncateAuditStr(params.CorrelationID, 64))

	if params.ActorUserID != nil && *params.ActorUserID > 0 {
		q.SetActorUserID(*params.ActorUserID)
	}
	if params.Details != nil {
		q.SetDetails(params.Details)
	}
	return q.Save(ctx)
}

func applyAuditFilters(q *ent.AuditLogQuery, args *ListAuditLogArgs) *ent.AuditLogQuery {
	if args == nil {
		return q
	}
	if keyword := strings.TrimSpace(args.Query); keyword != "" {
		q = q.Where(auditlog.Or(
			auditlog.ActorEmailContainsFold(keyword),
			auditlog.ActionContainsFold(keyword),
			auditlog.TargetTypeContainsFold(keyword),
			auditlog.TargetIDContainsFold(keyword),
			auditlog.TargetNameContainsFold(keyword),
			auditlog.IPAddressContainsFold(keyword),
			auditlog.CorrelationIDContainsFold(keyword),
		))
	}
	if cat := strings.TrimSpace(args.Category); cat != "" {
		q = q.Where(auditlog.CategoryEQ(cat))
	}
	if act := strings.TrimSpace(args.Action); act != "" {
		q = q.Where(auditlog.ActionEQ(act))
	}
	if out := strings.TrimSpace(args.Outcome); out != "" {
		q = q.Where(auditlog.OutcomeEQ(auditlog.Outcome(out)))
	}
	if args.ActorUserID != nil && *args.ActorUserID > 0 {
		q = q.Where(auditlog.ActorUserIDEQ(*args.ActorUserID))
	}
	if args.From != nil && !args.From.IsZero() {
		q = q.Where(auditlog.CreatedAtGTE(*args.From))
	}
	if args.To != nil && !args.To.IsZero() {
		q = q.Where(auditlog.CreatedAtLTE(*args.To))
	}
	return q
}

func (c *auditLogClient) List(ctx context.Context, args *ListAuditLogArgs) ([]*ent.AuditLog, *PaginationResults, error) {
	page := 1
	pageSize := 25
	if args != nil {
		if args.Page > 0 {
			page = args.Page
		}
		if args.PageSize > 0 {
			pageSize = args.PageSize
		}
	}
	if pageSize > 200 {
		pageSize = 200
	}

	q := applyAuditFilters(c.client.AuditLog.Query(), args)
	total, err := q.Clone().Count(ctx)
	if err != nil {
		return nil, nil, err
	}

	items, err := q.
		Order(auditlog.ByCreatedAt(sql.OrderDesc()), auditlog.ByID(sql.OrderDesc())).
		Offset((page - 1) * pageSize).
		Limit(pageSize).
		All(ctx)
	if err != nil {
		return nil, nil, err
	}

	return items, &PaginationResults{
		Page:       page,
		PageSize:   pageSize,
		TotalItems: total,
	}, nil
}

func (c *auditLogClient) ListBatchForExport(ctx context.Context, args *ListAuditLogArgs, beforeID int, limit int) ([]*ent.AuditLog, error) {
	if limit <= 0 || limit > 1000 {
		limit = 500
	}
	q := applyAuditFilters(c.client.AuditLog.Query(), args)
	if beforeID > 0 {
		q = q.Where(auditlog.IDLT(beforeID))
	}
	return q.
		Order(auditlog.ByID(sql.OrderDesc())).
		Limit(limit).
		All(ctx)
}

func (c *auditLogClient) CountAll(ctx context.Context) (int, error) {
	return c.client.AuditLog.Query().Count(ctx)
}
