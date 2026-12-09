package inventory

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/cloudreve/Cloudreve/v4/ent/sharedspacemember"
	"github.com/cloudreve/Cloudreve/v4/ent/shareaccesslog"
	"github.com/cloudreve/Cloudreve/v4/inventory/types"
	"github.com/cloudreve/Cloudreve/v4/pkg/conf"
	"github.com/stretchr/testify/require"
)

func TestSpaceLastManagerProtectionAndMemberLifecycle(t *testing.T) {
	ctx := context.Background()
	f := newEXTAccessFixture(t)
	sc := NewSpaceClient(f.client, conf.SQLiteDB)

	created, err := sc.Create(ctx, &CreateSpaceParams{
		Name:            "Design Library",
		Slug:            "design-library",
		Description:     "Shared editorial assets",
		Color:           "#355848",
		CreatorID:       f.owner.ID,
		StoragePolicyID: f.policy.ID,
		StorageQuota:    1024 * 1024,
	})
	require.NoError(t, err)
	require.Equal(t, "design-library", created.Slug)
	require.Greater(t, created.RootFileID, 0)

	creatorMember, err := sc.GetMember(ctx, created.ID, f.owner.ID)
	require.NoError(t, err)
	require.Equal(t, sharedspacemember.RoleManager, creatorMember.Role)

	// Sole manager cannot be removed or demoted.
	err = sc.RemoveMember(ctx, created.ID, f.owner.ID)
	require.ErrorIs(t, err, ErrLastSpaceManager)

	_, err = sc.UpdateMemberRole(ctx, created.ID, f.owner.ID, sharedspacemember.RoleEditor)
	require.ErrorIs(t, err, ErrLastSpaceManager)

	_, err = sc.UpsertMember(ctx, created.ID, f.owner.ID, sharedspacemember.RoleViewer, &f.owner.ID)
	require.ErrorIs(t, err, ErrLastSpaceManager)

	// Add recipient as editor, promote to manager, then demote & remove owner cleanly.
	_, err = sc.UpsertMember(ctx, created.ID, f.recipient.ID, sharedspacemember.RoleEditor, &f.owner.ID)
	require.NoError(t, err)

	_, err = sc.UpdateMemberRole(ctx, created.ID, f.recipient.ID, sharedspacemember.RoleManager)
	require.NoError(t, err)

	_, err = sc.UpdateMemberRole(ctx, created.ID, f.owner.ID, sharedspacemember.RoleViewer)
	require.NoError(t, err)
	require.NoError(t, sc.RemoveMember(ctx, created.ID, f.owner.ID))

	// Now recipient is the sole manager and must be protected.
	require.ErrorIs(t, sc.RemoveMember(ctx, created.ID, f.recipient.ID), ErrLastSpaceManager)
	_, err = sc.UpdateMemberRole(ctx, created.ID, f.recipient.ID, sharedspacemember.RoleEditor)
	require.ErrorIs(t, err, ErrLastSpaceManager)

	// Re-inviting previously removed owner succeeds without unique constraint conflicts.
	reinvited, err := sc.UpsertMember(ctx, created.ID, f.owner.ID, sharedspacemember.RoleEditor, &f.recipient.ID)
	require.NoError(t, err)
	require.Equal(t, sharedspacemember.RoleEditor, reinvited.Role)
}

func TestSpaceRootIsolatedFromPersonalTrashAndDeleteCleanup(t *testing.T) {
	ctx := context.Background()
	f := newEXTAccessFixture(t)
	sc := NewSpaceClient(f.client, conf.SQLiteDB)
	fc := NewFileClient(f.client, conf.SQLiteDB, f.hasher)

	sp, err := sc.Create(ctx, &CreateSpaceParams{
		Name:            "Isolated Space",
		Slug:            "isolated-space",
		CreatorID:       f.owner.ID,
		StoragePolicyID: f.policy.ID,
	})
	require.NoError(t, err)

	rootFile, err := fc.GetByID(ctx, sp.RootFileID)
	require.NoError(t, err)

	subFolder, err := fc.CreateFolder(ctx, rootFile, &CreateFolderParameters{
		Owner: f.owner.ID,
		Name:  "briefs",
	})
	require.NoError(t, err)

	_, _, _, err = fc.CreateFile(ctx, subFolder, &CreateFileParameters{
		FileType:        types.FileTypeFile,
		Name:            "note.md",
		StoragePolicyID: f.policy.ID,
		EntityParameters: &EntityParameters{
			Importing:       true,
			EntityType:      types.EntityTypeVersion,
			Source:          "spaces/note.md",
			Size:            42,
			StoragePolicyID: f.policy.ID,
		},
	})
	require.NoError(t, err)

	// Personal trash query (roots = nil) MUST NOT surface space roots.
	trashRes, err := fc.GetChildFiles(ctx, &ListFileParameters{
		PaginationArgs: &PaginationArgs{Page: 0, PageSize: 100},
	}, f.owner.ID, nil)
	require.NoError(t, err)
	for _, item := range trashRes.Files {
		require.NotEqual(t, sp.RootFileID, item.ID, "space root leaked into personal trash query")
	}

	// Verify subtree stats and clean space deletion.
	subtree, stats, err := sc.CollectSubtreeFiles(ctx, sp.RootFileID)
	require.NoError(t, err)
	require.Len(t, subtree, 3)
	require.Equal(t, 1, stats.FileCount)
	require.Equal(t, int64(42), stats.UsedBytes)

	detachedRootID, err := sc.Delete(ctx, sp.ID)
	require.NoError(t, err)
	require.Equal(t, sp.RootFileID, detachedRootID)

	_, err = sc.GetByID(ctx, sp.ID)
	require.ErrorIs(t, err, ErrSpaceNotFound)

	// Delete detached file subtree cleanly with storage accounting.
	_, diff, err := fc.Delete(ctx, subtree, &types.EntityRecycleOption{})
	require.NoError(t, err)
	require.Equal(t, int64(-42), diff[f.owner.ID])
}

