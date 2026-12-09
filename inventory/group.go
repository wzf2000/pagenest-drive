package inventory

import (
	"context"
	"encoding/gob"
	"encoding/json"
	"fmt"
	"strconv"

	"github.com/wzf2000/pagenest-drive/ent"
	"github.com/wzf2000/pagenest-drive/ent/group"
	"github.com/wzf2000/pagenest-drive/pkg/cache"
	"github.com/wzf2000/pagenest-drive/pkg/conf"
)

type (
	// Ctx keys for eager loading options.
	LoadGroupPolicy struct{}
)

const (
	AnonymousGroupID = 3
	// GroupCacheKey is the cache key prefix for user groups.
	GroupCacheKey = "group_"
)

type cachedGroupPayload struct {
	JSON      []byte
	HasPolicy bool
}

func init() {
	gob.Register(cachedGroupPayload{})
}

type (
	GroupClient interface {
		TxOperator
		// AnonymousGroup returns the anonymous group.
		AnonymousGroup(ctx context.Context) (*ent.Group, error)
		// ListAll returns all groups.
		ListAll(ctx context.Context) ([]*ent.Group, error)
		// GetByID returns the group by id.
		GetByID(ctx context.Context, id int) (*ent.Group, error)
		// ListGroups returns a list of groups with pagination.
		ListGroups(ctx context.Context, args *ListGroupParameters) (*ListGroupResult, error)
		// CountUsers returns the number of users in the group.
		CountUsers(ctx context.Context, id int) (int, error)
		// Upsert upserts a group.
		Upsert(ctx context.Context, group *ent.Group) (*ent.Group, error)
		// Delete deletes a group.
		Delete(ctx context.Context, id int) error
	}
	ListGroupParameters struct {
		*PaginationArgs
	}
	ListGroupResult struct {
		*PaginationResults
		Groups []*ent.Group
	}
)

func NewGroupClient(client *ent.Client, dbType conf.DBType, cache cache.Driver) GroupClient {
	return &groupClient{client: client, maxSQlParam: sqlParamLimit(dbType), cache: cache}
}

type groupClient struct {
	client      *ent.Client
	cache       cache.Driver
	maxSQlParam int
}

func (c *groupClient) SetClient(newClient *ent.Client) TxOperator {
	return &groupClient{client: newClient, maxSQlParam: c.maxSQlParam, cache: c.cache}
}

func (c *groupClient) GetClient() *ent.Client {
	return c.client
}

func (c *groupClient) CountUsers(ctx context.Context, id int) (int, error) {
	return c.client.Group.Query().Where(group.ID(id)).QueryUsers().Count(ctx)
}

func (c *groupClient) AnonymousGroup(ctx context.Context) (*ent.Group, error) {
	return c.GetByID(ctx, AnonymousGroupID)
}

func (c *groupClient) ListAll(ctx context.Context) ([]*ent.Group, error) {
	return withGroupEagerLoading(ctx, c.client.Group.Query()).All(ctx)
}

func (c *groupClient) Upsert(ctx context.Context, group *ent.Group) (*ent.Group, error) {
	if group == nil {
		return nil, fmt.Errorf("group is required")
	}
	if HasEXTStoragePolicies(group) {
		if err := ValidateEXTStoragePolicyAssignments(group.Settings.EXTStoragePolicies); err != nil {
			return nil, err
		}
		mapped, tx, txCtx, err := WithTx(ctx, c)
		if err != nil {
			return nil, err
		}
		defer func() {
			if !tx.finished && !tx.inherited {
				_ = Rollback(tx)
			}
		}()
		ids := make([]int, 0, len(group.Settings.EXTStoragePolicies))
		for _, assignment := range group.Settings.EXTStoragePolicies {
			ids = append(ids, assignment.PolicyID)
		}
		if err := lockEXTStoragePolicyRows(txCtx, mapped.client, ids); err != nil {
			return nil, err
		}
		if err := ValidateEXTStoragePolicyReferences(txCtx, mapped.client, group.Settings.EXTStoragePolicies); err != nil {
			return nil, err
		}
		result, err := mapped.upsertGroup(txCtx, group)
		if err != nil {
			return nil, err
		}
		if err := Commit(tx); err != nil {
			return nil, err
		}
		if !tx.inherited {
			result.Unwrap()
		}
		if err := c.invalidateGroupCache(result.ID); err != nil {
			return nil, fmt.Errorf("failed to clear group cache: %w", err)
		}
		return result, nil
	}
	return c.upsertGroup(ctx, group)
}

func (c *groupClient) upsertGroup(ctx context.Context, group *ent.Group) (*ent.Group, error) {
	if group.ID == 0 {
		stm := c.client.Group.Create().
			SetName(group.Name).
			SetMaxStorage(group.MaxStorage).
			SetSpeedLimit(group.SpeedLimit).
			SetPermissions(group.Permissions).
			SetSettings(group.Settings)

		if group.Edges.StoragePolicies != nil && group.Edges.StoragePolicies.ID > 0 {
			stm.SetStoragePolicyID(group.Edges.StoragePolicies.ID)
		}

		return stm.Save(ctx)
	}

	stm := c.client.Group.UpdateOne(group).
		SetName(group.Name).
		SetMaxStorage(group.MaxStorage).
		SetSpeedLimit(group.SpeedLimit).
		SetPermissions(group.Permissions).
		SetSettings(group.Settings).
		ClearStoragePolicies()

	if group.Edges.StoragePolicies != nil && group.Edges.StoragePolicies.ID > 0 {
		stm.SetStoragePolicyID(group.Edges.StoragePolicies.ID)
	}

	res, err := stm.Save(ctx)
	if err != nil {
		return nil, err
	}
	if _, inTx := ctx.Value(TxCtx{}).(*Tx); !inTx {
		if cacheErr := c.invalidateGroupCache(res.ID); cacheErr != nil {
			return nil, fmt.Errorf("failed to clear group cache: %w", cacheErr)
		}
	}

	return res, nil
}

