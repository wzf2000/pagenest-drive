package oidc

import (
	"context"
	"crypto"
	"crypto/ecdsa"
	"crypto/ed25519"
	"crypto/elliptic"
	"crypto/rsa"
	"crypto/subtle"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"math/big"
	"net/http"
	"strings"
	"time"

	"github.com/golang-jwt/jwt/v5"
)

const maxJWKSBytes = 1 << 20

var allowedIDTokenAlgs = []string{
	"RS256", "RS384", "RS512",
	"PS256", "PS384", "PS512",
	"ES256", "ES384", "ES512",
	"EdDSA",
}

// JWKS represents a JSON Web Key Set document.
type JWKS struct {
	Keys []JWK `json:"keys"`
}

// JWK represents a public JSON Web Key for RSA, EC, or OKP (Ed25519).
type JWK struct {
	Kty string `json:"kty"`
	Use string `json:"use"`
	Kid string `json:"kid"`
	Alg string `json:"alg"`
	N   string `json:"n"`
	E   string `json:"e"`
	Crv string `json:"crv"`
	X   string `json:"x"`
	Y   string `json:"y"`
}

// FetchJWKS downloads and decodes the JWKS from jwksURL using SSRF-protected transport.
func FetchJWKS(ctx context.Context, jwksURL string, opts ClientOptions) (*JWKS, error) {
	if _, err := ValidateOutboundURL(ctx, jwksURL, opts); err != nil {
		return nil, fmt.Errorf("invalid jwks_url: %w", err)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, jwksURL, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Accept", "application/json")
	req.Header.Set("User-Agent", "PageNest-OIDC/1.0")

	resp, err := httpClientForOptions(opts).Do(req)
	if err != nil {
		return nil, fmt.Errorf("fetch jwks: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, fmt.Errorf("jwks endpoint returned HTTP %d", resp.StatusCode)
	}

	body, err := io.ReadAll(io.LimitReader(resp.Body, maxJWKSBytes))
	if err != nil {
		return nil, fmt.Errorf("read jwks: %w", err)
	}

	var set JWKS
	if err := json.Unmarshal(body, &set); err != nil {
		return nil, fmt.Errorf("decode jwks: %w", err)
	}
	if len(set.Keys) == 0 {
		return nil, fmt.Errorf("jwks contains no keys")
	}
	return &set, nil
}

// ParseJWKPublicKey converts an RSA, EC, or Ed25519 JWK into a standard Go public key.
func ParseJWKPublicKey(k JWK) (crypto.PublicKey, error) {
	switch strings.ToUpper(strings.TrimSpace(k.Kty)) {
	case "RSA":
		nBytes, err := base64.RawURLEncoding.DecodeString(k.N)
		if err != nil || len(nBytes) == 0 {
			return nil, fmt.Errorf("invalid RSA JWK modulus")
		}
		eBytes, err := base64.RawURLEncoding.DecodeString(k.E)
		if err != nil || len(eBytes) == 0 {
			return nil, fmt.Errorf("invalid RSA JWK exponent")
		}
		n := new(big.Int).SetBytes(nBytes)
		e := new(big.Int).SetBytes(eBytes)
		if !e.IsInt64() || e.Int64() < 3 || n.Sign() <= 0 {
			return nil, fmt.Errorf("invalid RSA JWK parameters")
		}
		return &rsa.PublicKey{N: n, E: int(e.Int64())}, nil

	case "EC":
		var curve elliptic.Curve
		switch k.Crv {
		case "P-256":
			curve = elliptic.P256()
		case "P-384":
			curve = elliptic.P384()
		case "P-521":
			curve = elliptic.P521()
		default:
			return nil, fmt.Errorf("unsupported EC curve %q", k.Crv)
		}
		xBytes, err := base64.RawURLEncoding.DecodeString(k.X)
		if err != nil || len(xBytes) == 0 {
			return nil, fmt.Errorf("invalid EC JWK x coordinate")
		}
		yBytes, err := base64.RawURLEncoding.DecodeString(k.Y)
		if err != nil || len(yBytes) == 0 {
			return nil, fmt.Errorf("invalid EC JWK y coordinate")
		}
		pk := &ecdsa.PublicKey{
			Curve: curve,
			X:     new(big.Int).SetBytes(xBytes),
			Y:     new(big.Int).SetBytes(yBytes),
		}
		if _, err := pk.ECDH(); err != nil {
			return nil, fmt.Errorf("invalid EC JWK public point: %w", err)
		}
		return pk, nil

	case "OKP":
		if k.Crv != "Ed25519" {
			return nil, fmt.Errorf("unsupported OKP curve %q", k.Crv)
		}
		xBytes, err := base64.RawURLEncoding.DecodeString(k.X)
		if err != nil || len(xBytes) != ed25519.PublicKeySize {
			return nil, fmt.Errorf("invalid Ed25519 JWK key")
		}
		return ed25519.PublicKey(xBytes), nil

	default:
		return nil, fmt.Errorf("unsupported JWK key type %q", k.Kty)
	}
}

func selectJWK(set *JWKS, kid, alg string) (crypto.PublicKey, error) {
	if set == nil || len(set.Keys) == 0 {
		return nil, fmt.Errorf("empty JWKS")
	}
	var fallback *JWK
	var sigCount int
	for i := range set.Keys {
		k := &set.Keys[i]
		if k.Use != "" && !strings.EqualFold(k.Use, "sig") {
			continue
		}
		sigCount++
		if kid != "" && k.Kid == kid {
			if k.Alg != "" && alg != "" && k.Alg != alg {
				return nil, fmt.Errorf("JWK alg mismatch: got %q expected %q", k.Alg, alg)
			}
			return ParseJWKPublicKey(*k)
		}
		if kid == "" && (k.Alg == "" || alg == "" || k.Alg == alg) && fallback == nil {
			fallback = k
		}
	}
	if kid != "" {
		return nil, fmt.Errorf("no matching signing key for kid %q", kid)
	}
	if fallback != nil && sigCount == 1 {
		return ParseJWKPublicKey(*fallback)
	}
	return nil, fmt.Errorf("id_token missing kid and JWKS has %d signing keys", sigCount)
}

// VerifyIDToken validates an OIDC ID Token's signature, issuer, audience, expiry, and nonce.
func VerifyIDToken(
	ctx context.Context,
	rawIDToken string,
	cfg ProviderConfig,
	expectedNonce string,
	opts ClientOptions,
	nowOverride ...time.Time,
) (*UserClaims, error) {
	cfg = ApplyPresetDefaults(cfg)
	jwksURL := cfg.JWKSURL
	if jwksURL == "" && cfg.IssuerURL != "" {
		doc, err := Discover(ctx, cfg.IssuerURL, opts)
		if err != nil {
			return nil, fmt.Errorf("discover jwks for ID token verification: %w", err)
		}
		jwksURL = doc.JWKSURI
	}
	if jwksURL == "" {
		return nil, fmt.Errorf("jwks_url is required to verify id_token")
	}

	jwks, err := FetchJWKS(ctx, jwksURL, opts)
	if err != nil {
		return nil, err
	}

	parserOpts := []jwt.ParserOption{
		jwt.WithValidMethods(allowedIDTokenAlgs),
		jwt.WithExpirationRequired(),
		jwt.WithLeeway(30 * time.Second),
	}
	if cfg.ClientID != "" {
		parserOpts = append(parserOpts, jwt.WithAudience(cfg.ClientID))
	}
	if len(nowOverride) > 0 && !nowOverride[0].IsZero() {
		now := nowOverride[0]
		parserOpts = append(parserOpts, jwt.WithTimeFunc(func() time.Time { return now }))
	}

	claims := jwt.MapClaims{}
	token, err := jwt.ParseWithClaims(rawIDToken, claims, func(tok *jwt.Token) (any, error) {
		kid, _ := tok.Header["kid"].(string)
		alg, _ := tok.Header["alg"].(string)
		return selectJWK(jwks, kid, alg)
	}, parserOpts...)
	if err != nil {
		return nil, fmt.Errorf("verify id_token: %w", err)
	}
	if !token.Valid {
		return nil, fmt.Errorf("id_token is invalid")
	}

	if cfg.IssuerURL != "" {
		iss, _ := claims["iss"].(string)
		if !issuerMatches(cfg.IssuerURL, iss) {
			return nil, fmt.Errorf("id_token issuer mismatch: got %q", iss)
		}
	}

	if expectedNonce != "" {
		nonce, _ := claims["nonce"].(string)
		if len(nonce) == 0 || subtle.ConstantTimeCompare([]byte(nonce), []byte(expectedNonce)) != 1 {
			return nil, fmt.Errorf("id_token nonce mismatch")
		}
	}

	sub, _ := claims["sub"].(string)
	sub = strings.TrimSpace(sub)
	if sub == "" {
		return nil, fmt.Errorf("id_token missing subject (sub)")
	}

	return claimsFromMap(claims, cfg.GroupClaim), nil
}

func issuerMatches(configured, actual string) bool {
	c := strings.TrimRight(strings.TrimSpace(configured), "/")
	c = strings.TrimSuffix(c, "/.well-known/openid-configuration")
	a := strings.TrimRight(strings.TrimSpace(actual), "/")
	return c != "" && c == a
}
