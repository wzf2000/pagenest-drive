package cli

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func TestConfigPrecedenceAnd0600Permissions(t *testing.T) {
	dir := t.TempDir()
	cfgPath := filepath.Join(dir, "nested", "config.json")

	saved, err := SaveConfig(cfgPath, Config{
		URL:   "https://pan.example.com/",
		Token: "pn_pat_cfg12345_secretvalue000000000000000000000000000000",
	})
	require.NoError(t, err)
	require.Equal(t, cfgPath, saved)

	if runtime.GOOS != "windows" {
		st, err := os.Stat(cfgPath)
		require.NoError(t, err)
		require.Equal(t, os.FileMode(0o600), st.Mode().Perm())
	}

	// 1. Config file fallback
	t.Setenv(EnvURL, "")
	t.Setenv(EnvToken, "")
	s, err := ResolveSettings("", "", cfgPath)
	require.NoError(t, err)
	require.Equal(t, "https://pan.example.com", s.URL)
	require.Equal(t, "pn_pat_cfg12345_secretvalue000000000000000000000000000000", s.Token)

	// 2. Env overrides config
	t.Setenv(EnvURL, "https://env.example.com/")
	t.Setenv(EnvToken, "pn_pat_env12345_secretvalue000000000000000000000000000000")
	s, err = ResolveSettings("", "", cfgPath)
	require.NoError(t, err)
	require.Equal(t, "https://env.example.com", s.URL)
	require.Equal(t, "pn_pat_env12345_secretvalue000000000000000000000000000000", s.Token)

	// 3. Flags override env & config
	s, err = ResolveSettings("https://flag.example.com/", "pn_pat_flg12345_secretvalue000000000000000000000000000000", cfgPath)
	require.NoError(t, err)
	require.Equal(t, "https://flag.example.com", s.URL)
	require.Equal(t, "pn_pat_flg12345_secretvalue000000000000000000000000000000", s.Token)

	require.Equal(t, "pn_pat_cfg12345_***", MaskTokenPrefix("pn_pat_cfg12345_secretvalue000000000000000000000000000000"))
}

func TestParseDurationSeconds(t *testing.T) {
	secs, err := ParseDurationSeconds("7d")
	require.NoError(t, err)
	require.Equal(t, 7*86400, secs)

	secs, err = ParseDurationSeconds("1d12h30m")
	require.NoError(t, err)
	require.Equal(t, 86400+12*3600+30*60, secs)

	secs, err = ParseDurationSeconds("3600")
	require.NoError(t, err)
	require.Equal(t, 3600, secs)

	secs, err = ParseDurationSeconds("never")
	require.NoError(t, err)
	require.Equal(t, 0, secs)

	_, err = ParseDurationSeconds("7w")
	require.Error(t, err)
	_, err = ParseDurationSeconds("-5")
	require.Error(t, err)
}

type fakeRemoteNode struct {
	isDir   bool
	content []byte
	sha256  string
	modTime time.Time
}

type fakeCLIServer struct {
	mu      sync.Mutex
	token   string
	nodes   map[string]*fakeRemoteNode
	calls   []string
	shares  []ShareRequest
	searchQ string
}

func newFakeCLIServer(token string) *fakeCLIServer {
	return &fakeCLIServer{
		token: token,
		nodes: map[string]*fakeRemoteNode{
			"/": {isDir: true, modTime: time.Now().UTC()},
		},
	}
}

