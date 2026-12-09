package oidc

import (
	"context"
	"crypto/ecdsa"
	"crypto/ed25519"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"testing"
	"time"

	"github.com/golang-jwt/jwt/v5"
	"github.com/stretchr/testify/require"
)

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) {
	return f(r)
}

func handlerHTTPClient(h http.Handler) *http.Client {
	return &http.Client{
		Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
			rec := httptest.NewRecorder()
			h.ServeHTTP(rec, r)
			return rec.Result(), nil
		}),
	}
}

func TestGeneratePKCEAndAuthURL(t *testing.T) {
	pkce, err := GeneratePKCE()
	require.NoError(t, err)
	require.Equal(t, "S256", pkce.Method)
	require.GreaterOrEqual(t, len(pkce.Verifier), 43)

	sum := sha256.Sum256([]byte(pkce.Verifier))
	require.Equal(t, base64.RawURLEncoding.EncodeToString(sum[:]), pkce.Challenge)

	authURL, err := BuildAuthURL(ProviderConfig{
		ProviderType: ProviderAuthentik,
		AuthURL:      "https://sso.example.com/authorize",
		ClientID:     "client-123",
	}, "https://drive.example.com/api/ext/v1/auth/oidc/authentik/callback", "state-xyz", "nonce-abc", pkce.Challenge)
	require.NoError(t, err)

	parsed, err := url.Parse(authURL)
	require.NoError(t, err)
	q := parsed.Query()
	require.Equal(t, "code", q.Get("response_type"))
	require.Equal(t, "client-123", q.Get("client_id"))
	require.Equal(t, "state-xyz", q.Get("state"))
	require.Equal(t, "nonce-abc", q.Get("nonce"))
	require.Equal(t, pkce.Challenge, q.Get("code_challenge"))
	require.Equal(t, "S256", q.Get("code_challenge_method"))
	require.Equal(t, "openid profile email", q.Get("scope"))
}

func TestSSRFBlocksPrivateEndpointsUnlessOptedIn(t *testing.T) {
	_, err := Discover(context.Background(), "http://127.0.0.1:9000", ClientOptions{})
	require.Error(t, err)
	require.Contains(t, err.Error(), "SSRF")

	_, err = Discover(context.Background(), "http://169.254.169.254/latest", ClientOptions{})
	require.Error(t, err)
}

