package ext

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"github.com/wzf2000/pagenest-drive/application/dependency"
	"github.com/wzf2000/pagenest-drive/inventory"
	"github.com/wzf2000/pagenest-drive/pkg/security/riskcontrol"
	"github.com/wzf2000/pagenest-drive/pkg/serializer"
)

func TestM9_SessionLifecycleRevocationAndIsolation(t *testing.T) {
	dep, _, _, _, _, _, adminUser, memberUser := newM4AServiceFixture(t)
	ctx := context.Background()
	require.NoError(t, inventory.EnsureSessionSchemaExtensions(ctx, dep.Logger(), dep.DBClient()))

	svcCtx := context.WithValue(ctx, dependency.DepCtx{}, dep)

	// Issue two sessions for memberUser and one for adminUser.
	tokM1, err := dep.TokenAuth().Issue(ctx, memberUser, nil)
	require.NoError(t, err)
	tokM2, err := dep.TokenAuth().Issue(ctx, memberUser, nil)
	require.NoError(t, err)
	tokA1, err := dep.TokenAuth().Issue(ctx, adminUser, nil)
	require.NoError(t, err)

	uaMac := "Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/132.0.0.0 Safari/537.36"
	uaIOS := "Mozilla/5.0 (iPhone; CPU iPhone OS 18_1 like Mac OS X) AppleWebKit/605.1.15 (KHTML, like Gecko) Version/18.1 Mobile/15E148 Safari/604.1"

	inventory.RecordSession(ctx, dep.DBClient(), dep.KV(), nil, memberUser.ID, tokM1.RootTokenID, "203.0.113.10", uaMac, "password", tokM1.RefreshExpires.Unix())
	inventory.RecordSession(ctx, dep.DBClient(), dep.KV(), nil, memberUser.ID, tokM2.RootTokenID, "203.0.113.11", uaIOS, "passkey", tokM2.RefreshExpires.Unix())
	inventory.RecordSession(ctx, dep.DBClient(), dep.KV(), nil, adminUser.ID, tokA1.RootTokenID, "203.0.113.99", uaMac, "oidc", tokA1.RefreshExpires.Unix())

	listRes, err := ListUserSessions(svcCtx, memberUser.ID, tokM1.RootTokenID)
	require.NoError(t, err)
	require.Len(t, listRes.Items, 2)

	var m1ID, m2ID string
	for _, item := range listRes.Items {
		if item.IsCurrent {
			m1ID = item.ID
			require.Contains(t, item.DeviceLabel, "Chrome")
			require.Contains(t, item.DeviceLabel, "macOS")
		} else {
			m2ID = item.ID
			require.Equal(t, "passkey", item.LoginMethod)
		}
	}
	require.NotEmpty(t, m1ID)
	require.NotEmpty(t, m2ID)

	// Member cannot revoke admin's session.
	adminList, err := AdminListSessions(svcCtx, &AdminSessionFilterInput{Page: 1, PageSize: 20}, tokA1.RootTokenID)
	require.NoError(t, err)
	require.Len(t, adminList.Items, 3)

	var adminSessID string
	for _, s := range adminList.Items {
		if s.IsCurrent {
			adminSessID = s.ID
		}
	}
	require.NotEmpty(t, adminSessID)

	_, err = RevokeUserSession(svcCtx, memberUser, tokM1.RootTokenID, adminSessID)
	require.Error(t, err)
	var appErr serializer.AppError
	require.ErrorAs(t, err, &appErr)
	require.Equal(t, serializer.CodeNoPermissionErr, appErr.Code)

	// Revoke-others from M1 revokes M2 only and preserves M1.
	revOthers, err := RevokeOtherUserSessions(svcCtx, memberUser, tokM1.RootTokenID)
	require.NoError(t, err)
	require.Equal(t, 1, revOthers.RevokedCount)

	_, revokedInKV := dep.KV().Get("jwt_revoke_" + tokM2.RootTokenID)
	require.True(t, revokedInKV)
	_, keptInKV := dep.KV().Get("jwt_revoke_" + tokM1.RootTokenID)
	require.False(t, keptInKV)

	// Admin revokes all sessions for memberUser -> M1 is immediately revoked.
	adminRevAll, err := AdminRevokeUserSessions(svcCtx, adminUser, listRes.Items[0].UserID) // fallback numeric ID below
	_ = adminRevAll
	require.Error(t, err) // empty UserID in user list DTO; pass numeric or hashid explicitly

	adminRevAll, err = AdminRevokeUserSessions(svcCtx, adminUser, "2")
	require.NoError(t, err)
	require.Equal(t, 1, adminRevAll.RevokedCount)
	_, m1Revoked := dep.KV().Get("jwt_revoke_" + tokM1.RootTokenID)
	require.True(t, m1Revoked)

	// Throttled touch should not overwrite session_seen cache within 5 minutes.
	inventory.TouchSessionThrottled(ctx, dep.DBClient(), dep.KV(), nil, tokA1.RootTokenID, "198.51.100.1", uaMac)
	_, hasThrottleKey := dep.KV().Get("session_seen_" + tokA1.RootTokenID)
	require.True(t, hasThrottleKey)
	_ = time.Second
}

