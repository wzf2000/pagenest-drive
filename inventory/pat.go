package inventory

import (
	"context"
	"time"

	"entgo.io/ent/dialect/sql"
	"github.com/wzf2000/pagenest-drive/ent"
	"github.com/wzf2000/pagenest-drive/ent/personalaccesstoken"
	"github.com/wzf2000/pagenest-drive/ent/user"
)

type (
	// PATClient manages fine-grained Personal Access Tokens in storage.
	PATClient interface {
		TxOperator
		Create(ctx context.Context, params *CreatePATParams) (*ent.PersonalAccessToken, error)
		ListByUser(ctx context.Context, userID int) ([]*ent.PersonalAccessToken, error)
		GetByIDAndUser(ctx context.Context, id, userID int) (*ent.PersonalAccessToken, error)
		FindByTokenHash(ctx context.Context, tokenHash string) (*ent.PersonalAccessToken, error)
		Revoke(ctx context.Context, id, userID int, revokedAt time.Time) (*ent.PersonalAccessToken, error)
		TouchLastUsed(ctx context.Context, id int, usedAt time.Time, ip string) error
	}

	CreatePATParams struct {
		UserID      int
		Name        string
		TokenPrefix string
		TokenHash   string
		Scopes      []string
		PathPrefix  string
		ExpiresAt   *time.Time
	}
)

// NewPATClient constructs a PATClient backed by ent.Client.
func NewPATClient(client *ent.Client) PATClient {
	return &patClient{client: client}
}

type patClient struct {
	client *ent.Client
}

func (c *patClient) SetClient(newClient *ent.Client) TxOperator {
	return &patClient{client: newClient}
}

func (c *patClient) GetClient() *ent.Client {
	return c.client
}

func (c *patClient) Create(ctx context.Context, params *CreatePATParams) (*ent.PersonalAccessToken, error) {
	pathPrefix := params.PathPrefix
	if pathPrefix == "" {
		pathPrefix = "/"
	}
	scopes := params.Scopes
	if scopes == nil {
		scopes = []string{}
	}
	q := c.client.PersonalAccessToken.Create().
		SetUserID(params.UserID).
		SetName(params.Name).
		SetTokenPrefix(params.TokenPrefix).
		SetTokenHash(params.TokenHash).
		SetScopes(scopes).
		SetPathPrefix(pathPrefix)
	if params.ExpiresAt != nil {
		q.SetExpiresAt(*params.ExpiresAt)
	}
	return q.Save(ctx)
}

func (c *patClient) ListByUser(ctx context.Context, userID int) ([]*ent.PersonalAccessToken, error) {
	return c.client.PersonalAccessToken.Query().
		Where(personalaccesstoken.UserIDEQ(userID)).
		Order(personalaccesstoken.ByCreatedAt(sql.OrderDesc()), personalaccesstoken.ByID(sql.OrderDesc())).
		All(ctx)
}

func (c *patClient) GetByIDAndUser(ctx context.Context, id, userID int) (*ent.PersonalAccessToken, error) {
	return c.client.PersonalAccessToken.Query().
		Where(
			personalaccesstoken.IDEQ(id),
			personalaccesstoken.UserIDEQ(userID),
		).
		Only(ctx)
}

func (c *patClient) FindByTokenHash(ctx context.Context, tokenHash string) (*ent.PersonalAccessToken, error) {
	return c.client.PersonalAccessToken.Query().
		Where(personalaccesstoken.TokenHashEQ(tokenHash)).
		WithUser(func(uq *ent.UserQuery) {
			uq.WithGroup()
		}).
		Only(ctx)
}

func (c *patClient) Revoke(ctx context.Context, id, userID int, revokedAt time.Time) (*ent.PersonalAccessToken, error) {
	row, err := c.GetByIDAndUser(ctx, id, userID)
	if err != nil {
		return nil, err
	}
	if row.RevokedAt != nil {
		return row, nil
	}
	if revokedAt.IsZero() {
		revokedAt = time.Now().UTC()
	}
	return c.client.PersonalAccessToken.UpdateOneID(row.ID).
		SetRevokedAt(revokedAt).
		Save(ctx)
}

func (c *patClient) TouchLastUsed(ctx context.Context, id int, usedAt time.Time, ip string) error {
	if id <= 0 {
		return nil
	}
	if usedAt.IsZero() {
		usedAt = time.Now().UTC()
	}
	if len(ip) > 64 {
		ip = ip[:64]
	}
	return c.client.PersonalAccessToken.UpdateOneID(id).
		SetLastUsedAt(usedAt).
		SetLastUsedIP(ip).
		Exec(ctx)
}

// ActivePATUserGroupLoaded checks whether user edge & group edge are active.
func ActivePATUserGroupLoaded(u *ent.User) bool {
	return u != nil && u.Status == user.StatusActive && u.Edges.Group != nil
}
