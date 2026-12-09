package ext

import (
	"context"
	"path"
	"strings"

	"github.com/wzf2000/pagenest-drive/ent/file"
	"github.com/wzf2000/pagenest-drive/inventory"
	"github.com/wzf2000/pagenest-drive/inventory/types"
	"github.com/wzf2000/pagenest-drive/pkg/filemanager/fs"
	"github.com/wzf2000/pagenest-drive/pkg/filemanager/manager"
	"github.com/wzf2000/pagenest-drive/pkg/hashid"
	"github.com/wzf2000/pagenest-drive/pkg/serializer"
	"github.com/wzf2000/pagenest-drive/service/explorer"
)

type (
	CleanDuplicatesInput struct {
		FileIDs        []string `json:"file_ids"`
		AllowDeleteAll bool     `json:"allow_delete_all"`
		SkipSoftDelete bool     `json:"skip_soft_delete"`
	}

	CleanDuplicatesResponse struct {
		DeletedIDs            []string `json:"deleted_ids"`
		DeletedCount          int      `json:"deleted_count"`
		ReclaimedBytes        int64    `json:"reclaimed_bytes"`
		TotalGroups           int      `json:"total_groups"`
		TotalDuplicateFiles   int      `json:"total_duplicate_files"`
		TotalReclaimableBytes int64    `json:"total_reclaimable_bytes"`
	}
)

// ListDuplicates returns duplicate file groups owned by the authenticated user using 1-based pagination.
func ListDuplicates(c context.Context, page, pageSize int, minSize int64) (*explorer.DuplicateFilesResponse, error) {
	dep, actor, err := requireAuthenticatedUser(c)
	if err != nil {
		return nil, err
	}

	if page < 1 {
		page = 1
	}
	if pageSize <= 0 || pageSize > 100 {
		pageSize = 20
	}
	if minSize < 0 {
		return nil, serializer.NewError(serializer.CodeParamErr, "min_size cannot be negative", nil)
	}

	m := manager.NewFileManager(dep, actor)
	defer m.Recycle()

	res, err := m.ListDuplicateFiles(c, &inventory.ListDuplicateFilesParameters{
		Page:     page - 1,
		PageSize: pageSize,
		MinSize:  minSize,
	})
	if err != nil {
		return nil, serializer.NewError(serializer.CodeDBError, "Failed to query duplicate files", err)
	}

	resp := explorer.BuildDuplicateFilesResponse(res, dep.HashIDEncoder())
	resp.Page = page
	return resp, nil
}

