package ext

import (
	"context"
	"math"
	"path"
	"sort"
	"strings"
	"time"

	"github.com/wzf2000/pagenest-drive/ent/file"
	"github.com/wzf2000/pagenest-drive/inventory/types"
	"github.com/wzf2000/pagenest-drive/pkg/filemanager/fs"
	"github.com/wzf2000/pagenest-drive/pkg/filemanager/manager"
	"github.com/wzf2000/pagenest-drive/pkg/hashid"
	"github.com/wzf2000/pagenest-drive/pkg/pat"
	"github.com/wzf2000/pagenest-drive/pkg/serializer"
)

const (
	DefaultStorageInsightsColdDays     = 180
	DefaultStorageInsightsColdMinBytes = 5 * 1024 * 1024 // 5 MiB

	maxStorageInsightsTopFiles   = 20
	maxStorageInsightsTopFolders = 10
	maxStorageInsightsColdFiles  = 20
	storageInsightsBatchSize     = 1000
	storageInsightsMaxColdDays   = 3650
)

const (
	StorageCategoryDocuments = "documents"
	StorageCategoryPhotos    = "photos"
	StorageCategoryVideo     = "video"
	StorageCategoryAudio     = "audio"
	StorageCategoryArchives  = "archives"
	StorageCategoryOther     = "other"
)

var storageCategoryOrder = []string{
	StorageCategoryDocuments,
	StorageCategoryPhotos,
	StorageCategoryVideo,
	StorageCategoryAudio,
	StorageCategoryArchives,
	StorageCategoryOther,
}

var storageCategoryByExt = map[string]string{
	// documents
	"pdf": StorageCategoryDocuments, "doc": StorageCategoryDocuments, "docx": StorageCategoryDocuments,
	"xls": StorageCategoryDocuments, "xlsx": StorageCategoryDocuments, "ppt": StorageCategoryDocuments,
	"pptx": StorageCategoryDocuments, "txt": StorageCategoryDocuments, "md": StorageCategoryDocuments,
	"markdown": StorageCategoryDocuments, "rtf": StorageCategoryDocuments, "odt": StorageCategoryDocuments,
	"ods": StorageCategoryDocuments, "odp": StorageCategoryDocuments, "csv": StorageCategoryDocuments,
	"json": StorageCategoryDocuments, "xml": StorageCategoryDocuments, "yaml": StorageCategoryDocuments,
	"yml": StorageCategoryDocuments, "toml": StorageCategoryDocuments, "epub": StorageCategoryDocuments,
	"mobi": StorageCategoryDocuments, "azw3": StorageCategoryDocuments, "pages": StorageCategoryDocuments,
	"numbers": StorageCategoryDocuments, "key": StorageCategoryDocuments, "tex": StorageCategoryDocuments,
	"html": StorageCategoryDocuments, "htm": StorageCategoryDocuments, "log": StorageCategoryDocuments,
	"ini": StorageCategoryDocuments, "conf": StorageCategoryDocuments,

	// photos
	"jpg": StorageCategoryPhotos, "jpeg": StorageCategoryPhotos, "png": StorageCategoryPhotos,
	"webp": StorageCategoryPhotos, "gif": StorageCategoryPhotos, "bmp": StorageCategoryPhotos,
	"svg": StorageCategoryPhotos, "heic": StorageCategoryPhotos, "heif": StorageCategoryPhotos,
	"avif": StorageCategoryPhotos, "tif": StorageCategoryPhotos, "tiff": StorageCategoryPhotos,
	"ico": StorageCategoryPhotos, "raw": StorageCategoryPhotos, "dng": StorageCategoryPhotos,
	"cr2": StorageCategoryPhotos, "cr3": StorageCategoryPhotos, "nef": StorageCategoryPhotos,
	"arw": StorageCategoryPhotos, "orf": StorageCategoryPhotos, "rw2": StorageCategoryPhotos,
	"psd": StorageCategoryPhotos, "ai": StorageCategoryPhotos,

	// video
	"mp4": StorageCategoryVideo, "mkv": StorageCategoryVideo, "mov": StorageCategoryVideo,
	"avi": StorageCategoryVideo, "webm": StorageCategoryVideo, "flv": StorageCategoryVideo,
	"wmv": StorageCategoryVideo, "m4v": StorageCategoryVideo, "mpg": StorageCategoryVideo,
	"mpeg": StorageCategoryVideo, "ts": StorageCategoryVideo, "m2ts": StorageCategoryVideo,
	"3gp": StorageCategoryVideo, "ogv": StorageCategoryVideo,

	// audio
	"mp3": StorageCategoryAudio, "flac": StorageCategoryAudio, "wav": StorageCategoryAudio,
	"m4a": StorageCategoryAudio, "aac": StorageCategoryAudio, "ogg": StorageCategoryAudio,
	"opus": StorageCategoryAudio, "wma": StorageCategoryAudio, "aiff": StorageCategoryAudio,
	"alac": StorageCategoryAudio, "mid": StorageCategoryAudio, "midi": StorageCategoryAudio,

	// archives
	"zip": StorageCategoryArchives, "tar": StorageCategoryArchives, "gz": StorageCategoryArchives,
	"tgz": StorageCategoryArchives, "bz2": StorageCategoryArchives, "xz": StorageCategoryArchives,
	"7z": StorageCategoryArchives, "rar": StorageCategoryArchives, "zst": StorageCategoryArchives,
	"iso": StorageCategoryArchives, "dmg": StorageCategoryArchives,
}