func (f *fakeCLIServer) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.Header.Get("Authorization") != "Bearer "+f.token {
		w.WriteHeader(http.StatusUnauthorized)
		_ = json.NewEncoder(w).Encode(map[string]any{"code": 401, "msg": "Unauthorized"})
		return
	}
	f.mu.Lock()
	f.calls = append(f.calls, r.Method+" "+r.URL.Path)
	f.mu.Unlock()

	switch r.URL.Path {
	case "/api/ext/v1/cli/whoami":
		_ = json.NewEncoder(w).Encode(map[string]any{
			"code": 0,
			"data": WhoAmIResponse{
				User:     WhoAmIUser{ID: "u1", Email: "dev@example.test", Nick: "Dev", Group: "members"},
				AuthType: "pat",
				Token:    &WhoAmIToken{ID: "t1", Name: "cli", TokenPrefix: "pn_pat_12345678", Scopes: []string{"files:read", "files:write"}, PathPrefix: "/"},
				Storage:  WhoAmIStorage{Used: 100, Total: 1000, Free: 900},
			},
		})
	case "/api/ext/v1/cli/ls":
		p := NormalizeRemotePath(r.URL.Query().Get("path"))
		f.mu.Lock()
		defer f.mu.Unlock()
		node, ok := f.nodes[p]
		if !ok {
			w.WriteHeader(http.StatusNotFound)
			_ = json.NewEncoder(w).Encode(map[string]any{"code": 404, "msg": "Path not found"})
			return
		}
		if !node.isDir {
			_ = json.NewEncoder(w).Encode(map[string]any{
				"code": 0,
				"data": ListResponse{
					Path:  p,
					IsDir: false,
					Items: []FileEntry{{
						ID:        "f",
						Name:      filepath.Base(p),
						Path:      p,
						Type:      "file",
						Size:      int64(len(node.content)),
						SHA256:    node.sha256,
						UpdatedAt: node.modTime,
					}},
					TotalItems: 1,
				},
			})
			return
		}
		var items []FileEntry
		prefix := p
		if prefix != "/" {
			prefix += "/"
		}
		for np, n := range f.nodes {
			if np == p || !hasDirectChild(p, np) {
				continue
			}
			t := "file"
			if n.isDir {
				t = "folder"
			}
			items = append(items, FileEntry{
				ID:        np,
				Name:      filepath.Base(np),
				Path:      np,
				Type:      t,
				Size:      int64(len(n.content)),
				SHA256:    n.sha256,
				UpdatedAt: n.modTime,
			})
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"code": 0,
			"data": ListResponse{Path: p, IsDir: true, Items: items, TotalItems: len(items)},
		})
	case "/api/ext/v1/cli/mkdir":
		var req struct {
			Path string `json:"path"`
		}
		_ = json.NewDecoder(r.Body).Decode(&req)
		p := NormalizeRemotePath(req.Path)
		f.mu.Lock()
		ensureRemoteDirsLocked(f.nodes, p)
		f.mu.Unlock()
		_ = json.NewEncoder(w).Encode(map[string]any{
			"code": 0,
			"data": FileEntry{ID: p, Name: filepath.Base(p), Path: p, Type: "folder", UpdatedAt: time.Now().UTC()},
		})
	case "/api/ext/v1/cli/upload":
		p := NormalizeRemotePath(r.URL.Query().Get("path"))
		overwrite := r.URL.Query().Get("overwrite") == "true"
		body, _ := io.ReadAll(r.Body)
		sum := sha256.Sum256(body)
		sumHex := hex.EncodeToString(sum[:])

		f.mu.Lock()
		defer f.mu.Unlock()
		if existing, ok := f.nodes[p]; ok && !overwrite {
			w.WriteHeader(http.StatusConflict)
			_ = json.NewEncoder(w).Encode(map[string]any{"code": 40004, "msg": "Object existed"})
			_ = existing
			return
		}
		ensureRemoteDirsLocked(f.nodes, filepath.ToSlash(filepath.Dir(p)))
		f.nodes[p] = &fakeRemoteNode{isDir: false, content: body, sha256: sumHex, modTime: time.Now().UTC()}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"code": 0,
			"data": UploadResponse{
				File: FileEntry{ID: p, Name: filepath.Base(p), Path: p, Type: "file", Size: int64(len(body)), SHA256: sumHex, UpdatedAt: time.Now().UTC()},
			},
		})
	case "/api/ext/v1/cli/download":
		p := NormalizeRemotePath(r.URL.Query().Get("path"))
		f.mu.Lock()
		node, ok := f.nodes[p]
		f.mu.Unlock()
		if !ok || node.isDir {
			w.WriteHeader(http.StatusNotFound)
			_ = json.NewEncoder(w).Encode(map[string]any{"code": 404, "msg": "Not found"})
			return
		}
		_, _ = w.Write(node.content)
	case "/api/ext/v1/cli/rm":
		p := NormalizeRemotePath(r.URL.Query().Get("path"))
		f.mu.Lock()
		_, ok := f.nodes[p]
		if ok {
			for k := range f.nodes {
				if k == p || len(k) > len(p) && k[:len(p)+1] == p+"/" {
					delete(f.nodes, k)
				}
			}
		}
		f.mu.Unlock()
		if !ok {
			w.WriteHeader(http.StatusNotFound)
			_ = json.NewEncoder(w).Encode(map[string]any{"code": 404, "msg": "Not found"})
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"code": 0, "data": RmResponse{Deleted: true, Path: p}})
	case "/api/ext/v1/cli/share":
		var req ShareRequest
		_ = json.NewDecoder(r.Body).Decode(&req)
		f.mu.Lock()
		f.shares = append(f.shares, req)
		f.mu.Unlock()
		_ = json.NewEncoder(w).Encode(map[string]any{
			"code": 0,
			"data": ShareResponse{
				ID:               "sh1",
				URL:              "https://pan.example.com/s/sh1",
				Path:             req.Path,
				IsPrivate:        req.Password != "",
				DeliveryMode:     req.DeliveryMode,
				BurnAfterReading: req.BurnAfterReading,
			},
		})
	case "/api/ext/v1/search/fulltext":
		f.mu.Lock()
		f.searchQ = r.URL.RawQuery
		f.mu.Unlock()
		_ = json.NewEncoder(w).Encode(map[string]any{
			"code": 0,
			"data": SearchResponse{
				Items:    []SearchItem{{ID: "f1", Name: "guide.md", Size: 42, VirtualPath: "/docs/guide.md", Ext: "md", SnippetText: "PageNest CLI guide", MatchIn: "content"}},
				Total:    1,
				Page:     1,
				PageSize: 20,
				Provider: "sqlite-fts5",
			},
		})
	default:
		w.WriteHeader(http.StatusNotFound)
	}
}