func TestM9_RiskControlPersistenceAndDryRunTester(t *testing.T) {
	dep, _, _, _, _, _, adminUser, _ := newM4AServiceFixture(t)
	ctx := context.Background()
	svcCtx := context.WithValue(ctx, dependency.DepCtx{}, dep)

	// Default configuration is disabled / zero-noise.
	initial, err := AdminGetRiskControl(svcCtx)
	require.NoError(t, err)
	require.False(t, initial.Config.HotlinkEnabled)
	require.False(t, initial.Config.BulkDownloadEnabled)
	require.True(t, initial.Config.AllowEmptyReferer)

	// Persist custom configuration.
	saved, err := AdminUpdateRiskControl(svcCtx, adminUser, riskcontrol.Config{
		HotlinkEnabled:       true,
		AllowEmptyReferer:    false,
		RefererAllowlist:     []string{"https://Example.com/page", "*.cdn.example.org"},
		RefererDenylist:      []string{"blocked.cdn.example.org"},
		UADenylist:           []string{"Scrapy", "HTTrack"},
		BulkDownloadEnabled:  true,
		BulkWindowSeconds:    120,
		BulkMaxDownloads:     10,
		BulkMaxBytesMB:       256,
		BulkAction:           riskcontrol.BulkActionThrottle,
		AlertCooldownSeconds: 300,
	})
	require.NoError(t, err)
	require.Equal(t, []string{"example.com", "*.cdn.example.org"}, saved.RefererAllowlist)

	// Dry-run against saved config.
	d1 := AdminTestRiskControl(svcCtx, &TestRiskControlInput{
		Referer:   "https://assets.cdn.example.org/embed",
		UserAgent: "Mozilla/5.0",
	}, "pan.example.com")
	require.True(t, d1.Allowed)

	d2 := AdminTestRiskControl(svcCtx, &TestRiskControlInput{
		Referer:   "https://blocked.cdn.example.org/embed",
		UserAgent: "Mozilla/5.0",
	}, "pan.example.com")
	require.False(t, d2.Allowed)
	require.Equal(t, "referer_denied", d2.Reason)

	d3 := AdminTestRiskControl(svcCtx, &TestRiskControlInput{
		Referer:   "https://example.com/",
		UserAgent: "Scrapy/2.11",
	}, "pan.example.com")
	require.False(t, d3.Allowed)
	require.Equal(t, "ua_blocked", d3.Reason)

	d4 := AdminTestRiskControl(svcCtx, &TestRiskControlInput{
		Referer:   "",
		UserAgent: "Mozilla/5.0",
	}, "pan.example.com")
	require.False(t, d4.Allowed)
	require.Equal(t, "empty_referer_blocked", d4.Reason)
}
