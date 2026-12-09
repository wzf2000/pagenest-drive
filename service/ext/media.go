package ext

import (
	"context"
	"fmt"
	"math"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/wzf2000/pagenest-drive/application/constants"
	"github.com/wzf2000/pagenest-drive/ent"
	"github.com/wzf2000/pagenest-drive/ent/file"
	"github.com/wzf2000/pagenest-drive/ent/metadata"
	"github.com/wzf2000/pagenest-drive/inventory/types"
	"github.com/wzf2000/pagenest-drive/pkg/filemanager/fs"
	"github.com/wzf2000/pagenest-drive/pkg/hashid"
	"github.com/wzf2000/pagenest-drive/pkg/pat"
	"github.com/wzf2000/pagenest-drive/pkg/serializer"
)

const (
	defaultMediaMapLimit   = 1500
	maxMediaMapLimit       = 3000
	defaultMediaMapZoom    = 3
	mediaMetaChunkSize     = 500
	defaultClusterCellPx   = 68.0
	maxMediaTimelineMonths = 360
)

var mediaImageExts = map[string]bool{
	"bmp": true, "iff": true, "png": true, "gif": true, "jpg": true, "jpeg": true,
	"psd": true, "svg": true, "webp": true, "heif": true, "heic": true, "tiff": true, "tif": true, "avif": true,
	"3fr": true, "ari": true, "arw": true, "bay": true, "braw": true, "crw": true, "cr2": true, "cr3": true,
	"cap": true, "dcs": true, "dcr": true, "dng": true, "drf": true, "eip": true, "erf": true, "fff": true,
	"gpr": true, "iiq": true, "k25": true, "kdc": true, "mdc": true, "mef": true, "mos": true, "mrw": true,
	"nef": true, "nrw": true, "obm": true, "orf": true, "pef": true, "ptx": true, "pxn": true, "r3d": true,
	"raf": true, "raw": true, "rwl": true, "rw2": true, "rwz": true, "sr2": true, "srf": true, "srw": true, "x3f": true,
}

type (
	MediaTimelineInput struct {
		Path      string
		Recursive *bool
		Limit     int
	}

	MediaTimelineMonthDTO struct {
		YM                string    `json:"ym"`
		Year              int       `json:"year"`
		Month             int       `json:"month"`
		Count             int       `json:"count"`
		AnchorFileID      string    `json:"anchor_file_id"`
		AnchorFileName    string    `json:"anchor_file_name"`
		AnchorFileURI     string    `json:"anchor_file_uri"`
		AnchorVirtualPath string    `json:"anchor_virtual_path"`
		AnchorParentURI   string    `json:"anchor_parent_uri"`
		AnchorTakenAt     time.Time `json:"anchor_taken_at"`
	}

	MediaTimelineResponse struct {
		TotalPhotos int                     `json:"total_photos"`
		Months      []MediaTimelineMonthDTO `json:"months"`
	}

	MediaMapPointsInput struct {
		Path   string
		Zoom   int
		MinLat *float64
		MaxLat *float64
		MinLng *float64
		MaxLng *float64
		Limit  int
	}

	MediaMapPointDTO struct {
		FileID        string    `json:"file_id"`
		FileName      string    `json:"file_name"`
		FileURI       string    `json:"file_uri"`
		VirtualPath   string    `json:"virtual_path"`
		ParentURI     string    `json:"parent_uri"`
		PrimaryEntity string    `json:"primary_entity,omitempty"`
		Size          int64     `json:"size"`
		Lat           float64   `json:"lat"`
		Lng           float64   `json:"lng"`
		TakenAt       time.Time `json:"taken_at"`
		UpdatedAt     time.Time `json:"updated_at"`
		CameraModel   string    `json:"camera_model,omitempty"`
		Width         int       `json:"width,omitempty"`
		Height        int       `json:"height,omitempty"`
	}

	MediaMapClusterDTO struct {
		ID           string   `json:"id"`
		Lat          float64  `json:"lat"`
		Lng          float64  `json:"lng"`
		Count        int      `json:"count"`
		PointIDs     []string `json:"point_ids"`
		CoverFileID  string   `json:"cover_file_id"`
		CoverFileURI string   `json:"cover_file_uri"`
	}

	MediaMapPointsResponse struct {
		TotalPoints int                  `json:"total_points"`
		Zoom        int                  `json:"zoom"`
		Points      []MediaMapPointDTO   `json:"points"`
		Clusters    []MediaMapClusterDTO `json:"clusters"`
	}
)

