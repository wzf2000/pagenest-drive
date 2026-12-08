//go:build linux && go1.24

package routers

import (
	"encoding/json"
	"io"
	"mime"
	"net/http"
	"strconv"
	"time"

	"github.com/cloudreve/Cloudreve/v4/application/dependency"
	"github.com/cloudreve/Cloudreve/v4/inventory"
	"github.com/cloudreve/Cloudreve/v4/middleware"
	"github.com/cloudreve/Cloudreve/v4/pkg/filemanager/fs"
	"github.com/cloudreve/Cloudreve/v4/pkg/filemanager/manager"
	"github.com/cloudreve/Cloudreve/v4/pkg/hashid"
	"github.com/cloudreve/Cloudreve/v4/pkg/serializer"
	"github.com/gin-gonic/gin"
)

const reloadRootEnvironment = "EXT_UPLOAD_RELOAD_LOCAL_ROOT"

func reloadReply(c *gin.Context, data any, err error) {
	if err != nil {
		// Public responses do not include journal details, local paths, SQL
		// errors, client proofs, or replayable generation tokens.
		c.AbortWithStatusJSON(http.StatusOK, serializer.Response{Code: serializer.CodeUploadSessionExpired})
		return
	}
	c.JSON(http.StatusOK, serializer.Response{Data: data})
}

func rejectReload(c *gin.Context) {
	c.AbortWithStatusJSON(http.StatusOK, serializer.Response{Code: serializer.CodeParamErr})
}

func decodeReloadJSON(c *gin.Context, out any, maximum int64) bool {
	media, _, err := mime.ParseMediaType(c.GetHeader("Content-Type"))
	if err != nil || media != "application/json" || c.Request.Body == nil || c.Request.ContentLength > maximum {
		return false
	}
	reader := http.MaxBytesReader(c.Writer, c.Request.Body, maximum)
	dec := json.NewDecoder(reader)
	dec.DisallowUnknownFields()
	if err := dec.Decode(out); err != nil {
		return false
	}
	var remainder json.RawMessage
	return dec.Decode(&remainder) == io.EOF
}

// The standard-entry default-off candidate never composes the unsafe legacy
// opt-in, even if another caller bypasses package main's environment guard.
func registerEXTReloadUpload(_ dependency.Dep, _ *gin.RouterGroup) {}

// Both composition paths use the same authenticated wire protocol. Only an
// explicit retained registrar supplies a request-time readiness check.
func registerEXTReloadUploadRuntime(file *gin.RouterGroup, runtime *manager.ReloadRuntime, verifyReady func() error) {
	group := file.Group("upload-reload", middleware.LoginRequired(), func(c *gin.Context) {
		c.Header("Cache-Control", "no-store")
		if verifyReady != nil {
			if err := verifyReady(); err != nil {
				reloadReply(c, nil, err)
				return
			}
		}
		c.Next()
	})
	group.GET("capability", func(c *gin.Context) {
		result := struct {
			Schema     string `json:"schema"`
			ChunkBytes int64  `json:"chunkBytes,omitempty"`
		}{Schema: "ext-upload-reload-capability/v2"}
		if values, hasPolicy := c.GetQueryArray("policy_id"); hasPolicy {
			if len(values) != 1 || len(values[0]) > 128 || len(values[0]) == 0 {
				rejectReload(c)
				return
			}
			dep := dependency.FromContext(c)
			policy, err := dep.HashIDEncoder().Decode(values[0], hashid.PolicyID)
			if err != nil || policy <= 0 {
				rejectReload(c)
				return
			}
			result.ChunkBytes, err = runtime.EligibleChunkBytes(c, dep, inventory.UserFromContext(c), policy)
			reloadReply(c, result, err)
			return
		}
		reloadReply(c, result, nil)
	})
	group.PUT("", func(c *gin.Context) {
		var input struct {
			URI          string            `json:"uri"`
			Size         int64             `json:"size"`
			LastModified int64             `json:"last_modified"`
			MimeType     string            `json:"mime_type"`
			PolicyID     string            `json:"policy_id"`
			Metadata     map[string]string `json:"metadata"`
		}
		if !decodeReloadJSON(c, &input, 64<<10) || len(input.URI) > 8192 || len(input.PolicyID) > 128 || len(input.Metadata) > 256 ||
			len(input.MimeType) > 512 || input.Size <= 0 || input.Size > (1<<53)-1 || input.LastModified < 0 || input.LastModified > (1<<53)-1 {
			rejectReload(c)
			return
		}
		requestDep := dependency.FromContext(c)
		policyID, err := requestDep.HashIDEncoder().Decode(input.PolicyID, hashid.PolicyID)
		uri, uriErr := fs.NewUriFromString(input.URI)
		if err != nil || uriErr != nil || policyID <= 0 {
			rejectReload(c)
			return
		}
		props := fs.UploadProps{Uri: uri, Size: input.Size, MimeType: input.MimeType, Metadata: input.Metadata, PreferredStoragePolicy: policyID}
		if input.LastModified != 0 {
			mtime := time.UnixMilli(input.LastModified)
			props.LastModified = &mtime
		}
		result, err := runtime.Begin(c, requestDep, inventory.UserFromContext(c), &fs.UploadRequest{Props: &props})
		reloadReply(c, result, err)
	})
	group.POST(":sessionId/chunk/:index", func(c *gin.Context) {
		encoding := c.GetHeader("Content-Encoding")
		ct := c.GetHeader("Content-Type")
		provided := c.Request.Header.Values("X-EXT-Upload-Generation")
		indexText := c.Param("index")
		index, err := strconv.ParseInt(indexText, 10, 64)
		if encoding != "" || ct != "application/octet-stream" || len(provided) != 1 || len(provided[0]) != 64 ||
			err != nil || index < 0 || strconv.FormatInt(index, 10) != indexText || c.Request.ContentLength <= 0 || c.Request.Body == nil {
			rejectReload(c)
			return
		}
		result, err := runtime.Write(c, dependency.FromContext(c), inventory.UserFromContext(c), c.Param("sessionId"),
			provided[0], index, c.Request.ContentLength, c.Request.Body)
		reloadReply(c, result, err)
	})
	group.POST(":sessionId/reopen", func(c *gin.Context) {
		var input struct {
			Generation        string `json:"generation"`
			AcknowledgedBytes int64  `json:"acknowledgedBytes"`
			Prefix            string `json:"prefix"`
		}
		if !decodeReloadJSON(c, &input, 4096) || len(input.Generation) != 64 || len(input.Prefix) != 64 || input.AcknowledgedBytes <= 0 {
			rejectReload(c)
			return
		}
		result, err := runtime.Reopen(c, dependency.FromContext(c), inventory.UserFromContext(c), c.Param("sessionId"),
			input.Generation, input.AcknowledgedBytes, input.Prefix)
		reloadReply(c, result, err)
	})
	group.DELETE(":sessionId", func(c *gin.Context) {
		var input struct {
			Generation string `json:"generation"`
			NextIndex  *int64 `json:"nextIndex"`
		}
		if !decodeReloadJSON(c, &input, 4096) || len(input.Generation) != 64 || input.NextIndex == nil || *input.NextIndex < 0 {
			rejectReload(c)
			return
		}
		err := runtime.Cancel(c, dependency.FromContext(c), inventory.UserFromContext(c), c.Param("sessionId"), input.Generation, *input.NextIndex)
		reloadReply(c, nil, err)
	})
}