func (c *groupClient) Delete(ctx context.Context, id int) error {
	if err := c.client.Group.DeleteOneID(id).Exec(ctx); err != nil {
		return fmt.Errorf("failed to delete group: %w", err)
	}
	if cacheErr := c.invalidateGroupCache(id); cacheErr != nil {
		return fmt.Errorf("failed to clear group cache: %w", cacheErr)
	}

	return nil
}

func (c *groupClient) ListGroups(ctx context.Context, args *ListGroupParameters) (*ListGroupResult, error) {
	query := withGroupEagerLoading(ctx, c.client.Group.Query())
	pageSize := capPageSize(c.maxSQlParam, args.PageSize, 10)
	queryWithoutOrder := query.Clone()
	query.Order(getGroupOrderOption(args)...)

	// Count total items
	total, err := queryWithoutOrder.Clone().
		Count(ctx)
	if err != nil {
		return nil, err
	}

	groups, err := query.Clone().
		Limit(pageSize).
		Offset(args.Page * pageSize).
		All(ctx)
	if err != nil {
		return nil, err
	}

	return &ListGroupResult{
		Groups: groups,
		PaginationResults: &PaginationResults{
			TotalItems: total,
			Page:       args.Page,
			PageSize:   pageSize,
		},
	}, nil
}

func (c *groupClient) GetByID(ctx context.Context, id int) (*ent.Group, error) {
	_, inTx := ctx.Value(TxCtx{}).(*Tx)
	_, loadPolicy := ctx.Value(LoadGroupPolicy{}).(bool)
	_, loadPolicyGroups := ctx.Value(LoadStoragePolicyGroup{}).(bool)
	skipCache := inTx || loadPolicyGroups

	cacheKey := groupCacheSuffix(id, loadPolicy)
	if c.cache != nil && !skipCache {
		if raw, ok := c.cache.Get(GroupCacheKey + cacheKey); ok {
			if decoded, valid := decodeGroupCache(raw); valid {
				return decoded, nil
			}
		}
	}

	res, err := withGroupEagerLoading(ctx, c.client.Group.Query().Where(group.ID(id))).First(ctx)
	if err != nil {
		return nil, err
	}

	if c.cache != nil && !skipCache {
		if payload, encodeErr := encodeGroupCache(res); encodeErr == nil {
			_ = c.cache.Set(GroupCacheKey+cacheKey, payload, -1)
		}
	}

	return res, nil
}

func groupCacheSuffix(id int, withPolicy bool) string {
	idStr := strconv.Itoa(id)
	if withPolicy {
		return "with_policy_" + idStr
	}
	return idStr
}

func encodeGroupCache(g *ent.Group) (cachedGroupPayload, error) {
	raw, err := json.Marshal(g)
	if err != nil {
		return cachedGroupPayload{}, err
	}
	_, policyErr := g.Edges.StoragePoliciesOrErr()
	hasPolicy := policyErr == nil || !ent.IsNotLoaded(policyErr)
	return cachedGroupPayload{
		JSON:      raw,
		HasPolicy: hasPolicy,
	}, nil
}

func decodeGroupCache(raw any) (*ent.Group, bool) {
	switch v := raw.(type) {
	case cachedGroupPayload:
		var cloned ent.Group
		if err := json.Unmarshal(v.JSON, &cloned); err != nil {
			return nil, false
		}
		if v.HasPolicy {
			cloned.SetStoragePolicies(cloned.Edges.StoragePolicies)
		}
		return &cloned, true
	case *cachedGroupPayload:
		if v == nil {
			return nil, false
		}
		var cloned ent.Group
		if err := json.Unmarshal(v.JSON, &cloned); err != nil {
			return nil, false
		}
		if v.HasPolicy {
			cloned.SetStoragePolicies(cloned.Edges.StoragePolicies)
		}
		return &cloned, true
	default:
		return nil, false
	}
}

func (c *groupClient) invalidateGroupCache(id int) error {
	if c.cache == nil || id <= 0 {
		return nil
	}
	return c.cache.Delete(
		GroupCacheKey,
		groupCacheSuffix(id, false),
		groupCacheSuffix(id, true),
	)
}

func getGroupOrderOption(args *ListGroupParameters) []group.OrderOption {
	orderTerm := getOrderTerm(args.Order)
	switch args.OrderBy {
	case group.FieldName:
		return []group.OrderOption{group.ByName(orderTerm), group.ByID(orderTerm)}
	case group.FieldMaxStorage:
		return []group.OrderOption{group.ByMaxStorage(orderTerm), group.ByID(orderTerm)}
	default:
		return []group.OrderOption{group.ByID(orderTerm)}
	}
}

func withGroupEagerLoading(ctx context.Context, q *ent.GroupQuery) *ent.GroupQuery {
	if _, ok := ctx.Value(LoadGroupPolicy{}).(bool); ok {
		q.WithStoragePolicies(func(spq *ent.StoragePolicyQuery) {
			withStoragePolicyEagerLoading(ctx, spq)
		})
	}
	return q
}
