package ext

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"mime/multipart"
	"path"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"github.com/wzf2000/pagenest-drive/application/dependency"
	"github.com/wzf2000/pagenest-drive/ent"
	"github.com/wzf2000/pagenest-drive/ent/sharedspacemember"
	"github.com/wzf2000/pagenest-drive/ent/user"
	"github.com/wzf2000/pagenest-drive/inventory"
	"github.com/wzf2000/pagenest-drive/inventory/types"
	"github.com/wzf2000/pagenest-drive/pkg/audit"
	"github.com/wzf2000/pagenest-drive/pkg/filemanager/fs"
	"github.com/wzf2000/pagenest-drive/pkg/filemanager/manager"
	"github.com/wzf2000/pagenest-drive/pkg/filemanager/manager/entitysource"
	"github.com/wzf2000/pagenest-drive/pkg/hashid"
	"github.com/wzf2000/pagenest-drive/pkg/pat"
	"github.com/wzf2000/pagenest-drive/pkg/serializer"
	"github.com/wzf2000/pagenest-drive/pkg/util"
	"github.com/gin-gonic/gin"
	"github.com/gofrs/uuid"
)

const (
	spaceMaxPathDepth   = 64
	spaceDefaultMaxSize = int64(512 * 1024 * 1024) // 512 MiB fallback per direct multipart upload
)