// GetMediaTimeline aggregates the authenticated user's active images by YYYY-MM
// using exif:taken_at with fallback to file.UpdatedAt (strictly user-isolated, zero new tables).
func GetMediaTimeline(ctx context.Context, input *MediaTimelineInput) (*MediaTimelineResponse, error) {
	dep, actor, err := requireAuthenticatedUser(ctx)
	if err != nil {
		return nil, err
	}
	var patCtx *pat.AuthContext
	if p := pat.FromContext(ctx); p != nil {
		if !p.HasScope(pat.ScopeFilesRead) {
			return nil, serializer.NewError(serializer.CodeNoPermissionErr, "Personal access token missing files:read scope", nil)
		}
		patCtx = p
	}
	if input == nil {
		input = &MediaTimelineInput{}
	}

	targetVPath, err := normalizeMediaScopePath(input.Path)
	if err != nil {
		return nil, serializer.NewError(serializer.CodeParamErr, "Invalid path filter", err)
	}
	recursive := targetVPath == "/"
	if input.Recursive != nil {
		recursive = *input.Recursive
	}

	activePaths, err := dep.FileClient().ActiveFolderVirtualPaths(ctx, actor.ID)
	if err != nil {
		return nil, serializer.NewError(serializer.CodeDBError, "Failed to resolve folder paths", err)
	}

	allowedFolders := filterScopedFolders(activePaths, targetVPath, recursive)
	if len(allowedFolders) == 0 {
		return &MediaTimelineResponse{TotalPhotos: 0, Months: []MediaTimelineMonthDTO{}}, nil
	}

	db := dep.DBClient()
	files, err := db.File.Query().
		Where(
			file.OwnerID(actor.ID),
			file.Type(int(types.FileTypeFile)),
			file.IsSymbolic(false),
			file.FileChildrenNotNil(),
			file.DeletedAtIsNil(),
		).
		Select(file.FieldID, file.FieldName, file.FieldFileChildren, file.FieldUpdatedAt, file.FieldCreatedAt).
		All(ctx)
	if err != nil {
		return nil, serializer.NewError(serializer.CodeDBError, "Failed to list user media files", err)
	}

	type photoRow struct {
		f          *ent.File
		parentPath string
		vPath      string
		takenAt    time.Time
	}

	imageFiles := make([]*ent.File, 0)
	imageIDs := make([]int, 0)
	parentByFileID := make(map[int]string)
	for _, fi := range files {
		parentPath, ok := allowedFolders[fi.FileChildren]
		if !ok || !isMediaImageFileName(fi.Name) {
			continue
		}
		vPath := joinVirtualPath(parentPath, fi.Name)
		if patCtx != nil && !patCtx.AllowsPath(vPath) {
			continue
		}
		imageFiles = append(imageFiles, fi)
		imageIDs = append(imageIDs, fi.ID)
		parentByFileID[fi.ID] = parentPath
	}

	if len(imageFiles) == 0 {
		return &MediaTimelineResponse{TotalPhotos: 0, Months: []MediaTimelineMonthDTO{}}, nil
	}

	takenAtMap, err := loadSingleMetaValueByFileIDs(ctx, db, imageIDs, "exif:taken_at")
	if err != nil {
		return nil, serializer.NewError(serializer.CodeDBError, "Failed to load photo capture timestamps", err)
	}

	photos := make([]photoRow, 0, len(imageFiles))
	for _, fi := range imageFiles {
		parentPath := parentByFileID[fi.ID]
		takenAt := resolveMediaTimestamp(takenAtMap[fi.ID], fi.UpdatedAt, fi.CreatedAt)
		photos = append(photos, photoRow{
			f:          fi,
			parentPath: parentPath,
			vPath:      joinVirtualPath(parentPath, fi.Name),
			takenAt:    takenAt,
		})
	}

	sort.Slice(photos, func(i, j int) bool {
		if !photos[i].takenAt.Equal(photos[j].takenAt) {
			return photos[i].takenAt.After(photos[j].takenAt)
		}
		return photos[i].f.ID > photos[j].f.ID
	})

	hasher := dep.HashIDEncoder()
	monthOrder := make([]string, 0)
	buckets := make(map[string]*MediaTimelineMonthDTO)

	for _, p := range photos {
		ym := p.takenAt.Format("2006-01")
		b, exists := buckets[ym]
		if !exists {
			b = &MediaTimelineMonthDTO{
				YM:                ym,
				Year:              p.takenAt.Year(),
				Month:             int(p.takenAt.Month()),
				Count:             0,
				AnchorFileID:      hashid.EncodeFileID(hasher, p.f.ID),
				AnchorFileName:    p.f.Name,
				AnchorFileURI:     joinMyURI(p.vPath),
				AnchorVirtualPath: p.vPath,
				AnchorParentURI:   joinMyURI(p.parentPath),
				AnchorTakenAt:     p.takenAt,
			}
			buckets[ym] = b
			monthOrder = append(monthOrder, ym)
		}
		b.Count++
	}

	sort.Sort(sort.Reverse(sort.StringSlice(monthOrder)))
	limit := input.Limit
	if limit <= 0 || limit > maxMediaTimelineMonths {
		limit = maxMediaTimelineMonths
	}
	if len(monthOrder) > limit {
		monthOrder = monthOrder[:limit]
	}

	months := make([]MediaTimelineMonthDTO, 0, len(monthOrder))
	for _, ym := range monthOrder {
		months = append(months, *buckets[ym])
	}

	return &MediaTimelineResponse{
		TotalPhotos: len(photos),
		Months:      months,
	}, nil
}

