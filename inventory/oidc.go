package inventory

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"entgo.io/ent/dialect/sql"
	"github.com/wzf2000/pagenest-drive/ent"
	"github.com/wzf2000/pagenest-drive/ent/oidcidentity"
	"github.com/wzf2000/pagenest-drive/ent/oidcprovider"
	"github.com/wzf2000/pagenest-drive/ent/schema"
)

var (
	ErrOIDCProviderNotFound = errors.New("oidc provider not found")
	ErrOIDCSlugConflict     = errors.New("oidc provider slug already exists")
)

type (
	OIDCProviderClient interface {
		TxOperator
		List(ctx context.Context) ([]*ent.OIDCProvider, error)
		ListEnabled(ctx context.Context) ([]*ent.OIDCProvider, error)
		GetByID(ctx context.Context, id int) (*ent.OIDCProvider, error)
		GetBySlug(ctx context.Context, slug string) (*ent.OIDCProvider, error)
		Create(ctx context.Context, params *CreateOIDCProviderParams) (*ent.OIDCProvider, error)
		Update(ctx context.Context, id int, params *UpdateOIDCProviderParams) (*ent.OIDCProvider, error)
		Delete(ctx context.Context, id int) error
		FindIdentity(ctx context.Context, providerID int, subject string) (*ent.OIDCIdentity, error)
		UpsertIdentity(ctx context.Context, params *UpsertOIDCIdentityParams) (*ent.OIDCIdentity, error)
		ListIdentitiesByUser(ctx context.Context, userID int) ([]*ent.OIDCIdentity, error)
	}

	CreateOIDCProviderParams struct {
		Slug             string
		Name             string
		ProviderType     oidcprovider.ProviderType
		Enabled          bool
		IssuerURL        string
		AuthURL          string
		TokenURL         string
		UserinfoURL      string
		JWKSURL          string
		ClientID         string
		ClientSecret     string
		Scopes           string
		AutoRegister     bool
		AllowLinkByEmail bool
		DefaultGroupID   *int
		GroupClaim       string
		GroupMapping     map[string]int
		Icon             string
		SortOrder        int
	}

	UpdateOIDCProviderParams struct {
		Slug             *string
		Name             *string
		ProviderType     *oidcprovider.ProviderType
		Enabled          *bool
		IssuerURL        *string
		AuthURL          *string
		TokenURL         *string
		UserinfoURL      *string
		JWKSURL          *string
		ClientID         *string
		ClientSecret     *string
		Scopes           *string
		AutoRegister     *bool
		AllowLinkByEmail *bool
		DefaultGroupID   *int
		ClearDefaultGrp  bool
		GroupClaim       *string
		GroupMapping     *map[string]int
		Icon             *string
		SortOrder        *int
	}

	UpsertOIDCIdentityParams struct {
		ProviderID  int
		UserID      int
		Subject     string
		Email       string
		DisplayName string
		RawGroups   []string
		LastLoginAt time.Time
	}
)

func NewOIDCProviderClient(client *ent.Client) OIDCProviderClient {
	return &oidcProviderClient{client: client}
}

type oidcProviderClient struct {
	client *ent.Client
}

func (c *oidcProviderClient) SetClient(newClient *ent.Client) TxOperator {
	return &oidcProviderClient{client: newClient}
}

func (c *oidcProviderClient) GetClient() *ent.Client {
	return c.client
}

func (c *oidcProviderClient) List(ctx context.Context) ([]*ent.OIDCProvider, error) {
	return c.client.OIDCProvider.Query().
		Order(oidcprovider.BySortOrder(sql.OrderAsc()), oidcprovider.ByID(sql.OrderAsc())).
		All(ctx)
}

func (c *oidcProviderClient) ListEnabled(ctx context.Context) ([]*ent.OIDCProvider, error) {
	return c.client.OIDCProvider.Query().
		Where(oidcprovider.Enabled(true)).
		Order(oidcprovider.BySortOrder(sql.OrderAsc()), oidcprovider.ByID(sql.OrderAsc())).
		All(ctx)
}

func (c *oidcProviderClient) GetByID(ctx context.Context, id int) (*ent.OIDCProvider, error) {
	p, err := c.client.OIDCProvider.Get(ctx, id)
	if err != nil {
		if ent.IsNotFound(err) {
			return nil, ErrOIDCProviderNotFound
		}
		return nil, err
	}
	return p, nil
}