type (
	StorageInsightsOptions struct {
		ColdDays     int
		ColdMinBytes int64
		HasMinBytes  bool
		Now          time.Time
	}

	StorageCategoryBucketDTO struct {
		Key   string  `json:"key"`
		Bytes int64   `json:"bytes"`
		Count int     `json:"count"`
		Share float64 `json:"share"`
	}

	StorageInsightFileDTO struct {
		ID          string    `json:"id"`
		Name        string    `json:"name"`
		VirtualPath string    `json:"virtual_path"`
		FileURI     string    `json:"file_uri"`
		ParentURI   string    `json:"parent_uri"`
		Size        int64     `json:"size"`
		UpdatedAt   time.Time `json:"updated_at"`
		Category    string    `json:"category"`
		DaysStale   int       `json:"days_stale,omitempty"`
	}

	StorageInsightFolderDTO struct {
		ID          string  `json:"id"`
		Name        string  `json:"name"`
		VirtualPath string  `json:"virtual_path"`
		FileURI     string  `json:"file_uri"`
		Bytes       int64   `json:"bytes"`
		DirectBytes int64   `json:"direct_bytes"`
		FileCount   int     `json:"file_count"`
		Depth       int     `json:"depth"`
		Share       float64 `json:"share"`
	}

	StorageInsightsResponse struct {
		QuotaBytes           int64                      `json:"quota_bytes"`
		UsedBytes            int64                      `json:"used_bytes"`
		AnalyzedBytes        int64                      `json:"analyzed_bytes"`
		FileCount            int                        `json:"file_count"`
		FolderCount          int                        `json:"folder_count"`
		VaultExcluded        bool                       `json:"vault_excluded"`
		ScopedPathPrefix     string                     `json:"scoped_path_prefix,omitempty"`
		Categories           []StorageCategoryBucketDTO `json:"categories"`
		TopFiles             []StorageInsightFileDTO    `json:"top_files"`
		TopFolders           []StorageInsightFolderDTO  `json:"top_folders"`
		ColdFiles            []StorageInsightFileDTO    `json:"cold_files"`
		ColdTotalBytes       int64                      `json:"cold_total_bytes"`
		ColdTotalCount       int                        `json:"cold_total_count"`
		ColdDays             int                        `json:"cold_days"`
		ColdMinBytes         int64                      `json:"cold_min_bytes"`
		TrashBytes           int64                      `json:"trash_bytes"`
		TrashCount           int                        `json:"trash_count"`
		ReclaimableHintBytes int64                      `json:"reclaimable_hint_bytes"`
		GeneratedAt          time.Time                  `json:"generated_at"`
	}
)

// ClassifyStorageCategory maps a filename to one of the 6 canonical storage insight categories.
func ClassifyStorageCategory(name string) string {
	ext := strings.TrimPrefix(strings.ToLower(path.Ext(strings.TrimSpace(name))), ".")
	if ext == "" {
		return StorageCategoryOther
	}
	if cat, ok := storageCategoryByExt[ext]; ok {
		return cat
	}
	return StorageCategoryOther
}

func roundShare(part, total int64) float64 {
	if total <= 0 || part <= 0 {
		return 0
	}
	val := float64(part) / float64(total)
	if val > 1 {
		val = 1
	}
	return math.Round(val*10000) / 10000
}

func isPATPathRestricted(patCtx *pat.AuthContext) bool {
	if patCtx == nil {
		return false
	}
	norm := path.Clean("/" + strings.TrimPrefix(strings.TrimSpace(patCtx.PathPrefix), "/"))
	return norm != "/"
}

