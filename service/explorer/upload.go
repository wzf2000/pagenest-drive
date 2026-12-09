package explorer

import (
	"context"
	"fmt"
	"github.com/wzf2000/pagenest-drive/application/dependency"
	"github.com/wzf2000/pagenest-drive/internal/reloadfence"
	"github.com/wzf2000/pagenest-drive/inventory"
	"github.com/wzf2000/pagenest-drive/inventory/types"
	"github.com/wzf2000/pagenest-drive/pkg/cluster"
	"github.com/wzf2000/pagenest-drive/pkg/filemanager/driver/local"
	"github.com/wzf2000/pagenest-drive/pkg/filemanager/fs"
	"github.com/wzf2000/pagenest-drive/pkg/filemanager/manager"
	"github.com/wzf2000/pagenest-drive/pkg/filemanager/uploadtrace"
	"github.com/wzf2000/pagenest-drive/pkg/filing"
	"github.com/wzf2000/pagenest-drive/pkg/hashid"
	"github.com/wzf2000/pagenest-drive/pkg/request"
	"github.com/wzf2000/pagenest-drive/pkg/serializer"
	"github.com/wzf2000/pagenest-drive/pkg/webhook"
	"github.com/gin-gonic/gin"
	"strconv"
	"time"
)

// CreateUploadSessionService 获取上传凭证服务
type (
	CreateUploadSessionParameterCtx struct{}
	CreateUploadSessionService      struct {
		Uri           string            `json:"uri" binding:"required"`
		Size          int64             `json:"size" binding:"min=0"`
		LastModified  int64             `json:"last_modified"`
		MimeType      string            `json:"mime_type"`
		PolicyID      string            `json:"policy_id"`
		Metadata      map[string]string `json:"metadata" binding:"max=256"`
		EntityType    string            `json:"entity_type" binding:"eq=|eq=live_photo|eq=version"`
		ContentSHA256 string            `json:"content_sha256"`
	}
)

// Create 创建新的上传会话
func (service *CreateUploadSessionService) Create(c context.Context) (*UploadSessionResponse, error) {
	dep := dependency.FromContext(c)
	user := inventory.UserFromContext(c)
	m := manager.NewFileManager(dep, user)
	defer m.Recycle()

	uri, err := fs.NewUriFromString(service.Uri)
	if err != nil {
		return nil, serializer.NewError(serializer.CodeParamErr, "unknown uri", err)
	}

	var entityType *types.EntityType
	switch service.EntityType {
	case "live_photo":
		livePhoto := types.EntityTypeLivePhoto
		entityType = &livePhoto
	case "version":
		version := types.EntityTypeVersion
		entityType = &version
	}

	hasher := dep.HashIDEncoder()
	policyId := 0
	if (service.PolicyID == "" || service.PolicyID == "0") && user != nil && inventory.HasEXTStoragePolicies(user.Edges.Group) {
		// Independently implemented server-auto assignment. Legacy unconfigured
		// clients still require the original typed policy hash ID.
	} else {
		policyId, err = hasher.Decode(service.PolicyID, hashid.PolicyID)
		if err != nil {
			return nil, serializer.NewError(serializer.CodeParamErr, "unknown policy id", err)
		}
	}

	uploadRequest := &fs.UploadRequest{
		Props: &fs.UploadProps{
			Uri:  uri,
			Size: service.Size,

			MimeType:               service.MimeType,
			Metadata:               service.Metadata,
			EntityType:             entityType,
			PreferredStoragePolicy: policyId,
		},
	}

	if service.ContentSHA256 != "" {
		normalizedSHA, ok := inventory.NormalizeSHA256(service.ContentSHA256)
		if !ok {
			return nil, serializer.NewError(serializer.CodeParamErr, "invalid content_sha256", nil)
		}
		uploadRequest.Props.ContentSHA256 = normalizedSHA
	}

	if service.LastModified > 0 {
		lastModified := time.UnixMilli(service.LastModified)
		uploadRequest.Props.LastModified = &lastModified
	}

	credential, err := m.CreateUploadSession(c, uploadRequest)
	if err != nil {
		return nil, err
	}

	resp := BuildUploadSessionResponse(credential, hasher)
	if credential.InstantUpload && credential.File != nil {
		if entityType == nil || *entityType == types.EntityTypeVersion {
			if filed := filing.ApplyOnUpload(c, dep, m, user, credential.File, credential.NewFileCreated); filed != nil {
				credential.File = filed
			}
			if dispatcher := dep.WebhookDispatcher(); dispatcher != nil {
				webhook.EmitUploadCompleted(c, dispatcher, user, credential.File.Name(), credential.File.Size(), hashid.EncodeFileID(hasher, credential.File.ID()), "instant_upload")
				if user != nil && !inventory.IsAnonymousUser(user) {
					webhook.CheckQuotaWarningForUser(c, dispatcher, dep.KV(), dep.UserClient(), user.ID)
				}
			}
			if indexer := dep.SearchIndexer(); indexer != nil {
				indexer.EnqueueFile(c, credential.File.OwnerID(), credential.File.ID())
			}
		}
		resp.File = BuildFileResponse(c, user, credential.File, hasher, nil)
	}
	return resp, nil
}

