package inventory

import (
	"context"
	"fmt"
	"sort"
	"strings"
	"time"

	"entgo.io/ent/dialect/sql"
	"github.com/wzf2000/pagenest-drive/ent"
	"github.com/wzf2000/pagenest-drive/ent/entity"
	"github.com/wzf2000/pagenest-drive/ent/file"
	"github.com/wzf2000/pagenest-drive/inventory/types"
	"github.com/samber/lo"
)

const (
	defaultDuplicatePageSize = 20
	maxDuplicatePageSize     = 100
)

type (
	DedupReuseParameters struct {
		OwnerID         int
		Parent          *ent.File
		ExistingFile    *ent.File
		FileName        string
		Metadata        map[string]string
		MetadataPrivate map[string]bool
		StoragePolicyID int
		Size            int64
		ContentSHA256   string
		ModifiedAt      *time.Time
	}

	DedupReuseResult struct {
		Matched     bool
		File        *ent.File
		Entity      *ent.Entity
		StorageDiff StorageDiff
	}

	ListDuplicateFilesParameters struct {
		Page     int
		PageSize int
		MinSize  int64
	}

	DuplicateFileEntry struct {
		File          *ent.File
		PrimaryEntity *ent.Entity
		Path          string
	}

	DuplicateFileGroup struct {
		ContentSHA256    string
		Size             int64
		StoragePolicyID  int
		FileCount        int
		DistinctEntities int
		ReclaimableBytes int64
		Files            []*DuplicateFileEntry
	}

	ListDuplicateFilesResult struct {
		Groups                []*DuplicateFileGroup
		TotalGroups           int
		TotalDuplicateFiles   int
		TotalReclaimableBytes int64
		Page                  int
		PageSize              int
	}
)

// NormalizeSHA256 validates a 64-character hexadecimal SHA-256 digest and returns
// its lowercase canonical representation.
func NormalizeSHA256(raw string) (string, bool) {
	if len(raw) != 64 {
		return "", false
	}
	var b strings.Builder
	b.Grow(64)
	for i := 0; i < len(raw); i++ {
		c := raw[i]
		switch {
		case c >= '0' && c <= '9', c >= 'a' && c <= 'f':
			b.WriteByte(c)
		case c >= 'A' && c <= 'F':
			b.WriteByte(c + ('a' - 'A'))
		default:
			return "", false
		}
	}
	return b.String(), true
}

func (f *fileClient) SetEntityContentSHA256(ctx context.Context, target *ent.File, entityID int, sha256 string) error {
	if target == nil || entityID <= 0 {
		return fmt.Errorf("invalid target file or entity id")
	}
	normalized, ok := NormalizeSHA256(sha256)
	if !ok {
		return fmt.Errorf("invalid content_sha256 digest")
	}

	affected, err := f.client.Entity.Update().
		Where(
			entity.ID(entityID),
			entity.DeletedAtIsNil(),
			entity.ReferenceCountGT(0),
			entity.Type(int(types.EntityTypeVersion)),
			entity.HasFileWith(file.ID(target.ID), file.OwnerID(target.OwnerID), file.DeletedAtIsNil()),
		).
		SetContentSha256(normalized).
		Save(ctx)
	if err != nil {
		return fmt.Errorf("failed to persist content_sha256 for entity %d: %w", entityID, err)
	}
	if affected == 0 {
		return fmt.Errorf("target entity %d not eligible for content_sha256 update: %w", entityID, ErrStaleEntityReference)
	}
	return nil
}

func (f *fileClient) CapEntitiesKeeping(ctx context.Context, target *ent.File, owner *ent.User, max int,
	entityType types.EntityType, keepEntityID int) (StorageDiff, error) {
	entities, err := target.Edges.EntitiesOrErr()
	if err != nil {
		return nil, fmt.Errorf("failed to cap file entities: %w", err)
	}

	typed := make([]*ent.Entity, 0, len(entities))
	for _, e := range entities {
		if e.Type == int(entityType) {
			typed = append(typed, e)
		}
	}

	sort.SliceStable(typed, func(i, j int) bool {
		if keepEntityID > 0 {
			if typed[i].ID == keepEntityID {
				return true
			}
			if typed[j].ID == keepEntityID {
				return false
			}
		}
		return typed[i].ID > typed[j].ID
	})

	diff := make(StorageDiff)
	for idx, e := range typed {
		if idx < max || (keepEntityID > 0 && e.ID == keepEntityID) {
			continue
		}
		newDiff, err := f.UnlinkEntity(ctx, e, target, owner)
		if err != nil {
			return diff, fmt.Errorf("failed to cap file entities: %w", err)
		}
		diff.Merge(newDiff)
	}
	return diff, nil
}

