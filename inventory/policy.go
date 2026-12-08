package inventory

import (
	"context"
	"encoding/gob"
	"encoding/json"
	"fmt"
	"strconv"

	"github.com/cloudreve/Cloudreve/v4/ent"
	"github.com/cloudreve/Cloudreve/v4/ent/storagepolicy"
	"github.com/cloudreve/Cloudreve/v4/inventory/types"
	"github.com/cloudreve/Cloudreve/v4/pkg/cache"
	"github.com/cloudreve/Cloudreve/v4/pkg/serializer"
)

const (
	// StoragePolicyCacheKey is the cache key of storage policy.
	StoragePolicyCacheKey = "storage_policy_"
)

type cachedStoragePolicyPayload struct {
	JSON    []byte
	HasNode bool
}

func init() {
	gob.Register(ent.StoragePolicy{})
	gob.Register([]ent.StoragePolicy{})
	gob.Register(cachedStoragePolicyPayload{})
}

func encodeStoragePolicyCache(p *ent.StoragePolicy) (cachedStoragePolicyPayload, error) {
	raw, err := json.Marshal(p)
	if err != nil {
		return cachedStoragePolicyPayload{}, err
	}
	_, nodeErr := p.Edges.NodeOrErr()
	hasNode := nodeErr == nil || !ent.IsNotLoaded(nodeErr)
	return cachedStoragePolicyPayload{
		JSON:    raw,
		HasNode: hasNode,
	}, nil
}

func decodeStoragePolicyCache(raw any) (*ent.StoragePolicy, bool) {
	switch v := raw.(type) {
	case cachedStoragePolicyPayload:
		var cloned ent.StoragePolicy
		if err := json.Unmarshal(v.JSON, &cloned); err != nil {
			return nil, false
		}
		if v.HasNode {
			cloned.SetNode(cloned.Edges.Node)
		}
		return &cloned, true
	case *cachedStoragePolicyPayload:
		if v == nil {
			return nil, false
		}
		var cloned ent.StoragePolicy
		if err := json.Unmarshal(v.JSON, &cloned); err != nil {
			return nil, false
		}
		if v.HasNode {
			cloned.SetNode(cloned.Edges.Node)
		}
		return &cloned, true
	case ent.StoragePolicy:
		if payload, err := encodeStoragePolicyCache(&v); err == nil {
			return decodeStoragePolicyCache(payload)
		}
		cloned := v
		return &cloned, true
	default:
		return nil, false
	}
}

func (c *storagePolicyClient) invalidatePolicyCache(id int) error {
	if c.cache == nil {
		return nil
	}
	if err := c.cache.Delete(StoragePolicyCacheKey, strconv.Itoa(id)); err != nil {
		return err
	}
	return c.cache.Delete(GroupCacheKey)
}

type (
	LoadStoragePolicyGroup struct{}
	SkipStoragePolicyCache struct{}

	StoragePolicyClient interface {
		TxOperator
		// GetByGroup returns the storage policies of the group.
		GetByGroup(ctx context.Context, group *ent.Group) (*ent.StoragePolicy, error)
		// GetPolicyByID returns the storage policy by id.
		GetPolicyByID(ctx context.Context, id int) (*ent.StoragePolicy, error)
		// UpdateAccessKey updates the access key of the storage policy. It also clear related cache in KV.
		UpdateAccessKey(ctx context.Context, policy *ent.StoragePolicy, token string) error
		// ListPolicyByType returns the storage policies by type.
		ListPolicyByType(ctx context.Context, t types.PolicyType) ([]*ent.StoragePolicy, error)
		// ListPolicies returns the storage policies with pagination.
		ListPolicies(ctx context.Context, args *ListPolicyParameters) (*ListPolicyResult, error)
		// Upsert upserts the storage policy.
		Upsert(ctx context.Context, policy *ent.StoragePolicy) (*ent.StoragePolicy, error)
		// Delete deletes the storage policy.
		Delete(ctx context.Context, policy *ent.StoragePolicy) error
	}

	ListPolicyParameters struct {
		*PaginationArgs
		Type types.PolicyType
	}

	ListPolicyResult struct {
		*PaginationResults
		Policies []*ent.StoragePolicy
	}
)

