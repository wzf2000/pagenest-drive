package inventory

import (
	"context"
	"errors"

	"entgo.io/ent/dialect/sql"
	"github.com/cloudreve/Cloudreve/v4/ent"
	"github.com/cloudreve/Cloudreve/v4/ent/schema"
	"github.com/cloudreve/Cloudreve/v4/ent/smartview"
	"github.com/cloudreve/Cloudreve/v4/inventory/types"
)

var (
	// ErrSmartViewNotFound indicates a smart view does not exist or is not owned by the user.
	ErrSmartViewNotFound = errors.New("smart view not found")
)

type (
	SmartViewClient interface {
		TxOperator
		Create(ctx context.Context, params *CreateSmartViewParams) (*ent.SmartView, error)
		Update(ctx context.Context, id, uid int, params *UpdateSmartViewParams) (*ent.SmartView, error)
		Delete(ctx context.Context, id, uid int) error
		GetByIDAndUser(ctx context.Context, id, uid int) (*ent.SmartView, error)
		ListByUser(ctx context.Context, uid int) ([]*ent.SmartView, error)
	}

	CreateSmartViewParams struct {
		UserID    int
		Name      string
		Icon      string
		Color     string
		Pinned    bool
		SortOrder int
		Query     *types.SmartViewQuery
	}

	UpdateSmartViewParams struct {
		Name      *string
		Icon      *string
		Color     *string
		Pinned    *bool
		SortOrder *int
		Query     *types.SmartViewQuery
	}
)

// NewSmartViewClient constructs a SmartViewClient backed by Ent.
func NewSmartViewClient(client *ent.Client) SmartViewClient {
	return &smartViewClient{client: client}
}

type smartViewClient struct {
	client *ent.Client
}

func (c *smartViewClient) SetClient(newClient *ent.Client) TxOperator {
	return &smartViewClient{client: newClient}
}

func (c *smartViewClient) GetClient() *ent.Client {
	return c.client
}

func (c *smartViewClient) Create(ctx context.Context, params *CreateSmartViewParams) (*ent.SmartView, error) {
	query := params.Query
	if query == nil {
		query = &types.SmartViewQuery{}
	}
	return c.client.SmartView.Create().
		SetUserID(params.UserID).
		SetName(params.Name).
		SetIcon(params.Icon).
		SetColor(params.Color).
		SetPinned(params.Pinned).
		SetSortOrder(params.SortOrder).
		SetQuery(query).
		Save(ctx)
}

func (c *smartViewClient) Update(ctx context.Context, id, uid int, params *UpdateSmartViewParams) (*ent.SmartView, error) {
	existing, err := c.GetByIDAndUser(ctx, id, uid)
	if err != nil {
		return nil, err
	}

	u := c.client.SmartView.UpdateOneID(existing.ID).
		Where(smartview.ID(id), smartview.UserID(uid))
	if params.Name != nil {
		u.SetName(*params.Name)
	}
	if params.Icon != nil {
		u.SetIcon(*params.Icon)
	}
	if params.Color != nil {
		u.SetColor(*params.Color)
	}
	if params.Pinned != nil {
		u.SetPinned(*params.Pinned)
	}
	if params.SortOrder != nil {
		u.SetSortOrder(*params.SortOrder)
	}
	if params.Query != nil {
		u.SetQuery(params.Query)
	}

	return u.Save(ctx)
}

func (c *smartViewClient) Delete(ctx context.Context, id, uid int) error {
	affected, err := c.client.SmartView.Delete().
		Where(smartview.ID(id), smartview.UserID(uid)).
		Exec(schema.SkipSoftDelete(ctx))
	if err != nil {
		return err
	}
	if affected == 0 {
		return ErrSmartViewNotFound
	}
	return nil
}

func (c *smartViewClient) GetByIDAndUser(ctx context.Context, id, uid int) (*ent.SmartView, error) {
	sv, err := c.client.SmartView.Query().
		Where(smartview.ID(id), smartview.UserID(uid)).
		Only(ctx)
	if err != nil {
		if ent.IsNotFound(err) {
			return nil, ErrSmartViewNotFound
		}
		return nil, err
	}
	return sv, nil
}

func (c *smartViewClient) ListByUser(ctx context.Context, uid int) ([]*ent.SmartView, error) {
	return c.client.SmartView.Query().
		Where(smartview.UserID(uid)).
		Order(
			smartview.ByPinned(sql.OrderDesc()),
			smartview.BySortOrder(sql.OrderAsc()),
			smartview.ByCreatedAt(sql.OrderAsc()),
			smartview.ByID(sql.OrderAsc()),
		).
		All(ctx)
}
