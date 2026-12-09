package pat

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"errors"
	"fmt"
	"math/big"
	"net/http"
	"path"
	"strings"
	"time"
)

const (
	// TokenPrefix is the fixed namespace prefix for PageNest fine-grained PATs.
	TokenPrefix = "pn_pat_"
	// VisiblePrefixLen is the random alphanumeric display identifier length after pn_pat_.
	VisiblePrefixLen = 8
	// SecretLen is the high-entropy secret segment length after the underscore.
	SecretLen = 48
	// LastUsedThrottle limits asynchronous last_used_at DB writes per token.
	LastUsedThrottle = 60 * time.Second
	// MaxPathPrefixLen bounds the stored path_prefix length.
	MaxPathPrefixLen = 512
)

const (
	ScopeFilesRead     = "files:read"
	ScopeFilesWrite    = "files:write"
	ScopeFilesDelete   = "files:delete"
	ScopeSharesRead    = "shares:read"
	ScopeSharesWrite   = "shares:write"
	ScopeSpacesRead    = "spaces:read"
	ScopeSpacesWrite   = "spaces:write"
	ScopeSearchRead    = "search:read"
	ScopeRequestsWrite = "requests:write"
)

var (
	ErrMalformedToken   = errors.New("malformed personal access token")
	ErrInvalidScope     = errors.New("invalid or empty token scopes")
	ErrInvalidPath      = errors.New("invalid path prefix")
	ErrForbiddenScope   = errors.New("token lacks required scope")
	ErrOutsidePathScope = errors.New("path is outside token path_prefix boundary")
)

const (
	prefixAlphabet = "0123456789abcdefghijklmnopqrstuvwxyz"
	secretAlphabet = "0123456789abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ"
)

// ScopeDefinition describes a supported fine-grained PAT permission scope.
type ScopeDefinition struct {
	Key         string `json:"key"`
	Group       string `json:"group"`
	Description string `json:"description"`
}

var supportedScopes = []ScopeDefinition{
	{Key: ScopeFilesRead, Group: "files", Description: "List directories, read metadata, and download files"},
	{Key: ScopeFilesWrite, Group: "files", Description: "Create folders, upload files, and overwrite existing files"},
	{Key: ScopeFilesDelete, Group: "files", Description: "Delete files and folders"},
	{Key: ScopeSharesRead, Group: "shares", Description: "Read share delivery settings and share analytics"},
	{Key: ScopeSharesWrite, Group: "shares", Description: "Create and update share links"},
	{Key: ScopeSpacesRead, Group: "spaces", Description: "Browse shared spaces and download shared space files"},
	{Key: ScopeSpacesWrite, Group: "spaces", Description: "Create folders, upload, rename, and delete files in shared spaces"},
	{Key: ScopeSearchRead, Group: "search", Description: "Run full-text and metadata file search"},
	{Key: ScopeRequestsWrite, Group: "requests", Description: "Create and manage file collection requests"},
}

var scopeSet = func() map[string]int {
	m := make(map[string]int, len(supportedScopes))
	for i, s := range supportedScopes {
		m[s.Key] = i
	}
	return m
}()

// SupportedScopes returns a copy of all supported PAT scopes in canonical order.
func SupportedScopes() []ScopeDefinition {
	out := make([]ScopeDefinition, len(supportedScopes))
	copy(out, supportedScopes)
	return out
}

// IsValidScope reports whether scope is one of the allowed PAT scopes.
func IsValidScope(scope string) bool {
	_, ok := scopeSet[scope]
	return ok
}

// NormalizeAndValidateScopes validates, deduplicates, and canonically orders requested scopes.
func NormalizeAndValidateScopes(scopes []string) ([]string, error) {
	if len(scopes) == 0 {
		return nil, ErrInvalidScope
	}
	seen := make(map[string]struct{}, len(scopes))
	for _, raw := range scopes {
		s := strings.TrimSpace(raw)
		if !IsValidScope(s) {
			return nil, fmt.Errorf("%w: %q", ErrInvalidScope, raw)
		}
		seen[s] = struct{}{}
	}
	if len(seen) == 0 {
		return nil, ErrInvalidScope
	}
	out := make([]string, 0, len(seen))
	for _, def := range supportedScopes {
		if _, ok := seen[def.Key]; ok {
			out = append(out, def.Key)
		}
	}
	return out, nil
}

