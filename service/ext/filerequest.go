package ext

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"path"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"github.com/wzf2000/pagenest-drive/application/constants"
	"github.com/wzf2000/pagenest-drive/application/dependency"
	"github.com/wzf2000/pagenest-drive/ent"
	"github.com/wzf2000/pagenest-drive/ent/filerequest"
	"github.com/wzf2000/pagenest-drive/ent/user"
	"github.com/wzf2000/pagenest-drive/inventory"
	"github.com/wzf2000/pagenest-drive/inventory/types"
	"github.com/wzf2000/pagenest-drive/pkg/audit"
	"github.com/wzf2000/pagenest-drive/pkg/cluster/routes"
	"github.com/wzf2000/pagenest-drive/pkg/filemanager/fs"
	"github.com/wzf2000/pagenest-drive/pkg/filemanager/manager"
	"github.com/wzf2000/pagenest-drive/pkg/hashid"
	"github.com/wzf2000/pagenest-drive/pkg/pat"
	"github.com/wzf2000/pagenest-drive/pkg/serializer"
	"github.com/wzf2000/pagenest-drive/pkg/util"
	"github.com/wzf2000/pagenest-drive/pkg/webhook"
	"github.com/gin-gonic/gin"
)

var validSlugPattern = regexp.MustCompile(`^[a-zA-Z0-9_-]{4,64}$`)

type (
	FileRequestDTO struct {
		ID               string     `json:"id"`
		Token            string     `json:"token"`
		URL              string     `json:"url"`
		Title            string     `json:"title"`
		Description      string     `json:"description"`
		FolderID         string     `json:"folder_id"`
		FolderName       string     `json:"folder_name"`
		FolderURI        string     `json:"folder_uri"`
		HasPassword      bool       `json:"has_password"`
		ExpiresAt        *time.Time `json:"expires_at,omitempty"`
		MaxFileSize      int64      `json:"max_file_size"`
		MaxFiles         int        `json:"max_files"`
		AllowedExts      []string   `json:"allowed_exts"`
		GroupBySubmitter bool       `json:"group_by_submitter"`
		Status           string     `json:"status"`
		SubmittedCount   int        `json:"submitted_count"`
		Expired          bool       `json:"expired"`
		CreatedAt        time.Time  `json:"created_at"`
		UpdatedAt        time.Time  `json:"updated_at"`
	}

	FileRequestListResponse struct {
		Items      []FileRequestDTO             `json:"items"`
		Pagination *inventory.PaginationResults `json:"pagination"`
	}

	FileRequestSubmissionDTO struct {
		ID            string    `json:"id"`
		FileName      string    `json:"file_name"`
		FileSize      int64     `json:"file_size"`
		SubmitterName string    `json:"submitter_name"`
		SubmitterNote string    `json:"submitter_note"`
		SubmitterIP   string    `json:"submitter_ip,omitempty"`
		TargetSubpath string    `json:"target_subpath,omitempty"`
		CreatedAt     time.Time `json:"created_at"`
	}

	FileRequestSubmissionListResponse struct {
		Items      []FileRequestSubmissionDTO   `json:"items"`
		Pagination *inventory.PaginationResults `json:"pagination"`
	}

	CreateFileRequestInput struct {
		URI              string     `json:"uri" binding:"required"`
		Title            string     `json:"title" binding:"required,min=1,max=255"`
		Description      string     `json:"description" binding:"max=4000"`
		Password         string     `json:"password" binding:"max=128"`
		ExpiresAt        *time.Time `json:"expires_at"`
		MaxFileSize      int64      `json:"max_file_size" binding:"min=0"`
		MaxFiles         int        `json:"max_files" binding:"min=0"`
		AllowedExts      []string   `json:"allowed_exts" binding:"max=128"`
		GroupBySubmitter bool       `json:"group_by_submitter"`
		Slug             string     `json:"slug" binding:"max=64"`
	}

	UpdateFileRequestInput struct {
		Title            *string    `json:"title" binding:"omitempty,min=1,max=255"`
		Description      *string    `json:"description" binding:"omitempty,max=4000"`
		Password         *string    `json:"password" binding:"omitempty,max=128"`
		ClearPassword    bool       `json:"clear_password"`
		ExpiresAt        *time.Time `json:"expires_at"`
		ClearExpires     bool       `json:"clear_expires"`
		MaxFileSize      *int64     `json:"max_file_size" binding:"omitempty,min=0"`
		MaxFiles         *int       `json:"max_files" binding:"omitempty,min=0"`
		AllowedExts      *[]string  `json:"allowed_exts" binding:"omitempty,max=128"`
		GroupBySubmitter *bool      `json:"group_by_submitter"`
		Status           *string    `json:"status" binding:"omitempty,oneof=enabled closed"`
	}

	PublicFileRequestInfo struct {
		Token            string     `json:"token"`
		Title            string     `json:"title"`
		Description      string     `json:"description,omitempty"`
		RequiresPassword bool       `json:"requires_password"`
		Unlocked         bool       `json:"unlocked"`
		Status           string     `json:"status"`
		Expired          bool       `json:"expired"`
		LimitReached     bool       `json:"limit_reached"`
		AcceptingUploads bool       `json:"accepting_uploads"`
		ExpiresAt        *time.Time `json:"expires_at,omitempty"`
		MaxFileSize      int64      `json:"max_file_size,omitempty"`
		MaxFiles         int        `json:"max_files,omitempty"`
		SubmittedCount   int        `json:"submitted_count,omitempty"`
		RemainingFiles   *int       `json:"remaining_files,omitempty"`
		AllowedExts      []string   `json:"allowed_exts,omitempty"`
		GroupBySubmitter bool       `json:"group_by_submitter,omitempty"`
	}

	UnlockFileRequestInput struct {
		Password string `json:"password" binding:"required,max=128"`
	}

	CollectSubmissionReceipt struct {
		ReceiptID     string    `json:"receipt_id"`
		FileName      string    `json:"file_name"`
		FileSize      int64     `json:"file_size"`
		SubmitterName string    `json:"submitter_name,omitempty"`
		SubmitterNote string    `json:"submitter_note,omitempty"`
		Grouped       bool      `json:"grouped"`
		SubmittedAt   time.Time `json:"submitted_at"`
	}
)

