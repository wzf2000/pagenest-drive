package ext

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"mime/multipart"
	"net/http"
	"os"
	"path"
	"strings"
	"time"

	"github.com/wzf2000/pagenest-drive/application/dependency"
	"github.com/wzf2000/pagenest-drive/ent"
	"github.com/wzf2000/pagenest-drive/ent/entity"
	"github.com/wzf2000/pagenest-drive/inventory"
	"github.com/wzf2000/pagenest-drive/inventory/types"
	"github.com/wzf2000/pagenest-drive/pkg/audit"
	"github.com/wzf2000/pagenest-drive/pkg/filemanager/fs"
	"github.com/wzf2000/pagenest-drive/pkg/filemanager/fs/dbfs"
	"github.com/wzf2000/pagenest-drive/pkg/filemanager/manager"
	"github.com/wzf2000/pagenest-drive/pkg/filemanager/manager/entitysource"
	"github.com/wzf2000/pagenest-drive/pkg/filing"
	"github.com/wzf2000/pagenest-drive/pkg/hashid"
	"github.com/wzf2000/pagenest-drive/pkg/pat"
	"github.com/wzf2000/pagenest-drive/pkg/serializer"
	"github.com/wzf2000/pagenest-drive/pkg/webhook"
	"github.com/wzf2000/pagenest-drive/service/explorer"
	"github.com/gin-gonic/gin"
)

type (
	CLIWhoAmIUser struct {
		ID    string `json:"id"`
		Email string `json:"email"`
		Nick  string `json:"nick"`
		Group string `json:"group,omitempty"`
	}

	CLIWhoAmIToken struct {
		ID          string     `json:"id"`
		Name        string     `json:"name"`
		TokenPrefix string     `json:"token_prefix"`
		Scopes      []string   `json:"scopes"`
		PathPrefix  string     `json:"path_prefix"`
		ExpiresAt   *time.Time `json:"expires_at,omitempty"`
	}

	CLIWhoAmIStorage struct {
		Used  int64 `json:"used"`
		Total int64 `json:"total"`
		Free  int64 `json:"free"`
	}

	CLIWhoAmIResponse struct {
		User     CLIWhoAmIUser    `json:"user"`
		AuthType string           `json:"auth_type"`
		Token    *CLIWhoAmIToken  `json:"token,omitempty"`
		Storage  CLIWhoAmIStorage `json:"storage"`
	}

	CLIFileEntry struct {
		ID        string    `json:"id"`
		Name      string    `json:"name"`
		Path      string    `json:"path"`
		Type      string    `json:"type"`
		Size      int64     `json:"size"`
		SHA256    string    `json:"sha256,omitempty"`
		CreatedAt time.Time `json:"created_at"`
		UpdatedAt time.Time `json:"updated_at"`
	}

	CLIListResponse struct {
		Path          string         `json:"path"`
		IsDir         bool           `json:"is_dir"`
		Items         []CLIFileEntry `json:"items"`
		Page          int            `json:"page"`
		PageSize      int            `json:"page_size"`
		TotalItems    int            `json:"total_items,omitempty"`
		NextPageToken string         `json:"next_page_token,omitempty"`
	}

	CLIMkdirInput struct {
		Path    string `json:"path" binding:"required"`
		Parents *bool  `json:"parents,omitempty"`
	}

	CLIUploadResponse struct {
		File         CLIFileEntry `json:"file"`
		Deduplicated bool         `json:"deduplicated"`
	}

	CLIRmResponse struct {
		Deleted   bool   `json:"deleted"`
		Path      string `json:"path"`
		Permanent bool   `json:"permanent"`
	}

	CLIShareInput struct {
		Path             string `json:"path" binding:"required"`
		Password         string `json:"password"`
		ExpiresSeconds   int    `json:"expires_seconds"`
		DeliveryMode     string `json:"delivery_mode"`
		BurnAfterReading bool   `json:"burn_after_reading"`
		RemainDownloads  int    `json:"remain_downloads"`
		WatermarkEnabled bool   `json:"watermark_enabled"`
		WatermarkText    string `json:"watermark_text"`
		NotifyOnDownload bool   `json:"notify_on_download"`
	}

	CLIShareResponse struct {
		ID               string     `json:"id"`
		URL              string     `json:"url"`
		Path             string     `json:"path"`
		IsPrivate        bool       `json:"is_private"`
		ExpiresAt        *time.Time `json:"expires_at,omitempty"`
		DeliveryMode     string     `json:"delivery_mode"`
		BurnAfterReading bool       `json:"burn_after_reading"`
	}
)