type (
	UploadParameterCtx struct{}
	// UploadService 本机及从机策略上传服务
	UploadService struct {
		ID    string `uri:"sessionId" binding:"required"`
		Index int    `uri:"index" form:"index" binding:"min=0"`
	}
)

// LocalUpload 处理本机文件分片上传
func (service *UploadService) LocalUpload(c *gin.Context) error {
	if uploadfence.ClassifySessionID(service.ID) != uploadfence.SessionNamespaceLegacy {
		return serializer.NewError(serializer.CodeUploadSessionExpired, "", nil)
	}
	var trace *uploadtrace.Trace
	if uploadtrace.Enabled {
		trace = uploadtrace.Start()
	}
	dep := dependency.FromContext(c)
	kv := dep.KV()

	uploadSessionRaw, ok := kv.Get(manager.UploadSessionCachePrefix + service.ID)
	if !ok {
		return serializer.NewError(serializer.CodeUploadSessionExpired, "", nil)
	}

	uploadSession := uploadSessionRaw.(fs.UploadSession)

	user := inventory.UserFromContext(c)
	m := manager.NewFileManager(dep, user)
	defer m.Recycle()

	if uploadSession.UID != user.ID {
		return serializer.NewError(serializer.CodeUploadSessionExpired, "", nil)
	}

	// Confirm upload session and chunk index
	reqCtx := c.Request.Context()
	placeholder, err := m.ConfirmUploadSession(reqCtx, &uploadSession, service.Index)
	if err != nil {
		return err
	}

	return processChunkUpload(c, m, &uploadSession, service.Index, placeholder, fs.ModeOverwrite, trace, local.KeepSizeFirstChunkEnabled && user.ID > 0)
}

// SlaveUpload 处理从机文件分片上传
func (service *UploadService) SlaveUpload(c *gin.Context) error {
	dep := dependency.FromContext(c)
	kv := dep.KV()

	uploadSessionRaw, ok := kv.Get(manager.UploadSessionCachePrefix + service.ID)
	if !ok {
		return serializer.NewError(serializer.CodeUploadSessionExpired, "", nil)
	}

	uploadSession := uploadSessionRaw.(fs.UploadSession)

	// Parse chunk index from query
	service.Index, _ = strconv.Atoi(c.Query("chunk"))

	m := manager.NewFileManager(dep, nil)
	defer m.Recycle()

	return processChunkUpload(c, m, &uploadSession, service.Index, nil, fs.ModeOverwrite, nil, false)
}