func CreateFileRequest(c context.Context, req *CreateFileRequestInput) (*FileRequestDTO, error) {
	dep := dependency.FromContext(c)
	actor := inventory.UserFromContext(c)
	m := manager.NewFileManager(dep, actor)
	defer m.Recycle()

	uri, err := fs.NewUriFromString(req.URI)
	if err != nil || uri.FileSystem() != constants.FileSystemMy {
		return nil, serializer.NewError(serializer.CodeParamErr, "File request target must be a folder in your drive", err)
	}
	if ac := pat.FromContext(c); ac != nil {
		if !ac.HasScope(pat.ScopeRequestsWrite) {
			return nil, serializer.NewError(serializer.CodeNoPermissionErr, "Personal access token lacks requests:write scope", nil)
		}
		if !ac.AllowsPath(uri.Path()) {
			return nil, serializer.NewError(serializer.CodeNoPermissionErr, "Target folder is outside token path_prefix boundary", nil)
		}
	}

	target, err := m.Get(c, uri)
	if err != nil {
		return nil, serializer.NewError(serializer.CodeNotFound, "Target folder not found", err)
	}
	if target.OwnerID() != actor.ID || target.Type() != types.FileTypeFolder || target.IsSymbolic() {
		return nil, serializer.NewError(serializer.CodeNoPermissionErr, "Target must be an owned folder", nil)
	}

	token := strings.TrimSpace(req.Slug)
	if token != "" {
		if !validSlugPattern.MatchString(token) {
			return nil, serializer.NewError(serializer.CodeParamErr, "Slug must be 4-64 characters using letters, numbers, hyphens, or underscores", nil)
		}
	} else {
		token, err = util.SecureRandomString(16)
		if err != nil {
			return nil, serializer.NewError(serializer.CodeInternalSetting, "Failed to generate file request token", err)
		}
	}

	passwordHash, err := inventory.HashFileRequestPassword(req.Password)
	if err != nil {
		return nil, serializer.NewError(serializer.CodeInternalSetting, "Failed to hash password", err)
	}

	allowedExts := normalizeAllowedExts(req.AllowedExts)
	frClient := dep.FileRequestClient()
	ctx := context.WithValue(c, inventory.LoadFileRequestTarget{}, true)
	created, err := frClient.Create(ctx, &inventory.CreateFileRequestParams{
		Token:            token,
		FileID:           target.ID(),
		UserID:           actor.ID,
		Title:            strings.TrimSpace(req.Title),
		Description:      strings.TrimSpace(req.Description),
		PasswordHash:     passwordHash,
		ExpiresAt:        req.ExpiresAt,
		MaxFileSize:      req.MaxFileSize,
		MaxFiles:         req.MaxFiles,
		AllowedExts:      allowedExts,
		GroupBySubmitter: req.GroupBySubmitter,
		Status:           filerequest.StatusEnabled,
	})
	if err != nil {
		if errors.Is(err, inventory.ErrFileRequestSlugConflict) {
			return nil, serializer.NewError(serializer.CodeConflict, "Slug is already in use", err)
		}
		return nil, serializer.NewError(serializer.CodeDBError, "Failed to create file request", err)
	}

	dto := buildFileRequestDTO(c, dep, m, created)
	RecordAudit(c, audit.Entry{
		Action:     "file_request.create",
		Category:   "file",
		TargetType: "file_request",
		TargetID:   dto.ID,
		TargetName: dto.Title,
		Details:    map[string]any{"token": dto.Token},
	})
	return dto, nil
}

