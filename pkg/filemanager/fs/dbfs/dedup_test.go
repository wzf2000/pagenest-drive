package dbfs

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"testing"
	"time"

	"github.com/wzf2000/pagenest-drive/ent"
	"github.com/wzf2000/pagenest-drive/ent/entity"
	"github.com/wzf2000/pagenest-drive/ent/user"
	"github.com/wzf2000/pagenest-drive/inventory"
	"github.com/wzf2000/pagenest-drive/inventory/types"
	"github.com/wzf2000/pagenest-drive/pkg/boolset"
	"github.com/wzf2000/pagenest-drive/pkg/cache"
	"github.com/wzf2000/pagenest-drive/pkg/conf"
	"github.com/wzf2000/pagenest-drive/pkg/filemanager/fs"
	"github.com/wzf2000/pagenest-drive/pkg/hashid"
	"github.com/gofrs/uuid"
	"github.com/stretchr/testify/require"
)

func newDBFSForUser(t *testing.T, f *davDatabaseFixture, u *ent.User) *DBFS {
	t.Helper()
	return NewDatabaseFS(u, inventory.NewFileClient(f.client, conf.SQLiteDB, f.hasher), nil, f.logger, f.locks, davTestSettings{}, inventory.NewStoragePolicyClient(f.client, nil), f.hasher, inventory.NewUserClient(f.client), cache.NewMemoStore("", f.logger), cache.NewMemoStore("", f.logger), nil).(*DBFS)
}