func inventoryCreatePATParams(
	uid int,
	name string,
	generated *pat.GeneratedToken,
	scopes []string,
	pathPrefix string,
	expiresAt *time.Time,
) *inventory.CreatePATParams {
	return &inventory.CreatePATParams{
		UserID:      uid,
		Name:        name,
		TokenPrefix: generated.TokenPrefix,
		TokenHash:   generated.TokenHash,
		Scopes:      scopes,
		PathPrefix:  pathPrefix,
		ExpiresAt:   expiresAt,
	}
}

func requireCLIActor(ctx context.Context, requiredScope string) (dependency.Dep, *ent.User, *pat.AuthContext, error) {
	dep, actor, err := requireAuthenticatedUser(ctx)
	if err != nil {
		return nil, nil, nil, err
	}
	if actor.Edges.Group == nil {
		loaded, loadErr := dep.UserClient().GetActiveByID(context.WithValue(ctx, inventory.LoadUserGroup{}, true), actor.ID)
		if loadErr != nil || loaded == nil {
			return nil, nil, nil, serializer.NewError(serializer.CodeCheckLogin, "User account unavailable", loadErr)
		}
		actor = loaded
	}
	patCtx := pat.FromContext(ctx)
	if patCtx != nil && requiredScope != "" && !patCtx.HasScope(requiredScope) {
		return nil, nil, nil, serializer.NewError(serializer.CodeNoPermissionErr, "Personal access token lacks required scope: "+requiredScope, nil)
	}
	return dep, actor, patCtx, nil
}

func requireCLIPathAllowed(patCtx *pat.AuthContext, rawPath string) (string, error) {
	normPath, err := pat.NormalizeVirtualPath(rawPath)
	if err != nil {
		return "", serializer.NewError(serializer.CodeParamErr, "Invalid virtual path", err)
	}
	if patCtx != nil && !patCtx.AllowsPath(normPath) {
		return "", serializer.NewError(serializer.CodeNoPermissionErr, "Path is outside token path_prefix boundary", nil)
	}
	return normPath, nil
}

func virtualPathToMyURI(normPath string) (*fs.URI, error) {
	base, err := fs.NewUriFromString(fs.NewMyUri(""))
	if err != nil {
		return nil, err
	}
	trimmed := strings.TrimPrefix(normPath, "/")
	if trimmed == "" {
		return base, nil
	}
	return base.JoinRaw(trimmed), nil
}

func joinVirtualChildPath(dirPath, name string) string {
	if dirPath == "" || dirPath == "/" {
		return "/" + name
	}
	return strings.TrimRight(dirPath, "/") + "/" + name
}

func loadPrimaryEntitySHA256Map(ctx context.Context, client *ent.Client, entityIDs []int) map[int]string {
	res := make(map[int]string, len(entityIDs))
	if client == nil || len(entityIDs) == 0 {
		return res
	}
	uniq := make([]int, 0, len(entityIDs))
	seen := make(map[int]struct{}, len(entityIDs))
	for _, id := range entityIDs {
		if id > 0 {
			if _, ok := seen[id]; !ok {
				seen[id] = struct{}{}
				uniq = append(uniq, id)
			}
		}
	}
	if len(uniq) == 0 {
		return res
	}
	rows, err := client.Entity.Query().
		Where(entity.IDIn(uniq...)).
		Select(entity.FieldID, entity.FieldContentSha256).
		All(ctx)
	if err != nil {
		return res
	}
	for _, row := range rows {
		if row.ContentSha256 != "" {
			res[row.ID] = row.ContentSha256
		}
	}
	return res
}

func fileTypeLabel(t types.FileType) string {
	if t == types.FileTypeFolder {
		return "folder"
	}
	return "file"
}

func buildCLIFileEntry(hasher hashid.Encoder, f fs.File, fullPath, sha string) CLIFileEntry {
	return CLIFileEntry{
		ID:        hashid.EncodeFileID(hasher, f.ID()),
		Name:      f.Name(),
		Path:      fullPath,
		Type:      fileTypeLabel(f.Type()),
		Size:      f.Size(),
		SHA256:    sha,
		CreatedAt: f.CreatedAt(),
		UpdatedAt: f.UpdatedAt(),
	}
}

