package inventory

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"entgo.io/ent/dialect/sql"
	"github.com/cloudreve/Cloudreve/v4/ent"
	"github.com/cloudreve/Cloudreve/v4/ent/file"
	"github.com/cloudreve/Cloudreve/v4/ent/schema"
	"github.com/cloudreve/Cloudreve/v4/ent/sharedspace"
	"github.com/cloudreve/Cloudreve/v4/ent/sharedspacemember"
	"github.com/cloudreve/Cloudreve/v4/ent/user"
	"github.com/cloudreve/Cloudreve/v4/inventory/types"
	"github.com/cloudreve/Cloudreve/v4/pkg/conf"
	"github.com/samber/lo"
)

const SpaceRootFolderPrefix = "__space_"

var (
	ErrSpaceNotFound       = errors.New("shared space not found")
	ErrSpaceSlugConflict   = errors.New("shared space slug already exists")
	ErrSpaceMemberNotFound = errors.New("shared space member not found")
	ErrLastSpaceManager    = errors.New("cannot remove or demote the last manager of a shared space")
)

type (
	SpaceClient interface {
		TxOperator
		Create(ctx context.Context, params *CreateSpaceParams) (*ent.SharedSpace, error)
		GetByID(ctx context.Context, id int) (*ent.SharedSpace, error)
		GetBySlug(ctx context.Context, slug string) (*ent.SharedSpace, error)
		Update(ctx context.Context, id int, params *UpdateSpaceParams) (*ent.SharedSpace, error)
		// Delete hard-deletes the space and its membership rows inside a transaction, returning the detached root file ID.
		Delete(ctx context.Context, id int) (int, error)
		ListByUser(ctx context.Context, userID int) ([]*ent.SharedSpace, error)
		GetMember(ctx context.Context, spaceID, userID int) (*ent.SharedSpaceMember, error)
		ListMembers(ctx context.Context, spaceID int) ([]*ent.SharedSpaceMember, error)
		UpsertMember(ctx context.Context, spaceID, userID int, role sharedspacemember.Role, invitedBy *int) (*ent.SharedSpaceMember, error)
		UpdateMemberRole(ctx context.Context, spaceID, userID int, role sharedspacemember.Role) (*ent.SharedSpaceMember, error)
		RemoveMember(ctx context.Context, spaceID, userID int) error
		CollectSubtreeFiles(ctx context.Context, rootFileID int) ([]*ent.File, *SpaceStats, error)
		ComputeSpaceStats(ctx context.Context, spaceID, rootFileID int) (*SpaceStats, error)
	}

	CreateSpaceParams struct {
		Name            string
		Slug            string
		Description     string
		Icon            string
		Color           string
		CreatorID       int
		StoragePolicyID int
		StorageQuota    int64
	}

	UpdateSpaceParams struct {
		Name         *string
		Description  *string
		Icon         *string
		Color        *string
		StorageQuota *int64
		Archived     *bool
	}

	SpaceStats struct {
		MemberCount int
		FileCount   int
		UsedBytes   int64
	}
)

// SpaceRoleRank orders shared space roles strictly from least to most privileged.
func SpaceRoleRank(role sharedspacemember.Role) int {
	switch role {
	case sharedspacemember.RoleViewer:
		return 1
	case sharedspacemember.RoleEditor:
		return 2
	case sharedspacemember.RoleManager:
		return 3
	default:
		return 0
	}
}

// NewSpaceClient constructs a SpaceClient backed by Ent.
func NewSpaceClient(client *ent.Client, dbType conf.DBType) SpaceClient {
	return &spaceClient{
		client:      client,
		maxSQLParam: sqlParamLimit(dbType),
	}
}

type spaceClient struct {
	client      *ent.Client
	maxSQLParam int
}

func (c *spaceClient) SetClient(newClient *ent.Client) TxOperator {
	return &spaceClient{client: newClient, maxSQLParam: c.maxSQLParam}
}

func (c *spaceClient) GetClient() *ent.Client {
	return c.client
}