// GetMediaMapPoints returns GPS-tagged active images owned by the authenticated user
// along with zoom-level grid clusters.
func GetMediaMapPoints(ctx context.Context, input *MediaMapPointsInput) (*MediaMapPointsResponse, error) {
	dep, actor, err := requireAuthenticatedUser(ctx)
	if err != nil {
		return nil, err
	}
	var patCtx *pat.AuthContext
	if p := pat.FromContext(ctx); p != nil {
		if !p.HasScope(pat.ScopeFilesRead) {
			return nil, serializer.NewError(serializer.CodeNoPermissionErr, "Personal access token missing files:read scope", nil)
		}
		patCtx = p
	}
	if input == nil {
		input = &MediaMapPointsInput{}
	}

	targetVPath, err := normalizeMediaScopePath(input.Path)
	if err != nil {
		return nil, serializer.NewError(serializer.CodeParamErr, "Invalid path filter", err)
	}

	zoom := input.Zoom
	if zoom <= 0 {
		zoom = defaultMediaMapZoom
	}
	if zoom > 20 {
		zoom = 20
	}
	limit := input.Limit
	if limit <= 0 {
		limit = defaultMediaMapLimit
	}
	if limit > maxMediaMapLimit {
		limit = maxMediaMapLimit
	}

	activePaths, err := dep.FileClient().ActiveFolderVirtualPaths(ctx, actor.ID)
	if err != nil {
		return nil, serializer.NewError(serializer.CodeDBError, "Failed to resolve folder paths", err)
	}
	allowedFolders := filterScopedFolders(activePaths, targetVPath, true)
	if len(allowedFolders) == 0 {
		return &MediaMapPointsResponse{
			TotalPoints: 0,
			Zoom:        zoom,
			Points:      []MediaMapPointDTO{},
			Clusters:    []MediaMapClusterDTO{},
		}, nil
	}

	db := dep.DBClient()
	gpsRows, err := db.Metadata.Query().
		Where(
			metadata.NameIn("exif:latitude", "exif:longitude"),
			metadata.DeletedAtIsNil(),
			metadata.HasFileWith(
				file.OwnerID(actor.ID),
				file.Type(int(types.FileTypeFile)),
				file.IsSymbolic(false),
				file.FileChildrenNotNil(),
				file.DeletedAtIsNil(),
			),
		).
		WithFile(func(q *ent.FileQuery) {
			q.Select(
				file.FieldID,
				file.FieldName,
				file.FieldSize,
				file.FieldFileChildren,
				file.FieldPrimaryEntity,
				file.FieldUpdatedAt,
				file.FieldCreatedAt,
			)
		}).
		All(ctx)
	if err != nil {
		return nil, serializer.NewError(serializer.CodeDBError, "Failed to query photo GPS metadata", err)
	}

	type gpsAcc struct {
		file   *ent.File
		lat    float64
		lng    float64
		hasLat bool
		hasLng bool
	}

	byFileID := make(map[int]*gpsAcc)
	for _, row := range gpsRows {
		fi := row.Edges.File
		if fi == nil {
			continue
		}
		acc := byFileID[fi.ID]
		if acc == nil {
			acc = &gpsAcc{file: fi}
			byFileID[fi.ID] = acc
		}
		val, parseErr := strconv.ParseFloat(strings.TrimSpace(row.Value), 64)
		if parseErr != nil || math.IsNaN(val) || math.IsInf(val, 0) {
			continue
		}
		switch row.Name {
		case "exif:latitude":
			if val >= -90 && val <= 90 {
				acc.lat = val
				acc.hasLat = true
			}
		case "exif:longitude":
			if val >= -180 && val <= 180 {
				acc.lng = val
				acc.hasLng = true
			}
		}
	}

	validAccs := make([]*gpsAcc, 0, len(byFileID))
	validIDs := make([]int, 0, len(byFileID))
	parentByID := make(map[int]string, len(byFileID))
	for fid, acc := range byFileID {
		if !acc.hasLat || !acc.hasLng || !isMediaImageFileName(acc.file.Name) {
			continue
		}
		parentPath, ok := allowedFolders[acc.file.FileChildren]
		if !ok {
			continue
		}
		vPath := joinVirtualPath(parentPath, acc.file.Name)
		if patCtx != nil && !patCtx.AllowsPath(vPath) {
			continue
		}
		if input.MinLat != nil && acc.lat < *input.MinLat {
			continue
		}
		if input.MaxLat != nil && acc.lat > *input.MaxLat {
			continue
		}
		if input.MinLng != nil && acc.lng < *input.MinLng {
			continue
		}
		if input.MaxLng != nil && acc.lng > *input.MaxLng {
			continue
		}
		validAccs = append(validAccs, acc)
		validIDs = append(validIDs, fid)
		parentByID[fid] = parentPath
	}

	if len(validAccs) == 0 {
		return &MediaMapPointsResponse{
			TotalPoints: 0,
			Zoom:        zoom,
			Points:      []MediaMapPointDTO{},
			Clusters:    []MediaMapClusterDTO{},
		}, nil
	}

	extraMeta, err := loadExtraMediaMetaMap(ctx, db, validIDs)
	if err != nil {
		return nil, serializer.NewError(serializer.CodeDBError, "Failed to load photo details", err)
	}

	hasher := dep.HashIDEncoder()
	points := make([]MediaMapPointDTO, 0, len(validAccs))
	for _, acc := range validAccs {
		fi := acc.file
		parentPath := parentByID[fi.ID]
		vPath := joinVirtualPath(parentPath, fi.Name)
		meta := extraMeta[fi.ID]
		takenAt := resolveMediaTimestamp(meta["exif:taken_at"], fi.UpdatedAt, fi.CreatedAt)
		width, _ := strconv.Atoi(meta["exif:x"])
		height, _ := strconv.Atoi(meta["exif:y"])
		pt := MediaMapPointDTO{
			FileID:      hashid.EncodeFileID(hasher, fi.ID),
			FileName:    fi.Name,
			FileURI:     joinMyURI(vPath),
			VirtualPath: vPath,
			ParentURI:   joinMyURI(parentPath),
			Size:        fi.Size,
			Lat:         acc.lat,
			Lng:         acc.lng,
			TakenAt:     takenAt,
			UpdatedAt:   fi.UpdatedAt,
			CameraModel: meta["exif:camera_model"],
			Width:       width,
			Height:      height,
		}
		if fi.PrimaryEntity > 0 {
			pt.PrimaryEntity = hashid.EncodeEntityID(hasher, fi.PrimaryEntity)
		}
		points = append(points, pt)
	}

	sort.Slice(points, func(i, j int) bool {
		if !points[i].TakenAt.Equal(points[j].TakenAt) {
			return points[i].TakenAt.After(points[j].TakenAt)
		}
		return points[i].FileID > points[j].FileID
	})
	totalPoints := len(points)
	if len(points) > limit {
		points = points[:limit]
	}

	clusters := ClusterMediaPoints(points, zoom, defaultClusterCellPx)
	return &MediaMapPointsResponse{
		TotalPoints: totalPoints,
		Zoom:        zoom,
		Points:      points,
		Clusters:    clusters,
	}, nil
}