func ListFileRequests(c context.Context, fileURI string, page, pageSize int) (*FileRequestListResponse, error) {
	dep := dependency.FromContext(c)
	actor := inventory.UserFromContext(c)
	m := manager.NewFileManager(dep, actor)
	defer m.Recycle()

	fileID := 0
	if strings.TrimSpace(fileURI) != "" {
		uri, err := fs.NewUriFromString(fileURI)
		if err != nil || uri.FileSystem() != constants.FileSystemMy {
			return nil, serializer.NewError(serializer.CodeParamErr, "Invalid file URI", err)
		}
		target, err := m.Get(c, uri)
		if err != nil {
			return nil, serializer.NewError(serializer.CodeNotFound, "Folder not found", err)
		}
		if target.OwnerID() != actor.ID {
			return nil, serializer.NewError(serializer.CodeNoPermissionErr, "Permission denied", nil)
		}
		fileID = target.ID()
	}

	ctx := context.WithValue(c, inventory.LoadFileRequestTarget{}, true)
	items, pagination, err := dep.FileRequestClient().ListByUser(ctx, actor.ID, fileID, page, pageSize)
	if err != nil {
		return nil, serializer.NewError(serializer.CodeDBError, "Failed to list file requests", err)
	}

	dtos := make([]FileRequestDTO, 0, len(items))
	for _, item := range items {
		dtos = append(dtos, *buildFileRequestDTO(c, dep, m, item))
	}
	return &FileRequestListResponse{
		Items:      dtos,
		Pagination: pagination,
	}, nil
}

func GetFileRequest(c context.Context, rawID string) (*FileRequestDTO, error) {
	dep := dependency.FromContext(c)
	actor := inventory.UserFromContext(c)
	id, err := dep.HashIDEncoder().Decode(rawID, hashid.FileRequestID)
	if err != nil {
		return nil, serializer.NewError(serializer.CodeNotFound, "File request not found", err)
	}
	ctx := context.WithValue(c, inventory.LoadFileRequestTarget{}, true)
	fr, err := dep.FileRequestClient().GetByIDAndUser(ctx, id, actor.ID)
	if err != nil {
		if ent.IsNotFound(err) {
			return nil, serializer.NewError(serializer.CodeNotFound, "File request not found", err)
		}
		return nil, serializer.NewError(serializer.CodeDBError, "Failed to load file request", err)
	}
	m := manager.NewFileManager(dep, actor)
	defer m.Recycle()
	return buildFileRequestDTO(c, dep, m, fr), nil
}

func UpdateFileRequest(c context.Context, rawID string, req *UpdateFileRequestInput) (*FileRequestDTO, error) {
	dep := dependency.FromContext(c)
	actor := inventory.UserFromContext(c)
	id, err := dep.HashIDEncoder().Decode(rawID, hashid.FileRequestID)
	if err != nil {
		return nil, serializer.NewError(serializer.CodeNotFound, "File request not found", err)
	}

	params := &inventory.UpdateFileRequestParams{
		ClearPassword:    req.ClearPassword,
		ExpiresAt:        req.ExpiresAt,
		ClearExpires:     req.ClearExpires,
		MaxFileSize:      req.MaxFileSize,
		MaxFiles:         req.MaxFiles,
		GroupBySubmitter: req.GroupBySubmitter,
	}
	if req.Title != nil {
		trimmed := strings.TrimSpace(*req.Title)
		if trimmed == "" {
			return nil, serializer.NewError(serializer.CodeParamErr, "Title cannot be empty", nil)
		}
		params.Title = &trimmed
	}
	if req.Description != nil {
		trimmed := strings.TrimSpace(*req.Description)
		params.Description = &trimmed
	}
	if req.Password != nil && *req.Password != "" && !req.ClearPassword {
		hashed, err := inventory.HashFileRequestPassword(*req.Password)
		if err != nil {
			return nil, serializer.NewError(serializer.CodeInternalSetting, "Failed to hash password", err)
		}
		params.PasswordHash = &hashed
	}
	if req.AllowedExts != nil {
		normalized := normalizeAllowedExts(*req.AllowedExts)
		params.AllowedExts = &normalized
	}
	if req.Status != nil {
		st := filerequest.Status(*req.Status)
		params.Status = &st
	}

	ctx := context.WithValue(c, inventory.LoadFileRequestTarget{}, true)
	updated, err := dep.FileRequestClient().Update(ctx, id, actor.ID, params)
	if err != nil {
		if ent.IsNotFound(err) {
			return nil, serializer.NewError(serializer.CodeNotFound, "File request not found", err)
		}
		return nil, serializer.NewError(serializer.CodeDBError, "Failed to update file request", err)
	}
	m := manager.NewFileManager(dep, actor)
	defer m.Recycle()
	dto := buildFileRequestDTO(c, dep, m, updated)
	RecordAudit(c, audit.Entry{
		Action:     "file_request.update",
		Category:   "file",
		TargetType: "file_request",
		TargetID:   dto.ID,
		TargetName: dto.Title,
		Details:    map[string]any{"status": dto.Status},
	})
	return dto, nil
}