// CLIWhoAmI returns current authenticated user, token metadata (if PAT), and storage quota.
func CLIWhoAmI(ctx context.Context) (*CLIWhoAmIResponse, error) {
	dep, actor, patCtx, err := requireCLIActor(ctx, "")
	if err != nil {
		return nil, err
	}
	fm := manager.NewFileManager(dep, actor)
	defer fm.Recycle()

	capInfo, err := fm.Capacity(ctx)
	if err != nil {
		return nil, serializer.NewError(serializer.CodeDBError, "Failed to query storage capacity", err)
	}
	free := capInfo.Total - capInfo.Used
	if free < 0 {
		free = 0
	}

	hasher := dep.HashIDEncoder()
	groupName := ""
	if actor.Edges.Group != nil {
		groupName = actor.Edges.Group.Name
	}

	resp := &CLIWhoAmIResponse{
		User: CLIWhoAmIUser{
			ID:    hashid.EncodeUserID(hasher, actor.ID),
			Email: actor.Email,
			Nick:  actor.Nick,
			Group: groupName,
		},
		AuthType: "session",
		Storage: CLIWhoAmIStorage{
			Used:  capInfo.Used,
			Total: capInfo.Total,
			Free:  free,
		},
	}
	if patCtx != nil {
		resp.AuthType = "pat"
		resp.Token = &CLIWhoAmIToken{
			ID:          hashid.EncodePersonalAccessTokenID(hasher, patCtx.TokenID),
			Name:        patCtx.Name,
			TokenPrefix: patCtx.TokenPrefix,
			Scopes:      append([]string(nil), patCtx.ScopeList...),
			PathPrefix:  patCtx.PathPrefix,
			ExpiresAt:   patCtx.ExpiresAt,
		}
	}
	return resp, nil
}

// CLIList lists files/folders under path or returns single file metadata, strictly within PAT path_prefix.
func CLIList(ctx context.Context, rawPath string, page, pageSize int, pageToken string) (*CLIListResponse, error) {
	dep, actor, patCtx, err := requireCLIActor(ctx, pat.ScopeFilesRead)
	if err != nil {
		return nil, err
	}

	if strings.TrimSpace(rawPath) == "" && patCtx != nil {
		rawPath = patCtx.PathPrefix
	}
	normPath, err := requireCLIPathAllowed(patCtx, rawPath)
	if err != nil {
		return nil, err
	}

	uri, err := virtualPathToMyURI(normPath)
	if err != nil {
		return nil, serializer.NewError(serializer.CodeParamErr, "Invalid virtual path", err)
	}

	fm := manager.NewFileManager(dep, actor)
	defer fm.Recycle()

	target, err := fm.Get(ctx, uri, dbfs.WithFileEntities())
	if err != nil {
		return nil, serializer.NewError(serializer.CodeNotFound, "Path not found", err)
	}

	hasher := dep.HashIDEncoder()
	if target.Type() == types.FileTypeFile {
		sha := ""
		if pe := target.PrimaryEntity(); pe != nil && pe.Model() != nil {
			sha = pe.Model().ContentSha256
		}
		return &CLIListResponse{
			Path:       normPath,
			IsDir:      false,
			Items:      []CLIFileEntry{buildCLIFileEntry(hasher, target, normPath, sha)},
			Page:       1,
			PageSize:   1,
			TotalItems: 1,
		}, nil
	}

	if page <= 0 {
		page = 1
	}
	if pageSize <= 0 {
		pageSize = 500
	}
	if pageSize > 1000 {
		pageSize = 1000
	}

	_, listRes, err := fm.List(ctx, uri, &manager.ListArgs{
		Page:           page - 1,
		PageSize:       pageSize,
		PageToken:      pageToken,
		Order:          "name",
		OrderDirection: "asc",
	})
	if err != nil {
		return nil, err
	}

	entityIDs := make([]int, 0, len(listRes.Files))
	for _, f := range listRes.Files {
		if f.Type() == types.FileTypeFile && f.PrimaryEntityID() > 0 {
			entityIDs = append(entityIDs, f.PrimaryEntityID())
		}
	}
	shaMap := loadPrimaryEntitySHA256Map(ctx, dep.DBClient(), entityIDs)

	items := make([]CLIFileEntry, 0, len(listRes.Files))
	for _, f := range listRes.Files {
		childPath := joinVirtualChildPath(normPath, f.Name())
		if patCtx != nil && !patCtx.AllowsPath(childPath) {
			continue
		}
		sha := ""
		if f.Type() == types.FileTypeFile {
			sha = shaMap[f.PrimaryEntityID()]
		}
		items = append(items, buildCLIFileEntry(hasher, f, childPath, sha))
	}

	resp := &CLIListResponse{
		Path:     normPath,
		IsDir:    true,
		Items:    items,
		Page:     page,
		PageSize: pageSize,
	}
	if listRes.Pagination != nil {
		resp.TotalItems = listRes.Pagination.TotalItems
		resp.NextPageToken = listRes.Pagination.NextPageToken
		if listRes.Pagination.Page >= 0 {
			resp.Page = listRes.Pagination.Page + 1
		}
		if listRes.Pagination.PageSize > 0 {
			resp.PageSize = listRes.Pagination.PageSize
		}
	}
	return resp, nil
}