var spaceSlugRegex = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{1,78}[a-z0-9]$`)

type (
	CreateSpaceInput struct {
		Name         string `json:"name" binding:"required,min=1,max=128"`
		Slug         string `json:"slug" binding:"max=80"`
		Description  string `json:"description" binding:"max=2000"`
		Icon         string `json:"icon" binding:"max=64"`
		Color        string `json:"color" binding:"max=32"`
		StorageQuota int64  `json:"storage_quota" binding:"min=0"`
	}

	UpdateSpaceInput struct {
		Name         *string `json:"name" binding:"omitempty,min=1,max=128"`
		Description  *string `json:"description" binding:"omitempty,max=2000"`
		Icon         *string `json:"icon" binding:"omitempty,max=64"`
		Color        *string `json:"color" binding:"omitempty,max=32"`
		StorageQuota *int64  `json:"storage_quota" binding:"omitempty,min=0"`
		Archived     *bool   `json:"archived"`
	}

	AddSpaceMemberInput struct {
		Email string `json:"email" binding:"required,email,max=255"`
		Role  string `json:"role" binding:"required,oneof=viewer editor manager"`
	}

	UpdateSpaceMemberRoleInput struct {
		Role string `json:"role" binding:"required,oneof=viewer editor manager"`
	}

	CreateSpaceFolderInput struct {
		Path string `json:"path" binding:"max=2048"`
		Name string `json:"name" binding:"required,min=1,max=255"`
	}

	RenameSpaceFileInput struct {
		NewName string `json:"new_name" binding:"required,min=1,max=255"`
	}

	SpaceDTO struct {
		ID           string    `json:"id"`
		Name         string    `json:"name"`
		Slug         string    `json:"slug"`
		Description  string    `json:"description"`
		Icon         string    `json:"icon"`
		Color        string    `json:"color"`
		StorageQuota int64     `json:"storage_quota"`
		UsedBytes    int64     `json:"used_bytes"`
		FileCount    int       `json:"file_count"`
		MemberCount  int       `json:"member_count"`
		Role         string    `json:"role"`
		Archived     bool      `json:"archived"`
		CreatorID    string    `json:"creator_id,omitempty"`
		CreatorNick  string    `json:"creator_nick,omitempty"`
		CreatedAt    time.Time `json:"created_at"`
		UpdatedAt    time.Time `json:"updated_at"`
	}

	SpaceMemberDTO struct {
		UserID    string    `json:"user_id"`
		Email     string    `json:"email"`
		Nick      string    `json:"nick"`
		Role      string    `json:"role"`
		CreatedAt time.Time `json:"created_at"`
	}

	SpaceBreadcrumb struct {
		Name string `json:"name"`
		Path string `json:"path"`
	}

	SpaceFileDTO struct {
		ID           string    `json:"id"`
		Name         string    `json:"name"`
		Type         string    `json:"type"`
		Size         int64     `json:"size"`
		Path         string    `json:"path"`
		Deduplicated bool      `json:"deduplicated,omitempty"`
		CreatedAt    time.Time `json:"created_at"`
		UpdatedAt    time.Time `json:"updated_at"`
	}

	SpaceFilesResponse struct {
		Space       *SpaceDTO         `json:"space"`
		Path        string            `json:"path"`
		Breadcrumbs []SpaceBreadcrumb `json:"breadcrumbs"`
		Items       []SpaceFileDTO    `json:"items"`
	}
)

func requireAuthenticatedSpaceActor(ctx context.Context) (dependency.Dep, *ent.User, error) {
	dep := dependency.FromContext(ctx)
	u := inventory.UserFromContext(ctx)
	if u == nil || inventory.IsAnonymousUser(u) || u.ID <= 0 {
		return nil, nil, serializer.NewError(serializer.CodeCheckLogin, "Login required", nil)
	}
	if ac := pat.FromContext(ctx); ac != nil && ac.PathPrefix != "/" {
		return nil, nil, serializer.NewError(serializer.CodeNoPermissionErr, "Path-scoped personal access tokens cannot access shared spaces", nil)
	}
	return dep, u, nil
}

func resolveSpaceAccess(
	ctx context.Context,
	dep dependency.Dep,
	u *ent.User,
	rawSpaceID string,
	minRole sharedspacemember.Role,
) (*ent.SharedSpace, *ent.SharedSpaceMember, error) {
	spaceID, err := dep.HashIDEncoder().Decode(rawSpaceID, hashid.SpaceID)
	if err != nil || spaceID <= 0 {
		return nil, nil, serializer.NewError(serializer.CodeNotFound, "Shared space not found", err)
	}

	sc := dep.SpaceClient()
	sp, err := sc.GetByID(ctx, spaceID)
	if err != nil {
		if errors.Is(err, inventory.ErrSpaceNotFound) {
			return nil, nil, serializer.NewError(serializer.CodeNotFound, "Shared space not found", err)
		}
		return nil, nil, serializer.NewError(serializer.CodeDBError, "Failed to load shared space", err)
	}

	member, err := sc.GetMember(ctx, sp.ID, u.ID)
	if err != nil {
		if errors.Is(err, inventory.ErrSpaceMemberNotFound) {
			return nil, nil, serializer.NewError(serializer.CodeNoPermissionErr, "You do not have access to this shared space", err)
		}
		return nil, nil, serializer.NewError(serializer.CodeDBError, "Failed to verify shared space membership", err)
	}

	if inventory.SpaceRoleRank(member.Role) < inventory.SpaceRoleRank(minRole) {
		return nil, nil, serializer.NewError(serializer.CodeNoPermissionErr, "Insufficient role permission in shared space", nil)
	}
	return sp, member, nil
}

func buildSpaceDTO(ctx context.Context, dep dependency.Dep, sp *ent.SharedSpace, role sharedspacemember.Role) (*SpaceDTO, error) {
	sc := dep.SpaceClient()
	stats, err := sc.ComputeSpaceStats(ctx, sp.ID, sp.RootFileID)
	if err != nil {
		return nil, serializer.NewError(serializer.CodeDBError, "Failed to compute shared space usage", err)
	}

	hasher := dep.HashIDEncoder()
	dto := &SpaceDTO{
		ID:           hashid.EncodeSpaceID(hasher, sp.ID),
		Name:         sp.Name,
		Slug:         sp.Slug,
		Description:  sp.Description,
		Icon:         sp.Icon,
		Color:        sp.Color,
		StorageQuota: sp.StorageQuota,
		UsedBytes:    stats.UsedBytes,
		FileCount:    stats.FileCount,
		MemberCount:  stats.MemberCount,
		Role:         string(role),
		Archived:     sp.Archived,
		CreatedAt:    sp.CreatedAt,
		UpdatedAt:    sp.UpdatedAt,
	}
	if sp.Edges.Creator != nil {
		dto.CreatorID = hashid.EncodeUserID(hasher, sp.Edges.Creator.ID)
		dto.CreatorNick = sp.Edges.Creator.Nick
	} else if sp.CreatorID > 0 {
		dto.CreatorID = hashid.EncodeUserID(hasher, sp.CreatorID)
	}
	return dto, nil
}

func buildSpaceFileDTO(hasher hashid.Encoder, f *ent.File, cleanParentPath string) SpaceFileDTO {
	fileType := "file"
	if f.Type == int(types.FileTypeFolder) {
		fileType = "folder"
	}
	fullPath := cleanParentPath
	if fullPath == "/" {
		fullPath = "/" + f.Name
	} else {
		fullPath = strings.TrimRight(cleanParentPath, "/") + "/" + f.Name
	}
	return SpaceFileDTO{
		ID:        hashid.EncodeFileID(hasher, f.ID),
		Name:      f.Name,
		Type:      fileType,
		Size:      f.Size,
		Path:      fullPath,
		CreatedAt: f.CreatedAt,
		UpdatedAt: f.UpdatedAt,
	}
}

func ListSpaces(ctx context.Context) ([]*SpaceDTO, error) {
	dep, u, err := requireAuthenticatedSpaceActor(ctx)
	if err != nil {
		return nil, err
	}

	spaces, err := dep.SpaceClient().ListByUser(ctx, u.ID)
	if err != nil {
		return nil, serializer.NewError(serializer.CodeDBError, "Failed to list shared spaces", err)
	}

	out := make([]*SpaceDTO, 0, len(spaces))
	for _, sp := range spaces {
		role := sharedspacemember.RoleViewer
		for _, m := range sp.Edges.Members {
			if m.UserID == u.ID {
				role = m.Role
				break
			}
		}
		dto, err := buildSpaceDTO(ctx, dep, sp, role)
		if err != nil {
			return nil, err
		}
		out = append(out, dto)
	}
	return out, nil
}

func CreateSpace(ctx context.Context, input *CreateSpaceInput) (*SpaceDTO, error) {
	dep, u, err := requireAuthenticatedSpaceActor(ctx)
	if err != nil {
		return nil, err
	}
	if input == nil || strings.TrimSpace(input.Name) == "" {
		return nil, serializer.NewError(serializer.CodeParamErr, "Space name is required", nil)
	}

	slug := strings.ToLower(strings.TrimSpace(input.Slug))
	autoSlug := false
	if slug == "" {
		autoSlug = true
		slug = deriveSpaceSlug(input.Name)
	} else if !spaceSlugRegex.MatchString(slug) {
		return nil, serializer.NewError(serializer.CodeParamErr, "Invalid space slug (use 3-80 lowercase letters, numbers, hyphens)", nil)
	}

	policy, err := resolveUserDefaultPolicy(ctx, dep, u.ID)
	if err != nil {
		return nil, serializer.NewError(serializer.CodeInternalSetting, "Failed to resolve default storage policy for space", err)
	}

	sc := dep.SpaceClient()
	var created *ent.SharedSpace
	for attempt := 0; attempt < 4; attempt++ {
		candidateSlug := slug
		if attempt > 0 && autoSlug {
			suffix, _ := util.SecureRandomString(4)
			candidateSlug = truncateASCII(slug, 70) + "-" + strings.ToLower(suffix)
		}
		created, err = sc.Create(ctx, &inventory.CreateSpaceParams{
			Name:            strings.TrimSpace(input.Name),
			Slug:            candidateSlug,
			Description:     strings.TrimSpace(input.Description),
			Icon:            strings.TrimSpace(input.Icon),
			Color:           strings.TrimSpace(input.Color),
			CreatorID:       u.ID,
			StoragePolicyID: policy.ID,
			StorageQuota:    max(int64(0), input.StorageQuota),
		})
		if err == nil {
			break
		}
		if errors.Is(err, inventory.ErrSpaceSlugConflict) {
			if !autoSlug || attempt == 3 {
				return nil, serializer.NewError(serializer.CodeConflict, "Shared space slug already exists", err)
			}
			continue
		}
		return nil, serializer.NewError(serializer.CodeDBError, "Failed to create shared space", err)
	}

	dto, err := buildSpaceDTO(ctx, dep, created, sharedspacemember.RoleManager)
	if err != nil {
		return nil, err
	}
	RecordAudit(ctx, audit.Entry{
		Action:     "space.create",
		Category:   "space",
		TargetType: "shared_space",
		TargetID:   dto.ID,
		TargetName: dto.Name,
		Details:    map[string]any{"slug": dto.Slug},
	})
	return dto, nil
}

func GetSpace(ctx context.Context, rawSpaceID string) (*SpaceDTO, error) {
	dep, u, err := requireAuthenticatedSpaceActor(ctx)
	if err != nil {
		return nil, err
	}
	sp, member, err := resolveSpaceAccess(ctx, dep, u, rawSpaceID, sharedspacemember.RoleViewer)
	if err != nil {
		return nil, err
	}
	return buildSpaceDTO(ctx, dep, sp, member.Role)
}

func UpdateSpace(ctx context.Context, rawSpaceID string, input *UpdateSpaceInput) (*SpaceDTO, error) {
	dep, u, err := requireAuthenticatedSpaceActor(ctx)
	if err != nil {
		return nil, err
	}
	sp, member, err := resolveSpaceAccess(ctx, dep, u, rawSpaceID, sharedspacemember.RoleManager)
	if err != nil {
		return nil, err
	}
	if input == nil {
		return buildSpaceDTO(ctx, dep, sp, member.Role)
	}

	params := &inventory.UpdateSpaceParams{
		StorageQuota: input.StorageQuota,
		Archived:     input.Archived,
	}
	if input.Name != nil {
		trimmed := strings.TrimSpace(*input.Name)
		if trimmed == "" || len(trimmed) > 128 {
			return nil, serializer.NewError(serializer.CodeParamErr, "Invalid space name", nil)
		}
		params.Name = &trimmed
	}
	if input.Description != nil {
		trimmed := strings.TrimSpace(*input.Description)
		params.Description = &trimmed
	}
	if input.Icon != nil {
		trimmed := strings.TrimSpace(*input.Icon)
		params.Icon = &trimmed
	}
	if input.Color != nil {
		trimmed := strings.TrimSpace(*input.Color)
		params.Color = &trimmed
	}

	updated, err := dep.SpaceClient().Update(ctx, sp.ID, params)
	if err != nil {
		return nil, serializer.NewError(serializer.CodeDBError, "Failed to update shared space", err)
	}
	dto, err := buildSpaceDTO(ctx, dep, updated, member.Role)
	if err != nil {
		return nil, err
	}
	RecordAudit(ctx, audit.Entry{
		Action:     "space.update",
		Category:   "space",
		TargetType: "shared_space",
		TargetID:   dto.ID,
		TargetName: dto.Name,
	})
	RecordSpaceActivitySafe(ctx, dep, sp.ID, u, inventory.SpaceActivitySpaceUpdate, dto.Name, "/", nil)
	return dto, nil
}

func DeleteSpace(ctx context.Context, rawSpaceID string) error {
	dep, u, err := requireAuthenticatedSpaceActor(ctx)
	if err != nil {
		return err
	}
	sp, _, err := resolveSpaceAccess(ctx, dep, u, rawSpaceID, sharedspacemember.RoleManager)
	if err != nil {
		return err
	}

	sc := dep.SpaceClient()
	filesToDelete, _, err := sc.CollectSubtreeFiles(ctx, sp.RootFileID)
	if err != nil {
		return serializer.NewError(serializer.CodeDBError, "Failed to enumerate shared space files", err)
	}

	if _, err := sc.Delete(ctx, sp.ID); err != nil {
		if errors.Is(err, inventory.ErrSpaceNotFound) {
			return serializer.NewError(serializer.CodeNotFound, "Shared space not found", err)
		}
		return serializer.NewError(serializer.CodeDBError, "Failed to delete shared space", err)
	}

	if len(filesToDelete) > 0 {
		fc := dep.FileClient()
		fcTx, tx, txCtx, err := inventory.WithTx(ctx, fc)
		if err != nil {
			return serializer.NewError(serializer.CodeDBError, "Failed to start space cleanup transaction", err)
		}
		if err := inventory.LockStorageUsers(txCtx, tx, sp.CreatorID); err != nil {
			_ = inventory.Rollback(tx)
			return serializer.NewError(serializer.CodeDBError, "Failed to lock space owner storage", err)
		}
		staleEntities, diff, err := fcTx.Delete(txCtx, filesToDelete, &types.EntityRecycleOption{})
		if err != nil {
			_ = inventory.Rollback(tx)
			return serializer.NewError(serializer.CodeDBError, "Failed to delete shared space files", err)
		}
		tx.AppendStorageDiff(diff)
		if err := inventory.CommitWithStorageDiff(txCtx, tx, dep.Logger(), dep.UserClient()); err != nil {
			return serializer.NewError(serializer.CodeDBError, "Failed to commit space file deletion", err)
		}

		deletedIDs := make([]int, 0, len(filesToDelete))
		for _, f := range filesToDelete {
			deletedIDs = append(deletedIDs, f.ID)
		}
		if indexer := dep.SearchIndexer(); indexer != nil && len(deletedIDs) > 0 {
			indexer.EnqueueDelete(ctx, deletedIDs...)
		}
		recycleStaleSpaceEntities(ctx, dep, sp.CreatorID, staleEntities)
	}

	RecordAudit(ctx, audit.Entry{
		Action:     "space.delete",
		Category:   "space",
		TargetType: "shared_space",
		TargetID:   rawSpaceID,
		TargetName: sp.Name,
	})
	return nil
}

func ListSpaceMembers(ctx context.Context, rawSpaceID string) ([]SpaceMemberDTO, error) {
	dep, u, err := requireAuthenticatedSpaceActor(ctx)
	if err != nil {
		return nil, err
	}
	sp, _, err := resolveSpaceAccess(ctx, dep, u, rawSpaceID, sharedspacemember.RoleViewer)
	if err != nil {
		return nil, err
	}

	members, err := dep.SpaceClient().ListMembers(ctx, sp.ID)
	if err != nil {
		return nil, serializer.NewError(serializer.CodeDBError, "Failed to list space members", err)
	}

	hasher := dep.HashIDEncoder()
	out := make([]SpaceMemberDTO, 0, len(members))
	for _, m := range members {
		dto := SpaceMemberDTO{
			UserID:    hashid.EncodeUserID(hasher, m.UserID),
			Role:      string(m.Role),
			CreatedAt: m.CreatedAt,
		}
		if m.Edges.User != nil {
			dto.Email = m.Edges.User.Email
			dto.Nick = m.Edges.User.Nick
		}
		out = append(out, dto)
	}
	return out, nil
}

func AddSpaceMember(ctx context.Context, rawSpaceID string, input *AddSpaceMemberInput) (*SpaceMemberDTO, error) {
	dep, u, err := requireAuthenticatedSpaceActor(ctx)
	if err != nil {
		return nil, err
	}
	sp, _, err := resolveSpaceAccess(ctx, dep, u, rawSpaceID, sharedspacemember.RoleManager)
	if err != nil {
		return nil, err
	}
	if input == nil {
		return nil, serializer.NewError(serializer.CodeParamErr, "Invalid member payload", nil)
	}

	role := sharedspacemember.Role(input.Role)
	if inventory.SpaceRoleRank(role) == 0 {
		return nil, serializer.NewError(serializer.CodeParamErr, "Invalid member role", nil)
	}

	targetUser, err := dep.UserClient().GetByEmail(ctx, strings.TrimSpace(input.Email))
	if err != nil {
		if ent.IsNotFound(err) {
			return nil, serializer.NewError(serializer.CodeNotFound, "User with that email was not found", err)
		}
		return nil, serializer.NewError(serializer.CodeDBError, "Failed to look up user by email", err)
	}
	if targetUser.Status != user.StatusActive {
		return nil, serializer.NewError(serializer.CodeNotFound, "Target user account is inactive", nil)
	}

	inviterID := u.ID
	member, err := dep.SpaceClient().UpsertMember(ctx, sp.ID, targetUser.ID, role, &inviterID)
	if err != nil {
		if errors.Is(err, inventory.ErrLastSpaceManager) {
			return nil, serializer.NewError(serializer.CodeConflict, err.Error(), err)
		}
		return nil, serializer.NewError(serializer.CodeDBError, "Failed to add member to shared space", err)
	}

	dto := &SpaceMemberDTO{
		UserID:    hashid.EncodeUserID(dep.HashIDEncoder(), targetUser.ID),
		Email:     targetUser.Email,
		Nick:      targetUser.Nick,
		Role:      string(member.Role),
		CreatedAt: member.CreatedAt,
	}
	RecordAudit(ctx, audit.Entry{
		Action:     "space.member_update",
		Category:   "space",
		TargetType: "shared_space",
		TargetID:   rawSpaceID,
		TargetName: sp.Name,
		Details:    map[string]any{"operation": "add", "member_user_id": dto.UserID, "member_email": dto.Email, "role": dto.Role},
	})
	RecordSpaceActivitySafe(ctx, dep, sp.ID, u, inventory.SpaceActivityMemberChange, actorDisplayName(targetUser), "/", map[string]any{
		"operation": "add",
		"role":      dto.Role,
	})
	return dto, nil
}

func UpdateSpaceMemberRole(ctx context.Context, rawSpaceID, rawUserID string, input *UpdateSpaceMemberRoleInput) (*SpaceMemberDTO, error) {
	dep, u, err := requireAuthenticatedSpaceActor(ctx)
	if err != nil {
		return nil, err
	}
	sp, _, err := resolveSpaceAccess(ctx, dep, u, rawSpaceID, sharedspacemember.RoleManager)
	if err != nil {
		return nil, err
	}
	targetUID, err := dep.HashIDEncoder().Decode(rawUserID, hashid.UserID)
	if err != nil || targetUID <= 0 {
		return nil, serializer.NewError(serializer.CodeNotFound, "Space member not found", err)
	}
	if input == nil || inventory.SpaceRoleRank(sharedspacemember.Role(input.Role)) == 0 {
		return nil, serializer.NewError(serializer.CodeParamErr, "Invalid member role", nil)
	}

	updated, err := dep.SpaceClient().UpdateMemberRole(ctx, sp.ID, targetUID, sharedspacemember.Role(input.Role))
	if err != nil {
		switch {
		case errors.Is(err, inventory.ErrLastSpaceManager):
			return nil, serializer.NewError(serializer.CodeConflict, err.Error(), err)
		case errors.Is(err, inventory.ErrSpaceMemberNotFound):
			return nil, serializer.NewError(serializer.CodeNotFound, "Space member not found", err)
		default:
			return nil, serializer.NewError(serializer.CodeDBError, "Failed to update space member role", err)
		}
	}

	dto := &SpaceMemberDTO{
		UserID:    hashid.EncodeUserID(dep.HashIDEncoder(), updated.UserID),
		Role:      string(updated.Role),
		CreatedAt: updated.CreatedAt,
	}
	if updated.Edges.User != nil {
		dto.Email = updated.Edges.User.Email
		dto.Nick = updated.Edges.User.Nick
	}
	RecordAudit(ctx, audit.Entry{
		Action:     "space.member_update",
		Category:   "space",
		TargetType: "shared_space",
		TargetID:   rawSpaceID,
		TargetName: sp.Name,
		Details:    map[string]any{"operation": "role", "member_user_id": dto.UserID, "role": dto.Role},
	})
	memberTargetName := dto.Nick
	if memberTargetName == "" {
		memberTargetName = dto.Email
	}
	RecordSpaceActivitySafe(ctx, dep, sp.ID, u, inventory.SpaceActivityMemberChange, memberTargetName, "/", map[string]any{
		"operation": "role",
		"role":      dto.Role,
	})
	return dto, nil
}

func RemoveSpaceMember(ctx context.Context, rawSpaceID, rawUserID string) error {
	dep, u, err := requireAuthenticatedSpaceActor(ctx)
	if err != nil {
		return err
	}
	sp, _, err := resolveSpaceAccess(ctx, dep, u, rawSpaceID, sharedspacemember.RoleManager)
	if err != nil {
		return err
	}
	targetUID, err := dep.HashIDEncoder().Decode(rawUserID, hashid.UserID)
	if err != nil || targetUID <= 0 {
		return serializer.NewError(serializer.CodeNotFound, "Space member not found", err)
	}

	err = dep.SpaceClient().RemoveMember(ctx, sp.ID, targetUID)
	if err != nil {
		switch {
		case errors.Is(err, inventory.ErrLastSpaceManager):
			return serializer.NewError(serializer.CodeConflict, err.Error(), err)
		case errors.Is(err, inventory.ErrSpaceMemberNotFound):
			return serializer.NewError(serializer.CodeNotFound, "Space member not found", err)
		default:
			return serializer.NewError(serializer.CodeDBError, "Failed to remove space member", err)
		}
	}
	RecordAudit(ctx, audit.Entry{
		Action:     "space.member_update",
		Category:   "space",
		TargetType: "shared_space",
		TargetID:   rawSpaceID,
		TargetName: sp.Name,
		Details:    map[string]any{"operation": "remove", "member_user_id": rawUserID},
	})
	RecordSpaceActivitySafe(ctx, dep, sp.ID, u, inventory.SpaceActivityMemberChange, rawUserID, "/", map[string]any{
		"operation": "remove",
	})
	return nil
}

func ListSpaceFiles(ctx context.Context, rawSpaceID, rawPath string) (*SpaceFilesResponse, error) {
	dep, u, err := requireAuthenticatedSpaceActor(ctx)
	if err != nil {
		return nil, err
	}
	sp, member, err := resolveSpaceAccess(ctx, dep, u, rawSpaceID, sharedspacemember.RoleViewer)
	if err != nil {
		return nil, err
	}

	fc := dep.FileClient()
	folder, cleanPath, breadcrumbs, err := resolveSpaceFolderByPath(ctx, fc, sp, rawPath)
	if err != nil {
		return nil, err
	}

	listRes, err := fc.GetChildFiles(ctx, &inventory.ListFileParameters{
		PaginationArgs: &inventory.PaginationArgs{
			Page:     0,
			PageSize: 500,
			OrderBy:  "name",
			Order:    "asc",
		},
	}, sp.CreatorID, folder)
	if err != nil {
		return nil, serializer.NewError(serializer.CodeDBError, "Failed to list space directory", err)
	}

	spaceDTO, err := buildSpaceDTO(ctx, dep, sp, member.Role)
	if err != nil {
		return nil, err
	}

	hasher := dep.HashIDEncoder()
	items := make([]SpaceFileDTO, 0, len(listRes.Files))
	for _, child := range listRes.Files {
		items = append(items, buildSpaceFileDTO(hasher, child, cleanPath))
	}

	return &SpaceFilesResponse{
		Space:       spaceDTO,
		Path:        cleanPath,
		Breadcrumbs: breadcrumbs,
		Items:       items,
	}, nil
}

func CreateSpaceFolder(ctx context.Context, rawSpaceID string, input *CreateSpaceFolderInput) (*SpaceFileDTO, error) {
	dep, u, err := requireAuthenticatedSpaceActor(ctx)
	if err != nil {
		return nil, err
	}
	sp, _, err := resolveSpaceAccess(ctx, dep, u, rawSpaceID, sharedspacemember.RoleEditor)
	if err != nil {
		return nil, err
	}
	if sp.Archived {
		return nil, serializer.NewError(serializer.CodeNoPermissionErr, "Archived shared spaces are read-only", nil)
	}
	if input == nil {
		return nil, serializer.NewError(serializer.CodeParamErr, "Invalid folder payload", nil)
	}
	folderName, err := validateSpaceSegmentName(input.Name)
	if err != nil {
		return nil, serializer.NewError(serializer.CodeParamErr, err.Error(), nil)
	}

	fc := dep.FileClient()
	parent, cleanParentPath, _, err := resolveSpaceFolderByPath(ctx, fc, sp, input.Path)
	if err != nil {
		return nil, err
	}

	if existing, err := fc.GetChildFile(ctx, parent, sp.CreatorID, folderName, false); err == nil && existing != nil {
		return nil, serializer.NewError(serializer.CodeConflict, "An item with that name already exists in this folder", nil)
	}

	created, err := fc.CreateFolder(ctx, parent, &inventory.CreateFolderParameters{
		Owner: sp.CreatorID,
		Name:  folderName,
	})
	if err != nil {
		return nil, serializer.NewError(serializer.CodeDBError, "Failed to create folder in shared space", err)
	}

	if parent.StoragePolicyFiles > 0 && created.StoragePolicyFiles == 0 {
		_ = fc.GetClient().File.UpdateOneID(created.ID).SetStoragePoliciesID(parent.StoragePolicyFiles).Exec(ctx)
	}

	dto := buildSpaceFileDTO(dep.HashIDEncoder(), created, cleanParentPath)
	RecordSpaceActivitySafe(ctx, dep, sp.ID, u, inventory.SpaceActivityFolderCreate, dto.Name, dto.Path, nil)
	return &dto, nil
}

func UploadSpaceFile(ctx context.Context, rawSpaceID, rawPath string, fh *multipart.FileHeader) (*SpaceFileDTO, error) {
	dep, u, err := requireAuthenticatedSpaceActor(ctx)
	if err != nil {
		return nil, err
	}
	sp, _, err := resolveSpaceAccess(ctx, dep, u, rawSpaceID, sharedspacemember.RoleEditor)
	if err != nil {
		return nil, err
	}
	if sp.Archived {
		return nil, serializer.NewError(serializer.CodeNoPermissionErr, "Archived shared spaces are read-only", nil)
	}
	if fh == nil {
		return nil, serializer.NewError(serializer.CodeParamErr, "Uploaded file is required", nil)
	}

	fileName, err := sanitizeUploadedFilename(fh.Filename)
	if err != nil {
		return nil, serializer.NewError(serializer.CodeParamErr, "Invalid uploaded filename", err)
	}

	fc := dep.FileClient()
	parent, cleanParentPath, _, err := resolveSpaceFolderByPath(ctx, fc, sp, rawPath)
	if err != nil {
		return nil, err
	}

	if existing, err := fc.GetChildFile(ctx, parent, sp.CreatorID, fileName, false); err == nil && existing != nil {
		return nil, serializer.NewError(serializer.CodeConflict, "A file or folder with that name already exists", nil)
	}

	policy, creator, err := resolveSpacePolicyAndCreator(ctx, dep, sp, parent)
	if err != nil {
		return nil, err
	}

	if err := validateSpacePolicyUpload(fileName, fh.Size, policy); err != nil {
		return nil, serializer.NewError(serializer.CodeParamErr, err.Error(), err)
	}

	// Pre-flight space quota & owner quota checks before reading/writing stream.
	sc := dep.SpaceClient()
	stats, err := sc.ComputeSpaceStats(ctx, sp.ID, sp.RootFileID)
	if err != nil {
		return nil, serializer.NewError(serializer.CodeDBError, "Failed to verify space quota", err)
	}
	if sp.StorageQuota > 0 && stats.UsedBytes+fh.Size > sp.StorageQuota {
		return nil, serializer.NewError(serializer.CodeInsufficientCapacity, "Shared space storage quota exceeded", nil)
	}
	if creator.Edges.Group != nil && creator.Edges.Group.MaxStorage > 0 && creator.Storage+fh.Size > creator.Edges.Group.MaxStorage {
		return nil, serializer.NewError(serializer.CodeInsufficientCapacity, "Space owner storage quota exceeded", nil)
	}

	stream, err := fh.Open()
	if err != nil {
		return nil, serializer.NewError(serializer.CodeIOFailed, "Failed to open uploaded file stream", err)
	}
	defer stream.Close()

	contentSHA256, err := computeStreamSHA256(stream)
	if err != nil {
		return nil, serializer.NewError(serializer.CodeIOFailed, "Failed to digest uploaded file stream", err)
	}

	// 1. Try content-addressed deduplication inside a transaction first (zero physical disk IO on hit).
	fcTx, tx, txCtx, err := inventory.WithTx(ctx, fc)
	if err != nil {
		return nil, serializer.NewError(serializer.CodeDBError, "Failed to start space upload transaction", err)
	}
	if err := inventory.LockStorageUsers(txCtx, tx, sp.CreatorID); err != nil {
		_ = inventory.Rollback(tx)
		return nil, serializer.NewError(serializer.CodeDBError, "Failed to lock space owner quota", err)
	}
	if err := verifyLockedUploadQuotas(txCtx, sc, fcTx, sp, fh.Size); err != nil {
		_ = inventory.Rollback(tx)
		return nil, err
	}

	dedupRes, err := fcTx.ReuseEntityByContentSHA256(txCtx, &inventory.DedupReuseParameters{
		OwnerID:         sp.CreatorID,
		Parent:          parent,
		FileName:        fileName,
		StoragePolicyID: policy.ID,
		Size:            fh.Size,
		ContentSHA256:   contentSHA256,
	})
	if err == nil && dedupRes != nil && dedupRes.Matched {
		tx.AppendStorageDiff(dedupRes.StorageDiff)
		if err := inventory.CommitWithStorageDiff(txCtx, tx, dep.Logger(), dep.UserClient()); err != nil {
			return nil, serializer.NewError(serializer.CodeDBError, "Failed to commit deduplicated space upload", err)
		}
		if indexer := dep.SearchIndexer(); indexer != nil {
			indexer.EnqueueFile(ctx, sp.CreatorID, dedupRes.File.ID)
		}
		dto := buildSpaceFileDTO(dep.HashIDEncoder(), dedupRes.File, cleanParentPath)
		dto.Deduplicated = true
		RecordSpaceActivitySafe(ctx, dep, sp.ID, u, inventory.SpaceActivityUpload, dto.Name, dto.Path, map[string]any{
			"size":         dto.Size,
			"deduplicated": true,
		})
		return &dto, nil
	}
	_ = inventory.Rollback(tx)

	// 2. Dedup miss: write physical blob outside DB locks, then commit metadata & quota atomically.
	fm := manager.NewFileManager(dep, creator)
	defer fm.Recycle()
	driverHandler, err := fm.GetStorageDriver(ctx, policy)
	if err != nil {
		return nil, serializer.NewError(serializer.CodeInternalSetting, "Failed to load storage driver", err)
	}

	savePath := generateSpaceSavePath(policy, sp.ID, fileName)
	mimeType := fh.Header.Get("Content-Type")
	if _, err := stream.Seek(0, io.SeekStart); err != nil {
		return nil, serializer.NewError(serializer.CodeIOFailed, "Failed to rewind uploaded file stream", err)
	}
	putReq := &fs.UploadRequest{
		File:   nonCloseReadSeeker{stream},
		Seeker: stream,
		Mode:   fs.ModeOverwrite,
		Props: &fs.UploadProps{
			Size:          fh.Size,
			MimeType:      mimeType,
			SavePath:      savePath,
			ContentSHA256: contentSHA256,
		},
	}
	if err := driverHandler.Put(ctx, putReq); err != nil {
		return nil, serializer.NewError(serializer.CodeIOFailed, "Failed to write uploaded blob to storage", err)
	}

	fcTx2, tx2, txCtx2, err := inventory.WithTx(ctx, fc)
	if err != nil {
		_, _ = driverHandler.Delete(ctx, savePath)
		return nil, serializer.NewError(serializer.CodeDBError, "Failed to begin space metadata transaction", err)
	}
	if err := inventory.LockStorageUsers(txCtx2, tx2, sp.CreatorID); err != nil {
		_ = inventory.Rollback(tx2)
		_, _ = driverHandler.Delete(ctx, savePath)
		return nil, serializer.NewError(serializer.CodeDBError, "Failed to lock space owner quota", err)
	}
	if err := verifyLockedUploadQuotas(txCtx2, sc, fcTx2, sp, fh.Size); err != nil {
		_ = inventory.Rollback(tx2)
		_, _ = driverHandler.Delete(ctx, savePath)
		return nil, err
	}

	createdFile, _, storageDiff, err := fcTx2.CreateFile(txCtx2, parent, &inventory.CreateFileParameters{
		FileType:        types.FileTypeFile,
		Name:            fileName,
		StoragePolicyID: policy.ID,
		EntityParameters: &inventory.EntityParameters{
			Importing:       true,
			EntityType:      types.EntityTypeVersion,
			Source:          savePath,
			Size:            fh.Size,
			ContentSHA256:   contentSHA256,
			StoragePolicyID: policy.ID,
		},
	})
	if err != nil {
		_ = inventory.Rollback(tx2)
		_, _ = driverHandler.Delete(ctx, savePath)
		return nil, serializer.NewError(serializer.CodeDBError, "Failed to persist uploaded file metadata", err)
	}
	tx2.AppendStorageDiff(storageDiff)
	if err := inventory.CommitWithStorageDiff(txCtx2, tx2, dep.Logger(), dep.UserClient()); err != nil {
		_, _ = driverHandler.Delete(ctx, savePath)
		return nil, serializer.NewError(serializer.CodeDBError, "Failed to commit uploaded file storage accounting", err)
	}

	if indexer := dep.SearchIndexer(); indexer != nil {
		indexer.EnqueueFile(ctx, sp.CreatorID, createdFile.ID)
	}

	dto := buildSpaceFileDTO(dep.HashIDEncoder(), createdFile, cleanParentPath)
	RecordSpaceActivitySafe(ctx, dep, sp.ID, u, inventory.SpaceActivityUpload, dto.Name, dto.Path, map[string]any{
		"size": dto.Size,
	})
	return &dto, nil
}

func DownloadSpaceFile(c *gin.Context, rawSpaceID, rawFileID string) error {
	ctx := c.Request.Context()
	dep, u, err := requireAuthenticatedSpaceActor(ctx)
	if err != nil {
		return err
	}
	sp, _, err := resolveSpaceAccess(ctx, dep, u, rawSpaceID, sharedspacemember.RoleViewer)
	if err != nil {
		return err
	}

	fc := dep.FileClient()
	target, _, err := resolveAndVerifyFileInSpace(ctx, fc, dep.HashIDEncoder(), sp, rawFileID)
	if err != nil {
		return err
	}
	if target.Type != int(types.FileTypeFile) || target.IsSymbolic {
		return serializer.NewError(serializer.CodeNotFound, "Download target is not a file", nil)
	}

	entityID := target.PrimaryEntity
	if entityID <= 0 && len(target.Edges.Entities) > 0 {
		entityID = target.Edges.Entities[0].ID
	}
	if entityID <= 0 {
		return serializer.NewError(serializer.CodeNotFound, "File entity not found", nil)
	}

	creator, err := loadUserWithGroup(ctx, dep, sp.CreatorID)
	if err != nil {
		creator = u
	}
	fm := manager.NewFileManager(dep, creator)
	defer fm.Recycle()

	entitySource, err := fm.GetEntitySource(ctx, entityID)
	if err != nil {
		return serializer.NewError(serializer.CodeIOFailed, "Failed to open file stream", err)
	}
	defer entitySource.Close()

	inline := c.Query("inline") == "1" || c.Query("preview") == "1"
	c.Header("Cache-Control", "private, no-store")
	entitySource.Serve(c.Writer, c.Request,
		entitysource.WithDownload(!inline),
		entitysource.WithDisplayName(target.Name),
		entitysource.WithContext(ctx),
	)
	return nil
}

func RenameSpaceFile(ctx context.Context, rawSpaceID, rawFileID string, input *RenameSpaceFileInput) (*SpaceFileDTO, error) {
	dep, u, err := requireAuthenticatedSpaceActor(ctx)
	if err != nil {
		return nil, err
	}
	sp, _, err := resolveSpaceAccess(ctx, dep, u, rawSpaceID, sharedspacemember.RoleEditor)
	if err != nil {
		return nil, err
	}
	if sp.Archived {
		return nil, serializer.NewError(serializer.CodeNoPermissionErr, "Archived shared spaces are read-only", nil)
	}
	if input == nil {
		return nil, serializer.NewError(serializer.CodeParamErr, "Invalid rename payload", nil)
	}
	newName, err := validateSpaceSegmentName(input.NewName)
	if err != nil {
		return nil, serializer.NewError(serializer.CodeParamErr, err.Error(), nil)
	}

	fc := dep.FileClient()
	target, parentPath, err := resolveAndVerifyFileInSpace(ctx, fc, dep.HashIDEncoder(), sp, rawFileID)
	if err != nil {
		return nil, err
	}
	oldName := target.Name
	if target.Name != newName {
		parent, err := fc.GetByID(ctx, target.FileChildren)
		if err != nil {
			return nil, serializer.NewError(serializer.CodeNotFound, "Parent folder not found", err)
		}
		if existing, err := fc.GetChildFile(ctx, parent, sp.CreatorID, newName, false); err == nil && existing != nil {
			return nil, serializer.NewError(serializer.CodeConflict, "An item with that name already exists", nil)
		}
		target, err = fc.Rename(ctx, target, newName)
		if err != nil {
			return nil, serializer.NewError(serializer.CodeDBError, "Failed to rename space item", err)
		}
		if target.Type == int(types.FileTypeFile) {
			if indexer := dep.SearchIndexer(); indexer != nil {
				indexer.EnqueueFile(ctx, sp.CreatorID, target.ID)
			}
		}
	}

	dto := buildSpaceFileDTO(dep.HashIDEncoder(), target, parentPath)
	if oldName != newName {
		RecordSpaceActivitySafe(ctx, dep, sp.ID, u, inventory.SpaceActivityRename, dto.Name, dto.Path, map[string]any{
			"old_name": oldName,
			"new_name": dto.Name,
		})
	}
	return &dto, nil
}

func DeleteSpaceFile(ctx context.Context, rawSpaceID, rawFileID string) error {
	dep, u, err := requireAuthenticatedSpaceActor(ctx)
	if err != nil {
		return err
	}
	sp, _, err := resolveSpaceAccess(ctx, dep, u, rawSpaceID, sharedspacemember.RoleEditor)
	if err != nil {
		return err
	}
	if sp.Archived {
		return serializer.NewError(serializer.CodeNoPermissionErr, "Archived shared spaces are read-only", nil)
	}

	fc := dep.FileClient()
	target, _, err := resolveAndVerifyFileInSpace(ctx, fc, dep.HashIDEncoder(), sp, rawFileID)
	if err != nil {
		return err
	}

	sc := dep.SpaceClient()
	filesToDelete, _, err := sc.CollectSubtreeFiles(ctx, target.ID)
	if err != nil {
		return serializer.NewError(serializer.CodeDBError, "Failed to collect files for deletion", err)
	}
	if len(filesToDelete) == 0 {
		return serializer.NewError(serializer.CodeNotFound, "Space item not found", nil)
	}

	fcTx, tx, txCtx, err := inventory.WithTx(ctx, fc)
	if err != nil {
		return serializer.NewError(serializer.CodeDBError, "Failed to start delete transaction", err)
	}
	if err := inventory.LockStorageUsers(txCtx, tx, sp.CreatorID); err != nil {
		_ = inventory.Rollback(tx)
		return serializer.NewError(serializer.CodeDBError, "Failed to lock space owner quota", err)
	}
	staleEntities, diff, err := fcTx.Delete(txCtx, filesToDelete, &types.EntityRecycleOption{})
	if err != nil {
		_ = inventory.Rollback(tx)
		return serializer.NewError(serializer.CodeDBError, "Failed to delete shared space items", err)
	}
	tx.AppendStorageDiff(diff)
	if err := inventory.CommitWithStorageDiff(txCtx, tx, dep.Logger(), dep.UserClient()); err != nil {
		return serializer.NewError(serializer.CodeDBError, "Failed to commit shared space deletion", err)
	}

	deletedIDs := make([]int, 0, len(filesToDelete))
	for _, f := range filesToDelete {
		deletedIDs = append(deletedIDs, f.ID)
	}
	if indexer := dep.SearchIndexer(); indexer != nil && len(deletedIDs) > 0 {
		indexer.EnqueueDelete(ctx, deletedIDs...)
	}
	recycleStaleSpaceEntities(ctx, dep, sp.CreatorID, staleEntities)

	RecordAudit(ctx, audit.Entry{
		Action:     "file.delete",
		Category:   "file",
		TargetType: "space_file",
		TargetID:   rawFileID,
		TargetName: target.Name,
		Details:    map[string]any{"space_id": rawSpaceID, "deleted_count": len(filesToDelete)},
	})
	RecordSpaceActivitySafe(ctx, dep, sp.ID, u, inventory.SpaceActivityDelete, target.Name, "/"+target.Name, map[string]any{
		"deleted_count": len(filesToDelete),
	})

	return nil
}

func recycleStaleSpaceEntities(ctx context.Context, dep dependency.Dep, creatorID int, stale []*ent.Entity) {
	if len(stale) == 0 {
		return
	}
	creator, err := loadUserWithGroup(ctx, dep, creatorID)
	if err != nil || creator == nil {
		return
	}
	ids := make([]int, 0, len(stale))
	for _, e := range stale {
		if e != nil && e.ID > 0 {
			ids = append(ids, e.ID)
		}
	}
	if len(ids) == 0 {
		return
	}
	fm := manager.NewFileManager(dep, creator)
	defer fm.Recycle()
	_ = fm.RecycleEntities(ctx, false, ids...)
}

func validateSpaceSegmentName(raw string) (string, error) {
	name := strings.TrimSpace(raw)
	if len(name) == 0 || len(name) >= 256 {
		return "", fmt.Errorf("name must be between 1 and 255 characters")
	}
	if name == "." || name == ".." {
		return "", fmt.Errorf("name cannot be dot traversal")
	}
	if strings.ContainsAny(name, "\x00\\/:*?\"<>|") {
		return "", fmt.Errorf("name contains illegal characters")
	}
	return name, nil
}

func parseSpaceRelativePath(raw string) ([]string, string, error) {
	trimmed := strings.TrimSpace(raw)
	if strings.ContainsRune(trimmed, '\x00') || strings.ContainsRune(trimmed, '\\') {
		return nil, "", fmt.Errorf("invalid path separator")
	}
	if trimmed == "" || trimmed == "/" {
		return nil, "/", nil
	}
	parts := strings.Split(trimmed, "/")
	segments := make([]string, 0, len(parts))
	for _, part := range parts {
		if part == "" {
			continue
		}
		if part == "." || part == ".." {
			return nil, "", fmt.Errorf("path traversal is not allowed")
		}
		validSeg, err := validateSpaceSegmentName(part)
		if err != nil {
			return nil, "", err
		}
		segments = append(segments, validSeg)
		if len(segments) > spaceMaxPathDepth {
			return nil, "", fmt.Errorf("path depth exceeds limit")
		}
	}
	if len(segments) == 0 {
		return nil, "/", nil
	}
	return segments, "/" + strings.Join(segments, "/"), nil
}

func resolveSpaceFolderByPath(
	ctx context.Context,
	fc inventory.FileClient,
	sp *ent.SharedSpace,
	rawPath string,
) (*ent.File, string, []SpaceBreadcrumb, error) {
	segments, cleanPath, err := parseSpaceRelativePath(rawPath)
	if err != nil {
		return nil, "", nil, serializer.NewError(serializer.CodeParamErr, err.Error(), nil)
	}

	cur, err := fc.GetByID(ctx, sp.RootFileID)
	if err != nil {
		return nil, "", nil, serializer.NewError(serializer.CodeNotFound, "Shared space root folder missing", err)
	}
	if cur.Type != int(types.FileTypeFolder) || cur.IsSymbolic {
		return nil, "", nil, serializer.NewError(serializer.CodeNotFound, "Invalid shared space root folder", nil)
	}

	breadcrumbs := []SpaceBreadcrumb{{Name: sp.Name, Path: "/"}}
	accum := ""
	for _, seg := range segments {
		child, err := fc.GetChildFile(ctx, cur, sp.CreatorID, seg, false)
		if err != nil {
			if ent.IsNotFound(err) {
				return nil, "", nil, serializer.NewError(serializer.CodeNotFound, fmt.Sprintf("Folder %q not found", seg), err)
			}
			return nil, "", nil, serializer.NewError(serializer.CodeDBError, "Failed to traverse space folder", err)
		}
		if child.Type != int(types.FileTypeFolder) || child.IsSymbolic || child.FileChildren != cur.ID {
			return nil, "", nil, serializer.NewError(serializer.CodeNotFound, fmt.Sprintf("%q is not a folder", seg), nil)
		}
		accum += "/" + child.Name
		breadcrumbs = append(breadcrumbs, SpaceBreadcrumb{Name: child.Name, Path: accum})
		cur = child
	}
	return cur, cleanPath, breadcrumbs, nil
}

func resolveAndVerifyFileInSpace(
	ctx context.Context,
	fc inventory.FileClient,
	hasher hashid.Encoder,
	sp *ent.SharedSpace,
	rawFileID string,
) (*ent.File, string, error) {
	fileID, err := hasher.Decode(rawFileID, hashid.FileID)
	if err != nil || fileID <= 0 {
		return nil, "", serializer.NewError(serializer.CodeNotFound, "File not found", err)
	}
	if fileID == sp.RootFileID {
		return nil, "", serializer.NewError(serializer.CodeNoPermissionErr, "Cannot target the space root folder directly", nil)
	}

	loadCtx := context.WithValue(ctx, inventory.LoadFileEntity{}, true)
	target, err := fc.GetByID(loadCtx, fileID)
	if err != nil {
		if ent.IsNotFound(err) {
			return nil, "", serializer.NewError(serializer.CodeNotFound, "File not found", err)
		}
		return nil, "", serializer.NewError(serializer.CodeDBError, "Failed to load file", err)
	}

	// Strictly verify ancestry connects to sp.RootFileID (cannot cross into user files or other spaces).
	var ancestorNames []string
	curID := target.FileChildren
	visited := map[int]struct{}{target.ID: {}}
	foundRoot := false
	for step := 0; step <= spaceMaxPathDepth && curID > 0; step++ {
		if curID == sp.RootFileID {
			foundRoot = true
			break
		}
		if _, dup := visited[curID]; dup {
			break
		}
		visited[curID] = struct{}{}
		parent, err := fc.GetByID(ctx, curID)
		if err != nil {
			break
		}
		ancestorNames = append(ancestorNames, parent.Name)
		curID = parent.FileChildren
	}
	if !foundRoot {
		return nil, "", serializer.NewError(serializer.CodeNotFound, "File does not belong to this shared space", nil)
	}

	parentPath := "/"
	if len(ancestorNames) > 0 {
		for i, j := 0, len(ancestorNames)-1; i < j; i, j = i+1, j-1 {
			ancestorNames[i], ancestorNames[j] = ancestorNames[j], ancestorNames[i]
		}
		parentPath = "/" + strings.Join(ancestorNames, "/")
	}
	return target, parentPath, nil
}

func loadUserWithGroup(ctx context.Context, dep dependency.Dep, uid int) (*ent.User, error) {
	uCtx := context.WithValue(ctx, inventory.LoadUserGroup{}, true)
	return dep.UserClient().GetByID(uCtx, uid)
}

func resolveUserDefaultPolicy(ctx context.Context, dep dependency.Dep, uid int) (*ent.StoragePolicy, error) {
	u, err := loadUserWithGroup(ctx, dep, uid)
	if err != nil {
		return nil, err
	}
	pc := dep.StoragePolicyClient()
	if u.Edges.Group != nil {
		if p, err := pc.GetByGroup(ctx, u.Edges.Group); err == nil && p != nil {
			return p, nil
		}
	}
	res, err := pc.ListPolicies(ctx, &inventory.ListPolicyParameters{
		PaginationArgs: &inventory.PaginationArgs{Page: 0, PageSize: 1},
	})
	if err == nil && res != nil && len(res.Policies) > 0 {
		return res.Policies[0], nil
	}
	return nil, fmt.Errorf("no active storage policy found")
}

func resolveSpacePolicyAndCreator(ctx context.Context, dep dependency.Dep, sp *ent.SharedSpace, folder *ent.File) (*ent.StoragePolicy, *ent.User, error) {
	creator, err := loadUserWithGroup(ctx, dep, sp.CreatorID)
	if err != nil {
		return nil, nil, serializer.NewError(serializer.CodeNotFound, "Space creator account unavailable", err)
	}
	pc := dep.StoragePolicyClient()
	policyID := folder.StoragePolicyFiles
	if policyID <= 0 && sp.Edges.RootFile != nil {
		policyID = sp.Edges.RootFile.StoragePolicyFiles
	}
	if policyID > 0 {
		if p, err := pc.GetPolicyByID(ctx, policyID); err == nil && p != nil {
			return p, creator, nil
		}
	}
	if creator.Edges.Group != nil {
		if p, err := pc.GetByGroup(ctx, creator.Edges.Group); err == nil && p != nil {
			return p, creator, nil
		}
	}
	return nil, nil, serializer.NewError(serializer.CodeInternalSetting, "Storage policy unavailable for shared space", nil)
}

func validateSpacePolicyUpload(fileName string, size int64, policy *ent.StoragePolicy) error {
	if size < 0 {
		return fmt.Errorf("invalid negative file size")
	}
	if policy == nil {
		if size > spaceDefaultMaxSize {
			return fs.ErrFileSizeTooBig
		}
		return nil
	}
	if policy.Settings != nil && len(policy.Settings.FileType) > 0 {
		if !util.IsInExtensionList(policy.Settings.FileType, fileName) {
			return fmt.Errorf("file extension is not allowed by space storage policy")
		}
	}
	if policy.MaxSize > 0 && size > policy.MaxSize {
		return fs.ErrFileSizeTooBig
	}
	if policy.MaxSize == 0 && size > spaceDefaultMaxSize {
		return fs.ErrFileSizeTooBig
	}
	return nil
}

func verifyLockedUploadQuotas(ctx context.Context, sc inventory.SpaceClient, fc inventory.FileClient, sp *ent.SharedSpace, addSize int64) error {
	if sp.StorageQuota > 0 {
		_, stats, err := sc.SetClient(fc.GetClient()).(inventory.SpaceClient).CollectSubtreeFiles(ctx, sp.RootFileID)
		if err != nil {
			return serializer.NewError(serializer.CodeDBError, "Failed to check space storage quota", err)
		}
		if stats.UsedBytes+addSize > sp.StorageQuota {
			return serializer.NewError(serializer.CodeInsufficientCapacity, "Shared space storage quota exceeded", nil)
		}
	}
	lockedCreator, err := fc.GetClient().User.Query().
		Where(user.ID(sp.CreatorID)).
		WithGroup().
		Only(ctx)
	if err != nil {
		return serializer.NewError(serializer.CodeDBError, "Failed to verify owner storage quota", err)
	}
	if lockedCreator.Edges.Group != nil && lockedCreator.Edges.Group.MaxStorage > 0 &&
		lockedCreator.Storage+addSize > lockedCreator.Edges.Group.MaxStorage {
		return serializer.NewError(serializer.CodeInsufficientCapacity, "Space owner storage quota exceeded", nil)
	}
	return nil
}

func deriveSpaceSlug(name string) string {
	lower := strings.ToLower(strings.TrimSpace(name))
	var b strings.Builder
	prevDash := false
	for _, r := range lower {
		switch {
		case (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9'):
			b.WriteRune(r)
			prevDash = false
		case !prevDash && b.Len() > 0:
			b.WriteByte('-')
			prevDash = true
		}
		if b.Len() >= 48 {
			break
		}
	}
	clean := strings.Trim(b.String(), "-")
	suffix, _ := util.SecureRandomString(6)
	suffix = strings.ToLower(suffix)
	if len(clean) < 2 {
		return "space-" + suffix
	}
	return clean + "-" + suffix
}

func truncateASCII(s string, maxLen int) string {
	if len(s) <= maxLen {
		return s
	}
	return s[:maxLen]
}

func generateSpaceSavePath(policy *ent.StoragePolicy, spaceID int, originName string) string {
	now := time.Now().UTC()
	dirRule := "uploads/spaces/{date}"
	fileRule := "{uuid}_{originname}"
	if policy != nil {
		if strings.TrimSpace(policy.DirNameRule) != "" {
			dirRule = filepath.ToSlash(policy.DirNameRule)
		}
		if strings.TrimSpace(policy.FileNameRule) != "" {
			fileRule = policy.FileNameRule
		}
	}

	uidHex := sha256.Sum256([]byte(fmt.Sprintf("space:%d", spaceID)))
	baseTable := map[string]string{
		"{randomkey16}":    util.RandStringRunes(16),
		"{randomkey8}":     util.RandStringRunes(8),
		"{timestamp}":      fmt.Sprintf("%d", now.Unix()),
		"{timestamp_nano}": fmt.Sprintf("%d", now.UnixNano()),
		"{randomnum2}":     "1",
		"{randomnum3}":     "1",
		"{randomnum4}":     "1",
		"{randomnum8}":     "1",
		"{uid}":            fmt.Sprintf("space_%d_%s", spaceID, hex.EncodeToString(uidHex[:4])),
		"{datetime}":       now.Format("20060102150405"),
		"{date}":           now.Format("20060102"),
		"{year}":           now.Format("2006"),
		"{month}":          now.Format("01"),
		"{day}":            now.Format("02"),
		"{hour}":           now.Format("15"),
		"{minute}":         now.Format("04"),
		"{second}":         now.Format("05"),
		"{path}":           "",
	}
	dirRule = util.Replace(baseTable, dirRule)
	extName := filepath.Ext(originName)
	nameTable := map[string]string{
		"{originname}":             originName,
		"{ext}":                    extName,
		"{originname_without_ext}": strings.TrimSuffix(originName, extName),
		"{uuid}":                   uuid.Must(uuid.NewV4()).String(),
	}
	fileRule = util.Replace(baseTable, fileRule)
	fileRule = util.Replace(nameTable, fileRule)
	return path.Join(path.Clean(dirRule), fileRule)
}