func buildMyURIString(baseMyURI *fs.URI, vPath string) string {
	cleaned := path.Clean("/" + strings.TrimPrefix(vPath, "/"))
	if cleaned == "/" {
		return fs.NewMyUri("")
	}
	if baseMyURI == nil {
		return fs.NewMyUri(strings.TrimPrefix(cleaned, "/"))
	}
	return baseMyURI.JoinRaw(strings.TrimPrefix(cleaned, "/")).String()
}

// GetStorageInsights computes live storage usage breakdowns, top files/directories,
// stale large files, and trash reclamation estimates strictly isolated to the current user
// and excluding zero-knowledge /vault paths (zero schema change).
func GetStorageInsights(ctx context.Context, opts StorageInsightsOptions) (*StorageInsightsResponse, error) {
	dep, actor, err := requireAuthenticatedUser(ctx)
	if err != nil {
		return nil, err
	}

	var patCtx *pat.AuthContext
	if p := pat.FromContext(ctx); p != nil {
		if !p.HasScope(pat.ScopeFilesRead) {
			return nil, serializer.NewError(serializer.CodeNoPermissionErr, "Personal access token lacks files:read scope", nil)
		}
		patCtx = p
	}
	if dep == nil || dep.DBClient() == nil || dep.FileClient() == nil {
		return nil, serializer.NewError(serializer.CodeInternalSetting, "Storage services unavailable", nil)
	}

	coldDays := opts.ColdDays
	if coldDays <= 0 {
		coldDays = DefaultStorageInsightsColdDays
	}
	if coldDays > storageInsightsMaxColdDays {
		coldDays = storageInsightsMaxColdDays
	}
	coldMinBytes := int64(DefaultStorageInsightsColdMinBytes)
	if opts.HasMinBytes {
		if opts.ColdMinBytes < 0 {
			return nil, serializer.NewError(serializer.CodeParamErr, "cold_min_bytes cannot be negative", nil)
		}
		coldMinBytes = opts.ColdMinBytes
	}
	now := opts.Now
	if now.IsZero() {
		now = time.Now().UTC()
	} else {
		now = now.UTC()
	}
	coldCutoff := now.AddDate(0, 0, -coldDays)
	patRestricted := isPATPathRestricted(patCtx)

	baseMyURI, err := fs.NewUriFromString(fs.NewMyUri(""))
	if err != nil {
		return nil, serializer.NewError(serializer.CodeInternalSetting, "Failed to construct base drive URI", err)
	}

	activeFolders, err := dep.FileClient().ActiveFolderVirtualPaths(ctx, actor.ID)
	if err != nil {
		return nil, serializer.NewError(serializer.CodeDBError, "Failed to resolve active folders", err)
	}

	type folderAcc struct {
		id          int
		name        string
		vPath       string
		bytes       int64
		directBytes int64
		fileCount   int
		depth       int
	}

	folderByPath := make(map[string]*folderAcc, len(activeFolders))
	folderCount := 0
	for fid, vPath := range activeFolders {
		clean := path.Clean("/" + strings.TrimPrefix(vPath, "/"))
		if isVaultProtectedPath(clean) {
			continue
		}
		if clean == "/" {
			continue
		}
		if patCtx != nil && !patCtx.AllowsPath(clean) {
			continue
		}
		folderCount++
		depth := strings.Count(strings.TrimPrefix(clean, "/"), "/") + 1
		folderByPath[clean] = &folderAcc{
			id:    fid,
			name:  path.Base(clean),
			vPath: clean,
			depth: depth,
		}
	}

	catBytes := make(map[string]int64, len(storageCategoryOrder))
	catCounts := make(map[string]int, len(storageCategoryOrder))

	type candidateFile struct {
		id         int
		name       string
		vPath      string
		parentPath string
		size       int64
		updatedAt  time.Time
		category   string
		daysStale  int
	}

	topFiles := make([]candidateFile, 0, maxStorageInsightsTopFiles+1)
	coldFiles := make([]candidateFile, 0, maxStorageInsightsColdFiles+1)

	insertTopFile := func(cand candidateFile) {
		topFiles = append(topFiles, cand)
		sort.Slice(topFiles, func(i, j int) bool {
			if topFiles[i].size != topFiles[j].size {
				return topFiles[i].size > topFiles[j].size
			}
			if !topFiles[i].updatedAt.Equal(topFiles[j].updatedAt) {
				return topFiles[i].updatedAt.After(topFiles[j].updatedAt)
			}
			return topFiles[i].id > topFiles[j].id
		})
		if len(topFiles) > maxStorageInsightsTopFiles {
			topFiles = topFiles[:maxStorageInsightsTopFiles]
		}
	}

	insertColdFile := func(cand candidateFile) {
		coldFiles = append(coldFiles, cand)
		sort.Slice(coldFiles, func(i, j int) bool {
			if coldFiles[i].size != coldFiles[j].size {
				return coldFiles[i].size > coldFiles[j].size
			}
			if !coldFiles[i].updatedAt.Equal(coldFiles[j].updatedAt) {
				return coldFiles[i].updatedAt.Before(coldFiles[j].updatedAt)
			}
			return coldFiles[i].id > coldFiles[j].id
		})
		if len(coldFiles) > maxStorageInsightsColdFiles {
			coldFiles = coldFiles[:maxStorageInsightsColdFiles]
		}
	}

	var (
		analyzedBytes  int64
		fileCount      int
		coldTotalBytes int64
		coldTotalCount int
		trashBytes     int64
		trashCount     int
		lastID         int
	)

	db := dep.DBClient()
	for {
		rows, qErr := db.File.Query().
			Where(
				file.OwnerID(actor.ID),
				file.DeletedAtIsNil(),
				file.IsSymbolic(false),
				file.Type(int(types.FileTypeFile)),
				file.IDGT(lastID),
			).
			Select(
				file.FieldID,
				file.FieldName,
				file.FieldFileChildren,
				file.FieldSize,
				file.FieldUpdatedAt,
			).
			Order(file.ByID()).
			Limit(storageInsightsBatchSize).
			All(ctx)
		if qErr != nil {
			return nil, serializer.NewError(serializer.CodeDBError, "Failed to scan user files for storage insights", qErr)
		}
		if len(rows) == 0 {
			break
		}

		for _, row := range rows {
			lastID = row.ID
			size := row.Size
			if size < 0 {
				size = 0
			}

			parentPath, active := activeFolders[row.FileChildren]
			if !active {
				// Detached files (directly in trash or nested under trashed folders) belong to Recycle Bin.
				// Omit trash totals for PATs restricted to a subdirectory path_prefix to prevent metadata leakage.
				if !patRestricted {
					trashCount++
					trashBytes += size
				}
				continue
			}

			cleanParent := path.Clean("/" + strings.TrimPrefix(parentPath, "/"))
			var vPath string
			if cleanParent == "/" {
				vPath = "/" + row.Name
			} else {
				vPath = cleanParent + "/" + row.Name
			}
			if isVaultProtectedPath(vPath) {
				continue
			}
			if patCtx != nil && !patCtx.AllowsPath(vPath) {
				continue
			}

			fileCount++
			analyzedBytes += size

			cat := ClassifyStorageCategory(row.Name)
			catBytes[cat] += size
			catCounts[cat]++

			// Accumulate recursive stats for every eligible non-root ancestor folder.
			cur := cleanParent
			first := true
			for cur != "/" && cur != "." && cur != "" {
				if acc, ok := folderByPath[cur]; ok {
					acc.bytes += size
					acc.fileCount++
					if first {
						acc.directBytes += size
					}
				}
				first = false
				next := path.Dir(cur)
				if next == cur {
					break
				}
				cur = next
			}

			cand := candidateFile{
				id:         row.ID,
				name:       row.Name,
				vPath:      vPath,
				parentPath: cleanParent,
				size:       size,
				updatedAt:  row.UpdatedAt.UTC(),
				category:   cat,
			}

			if len(topFiles) < maxStorageInsightsTopFiles || size >= topFiles[len(topFiles)-1].size {
				insertTopFile(cand)
			}

			if size >= coldMinBytes && !cand.updatedAt.After(coldCutoff) {
				coldTotalCount++
				coldTotalBytes += size
				staleDays := int(now.Sub(cand.updatedAt).Hours() / 24)
				if staleDays < coldDays {
					staleDays = coldDays
				}
				cand.daysStale = staleDays
				if len(coldFiles) < maxStorageInsightsColdFiles || size >= coldFiles[len(coldFiles)-1].size {
					insertColdFile(cand)
				}
			}
		}

		if len(rows) < storageInsightsBatchSize {
			break
		}
	}

	categories := make([]StorageCategoryBucketDTO, 0, len(storageCategoryOrder))
	for _, key := range storageCategoryOrder {
		b := catBytes[key]
		categories = append(categories, StorageCategoryBucketDTO{
			Key:   key,
			Bytes: b,
			Count: catCounts[key],
			Share: roundShare(b, analyzedBytes),
		})
	}

	folderSlice := make([]*folderAcc, 0, len(folderByPath))
	for _, acc := range folderByPath {
		if acc.bytes <= 0 {
			continue
		}
		folderSlice = append(folderSlice, acc)
	}
	sort.Slice(folderSlice, func(i, j int) bool {
		if folderSlice[i].bytes != folderSlice[j].bytes {
			return folderSlice[i].bytes > folderSlice[j].bytes
		}
		if folderSlice[i].fileCount != folderSlice[j].fileCount {
			return folderSlice[i].fileCount > folderSlice[j].fileCount
		}
		return folderSlice[i].vPath < folderSlice[j].vPath
	})
	if len(folderSlice) > maxStorageInsightsTopFolders {
		folderSlice = folderSlice[:maxStorageInsightsTopFolders]
	}

	hasher := dep.HashIDEncoder()
	topFoldersDTO := make([]StorageInsightFolderDTO, 0, len(folderSlice))
	for _, acc := range folderSlice {
		topFoldersDTO = append(topFoldersDTO, StorageInsightFolderDTO{
			ID:          hashid.EncodeFileID(hasher, acc.id),
			Name:        acc.name,
			VirtualPath: acc.vPath,
			FileURI:     buildMyURIString(baseMyURI, acc.vPath),
			Bytes:       acc.bytes,
			DirectBytes: acc.directBytes,
			FileCount:   acc.fileCount,
			Depth:       acc.depth,
			Share:       roundShare(acc.bytes, analyzedBytes),
		})
	}

	topFilesDTO := make([]StorageInsightFileDTO, 0, len(topFiles))
	for _, tf := range topFiles {
		topFilesDTO = append(topFilesDTO, StorageInsightFileDTO{
			ID:          hashid.EncodeFileID(hasher, tf.id),
			Name:        tf.name,
			VirtualPath: tf.vPath,
			FileURI:     buildMyURIString(baseMyURI, tf.vPath),
			ParentURI:   buildMyURIString(baseMyURI, tf.parentPath),
			Size:        tf.size,
			UpdatedAt:   tf.updatedAt,
			Category:    tf.category,
		})
	}

	coldFilesDTO := make([]StorageInsightFileDTO, 0, len(coldFiles))
	for _, cf := range coldFiles {
		coldFilesDTO = append(coldFilesDTO, StorageInsightFileDTO{
			ID:          hashid.EncodeFileID(hasher, cf.id),
			Name:        cf.name,
			VirtualPath: cf.vPath,
			FileURI:     buildMyURIString(baseMyURI, cf.vPath),
			ParentURI:   buildMyURIString(baseMyURI, cf.parentPath),
			Size:        cf.size,
			UpdatedAt:   cf.updatedAt,
			Category:    cf.category,
			DaysStale:   cf.daysStale,
		})
	}

	var quotaBytes, usedBytes int64
	fm := manager.NewFileManager(dep, actor)
	defer fm.Recycle()
	if capRes, capErr := fm.Capacity(ctx); capErr == nil && capRes != nil {
		quotaBytes = capRes.Total
		usedBytes = capRes.Used
	} else {
		usedBytes = analyzedBytes + trashBytes
	}

	scopedPrefix := ""
	if patRestricted {
		scopedPrefix = path.Clean("/" + strings.TrimPrefix(patCtx.PathPrefix, "/"))
	}

	return &StorageInsightsResponse{
		QuotaBytes:           quotaBytes,
		UsedBytes:            usedBytes,
		AnalyzedBytes:        analyzedBytes,
		FileCount:            fileCount,
		FolderCount:          folderCount,
		VaultExcluded:        true,
		ScopedPathPrefix:     scopedPrefix,
		Categories:           categories,
		TopFiles:             topFilesDTO,
		TopFolders:           topFoldersDTO,
		ColdFiles:            coldFilesDTO,
		ColdTotalBytes:       coldTotalBytes,
		ColdTotalCount:       coldTotalCount,
		ColdDays:             coldDays,
		ColdMinBytes:         coldMinBytes,
		TrashBytes:           trashBytes,
		TrashCount:           trashCount,
		ReclaimableHintBytes: trashBytes + coldTotalBytes,
		GeneratedAt:          now,
	}, nil
}