// GeneratedToken holds a newly minted one-time PAT and its storage-safe prefix and SHA-256 hash.
type GeneratedToken struct {
	PlainToken  string
	TokenPrefix string
	TokenHash   string
}

// GenerateToken mints a cryptographically random PAT in the format pn_pat_<8>_<48>.
func GenerateToken() (*GeneratedToken, error) {
	visible, err := randomString(VisiblePrefixLen, prefixAlphabet)
	if err != nil {
		return nil, fmt.Errorf("generate token prefix: %w", err)
	}
	secret, err := randomString(SecretLen, secretAlphabet)
	if err != nil {
		return nil, fmt.Errorf("generate token secret: %w", err)
	}
	prefix := TokenPrefix + visible
	plain := prefix + "_" + secret
	return &GeneratedToken{
		PlainToken:  plain,
		TokenPrefix: prefix,
		TokenHash:   HashToken(plain),
	}, nil
}

func randomString(length int, alphabet string) (string, error) {
	maxIdx := big.NewInt(int64(len(alphabet)))
	buf := make([]byte, length)
	for i := 0; i < length; i++ {
		n, err := rand.Int(rand.Reader, maxIdx)
		if err != nil {
			return "", err
		}
		buf[i] = alphabet[n.Int64()]
	}
	return string(buf), nil
}

// HashToken returns the lowercase SHA-256 hex digest of a raw token.
func HashToken(plainToken string) string {
	sum := sha256.Sum256([]byte(plainToken))
	return hex.EncodeToString(sum[:])
}

// ConstantTimeHashEqual compares two SHA-256 hex digests in constant time.
func ConstantTimeHashEqual(hashA, hashB string) bool {
	if len(hashA) != 64 || len(hashB) != 64 {
		return false
	}
	return subtle.ConstantTimeCompare([]byte(hashA), []byte(hashB)) == 1
}

// ParseTokenPrefix validates token syntax and extracts its non-sensitive display prefix (pn_pat_xxxxxxxx).
func ParseTokenPrefix(plainToken string) (string, bool) {
	if !strings.HasPrefix(plainToken, TokenPrefix) {
		return "", false
	}
	rest := strings.TrimPrefix(plainToken, TokenPrefix)
	parts := strings.Split(rest, "_")
	if len(parts) != 2 {
		return "", false
	}
	visible, secret := parts[0], parts[1]
	if len(visible) != VisiblePrefixLen || len(secret) < 32 || len(secret) > 128 {
		return "", false
	}
	if !isAlnumASCII(visible) || !isAlnumASCII(secret) {
		return "", false
	}
	return TokenPrefix + visible, true
}