func (f *fileClient) ReuseEntityByContentSHA256(ctx context.Context, args *DedupReuseParameters) (*DedupReuseResult, error) {
	if args == nil || args.StoragePolicyID <= 0 || args.Size < 0 {
		return &DedupReuseResult{Matched: false}, nil
	}
	if args.ExistingFile == nil && args.Parent == nil {
		return nil, fmt.Errorf("dedup reuse requires parent or existing file")
	}

	sha, ok := NormalizeSHA256(args.ContentSHA256)
	if !ok {
		return &DedupReuseResult{Matched: false}, nil
	}

	candidates, err := f.client.Entity.Query().
		Where(
			entity.StoragePolicyEntities(args.StoragePolicyID),
			entity.Size(args.Size),
			entity.ContentSha256(sha),
			entity.Type(int(types.EntityTypeVersion)),
			entity.ReferenceCountGT(0),
			entity.UploadSessionIDIsNil(),
			entity.DeletedAtIsNil(),
			entity.HasFileWith(file.DeletedAtIsNil()),
		).
		Order(entity.ByID()).
		Limit(5).
		All(ctx)
	if err != nil {
		return nil, fmt.Errorf("failed to query dedup candidates: %w", err)
	}
	if len(candidates) == 0 {
		return &DedupReuseResult{Matched: false}, nil
	}

	for _, cand := range candidates {
		if args.ExistingFile != nil {
			res, claimed, err := f.reuseEntityOnExistingFile(ctx, args, cand, sha)
			if err != nil {
				return nil, err
			}
			if claimed {
				return res, nil
			}
			continue
		}

		res, claimed, err := f.reuseEntityOnNewFile(ctx, args, cand, sha)
		if err != nil {
			return nil, err
		}
		if claimed {
			return res, nil
		}
	}

	return &DedupReuseResult{Matched: false}, nil
}

func (f *fileClient) claimVerifiedDedupEntity(ctx context.Context, candID, policyID int, size int64, sha string) (*ent.Entity, bool, error) {
	// Single-table atomic CAS matches Copy's liveness serialization pattern and
	// prevents reusing unverified, cross-policy, uploading, or deleted entities.
	affected, err := f.client.Entity.Update().
		Where(
			entity.ID(candID),
			entity.StoragePolicyEntities(policyID),
			entity.Size(size),
			entity.ContentSha256(sha),
			entity.Type(int(types.EntityTypeVersion)),
			entity.ReferenceCountGT(0),
			entity.UploadSessionIDIsNil(),
			entity.DeletedAtIsNil(),
			entity.HasFileWith(file.DeletedAtIsNil()),
		).
		AddReferenceCount(1).
		Save(ctx)
	if err != nil {
		return nil, false, fmt.Errorf("failed to increment dedup entity reference count: %w", err)
	}
	if affected != 1 {
		return nil, false, nil
	}

	reloaded, err := f.client.Entity.Query().
		Where(
			entity.ID(candID),
			entity.StoragePolicyEntities(policyID),
			entity.Size(size),
			entity.ContentSha256(sha),
			entity.Type(int(types.EntityTypeVersion)),
			entity.ReferenceCountGT(0),
			entity.UploadSessionIDIsNil(),
			entity.DeletedAtIsNil(),
			entityRemovalRowLock,
		).
		Only(ctx)
	if err != nil {
		return nil, false, fmt.Errorf("failed to lock reused entity %d: %w", candID, err)
	}
	return reloaded, true, nil
}