// CLIMkdir creates a directory (recursively when parents=true) inside the allowed path_prefix.
func CLIMkdir(ctx context.Context, input *CLIMkdirInput) (*CLIFileEntry, error) {
	dep, actor, patCtx, err := requireCLIActor(ctx, pat.ScopeFilesWrite)
	if err != nil {
		return nil, err
	}
	if input == nil || strings.TrimSpace(input.Path) == "" {
		return nil, serializer.NewError(serializer.CodeParamErr, "Directory path is required", nil)
	}
	normPath, err := requireCLIPathAllowed(patCtx, input.Path)
	if err != nil {
		return nil, err
	}
	if normPath == "/" {
		return nil, serializer.NewError(serializer.CodeRootProtected, "Cannot create root directory", nil)
	}

	parents := true
	if input.Parents != nil {
		parents = *input.Parents
	}

	uri, err := virtualPathToMyURI(normPath)
	if err != nil {
		return nil, serializer.NewError(serializer.CodeParamErr, "Invalid virtual path", err)
	}

	fm := manager.NewFileManager(dep, actor)
	defer fm.Recycle()

	var opts []fs.Option
	if !parents {
		opts = append(opts, dbfs.WithNoChainedCreation(), dbfs.WithErrorOnConflict())
	}
	folder, err := fm.Create(ctx, uri, types.FileTypeFolder, opts...)
	if err != nil {
		return nil, err
	}

	if rec := dep.AuditRecorder(); rec != nil {
		rec.Record(ctx, audit.Entry{
			Action:     "file.mkdir",
			Category:   "file",
			TargetType: "folder",
			TargetID:   hashid.EncodeFileID(dep.HashIDEncoder(), folder.ID()),
			TargetName: normPath,
			Details:    map[string]any{"source": "cli", "parents": parents},
		})
	}

	entry := buildCLIFileEntry(dep.HashIDEncoder(), folder, normPath, "")
	return &entry, nil
}

