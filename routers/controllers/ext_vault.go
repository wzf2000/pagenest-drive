package controllers

import (
	"net/http"

	"github.com/gin-gonic/gin"
	"github.com/wzf2000/pagenest-drive/pkg/serializer"
	"github.com/wzf2000/pagenest-drive/service/ext"
)

func EXTGetVault(c *gin.Context) {
	res, err := ext.GetVault(c.Request.Context())
	if err != nil {
		c.JSON(http.StatusOK, serializer.Err(c, err))
		return
	}
	c.JSON(http.StatusOK, serializer.Response{Data: res})
}

func EXTCreateVault(c *gin.Context) {
	var req ext.CreateVaultInput
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusOK, serializer.Err(c, serializer.NewError(serializer.CodeParamErr, "Invalid vault initialization payload", err)))
		return
	}
	res, err := ext.CreateVault(c.Request.Context(), &req)
	if err != nil {
		c.JSON(http.StatusOK, serializer.Err(c, err))
		return
	}
	c.JSON(http.StatusOK, serializer.Response{Data: res})
}

func EXTUpdateVaultKeys(c *gin.Context) {
	var req ext.UpdateVaultKeysInput
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusOK, serializer.Err(c, serializer.NewError(serializer.CodeParamErr, "Invalid vault key update payload", err)))
		return
	}
	res, err := ext.UpdateVaultKeys(c.Request.Context(), &req)
	if err != nil {
		c.JSON(http.StatusOK, serializer.Err(c, err))
		return
	}
	c.JSON(http.StatusOK, serializer.Response{Data: res})
}

func EXTDeleteVault(c *gin.Context) {
	confirmed := c.Query("confirm") == "true" || c.Query("confirm") == "1"
	if !confirmed && c.Request.Body != nil && c.Request.ContentLength != 0 {
		var req ext.DeleteVaultInput
		if err := c.ShouldBindJSON(&req); err != nil {
			c.JSON(http.StatusOK, serializer.Err(c, serializer.NewError(serializer.CodeParamErr, "Invalid vault destruction confirmation", err)))
			return
		}
		confirmed = req.Confirm
	}
	res, err := ext.DeleteVault(c.Request.Context(), confirmed)
	if err != nil {
		c.JSON(http.StatusOK, serializer.Err(c, err))
		return
	}
	c.JSON(http.StatusOK, serializer.Response{Data: res})
}

func EXTListVaultItems(c *gin.Context) {
	res, err := ext.ListVaultItems(c.Request.Context(), c.Query("parent_id"))
	if err != nil {
		c.JSON(http.StatusOK, serializer.Err(c, err))
		return
	}
	c.JSON(http.StatusOK, serializer.Response{Data: res})
}

func EXTCreateVaultFolder(c *gin.Context) {
	var req ext.CreateVaultFolderInput
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusOK, serializer.Err(c, serializer.NewError(serializer.CodeParamErr, "Invalid encrypted folder payload", err)))
		return
	}
	res, err := ext.CreateVaultFolder(c.Request.Context(), &req)
	if err != nil {
		c.JSON(http.StatusOK, serializer.Err(c, err))
		return
	}
	c.JSON(http.StatusOK, serializer.Response{Data: res})
}

func EXTUploadVaultItem(c *gin.Context) {
	fh, err := c.FormFile("file")
	if err != nil {
		c.JSON(http.StatusOK, serializer.Err(c, serializer.NewError(serializer.CodeParamErr, "Encrypted blob file is required", err)))
		return
	}
	res, err := ext.UploadVaultItem(c.Request.Context(), c.PostForm("parent_id"), c.PostForm("encrypted_meta"), fh)
	if err != nil {
		c.JSON(http.StatusOK, serializer.Err(c, err))
		return
	}
	c.JSON(http.StatusOK, serializer.Response{Data: res})
}

func EXTDownloadVaultItemBlob(c *gin.Context) {
	if err := ext.StreamVaultItemBlob(c, c.Param("id")); err != nil {
		if !c.Writer.Written() {
			c.JSON(http.StatusOK, serializer.Err(c, err))
		}
		return
	}
}

func EXTUpdateVaultItem(c *gin.Context) {
	var req ext.UpdateVaultItemInput
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusOK, serializer.Err(c, serializer.NewError(serializer.CodeParamErr, "Invalid vault item update payload", err)))
		return
	}
	res, err := ext.UpdateVaultItem(c.Request.Context(), c.Param("id"), &req)
	if err != nil {
		c.JSON(http.StatusOK, serializer.Err(c, err))
		return
	}
	c.JSON(http.StatusOK, serializer.Response{Data: res})
}

func EXTDeleteVaultItem(c *gin.Context) {
	res, err := ext.DeleteVaultItem(c.Request.Context(), c.Param("id"))
	if err != nil {
		c.JSON(http.StatusOK, serializer.Err(c, err))
		return
	}
	c.JSON(http.StatusOK, serializer.Response{Data: res})
}