func TestShareConsumeBurnDownloadConcurrencyAndUpsertPreservation(t *testing.T) {
	ctx := context.Background()
	f := newEXTAccessFixture(t)

	created := f.create(t, nil)
	_, err := f.shares.UpdateDeliveryProps(ctx, created.ID, f.owner.ID, false, UpdateShareDeliveryParams{
		DeliveryMode:     types.ShareDeliveryModeReading,
		WatermarkEnabled: true,
		WatermarkText:    "{viewer} · {date}",
		BurnAfterReading: true,
		NotifyOnDownload: true,
	})
	require.NoError(t, err)

	// Legacy Upsert without HasDelivery preserves delivery configuration.
	updated, err := f.shares.Upsert(ctx, &CreateShareParams{
		Existed:     created,
		OwnerID:     f.owner.ID,
		FileID:      f.source.ID,
		HasDelivery: false,
		Props: &types.ShareProps{
			ShareView:  true,
			ShowReadMe: true,
		},
	})
	require.NoError(t, err)
	require.Equal(t, types.ShareDeliveryModeReading, updated.Props.DeliveryMode)
	require.True(t, updated.Props.WatermarkEnabled)
	require.Equal(t, "{viewer} · {date}", updated.Props.WatermarkText)
	require.True(t, updated.Props.BurnAfterReading)
	require.True(t, updated.Props.NotifyOnDownload)

	// Concurrently consuming burn-after-reading allows strictly one download.
	const racers = 8
	observed := f.reload(t, created.ID)
	start := make(chan struct{})
	results := make(chan error, racers)
	for range racers {
		go func() {
			<-start
			results <- f.shares.ConsumeBurnDownload(ctx, observed)
		}()
	}
	close(start)

	okCount, expiredCount := 0, 0
	for range racers {
		err := <-results
		switch {
		case err == nil:
			okCount++
		case errors.Is(err, ErrShareLinkExpired):
			expiredCount++
		default:
			t.Fatalf("unexpected error during concurrent burn: %v", err)
		}
	}
	require.Equal(t, 1, okCount)
	require.Equal(t, racers-1, expiredCount)

	finalShare := f.reload(t, created.ID)
	require.Equal(t, 1, finalShare.Downloads)
	require.NotNil(t, finalShare.RemainDownloads)
	require.Equal(t, 0, *finalShare.RemainDownloads)
	require.ErrorIs(t, IsShareExpired(finalShare), ErrShareLinkExpired)
}

func TestShareAccessLogAnalyticsAggregation(t *testing.T) {
	ctx := context.Background()
	f := newEXTAccessFixture(t)
	s := f.create(t, nil)
	logs := NewShareAccessLogClient(f.client, conf.SQLiteDB)

	viewerID := f.recipient.ID
	events := []RecordShareAccessParams{
		{ShareID: s.ID, EventType: shareaccesslog.EventTypeView, VisitorIP: "198.51.100.1", UserAgent: "Browser/1.0", FileName: "doc.pdf"},
		{ShareID: s.ID, EventType: shareaccesslog.EventTypeView, VisitorIP: "198.51.100.2", UserAgent: "Browser/2.0", ViewerUserID: &viewerID, FileName: "doc.pdf"},
		{ShareID: s.ID, EventType: shareaccesslog.EventTypePreview, VisitorIP: "198.51.100.2", UserAgent: "Browser/2.0", FileName: "doc.pdf"},
		{ShareID: s.ID, EventType: shareaccesslog.EventTypeDownload, VisitorIP: "198.51.100.1", UserAgent: "Browser/1.0", FileName: "doc.pdf"},
		{ShareID: s.ID, EventType: shareaccesslog.EventTypeBurn, VisitorIP: "198.51.100.1", UserAgent: "Browser/1.0", FileName: "doc.pdf"},
	}
	for i := range events {
		require.NoError(t, logs.Record(ctx, &events[i]))
	}

	analytics, err := logs.GetAnalytics(ctx, s.ID, 7, 3)
	require.NoError(t, err)
	require.Equal(t, int64(2), analytics.TotalViews)
	require.Equal(t, int64(1), analytics.TotalPreviews)
	require.Equal(t, int64(1), analytics.TotalDownloads)
	require.Equal(t, int64(1), analytics.TotalBurns)
	require.Equal(t, int64(2), analytics.UniqueIPs)
	require.Len(t, analytics.DailyTrend, 7)
	require.Len(t, analytics.RecentLogs, 3)

	today := time.Now().UTC().Format("2006-01-02")
	lastDay := analytics.DailyTrend[len(analytics.DailyTrend)-1]
	require.Equal(t, today, lastDay.Date)
	require.Equal(t, int64(2), lastDay.Views)
	require.Equal(t, int64(1), lastDay.Downloads)
	require.Equal(t, int64(1), lastDay.Previews)
}
