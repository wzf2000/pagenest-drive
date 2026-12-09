package pat

import (
	"context"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func TestGenerateParseAndConstantTimeHash(t *testing.T) {
	gen, err := GenerateToken()
	require.NoError(t, err)
	require.True(t, strings.HasPrefix(gen.PlainToken, TokenPrefix))
	require.Len(t, gen.TokenPrefix, len(TokenPrefix)+VisiblePrefixLen)
	require.Len(t, gen.TokenHash, 64)
	require.NotEqual(t, gen.PlainToken, gen.TokenHash)

	prefix, ok := ParseTokenPrefix(gen.PlainToken)
	require.True(t, ok)
	require.Equal(t, gen.TokenPrefix, prefix)
	require.True(t, ConstantTimeHashEqual(gen.TokenHash, HashToken(gen.PlainToken)))
	require.False(t, ConstantTimeHashEqual(gen.TokenHash, HashToken(gen.PlainToken+"x")))
	require.False(t, ConstantTimeHashEqual("short", "short"))

	for _, bad := range []string{
		"",
		"not_a_token",
		"pn_pat_short_abcdef",
		"pn_pat_12345678_short",
		"pn_pat_12345678_aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa_extra",
		"pn_pat_1234567!_aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa",
	} {
		_, ok := ParseTokenPrefix(bad)
		require.False(t, ok, "expected malformed token rejection for %q", bad)
	}
}

func TestNormalizePathAndPrefixBoundaryIsolation(t *testing.T) {
	cases := []struct {
		raw      string
		expected string
	}{
		{"", "/"},
		{"/", "/"},
		{"projects/docs", "/projects/docs"},
		{"//projects///docs//", "/projects/docs"},
		{`\projects\docs\sub\`, "/projects/docs/sub"},
		{"/projects/doc/../docs", "/projects/docs"},
		{"/../../etc/passwd", "/etc/passwd"},
	}
	for _, tc := range cases {
		got, err := NormalizeVirtualPath(tc.raw)
		require.NoError(t, err, "raw=%q", tc.raw)
		require.Equal(t, tc.expected, got, "raw=%q", tc.raw)
	}

	_, err := NormalizeVirtualPath("/projects/\x00bad")
	require.Error(t, err)

	// Strict boundary check: /projects/doc must NOT match /projects/docs
	require.True(t, IsPathAllowed("/projects/doc", "/projects/doc"))
	require.True(t, IsPathAllowed("/projects/doc/a.txt", "/projects/doc"))
	require.False(t, IsPathAllowed("/projects/docs", "/projects/doc"))
	require.False(t, IsPathAllowed("/projects/docs/secret.txt", "/projects/doc"))
	require.False(t, IsPathAllowed("/projects/doc/../docs/secret.txt", "/projects/doc"))
	require.False(t, IsPathAllowed("/projects", "/projects/doc"))
	require.True(t, IsPathAllowed("/anything/at/all", "/"))
}

func TestNormalizeAndValidateScopes(t *testing.T) {
	normalized, err := NormalizeAndValidateScopes([]string{"shares:write", "files:read", "files:read"})
	require.NoError(t, err)
	require.Equal(t, []string{ScopeFilesRead, ScopeSharesWrite}, normalized)

	_, err = NormalizeAndValidateScopes(nil)
	require.Error(t, err)
	_, err = NormalizeAndValidateScopes([]string{"admin:all"})
	require.Error(t, err)
}

func TestExtractBearerPAT(t *testing.T) {
	gen, err := GenerateToken()
	require.NoError(t, err)

	req, _ := http.NewRequest(http.MethodGet, "/", nil)
	req.Header.Set("Authorization", "bearer "+gen.PlainToken)
	require.True(t, HasPATAuthorizationHeader(req))
	tok, ok := ExtractBearerPAT(req.Header.Get("Authorization"))
	require.True(t, ok)
	require.Equal(t, gen.PlainToken, tok)

	reqJWT, _ := http.NewRequest(http.MethodGet, "/", nil)
	reqJWT.Header.Set("Authorization", "Bearer eyJhbGciOiJIUzI1NiJ9.foo.bar")
	require.False(t, HasPATAuthorizationHeader(reqJWT))
}

type stubUsageUpdater struct {
	calls atomic.Int32
}

func (s *stubUsageUpdater) TouchLastUsed(_ context.Context, _ int, _ time.Time, _ string) error {
	s.calls.Add(1)
	return nil
}

func TestUsageTrackerThrottlesWithinInterval(t *testing.T) {
	updater := &stubUsageUpdater{}
	tracker := NewUsageTracker(updater, 60*time.Second)
	defer tracker.Shutdown(context.Background())

	t0 := time.Date(2026, 12, 9, 10, 0, 0, 0, time.UTC)
	require.True(t, tracker.Touch(1, nil, "198.51.100.1", t0))
	require.False(t, tracker.Touch(1, nil, "198.51.100.1", t0.Add(30*time.Second)))
	require.True(t, tracker.Touch(1, nil, "198.51.100.2", t0.Add(61*time.Second)))
	require.NoError(t, tracker.Flush(context.Background()))
	require.Equal(t, int32(2), updater.calls.Load())

	existing := t0.Add(61 * time.Second)
	require.False(t, tracker.Touch(2, &existing, "198.51.100.3", existing.Add(10*time.Second)))
}
