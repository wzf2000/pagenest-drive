package ai

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"github.com/wzf2000/pagenest-drive/pkg/webhook"
)

func TestClientChatCompletionAndURLResolution(t *testing.T) {
	require.Equal(t, "https://api.example.com/v1/chat/completions", ResolveChatCompletionsURL("https://api.example.com/v1/"))
	require.Equal(t, "https://api.example.com/v1/chat/completions", ResolveChatCompletionsURL("https://api.example.com/v1/chat/completions"))
	require.Equal(t, "https://api.example.com/v1/models", ResolveModelsURL("https://api.example.com/v1/chat/completions"))

	var authHeader string
	var gotModel string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/v1/models":
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte(`{"data":[{"id":"mock-model"}]}`))
		case "/v1/chat/completions":
			authHeader = r.Header.Get("Authorization")
			var payload chatCompletionRequest
			require.NoError(t, json.NewDecoder(r.Body).Decode(&payload))
			gotModel = payload.Model
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"model":"mock-model","choices":[{"message":{"content":"Concise summary."}}]}`))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	cli, err := NewClient(Config{
		BaseURL:             srv.URL + "/v1",
		APIKey:              "sk-test-secret",
		Model:               "mock-model",
		Timeout:             5 * time.Second,
		AllowPrivateNetwork: true,
	})
	require.NoError(t, err)

	connRes, err := cli.TestConnectivity(context.Background())
	require.NoError(t, err)
	require.Equal(t, "mock-model", connRes.Model)

	res, err := cli.ChatCompletion(context.Background(), []ChatMessage{
		{Role: "system", Content: "Be brief."},
		{Role: "user", Content: "Summarize."},
	}, nil)
	require.NoError(t, err)
	require.Equal(t, "Bearer sk-test-secret", authHeader)
	require.Equal(t, "mock-model", gotModel)
	require.Equal(t, "Concise summary.", res.Content)
}

func TestClientBlocksSSRFByDefault(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"choices":[{"message":{"content":"should not reach"}}]}`))
	}))
	defer srv.Close()

	cli, err := NewClient(Config{
		BaseURL:             srv.URL + "/v1",
		APIKey:              "sk-test",
		Model:               "gpt-4o-mini",
		Timeout:             2 * time.Second,
		AllowPrivateNetwork: false,
	})
	require.NoError(t, err)

	_, err = cli.ChatCompletion(context.Background(), []ChatMessage{{Role: "user", Content: "hi"}}, nil)
	require.Error(t, err)
	require.ErrorIs(t, err, webhook.ErrSSRFBlocked)

	cliLocalhost, err := NewClient(Config{
		BaseURL:             "http://localhost:11434/v1",
		Model:               "llama3",
		AllowPrivateNetwork: false,
	})
	require.NoError(t, err)
	_, err = cliLocalhost.ChatCompletion(context.Background(), []ChatMessage{{Role: "user", Content: "hi"}}, nil)
	require.ErrorIs(t, err, webhook.ErrSSRFBlocked)
}

func TestClientTimeoutDoesNotLeakSecrets(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		time.Sleep(200 * time.Millisecond)
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()

	cli, err := NewClient(Config{
		BaseURL:             srv.URL + "/v1",
		APIKey:              "sk-ultra-secret-token",
		Model:               "mock-model",
		Timeout:             50 * time.Millisecond,
		AllowPrivateNetwork: true,
	})
	require.NoError(t, err)

	_, err = cli.ChatCompletion(context.Background(), []ChatMessage{{Role: "user", Content: "hi"}}, nil)
	require.Error(t, err)
	require.NotContains(t, err.Error(), "sk-ultra-secret-token")
}

func TestTruncateContextAndParseSuggestedTags(t *testing.T) {
	src := strings.Repeat("文档内容A", 10)
	trimmed, truncated := TruncateContext(src, 12)
	require.True(t, truncated)
	require.Equal(t, 12, len([]rune(trimmed)))

	_, notTruncated := TruncateContext("short", 100)
	require.False(t, notTruncated)

	tagsJSON := ParseSuggestedTags("```json\n[\"Architecture\", \"Go\", \"architecture\", \"#Search-Index\"]\n```", 6)
	require.Equal(t, []string{"Architecture", "Go", "Search-Index"}, tagsJSON)

	tagsPlain := ParseSuggestedTags("1. Cloud Storage\n2. Notes\n3. Markdown", 2)
	require.Equal(t, []string{"Cloud Storage", "Notes"}, tagsPlain)
}

func TestUserRateLimiterSlidingWindow(t *testing.T) {
	lim := NewUserRateLimiter(2, time.Minute)
	base := time.Unix(1000, 0)
	require.True(t, lim.Allow(7, base))
	require.True(t, lim.Allow(7, base.Add(10*time.Second)))
	require.False(t, lim.Allow(7, base.Add(20*time.Second)))
	// Different user is independent.
	require.True(t, lim.Allow(8, base.Add(20*time.Second)))
	// Window expires.
	require.True(t, lim.Allow(7, base.Add(65*time.Second)))
}