func (c *spaceClient) Create(ctx context.Context, params *CreateSpaceParams) (*ent.SharedSpace, error) {
	if params == nil || params.CreatorID <= 0 || strings.TrimSpace(params.Name) == "" || strings.TrimSpace(params.Slug) == "" {
		return nil, fmt.Errorf("invalid create space parameters")
	}

	txClient, tx, txCtx, err := WithTx(ctx, c)
	if err != nil {
		return nil, err
	}
	defer func() { _ = Rollback(tx) }()

	if err := LockStorageUsers(txCtx, tx, params.CreatorID); err != nil {
		return nil, fmt.Errorf("failed to lock space creator: %w", err)
	}

	exists, err := txClient.client.SharedSpace.Query().
		Where(sharedspace.Slug(params.Slug)).
		Exist(txCtx)
	if err != nil {
		return nil, err
	}
	if exists {
		return nil, ErrSpaceSlugConflict
	}

	rootCreate := txClient.client.File.Create().
		SetOwnerID(params.CreatorID).
		SetType(int(types.FileTypeFolder)).
		SetName(SpaceRootFolderPrefix + params.Slug).
		SetIsSymbolic(false)
	if params.StoragePolicyID > 0 {
		rootCreate.SetStoragePoliciesID(params.StoragePolicyID)
	}
	rootFolder, err := rootCreate.Save(txCtx)
	if err != nil {
		if ent.IsConstraintError(err) {
			return nil, ErrSpaceSlugConflict
		}
		return nil, fmt.Errorf("failed to create space root folder: %w", err)
	}

	spCreate := txClient.client.SharedSpace.Create().
		SetName(params.Name).
		SetSlug(params.Slug).
		SetDescription(params.Description).
		SetIcon(params.Icon).
		SetColor(params.Color).
		SetRootFileID(rootFolder.ID).
		SetCreatorID(params.CreatorID).
		SetStorageQuota(max(int64(0), params.StorageQuota)).
		SetArchived(false)
	created, err := spCreate.Save(txCtx)
	if err != nil {
		if ent.IsConstraintError(err) {
			return nil, ErrSpaceSlugConflict
		}
		return nil, fmt.Errorf("failed to create shared space: %w", err)
	}

	if _, err := txClient.client.SharedSpaceMember.Create().
		SetSpaceID(created.ID).
		SetUserID(params.CreatorID).
		SetRole(sharedspacemember.RoleManager).
		Save(txCtx); err != nil {
		return nil, fmt.Errorf("failed to create space creator membership: %w", err)
	}

	if err := Commit(tx); err != nil {
		return nil, err
	}
	return c.GetByID(ctx, created.ID)
}

func (c *spaceClient) withSpaceEdges(q *ent.SharedSpaceQuery) *ent.SharedSpaceQuery {
	return q.WithCreator().WithRootFile().WithMembers(func(mq *ent.SharedSpaceMemberQuery) {
		mq.WithUser()
	})
}

func (c *spaceClient) GetByID(ctx context.Context, id int) (*ent.SharedSpace, error) {
	sp, err := c.withSpaceEdges(c.client.SharedSpace.Query().Where(sharedspace.ID(id))).Only(ctx)
	if err != nil {
		if ent.IsNotFound(err) {
			return nil, ErrSpaceNotFound
		}
		return nil, err
	}
	return sp, nil
}

func (c *spaceClient) GetBySlug(ctx context.Context, slug string) (*ent.SharedSpace, error) {
	sp, err := c.withSpaceEdges(c.client.SharedSpace.Query().Where(sharedspace.Slug(slug))).Only(ctx)
	if err != nil {
		if ent.IsNotFound(err) {
			return nil, ErrSpaceNotFound
		}
		return nil, err
	}
	return sp, nil
}