func isAlnumASCII(s string) bool {
	for i := 0; i < len(s); i++ {
		c := s[i]
		if !((c >= '0' && c <= '9') || (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z')) {
			return false
		}
	}
	return true
}

// ExtractBearerPAT extracts a pn_pat_... token from an Authorization header if present.
func ExtractBearerPAT(authHeader string) (string, bool) {
	trimmed := strings.TrimSpace(authHeader)
	if len(trimmed) < len("Bearer ")+len(TokenPrefix) {
		return "", false
	}
	if !strings.EqualFold(trimmed[:7], "Bearer ") {
		return "", false
	}
	token := strings.TrimSpace(trimmed[7:])
	if !strings.HasPrefix(token, TokenPrefix) {
		return "", false
	}
	return token, true
}

// HasPATAuthorizationHeader checks whether an HTTP request carries an Authorization: Bearer pn_pat_... header.
func HasPATAuthorizationHeader(req *http.Request) bool {
	if req == nil {
		return false
	}
	_, ok := ExtractBearerPAT(req.Header.Get("Authorization"))
	return ok
}

// NormalizeVirtualPath normalizes a virtual path by turning backslashes into forward slashes,
// collapsing duplicate slashes, and resolving dot segments (`..`, `.`) safely below `/`.
func NormalizeVirtualPath(raw string) (string, error) {
	if strings.ContainsRune(raw, '\x00') {
		return "", ErrInvalidPath
	}
	for i := 0; i < len(raw); i++ {
		if raw[i] < 0x20 || raw[i] == 0x7f {
			return "", ErrInvalidPath
		}
	}
	replaced := strings.ReplaceAll(strings.TrimSpace(raw), "\\", "/")
	if replaced == "" {
		return "/", nil
	}
	cleaned := path.Clean("/" + replaced)
	if !strings.HasPrefix(cleaned, "/") {
		cleaned = "/" + cleaned
	}
	if len(cleaned) > MaxPathPrefixLen {
		return "", fmt.Errorf("%w: exceeds %d characters", ErrInvalidPath, MaxPathPrefixLen)
	}
	return cleaned, nil
}

// NormalizePathPrefix validates and canonicalizes a PAT directory restriction boundary.
func NormalizePathPrefix(raw string) (string, error) {
	return NormalizeVirtualPath(raw)
}

// IsPathAllowed checks whether targetPath stays strictly inside pathPrefix using segment boundaries,
// ensuring /projects/doc never matches /projects/docs.
func IsPathAllowed(targetPath, pathPrefix string) bool {
	normTarget, err := NormalizeVirtualPath(targetPath)
	if err != nil {
		return false
	}
	normPrefix, err := NormalizeVirtualPath(pathPrefix)
	if err != nil {
		return false
	}
	if normPrefix == "/" {
		return true
	}
	return normTarget == normPrefix || strings.HasPrefix(normTarget, normPrefix+"/")
}

// AuthContext carries verified PAT identity, scopes, and directory sandbox constraints in request context.
type AuthContext struct {
	TokenID     int
	Name        string
	TokenPrefix string
	Scopes      map[string]struct{}
	ScopeList   []string
	PathPrefix  string
	ExpiresAt   *time.Time
}

// NewAuthContext builds an AuthContext from validated token fields.
func NewAuthContext(tokenID int, name, tokenPrefix string, scopes []string, pathPrefix string, expiresAt *time.Time) (*AuthContext, error) {
	normPrefix, err := NormalizePathPrefix(pathPrefix)
	if err != nil {
		return nil, err
	}
	scopeMap := make(map[string]struct{}, len(scopes))
	list := make([]string, 0, len(scopes))
	for _, s := range scopes {
		if _, ok := scopeMap[s]; !ok {
			scopeMap[s] = struct{}{}
			list = append(list, s)
		}
	}
	return &AuthContext{
		TokenID:     tokenID,
		Name:        name,
		TokenPrefix: tokenPrefix,
		Scopes:      scopeMap,
		ScopeList:   list,
		PathPrefix:  normPrefix,
		ExpiresAt:   expiresAt,
	}, nil
}

// HasScope reports whether the token carries the required scope.
func (a *AuthContext) HasScope(scope string) bool {
	if a == nil {
		return false
	}
	_, ok := a.Scopes[scope]
	return ok
}

// AllowsPath reports whether targetPath is permitted by the token's path_prefix boundary.
func (a *AuthContext) AllowsPath(targetPath string) bool {
	if a == nil {
		return false
	}
	return IsPathAllowed(targetPath, a.PathPrefix)
}

type authCtxKey struct{}

// WithContext attaches a verified PAT AuthContext to ctx.
func WithContext(ctx context.Context, ac *AuthContext) context.Context {
	if ctx == nil {
		ctx = context.Background()
	}
	return context.WithValue(ctx, authCtxKey{}, ac)
}

// FromContext retrieves a verified PAT AuthContext from ctx, or nil for session/JWT/anonymous requests.
func FromContext(ctx context.Context) *AuthContext {
	if ctx == nil {
		return nil
	}
	ac, _ := ctx.Value(authCtxKey{}).(*AuthContext)
	return ac
}
