package middleware

import (
	"crypto/subtle"
	"net/http"
	"strings"

	"github.com/wzf2000/pagenest-drive/application/dependency"
	"github.com/wzf2000/pagenest-drive/inventory/types"
	"github.com/wzf2000/pagenest-drive/pkg/filemanager/manager"
	"github.com/wzf2000/pagenest-drive/pkg/hashid"
	"github.com/wzf2000/pagenest-drive/pkg/util"
	"github.com/wzf2000/pagenest-drive/pkg/wopi"
	"github.com/gin-gonic/gin"
)

// WopiWriteAccess validates if write access is obtained.
func WopiWriteAccess() gin.HandlerFunc {
	return func(c *gin.Context) {
		session := c.MustGet(wopi.WopiSessionCtx).(*wopi.SessionCache)
		if session.Action != wopi.ActionEdit {
			c.Status(http.StatusNotFound)
			c.Header(wopi.ServerErrorHeader, "read-only access")
			c.Abort()
			return
		}

		c.Next()
	}
}

func ViewerSessionValidation() gin.HandlerFunc {
	return func(c *gin.Context) {
		dep := dependency.FromContext(c)
		store := dep.KV()
		settings := dep.SettingProvider()

		accessToken := c.Query(wopi.AccessTokenQuery)
		tokenParts := strings.Split(accessToken, ".")
		if len(tokenParts) != 2 || tokenParts[0] == "" || tokenParts[1] == "" {
			c.Status(http.StatusForbidden)
			c.Header(wopi.ServerErrorHeader, "malformed access token")
			c.Abort()
			return
		}

		sessionRaw, exist := store.Get(manager.ViewerSessionCachePrefix + tokenParts[0])
		if !exist {
			c.Status(http.StatusForbidden)
			c.Header(wopi.ServerErrorHeader, "invalid access token")
			c.Abort()
			return
		}

		// The session ID is only a cache lookup key, not an authorization
		// credential. Authenticate the complete owner-issued bearer token before
		// loading its user or file, and reject malformed cached state safely.
		session, ok := sessionRaw.(manager.ViewerSessionCache)
		if !ok || session.ID != tokenParts[0] ||
			subtle.ConstantTimeCompare([]byte(accessToken), []byte(session.Token)) != 1 {
			c.Status(http.StatusForbidden)
			c.Header(wopi.ServerErrorHeader, "invalid access token")
			c.Abort()
			return
		}
		if err := SetUserCtx(c, session.UserID); err != nil {
			c.Status(http.StatusInternalServerError)
			c.Header(wopi.ServerErrorHeader, "user not found")
			c.Abort()
			return
		}

		fileId := hashid.FromContext(c)
		if fileId != session.FileID {
			c.Status(http.StatusForbidden)
			c.Header(wopi.ServerErrorHeader, "invalid file")
			c.Abort()
			return
		}

		// Check if the viewer is still available
		viewers := settings.FileViewers(c)
		var v *types.Viewer
		for _, group := range viewers {
			for _, viewer := range group.Viewers {
				if viewer.ID == session.ViewerID && !viewer.Disabled {
					v = &viewer
					break
				}
			}

			if v != nil {
				break
			}
		}

		if v == nil {
			c.Status(http.StatusInternalServerError)
			c.Header(wopi.ServerErrorHeader, "viewer not found")
			c.Abort()
			return
		}

		util.WithValue(c, manager.ViewerCtx{}, v)
		util.WithValue(c, manager.ViewerSessionCacheCtx{}, &session)
		c.Next()
	}
}