func DeleteFileRequest(c context.Context, rawID string) error {
	dep := dependency.FromContext(c)
	actor := inventory.UserFromContext(c)
	id, err := dep.HashIDEncoder().Decode(rawID, hashid.FileRequestID)
	if err != nil {
		return serializer.NewError(serializer.CodeNotFound, "File request not found", err)
	}
	if err := dep.FileRequestClient().Delete(c, id, actor.ID); err != nil {
		if errors.Is(err, inventory.ErrFileRequestNotFound) || ent.IsNotFound(err) {
			return serializer.NewError(serializer.CodeNotFound, "File request not found", err)
		}
		return serializer.NewError(serializer.CodeDBError, "Failed to delete file request", err)
	}
	RecordAudit(c, audit.Entry{
		Action:     "file_request.delete",
		Category:   "file",
		TargetType: "file_request",
		TargetID:   rawID,
	})
	return nil
}

func ListFileRequestSubmissions(c context.Context, rawID string, page, pageSize int) (*FileRequestSubmissionListResponse, error) {
	dep := dependency.FromContext(c)
	actor := inventory.UserFromContext(c)
	hasher := dep.HashIDEncoder()
	id, err := hasher.Decode(rawID, hashid.FileRequestID)
	if err != nil {
		return nil, serializer.NewError(serializer.CodeNotFound, "File request not found", err)
	}
	items, pagination, err := dep.FileRequestClient().ListSubmissions(c, id, actor.ID, page, pageSize)
	if err != nil {
		if errors.Is(err, inventory.ErrFileRequestNotFound) {
			return nil, serializer.NewError(serializer.CodeNotFound, "File request not found", err)
		}
		return nil, serializer.NewError(serializer.CodeDBError, "Failed to list submissions", err)
	}
	dtos := make([]FileRequestSubmissionDTO, 0, len(items))
	for _, s := range items {
		dtos = append(dtos, FileRequestSubmissionDTO{
			ID:            hashid.EncodeFileRequestSubmissionID(hasher, s.ID),
			FileName:      s.FileName,
			FileSize:      s.FileSize,
			SubmitterName: s.SubmitterName,
			SubmitterNote: s.SubmitterNote,
			SubmitterIP:   s.SubmitterIP,
			TargetSubpath: s.TargetSubpath,
			CreatedAt:     s.CreatedAt,
		})
	}
	return &FileRequestSubmissionListResponse{
		Items:      dtos,
		Pagination: pagination,
	}, nil
}

// GetPublicFileRequestInfo returns public dropbox metadata without listing any
// existing files or leaking owner internal paths.
func GetPublicFileRequestInfo(c context.Context, token, unlockPassword string) (*PublicFileRequestInfo, error) {
	dep := dependency.FromContext(c)
	fr, owner, _, err := resolveActiveOrInspectableFileRequest(c, dep, token)
	if err != nil {
		return nil, err
	}
	_ = owner
	requiresPwd := fr.PasswordHash != ""
	if requiresPwd {
		// Check optional unlock header so already-unlocked clients can refresh info safely.
		if unlockPassword != "" && inventory.VerifyFileRequestPassword(fr.PasswordHash, unlockPassword) {
			return buildPublicFileRequestInfo(fr, true), nil
		}
		return buildPublicFileRequestInfo(fr, false), nil
	}
	return buildPublicFileRequestInfo(fr, true), nil
}