func (c *spaceClient) Update(ctx context.Context, id int, params *UpdateSpaceParams) (*ent.SharedSpace, error) {
	if params == nil {
		return c.GetByID(ctx, id)
	}
	u := c.client.SharedSpace.UpdateOneID(id).Where(sharedspace.DeletedAtIsNil())
	if params.Name != nil {
		u.SetName(*params.Name)
	}
	if params.Description != nil {
		u.SetDescription(*params.Description)
	}
	if params.Icon != nil {
		u.SetIcon(*params.Icon)
	}
	if params.Color != nil {
		u.SetColor(*params.Color)
	}
	if params.StorageQuota != nil {
		u.SetStorageQuota(max(int64(0), *params.StorageQuota))
	}
	if params.Archived != nil {
		u.SetArchived(*params.Archived)
	}
	updated, err := u.Save(ctx)
	if err != nil {
		if ent.IsNotFound(err) {
			return nil, ErrSpaceNotFound
		}
		return nil, err
	}
	return c.GetByID(ctx, updated.ID)
}

func (c *spaceClient) Delete(ctx context.Context, id int) (int, error) {
	txClient, tx, txCtx, err := WithTx(ctx, c)
	if err != nil {
		return 0, err
	}
	defer func() { _ = Rollback(tx) }()

	sp, err := txClient.client.SharedSpace.Query().
		Where(sharedspace.ID(id), storageQuotaCurrentRead).
		Unique(false).
		Only(txCtx)
	if err != nil {
		if ent.IsNotFound(err) {
			return 0, ErrSpaceNotFound
		}
		return 0, err
	}

	hardCtx := schema.SkipSoftDelete(txCtx)
	if _, err := txClient.client.SharedSpaceMember.Delete().
		Where(sharedspacemember.SpaceID(id)).
		Exec(hardCtx); err != nil {
		return 0, fmt.Errorf("failed to remove space members: %w", err)
	}

	affected, err := txClient.client.SharedSpace.Delete().
		Where(sharedspace.ID(id)).
		Exec(hardCtx)
	if err != nil {
		return 0, fmt.Errorf("failed to remove space row: %w", err)
	}
	if affected == 0 {
		return 0, ErrSpaceNotFound
	}

	if err := Commit(tx); err != nil {
		return 0, err
	}
	return sp.RootFileID, nil
}

func (c *spaceClient) ListByUser(ctx context.Context, userID int) ([]*ent.SharedSpace, error) {
	return c.withSpaceEdges(
		c.client.SharedSpace.Query().
			Where(sharedspace.HasMembersWith(sharedspacemember.UserID(userID))).
			Order(
				sharedspace.ByArchived(sql.OrderAsc()),
				sharedspace.ByUpdatedAt(sql.OrderDesc()),
				sharedspace.ByID(sql.OrderDesc()),
			),
	).All(ctx)
}

func (c *spaceClient) GetMember(ctx context.Context, spaceID, userID int) (*ent.SharedSpaceMember, error) {
	m, err := c.client.SharedSpaceMember.Query().
		Where(sharedspacemember.SpaceID(spaceID), sharedspacemember.UserID(userID)).
		WithUser().
		Only(ctx)
	if err != nil {
		if ent.IsNotFound(err) {
			return nil, ErrSpaceMemberNotFound
		}
		return nil, err
	}
	return m, nil
}

func (c *spaceClient) ListMembers(ctx context.Context, spaceID int) ([]*ent.SharedSpaceMember, error) {
	return c.client.SharedSpaceMember.Query().
		Where(sharedspacemember.SpaceID(spaceID)).
		WithUser(func(uq *ent.UserQuery) {
			uq.Select(user.FieldID, user.FieldEmail, user.FieldNick, user.FieldAvatar)
		}).
		Order(sharedspacemember.ByCreatedAt(sql.OrderAsc()), sharedspacemember.ByID(sql.OrderAsc())).
		All(ctx)
}

