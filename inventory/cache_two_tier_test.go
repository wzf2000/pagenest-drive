package inventory

import (
	"context"
	"encoding/gob"
	"bytes"
	"testing"
	"time"

	"github.com/wzf2000/pagenest-drive/ent"
	"github.com/wzf2000/pagenest-drive/ent/group"
	"github.com/wzf2000/pagenest-drive/inventory/types"
	"github.com/wzf2000/pagenest-drive/pkg/boolset"
	"github.com/wzf2000/pagenest-drive/pkg/cache"
	"github.com/wzf2000/pagenest-drive/pkg/conf"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestTwoTierPolicyAndGroupCacheCoherence(t *testing.T) {
	f := newStorageQuotaFixture(t, 4096)
	ctx := context.Background()

	l2 := cache.NewMemoStore("", nil)
	tier := cache.NewTwoTierStore(
		l2,
		cache.WithAllowedPrefixes(GroupCacheKey, StoragePolicyCacheKey),
		cache.WithL1MaxEntries(128),
		cache.WithL1TTL(30*time.Second),
	)
	defer tier.Close()

	policyClient := NewStoragePolicyClient(f.client, tier)
	groupClient := NewGroupClient(f.client, conf.SQLiteDB, tier)

	// Seed a GroupSetting containing RemoteDownloadOptions (map[string]any) to verify
	// gob + JSON payload encoding never fails and eager edges round-trip intact.
	gCopy := *f.group
	gCopy.Settings = &types.GroupSetting{
		TrashRetention: 14,
		RemoteDownloadOptions: map[string]any{
			"split": "8",
		},
	}
	gCopy.Edges.StoragePolicies = f.policy
	_, err := groupClient.Upsert(ctx, &gCopy)
	require.NoError(t, err)

	// First Policy Get populates L2 & L1; second hits L1 without hitting DB.
	p1, err := policyClient.GetPolicyByID(ctx, f.policy.ID)
	require.NoError(t, err)
	assert.Equal(t, f.policy.Name, p1.Name)
	_, nodeErr := p1.Edges.NodeOrErr()
	assert.True(t, nodeErr == nil || !ent.IsNotLoaded(nodeErr), "Node edge loaded state must survive cache")

	hitsBefore := tier.Stats().Hits
	p2, err := policyClient.GetPolicyByID(ctx, f.policy.ID)
	require.NoError(t, err)
	assert.Equal(t, hitsBefore+1, tier.Stats().Hits)

	// Mutating returned object must NOT corrupt cached copy.
	p2.Name = "caller-mutated"
	p3, err := policyClient.GetPolicyByID(ctx, f.policy.ID)
	require.NoError(t, err)
	assert.Equal(t, f.policy.Name, p3.Name)

	// SkipStoragePolicyCache context flag bypasses L1/L2.
	skipCtx := context.WithValue(ctx, SkipStoragePolicyCache{}, true)
	bypassBefore := tier.Stats().Bypassed
	pSkip, err := policyClient.GetPolicyByID(skipCtx, f.policy.ID)
	require.NoError(t, err)
	assert.Equal(t, f.policy.ID, pSkip.ID)
	assert.Equal(t, bypassBefore, tier.Stats().Bypassed)

	// Cache policy inside LoadGroupPolicy vs plain GetByID separately.
	gPlain, err := groupClient.GetByID(ctx, f.group.ID)
	require.NoError(t, err)
	_, polErr := gPlain.Edges.StoragePoliciesOrErr()
	assert.True(t, ent.IsNotLoaded(polErr))

	ctxWithPolicy := context.WithValue(ctx, LoadGroupPolicy{}, true)
	gWithPol, err := groupClient.GetByID(ctxWithPolicy, f.group.ID)
	require.NoError(t, err)
	polEdge, err := gWithPol.Edges.StoragePoliciesOrErr()
	require.NoError(t, err)
	require.NotNil(t, polEdge)
	assert.Equal(t, f.policy.ID, polEdge.ID)
	assert.Equal(t, "8", gWithPol.Settings.RemoteDownloadOptions["split"])

	// Group cached payload must be gob-serializable (Redis path compatibility).
	rawPayload, ok := l2.Get(GroupCacheKey + groupCacheSuffix(f.group.ID, true))
	require.True(t, ok)
	var buf bytes.Buffer
	require.NoError(t, gob.NewEncoder(&buf).Encode(rawPayload))

	// Updating policy invalidates both policy_* and group_* entries so cached groups
	// cannot serve stale policy details.
	p3.Name = "Updated Policy Name"
	_, err = policyClient.Upsert(ctx, p3)
	require.NoError(t, err)

	gRefreshed, err := groupClient.GetByID(ctxWithPolicy, f.group.ID)
	require.NoError(t, err)
	polEdgeRefreshed, err := gRefreshed.Edges.StoragePoliciesOrErr()
	require.NoError(t, err)
	assert.Equal(t, "Updated Policy Name", polEdgeRefreshed.Name)

	// UpdateAccessKey also invalidates cache cleanly.
	require.NoError(t, policyClient.UpdateAccessKey(ctx, polEdgeRefreshed, "new-ak-example"))
	pAK, err := policyClient.GetPolicyByID(ctx, f.policy.ID)
	require.NoError(t, err)
	assert.Equal(t, "new-ak-example", pAK.AccessKey)

	// Updating group invalidates cached group variants.
	gRefreshed.MaxStorage = 8192
	gRefreshed.Edges.StoragePolicies = polEdgeRefreshed
	_, err = groupClient.Upsert(ctx, gRefreshed)
	require.NoError(t, err)
	gAfterUpsert, err := groupClient.GetByID(ctx, f.group.ID)
	require.NoError(t, err)
	assert.Equal(t, int64(8192), gAfterUpsert.MaxStorage)

	// Reads inside active transaction skip cache.
	txGroupClient, tx, txCtx, err := WithTx(ctx, groupClient)
	require.NoError(t, err)
	defer func() { _ = Rollback(tx) }()
	require.NoError(t, txGroupClient.GetClient().Group.UpdateOneID(f.group.ID).SetMaxStorage(16384).Exec(txCtx))
	gInTx, err := txGroupClient.(GroupClient).GetByID(txCtx, f.group.ID)
	require.NoError(t, err)
	assert.Equal(t, int64(16384), gInTx.MaxStorage)
	require.NoError(t, Rollback(tx))

	// External non-tx read still sees committed 8192 (tx did not pollute shared cache).
	gOutTx, err := groupClient.GetByID(ctx, f.group.ID)
	require.NoError(t, err)
	assert.Equal(t, int64(8192), gOutTx.MaxStorage)

	// Test AnonymousGroup + UserClient AnonymousUser cache hit.
	perms := &boolset.BooleanSet{}
	existing, qErr := f.client.Group.Query().Where(group.ID(AnonymousGroupID)).First(ctx)
	if qErr != nil || existing == nil {
		for {
			created, cErr := f.client.Group.Create().
				SetName("Anonymous").
				SetMaxStorage(0).
				SetSpeedLimit(0).
				SetPermissions(perms).
				SetSettings(&types.GroupSetting{}).
				Save(ctx)
			require.NoError(t, cErr)
			if created.ID >= AnonymousGroupID {
				existing = created
				break
			}
		}
	}
	if existing != nil && existing.ID == AnonymousGroupID {
		uc := NewUserClientWithCache(f.client, tier)
		_, err := uc.AnonymousUser(ctx)
		require.NoError(t, err)
		anonHitsBefore := tier.Stats().Hits
		_, err = uc.AnonymousUser(ctx)
		require.NoError(t, err)
		assert.Equal(t, anonHitsBefore+1, tier.Stats().Hits)

		// Delete group clears cache.
		require.NoError(t, groupClient.Delete(ctx, AnonymousGroupID))
		_, err = groupClient.GetByID(ctx, AnonymousGroupID)
		assert.True(t, ent.IsNotFound(err))
	}

	// Nil cache client remains safe on Upsert/UpdateAccessKey/Delete.
	nilCachePolicy := NewStoragePolicyClient(f.client, nil)
	_, err = nilCachePolicy.Upsert(ctx, pAK)
	require.NoError(t, err)
	require.NoError(t, nilCachePolicy.UpdateAccessKey(ctx, pAK, "ak-2"))
}