// NewStoragePolicyClient returns a new StoragePolicyClient.
func NewStoragePolicyClient(client *ent.Client, cache cache.Driver) StoragePolicyClient {
	return &storagePolicyClient{client: client, cache: cache}
}

type storagePolicyClient struct {
	client *ent.Client
	cache  cache.Driver
}

func (c *storagePolicyClient) SetClient(newClient *ent.Client) TxOperator {
	return &storagePolicyClient{client: newClient, cache: c.cache}
}

func (c *storagePolicyClient) GetClient() *ent.Client {
	return c.client
}

func (c *storagePolicyClient) Delete(ctx context.Context, policy *ent.StoragePolicy) error {
	if policy == nil {
		return fmt.Errorf("storage policy is required")
	}
	mapped, tx, txCtx, err := WithTx(ctx, c)
	if err != nil {
		return err
	}
	defer func() {
		if !tx.finished && !tx.inherited {
			_ = Rollback(tx)
		}
	}()
	if err := lockEXTStoragePolicyRows(txCtx, mapped.client, []int{policy.ID}); err != nil {
		return err
	}
	referenced, err := EXTStoragePolicyReferenced(txCtx, mapped.client, policy.ID)
	if err != nil {
		return err
	}
	if referenced {
		return serializer.NewError(serializer.CodePolicyUsedByGroups, "Remove weighted group assignments before deleting this storage policy", nil)
	}
	if err := mapped.client.StoragePolicy.DeleteOne(policy).Exec(txCtx); err != nil {
		return fmt.Errorf("failed to delete storage policy: %w", err)
	}
	if err := Commit(tx); err != nil {
		return fmt.Errorf("failed to commit storage policy deletion: %w", err)
	}

	// Clear cache
	if err := c.invalidatePolicyCache(policy.ID); err != nil {
		return fmt.Errorf("failed to clear storage policy cache: %w", err)
	}
	return nil
}

func (c *storagePolicyClient) Upsert(ctx context.Context, policy *ent.StoragePolicy) (*ent.StoragePolicy, error) {
	var nodeId *int
	if policy.NodeID != 0 {
		nodeId = &policy.NodeID
	}
	if policy.ID == 0 {
		p, err := c.client.StoragePolicy.
			Create().
			SetName(policy.Name).
			SetType(policy.Type).
			SetServer(policy.Server).
			SetBucketName(policy.BucketName).
			SetIsPrivate(policy.IsPrivate).
			SetAccessKey(policy.AccessKey).
			SetSecretKey(policy.SecretKey).
			SetMaxSize(policy.MaxSize).
			SetDirNameRule(policy.DirNameRule).
			SetFileNameRule(policy.FileNameRule).
			SetSettings(policy.Settings).
			SetNillableNodeID(nodeId).
			Save(ctx)
		if err != nil {
			return nil, fmt.Errorf("failed to create storage policy: %w", err)
		}
		return p, nil
	}

	updateQuery := c.client.StoragePolicy.UpdateOne(policy).
		SetName(policy.Name).
		SetType(policy.Type).
		SetServer(policy.Server).
		SetBucketName(policy.BucketName).
		SetIsPrivate(policy.IsPrivate).
		SetSecretKey(policy.SecretKey).
		SetMaxSize(policy.MaxSize).
		SetDirNameRule(policy.DirNameRule).
		SetFileNameRule(policy.FileNameRule).
		SetSettings(policy.Settings).
		SetNillableNodeID(nodeId)

	if policy.Type != types.PolicyTypeOd {
		updateQuery.SetAccessKey(policy.AccessKey)
	}

	p, err := updateQuery.Save(ctx)

	// Clear cache
	if cacheErr := c.invalidatePolicyCache(policy.ID); cacheErr != nil {
		return nil, fmt.Errorf("failed to clear storage policy cache: %w", cacheErr)
	}
	if err != nil {
		return nil, fmt.Errorf("failed to update storage policy: %w", err)
	}
	return p, nil

}

func (c *storagePolicyClient) GetByGroup(ctx context.Context, group *ent.Group) (*ent.StoragePolicy, error) {
	val, skipCache := ctx.Value(SkipStoragePolicyCache{}).(bool)
	skipCache = skipCache && val

	res, err := withStoragePolicyEagerLoading(ctx, c.client.Group.QueryStoragePolicies(group)).WithNode().First(ctx)
	if err != nil {
		return nil, fmt.Errorf("get storage policies: %w", err)
	}

	return res, nil
}