// CLIUpload handles multipart or raw streaming upload with overwrite & SHA-256 instant-dedup support.
func CLIUpload(
	ctx context.Context,
	rawPath string,
	rawDir string,
	rawFileName string,
	overwrite bool,
	clientSHA256 string,
	fh *multipart.FileHeader,
	body io.ReadCloser,
	contentLength int64,
) (*CLIUploadResponse, error) {
	dep, actor, patCtx, err := requireCLIActor(ctx, pat.ScopeFilesWrite)
	if err != nil {
		return nil, err
	}

	var normalizedClientSHA string
	if trimmedSHA := strings.TrimSpace(clientSHA256); trimmedSHA != "" {
		normSHA, ok := inventory.NormalizeSHA256(trimmedSHA)
		if !ok {
			return nil, serializer.NewError(serializer.CodeParamErr, "Invalid sha256 digest", nil)
		}
		normalizedClientSHA = normSHA
	}

	fm := manager.NewFileManager(dep, actor)
	defer fm.Recycle()

	targetPath, err := resolveCLIUploadPath(ctx, fm, rawPath, rawDir, rawFileName, fh)
	if err != nil {
		return nil, err
	}
	normPath, err := requireCLIPathAllowed(patCtx, targetPath)
	if err != nil {
		return nil, err
	}
	if normPath == "/" {
		return nil, serializer.NewError(serializer.CodeParamErr, "Target file path must include a filename", nil)
	}

	uri, err := virtualPathToMyURI(normPath)
	if err != nil {
		return nil, serializer.NewError(serializer.CodeParamErr, "Invalid virtual path", err)
	}

	var (
		reader     io.ReadCloser
		seeker     io.ReadSeeker
		fileSize   int64
		mimeType   string
		finalSHA   = normalizedClientSHA
		cleanupFns []func()
	)
	defer func() {
		for i := len(cleanupFns) - 1; i >= 0; i-- {
			cleanupFns[i]()
		}
	}()

	if fh != nil {
		mimeType = fh.Header.Get("Content-Type")
		f, openErr := fh.Open()
		if openErr != nil {
			return nil, serializer.NewError(serializer.CodeIOFailed, "Failed to open uploaded file", openErr)
		}
		cleanupFns = append(cleanupFns, func() { _ = f.Close() })
		fileSize = fh.Size

		if finalSHA == "" {
			computed, sumErr := computeStreamSHA256(f)
			if sumErr != nil {
				return nil, serializer.NewError(serializer.CodeIOFailed, "Failed to hash uploaded file", sumErr)
			}
			finalSHA = computed
		} else {
			if _, seekErr := f.Seek(0, io.SeekStart); seekErr != nil {
				return nil, serializer.NewError(serializer.CodeIOFailed, "Failed to rewind uploaded file", seekErr)
			}
		}
		reader = nonCloseReadSeeker{f}
		seeker = f
	} else {
		if body == nil {
			return nil, serializer.NewError(serializer.CodeParamErr, "Request body or multipart file is required", nil)
		}
		if contentLength >= 0 && finalSHA != "" {
			// Known length + client SHA allows streaming with instant-upload precheck.
			fileSize = contentLength
			counting := newCLICountingSHA256Reader(body)
			reader = counting
		} else {
			// Spool unknown-length or unhashed stream to temp file so SHA-256 dedup & exact size work.
			tmp, tmpErr := os.CreateTemp("", "pn-cli-upload-*")
			if tmpErr != nil {
				return nil, serializer.NewError(serializer.CodeIOFailed, "Failed to allocate upload spool file", tmpErr)
			}
			tmpPath := tmp.Name()
			cleanupFns = append(cleanupFns, func() {
				_ = tmp.Close()
				_ = os.Remove(tmpPath)
			})
			h := sha256.New()
			written, copyErr := io.Copy(io.MultiWriter(tmp, h), body)
			_ = body.Close()
			if copyErr != nil {
				return nil, serializer.NewError(serializer.CodeIOFailed, "Failed to buffer streaming upload", copyErr)
			}
			if _, seekErr := tmp.Seek(0, io.SeekStart); seekErr != nil {
				return nil, serializer.NewError(serializer.CodeIOFailed, "Failed to rewind upload spool file", seekErr)
			}
			fileSize = written
			computed := hex.EncodeToString(h.Sum(nil))
			if finalSHA != "" && finalSHA != computed {
				return nil, serializer.NewError(serializer.CodeParamErr, "Uploaded content does not match supplied sha256", nil)
			}
			finalSHA = computed
			reader = nonCloseReadSeeker{tmp}
			seeker = tmp
		}
	}

	props := &fs.UploadProps{
		Uri:           uri,
		Size:          fileSize,
		MimeType:      mimeType,
		ContentSHA256: finalSHA,
		ExpireAt:      time.Now().Add(dep.SettingProvider().UploadSessionTTL(ctx)),
	}
	if overwrite {
		ver := types.EntityTypeVersion
		props.EntityType = &ver
	}

	req := &fs.UploadRequest{
		File:   reader,
		Seeker: seeker,
		Mode:   fs.ModeOverwrite,
		Props:  props,
	}

	session, err := fm.PrepareUpload(ctx, req)
	if err != nil {
		return nil, err
	}

	var completed fs.File
	deduplicated := false
	if session.InstantUpload && session.File != nil {
		completed = session.File
		deduplicated = true
		if body != nil && fh == nil {
			_ = body.Close()
		}
	} else {
		uploadReq := &fs.UploadRequest{
			File:   reader,
			Seeker: seeker,
			Mode:   fs.ModeOverwrite,
			Props:  session.Props.Copy(),
		}
		if err := fm.Upload(ctx, uploadReq, session.Policy); err != nil {
			fm.OnUploadFailed(ctx, session)
			return nil, err
		}
		if counting, ok := reader.(*cliCountingSHA256Reader); ok {
			if counting.n != fileSize {
				fm.OnUploadFailed(ctx, session)
				return nil, serializer.NewError(serializer.CodeIOFailed, "Uploaded byte count mismatch", nil)
			}
			computed := counting.SumHex()
			if finalSHA != "" && finalSHA != computed {
				fm.OnUploadFailed(ctx, session)
				return nil, serializer.NewError(serializer.CodeParamErr, "Uploaded content does not match supplied sha256", nil)
			}
			finalSHA = computed
		}
		session.VerifiedContentSHA256 = finalSHA
		completed, err = fm.CompleteUpload(ctx, session)
		if err != nil {
			fm.OnUploadFailed(ctx, session)
			return nil, err
		}
	}

	if completed != nil {
		completed = filing.ApplyOnUpload(ctx, dep, fm, actor, completed, session.NewFileCreated)
		if u := completed.Uri(false); u != nil && u.Path() != "" {
			normPath = u.Path()
		}
		if indexer := dep.SearchIndexer(); indexer != nil {
			indexer.EnqueueFile(ctx, completed.OwnerID(), completed.ID())
		}
		if dispatcher := dep.WebhookDispatcher(); dispatcher != nil {
			source := "cli_upload"
			if deduplicated {
				source = "cli_instant_upload"
			}
			webhook.EmitUploadCompleted(ctx, dispatcher, actor, completed.Name(), completed.Size(), hashid.EncodeFileID(dep.HashIDEncoder(), completed.ID()), source)
			webhook.CheckQuotaWarningForUser(ctx, dispatcher, dep.KV(), dep.UserClient(), actor.ID)
		}
		if rec := dep.AuditRecorder(); rec != nil {
			rec.Record(ctx, audit.Entry{
				Action:     "file.upload",
				Category:   "file",
				TargetType: "file",
				TargetID:   hashid.EncodeFileID(dep.HashIDEncoder(), completed.ID()),
				TargetName: normPath,
				Details: map[string]any{
					"source":       "cli",
					"size":         completed.Size(),
					"deduplicated": deduplicated,
					"overwrite":    overwrite,
				},
			})
		}
	}

	entry := buildCLIFileEntry(dep.HashIDEncoder(), completed, normPath, finalSHA)
	return &CLIUploadResponse{
		File:         entry,
		Deduplicated: deduplicated,
	}, nil
}