func UnlockPublicFileRequest(c context.Context, token, password string) (*PublicFileRequestInfo, error) {
	dep := dependency.FromContext(c)
	fr, _, _, err := resolveActiveOrInspectableFileRequest(c, dep, token)
	if err != nil {
		return nil, err
	}
	if fr.PasswordHash != "" && !inventory.VerifyFileRequestPassword(fr.PasswordHash, password) {
		return nil, serializer.NewError(serializer.CodeIncorrectPassword, "Incorrect collection password", nil)
	}
	return buildPublicFileRequestInfo(fr, true), nil
}

// CollectPublicUpload handles anonymous write-only uploads for a file request.
func CollectPublicUpload(c *gin.Context, token string) (*CollectSubmissionReceipt, error) {
	baseCtx := c.Request.Context()
	dep := dependency.FromContext(baseCtx)
	fr, owner, targetFolderURI, err := resolveActiveOrInspectableFileRequest(baseCtx, dep, token)
	if err != nil {
		return nil, err
	}

	if err := ensureFileRequestAcceptingUploads(fr); err != nil {
		return nil, err
	}

	// Reject obviously oversized bodies before buffering multipart data when max_file_size is set.
	const multipartEnvelopeOverhead = 4 << 20 // 4 MiB margin for form fields/headers
	if fr.MaxFileSize > 0 && c.Request.ContentLength > fr.MaxFileSize+multipartEnvelopeOverhead {
		return nil, serializer.NewError(serializer.CodeFileTooLarge, "File exceeds maximum allowed size for this file request", nil)
	}
	if fr.MaxFileSize > 0 {
		c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, fr.MaxFileSize+multipartEnvelopeOverhead)
	}

	if err := c.Request.ParseMultipartForm(32 << 20); err != nil {
		var maxErr *http.MaxBytesError
		if errors.As(err, &maxErr) {
			return nil, serializer.NewError(serializer.CodeFileTooLarge, "File exceeds maximum allowed size for this file request", err)
		}
		return nil, serializer.NewError(serializer.CodeParamErr, "Invalid multipart upload payload", err)
	}
	if c.Request.MultipartForm != nil {
		defer func() { _ = c.Request.MultipartForm.RemoveAll() }()
	}

	password := c.PostForm("password")
	if password == "" {
		password = c.GetHeader("X-Collect-Password")
	}
	if fr.PasswordHash != "" && !inventory.VerifyFileRequestPassword(fr.PasswordHash, password) {
		return nil, serializer.NewError(serializer.CodeIncorrectPassword, "Incorrect collection password", nil)
	}

	fh, err := c.FormFile("file")
	if err != nil {
		return nil, serializer.NewError(serializer.CodeParamErr, "File field is required", err)
	}
	if fr.MaxFileSize > 0 && fh.Size > fr.MaxFileSize {
		return nil, serializer.NewError(serializer.CodeFileTooLarge, "File exceeds maximum allowed size", nil)
	}

	originalName, err := sanitizeUploadedFilename(fh.Filename)
	if err != nil {
		return nil, serializer.NewError(serializer.CodeIllegalObjectName, "Invalid file name", err)
	}
	if err := validateAllowedExtension(originalName, fr.AllowedExts); err != nil {
		return nil, serializer.NewError(serializer.CodeParamErr, err.Error(), err)
	}

	submitterName := truncateRunes(strings.TrimSpace(c.PostForm("submitter_name")), 128)
	submitterNote := truncateRunes(strings.TrimSpace(c.PostForm("submitter_note")), 2000)

	uploadCtx := context.WithValue(c.Request.Context(), inventory.UserCtx{}, owner)
	m := manager.NewFileManager(dep, owner)
	defer m.Recycle()

	// Pre-flight owner quota check before opening/copying file stream.
	capRes, err := m.Capacity(uploadCtx)
	if err != nil {
		return nil, serializer.NewError(serializer.CodeDBError, "Failed to verify storage capacity", err)
	}
	if capRes.Used+fh.Size > capRes.Total {
		return nil, serializer.NewError(serializer.CodeInsufficientCapacity, "Target owner has insufficient storage capacity", nil)
	}

	destFolderURI := targetFolderURI
	targetSubpath := ""
	if fr.GroupBySubmitter && submitterName != "" {
		safeFolder := sanitizeSubmitterFolder(submitterName)
		if safeFolder != "" {
			subFolderURI, resolvedFolderName, err := ensureSubmitterFolder(uploadCtx, m, targetFolderURI, safeFolder)
			if err != nil {
				return nil, serializer.NewError(serializer.CodeDBError, "Failed to prepare submitter archive folder", err)
			}
			destFolderURI = subFolderURI
			targetSubpath = resolvedFolderName
		}
	}

	fileReader, err := fh.Open()
	if err != nil {
		return nil, serializer.NewError(serializer.CodeIOFailed, "Failed to read uploaded file", err)
	}
	defer fileReader.Close()

	contentSHA256, err := computeStreamSHA256(fileReader)
	if err != nil {
		return nil, serializer.NewError(serializer.CodeIOFailed, "Failed to digest uploaded file", err)
	}

	uploadedFile, savedName, err := uploadWithCollisionRetry(uploadCtx, m, destFolderURI, originalName, fh, fileReader, contentSHA256)
	if err != nil {
		return nil, err
	}

	uploadedID := uploadedFile.ID()
	sub, err := dep.FileRequestClient().TryRecordSubmission(uploadCtx, &inventory.RecordSubmissionParams{
		FileRequestID:  fr.ID,
		UploadedFileID: &uploadedID,
		FileName:       savedName,
		FileSize:       fh.Size,
		SubmitterName:  submitterName,
		SubmitterNote:  submitterNote,
		SubmitterIP:    c.ClientIP(),
		TargetSubpath:  targetSubpath,
	})
	if err != nil {
		// Roll back uploaded file cleanly if concurrent upload just closed/filled max_files.
		_ = m.Delete(context.WithoutCancel(uploadCtx), []*fs.URI{uploadedFile.Uri(true)}, fs.WithSysSkipSoftDelete(true))
		if errors.Is(err, inventory.ErrFileRequestUnavailable) {
			return nil, serializer.NewError(serializer.CodeNoPermissionErr, "File request limit reached or no longer active", err)
		}
		return nil, serializer.NewError(serializer.CodeDBError, "Failed to record submission", err)
	}

	if dispatcher := dep.WebhookDispatcher(); dispatcher != nil {
		webhook.EmitFileRequestSubmitted(uploadCtx, dispatcher, fr, sub)
		webhook.CheckQuotaWarningForUser(uploadCtx, dispatcher, dep.KV(), dep.UserClient(), owner.ID)
	}
	if indexer := dep.SearchIndexer(); indexer != nil {
		indexer.EnqueueFile(uploadCtx, owner.ID, uploadedID)
	}

	return &CollectSubmissionReceipt{
		ReceiptID:     hashid.EncodeFileRequestSubmissionID(dep.HashIDEncoder(), sub.ID),
		FileName:      originalName, // Preserve anonymity: do not expose collision suffix in public receipt.
		FileSize:      fh.Size,
		SubmitterName: submitterName,
		SubmitterNote: submitterNote,
		Grouped:       targetSubpath != "",
		SubmittedAt:   sub.CreatedAt,
	}, nil
}

