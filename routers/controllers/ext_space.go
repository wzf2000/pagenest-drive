package controllers

import (
	"net/http"

	"github.com/wzf2000/pagenest-drive/pkg/serializer"
	"github.com/wzf2000/pagenest-drive/service/ext"
	"github.com/gin-gonic/gin"
)

func EXTListSpaces(c *gin.Context) {
	res, err := ext.ListSpaces(c.Request.Context())
	if err != nil {
		c.JSON(http.StatusOK, serializer.Err(c, err))
		return
	}
	c.JSON(http.StatusOK, serializer.Response{Data: res})
}

func EXTCreateSpace(c *gin.Context) {
	var req ext.CreateSpaceInput
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusOK, serializer.Err(c, serializer.NewError(serializer.CodeParamErr, "Invalid space payload", err)))
		return
	}
	res, err := ext.CreateSpace(c.Request.Context(), &req)
	if err != nil {
		c.JSON(http.StatusOK, serializer.Err(c, err))
		return
	}
	c.JSON(http.StatusOK, serializer.Response{Data: res})
}

func EXTGetSpace(c *gin.Context) {
	res, err := ext.GetSpace(c.Request.Context(), c.Param("id"))
	if err != nil {
		c.JSON(http.StatusOK, serializer.Err(c, err))
		return
	}
	c.JSON(http.StatusOK, serializer.Response{Data: res})
}

func EXTUpdateSpace(c *gin.Context) {
	var req ext.UpdateSpaceInput
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusOK, serializer.Err(c, serializer.NewError(serializer.CodeParamErr, "Invalid space update payload", err)))
		return
	}
	res, err := ext.UpdateSpace(c.Request.Context(), c.Param("id"), &req)
	if err != nil {
		c.JSON(http.StatusOK, serializer.Err(c, err))
		return
	}
	c.JSON(http.StatusOK, serializer.Response{Data: res})
}

func EXTDeleteSpace(c *gin.Context) {
	if err := ext.DeleteSpace(c.Request.Context(), c.Param("id")); err != nil {
		c.JSON(http.StatusOK, serializer.Err(c, err))
		return
	}
	c.JSON(http.StatusOK, serializer.Response{})
}

func EXTListSpaceMembers(c *gin.Context) {
	res, err := ext.ListSpaceMembers(c.Request.Context(), c.Param("id"))
	if err != nil {
		c.JSON(http.StatusOK, serializer.Err(c, err))
		return
	}
	c.JSON(http.StatusOK, serializer.Response{Data: res})
}

func EXTAddSpaceMember(c *gin.Context) {
	var req ext.AddSpaceMemberInput
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusOK, serializer.Err(c, serializer.NewError(serializer.CodeParamErr, "Invalid member payload", err)))
		return
	}
	res, err := ext.AddSpaceMember(c.Request.Context(), c.Param("id"), &req)
	if err != nil {
		c.JSON(http.StatusOK, serializer.Err(c, err))
		return
	}
	c.JSON(http.StatusOK, serializer.Response{Data: res})
}

func EXTUpdateSpaceMemberRole(c *gin.Context) {
	var req ext.UpdateSpaceMemberRoleInput
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusOK, serializer.Err(c, serializer.NewError(serializer.CodeParamErr, "Invalid role payload", err)))
		return
	}
	res, err := ext.UpdateSpaceMemberRole(c.Request.Context(), c.Param("id"), c.Param("userId"), &req)
	if err != nil {
		c.JSON(http.StatusOK, serializer.Err(c, err))
		return
	}
	c.JSON(http.StatusOK, serializer.Response{Data: res})
}

func EXTRemoveSpaceMember(c *gin.Context) {
	if err := ext.RemoveSpaceMember(c.Request.Context(), c.Param("id"), c.Param("userId")); err != nil {
		c.JSON(http.StatusOK, serializer.Err(c, err))
		return
	}
	c.JSON(http.StatusOK, serializer.Response{})
}

func EXTListSpaceFiles(c *gin.Context) {
	res, err := ext.ListSpaceFiles(c.Request.Context(), c.Param("id"), c.Query("path"))
	if err != nil {
		c.JSON(http.StatusOK, serializer.Err(c, err))
		return
	}
	c.JSON(http.StatusOK, serializer.Response{Data: res})
}

func EXTCreateSpaceFolder(c *gin.Context) {
	var req ext.CreateSpaceFolderInput
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusOK, serializer.Err(c, serializer.NewError(serializer.CodeParamErr, "Invalid folder payload", err)))
		return
	}
	res, err := ext.CreateSpaceFolder(c.Request.Context(), c.Param("id"), &req)
	if err != nil {
		c.JSON(http.StatusOK, serializer.Err(c, err))
		return
	}
	c.JSON(http.StatusOK, serializer.Response{Data: res})
}

func EXTSpaceUpload(c *gin.Context) {
	fh, err := c.FormFile("file")
	if err != nil {
		c.JSON(http.StatusOK, serializer.Err(c, serializer.NewError(serializer.CodeParamErr, "Uploaded file is required", err)))
		return
	}
	res, err := ext.UploadSpaceFile(c.Request.Context(), c.Param("id"), c.PostForm("path"), fh)
	if err != nil {
		c.JSON(http.StatusOK, serializer.Err(c, err))
		return
	}
	c.JSON(http.StatusOK, serializer.Response{Data: res})
}

func EXTSpaceDownloadFile(c *gin.Context) {
	if err := ext.DownloadSpaceFile(c, c.Param("id"), c.Param("fileId")); err != nil {
		if !c.Writer.Written() {
			c.JSON(http.StatusOK, serializer.Err(c, err))
		}
		return
	}
}

func EXTRenameSpaceFile(c *gin.Context) {
	var req ext.RenameSpaceFileInput
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusOK, serializer.Err(c, serializer.NewError(serializer.CodeParamErr, "Invalid rename payload", err)))
		return
	}
	res, err := ext.RenameSpaceFile(c.Request.Context(), c.Param("id"), c.Param("fileId"), &req)
	if err != nil {
		c.JSON(http.StatusOK, serializer.Err(c, err))
		return
	}
	c.JSON(http.StatusOK, serializer.Response{Data: res})
}

func EXTDeleteSpaceFile(c *gin.Context) {
	if err := ext.DeleteSpaceFile(c.Request.Context(), c.Param("id"), c.Param("fileId")); err != nil {
		c.JSON(http.StatusOK, serializer.Err(c, err))
		return
	}
	c.JSON(http.StatusOK, serializer.Response{})
}
