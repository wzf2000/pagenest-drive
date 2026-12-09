package controllers

import (
	"mime/multipart"
	"net/http"
	"strconv"
	"strings"

	"github.com/cloudreve/Cloudreve/v4/pkg/serializer"
	"github.com/cloudreve/Cloudreve/v4/service/ext"
	"github.com/gin-gonic/gin"
)

func respondCLIError(c *gin.Context, err error) {
	status := ext.CLIHTTPStatus(err)
	c.JSON(status, serializer.Err(c, err))
}

func parseCLIQueryBool(raw string) bool {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "1", "true", "yes", "on":
		return true
	default:
		return false
	}
}

// EXTCLIWhoAmI returns current authenticated user, PAT info (when using PAT), and storage quota.
func EXTCLIWhoAmI(c *gin.Context) {
	res, err := ext.CLIWhoAmI(c.Request.Context())
	if err != nil {
		respondCLIError(c, err)
		return
	}
	c.JSON(http.StatusOK, serializer.Response{Data: res})
}

// EXTCLILs lists directory entries or single file metadata within the PAT path_prefix sandbox.
func EXTCLILs(c *gin.Context) {
	page, _ := strconv.Atoi(c.Query("page"))
	pageSize, _ := strconv.Atoi(c.Query("page_size"))
	res, err := ext.CLIList(c.Request.Context(), c.Query("path"), page, pageSize, c.Query("next_page_token"))
	if err != nil {
		respondCLIError(c, err)
		return
	}
	c.JSON(http.StatusOK, serializer.Response{Data: res})
}

// EXTCLIMkdir creates a directory (optionally recursive with parents=true).
func EXTCLIMkdir(c *gin.Context) {
	var req ext.CLIMkdirInput
	if err := c.ShouldBindJSON(&req); err != nil {
		respondCLIError(c, serializer.NewError(serializer.CodeParamErr, "Invalid mkdir payload", err))
		return
	}
	res, err := ext.CLIMkdir(c.Request.Context(), &req)
	if err != nil {
		respondCLIError(c, err)
		return
	}
	c.JSON(http.StatusOK, serializer.Response{Data: res})
}

// EXTCLIUpload accepts multipart/form-data or raw binary streaming uploads with dedup and overwrite support.
func EXTCLIUpload(c *gin.Context) {
	contentType := strings.ToLower(c.GetHeader("Content-Type"))
	var (
		fh           *multipart.FileHeader
		rawPath      = c.Query("path")
		rawDir       = c.Query("dir")
		rawName      = c.Query("name")
		overwrite    = parseCLIQueryBool(c.Query("overwrite"))
		clientSHA256 = c.Query("sha256")
	)

	if clientSHA256 == "" {
		clientSHA256 = c.GetHeader("X-Content-SHA256")
	}

	if strings.HasPrefix(contentType, "multipart/form-data") {
		var err error
		fh, err = c.FormFile("file")
		if err != nil {
			respondCLIError(c, serializer.NewError(serializer.CodeParamErr, "Multipart form field 'file' is required", err))
			return
		}
		if rawPath == "" {
			rawPath = c.PostForm("path")
		}
		if rawDir == "" {
			rawDir = c.PostForm("dir")
		}
		if rawName == "" {
			rawName = c.PostForm("name")
		}
		if !overwrite {
			overwrite = parseCLIQueryBool(c.PostForm("overwrite"))
		}
		if clientSHA256 == "" {
			clientSHA256 = c.PostForm("sha256")
		}
	}

	res, err := ext.CLIUpload(
		c.Request.Context(),
		rawPath,
		rawDir,
		rawName,
		overwrite,
		clientSHA256,
		fh,
		c.Request.Body,
		c.Request.ContentLength,
	)
	if err != nil {
		respondCLIError(c, err)
		return
	}
	c.JSON(http.StatusOK, serializer.Response{Data: res})
}

// EXTCLIDownload streams a file's content from the user's storage.
func EXTCLIDownload(c *gin.Context) {
	if err := ext.CLIDownload(c, c.Query("path")); err != nil {
		if !c.Writer.Written() {
			respondCLIError(c, err)
		}
		return
	}
}

// EXTCLIRm deletes a target file or directory.
func EXTCLIRm(c *gin.Context) {
	rawPath := c.Query("path")
	permanent := parseCLIQueryBool(c.Query("permanent"))
	if rawPath == "" && c.Request.ContentLength > 0 {
		var body struct {
			Path      string `json:"path"`
			Permanent bool   `json:"permanent"`
		}
		if err := c.ShouldBindJSON(&body); err == nil {
			rawPath = body.Path
			if body.Permanent {
				permanent = true
			}
		}
	}
	res, err := ext.CLIRm(c.Request.Context(), rawPath, permanent)
	if err != nil {
		respondCLIError(c, err)
		return
	}
	c.JSON(http.StatusOK, serializer.Response{Data: res})
}

// EXTCLIShare creates a share link for a file or folder.
func EXTCLIShare(c *gin.Context) {
	var req ext.CLIShareInput
	if err := c.ShouldBindJSON(&req); err != nil {
		respondCLIError(c, serializer.NewError(serializer.CodeParamErr, "Invalid share payload", err))
		return
	}
	res, err := ext.CLIShare(c.Request.Context(), &req)
	if err != nil {
		respondCLIError(c, err)
		return
	}
	c.JSON(http.StatusOK, serializer.Response{Data: res})
}