func resolveCLIUploadPath(
	ctx context.Context,
	fm manager.FileManager,
	rawPath string,
	rawDir string,
	rawFileName string,
	fh *multipart.FileHeader,
) (string, error) {
	pickFileName := func() (string, error) {
		candidate := strings.TrimSpace(rawFileName)
		if candidate == "" && fh != nil {
			candidate = fh.Filename
		}
		if candidate == "" {
			return "", serializer.NewError(serializer.CodeParamErr, "Uploaded filename is required", nil)
		}
		cleanName, err := sanitizeUploadedFilename(candidate)
		if err != nil {
			return "", serializer.NewError(serializer.CodeIllegalObjectName, "Invalid filename", err)
		}
		return cleanName, nil
	}

	if strings.TrimSpace(rawDir) != "" {
		normDir, err := pat.NormalizeVirtualPath(rawDir)
		if err != nil {
			return "", serializer.NewError(serializer.CodeParamErr, "Invalid dir path", err)
		}
		name, err := pickFileName()
		if err != nil {
			return "", err
		}
		return joinVirtualChildPath(normDir, name), nil
	}

	trimmedPath := strings.TrimSpace(rawPath)
	if trimmedPath == "" {
		return "", serializer.NewError(serializer.CodeParamErr, "Target path or dir is required", nil)
	}
	replaced := strings.ReplaceAll(trimmedPath, "\\", "/")
	if strings.HasSuffix(replaced, "/") {
		normDir, err := pat.NormalizeVirtualPath(replaced)
		if err != nil {
			return "", serializer.NewError(serializer.CodeParamErr, "Invalid target path", err)
		}
		name, err := pickFileName()
		if err != nil {
			return "", err
		}
		return joinVirtualChildPath(normDir, name), nil
	}

	normPath, err := pat.NormalizeVirtualPath(replaced)
	if err != nil {
		return "", serializer.NewError(serializer.CodeParamErr, "Invalid target path", err)
	}
	if normPath == "/" {
		name, err := pickFileName()
		if err != nil {
			return "", err
		}
		return "/" + name, nil
	}

	if uri, uriErr := virtualPathToMyURI(normPath); uriErr == nil {
		if existing, getErr := fm.Get(ctx, uri); getErr == nil && existing != nil && existing.Type() == types.FileTypeFolder {
			name, nameErr := pickFileName()
			if nameErr != nil {
				return "", nameErr
			}
			return joinVirtualChildPath(normPath, name), nil
		}
	}

	base := path.Base(normPath)
	if _, err := sanitizeUploadedFilename(base); err != nil {
		return "", serializer.NewError(serializer.CodeIllegalObjectName, "Invalid target filename", err)
	}
	return normPath, nil
}

// CLIDownload streams a file's primary entity content, enforcing files:read and path_prefix.
func CLIDownload(c *gin.Context, rawPath string) error {
	ctx := c.Request.Context()
	dep, actor, patCtx, err := requireCLIActor(ctx, pat.ScopeFilesRead)
	if err != nil {
		return err
	}
	if strings.TrimSpace(rawPath) == "" {
		return serializer.NewError(serializer.CodeParamErr, "File path is required", nil)
	}
	normPath, err := requireCLIPathAllowed(patCtx, rawPath)
	if err != nil {
		return err
	}
	if normPath == "/" {
		return serializer.NewError(serializer.CodeParamErr, "Cannot download root directory", nil)
	}

	uri, err := virtualPathToMyURI(normPath)
	if err != nil {
		return serializer.NewError(serializer.CodeParamErr, "Invalid virtual path", err)
	}

	fm := manager.NewFileManager(dep, actor)
	defer fm.Recycle()

	target, err := fm.Get(ctx, uri, dbfs.WithFileEntities(), dbfs.WithNotRoot(), dbfs.WithRequiredCapabilities(dbfs.NavigatorCapabilityDownloadFile))
	if err != nil {
		return serializer.NewError(serializer.CodeNotFound, "File not found", err)
	}
	if target.Type() != types.FileTypeFile || target.IsSymbolic() {
		return serializer.NewError(serializer.CodeParamErr, "Download target must be a regular file", nil)
	}
	pe := target.PrimaryEntity()
	if pe == nil || pe.ID() <= 0 {
		return serializer.NewError(serializer.CodeEntityNotExist, "File entity not found", nil)
	}

	entitySource, err := fm.GetEntitySource(ctx, pe.ID())
	if err != nil {
		return serializer.NewError(serializer.CodeIOFailed, "Failed to open file stream", err)
	}
	defer entitySource.Close()

	c.Header("Cache-Control", "private, no-store")
	if pe.Model() != nil && pe.Model().ContentSha256 != "" {
		c.Header("X-Content-SHA256", pe.Model().ContentSha256)
	}
	entitySource.Serve(c.Writer, c.Request,
		entitysource.WithDownload(true),
		entitysource.WithDisplayName(target.Name()),
		entitysource.WithContext(ctx),
	)
	return nil
}