func (f *fileClient) reuseEntityOnNewFile(ctx context.Context, args *DedupReuseParameters, cand *ent.Entity, sha string) (*DedupReuseResult, bool, error) {
	if args.Parent == nil || args.FileName == "" {
		return nil, false, fmt.Errorf("dedup new file requires parent and file name")
	}

	reused, claimed, err := f.claimVerifiedDedupEntity(ctx, cand.ID, args.StoragePolicyID, args.Size, sha)
	if err != nil || !claimed {
		return nil, claimed, err
	}

	fileStm := f.client.File.Create().
		SetOwnerID(args.Parent.OwnerID).
		SetType(int(types.FileTypeFile)).
		SetName(args.FileName).
		SetParent(args.Parent).
		SetIsSymbolic(false).
		SetStoragePoliciesID(args.StoragePolicyID).
		SetSize(reused.Size).
		SetPrimaryEntity(reused.ID)
	if args.ModifiedAt != nil {
		fileStm.SetUpdatedAt(*args.ModifiedAt)
	}

	newFile, err := fileStm.Save(ctx)
	if err != nil {
		return nil, false, fmt.Errorf("failed to create deduplicated file: %w", err)
	}

	if err := f.client.File.UpdateOne(newFile).AddEntities(reused).Exec(ctx); err != nil {
		return nil, false, fmt.Errorf("failed to link reused entity %d to file %d: %w", reused.ID, newFile.ID, err)
	}

	if len(args.Metadata) > 0 {
		_, err := f.client.Metadata.CreateBulk(lo.MapToSlice(args.Metadata, func(key, value string) *ent.MetadataCreate {
			_, isPrivate := args.MetadataPrivate[key]
			return f.client.Metadata.Create().
				SetName(key).
				SetValue(value).
				SetFile(newFile).
				SetIsPublic(!isPrivate)
		})...).Save(ctx)
		if err != nil {
			return nil, false, fmt.Errorf("failed to create metadata for deduplicated file: %w", err)
		}
	}

	newFile.Edges.Entities = []*ent.Entity{reused}
	return &DedupReuseResult{
		Matched:     true,
		File:        newFile,
		Entity:      reused,
		StorageDiff: StorageDiff{args.Parent.OwnerID: reused.Size},
	}, true, nil
}

func (f *fileClient) reuseEntityOnExistingFile(ctx context.Context, args *DedupReuseParameters, cand *ent.Entity, sha string) (*DedupReuseResult, bool, error) {
	target := args.ExistingFile
	if target.OwnerID != args.OwnerID || target.IsSymbolic || target.Type != int(types.FileTypeFile) {
		return nil, false, fmt.Errorf("existing file not eligible for dedup reuse")
	}

	alreadyLinked, err := f.client.Entity.Query().
		Where(
			entity.ID(cand.ID),
			entity.HasFileWith(file.ID(target.ID)),
		).
		Exist(ctx)
	if err != nil {
		return nil, false, fmt.Errorf("failed to check existing file entity link: %w", err)
	}

	var (
		reused *ent.Entity
		diff   StorageDiff
	)
	if alreadyLinked {
		reused, err = f.client.Entity.Query().
			Where(
				entity.ID(cand.ID),
				entity.StoragePolicyEntities(args.StoragePolicyID),
				entity.Size(args.Size),
				entity.ContentSha256(sha),
				entity.Type(int(types.EntityTypeVersion)),
				entity.ReferenceCountGT(0),
				entity.UploadSessionIDIsNil(),
				entity.DeletedAtIsNil(),
				entityRemovalRowLock,
			).
			Only(ctx)
		if err != nil {
			if ent.IsNotFound(err) {
				return nil, false, nil
			}
			return nil, false, fmt.Errorf("failed to lock linked dedup entity %d: %w", cand.ID, err)
		}
		fileUpdate := f.client.File.UpdateOneID(target.ID).
			Where(file.OwnerID(target.OwnerID), file.DeletedAtIsNil()).
			SetPrimaryEntity(reused.ID).
			SetSize(reused.Size)
		if args.ModifiedAt != nil {
			fileUpdate.SetUpdatedAt(*args.ModifiedAt)
		}
		if err := fileUpdate.Exec(ctx); err != nil {
			return nil, false, fmt.Errorf("failed to update existing file primary entity: %w", err)
		}
	} else {
		var claimed bool
		reused, claimed, err = f.claimVerifiedDedupEntity(ctx, cand.ID, args.StoragePolicyID, args.Size, sha)
		if err != nil || !claimed {
			return nil, claimed, err
		}

		fileUpdate := f.client.File.UpdateOneID(target.ID).
			Where(file.OwnerID(target.OwnerID), file.DeletedAtIsNil()).
			AddEntities(reused).
			SetPrimaryEntity(reused.ID).
			SetSize(reused.Size)
		if args.ModifiedAt != nil {
			fileUpdate.SetUpdatedAt(*args.ModifiedAt)
		}
		if err := fileUpdate.Exec(ctx); err != nil {
			return nil, false, fmt.Errorf("failed to link reused entity to existing file: %w", err)
		}
		diff = StorageDiff{target.OwnerID: reused.Size}
	}

	updatedFile, err := f.client.File.Query().
		Where(file.ID(target.ID), file.OwnerID(target.OwnerID), file.DeletedAtIsNil()).
		WithEntities(func(q *ent.EntityQuery) {
			q.Where(entity.DeletedAtIsNil()).Order(entity.ByID(sql.OrderDesc()))
		}).
		Only(ctx)
	if err != nil {
		return nil, false, fmt.Errorf("failed to reload updated file after dedup reuse: %w", err)
	}

	return &DedupReuseResult{
		Matched:     true,
		File:        updatedFile,
		Entity:      reused,
		StorageDiff: diff,
	}, true, nil
}

