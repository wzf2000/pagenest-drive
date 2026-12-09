package main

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
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/wzf2000/pagenest-drive/pkg/cli"
	"github.com/stretchr/testify/require"
)

type e2eNode struct {
	isDir bool
	body  []byte
	sha   string
}

type e2eServer struct {
	mu     sync.Mutex
	token  string
	nodes  map[string]*e2eNode
	shares []cli.ShareRequest
}

func newE2EServer(token string) *e2eServer {
	return &e2eServer{
		token: token,
		nodes: map[string]*e2eNode{
			"/": {isDir: true},
		},
	}
}

func (s *e2eServer) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.Header.Get("Authorization") != "Bearer "+s.token {
		w.WriteHeader(http.StatusUnauthorized)
		_ = json.NewEncoder(w).Encode(map[string]any{"code": 401, "msg": "unauthorized"})
		return
	}
	switch r.URL.Path {
	case "/api/ext/v1/cli/whoami":
		_ = json.NewEncoder(w).Encode(map[string]any{
			"code": 0,
			"data": cli.WhoAmIResponse{
				User:     cli.WhoAmIUser{ID: "u1", Email: "cli@example.test", Nick: "CLI"},
				AuthType: "pat",
				Token:    &cli.WhoAmIToken{ID: "t1", Name: "dev", TokenPrefix: "pn_pat_test1234", Scopes: []string{"files:read", "files:write", "files:delete", "shares:write", "search:read"}, PathPrefix: "/"},
				Storage:  cli.WhoAmIStorage{Used: 128, Total: 4096, Free: 3968},
			},
		})
	case "/api/ext/v1/cli/mkdir":
		var body struct {
			Path string `json:"path"`
		}
		_ = json.NewDecoder(r.Body).Decode(&body)
		p := cli.NormalizeRemotePath(body.Path)
		s.mu.Lock()
		s.nodes[p] = &e2eNode{isDir: true}
		s.mu.Unlock()
		_ = json.NewEncoder(w).Encode(map[string]any{"code": 0, "data": cli.FileEntry{ID: p, Name: filepath.Base(p), Path: p, Type: "folder"}})
	case "/api/ext/v1/cli/upload":
		p := cli.NormalizeRemotePath(r.URL.Query().Get("path"))
		over := r.URL.Query().Get("overwrite") == "true"
		data, _ := io.ReadAll(r.Body)
		sum := sha256.Sum256(data)
		sumHex := hex.EncodeToString(sum[:])
		s.mu.Lock()
		if _, exists := s.nodes[p]; exists && !over {
			s.mu.Unlock()
			w.WriteHeader(http.StatusConflict)
			_ = json.NewEncoder(w).Encode(map[string]any{"code": 40004, "msg": "exists"})
			return
		}
		s.nodes[p] = &e2eNode{isDir: false, body: data, sha: sumHex}
		s.mu.Unlock()
		_ = json.NewEncoder(w).Encode(map[string]any{
			"code": 0,
			"data": cli.UploadResponse{File: cli.FileEntry{ID: p, Name: filepath.Base(p), Path: p, Type: "file", Size: int64(len(data)), SHA256: sumHex}},
		})
	case "/api/ext/v1/cli/ls":
		p := cli.NormalizeRemotePath(r.URL.Query().Get("path"))
		s.mu.Lock()
		defer s.mu.Unlock()
		node, ok := s.nodes[p]
		if !ok {
			w.WriteHeader(http.StatusNotFound)
			_ = json.NewEncoder(w).Encode(map[string]any{"code": 404, "msg": "not found"})
			return
		}
		if !node.isDir {
			_ = json.NewEncoder(w).Encode(map[string]any{
				"code": 0,
				"data": cli.ListResponse{Path: p, IsDir: false, Items: []cli.FileEntry{{ID: p, Name: filepath.Base(p), Path: p, Type: "file", Size: int64(len(node.body)), SHA256: node.sha}}, TotalItems: 1},
			})
			return
		}
		var items []cli.FileEntry
		prefix := p
		if prefix != "/" {
			prefix += "/"
		}
		for kp, n := range s.nodes {
			if kp == p || !strings.HasPrefix(kp, prefix) {
				continue
			}
			rem := strings.TrimPrefix(kp, prefix)
			if strings.Contains(rem, "/") {
				continue
			}
			typ := "file"
			if n.isDir {
				typ = "folder"
			}
			items = append(items, cli.FileEntry{ID: kp, Name: rem, Path: kp, Type: typ, Size: int64(len(n.body)), SHA256: n.sha})
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"code": 0,
			"data": cli.ListResponse{Path: p, IsDir: true, Items: items, TotalItems: len(items)},
		})
	case "/api/ext/v1/cli/download":
		p := cli.NormalizeRemotePath(r.URL.Query().Get("path"))
		s.mu.Lock()
		node, ok := s.nodes[p]
		s.mu.Unlock()
		if !ok || node.isDir {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		_, _ = w.Write(node.body)
	case "/api/ext/v1/cli/share":
		var req cli.ShareRequest
		_ = json.NewDecoder(r.Body).Decode(&req)
		s.mu.Lock()
		s.shares = append(s.shares, req)
		s.mu.Unlock()
		_ = json.NewEncoder(w).Encode(map[string]any{
			"code": 0,
			"data": cli.ShareResponse{ID: "share1", URL: "https://pan.example.com/s/share1", Path: req.Path, DeliveryMode: req.DeliveryMode, BurnAfterReading: req.BurnAfterReading},
		})
	case "/api/ext/v1/search/fulltext":
		_ = json.NewEncoder(w).Encode(map[string]any{
			"code": 0,
			"data": cli.SearchResponse{
				Items:    []cli.SearchItem{{ID: "f1", Name: "notes.md", Size: 11, VirtualPath: "/docs/notes.md", Ext: "md", SnippetText: "hello world", MatchIn: "content"}},
				Total:    1,
				Page:     1,
				PageSize: 20,
				Provider: "sqlite-fts5",
			},
		})
	case "/api/ext/v1/cli/rm":
		p := cli.NormalizeRemotePath(r.URL.Query().Get("path"))
		s.mu.Lock()
		delete(s.nodes, p)
		s.mu.Unlock()
		_ = json.NewEncoder(w).Encode(map[string]any{"code": 0, "data": cli.RmResponse{Deleted: true, Path: p}})
	}
}

