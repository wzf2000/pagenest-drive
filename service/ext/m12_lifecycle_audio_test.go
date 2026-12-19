package ext

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"github.com/wzf2000/pagenest-drive/inventory"
	"github.com/wzf2000/pagenest-drive/inventory/types"
	"github.com/wzf2000/pagenest-drive/pkg/hashid"
	"github.com/wzf2000/pagenest-drive/pkg/logging"
)

func TestM12AudioReadingProgressAndHub(t *testing.T) {
	dep, userA, _ := setupM6Fixture(t)
	ctx := m6UserCtx(dep, userA)
	require.NoError(t, inventory.EnsureReadingSchemaExtensions(ctx, logging.NewConsoleLogger(logging.LevelError), dep.DBClient()))

	pos := 125.0
	dur := 600.0
	saved, err := UpsertReadingProgress(ctx, &UpsertReadingProgressInput{
		FileID:      "aud_ep1",
		FileName:    "Episode-01.mp3",
		FileURI:     "cloudreve://my/Podcasts/Episode-01.mp3",
		Kind:        "audio",
		Percent:     21,
		PositionSec: &pos,
		DurationSec: &dur,
		UpdatedAt:   1000,
	})
	require.NoError(t, err)
	require.Equal(t, "audio", saved.Kind)
	require.Equal(t, 21, saved.Percent)

	// Older LWW timestamp must not overwrite newer progress.
	oldPos := 10.0
	lww, err := UpsertReadingProgress(ctx, &UpsertReadingProgressInput{
		FileID:      "aud_ep1",
		FileName:    "Episode-01.mp3",
		FileURI:     "cloudreve://my/Podcasts/Episode-01.mp3",
		Kind:        "audio",
		Percent:     2,
		PositionSec: &oldPos,
		DurationSec: &dur,
		UpdatedAt:   500,
	})
	require.NoError(t, err)
	require.Equal(t, int64(1000), lww.UpdatedAt)
	require.Equal(t, 125.0, *lww.PositionSec)

	hub, err := GetReadingHub(ctx, 10)
	require.NoError(t, err)
	require.Len(t, hub.ContinueReading, 1)
	require.Equal(t, "audio", hub.ContinueReading[0].Kind)
	require.Equal(t, "02:05 / 10:00", hub.ContinueReading[0].LocationSummary)
}