func resolveActiveOrInspectableFileRequest(c context.Context, dep dependency.Dep, token string) (*ent.FileRequest, *ent.User, *fs.URI, error) {
	token = strings.TrimSpace(token)
	if token == "" || len(token) > 64 {
		return nil, nil, nil, serializer.NewError(serializer.CodeNotFound, "File request not found", nil)
	}
	ctx := context.WithValue(c, inventory.LoadFileRequestOwner{}, true)
	ctx = context.WithValue(ctx, inventory.LoadUserGroup{}, true)
	ctx = context.WithValue(ctx, inventory.LoadFileRequestTarget{}, true)
	fr, err := dep.FileRequestClient().GetByToken(ctx, token)
	if err != nil {
		if ent.IsNotFound(err) {
			return nil, nil, nil, serializer.NewError(serializer.CodeNotFound, "File request not found", err)
		}
		return nil, nil, nil, serializer.NewError(serializer.CodeDBError, "Failed to load file request", err)
	}

	owner := fr.Edges.Owner
	if owner == nil || owner.Edges.Group == nil || owner.Status != user.StatusActive {
		return nil, nil, nil, serializer.NewError(serializer.CodeNotFound, "File request unavailable", nil)
	}
	target := fr.Edges.Target
	if target == nil || target.Type != int(types.FileTypeFolder) || target.IsSymbolic || target.OwnerID != owner.ID {
		return nil, nil, nil, serializer.NewError(serializer.CodeNotFound, "File request destination unavailable", nil)
	}

	ownerCtx := context.WithValue(c, inventory.UserCtx{}, owner)
	m := manager.NewFileManager(dep, owner)
	defer m.Recycle()
	traversed, err := m.TraverseFile(ownerCtx, target.ID)
	if err != nil {
		return nil, nil, nil, serializer.NewError(serializer.CodeNotFound, "File request destination unavailable", err)
	}
	targetURI := traversed.Uri(true)
	if targetURI == nil || targetURI.FileSystem() != constants.FileSystemMy {
		return nil, nil, nil, serializer.NewError(serializer.CodeNotFound, "File request destination unavailable", nil)
	}

	return fr, owner, targetURI, nil
}