// CLIRm deletes a file or folder inside the allowed path_prefix and writes an audit record.
func CLIRm(ctx context.Context, rawPath string, permanent bool) (*CLIRmResponse, error) {
	dep, actor, patCtx, err := requireCLIActor(ctx, pat.ScopeFilesDelete)
	if err != nil {
		return nil, err
	}
	if strings.TrimSpace(rawPath) == "" {
		return nil, serializer.NewError(serializer.CodeParamErr, "Path is required", nil)
	}
	normPath, err := requireCLIPathAllowed(patCtx, rawPath)
	if err != nil {
		return nil, err
	}
	if normPath == "/" {
		return nil, serializer.NewError(serializer.CodeRootProtected, "Cannot delete root folder", nil)
	}

	uri, err := virtualPathToMyURI(normPath)
	if err != nil {
		return nil, serializer.NewError(serializer.CodeParamErr, "Invalid virtual path", err)
	}

	fm := manager.NewFileManager(dep, actor)
	defer fm.Recycle()

	target, err := fm.Get(ctx, uri, dbfs.WithNotRoot())
	if err != nil {
		return nil, serializer.NewError(serializer.CodeNotFound, "Path not found", err)
	}

	if err := fm.Delete(ctx, []*fs.URI{uri}, fs.WithSkipSoftDelete(permanent)); err != nil {
		return nil, err
	}

	if indexer := dep.SearchIndexer(); indexer != nil {
		if target.Type() == types.FileTypeFile {
			indexer.EnqueueDelete(ctx, target.ID())
		} else {
			indexer.StartReindex(ctx, actor.ID)
		}
	}

	if rec := dep.AuditRecorder(); rec != nil {
		rec.Record(ctx, audit.Entry{
			Action:     "file.delete",
			Category:   "file",
			TargetType: fileTypeLabel(target.Type()),
			TargetID:   hashid.EncodeFileID(dep.HashIDEncoder(), target.ID()),
			TargetName: normPath,
			Details: map[string]any{
				"source":    "cli",
				"permanent": permanent,
			},
		})
	}

	return &CLIRmResponse{
		Deleted:   true,
		Path:      normPath,
		Permanent: permanent,
	}, nil
}