func hasDirectChild(parent, candidate string) bool {
	if parent == "/" {
		return len(candidate) > 1 && !bytes.Contains([]byte(candidate[1:]), []byte("/"))
	}
	if len(candidate) <= len(parent)+1 || candidate[:len(parent)+1] != parent+"/" {
		return false
	}
	rest := candidate[len(parent)+1:]
	return !bytes.Contains([]byte(rest), []byte("/"))
}

func ensureRemoteDirsLocked(nodes map[string]*fakeRemoteNode, dir string) {
	norm := NormalizeRemotePath(dir)
	if norm == "/" {
		return
	}
	cur := ""
	for _, seg := range bytes.Split([]byte(norm[1:]), []byte("/")) {
		cur += "/" + string(seg)
		if _, ok := nodes[cur]; !ok {
			nodes[cur] = &fakeRemoteNode{isDir: true, modTime: time.Now().UTC()}
		}
	}
}

type pipeListener struct {
	conns  chan net.Conn
	closed chan struct{}
	once   sync.Once
}

func newPipeListener() *pipeListener {
	return &pipeListener{
		conns:  make(chan net.Conn, 16),
		closed: make(chan struct{}),
	}
}

func (l *pipeListener) Accept() (net.Conn, error) {
	select {
	case c := <-l.conns:
		return c, nil
	case <-l.closed:
		return nil, net.ErrClosed
	}
}

func (l *pipeListener) Close() error {
	l.once.Do(func() { close(l.closed) })
	return nil
}