// ClusterMediaPoints aggregates geo points by Web Mercator pixel grid cell at zoom.
func ClusterMediaPoints(points []MediaMapPointDTO, zoom int, cellSizePx float64) []MediaMapClusterDTO {
	if len(points) == 0 {
		return []MediaMapClusterDTO{}
	}
	if zoom < 0 {
		zoom = 0
	}
	if zoom > 20 {
		zoom = 20
	}
	if cellSizePx <= 0 {
		cellSizePx = defaultClusterCellPx
	}

	worldSize := 256.0 * math.Exp2(float64(zoom))
	type cellAcc struct {
		key      string
		latSum   float64
		lngSum   float64
		pointIDs []string
		coverID  string
		coverURI string
	}

	order := make([]string, 0)
	cells := make(map[string]*cellAcc)
	for _, pt := range points {
		px, py := projectLatLngToWorldPx(pt.Lat, pt.Lng, worldSize)
		gx := int(math.Floor(px / cellSizePx))
		gy := int(math.Floor(py / cellSizePx))
		key := fmt.Sprintf("%d:%d:%d", zoom, gx, gy)
		c, ok := cells[key]
		if !ok {
			c = &cellAcc{
				key:      key,
				coverID:  pt.FileID,
				coverURI: pt.FileURI,
			}
			cells[key] = c
			order = append(order, key)
		}
		c.latSum += pt.Lat
		c.lngSum += pt.Lng
		c.pointIDs = append(c.pointIDs, pt.FileID)
	}

	out := make([]MediaMapClusterDTO, 0, len(order))
	for _, key := range order {
		c := cells[key]
		n := float64(len(c.pointIDs))
		out = append(out, MediaMapClusterDTO{
			ID:           c.key,
			Lat:          c.latSum / n,
			Lng:          c.lngSum / n,
			Count:        len(c.pointIDs),
			PointIDs:     c.pointIDs,
			CoverFileID:  c.coverID,
			CoverFileURI: c.coverURI,
		})
	}
	return out
}