// CLIShare creates a share link for a file or folder inside the allowed path_prefix.
func CLIShare(ctx context.Context, input *CLIShareInput) (*CLIShareResponse, error) {
	dep, actor, patCtx, err := requireCLIActor(ctx, pat.ScopeSharesWrite)
	if err != nil {
		return nil, err
	}
	if input == nil || strings.TrimSpace(input.Path) == "" {
		return nil, serializer.NewError(serializer.CodeParamErr, "Target path is required", nil)
	}
	normPath, err := requireCLIPathAllowed(patCtx, input.Path)
	if err != nil {
		return nil, err
	}
	if normPath == "/" {
		return nil, serializer.NewError(serializer.CodeRootProtected, "Cannot share root folder", nil)
	}
	if actor.Edges.Group == nil || !actor.Edges.Group.Permissions.Enabled(int(types.GroupPermissionShare)) {
		return nil, serializer.NewError(serializer.CodeGroupNotAllowed, "Group permission denied", nil)
	}
	if input.Password != "" && !isAlphaNumASCII(input.Password, 32) {
		return nil, serializer.NewError(serializer.CodeParamErr, "Share password must be alphanumeric and at most 32 characters", nil)
	}
	if err := explorer.ValidateShareDeliveryMode(input.DeliveryMode); err != nil {
		return nil, serializer.NewError(serializer.CodeParamErr, "Invalid delivery_mode", err)
	}

	uri, err := virtualPathToMyURI(normPath)
	if err != nil {
		return nil, serializer.NewError(serializer.CodeParamErr, "Invalid virtual path", err)
	}

	var expires *time.Time
	if input.ExpiresSeconds > 0 {
		exp := time.Now().UTC().Add(time.Duration(input.ExpiresSeconds) * time.Second)
		expires = &exp
	}

	deliveryMode := explorer.NormalizeShareDeliveryMode(input.DeliveryMode)
	hasDelivery := input.DeliveryMode != "" || input.BurnAfterReading || input.WatermarkEnabled || input.NotifyOnDownload
	remainDownloads := input.RemainDownloads
	if input.BurnAfterReading && remainDownloads <= 0 {
		remainDownloads = 1
	}

	fm := manager.NewFileManager(dep, actor)
	defer fm.Recycle()

	share, err := fm.CreateOrUpdateShare(ctx, uri, &manager.CreateShareArgs{
		IsPrivate:        input.Password != "",
		Password:         input.Password,
		RemainDownloads:  remainDownloads,
		Expire:           expires,
		HasDelivery:      hasDelivery,
		DeliveryMode:     deliveryMode,
		WatermarkEnabled: input.WatermarkEnabled,
		WatermarkText:    input.WatermarkText,
		BurnAfterReading: input.BurnAfterReading,
		NotifyOnDownload: input.NotifyOnDownload,
	})
	if err != nil {
		return nil, err
	}

	hasher := dep.HashIDEncoder()
	shareID := hashid.EncodeShareID(hasher, share.ID)
	shareURL := explorer.BuildShareLink(share, hasher, dep.SettingProvider().SiteURL(ctx))

	if rec := dep.AuditRecorder(); rec != nil {
		rec.Record(ctx, audit.Entry{
			Action:     "share.create",
			Category:   "share",
			TargetType: "share",
			TargetID:   shareID,
			TargetName: normPath,
			Details: map[string]any{
				"source":             "cli",
				"delivery_mode":      deliveryMode,
				"burn_after_reading": input.BurnAfterReading,
				"is_private":         input.Password != "",
			},
		})
	}

	return &CLIShareResponse{
		ID:               shareID,
		URL:              shareURL,
		Path:             normPath,
		IsPrivate:        input.Password != "",
		ExpiresAt:        expires,
		DeliveryMode:     deliveryMode,
		BurnAfterReading: input.BurnAfterReading,
	}, nil
}

func isAlphaNumASCII(s string, maxLen int) bool {
	if len(s) > maxLen {
		return false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		if !((c >= '0' && c <= '9') || (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z')) {
			return false
		}
	}
	return true
}

type cliCountingSHA256Reader struct {
	rc io.ReadCloser
	h  io.Writer
	hr interface{ Sum([]byte) []byte }
	n  int64
}

func newCLICountingSHA256Reader(rc io.ReadCloser) *cliCountingSHA256Reader {
	hasher := sha256.New()
	return &cliCountingSHA256Reader{
		rc: rc,
		h:  hasher,
		hr: hasher,
	}
}

func (r *cliCountingSHA256Reader) Read(p []byte) (int, error) {
	n, err := r.rc.Read(p)
	if n > 0 {
		r.n += int64(n)
		_, _ = r.h.Write(p[:n])
	}
	return n, err
}

func (r *cliCountingSHA256Reader) Close() error {
	return r.rc.Close()
}

func (r *cliCountingSHA256Reader) SumHex() string {
	return hex.EncodeToString(r.hr.Sum(nil))
}

func cliErrorHTTPStatus(err error) int {
	if err == nil {
		return http.StatusOK
	}
	var appErr serializer.AppError
	if errors.As(err, &appErr) {
		switch appErr.ErrCode() {
		case serializer.CodeCheckLogin, serializer.CodeCredentialInvalid, serializer.CodeSignExpired:
			return http.StatusUnauthorized
		case serializer.CodeNoPermissionErr, serializer.CodeOwnerOnly, serializer.CodeGroupNotAllowed, serializer.CodeAdminRequired:
			return http.StatusForbidden
		case serializer.CodeNotFound, serializer.CodeFileNotFound, serializer.CodeParentNotExist, serializer.CodeEntityNotExist:
			return http.StatusNotFound
		case serializer.CodeConflict, serializer.CodeObjectExist, serializer.CodeConflictUploadOngoing, serializer.CodeStaleVersion, serializer.CodeLockConflict:
			return http.StatusConflict
		case serializer.CodeInsufficientCapacity, serializer.CodeFileTooLarge:
			return http.StatusRequestEntityTooLarge
		case serializer.CodeParamErr, serializer.CodeIllegalObjectName, serializer.CodeRootProtected, serializer.CodePolicyNotAllowed, serializer.CodeFileTypeNotAllowed:
			return http.StatusBadRequest
		default:
			if appErr.ErrCode() >= 40000 && appErr.ErrCode() < 50000 {
				return http.StatusBadRequest
			}
			return http.StatusInternalServerError
		}
	}
	return http.StatusInternalServerError
}

// CLIHTTPStatus exposes HTTP status mapping for CLI API controller responses.
func CLIHTTPStatus(err error) int {
	return cliErrorHTTPStatus(err)
}
