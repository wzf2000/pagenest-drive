package middleware

import (
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/wzf2000/pagenest-drive/application/dependency"
	"github.com/wzf2000/pagenest-drive/ent/user"
	"github.com/wzf2000/pagenest-drive/inventory"
	"github.com/wzf2000/pagenest-drive/pkg/pat"
	"github.com/wzf2000/pagenest-drive/pkg/serializer"
	"github.com/wzf2000/pagenest-drive/pkg/util"
	"github.com/gin-gonic/gin"
)

// AuthenticatePATIfPresent authenticates requests carrying `Authorization: Bearer pn_pat_...`
// on routes explicitly opted in to PAT authentication.
func AuthenticatePATIfPresent(dep dependency.Dep) gin.HandlerFunc {
	return func(c *gin.Context) {
		rawToken, ok := pat.ExtractBearerPAT(c.GetHeader("Authorization"))
		if !ok {
			c.Next()
			return
		}

		activeDep := dep
		if ctxDep, exists := c.Request.Context().Value(dependency.DepCtx{}).(dependency.Dep); exists && ctxDep != nil {
			activeDep = ctxDep
		}
		if activeDep == nil {
			abortPATUnauthorized(c, "Authentication service unavailable")
			return
		}

		if _, validSyntax := pat.ParseTokenPrefix(rawToken); !validSyntax {
			abortPATUnauthorized(c, "Invalid personal access token format")
			return
		}

		tokenHash := pat.HashToken(rawToken)
		patClient := activeDep.PATClient()
		row, err := patClient.FindByTokenHash(c.Request.Context(), tokenHash)
		if err != nil || row == nil || !pat.ConstantTimeHashEqual(tokenHash, row.TokenHash) {
			abortPATUnauthorized(c, "Invalid personal access token")
			return
		}

		if row.RevokedAt != nil {
			abortPATUnauthorized(c, "Personal access token has been revoked")
			return
		}

		now := time.Now().UTC()
		if row.ExpiresAt != nil && !row.ExpiresAt.After(now) {
			abortPATUnauthorized(c, "Personal access token has expired")
			return
		}

		owner := row.Edges.User
		if owner == nil || owner.Status != user.StatusActive {
			abortPATUnauthorized(c, "Token owner account is inactive or banned")
			return
		}
		if owner.Edges.Group == nil {
			// Ensure user group is loaded for downstream FileManager/permission checks.
			loadedUser, uErr := activeDep.UserClient().GetActiveByID(c.Request.Context(), owner.ID)
			if uErr != nil || loadedUser == nil || loadedUser.Status != user.StatusActive || loadedUser.Edges.Group == nil {
				abortPATUnauthorized(c, "Token owner account is unavailable")
				return
			}
			owner = loadedUser
		}

		authCtx, err := pat.NewAuthContext(row.ID, row.Name, row.TokenPrefix, row.Scopes, row.PathPrefix, row.ExpiresAt)
		if err != nil {
			abortPATUnauthorized(c, "Personal access token configuration is invalid")
			return
		}

		if tracker := activeDep.PATUsageTracker(); tracker != nil {
			tracker.Touch(row.ID, row.LastUsedAt, c.ClientIP(), now)
		}

		reqCtx := pat.WithContext(c.Request.Context(), authCtx)
		c.Request = c.Request.WithContext(reqCtx)
		util.WithValue(c, inventory.UserIDCtx{}, owner.ID)
		SetUserCtxByUser(c, owner)
		c.Next()
	}
}

// RejectPAT blocks any request carrying a PAT header or PAT auth context from accessing
// sensitive endpoints such as token management or admin routes.
func RejectPAT() gin.HandlerFunc {
	return func(c *gin.Context) {
		if pat.FromContext(c.Request.Context()) != nil || pat.HasPATAuthorizationHeader(c.Request) {
			abortPATForbidden(c, "Personal access tokens are not permitted on this endpoint")
			return
		}
		c.Next()
	}
}

// RejectPATOnPrefixes blocks requests carrying a PAT whenever the URL path matches any prefix.
func RejectPATOnPrefixes(prefixes ...string) gin.HandlerFunc {
	return func(c *gin.Context) {
		if pat.FromContext(c.Request.Context()) != nil || pat.HasPATAuthorizationHeader(c.Request) {
			reqPath := c.Request.URL.Path
			for _, prefix := range prefixes {
				if reqPath == prefix || strings.HasPrefix(reqPath, prefix+"/") {
					abortPATForbidden(c, "Personal access tokens are not permitted on admin endpoints")
					return
				}
			}
		}
		c.Next()
	}
}

// RequirePATScope enforces that if the request authenticated via PAT, it possesses the required scope.
func RequirePATScope(scope string) gin.HandlerFunc {
	return func(c *gin.Context) {
		ac := pat.FromContext(c.Request.Context())
		if ac == nil {
			c.Next()
			return
		}
		if !ac.HasScope(scope) {
			abortPATForbidden(c, fmt.Sprintf("Personal access token lacks required scope %q", scope))
			return
		}
		c.Next()
	}
}

// RequirePATScopeByMethod enforces readScope for safe HTTP methods and writeScope for mutating methods.
func RequirePATScopeByMethod(readScope, writeScope string) gin.HandlerFunc {
	return func(c *gin.Context) {
		ac := pat.FromContext(c.Request.Context())
		if ac == nil {
			c.Next()
			return
		}
		required := writeScope
		switch c.Request.Method {
		case http.MethodGet, http.MethodHead, http.MethodOptions:
			required = readScope
		}
		if !ac.HasScope(required) {
			abortPATForbidden(c, fmt.Sprintf("Personal access token lacks required scope %q", required))
			return
		}
		c.Next()
	}
}

func abortPATUnauthorized(c *gin.Context, msg string) {
	c.JSON(http.StatusUnauthorized, serializer.ErrWithDetails(c, serializer.CodeCheckLogin, msg, nil))
	c.Abort()
}

func abortPATForbidden(c *gin.Context, msg string) {
	c.JSON(http.StatusForbidden, serializer.ErrWithDetails(c, serializer.CodeNoPermissionErr, msg, nil))
	c.Abort()
}