func projectLatLngToWorldPx(lat, lng, worldSize float64) (float64, float64) {
	clampedLat := math.Max(-85.05112878, math.Min(85.05112878, lat))
	x := (lng + 180.0) / 360.0 * worldSize
	sinLat := math.Sin(clampedLat * math.Pi / 180.0)
	y := (0.5 - math.Log((1.0+sinLat)/(1.0-sinLat))/(4.0*math.Pi)) * worldSize
	return x, y
}

func isMediaImageFileName(name string) bool {
	ext := fileExtLower(name)
	return ext != "" && mediaImageExts[ext]
}

func normalizeMediaScopePath(raw string) (string, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" || trimmed == "/" {
		return "/", nil
	}
	if strings.Contains(trimmed, "://") {
		u, err := fs.NewUriFromString(trimmed)
		if err != nil {
			return "", err
		}
		if u.FileSystem() != constants.FileSystemMy {
			return "", fmt.Errorf("unsupported filesystem %s", u.FileSystem())
		}
		p := u.Path()
		if p == "" {
			return "/", nil
		}
		return p, nil
	}
	if !strings.HasPrefix(trimmed, "/") {
		trimmed = "/" + trimmed
	}
	trimmed = strings.TrimRight(trimmed, "/")
	if trimmed == "" {
		return "/", nil
	}
	return trimmed, nil
}