func (l *pipeListener) Addr() net.Addr {
	return &net.TCPAddr{IP: net.IPv4(127, 0, 0, 1), Port: 80}
}

func (l *pipeListener) DialContext(ctx context.Context, _, _ string) (net.Conn, error) {
	select {
	case <-l.closed:
		return nil, net.ErrClosed
	default:
	}
	clientConn, serverConn := net.Pipe()
	select {
	case l.conns <- serverConn:
		return clientConn, nil
	case <-l.closed:
		_ = clientConn.Close()
		_ = serverConn.Close()
		return nil, net.ErrClosed
	case <-ctx.Done():
		_ = clientConn.Close()
		_ = serverConn.Close()
		return nil, ctx.Err()
	}
}

func newPipeHTTPTestServer(t *testing.T, handler http.Handler) (string, *http.Client) {
	t.Helper()
	ln := newPipeListener()
	ts := httptest.NewUnstartedServer(handler)
	ts.Listener = ln
	ts.Start()
	t.Cleanup(ts.Close)
	httpClient := &http.Client{
		Transport: &http.Transport{
			DialContext: ln.DialContext,
		},
	}
	return "http://127.0.0.1:80", httpClient
}

func TestSyncDryRunIncrementalAndDelete(t *testing.T) {
	const tok = "pn_pat_sync1234_secretvalue000000000000000000000000000000"
	srv := newFakeCLIServer(tok)
	baseURL, httpClient := newPipeHTTPTestServer(t, srv)

	client, err := NewClient(baseURL, tok, httpClient)
	require.NoError(t, err)

	localDir := t.TempDir()
	require.NoError(t, os.MkdirAll(filepath.Join(localDir, "sub"), 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(localDir, "a.txt"), []byte("alpha"), 0o644))
	require.NoError(t, os.WriteFile(filepath.Join(localDir, "sub", "b.txt"), []byte("beta"), 0o644))

	ctx := context.Background()

	// 1. Dry-run plans without mutating remote.
	dry, err := Sync(ctx, client, SyncOptions{LocalDir: localDir, RemoteDir: "/sync-target", DryRun: true})
	require.NoError(t, err)
	require.Equal(t, 2, dry.CreatedDirs)
	require.Equal(t, 2, dry.Uploaded)
	require.Empty(t, srv.nodes["/sync-target"])

	// 2. Real sync uploads both files.
	rep1, err := Sync(ctx, client, SyncOptions{LocalDir: localDir, RemoteDir: "/sync-target"})
	require.NoError(t, err)
	require.Equal(t, 2, rep1.Uploaded)
	require.Equal(t, 0, rep1.Skipped)

	// 3. Re-sync unchanged -> skips both files!
	rep2, err := Sync(ctx, client, SyncOptions{LocalDir: localDir, RemoteDir: "/sync-target"})
	require.NoError(t, err)
	require.Equal(t, 0, rep2.Uploaded)
	require.Equal(t, 2, rep2.Skipped)

	// 4. Modify one local file, remove another locally, sync with --delete.
	require.NoError(t, os.WriteFile(filepath.Join(localDir, "a.txt"), []byte("alpha-v2"), 0o644))
	require.NoError(t, os.Remove(filepath.Join(localDir, "sub", "b.txt")))
	require.NoError(t, os.Remove(filepath.Join(localDir, "sub")))

	rep3, err := Sync(ctx, client, SyncOptions{LocalDir: localDir, RemoteDir: "/sync-target", Delete: true})
	require.NoError(t, err)
	require.Equal(t, 1, rep3.Uploaded) // a.txt changed
	require.Equal(t, 0, rep3.Skipped)
	require.GreaterOrEqual(t, rep3.Deleted, 2) // sub/b.txt + sub
	require.Equal(t, "alpha-v2", string(srv.nodes["/sync-target/a.txt"].content))
	require.Nil(t, srv.nodes["/sync-target/sub/b.txt"])
}