func (c *oidcProviderClient) GetBySlug(ctx context.Context, slug string) (*ent.OIDCProvider, error) {
	p, err := c.client.OIDCProvider.Query().
		Where(oidcprovider.Slug(strings.ToLower(strings.TrimSpace(slug)))).
		Only(ctx)
	if err != nil {
		if ent.IsNotFound(err) {
			return nil, ErrOIDCProviderNotFound
		}
		return nil, err
	}
	return p, nil
}

func (c *oidcProviderClient) Create(ctx context.Context, params *CreateOIDCProviderParams) (*ent.OIDCProvider, error) {
	slug := strings.ToLower(strings.TrimSpace(params.Slug))
	exists, err := c.client.OIDCProvider.Query().Where(oidcprovider.Slug(slug)).Exist(schema.SkipSoftDelete(ctx))
	if err != nil {
		return nil, err
	}
	if exists {
		return nil, ErrOIDCSlugConflict
	}

	q := c.client.OIDCProvider.Create().
		SetSlug(slug).
		SetName(strings.TrimSpace(params.Name)).
		SetProviderType(params.ProviderType).
		SetEnabled(params.Enabled).
		SetIssuerURL(strings.TrimSpace(params.IssuerURL)).
		SetAuthURL(strings.TrimSpace(params.AuthURL)).
		SetTokenURL(strings.TrimSpace(params.TokenURL)).
		SetUserinfoURL(strings.TrimSpace(params.UserinfoURL)).
		SetJwksURL(strings.TrimSpace(params.JWKSURL)).
		SetClientID(strings.TrimSpace(params.ClientID)).
		SetClientSecret(params.ClientSecret).
		SetAutoRegister(params.AutoRegister).
		SetAllowLinkByEmail(params.AllowLinkByEmail).
		SetIcon(strings.TrimSpace(params.Icon)).
		SetSortOrder(params.SortOrder)

	if strings.TrimSpace(params.Scopes) != "" {
		q.SetScopes(strings.TrimSpace(params.Scopes))
	}
	if strings.TrimSpace(params.GroupClaim) != "" {
		q.SetGroupClaim(strings.TrimSpace(params.GroupClaim))
	}
	if params.DefaultGroupID != nil && *params.DefaultGroupID > 0 {
		q.SetDefaultGroupID(*params.DefaultGroupID)
	}
	if params.GroupMapping != nil {
		q.SetGroupMapping(params.GroupMapping)
	}
	return q.Save(ctx)
}

func (c *oidcProviderClient) Update(ctx context.Context, id int, params *UpdateOIDCProviderParams) (*ent.OIDCProvider, error) {
	q := c.client.OIDCProvider.UpdateOneID(id)
	if params.Slug != nil {
		slug := strings.ToLower(strings.TrimSpace(*params.Slug))
		conflict, err := c.client.OIDCProvider.Query().
			Where(oidcprovider.Slug(slug), oidcprovider.IDNEQ(id)).
			Exist(schema.SkipSoftDelete(ctx))
		if err != nil {
			return nil, err
		}
		if conflict {
			return nil, ErrOIDCSlugConflict
		}
		q.SetSlug(slug)
	}
	if params.Name != nil {
		q.SetName(strings.TrimSpace(*params.Name))
	}
	if params.ProviderType != nil {
		q.SetProviderType(*params.ProviderType)
	}
	if params.Enabled != nil {
		q.SetEnabled(*params.Enabled)
	}
	if params.IssuerURL != nil {
		q.SetIssuerURL(strings.TrimSpace(*params.IssuerURL))
	}
	if params.AuthURL != nil {
		q.SetAuthURL(strings.TrimSpace(*params.AuthURL))
	}
	if params.TokenURL != nil {
		q.SetTokenURL(strings.TrimSpace(*params.TokenURL))
	}
	if params.UserinfoURL != nil {
		q.SetUserinfoURL(strings.TrimSpace(*params.UserinfoURL))
	}
	if params.JWKSURL != nil {
		q.SetJwksURL(strings.TrimSpace(*params.JWKSURL))
	}
	if params.ClientID != nil {
		q.SetClientID(strings.TrimSpace(*params.ClientID))
	}
	if params.ClientSecret != nil && *params.ClientSecret != "" {
		q.SetClientSecret(*params.ClientSecret)
	}
	if params.Scopes != nil {
		q.SetScopes(strings.TrimSpace(*params.Scopes))
	}
	if params.AutoRegister != nil {
		q.SetAutoRegister(*params.AutoRegister)
	}
	if params.AllowLinkByEmail != nil {
		q.SetAllowLinkByEmail(*params.AllowLinkByEmail)
	}
	if params.ClearDefaultGrp {
		q.ClearDefaultGroupID()
	} else if params.DefaultGroupID != nil {
		if *params.DefaultGroupID > 0 {
			q.SetDefaultGroupID(*params.DefaultGroupID)
		} else {
			q.ClearDefaultGroupID()
		}
	}
	if params.GroupClaim != nil {
		q.SetGroupClaim(strings.TrimSpace(*params.GroupClaim))
	}
	if params.GroupMapping != nil {
		q.SetGroupMapping(*params.GroupMapping)
	}
	if params.Icon != nil {
		q.SetIcon(strings.TrimSpace(*params.Icon))
	}
	if params.SortOrder != nil {
		q.SetSortOrder(*params.SortOrder)
	}

	updated, err := q.Save(ctx)
	if err != nil {
		if ent.IsNotFound(err) {
			return nil, ErrOIDCProviderNotFound
		}
		return nil, err
	}
	return updated, nil
}