func TestDiscoverVerifyRSAECAndEd25519IDTokens(t *testing.T) {
	rsaKey, err := rsa.GenerateKey(rand.Reader, 2048)
	require.NoError(t, err)

	edPub, edPriv, err := ed25519.GenerateKey(rand.Reader)
	require.NoError(t, err)

	ecKey, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	require.NoError(t, err)

	const issuer = "https://sso.example.com/application/o/pagenest"
	mux := http.NewServeMux()
	mux.HandleFunc("/application/o/pagenest/.well-known/openid-configuration", func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(DiscoveryDocument{
			Issuer:                issuer,
			AuthorizationEndpoint: issuer + "/auth",
			TokenEndpoint:         issuer + "/token",
			UserinfoEndpoint:      issuer + "/userinfo",
			JWKSURI:               issuer + "/jwks",
		})
	})
	mux.HandleFunc("/application/o/pagenest/jwks", func(w http.ResponseWriter, r *http.Request) {
		eBytes := make([]byte, 4)
		eVal := rsaKey.PublicKey.E
		idx := len(eBytes)
		for eVal > 0 {
			idx--
			eBytes[idx] = byte(eVal & 0xff)
			eVal >>= 8
		}
		eBytes = eBytes[idx:]
		set := JWKS{
			Keys: []JWK{
				{
					Kty: "RSA",
					Use: "sig",
					Kid: "rsa-1",
					Alg: "RS256",
					N:   base64.RawURLEncoding.EncodeToString(rsaKey.PublicKey.N.Bytes()),
					E:   base64.RawURLEncoding.EncodeToString(eBytes),
				},
				{
					Kty: "OKP",
					Use: "sig",
					Kid: "ed-1",
					Alg: "EdDSA",
					Crv: "Ed25519",
					X:   base64.RawURLEncoding.EncodeToString(edPub),
				},
				{
					Kty: "EC",
					Use: "sig",
					Kid: "ec-1",
					Alg: "ES256",
					Crv: "P-256",
					X:   base64.RawURLEncoding.EncodeToString(ecKey.PublicKey.X.Bytes()),
					Y:   base64.RawURLEncoding.EncodeToString(ecKey.PublicKey.Y.Bytes()),
				},
			},
		}
		_ = json.NewEncoder(w).Encode(set)
	})

	opts := ClientOptions{HTTPClient: handlerHTTPClient(mux)}
	doc, err := Discover(context.Background(), issuer, opts)
	require.NoError(t, err)
	require.Equal(t, issuer+"/token", doc.TokenEndpoint)

	cfg := ProviderConfig{
		ProviderType: ProviderKeycloak,
		IssuerURL:    issuer,
		JWKSURL:      doc.JWKSURI,
		ClientID:     "pagenest-web",
		GroupClaim:   "roles",
	}

	now := time.Now().UTC()
	signToken := func(kid string, method jwt.SigningMethod, key any, nonce string, exp time.Time) string {
		tok := jwt.NewWithClaims(method, jwt.MapClaims{
			"iss":            issuer,
			"aud":            "pagenest-web",
			"sub":            "user-sub-42",
			"email":          "alice@example.test",
			"email_verified": true,
			"name":           "Alice",
			"nonce":          nonce,
			"roles":          []string{"admins", "dev"},
			"iat":            now.Unix(),
			"exp":            exp.Unix(),
		})
		tok.Header["kid"] = kid
		signed, signErr := tok.SignedString(key)
		require.NoError(t, signErr)
		return signed
	}

	rsaTok := signToken("rsa-1", jwt.SigningMethodRS256, rsaKey, "expected-nonce", now.Add(5*time.Minute))
	claims, err := VerifyIDToken(context.Background(), rsaTok, cfg, "expected-nonce", opts, now)
	require.NoError(t, err)
	require.Equal(t, "user-sub-42", claims.Subject)
	require.Equal(t, "alice@example.test", claims.Email)
	require.Equal(t, []string{"admins", "dev"}, claims.Groups)

	edTok := signToken("ed-1", jwt.SigningMethodEdDSA, edPriv, "expected-nonce", now.Add(5*time.Minute))
	claims, err = VerifyIDToken(context.Background(), edTok, cfg, "expected-nonce", opts, now)
	require.NoError(t, err)
	require.Equal(t, "user-sub-42", claims.Subject)

	ecTok := signToken("ec-1", jwt.SigningMethodES256, ecKey, "expected-nonce", now.Add(5*time.Minute))
	claims, err = VerifyIDToken(context.Background(), ecTok, cfg, "expected-nonce", opts, now)
	require.NoError(t, err)
	require.Equal(t, "user-sub-42", claims.Subject)

	// Nonce mismatch must fail
	_, err = VerifyIDToken(context.Background(), rsaTok, cfg, "wrong-nonce", opts, now)
	require.Error(t, err)
	require.Contains(t, err.Error(), "nonce")

	// Audience mismatch must fail
	wrongAudCfg := cfg
	wrongAudCfg.ClientID = "other-client"
	_, err = VerifyIDToken(context.Background(), rsaTok, wrongAudCfg, "expected-nonce", opts, now)
	require.Error(t, err)

	// Expired token must fail
	expTok := signToken("rsa-1", jwt.SigningMethodRS256, rsaKey, "expected-nonce", now.Add(-5*time.Minute))
	_, err = VerifyIDToken(context.Background(), expTok, cfg, "expected-nonce", opts, now)
	require.Error(t, err)
}

func TestGitHubTokenExchangeAndPrivateEmailFallback(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("/login/oauth/access_token", func(w http.ResponseWriter, r *http.Request) {
		require.NoError(t, r.ParseForm())
		require.Equal(t, "auth-code-1", r.Form.Get("code"))
		require.Equal(t, "verifier-1", r.Form.Get("code_verifier"))
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(TokenResponse{
			AccessToken: "gh-access-tok",
			TokenType:   "bearer",
		})
	})
	mux.HandleFunc("/user", func(w http.ResponseWriter, r *http.Request) {
		require.Equal(t, "Bearer gh-access-tok", r.Header.Get("Authorization"))
		_ = json.NewEncoder(w).Encode(map[string]any{
			"id":         123456,
			"login":      "octocat",
			"name":       "Octo Cat",
			"email":      nil,
			"avatar_url": "https://example.com/avatar.png",
		})
	})
	mux.HandleFunc("/user/emails", func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode([]map[string]any{
			{"email": "unverified@example.test", "primary": false, "verified": false},
			{"email": "octocat@example.com", "primary": true, "verified": true},
		})
	})

	cfg := ProviderConfig{
		ProviderType: ProviderGitHub,
		ClientID:     "gh-id",
		ClientSecret: "gh-secret",
	}
	opts := ClientOptions{HTTPClient: handlerHTTPClient(mux)}

	tok, err := ExchangeCode(context.Background(), cfg, "auth-code-1", "https://drive.example.com/cb", "verifier-1", opts)
	require.NoError(t, err)
	require.Equal(t, "gh-access-tok", tok.AccessToken)

	claims, err := FetchUserInfo(context.Background(), cfg, tok.AccessToken, opts)
	require.NoError(t, err)
	require.Equal(t, "123456", claims.Subject)
	require.Equal(t, "octocat@example.com", claims.Email)
	require.NotNil(t, claims.EmailVerified)
	require.True(t, *claims.EmailVerified)
	require.Equal(t, "Octo Cat", claims.Name)
}