func ensureFileRequestAcceptingUploads(fr *ent.FileRequest) error {
	if fr.Status != filerequest.StatusEnabled {
		return serializer.NewError(serializer.CodeNoPermissionErr, "This file request is closed", nil)
	}
	if fr.ExpiresAt != nil && !fr.ExpiresAt.After(time.Now()) {
		return serializer.NewError(serializer.CodeNoPermissionErr, "This file request has expired", nil)
	}
	if fr.MaxFiles > 0 && fr.SubmittedCount >= fr.MaxFiles {
		return serializer.NewError(serializer.CodeNoPermissionErr, "This file request has reached its maximum submission count", nil)
	}
	return nil
}

func buildPublicFileRequestInfo(fr *ent.FileRequest, unlocked bool) *PublicFileRequestInfo {
	expired := fr.ExpiresAt != nil && !fr.ExpiresAt.After(time.Now())
	limitReached := fr.MaxFiles > 0 && fr.SubmittedCount >= fr.MaxFiles
	accepting := fr.Status == filerequest.StatusEnabled && !expired && !limitReached

	info := &PublicFileRequestInfo{
		Token:            fr.Token,
		Title:            fr.Title,
		RequiresPassword: fr.PasswordHash != "",
		Unlocked:         unlocked,
		Status:           string(fr.Status),
		Expired:          expired,
		LimitReached:     limitReached,
		AcceptingUploads: accepting,
		ExpiresAt:        fr.ExpiresAt,
	}
	if unlocked {
		info.Description = fr.Description
		info.MaxFileSize = fr.MaxFileSize
		info.MaxFiles = fr.MaxFiles
		info.SubmittedCount = fr.SubmittedCount
		if fr.MaxFiles > 0 {
			rem := max(0, fr.MaxFiles-fr.SubmittedCount)
			info.RemainingFiles = &rem
		}
		info.AllowedExts = fr.AllowedExts
		info.GroupBySubmitter = fr.GroupBySubmitter
	}
	return info
}

func buildFileRequestDTO(c context.Context, dep dependency.Dep, m manager.FileManager, fr *ent.FileRequest) *FileRequestDTO {
	hasher := dep.HashIDEncoder()
	folderName := ""
	folderURI := ""
	if fr.Edges.Target != nil {
		folderName = fr.Edges.Target.Name
		if traversed, err := m.TraverseFile(c, fr.FileID); err == nil && traversed.Uri(true) != nil {
			folderURI = traversed.Uri(true).String()
			folderName = traversed.Name()
		}
	}
	baseURL := dep.SettingProvider().SiteURL(c)
	collectURL := "/collect/" + fr.Token
	if baseURL != nil {
		if rel, err := routes.MasterShareUrl(baseURL, fr.Token, "").Parse("/collect/" + fr.Token); err == nil {
			collectURL = baseURL.ResolveReference(rel).String()
		}
	}
	expired := fr.ExpiresAt != nil && !fr.ExpiresAt.After(time.Now())
	exts := fr.AllowedExts
	if exts == nil {
		exts = []string{}
	}
	return &FileRequestDTO{
		ID:               hashid.EncodeFileRequestID(hasher, fr.ID),
		Token:            fr.Token,
		URL:              collectURL,
		Title:            fr.Title,
		Description:      fr.Description,
		FolderID:         hashid.EncodeFileID(hasher, fr.FileID),
		FolderName:       folderName,
		FolderURI:        folderURI,
		HasPassword:      fr.PasswordHash != "",
		ExpiresAt:        fr.ExpiresAt,
		MaxFileSize:      fr.MaxFileSize,
		MaxFiles:         fr.MaxFiles,
		AllowedExts:      exts,
		GroupBySubmitter: fr.GroupBySubmitter,
		Status:           string(fr.Status),
		SubmittedCount:   fr.SubmittedCount,
		Expired:          expired,
		CreatedAt:        fr.CreatedAt,
		UpdatedAt:        fr.UpdatedAt,
	}
}

func normalizeAllowedExts(raw []string) []string {
	if len(raw) == 0 {
		return []string{}
	}
	seen := make(map[string]struct{}, len(raw))
	out := make([]string, 0, len(raw))
	for _, entry := range raw {
		for _, part := range strings.Split(entry, ",") {
			clean := strings.ToLower(strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(part), ".")))
			if clean == "" || strings.ContainsAny(clean, "\\/:*?\"<>| ") {
				continue
			}
			if _, ok := seen[clean]; ok {
				continue
			}
			seen[clean] = struct{}{}
			out = append(out, clean)
		}
	}
	return out
}

