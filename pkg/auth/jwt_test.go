package auth

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/golang-jwt/jwt/v5"
	"github.com/stretchr/testify/require"
	"github.com/wzf2000/pagenest-drive/ent"
	"github.com/wzf2000/pagenest-drive/inventory"
	"github.com/wzf2000/pagenest-drive/pkg/cache"
	"github.com/wzf2000/pagenest-drive/pkg/hashid"
	"github.com/wzf2000/pagenest-drive/pkg/logging"
	"github.com/wzf2000/pagenest-drive/pkg/serializer"
	"github.com/wzf2000/pagenest-drive/pkg/setting"
)

type jwtTestSettings struct {
	setting.Provider
}

func (jwtTestSettings) SiteBasic(context.Context) *setting.SiteBasic {
	return &setting.SiteBasic{ID: "site-test-1"}
}

func (jwtTestSettings) TokenAuth(context.Context) *setting.TokenAuth {
	return &setting.TokenAuth{
		AccessTokenTTL:  time.Hour,
		RefreshTokenTTL: 24 * time.Hour,
	}
}

func newTestTokenAuth(t *testing.T) (TokenAuth, hashid.Encoder, cache.Driver, []byte) {
	t.Helper()
	hasher, err := hashid.New("jwt-test-salt")
	require.NoError(t, err)
	logger := logging.NewConsoleLogger(logging.LevelError)
	kv := cache.NewMemoStore("", logger)
	secret := []byte("super-secret-jwt-test-key")
	ta := NewTokenAuth(hasher, jwtTestSettings{}, secret, nil, logger, kv)
	return ta, hasher, kv, secret
}

func TestIssueAndImmediateAccessTokenRevocation(t *testing.T) {
	gin.SetMode(gin.TestMode)
	ctx := context.Background()
	ta, hasher, kv, _ := newTestTokenAuth(t)

	u := &ent.User{ID: 42, Email: "alice@example.com", Password: "hashed-password"}
	tok, err := ta.Issue(ctx, u, nil)
	require.NoError(t, err)
	require.NotEmpty(t, tok.RootTokenID)

	accessClaims, err := ta.Claims(ctx, tok.AccessToken)
	require.NoError(t, err)
	require.NotNil(t, accessClaims.RootTokenID)
	require.Equal(t, tok.RootTokenID, accessClaims.RootTokenID.String())

	refreshClaims, err := ta.Claims(ctx, tok.RefreshToken)
	require.NoError(t, err)
	require.NotNil(t, refreshClaims.RootTokenID)
	require.Equal(t, tok.RootTokenID, refreshClaims.RootTokenID.String())

	// Before revocation: AccessToken is valid and injects UserIDCtx + RootTokenIDCtx.
	w1 := httptest.NewRecorder()
	c1, _ := gin.CreateTestContext(w1)
	c1.Request = httptest.NewRequest(http.MethodGet, "/api/v4/user/me", nil)
	c1.Request.Header.Set(AuthorizationHeader, TokenHeaderPrefix+tok.AccessToken)

	cont, err := ta.VerifyAndRetrieveUser(c1)
	require.NoError(t, err)
	require.False(t, cont)
	require.Equal(t, 42, inventory.UserIDFromContext(c1.Request.Context()))
	require.Equal(t, tok.RootTokenID, RootTokenIDFromContext(c1.Request.Context()))
	_ = hasher

	// Revoke session via KV key -> AccessToken is rejected IMMEDIATELY before TTL expiry.
	require.NoError(t, kv.Set(fmt.Sprintf("%s%s", RevokeTokenPrefix, tok.RootTokenID), true, 3600))

	w2 := httptest.NewRecorder()
	c2, _ := gin.CreateTestContext(w2)
	c2.Request = httptest.NewRequest(http.MethodGet, "/api/v4/user/me", nil)
	c2.Request.Header.Set(AuthorizationHeader, TokenHeaderPrefix+tok.AccessToken)

	_, err = ta.VerifyAndRetrieveUser(c2)
	require.Error(t, err)
	var appErr serializer.AppError
	require.ErrorAs(t, err, &appErr)
	require.Equal(t, serializer.CodeCredentialInvalid, appErr.Code)
}

func TestLegacyAccessTokenWithoutRootTokenIDRemainsCompatible(t *testing.T) {
	gin.SetMode(gin.TestMode)
	ta, hasher, _, secret := newTestTokenAuth(t)

	uidEncoded := hashid.EncodeUserID(hasher, 7)
	now := time.Now()
	legacyAccess, err := jwt.NewWithClaims(jwt.SigningMethodHS256, Claims{
		TokenType: TokenTypeAccess,
		RegisteredClaims: jwt.RegisteredClaims{
			Subject:   uidEncoded,
			NotBefore: jwt.NewNumericDate(now),
			ExpiresAt: jwt.NewNumericDate(now.Add(15 * time.Minute)),
		},
	}).SignedString(secret)
	require.NoError(t, err)

	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Request = httptest.NewRequest(http.MethodGet, "/api/v4/user/me", nil)
	c.Request.Header.Set(AuthorizationHeader, TokenHeaderPrefix+legacyAccess)

	cont, err := ta.VerifyAndRetrieveUser(c)
	require.NoError(t, err)
	require.False(t, cont)
	require.Equal(t, 7, inventory.UserIDFromContext(c.Request.Context()))
	require.Equal(t, "", RootTokenIDFromContext(c.Request.Context()))
}
