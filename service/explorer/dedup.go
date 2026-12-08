package explorer

import (
	"context"
	"time"

	"github.com/cloudreve/Cloudreve/v4/application/dependency"
	"github.com/cloudreve/Cloudreve/v4/inventory"
	"github.com/cloudreve/Cloudreve/v4/pkg/filemanager/manager"
	"github.com/cloudreve/Cloudreve/v4/pkg/hashid"
	"github.com/cloudreve/Cloudreve/v4/pkg/serializer"
)

type (
	ListDuplicateFilesParameterCtx struct{}
	ListDuplicateFilesService      struct {
		Page     int   `form:"page" binding:"min=0"`
		PageSize int   `form:"page_size" binding:"min=0,max=100"`
		MinSize  int64 `form:"min_size" binding:"min=0"`
	}

	DuplicateFileItemResponse struct {
		ID            string    `json:"id"`
		Name          string    `json:"name"`
		Path          string    `json:"path"`
		Size          int64     `json:"size"`
		UpdatedAt     time.Time `json:"updated_at"`
		CreatedAt     time.Time `json:"created_at"`
		PrimaryEntity string    `json:"primary_entity"`
		PolicyID      string    `json:"policy_id"`
	}

	DuplicateFileGroupResponse struct {
		ContentSHA256    string                      `json:"content_sha256"`
		Size             int64                       `json:"size"`
		StoragePolicyID  string                      `json:"storage_policy_id"`
		FileCount        int                         `json:"file_count"`
		DistinctEntities int                         `json:"distinct_entities"`
		ReclaimableBytes int64                       `json:"reclaimable_bytes"`
		Files            []DuplicateFileItemResponse `json:"files"`
	}

	DuplicateFilesResponse struct {
		Groups                []DuplicateFileGroupResponse `json:"groups"`
		TotalGroups           int                          `json:"total_groups"`
		TotalDuplicateFiles   int                          `json:"total_duplicate_files"`
		TotalReclaimableBytes int64                        `json:"total_reclaimable_bytes"`
		Page                  int                          `json:"page"`
		PageSize              int                          `json:"page_size"`
	}
)

// List lists duplicate active file groups owned by the current authenticated user.
func (s *ListDuplicateFilesService) List(c context.Context) (*DuplicateFilesResponse, error) {
	dep := dependency.FromContext(c)
	user := inventory.UserFromContext(c)
	if user == nil || inventory.IsAnonymousUser(user) {
		return nil, serializer.NewError(serializer.CodeCheckLogin, "Login required", nil)
	}

	m := manager.NewFileManager(dep, user)
	defer m.Recycle()

	res, err := m.ListDuplicateFiles(c, &inventory.ListDuplicateFilesParameters{
		Page:     s.Page,
		PageSize: s.PageSize,
		MinSize:  s.MinSize,
	})
	if err != nil {
		return nil, err
	}

	return BuildDuplicateFilesResponse(res, dep.HashIDEncoder()), nil
}

// BuildDuplicateFilesResponse formats inventory duplicate groups for JSON output.
func BuildDuplicateFilesResponse(res *inventory.ListDuplicateFilesResult, hasher hashid.Encoder) *DuplicateFilesResponse {
	groups := make([]DuplicateFileGroupResponse, 0, len(res.Groups))
	for _, g := range res.Groups {
		items := make([]DuplicateFileItemResponse, 0, len(g.Files))
		for _, entry := range g.Files {
			items = append(items, DuplicateFileItemResponse{
				ID:            hashid.EncodeFileID(hasher, entry.File.ID),
				Name:          entry.File.Name,
				Path:          "cloudreve://my" + entry.Path,
				Size:          entry.File.Size,
				UpdatedAt:     entry.File.UpdatedAt,
				CreatedAt:     entry.File.CreatedAt,
				PrimaryEntity: hashid.EncodeEntityID(hasher, entry.PrimaryEntity.ID),
				PolicyID:      hashid.EncodePolicyID(hasher, entry.PrimaryEntity.StoragePolicyEntities),
			})
		}
		groups = append(groups, DuplicateFileGroupResponse{
			ContentSHA256:    g.ContentSHA256,
			Size:             g.Size,
			StoragePolicyID:  hashid.EncodePolicyID(hasher, g.StoragePolicyID),
			FileCount:        g.FileCount,
			DistinctEntities: g.DistinctEntities,
			ReclaimableBytes: g.ReclaimableBytes,
			Files:            items,
		})
	}

	return &DuplicateFilesResponse{
		Groups:                groups,
		TotalGroups:           res.TotalGroups,
		TotalDuplicateFiles:   res.TotalDuplicateFiles,
		TotalReclaimableBytes: res.TotalReclaimableBytes,
		Page:                  res.Page,
		PageSize:              res.PageSize,
	}
}