func validateAllowedExtension(filename string, allowedExts []string) error {
	if len(allowedExts) == 0 {
		return nil
	}
	ext := strings.ToLower(strings.TrimPrefix(path.Ext(filename), "."))
	if ext == "" {
		return fmt.Errorf("file extension is not allowed")
	}
	for _, allowed := range allowedExts {
		if strings.EqualFold(allowed, ext) {
			return nil
		}
	}
	return fmt.Errorf("file extension .%s is not allowed", ext)
}

func sanitizeUploadedFilename(raw string) (string, error) {
	cleaned := strings.ReplaceAll(raw, "\\", "/")
	base := strings.TrimSpace(path.Base(cleaned))
	if base == "" || base == "." || base == ".." || len(base) >= 256 || strings.ContainsAny(base, "\\/:*?\"<>|") {
		return "", fmt.Errorf("invalid filename")
	}
	return base, nil
}

func sanitizeSubmitterFolder(name string) string {
	replacer := strings.NewReplacer("\\", "_", "/", "_", ":", "_", "*", "_", "?", "_", "\"", "_", "<", "_", ">", "_", "|", "_")
	cleaned := strings.TrimSpace(replacer.Replace(name))
	cleaned = strings.Trim(cleaned, ".")
	cleaned = strings.TrimSpace(cleaned)
	if cleaned == "" || cleaned == "." || cleaned == ".." {
		return ""
	}
	return truncateRunes(cleaned, 64)
}

func truncateRunes(s string, maxLen int) string {
	runes := []rune(s)
	if len(runes) <= maxLen {
		return s
	}
	return string(runes[:maxLen])
}

func ensureSubmitterFolder(ctx context.Context, m manager.FileManager, baseURI *fs.URI, folderName string) (*fs.URI, string, error) {
	candidates := []string{folderName, folderName + " (inbox)"}
	for _, candidate := range candidates {
		subURI := baseURI.Join(candidate)
		created, err := m.Create(ctx, subURI, types.FileTypeFolder)
		if err == nil {
			return created.Uri(true), candidate, nil
		}
		if errors.Is(err, fs.ErrFileExisted) {
			continue
		}
		return nil, "", err
	}
	suffix, err := util.SecureRandomString(4)
	if err != nil {
		return nil, "", err
	}
	fallbackName := folderName + "-" + strings.ToLower(suffix)
	subURI := baseURI.Join(fallbackName)
	created, err := m.Create(ctx, subURI, types.FileTypeFolder)
	if err != nil {
		return nil, "", err
	}
	return created.Uri(true), fallbackName, nil
}

func computeStreamSHA256(f multipart.File) (string, error) {
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return "", err
	}
	if _, err := f.Seek(0, io.SeekStart); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

type nonCloseReadSeeker struct {
	io.ReadSeeker
}

func (nonCloseReadSeeker) Close() error { return nil }

func uploadWithCollisionRetry(
	ctx context.Context,
	m manager.FileManager,
	destFolderURI *fs.URI,
	originalName string,
	fh *multipart.FileHeader,
	fileReader multipart.File,
	contentSHA256 string,
) (fs.File, string, error) {
	mimeType := fh.Header.Get("Content-Type")
	ext := filepath.Ext(originalName)
	stem := strings.TrimSuffix(originalName, ext)

	const maxAttempts = 6
	candidateName := originalName
	for attempt := 0; attempt < maxAttempts; attempt++ {
		if attempt > 0 {
			suffix, err := util.SecureRandomString(6)
			if err != nil {
				return nil, "", serializer.NewError(serializer.CodeInternalSetting, "Failed to disambiguate filename", err)
			}
			candidateName = stem + "-" + strings.ToLower(suffix) + ext
		}
		if _, err := fileReader.Seek(0, io.SeekStart); err != nil {
			return nil, "", serializer.NewError(serializer.CodeIOFailed, "Failed to rewind uploaded file", err)
		}
		dstURI := destFolderURI.Join(candidateName)
		req := &fs.UploadRequest{
			File:   nonCloseReadSeeker{fileReader},
			Seeker: fileReader,
			Mode:   fs.ModeOverwrite,
			Props: &fs.UploadProps{
				Uri:           dstURI,
				Size:          fh.Size,
				MimeType:      mimeType,
				ContentSHA256: contentSHA256,
			},
		}
		uploaded, err := m.Update(ctx, req, fs.WithNoEntityType())
		if err != nil {
			if errors.Is(err, fs.ErrFileExisted) && attempt+1 < maxAttempts {
				continue
			}
			return nil, "", err
		}
		return uploaded, candidateName, nil
	}
	return nil, "", serializer.NewError(serializer.CodeConflict, "Failed to allocate unique filename", nil)
}
