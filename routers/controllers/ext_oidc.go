package controllers

import (
	"context"
	"fmt"
	"net/http"
	"net/url"
	"strings"

	"github.com/wzf2000/pagenest-drive/application/dependency"
	"github.com/wzf2000/pagenest-drive/pkg/auth/requestinfo"
	"github.com/wzf2000/pagenest-drive/pkg/serializer"
	"github.com/wzf2000/pagenest-drive/service/ext"
	"github.com/gin-gonic/gin"
)

func resolveCallbackSiteBaseURL(c *gin.Context) string {
	if dep := dependency.FromContext(c); dep != nil && dep.SettingProvider() != nil {
		if siteURL := dep.SettingProvider().SiteURL(c.Request.Context()); siteURL != nil && siteURL.Host != "" {
			return strings.TrimRight(siteURL.String(), "/")
		}
	}
	scheme := "http"
	if c.Request.TLS != nil || strings.EqualFold(c.GetHeader("X-Forwarded-Proto"), "https") {
		scheme = "https"
	}
	host := strings.TrimSpace(c.Request.Host)
	if host == "" {
		host = "localhost"
	}
	return scheme + "://" + host
}

func EXTListPublicOIDCProviders(c *gin.Context) {
	res, err := ext.ListEnabledOIDCProviders(c.Request.Context())
	if err != nil {
		c.JSON(http.StatusOK, serializer.Err(c, err))
		return
	}
	c.JSON(http.StatusOK, serializer.Response{Data: res})
}

func EXTStartOIDCLogin(c *gin.Context) {
	slug := c.Param("slug")
	rawRedirect := c.Query("redirect")
	mode := strings.ToLower(strings.TrimSpace(c.Query("mode")))
	siteBase := resolveCallbackSiteBaseURL(c)

	authURL, state, err := ext.StartOIDCLogin(c.Request.Context(), slug, rawRedirect, siteBase)
	if err != nil {
		if mode == "json" {
			c.JSON(http.StatusOK, serializer.Err(c, err))
			return
		}
		c.Redirect(http.StatusFound, "/session/oidc-callback?error="+url.QueryEscape(err.Error()))
		return
	}

	c.Header("Cache-Control", "no-store")
	if mode == "json" {
		c.JSON(http.StatusOK, serializer.Response{Data: gin.H{
			"auth_url": authURL,
			"state":    state,
		}})
		return
	}
	c.Redirect(http.StatusFound, authURL)
}

func EXTOIDCCallback(c *gin.Context) {
	mode := strings.ToLower(strings.TrimSpace(c.Query("mode")))
	if errParam := strings.TrimSpace(c.Query("error")); errParam != "" {
		msg := errParam
		if desc := strings.TrimSpace(c.Query("error_description")); desc != "" {
			msg = errParam + ": " + desc
		}
		if len(msg) > 200 {
			msg = msg[:200]
		}
		if mode == "json" {
			c.JSON(http.StatusOK, serializer.Err(c, serializer.NewError(serializer.CodeCredentialInvalid, msg, nil)))
			return
		}
		c.Redirect(http.StatusFound, "/session/oidc-callback?error="+url.QueryEscape(msg))
		return
	}

	siteBase := resolveCallbackSiteBaseURL(c)
	ctx := c.Request.Context()
	if requestinfo.RequestInfoFromContext(ctx) == nil {
		ctx = context.WithValue(ctx, requestinfo.RequestInfoCtx{}, &requestinfo.RequestInfo{
			Host:      c.Request.Host,
			IP:        c.ClientIP(),
			UserAgent: c.Request.UserAgent(),
		})
	}
	res, err := ext.HandleOIDCCallback(
		ctx,
		c.Param("slug"),
		c.Query("code"),
		c.Query("state"),
		siteBase,
	)
	if err != nil {
		if mode == "json" {
			c.JSON(http.StatusOK, serializer.Err(c, err))
			return
		}
		c.Redirect(http.StatusFound, "/session/oidc-callback?error="+url.QueryEscape(err.Error()))
		return
	}

	c.Header("Cache-Control", "no-store")
	if mode == "json" {
		c.JSON(http.StatusOK, serializer.Response{Data: res.Login})
		return
	}
	target := fmt.Sprintf("/session/oidc-callback?code=%s&redirect=%s",
		url.QueryEscape(res.ExchangeCode),
		url.QueryEscape(res.Redirect),
	)
	c.Redirect(http.StatusFound, target)
}

func EXTExchangeOIDCCode(c *gin.Context) {
	var req ext.OIDCExchangeInput
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusOK, serializer.Err(c, serializer.NewError(serializer.CodeParamErr, "Invalid exchange payload", err)))
		return
	}
	res, err := ext.ExchangeOIDCCode(c.Request.Context(), req.Code)
	if err != nil {
		c.JSON(http.StatusOK, serializer.Err(c, err))
		return
	}
	c.Header("Cache-Control", "no-store")
	c.JSON(http.StatusOK, serializer.Response{Data: res})
}

func EXTAdminListOIDCProviders(c *gin.Context) {
	res, err := ext.ListAdminOIDCProviders(c.Request.Context())
	if err != nil {
		c.JSON(http.StatusOK, serializer.Err(c, err))
		return
	}
	c.JSON(http.StatusOK, serializer.Response{Data: res})
}

func EXTAdminCreateOIDCProvider(c *gin.Context) {
	var req ext.CreateOIDCProviderInput
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusOK, serializer.Err(c, serializer.NewError(serializer.CodeParamErr, "Invalid OIDC provider payload", err)))
		return
	}
	res, err := ext.CreateOIDCProvider(c.Request.Context(), &req)
	if err != nil {
		c.JSON(http.StatusOK, serializer.Err(c, err))
		return
	}
	c.JSON(http.StatusOK, serializer.Response{Data: res})
}

func EXTAdminUpdateOIDCProvider(c *gin.Context) {
	var req ext.UpdateOIDCProviderInput
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusOK, serializer.Err(c, serializer.NewError(serializer.CodeParamErr, "Invalid OIDC provider update payload", err)))
		return
	}
	res, err := ext.UpdateOIDCProvider(c.Request.Context(), c.Param("id"), &req)
	if err != nil {
		c.JSON(http.StatusOK, serializer.Err(c, err))
		return
	}
	c.JSON(http.StatusOK, serializer.Response{Data: res})
}

func EXTAdminDeleteOIDCProvider(c *gin.Context) {
	if err := ext.DeleteOIDCProvider(c.Request.Context(), c.Param("id")); err != nil {
		c.JSON(http.StatusOK, serializer.Err(c, err))
		return
	}
	c.JSON(http.StatusOK, serializer.Response{})
}

func EXTAdminDiscoverOIDC(c *gin.Context) {
	var req ext.DiscoverOIDCInput
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusOK, serializer.Err(c, serializer.NewError(serializer.CodeParamErr, "Invalid issuer URL", err)))
		return
	}
	res, err := ext.DiscoverOIDCProvider(c.Request.Context(), &req)
	if err != nil {
		c.JSON(http.StatusOK, serializer.Err(c, err))
		return
	}
	c.JSON(http.StatusOK, serializer.Response{Data: res})
}