type cliPipeListener struct {
	conns  chan net.Conn
	closed chan struct{}
	once   sync.Once
}

func newCLIPipeListener() *cliPipeListener {
	return &cliPipeListener{
		conns:  make(chan net.Conn, 16),
		closed: make(chan struct{}),
	}
}

func (l *cliPipeListener) Accept() (net.Conn, error) {
	select {
	case c := <-l.conns:
		return c, nil
	case <-l.closed:
		return nil, net.ErrClosed
	}
}

func (l *cliPipeListener) Close() error {
	l.once.Do(func() { close(l.closed) })
	return nil
}

func (l *cliPipeListener) Addr() net.Addr {
	return &net.TCPAddr{IP: net.IPv4(127, 0, 0, 1), Port: 80}
}

func (l *cliPipeListener) DialContext(ctx context.Context, _, _ string) (net.Conn, error) {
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

func TestCLISubcommandsEndToEnd(t *testing.T) {
	const token = "pn_pat_test1234_secret000000000000000000000000000000000000"
	srv := newE2EServer(token)
	ln := newCLIPipeListener()
	ts := httptest.NewUnstartedServer(srv)
	ts.Listener = ln
	ts.Start()
	defer ts.Close()
	httpClient := &http.Client{
		Transport: &http.Transport{DialContext: ln.DialContext},
	}
	baseURL := "http://127.0.0.1:80"

	tmp := t.TempDir()
	cfgPath := filepath.Join(tmp, "config.json")
	t.Setenv(cli.EnvConfigPath, cfgPath)

	execCLI := func(args ...string) (int, string, string) {
		var out, errBuf bytes.Buffer
		code := run(context.Background(), args, &out, &errBuf, httpClient)
		return code, out.String(), errBuf.String()
	}

	// login
	code, out, errOut := execCLI("login", "--url", baseURL, "--token", token)
	require.Equal(t, 0, code, errOut)
	require.Contains(t, out, "pn_pat_test1234_***")

	// whoami --json
	code, out, errOut = execCLI("whoami", "--json")
	require.Equal(t, 0, code, errOut)
	require.Contains(t, out, `"auth_type": "pat"`)

	// mkdir + upload + ls + download
	code, _, errOut = execCLI("mkdir", "/docs")
	require.Equal(t, 0, code, errOut)

	localSrc := filepath.Join(tmp, "notes.md")
	require.NoError(t, os.WriteFile(localSrc, []byte("hello world"), 0o644))

	code, out, errOut = execCLI("upload", localSrc, "/docs", "--json")
	require.Equal(t, 0, code, errOut)
	require.Contains(t, out, `"/docs/notes.md"`)

	code, out, errOut = execCLI("ls", "/docs", "--json")
	require.Equal(t, 0, code, errOut)
	require.Contains(t, out, `"notes.md"`)

	dlPath := filepath.Join(tmp, "downloaded.md")
	code, _, errOut = execCLI("download", "/docs/notes.md", dlPath)
	require.Equal(t, 0, code, errOut)
	dlBytes, err := os.ReadFile(dlPath)
	require.NoError(t, err)
	require.Equal(t, "hello world", string(dlBytes))

	// sync --dry-run and --delete
	syncDir := filepath.Join(tmp, "syncsrc")
	require.NoError(t, os.MkdirAll(syncDir, 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(syncDir, "new.txt"), []byte("synced"), 0o644))

	code, out, errOut = execCLI("sync", syncDir, "/docs", "--dry-run", "--delete", "--json")
	require.Equal(t, 0, code, errOut)
	require.Contains(t, out, `"dry_run": true`)
	require.Contains(t, out, `"uploaded": 1`)
	require.Contains(t, out, `"deleted": 1`)

	code, out, errOut = execCLI("sync", syncDir, "/docs", "--delete", "--json")
	require.Equal(t, 0, code, errOut)
	require.Contains(t, out, `"dry_run": false`)
	require.Contains(t, out, `"uploaded": 1`)
	require.Contains(t, out, `"deleted": 1`)

	// share
	code, out, errOut = execCLI("share", "/docs/new.txt", "--password", "abc123", "--expires", "7d", "--mode", "reading", "--burn", "--json")
	require.Equal(t, 0, code, errOut)
	require.Contains(t, out, "https://pan.example.com/s/share1")
	require.Len(t, srv.shares, 1)
	require.Equal(t, 7*86400, srv.shares[0].ExpiresSeconds)
	require.Equal(t, "reading", srv.shares[0].DeliveryMode)
	require.True(t, srv.shares[0].BurnAfterReading)

	// search
	code, out, errOut = execCLI("search", "hello", "--ext", "md,pdf", "--json")
	require.Equal(t, 0, code, errOut)
	require.Contains(t, out, "notes.md")

	// rm
	code, out, errOut = execCLI("rm", "/docs/new.txt", "--json")
	require.Equal(t, 0, code, errOut)
	require.Contains(t, out, `"deleted": true`)

	// version
	code, out, _ = execCLI("version")
	require.Equal(t, 0, code)
	require.Contains(t, out, "pagenest-cli")
}

func TestCLIWatchSubcommandEndToEnd(t *testing.T) {
	const token = "pn_pat_test1234_secret000000000000000000000000000000000000"
	srv := newE2EServer(token)
	ln := newCLIPipeListener()
	ts := httptest.NewUnstartedServer(srv)
	ts.Listener = ln
	ts.Start()
	defer ts.Close()
	httpClient := &http.Client{
		Transport: &http.Transport{DialContext: ln.DialContext},
	}

	tmp := t.TempDir()
	cfgPath := filepath.Join(tmp, "config.json")
	t.Setenv(cli.EnvConfigPath, cfgPath)
	_, err := cli.SaveConfig(cfgPath, cli.Config{URL: "http://127.0.0.1:80", Token: token})
	require.NoError(t, err)

	watchDir := filepath.Join(tmp, "notes")
	require.NoError(t, os.MkdirAll(filepath.Join(watchDir, ".git"), 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(watchDir, ".git", "config"), []byte("[core]\n"), 0o644))
	require.NoError(t, os.WriteFile(filepath.Join(watchDir, ".DS_Store"), []byte("junk"), 0o644))
	require.NoError(t, os.WriteFile(filepath.Join(watchDir, "draft.tmp"), []byte("tmp"), 0o644))
	require.NoError(t, os.WriteFile(filepath.Join(watchDir, "note.md"), []byte("initial"), 0o644))

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	var out, errBuf bytes.Buffer
	done := make(chan int, 1)
	go func() {
		done <- run(ctx, []string{
			"watch", watchDir, "/watched",
			"--interval", "20ms",
			"--debounce", "25ms",
			"--ignore", "*.log",
			"--json",
		}, &out, &errBuf, httpClient)
	}()

	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		srv.mu.Lock()
		_, hasNote := srv.nodes["/watched/note.md"]
		srv.mu.Unlock()
		if hasNote {
			break
		}
		time.Sleep(15 * time.Millisecond)
	}

	require.NoError(t, os.WriteFile(filepath.Join(watchDir, "ignore.log"), []byte("skip"), 0o644))
	require.NoError(t, os.WriteFile(filepath.Join(watchDir, "added.md"), []byte("live-added"), 0o644))

	deadline = time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		srv.mu.Lock()
		_, hasAdded := srv.nodes["/watched/added.md"]
		srv.mu.Unlock()
		if hasAdded {
			break
		}
		time.Sleep(15 * time.Millisecond)
	}

	cancel()
	code := <-done
	require.Equal(t, 0, code, errBuf.String())
	require.Contains(t, out.String(), `"event":"ready"`)
	require.Contains(t, out.String(), `"event":"summary"`)

	srv.mu.Lock()
	defer srv.mu.Unlock()
	require.Equal(t, "initial", string(srv.nodes["/watched/note.md"].body))
	require.Equal(t, "live-added", string(srv.nodes["/watched/added.md"].body))
	require.Nil(t, srv.nodes["/watched/.git/config"])
	require.Nil(t, srv.nodes["/watched/.DS_Store"])
	require.Nil(t, srv.nodes["/watched/draft.tmp"])
	require.Nil(t, srv.nodes["/watched/ignore.log"])
}
