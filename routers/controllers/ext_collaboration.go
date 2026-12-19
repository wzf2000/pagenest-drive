package controllers

import (
	"net/http"
	"strconv"
	"strings"

	"github.com/gin-gonic/gin"
	"github.com/wzf2000/pagenest-drive/pkg/serializer"
	"github.com/wzf2000/pagenest-drive/service/ext"
)

func extErrHTTPStatus(err error) int {
	if appErr, ok := err.(serializer.AppError); ok && appErr.Code == ext.CodeTooManyRequests {
		return http.StatusTooManyRequests
	}
	return http.StatusOK
}

func EXTListFileComments(c *gin.Context) {
	includeResolved := strings.EqualFold(c.DefaultQuery("include_resolved", "true"), "true") || c.Query("include_resolved") == "1"
	page, _ := strconv.Atoi(c.DefaultQuery("page", "1"))
	pageSize, _ := strconv.Atoi(c.DefaultQuery("page_size", "50"))
	res, err := ext.ListFileComments(c.Request.Context(), c.Param("id"), includeResolved, page, pageSize)
	if err != nil {
		c.JSON(extErrHTTPStatus(err), serializer.Err(c, err))
		return
	}
	c.JSON(http.StatusOK, serializer.Response{Data: res})
}

func EXTCreateFileComment(c *gin.Context) {
	var req ext.CreateFileCommentInput
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusOK, serializer.Err(c, serializer.NewError(serializer.CodeParamErr, "Invalid comment payload", err)))
		return
	}
	res, err := ext.CreateFileComment(c.Request.Context(), c.Param("id"), &req)
	if err != nil {
		c.JSON(extErrHTTPStatus(err), serializer.Err(c, err))
		return
	}
	c.JSON(http.StatusOK, serializer.Response{Data: res})
}

func EXTResolveFileComment(c *gin.Context) {
	var req ext.ResolveFileCommentInput
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusOK, serializer.Err(c, serializer.NewError(serializer.CodeParamErr, "Invalid resolve payload", err)))
		return
	}
	res, err := ext.ResolveFileComment(c.Request.Context(), c.Param("id"), c.Param("comment_id"), req.Resolved)
	if err != nil {
		c.JSON(extErrHTTPStatus(err), serializer.Err(c, err))
		return
	}
	c.JSON(http.StatusOK, serializer.Response{Data: res})
}

func EXTDeleteFileComment(c *gin.Context) {
	if err := ext.DeleteFileComment(c.Request.Context(), c.Param("id"), c.Param("comment_id")); err != nil {
		c.JSON(extErrHTTPStatus(err), serializer.Err(c, err))
		return
	}
	c.JSON(http.StatusOK, serializer.Response{})
}

func EXTListSpaceActivities(c *gin.Context) {
	page, _ := strconv.Atoi(c.DefaultQuery("page", "1"))
	pageSize, _ := strconv.Atoi(c.DefaultQuery("page_size", "30"))
	res, err := ext.ListSpaceActivities(c.Request.Context(), c.Param("id"), c.Query("action"), page, pageSize)
	if err != nil {
		c.JSON(extErrHTTPStatus(err), serializer.Err(c, err))
		return
	}
	c.JSON(http.StatusOK, serializer.Response{Data: res})
}

func EXTGetPublicShareReview(c *gin.Context) {
	res, err := ext.GetPublicShareReview(c, c.Param("id"), c.Query("password"), c.Query("guest_token"))
	if err != nil {
		c.JSON(extErrHTTPStatus(err), serializer.Err(c, err))
		return
	}
	c.JSON(http.StatusOK, serializer.Response{Data: res})
}

func EXTCreatePublicShareComment(c *gin.Context) {
	var req ext.CreatePublicShareCommentInput
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusOK, serializer.Err(c, serializer.NewError(serializer.CodeParamErr, "Invalid review comment payload", err)))
		return
	}
	res, err := ext.CreatePublicShareComment(c, c.Param("id"), &req)
	if err != nil {
		c.JSON(extErrHTTPStatus(err), serializer.Err(c, err))
		return
	}
	c.JSON(http.StatusOK, serializer.Response{Data: res})
}

func EXTUpsertPublicSharePick(c *gin.Context) {
	var req ext.PublicSharePickInput
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusOK, serializer.Err(c, serializer.NewError(serializer.CodeParamErr, "Invalid pick payload", err)))
		return
	}
	pick, count, err := ext.UpsertPublicSharePick(c, c.Param("id"), &req)
	if err != nil {
		c.JSON(extErrHTTPStatus(err), serializer.Err(c, err))
		return
	}
	c.JSON(http.StatusOK, serializer.Response{
		Data: gin.H{
			"pick":       pick,
			"pick_count": count,
		},
	})
}

func EXTDeletePublicSharePick(c *gin.Context) {
	fileID := c.Query("file_id")
	password := c.Query("password")
	guestToken := c.Query("guest_token")
	if fileID == "" {
		var body struct {
			FileID     string `json:"file_id"`
			Password   string `json:"password"`
			GuestToken string `json:"guest_token"`
		}
		if err := c.ShouldBindJSON(&body); err == nil {
			fileID = body.FileID
			if password == "" {
				password = body.Password
			}
			if guestToken == "" {
				guestToken = body.GuestToken
			}
		}
	}
	count, err := ext.DeletePublicSharePick(c, c.Param("id"), fileID, password, guestToken)
	if err != nil {
		c.JSON(extErrHTTPStatus(err), serializer.Err(c, err))
		return
	}
	c.JSON(http.StatusOK, serializer.Response{
		Data: gin.H{
			"file_id":    fileID,
			"pick_count": count,
		},
	})
}

func EXTGetSharePicksSummary(c *gin.Context) {
	summary, err := ext.GetSharePicksSummary(c.Request.Context(), c.Param("id"))
	if err != nil {
		c.JSON(extErrHTTPStatus(err), serializer.Err(c, err))
		return
	}
	format := strings.ToLower(strings.TrimSpace(c.Query("format")))
	switch format {
	case "txt", "text":
		c.Header("Content-Disposition", `attachment; filename="share-picks.txt"`)
		c.Header("X-Content-Type-Options", "nosniff")
		c.Data(http.StatusOK, "text/plain; charset=utf-8", []byte(ext.ExportSharePicksText(summary)))
		return
	case "csv":
		data, csvErr := ext.ExportSharePicksCSV(summary)
		if csvErr != nil {
			c.JSON(http.StatusOK, serializer.Err(c, serializer.NewError(serializer.CodeDBError, "Failed to generate CSV", csvErr)))
			return
		}
		c.Header("Content-Disposition", `attachment; filename="share-picks.csv"`)
		c.Header("X-Content-Type-Options", "nosniff")
		c.Data(http.StatusOK, "text/csv; charset=utf-8", data)
		return
	default:
		c.JSON(http.StatusOK, serializer.Response{Data: summary})
	}
}