func TestM12LifecycleEngineCRUDDryRunAndSafetyBoundaries(t *testing.T) {
	dep, adminUser, _ := setupM6Fixture(t)
	ctx := m6UserCtx(dep, adminUser)
	logger := logging.NewConsoleLogger(logging.LevelError)
	require.NoError(t, inventory.EnsureLifecycleSchemaExtensions(ctx, logger, dep.DBClient()))

	db := dep.DBClient()
	// Create a secondary local policy and a remote S3 policy for migration tests.
	dstDir := filepath.Join(t.TempDir(), "cold-tier")
	coldPolicy, err := db.StoragePolicy.Create().
		SetName("Cold Local").
		SetType(types.PolicyTypeLocal).
		SetDirNameRule(filepath.ToSlash(dstDir)).
		SetFileNameRule("{uuid}_{originname}").
		Save(ctx)
	require.NoError(t, err)

	s3Policy, err := db.StoragePolicy.Create().
		SetName("External S3").
		SetType(types.PolicyTypeS3).
		Save(ctx)
	require.NoError(t, err)

	// Reject /vault prefix in policy filter.
	_, err = CreateLifecyclePolicy(ctx, &UpsertLifecyclePolicyInput{
		Name:     "Unsafe vault rule",
		Enabled:  false,
		RuleType: inventory.LifecycleRuleStorageTierMigrate,
		Filter: LifecycleFilter{
			PathPrefix:     "/vault/private",
			TargetPolicyID: coldPolicy.ID,
		},
	})
	require.Error(t, err)

	// Reject invalid cron expression.
	_, err = CreateLifecyclePolicy(ctx, &UpsertLifecyclePolicyInput{
		Name:         "Bad cron",
		RuleType:     inventory.LifecycleRuleTrashCleanup,
		ScheduleCron: "not-a-cron",
	})
	require.Error(t, err)

	// 1. Expired & exhausted share cleanup (dry-run vs live).
	_, err = CLIMkdir(ctx, &CLIMkdirInput{Path: "/Docs"})
	require.NoError(t, err)
	_, err = CLIMkdir(ctx, &CLIMkdirInput{Path: "/vault"})
	require.NoError(t, err)
	docActive := uploadTestMarkdown(t, ctx, dep, "/Docs/keep.md", "hello cold tier")
	uploadTestMarkdown(t, ctx, dep, "/Docs/trashme.md", "bye trash")
	uploadTestMarkdown(t, ctx, dep, "/vault/secret.enc", "never migrate vault")

	activeFileID, err := dep.HashIDEncoder().Decode(docActive.File.ID, hashid.FileID)
	require.NoError(t, err)

	now := time.Now().UTC()
	past := now.Add(-48 * time.Hour)
	future := now.Add(48 * time.Hour)
	zero := 0

	expiredShare, err := db.Share.Create().
		SetExpires(past).
		SetFileID(activeFileID).
		SetUserID(adminUser.ID).
		Save(ctx)
	require.NoError(t, err)
	exhaustedShare, err := db.Share.Create().
		SetExpires(future).
		SetRemainDownloads(zero).
		SetFileID(activeFileID).
		SetUserID(adminUser.ID).
		Save(ctx)
	require.NoError(t, err)
	validShare, err := db.Share.Create().
		SetExpires(future).
		SetFileID(activeFileID).
		SetUserID(adminUser.ID).
		Save(ctx)
	require.NoError(t, err)

	sharePolicy, err := CreateLifecyclePolicy(ctx, &UpsertLifecyclePolicyInput{
		Name:     "Cleanup expired shares",
		Enabled:  false,
		RuleType: inventory.LifecycleRuleExpiredShareCleanup,
		Filter: LifecycleFilter{
			IncludeExhaustedShares: true,
		},
	})
	require.NoError(t, err)

	shareDry, err := ExecuteLifecyclePolicy(ctx, sharePolicy.ID, true, WithLifecycleNowFunc(func() time.Time { return now }))
	require.NoError(t, err)
	require.True(t, shareDry.DryRun)
	require.Equal(t, int64(2), shareDry.MatchedCount)
	require.Equal(t, int64(0), shareDry.AffectedCount)

	// Dry-run must keep all 3 shares intact.
	countBefore, err := db.Share.Query().Count(ctx)
	require.NoError(t, err)
	require.Equal(t, 3, countBefore)

	shareLive, err := ExecuteLifecyclePolicy(ctx, sharePolicy.ID, false, WithLifecycleNowFunc(func() time.Time { return now }))
	require.NoError(t, err)
	require.Equal(t, int64(2), shareLive.AffectedCount)

	remainingShares, err := db.Share.Query().All(ctx)
	require.NoError(t, err)
	require.Len(t, remainingShares, 1)
	require.Equal(t, validShare.ID, remainingShares[0].ID)
	_ = expiredShare
	_ = exhaustedShare

	// 2. Trash cleanup only removes trashed files and keeps active files safe.
	_, err = CLIRm(ctx, "/Docs/trashme.md", false)
	require.NoError(t, err)

	trashPolicy, err := CreateLifecyclePolicy(ctx, &UpsertLifecyclePolicyInput{
		Name:     "Clean trash",
		Enabled:  false,
		RuleType: inventory.LifecycleRuleTrashCleanup,
		Filter:   LifecycleFilter{OlderThanDays: 0},
	})
	require.NoError(t, err)

	trashDry, err := ExecuteLifecyclePolicy(ctx, trashPolicy.ID, true, WithLifecycleNowFunc(func() time.Time { return now }))
	require.NoError(t, err)
	require.Equal(t, int64(1), trashDry.MatchedCount)
	require.Equal(t, int64(0), trashDry.AffectedCount)
	require.Equal(t, "trashme.md", trashDry.Summary.Samples[0].Name)

	trashLive, err := ExecuteLifecyclePolicy(ctx, trashPolicy.ID, false, WithLifecycleNowFunc(func() time.Time { return now }))
	require.NoError(t, err)
	require.Equal(t, int64(1), trashLive.AffectedCount)

	// Active file /Docs/keep.md must remain untouched.
	keepStill, err := db.File.Get(ctx, activeFileID)
	require.NoError(t, err)
	require.Equal(t, "keep.md", keepStill.Name)

	// 3. Storage tier migrate (local -> local) excludes /vault and preserves data integrity.
	migratePolicy, err := CreateLifecyclePolicy(ctx, &UpsertLifecyclePolicyInput{
		Name:     "Migrate docs to cold local",
		Enabled:  false,
		RuleType: inventory.LifecycleRuleStorageTierMigrate,
		Filter: LifecycleFilter{
			TargetPolicyID: coldPolicy.ID,
			Extensions:     []string{"md", "enc"},
		},
	})
	require.NoError(t, err)

	migDry, err := ExecuteLifecyclePolicy(ctx, migratePolicy.ID, true, WithLifecycleNowFunc(func() time.Time { return now }))
	require.NoError(t, err)
	require.Equal(t, int64(1), migDry.MatchedCount)
	require.Equal(t, int64(1), migDry.Summary.SkippedReasons["vault_excluded"])

	migLive, err := ExecuteLifecyclePolicy(ctx, migratePolicy.ID, false, WithLifecycleNowFunc(func() time.Time { return now }))
	require.NoError(t, err)
	require.Equal(t, int64(1), migLive.AffectedCount)
	require.Equal(t, int64(len("hello cold tier")), migLive.ReclaimedBytes)

	migratedFile, err := db.File.Query().Where().All(ctx)
	require.NoError(t, err)
	var updatedKeep *struct {
		policyID int
		source   string
	}
	for _, mf := range migratedFile {
		if mf.ID == activeFileID {
			e, eErr := db.Entity.Get(ctx, mf.PrimaryEntity)
			require.NoError(t, eErr)
			updatedKeep = &struct {
				policyID int
				source   string
			}{policyID: e.StoragePolicyEntities, source: e.Source}
		}
	}
	require.NotNil(t, updatedKeep)
	require.Equal(t, coldPolicy.ID, updatedKeep.policyID)
	diskBytes, err := os.ReadFile(updatedKeep.source)
	require.NoError(t, err)
	require.Equal(t, "hello cold tier", string(diskBytes))

	// 4. Unsupported driver pair (local -> s3) skips safely without mutating source.
	s3MigratePolicy, err := CreateLifecyclePolicy(ctx, &UpsertLifecyclePolicyInput{
		Name:     "Try local to S3",
		Enabled:  false,
		RuleType: inventory.LifecycleRuleStorageTierMigrate,
		Filter:   LifecycleFilter{TargetPolicyID: s3Policy.ID},
	})
	require.NoError(t, err)
	s3Dry, err := ExecuteLifecyclePolicy(ctx, s3MigratePolicy.ID, false, WithLifecycleNowFunc(func() time.Time { return now }))
	require.NoError(t, err)
	require.Equal(t, int64(0), s3Dry.AffectedCount)
	require.Equal(t, int64(1), s3Dry.Summary.SkippedReasons["unsupported_driver_pair_local_to_s3"])

	// Verify run history & policy deletion preserves runs.
	runsRes, err := ListLifecycleRuns(ctx, migratePolicy.ID, 1, 10)
	require.NoError(t, err)
	require.Equal(t, 2, runsRes.Pagination.TotalItems)
	require.NoError(t, DeleteLifecyclePolicy(ctx, migratePolicy.ID))
	runsAfterDel, err := ListLifecycleRuns(ctx, migratePolicy.ID, 1, 10)
	require.NoError(t, err)
	require.Equal(t, 2, runsAfterDel.Pagination.TotalItems)
}