func (c *oidcProviderClient) Delete(ctx context.Context, id int) error {
	mapped, tx, txCtx, err := WithTx(ctx, c)
	if err != nil {
		return err
	}
	defer func() {
		if !tx.finished && !tx.inherited {
			_ = Rollback(tx)
		}
	}()

	hardCtx := schema.SkipSoftDelete(txCtx)
	if _, err := mapped.client.OIDCIdentity.Delete().
		Where(oidcidentity.ProviderID(id)).
		Exec(hardCtx); err != nil {
		return fmt.Errorf("delete oidc identities: %w", err)
	}

	affected, err := mapped.client.OIDCProvider.Delete().
		Where(oidcprovider.ID(id)).
		Exec(hardCtx)
	if err != nil {
		return err
	}
	if affected == 0 {
		return ErrOIDCProviderNotFound
	}
	return Commit(tx)
}

func (c *oidcProviderClient) FindIdentity(ctx context.Context, providerID int, subject string) (*ent.OIDCIdentity, error) {
	return c.client.OIDCIdentity.Query().
		Where(oidcidentity.ProviderID(providerID), oidcidentity.Subject(subject)).
		Only(ctx)
}

func (c *oidcProviderClient) UpsertIdentity(ctx context.Context, params *UpsertOIDCIdentityParams) (*ent.OIDCIdentity, error) {
	existing, err := c.FindIdentity(ctx, params.ProviderID, params.Subject)
	if err == nil && existing != nil {
		u := c.client.OIDCIdentity.UpdateOneID(existing.ID).
			SetUserID(params.UserID).
			SetEmail(params.Email).
			SetDisplayName(params.DisplayName).
			SetRawGroups(params.RawGroups)
		if !params.LastLoginAt.IsZero() {
			u.SetLastLoginAt(params.LastLoginAt)
		}
		return u.Save(ctx)
	}
	if err != nil && !ent.IsNotFound(err) {
		return nil, err
	}

	q := c.client.OIDCIdentity.Create().
		SetProviderID(params.ProviderID).
		SetUserID(params.UserID).
		SetSubject(params.Subject).
		SetEmail(params.Email).
		SetDisplayName(params.DisplayName).
		SetRawGroups(params.RawGroups)
	if !params.LastLoginAt.IsZero() {
		q.SetLastLoginAt(params.LastLoginAt)
	}
	return q.Save(ctx)
}

func (c *oidcProviderClient) ListIdentitiesByUser(ctx context.Context, userID int) ([]*ent.OIDCIdentity, error) {
	return c.client.OIDCIdentity.Query().
		Where(oidcidentity.UserID(userID)).
		WithProvider().
		Order(oidcidentity.ByID(sql.OrderAsc())).
		All(ctx)
}