func (c *spaceClient) UpsertMember(ctx context.Context, spaceID, userID int, role sharedspacemember.Role, invitedBy *int) (*ent.SharedSpaceMember, error) {
	if SpaceRoleRank(role) == 0 {
		return nil, fmt.Errorf("invalid space member role: %q", role)
	}

	txClient, tx, txCtx, err := WithTx(ctx, c)
	if err != nil {
		return nil, err
	}
	defer func() { _ = Rollback(tx) }()

	// Lock space row so concurrent member modifications on the same space serialize cleanly.
	affected, err := txClient.client.SharedSpace.Update().
		Where(sharedspace.ID(spaceID), sharedspace.DeletedAtIsNil()).
		AddStorageQuota(0).
		Save(txCtx)
	if err != nil {
		return nil, err
	}
	if affected == 0 {
		return nil, ErrSpaceNotFound
	}

	existing, err := txClient.client.SharedSpaceMember.Query().
		Where(sharedspacemember.SpaceID(spaceID), sharedspacemember.UserID(userID), storageQuotaCurrentRead).
		Unique(false).
		Only(txCtx)
	if err != nil && !ent.IsNotFound(err) {
		return nil, err
	}

	if existing != nil {
		if existing.Role == sharedspacemember.RoleManager && role != sharedspacemember.RoleManager {
			mgrCount, err := txClient.client.SharedSpaceMember.Query().
				Where(sharedspacemember.SpaceID(spaceID), sharedspacemember.RoleEQ(sharedspacemember.RoleManager)).
				Count(txCtx)
			if err != nil {
				return nil, err
			}
			if mgrCount <= 1 {
				return nil, ErrLastSpaceManager
			}
		}
		upd := txClient.client.SharedSpaceMember.UpdateOneID(existing.ID).SetRole(role)
		if invitedBy != nil && *invitedBy > 0 {
			upd.SetInvitedBy(*invitedBy)
		}
		if _, err := upd.Save(txCtx); err != nil {
			return nil, err
		}
	} else {
		crt := txClient.client.SharedSpaceMember.Create().
			SetSpaceID(spaceID).
			SetUserID(userID).
			SetRole(role)
		if invitedBy != nil && *invitedBy > 0 {
			crt.SetInvitedBy(*invitedBy)
		}
		if _, err := crt.Save(txCtx); err != nil {
			return nil, err
		}
	}

	if err := Commit(tx); err != nil {
		return nil, err
	}
	return c.GetMember(ctx, spaceID, userID)
}

func (c *spaceClient) UpdateMemberRole(ctx context.Context, spaceID, userID int, role sharedspacemember.Role) (*ent.SharedSpaceMember, error) {
	if SpaceRoleRank(role) == 0 {
		return nil, fmt.Errorf("invalid space member role: %q", role)
	}

	txClient, tx, txCtx, err := WithTx(ctx, c)
	if err != nil {
		return nil, err
	}
	defer func() { _ = Rollback(tx) }()

	affected, err := txClient.client.SharedSpace.Update().
		Where(sharedspace.ID(spaceID), sharedspace.DeletedAtIsNil()).
		AddStorageQuota(0).
		Save(txCtx)
	if err != nil {
		return nil, err
	}
	if affected == 0 {
		return nil, ErrSpaceNotFound
	}

	existing, err := txClient.client.SharedSpaceMember.Query().
		Where(sharedspacemember.SpaceID(spaceID), sharedspacemember.UserID(userID), storageQuotaCurrentRead).
		Unique(false).
		Only(txCtx)
	if err != nil {
		if ent.IsNotFound(err) {
			return nil, ErrSpaceMemberNotFound
		}
		return nil, err
	}

	if existing.Role == sharedspacemember.RoleManager && role != sharedspacemember.RoleManager {
		mgrCount, err := txClient.client.SharedSpaceMember.Query().
			Where(sharedspacemember.SpaceID(spaceID), sharedspacemember.RoleEQ(sharedspacemember.RoleManager)).
			Count(txCtx)
		if err != nil {
			return nil, err
		}
		if mgrCount <= 1 {
			return nil, ErrLastSpaceManager
		}
	}

	if _, err := txClient.client.SharedSpaceMember.UpdateOneID(existing.ID).SetRole(role).Save(txCtx); err != nil {
		return nil, err
	}
	if err := Commit(tx); err != nil {
		return nil, err
	}
	return c.GetMember(ctx, spaceID, userID)
}