func processChunkUpload(c *gin.Context, m manager.FileManager, session *fs.UploadSession, index int, file fs.File, mode fs.WriteMode, trace *uploadtrace.Trace, masterRaw bool) error {
	// 取得并校验文件大小是否符合分片要求
	chunkSize := session.ChunkSize
	isLastChunk := session.ChunkSize == 0 || int64(index+1)*chunkSize >= session.Props.Size
	expectedLength := chunkSize
	if isLastChunk {
		expectedLength = session.Props.Size - int64(index)*chunkSize
	}

	rc, fileSize, err := request.SniffContentLength(c.Request)
	if err != nil || (expectedLength != fileSize) {
		return serializer.NewError(
			serializer.CodeInvalidContentLength,
			fmt.Sprintf("Invalid Content-Length (expected: %d)", expectedLength),
			err,
		)
	}

	// 非首个分片时需要允许覆盖
	if index > 0 {
		mode |= fs.ModeOverwrite
	}

	req := &fs.UploadRequest{
		File:   rc,
		Offset: chunkSize * int64(index),
		Props:  session.Props.Copy(),
		Mode:   mode,
	}

	// 执行上传
	reqCtx := c.Request.Context()
	ctx := context.WithValue(reqCtx, cluster.SlaveNodeIDCtx{}, strconv.Itoa(session.Policy.NodeID))
	uploadCtx := ctx
	if local.KeepSizeFirstChunkEnabled && masterRaw && index == 0 && chunkSize > 0 &&
		session.Policy.Type == types.PolicyTypeLocal && session.Policy.NodeID == 0 && session.Policy.Settings != nil &&
		session.Policy.Settings.PreAllocate && !session.Policy.Settings.Relay {
		uploadCtx = local.WithKeepSizeFirstLocalChunk(uploadCtx, c.Request.Context(), expectedLength)
	}
	if uploadtrace.Enabled && trace != nil {
		uploadCtx = trace.WithUpload(uploadCtx)
	}
	err = m.Upload(uploadCtx, req, session.Policy)
	if err != nil {
		return err
	}

	if rc, ok := req.File.(request.LimitReaderCloser); ok {
		if rc.Count() != expectedLength {
			err := fmt.Errorf("uploaded data(%d) does not match purposed size(%d)", rc.Count(), req.Props.Size)
			return serializer.NewError(serializer.CodeIOFailed, "Uploaded data does not match purposed size", err)
		}
	}

	// Finish upload
	if isLastChunk {
		if uploadtrace.Enabled && trace != nil {
			trace.BeginCommit()
		}
		completedFile, err := m.CompleteUpload(ctx, session)
		if err != nil {
			return fmt.Errorf("failed to complete upload: %w", err)
		}
		if uploadtrace.Enabled && trace != nil {
			trace.EndCommit()
		}
		if completedFile != nil && (session.Props.EntityType == nil || *session.Props.EntityType == types.EntityTypeVersion) {
			dep := dependency.FromContext(reqCtx)
			user := inventory.UserFromContext(reqCtx)
			completedFile = filing.ApplyOnUpload(reqCtx, dep, m, user, completedFile, session.NewFileCreated)
			if dispatcher := dep.WebhookDispatcher(); dispatcher != nil {
				webhook.EmitUploadCompleted(reqCtx, dispatcher, user, completedFile.Name(), completedFile.Size(), hashid.EncodeFileID(dep.HashIDEncoder(), completedFile.ID()), "chunk_upload")
				if user != nil && !inventory.IsAnonymousUser(user) {
					webhook.CheckQuotaWarningForUser(reqCtx, dispatcher, dep.KV(), dep.UserClient(), user.ID)
				}
			}
			if indexer := dep.SearchIndexer(); indexer != nil {
				indexer.EnqueueFile(reqCtx, completedFile.OwnerID(), completedFile.ID())
			}
		}
	}
	if uploadtrace.Enabled && trace != nil {
		if timing, ok := trace.Header(expectedLength, isLastChunk); ok {
			c.Header(uploadtrace.ResponseHeader, timing)
			if outcome := trace.KeepSizeHeader(); outcome != "" {
				c.Header(uploadtrace.KeepSizeResponseHeader, outcome)
			}
		}
	}

	return nil
}

type (
	OSSUploadStatusParameterCtx struct{}
	OSSUploadStatusService      struct {
		SessionID string `json:"id" binding:"required,uuid4"`
		Token     string `json:"token" binding:"required,max=256"`
	}
)

func (service *OSSUploadStatusService) Completed(c context.Context) (bool, error) {
	m := manager.NewFileManager(dependency.FromContext(c), inventory.UserFromContext(c))
	defer m.Recycle()
	return m.OSSUploadCompleted(c, service.SessionID, service.Token)
}

type (
	DeleteUploadSessionParameterCtx struct{}
	DeleteUploadSessionService      struct {
		ID  string `json:"id" binding:"required"`
		Uri string `json:"uri" binding:"required"`
	}
)

// Delete deletes the specified upload session
func (service *DeleteUploadSessionService) Delete(c *gin.Context) error {
	if uploadfence.ClassifySessionID(service.ID) != uploadfence.SessionNamespaceLegacy {
		return serializer.NewError(serializer.CodeUploadSessionExpired, "", nil)
	}
	dep := dependency.FromContext(c)
	user := inventory.UserFromContext(c)
	m := manager.NewFileManager(dep, user)
	defer m.Recycle()

	uri, err := fs.NewUriFromString(service.Uri)
	if err != nil {
		return serializer.NewError(serializer.CodeParamErr, "unknown uri", err)
	}

	return m.CancelUploadSession(c, uri, service.ID)
}