// GetPolicyByID returns the storage policy by id.
func (c *storagePolicyClient) GetPolicyByID(ctx context.Context, id int) (*ent.StoragePolicy, error) {
	val, skipCache := ctx.Value(SkipStoragePolicyCache{}).(bool)
	skipCache = skipCache && val
	if _, inTx := ctx.Value(TxCtx{}).(*Tx); inTx {
		skipCache = true
	}
	if loadGroups, ok := ctx.Value(LoadStoragePolicyGroup{}).(bool); ok && loadGroups {
		skipCache = true
	}

	// Try to read from cache
	if c.cache != nil && !skipCache {
		if res, ok := c.cache.Get(StoragePolicyCacheKey + strconv.Itoa(id)); ok {
			if cached, valid := decodeStoragePolicyCache(res); valid {
				return cached, nil
			}
		}
	}

	res, err := withStoragePolicyEagerLoading(ctx, c.client.StoragePolicy.Query().Where(storagepolicy.ID(id))).WithNode().First(ctx)
	if err != nil {
		return nil, fmt.Errorf("get storage policy: %w", err)
	}

	// Write to cache
	if c.cache != nil && !skipCache {
		if payload, encodeErr := encodeStoragePolicyCache(res); encodeErr == nil {
			_ = c.cache.Set(StoragePolicyCacheKey+strconv.Itoa(id), payload, -1)
		}
	}

	return res, nil
}

func (c *storagePolicyClient) ListPolicyByType(ctx context.Context, t types.PolicyType) ([]*ent.StoragePolicy, error) {
	policies, err := c.client.StoragePolicy.Query().Where(storagepolicy.TypeEQ(string(t))).All(ctx)
	if err != nil {
		return nil, fmt.Errorf("failed to list storage policies: %w", err)
	}

	return policies, nil
}

func (c *storagePolicyClient) UpdateAccessKey(ctx context.Context, policy *ent.StoragePolicy, token string) error {
	_, err := c.client.StoragePolicy.UpdateOne(policy).SetAccessKey(token).Save(ctx)
	if err != nil {
		return fmt.Errorf("faield to update access key in DB: %w", err)
	}

	// Clear cache
	if err := c.invalidatePolicyCache(policy.ID); err != nil {
		return fmt.Errorf("failed to clear storage policy cache: %w", err)
	}

	return nil
}

func (c *storagePolicyClient) ListPolicies(ctx context.Context, args *ListPolicyParameters) (*ListPolicyResult, error) {
	query := c.client.StoragePolicy.Query().WithNode()
	if args.Type != "" {
		query = query.Where(storagepolicy.TypeEQ(string(args.Type)))
	}
	query.Order(getStoragePolicyOrderOption(args)...)

	// Count total items
	total, err := query.Clone().
		Count(ctx)
	if err != nil {
		return nil, err
	}

	policies, err := withStoragePolicyEagerLoading(ctx, query).Limit(args.PageSize).Offset(args.Page * args.PageSize).All(ctx)
	if err != nil {
		return nil, err
	}

	return &ListPolicyResult{
		PaginationResults: &PaginationResults{
			TotalItems: total,
			Page:       args.Page,
			PageSize:   args.PageSize,
		},
		Policies: policies,
	}, nil
}

func getStoragePolicyOrderOption(args *ListPolicyParameters) []storagepolicy.OrderOption {
	orderTerm := getOrderTerm(args.Order)
	switch args.OrderBy {
	case storagepolicy.FieldUpdatedAt:
		return []storagepolicy.OrderOption{storagepolicy.ByUpdatedAt(orderTerm), storagepolicy.ByID(orderTerm)}
	default:
		return []storagepolicy.OrderOption{storagepolicy.ByID(orderTerm)}
	}
}

func withStoragePolicyEagerLoading(ctx context.Context, query *ent.StoragePolicyQuery) *ent.StoragePolicyQuery {
	if _, ok := ctx.Value(LoadStoragePolicyGroup{}).(bool); ok {
		query = query.WithGroups(func(gq *ent.GroupQuery) {
			withGroupEagerLoading(ctx, gq)
		})
	}
	return query
}