func (c *spaceClient) RemoveMember(ctx context.Context, spaceID, userID int) error {
	txClient, tx, txCtx, err := WithTx(ctx, c)
	if err != nil {
		return err
	}
	defer func() { _ = Rollback(tx) }()

	affected, err := txClient.client.SharedSpace.Update().
		Where(sharedspace.ID(spaceID), sharedspace.DeletedAtIsNil()).
		AddStorageQuota(0).
		Save(txCtx)
	if err != nil {
		return err
	}
	if affected == 0 {
		return ErrSpaceNotFound
	}

	existing, err := txClient.client.SharedSpaceMember.Query().
		Where(sharedspacemember.SpaceID(spaceID), sharedspacemember.UserID(userID), storageQuotaCurrentRead).
		Unique(false).
		Only(txCtx)
	if err != nil {
		if ent.IsNotFound(err) {
			return ErrSpaceMemberNotFound
		}
		return err
	}

	if existing.Role == sharedspacemember.RoleManager {
		mgrCount, err := txClient.client.SharedSpaceMember.Query().
			Where(sharedspacemember.SpaceID(spaceID), sharedspacemember.RoleEQ(sharedspacemember.RoleManager)).
			Count(txCtx)
		if err != nil {
			return err
		}
		if mgrCount <= 1 {
			return ErrLastSpaceManager
		}
	}

	if _, err := txClient.client.SharedSpaceMember.Delete().
		Where(sharedspacemember.ID(existing.ID)).
		Exec(schema.SkipSoftDelete(txCtx)); err != nil {
		return err
	}
	return Commit(tx)
}

func (c *spaceClient) CollectSubtreeFiles(ctx context.Context, rootFileID int) ([]*ent.File, *SpaceStats, error) {
	stats := &SpaceStats{}
	if rootFileID <= 0 {
		return nil, stats, nil
	}

	rootFile, err := c.client.File.Query().
		Where(file.ID(rootFileID)).
		WithEntities().
		Only(ctx)
	if err != nil {
		if ent.IsNotFound(err) {
			return nil, stats, nil
		}
		return nil, nil, err
	}

	collected := []*ent.File{rootFile}
	if rootFile.Type == int(types.FileTypeFile) {
		stats.FileCount++
		stats.UsedBytes += rootFile.Size
	}

	frontier := []int{}
	if rootFile.Type == int(types.FileTypeFolder) {
		frontier = append(frontier, rootFile.ID)
	}

	chunkSize := max(1, min(c.maxSQLParam-5, 200))
	for len(frontier) > 0 {
		var nextFrontier []int
		for _, batch := range lo.Chunk(frontier, chunkSize) {
			children, err := c.client.File.Query().
				Where(file.HasParentWith(file.IDIn(batch...))).
				WithEntities().
				All(ctx)
			if err != nil {
				return nil, nil, err
			}
			for _, child := range children {
				collected = append(collected, child)
				if child.Type == int(types.FileTypeFile) {
					stats.FileCount++
					stats.UsedBytes += child.Size
				} else if child.Type == int(types.FileTypeFolder) {
					nextFrontier = append(nextFrontier, child.ID)
				}
			}
		}
		frontier = nextFrontier
	}

	// Reverse order so descendants/leaves precede ancestor folders for FK-safe deletion.
	for i, j := 0, len(collected)-1; i < j; i, j = i+1, j-1 {
		collected[i], collected[j] = collected[j], collected[i]
	}

	return collected, stats, nil
}

func (c *spaceClient) ComputeSpaceStats(ctx context.Context, spaceID, rootFileID int) (*SpaceStats, error) {
	memberCount, err := c.client.SharedSpaceMember.Query().
		Where(sharedspacemember.SpaceID(spaceID)).
		Count(ctx)
	if err != nil {
		return nil, err
	}

	_, stats, err := c.CollectSubtreeFiles(ctx, rootFileID)
	if err != nil {
		return nil, err
	}
	stats.MemberCount = memberCount
	return stats, nil
}