func dbfsTestSHA256(data []byte) string {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

func TestDBFSPrepareAndCompleteUploadDedupSecurity(t *testing.T) {
	ctx := context.Background()
	f := newDAVDatabaseFixture(t)
	payload := []byte("dbfs-dedup-verified-content-123456")
	digest := dbfsTestSHA256(payload)

	// 1. Seed a normal completed upload and persist verified SHA-256 on CompleteUpload.
	db := f.databaseFS()
	defer db.Recycle()

	session1, err := db.PrepareUpload(ctx, &fs.UploadRequest{Props: &fs.UploadProps{
		Uri:             davURI(t, "/first.bin"),
		Size:            int64(len(payload)),
		UploadSessionID: uuid.Must(uuid.NewV4()).String(),
		ExpireAt:        time.Now().Add(time.Hour),
		ContentSHA256:   "0000000000000000000000000000000000000000000000000000000000000000", // forged miss must NEVER be trusted
	}})
	require.NoError(t, err)
	require.False(t, session1.InstantUpload)

	// Server computes verified hash before CompleteUpload commits.
	session1.VerifiedContentSHA256 = digest
	completed1, err := db.CompleteUpload(ctx, session1)
	require.NoError(t, err)
	require.Equal(t, digest, completed1.PrimaryEntity().Model().ContentSha256)

	// Ensure the forged hash on session1 did NOT poison the database.
	forgedCount, err := f.client.Entity.Query().
		Where(entity.ContentSha256("0000000000000000000000000000000000000000000000000000000000000000")).
		Count(ctx)
	require.NoError(t, err)
	require.Zero(t, forgedCount)

	// 2. Same-policy instant upload hit increments reference_count and charges logical quota without creating a second entity.
	session2, err := db.PrepareUpload(ctx, &fs.UploadRequest{Props: &fs.UploadProps{
		Uri:             davURI(t, "/instant-copy.bin"),
		Size:            int64(len(payload)),
		UploadSessionID: uuid.Must(uuid.NewV4()).String(),
		ExpireAt:        time.Now().Add(time.Hour),
		ContentSHA256:   digest,
	}})
	require.NoError(t, err)
	require.True(t, session2.InstantUpload)
	require.Equal(t, completed1.PrimaryEntityID(), session2.EntityID)

	totalEntities, err := f.client.Entity.Query().Count(ctx)
	require.NoError(t, err)
	require.Equal(t, 1, totalEntities)

	sharedEntity, err := f.client.Entity.Get(ctx, session2.EntityID)
	require.NoError(t, err)
	require.Equal(t, 2, sharedEntity.ReferenceCount)

	ownerAfterDedup, err := f.client.User.Get(ctx, f.user.ID)
	require.NoError(t, err)
	require.Equal(t, int64(len(payload)*2), ownerAfterDedup.Storage)

	// 3. Wrong size or forged hash MUST NOT hit instant upload.
	wrongSizeSession, err := db.PrepareUpload(ctx, &fs.UploadRequest{Props: &fs.UploadProps{
		Uri:             davURI(t, "/wrong-size.bin"),
		Size:            int64(len(payload)) + 5,
		UploadSessionID: uuid.Must(uuid.NewV4()).String(),
		ExpireAt:        time.Now().Add(time.Hour),
		ContentSHA256:   digest,
	}})
	require.NoError(t, err)
	require.False(t, wrongSizeSession.InstantUpload)
	_, err = db.CancelUploadSession(ctx, wrongSizeSession.Props.Uri, wrongSizeSession.Props.UploadSessionID, wrongSizeSession)
	require.NoError(t, err)

	// 4. Cross-policy rejection: entity belongs to policy 1, user trying second policy must NOT reuse across policies.
	policy2, err := f.client.StoragePolicy.Create().SetName("Policy2").SetType("local").Save(ctx)
	require.NoError(t, err)
	group2, err := f.client.Group.Create().
		SetName("Group2").
		SetMaxStorage(1024 * 1024).
		SetPermissions(&boolset.BooleanSet{}).
		SetSettings(&types.GroupSetting{MaxWalkedFiles: 1000}).
		SetStoragePolicyID(policy2.ID).
		Save(ctx)
	require.NoError(t, err)
	user2, err := f.client.User.Create().
		SetEmail("user2@example.test").
		SetNick("user2").
		SetStatus(user.StatusActive).
		SetGroup(group2).
		Save(ctx)
	require.NoError(t, err)
	user2, err = f.client.User.Query().Where(user.ID(user2.ID)).WithGroup(func(q *ent.GroupQuery) { q.WithStoragePolicies() }).Only(ctx)
	require.NoError(t, err)
	_, err = f.client.File.Create().SetName("").SetType(int(types.FileTypeFolder)).SetOwner(user2).Save(ctx)
	require.NoError(t, err)

	db2 := newDBFSForUser(t, f, user2)
	defer db2.Recycle()
	crossSession, err := db2.PrepareUpload(ctx, &fs.UploadRequest{Props: &fs.UploadProps{
		Uri:             davURI(t, "/cross-policy.bin"),
		Size:            int64(len(payload)),
		UploadSessionID: uuid.Must(uuid.NewV4()).String(),
		ExpireAt:        time.Now().Add(time.Hour),
		ContentSHA256:   digest,
	}})
	require.NoError(t, err)
	require.False(t, crossSession.InstantUpload)
	_, err = db2.CancelUploadSession(ctx, crossSession.Props.Uri, crossSession.Props.UploadSessionID, crossSession)
	require.NoError(t, err)

	// 5. Over-quota user must be rejected even when matching verified entity exists on same policy!
	require.NoError(t, f.client.Group.UpdateOneID(f.user.GroupUsers).SetMaxStorage(int64(len(payload)*2)).Exec(ctx))
	reloadedUser, err := f.client.User.Query().Where(user.ID(f.user.ID)).WithGroup(func(q *ent.GroupQuery) { q.WithStoragePolicies() }).Only(ctx)
	require.NoError(t, err)
	dbOverQuota := newDBFSForUser(t, f, reloadedUser)
	defer dbOverQuota.Recycle()
	_, err = dbOverQuota.PrepareUpload(ctx, &fs.UploadRequest{Props: &fs.UploadProps{
		Uri:             davURI(t, "/over-quota.bin"),
		Size:            int64(len(payload)),
		UploadSessionID: uuid.Must(uuid.NewV4()).String(),
		ExpireAt:        time.Now().Add(time.Hour),
		ContentSHA256:   digest,
	}})
	require.ErrorIs(t, err, fs.ErrInsufficientCapacity)

	// 6. Unauthorized cross-user write into owner's path fails even with matching hash.
	reloadedOther, err := f.client.User.Create().
		SetEmail("attacker@example.test").
		SetNick("attacker").
		SetStatus(user.StatusActive).
		SetGroup(group2).
		Save(ctx)
	require.NoError(t, err)
	reloadedOther, err = f.client.User.Query().Where(user.ID(reloadedOther.ID)).WithGroup().Only(ctx)
	require.NoError(t, err)
	attackerRoot, err := f.client.File.Create().SetName("").SetType(int(types.FileTypeFolder)).SetOwner(reloadedOther).Save(ctx)
	require.NoError(t, err)
	_ = attackerRoot
	dbAttacker := newDBFSForUser(t, f, reloadedOther)
	defer dbAttacker.Recycle()
	ownerShareURI, err := fs.NewUriFromString("cloudreve://" + hashid.EncodeUserID(f.hasher, f.user.ID) + "/attack.bin")
	if err == nil {
		_, attackErr := dbAttacker.PrepareUpload(ctx, &fs.UploadRequest{Props: &fs.UploadProps{
			Uri:             ownerShareURI,
			Size:            int64(len(payload)),
			UploadSessionID: uuid.Must(uuid.NewV4()).String(),
			ExpireAt:        time.Now().Add(time.Hour),
			ContentSHA256:   digest,
		}})
		require.Error(t, attackErr)
	}

	// 7. Deleting one copy keeps shared entity alive with reference_count == 1; deleting the other makes it stale.
	stale, err := db.Delete(ctx, []*fs.URI{davURI(t, "/instant-copy.bin")})
	require.NoError(t, err)
	require.Empty(t, stale)

	sharedAfterOneDelete, err := f.client.Entity.Get(ctx, sharedEntity.ID)
	require.NoError(t, err)
	require.Equal(t, 1, sharedAfterOneDelete.ReferenceCount)

	stale2, err := db.Delete(ctx, []*fs.URI{davURI(t, "/first.bin")})
	require.NoError(t, err)
	require.Len(t, stale2, 1)
	require.Equal(t, sharedEntity.ID, stale2[0].ID())
}
