package share

import (
	"context"
	"fmt"
	"time"

	"github.com/wzf2000/pagenest-drive/application/dependency"
	"github.com/wzf2000/pagenest-drive/ent"
	"github.com/wzf2000/pagenest-drive/inventory"
	"github.com/wzf2000/pagenest-drive/inventory/types"
	"github.com/wzf2000/pagenest-drive/pkg/audit"
	"github.com/wzf2000/pagenest-drive/pkg/filemanager/fs"
	"github.com/wzf2000/pagenest-drive/pkg/filemanager/manager"
	"github.com/wzf2000/pagenest-drive/pkg/hashid"
	"github.com/wzf2000/pagenest-drive/pkg/serializer"
	"github.com/wzf2000/pagenest-drive/service/explorer"
	"github.com/gin-gonic/gin"
)

type (
	// ShareCreateService 创建新分享服务
	ShareCreateService struct {
		Uri             string                 `json:"uri" binding:"required"`
		IsPrivate       bool                   `json:"is_private"`
		Password        string                 `json:"password" binding:"omitempty,max=32,alphanum"`
		RemainDownloads int                    `json:"downloads"`
		Expire          int                    `json:"expire"`
		ShareView       bool                              `json:"share_view"`
		ShowReadMe      bool                              `json:"show_readme"`
		EXTAccess       *EXTShareAccessRequest            `json:"ext_access"`
		Delivery        *explorer.ShareDeliveryConfigInput `json:"delivery"`
	}
	EXTShareAccessRequest struct {
		Enabled *bool    `json:"enabled" binding:"required"`
		UserIDs []string `json:"user_ids" binding:"max=32,dive,required,max=128"`
	}
	ShareCreateParamCtx struct{}
)

// Upsert 创建或更新分享
func (service *ShareCreateService) Upsert(c *gin.Context, existed int) (string, error) {
	dep := dependency.FromContext(c)
	user := inventory.UserFromContext(c)
	m := manager.NewFileManager(dep, user)
	defer m.Recycle()

	// Check group permission for creating share link
	if !user.Edges.Group.Permissions.Enabled(int(types.GroupPermissionShare)) {
		return "", serializer.NewError(serializer.CodeGroupNotAllowed, "Group permission denied", nil)
	}

	uri, err := fs.NewUriFromString(service.Uri)
	if err != nil {
		return "", serializer.NewError(serializer.CodeParamErr, "unknown uri", err)
	}

	var expires *time.Time
	if service.Expire > 0 {
		expires = new(time.Time)
		*expires = time.Now().Add(time.Duration(service.Expire) * time.Second)
	}
	access, err := decodeEXTShareAccess(service.EXTAccess, dep.HashIDEncoder())
	if err != nil {
		return "", serializer.NewError(serializer.CodeParamErr, "Invalid named share recipients", err)
	}

	createArgs := &manager.CreateShareArgs{
		IsPrivate:       service.IsPrivate,
		Password:        service.Password,
		RemainDownloads: service.RemainDownloads,
		Expire:          expires,
		ExistedShareID:  existed,
		ShareView:       service.ShareView,
		ShowReadMe:      service.ShowReadMe,
		EXTAccess:       access,
	}
	if service.Delivery != nil {
		if err := explorer.ValidateShareDeliveryMode(service.Delivery.DeliveryMode); err != nil {
			return "", serializer.NewError(serializer.CodeParamErr, "Invalid delivery mode", err)
		}
		createArgs.HasDelivery = true
		createArgs.DeliveryMode = explorer.NormalizeShareDeliveryMode(service.Delivery.DeliveryMode)
		createArgs.WatermarkEnabled = service.Delivery.WatermarkEnabled
		createArgs.WatermarkText = service.Delivery.WatermarkText
		createArgs.BurnAfterReading = service.Delivery.BurnAfterReading
		createArgs.NotifyOnDownload = service.Delivery.NotifyOnDownload
		createArgs.AllowReviewComments = service.Delivery.AllowReviewComments
		createArgs.AllowPicks = service.Delivery.AllowPicks
	}

	share, err := m.CreateOrUpdateShare(c.Request.Context(), uri, createArgs)
	if err != nil {
		return "", err
	}

	if rec := dep.AuditRecorder(); rec != nil {
		action := "share.create"
		if existed > 0 {
			action = "share.update"
		}
		rec.Record(c, audit.Entry{
			Action:     action,
			Category:   "share",
			TargetType: "share",
			TargetID:   hashid.EncodeShareID(dep.HashIDEncoder(), share.ID),
			TargetName: service.Uri,
		})
	}

	base := dep.SettingProvider().SiteURL(c)
	return explorer.BuildShareLink(share, dep.HashIDEncoder(), base), nil
}

func decodeEXTShareAccess(input *EXTShareAccessRequest, hasher hashid.Encoder) (*types.EXTShareAccess, error) {
	if input == nil {
		return nil, nil
	}
	if input.Enabled == nil {
		return nil, fmt.Errorf("named share access requires an explicit enabled boolean")
	}
	if len(input.UserIDs) > inventory.EXTMaxShareRecipients {
		return nil, fmt.Errorf("too many share recipients")
	}
	access := &types.EXTShareAccess{Enabled: *input.Enabled, UserIDs: make([]int, 0, len(input.UserIDs))}
	if !*input.Enabled {
		return access, nil
	}
	seen := make(map[int]struct{}, len(input.UserIDs))
	for _, raw := range input.UserIDs {
		id, err := hasher.Decode(raw, hashid.UserID)
		if err != nil || id <= 0 {
			return nil, fmt.Errorf("invalid share recipient ID")
		}
		if _, duplicate := seen[id]; duplicate {
			return nil, fmt.Errorf("duplicate share recipient ID")
		}
		seen[id] = struct{}{}
		access.UserIDs = append(access.UserIDs, id)
	}
	return access, nil
}

func DeleteShare(c *gin.Context, shareId int) error {
	dep := dependency.FromContext(c)
	user := inventory.UserFromContext(c)
	shareClient := dep.ShareClient()

	ctx := context.WithValue(c, inventory.LoadShareFile{}, true)
	var (
		share *ent.Share
		err   error
	)
	if user.Edges.Group.Permissions.Enabled(int(types.GroupPermissionIsAdmin)) {
		share, err = shareClient.GetByID(ctx, shareId)
	} else {
		share, err = shareClient.GetByIDUser(ctx, shareId, user.ID)
	}
	if err != nil {
		return serializer.NewError(serializer.CodeNotFound, "share not found", err)
	}

	if err := shareClient.Delete(c, share.ID); err != nil {
		return serializer.NewError(serializer.CodeDBError, "Failed to delete share", err)
	}

	if rec := dep.AuditRecorder(); rec != nil {
		rec.Record(c, audit.Entry{
			Action:     "share.delete",
			Category:   "share",
			TargetType: "share",
			TargetID:   hashid.EncodeShareID(dep.HashIDEncoder(), share.ID),
		})
	}

	return nil
}