func filterScopedFolders(activePaths map[int]string, targetVPath string, recursive bool) map[int]string {
	out := make(map[int]string)
	for fid, vPath := range activePaths {
		if targetVPath == "/" {
			if recursive || vPath == "/" {
				out[fid] = vPath
			}
			continue
		}
		if vPath == targetVPath {
			out[fid] = vPath
			continue
		}
		if recursive && strings.HasPrefix(vPath, targetVPath+"/") {
			out[fid] = vPath
		}
	}
	return out
}

func loadSingleMetaValueByFileIDs(ctx context.Context, db *ent.Client, fileIDs []int, key string) (map[int]string, error) {
	out := make(map[int]string, len(fileIDs))
	for start := 0; start < len(fileIDs); start += mediaMetaChunkSize {
		end := start + mediaMetaChunkSize
		if end > len(fileIDs) {
			end = len(fileIDs)
		}
		rows, err := db.Metadata.Query().
			Where(
				metadata.FileIDIn(fileIDs[start:end]...),
				metadata.NameEQ(key),
				metadata.DeletedAtIsNil(),
			).
			All(ctx)
		if err != nil {
			return nil, err
		}
		for _, r := range rows {
			out[r.FileID] = r.Value
		}
	}
	return out, nil
}

func loadExtraMediaMetaMap(ctx context.Context, db *ent.Client, fileIDs []int) (map[int]map[string]string, error) {
	out := make(map[int]map[string]string, len(fileIDs))
	for start := 0; start < len(fileIDs); start += mediaMetaChunkSize {
		end := start + mediaMetaChunkSize
		if end > len(fileIDs) {
			end = len(fileIDs)
		}
		rows, err := db.Metadata.Query().
			Where(
				metadata.FileIDIn(fileIDs[start:end]...),
				metadata.NameIn("exif:taken_at", "exif:camera_model", "exif:x", "exif:y"),
				metadata.DeletedAtIsNil(),
			).
			All(ctx)
		if err != nil {
			return nil, err
		}
		for _, r := range rows {
			m := out[r.FileID]
			if m == nil {
				m = make(map[string]string, 4)
				out[r.FileID] = m
			}
			m[r.Name] = r.Value
		}
	}
	return out, nil
}

func resolveMediaTimestamp(exifTakenAt string, updatedAt, createdAt time.Time) time.Time {
	if raw := strings.TrimSpace(exifTakenAt); raw != "" {
		layouts := []string{
			time.RFC3339Nano,
			time.RFC3339,
			"2006:01:02 15:04:05",
			"2006-01-02 15:04:05",
			"2006:01:02 15:04:05-07:00",
			"2006-01-02T15:04:05",
		}
		for _, layout := range layouts {
			if parsed, err := time.Parse(layout, raw); err == nil {
				return parsed
			}
		}
	}
	if !updatedAt.IsZero() {
		return updatedAt
	}
	if !createdAt.IsZero() {
		return createdAt
	}
	return time.Now().UTC()
}