// CleanDuplicates deletes selected redundant duplicate files with ownership validation and keep-one safety checks.
func CleanDuplicates(c context.Context, req *CleanDuplicatesInput) (*CleanDuplicatesResponse, error) {
	dep, actor, err := requireAuthenticatedUser(c)
	if err != nil {
		return nil, err
	}
	if req == nil || len(req.FileIDs) == 0 {
		return nil, serializer.NewError(serializer.CodeParamErr, "At least one duplicate file ID is required", nil)
	}

	hasher := dep.HashIDEncoder()
	targetIDs := make([]int, 0, len(req.FileIDs))
	targetIDToEncoded := make(map[int]string, len(req.FileIDs))
	seen := make(map[int]struct{}, len(req.FileIDs))
	for _, rawID := range req.FileIDs {
		trimmed := strings.TrimSpace(rawID)
		if trimmed == "" {
			continue
		}
		id, err := hasher.Decode(trimmed, hashid.FileID)
		if err != nil {
			return nil, serializer.NewError(serializer.CodeParamErr, "Invalid file ID", err)
		}
		if _, ok := seen[id]; !ok {
			seen[id] = struct{}{}
			targetIDs = append(targetIDs, id)
			targetIDToEncoded[id] = trimmed
		}
	}
	if len(targetIDs) == 0 {
		return nil, serializer.NewError(serializer.CodeParamErr, "At least one duplicate file ID is required", nil)
	}

	db := dep.DBClient()
	files, err := db.File.Query().
		Where(
			file.IDIn(targetIDs...),
			file.OwnerID(actor.ID),
			file.Type(int(types.FileTypeFile)),
			file.IsSymbolic(false),
			file.FileChildrenNotNil(),
			file.DeletedAtIsNil(),
		).
		All(c)
	if err != nil {
		return nil, serializer.NewError(serializer.CodeDBError, "Failed to verify duplicate files", err)
	}
	if len(files) != len(targetIDs) {
		return nil, serializer.NewError(serializer.CodeNoPermissionErr, "One or more selected files were not found or cannot be modified", nil)
	}

	activeFolders, err := dep.FileClient().ActiveFolderVirtualPaths(c, actor.ID)
	if err != nil {
		return nil, serializer.NewError(serializer.CodeDBError, "Failed to verify active folder paths", err)
	}

	baseMyURI, err := fs.NewUriFromString(fs.NewMyUri(""))
	if err != nil {
		return nil, serializer.NewError(serializer.CodeInternalSetting, "Failed to build base drive URI", err)
	}

	// Build a lookup from file ID -> duplicate group key across all active duplicate groups.
	m := manager.NewFileManager(dep, actor)
	defer m.Recycle()

	type groupSummary struct {
		key        string
		totalFiles int
		selected   int
	}
	groupByKey := make(map[string]*groupSummary)
	fileGroupKey := make(map[int]string)
	for dupPage := 0; ; dupPage++ {
		pageRes, err := m.ListDuplicateFiles(c, &inventory.ListDuplicateFilesParameters{
			Page:     dupPage,
			PageSize: 100,
		})
		if err != nil {
			return nil, serializer.NewError(serializer.CodeDBError, "Failed to verify duplicate group state", err)
		}
		for _, g := range pageRes.Groups {
			key := g.ContentSHA256 + ":" + hashid.EncodePolicyID(hasher, g.StoragePolicyID)
			groupByKey[key] = &groupSummary{
				key:        key,
				totalFiles: len(g.Files),
			}
			for _, item := range g.Files {
				fileGroupKey[item.File.ID] = key
			}
		}
		if len(pageRes.Groups) == 0 || len(groupByKey) >= pageRes.TotalGroups {
			break
		}
	}

	uris := make([]*fs.URI, 0, len(files))
	deletedIDs := make([]string, 0, len(files))
	var reclaimedBytes int64
	for _, fi := range files {
		parentPath, active := activeFolders[fi.FileChildren]
		if !active {
			return nil, serializer.NewError(serializer.CodeNotFound, "One or more selected files are in trash", nil)
		}
		gKey, isDuplicate := fileGroupKey[fi.ID]
		if !isDuplicate {
			return nil, serializer.NewError(serializer.CodeParamErr, "Selected file is not part of an active duplicate group", nil)
		}
		groupByKey[gKey].selected++

		var vPath string
		if parentPath == "/" {
			vPath = fi.Name
		} else {
			vPath = strings.TrimPrefix(path.Join(parentPath, fi.Name), "/")
		}
		uris = append(uris, baseMyURI.JoinRaw(vPath))
		deletedIDs = append(deletedIDs, targetIDToEncoded[fi.ID])
		reclaimedBytes += fi.Size
	}

	if !req.AllowDeleteAll {
		for _, gs := range groupByKey {
			if gs.selected > 0 && gs.selected >= gs.totalFiles {
				return nil, serializer.NewError(
					serializer.CodeParamErr,
					"At least one copy must be kept for each duplicate group unless allow_delete_all is confirmed",
					nil,
				)
			}
		}
	}

	var deleteOpts []fs.Option
	if req.SkipSoftDelete {
		deleteOpts = append(deleteOpts, fs.WithSkipSoftDelete(true))
	}
	if err := m.Delete(c, uris, deleteOpts...); err != nil {
		return nil, serializer.NewError(serializer.CodeDBError, "Failed to delete selected duplicate files", err)
	}

	if indexer := dep.SearchIndexer(); indexer != nil {
		indexer.EnqueueDelete(c, targetIDs...)
	}

	remaining, err := m.ListDuplicateFiles(c, &inventory.ListDuplicateFilesParameters{
		Page:     0,
		PageSize: 1,
	})
	if err != nil {
		return &CleanDuplicatesResponse{
			DeletedIDs:     deletedIDs,
			DeletedCount:   len(deletedIDs),
			ReclaimedBytes: reclaimedBytes,
		}, nil
	}

	return &CleanDuplicatesResponse{
		DeletedIDs:            deletedIDs,
		DeletedCount:          len(deletedIDs),
		ReclaimedBytes:        reclaimedBytes,
		TotalGroups:           remaining.TotalGroups,
		TotalDuplicateFiles:   remaining.TotalDuplicateFiles,
		TotalReclaimableBytes: remaining.TotalReclaimableBytes,
	}, nil
}