func (f *fileClient) ListDuplicateFiles(ctx context.Context, ownerID int, args *ListDuplicateFilesParameters) (*ListDuplicateFilesResult, error) {
	if ownerID <= 0 {
		return nil, fmt.Errorf("invalid owner id %d", ownerID)
	}
	page := 0
	pageSize := defaultDuplicatePageSize
	var minSize int64
	if args != nil {
		if args.Page > 0 {
			page = args.Page
		}
		if args.PageSize > 0 {
			pageSize = args.PageSize
		}
		if pageSize > maxDuplicatePageSize {
			pageSize = maxDuplicatePageSize
		}
		if args.MinSize > 0 {
			minSize = args.MinSize
		}
	}

	activeFolderPaths, err := f.activeFolderVirtualPaths(ctx, ownerID)
	if err != nil {
		return nil, err
	}

	fileQuery := f.client.File.Query().
		Where(
			file.OwnerID(ownerID),
			file.Type(int(types.FileTypeFile)),
			file.IsSymbolic(false),
			file.FileChildrenNotNil(),
			file.PrimaryEntityNotNil(),
			file.DeletedAtIsNil(),
		).
		WithEntities(func(q *ent.EntityQuery) {
			q.Where(
				entity.DeletedAtIsNil(),
				entity.Type(int(types.EntityTypeVersion)),
				entity.ReferenceCountGT(0),
				entity.UploadSessionIDIsNil(),
				entity.ContentSha256NEQ(""),
			)
		})
	if minSize > 0 {
		fileQuery.Where(file.SizeGTE(minSize))
	}

	files, err := fileQuery.All(ctx)
	if err != nil {
		return nil, fmt.Errorf("failed to query user files for duplicates: %w", err)
	}

	type groupKey struct {
		sha  string
		size int64
	}
	type groupAccumulator struct {
		group     *DuplicateFileGroup
		entityIDs map[int]struct{}
	}

	grouped := make(map[groupKey]*groupAccumulator)
	for _, fi := range files {
		parentPath, active := activeFolderPaths[fi.FileChildren]
		if !active {
			continue
		}
		var primary *ent.Entity
		for _, e := range fi.Edges.Entities {
			if e.ID == fi.PrimaryEntity {
				primary = e
				break
			}
		}
		if primary == nil || primary.Size < minSize {
			continue
		}
		sha, ok := NormalizeSHA256(primary.ContentSha256)
		if !ok {
			continue
		}

		key := groupKey{sha: sha, size: primary.Size}
		acc, exists := grouped[key]
		if !exists {
			acc = &groupAccumulator{
				group: &DuplicateFileGroup{
					ContentSHA256:   sha,
					Size:            primary.Size,
					StoragePolicyID: primary.StoragePolicyEntities,
				},
				entityIDs: make(map[int]struct{}),
			}
			grouped[key] = acc
		}
		acc.entityIDs[primary.ID] = struct{}{}
		entryPath := strings.TrimRight(parentPath, "/") + "/" + fi.Name
		if !strings.HasPrefix(entryPath, "/") {
			entryPath = "/" + entryPath
		}
		acc.group.Files = append(acc.group.Files, &DuplicateFileEntry{
			File:          fi,
			PrimaryEntity: primary,
			Path:          entryPath,
		})
	}

	allGroups := make([]*DuplicateFileGroup, 0, len(grouped))
	totalDupFiles := 0
	var totalReclaimable int64
	for _, acc := range grouped {
		if len(acc.group.Files) < 2 {
			continue
		}
		sort.Slice(acc.group.Files, func(i, j int) bool {
			a, b := acc.group.Files[i].File, acc.group.Files[j].File
			if !a.UpdatedAt.Equal(b.UpdatedAt) {
				return a.UpdatedAt.After(b.UpdatedAt)
			}
			return a.ID < b.ID
		})
		acc.group.FileCount = len(acc.group.Files)
		acc.group.DistinctEntities = len(acc.entityIDs)
		acc.group.ReclaimableBytes = int64(acc.group.FileCount-1) * acc.group.Size
		totalDupFiles += acc.group.FileCount
		totalReclaimable += acc.group.ReclaimableBytes
		allGroups = append(allGroups, acc.group)
	}

	sort.Slice(allGroups, func(i, j int) bool {
		if allGroups[i].ReclaimableBytes != allGroups[j].ReclaimableBytes {
			return allGroups[i].ReclaimableBytes > allGroups[j].ReclaimableBytes
		}
		if allGroups[i].Size != allGroups[j].Size {
			return allGroups[i].Size > allGroups[j].Size
		}
		return allGroups[i].ContentSHA256 < allGroups[j].ContentSHA256
	})

	start := page * pageSize
	if start >= len(allGroups) {
		return &ListDuplicateFilesResult{
			Groups:                []*DuplicateFileGroup{},
			TotalGroups:           len(allGroups),
			TotalDuplicateFiles:   totalDupFiles,
			TotalReclaimableBytes: totalReclaimable,
			Page:                  page,
			PageSize:              pageSize,
		}, nil
	}
	end := start + pageSize
	if end > len(allGroups) {
		end = len(allGroups)
	}

	return &ListDuplicateFilesResult{
		Groups:                allGroups[start:end],
		TotalGroups:           len(allGroups),
		TotalDuplicateFiles:   totalDupFiles,
		TotalReclaimableBytes: totalReclaimable,
		Page:                  page,
		PageSize:              pageSize,
	}, nil
}

func (f *fileClient) ActiveFolderVirtualPaths(ctx context.Context, ownerID int) (map[int]string, error) {
	return f.activeFolderVirtualPaths(ctx, ownerID)
}

func (f *fileClient) activeFolderVirtualPaths(ctx context.Context, ownerID int) (map[int]string, error) {
	folders, err := f.client.File.Query().
		Where(
			file.OwnerID(ownerID),
			file.Type(int(types.FileTypeFolder)),
			file.DeletedAtIsNil(),
		).
		Select(file.FieldID, file.FieldName, file.FieldFileChildren).
		All(ctx)
	if err != nil {
		return nil, fmt.Errorf("failed to query user folders: %w", err)
	}

	childrenByParent := make(map[int][]*ent.File, len(folders))
	rootID := 0
	for _, folder := range folders {
		if folder.FileChildren == 0 {
			if folder.Name == RootFolderName {
				rootID = folder.ID
			}
			// Non-root top-level folders (e.g. soft-deleted trashed folders) have
			// FileChildren == 0 and non-empty UUID names; skip them so trashed
			// subtrees are excluded from duplicate analysis.
			continue
		}
		childrenByParent[folder.FileChildren] = append(childrenByParent[folder.FileChildren], folder)
	}

	paths := make(map[int]string, len(folders))
	if rootID == 0 {
		return paths, nil
	}

	paths[rootID] = "/"
	queue := []int{rootID}
	for len(queue) > 0 {
		currID := queue[0]
		queue = queue[1:]
		parentPath := paths[currID]
		for _, child := range childrenByParent[currID] {
			if _, seen := paths[child.ID]; seen {
				continue
			}
			if parentPath == "/" {
				paths[child.ID] = "/" + child.Name
			} else {
				paths[child.ID] = parentPath + "/" + child.Name
			}
			queue = append(queue, child.ID)
		}
	}
	return paths, nil
}
