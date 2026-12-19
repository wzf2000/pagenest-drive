package cli

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

type fakeDiffPullServer struct {
	files map[string]fakeRemoteFile
}

type fakeRemoteFile struct {
	body      []byte
	sha256    string
	updatedAt time.Time
	omitSHA   bool
}

func shaHex(b []byte) string {
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}

func (f *fakeDiffPullServer) handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("/api/ext/v1/cli/ls", func(w http.ResponseWriter, r *http.Request) {
		dir := NormalizeRemotePath(r.URL.Query().Get("path"))
		prefix := dir
		if prefix != "/" {
			prefix += "/"
		}
		folders := map[string]bool{}
		items := make([]FileEntry, 0)
		for p, rf := range f.files {
			if dir != "/" && !strings.HasPrefix(p, prefix) {
				continue
			}
			rest := strings.TrimPrefix(p, prefix)
			if rest == "" || rest == p && dir != "/" {
				continue
			}
			if idx := strings.IndexByte(rest, '/'); idx >= 0 {
				sub := rest[:idx]
				if !folders[sub] {
					folders[sub] = true
					items = append(items, FileEntry{
						Name:      sub,
						Path:      JoinRemotePath(dir, sub),
						Type:      "folder",
						UpdatedAt: rf.updatedAt,
					})
				}
				continue
			}
			sha := rf.sha256
			if rf.omitSHA {
				sha = ""
			}
			items = append(items, FileEntry{
				Name:      rest,
				Path:      p,
				Type:      "file",
				Size:      int64(len(rf.body)),
				SHA256:    sha,
				UpdatedAt: rf.updatedAt,
			})
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"code": 0,
			"data": ListResponse{
				Path:     dir,
				IsDir:    true,
				Items:    items,
				Page:     1,
				PageSize: 500,
			},
		})
	})
	mux.HandleFunc("/api/ext/v1/cli/download", func(w http.ResponseWriter, r *http.Request) {
		p := NormalizeRemotePath(r.URL.Query().Get("path"))
		rf, ok := f.files[p]
		if !ok {
			w.WriteHeader(http.StatusNotFound)
			_ = json.NewEncoder(w).Encode(map[string]any{"code": 404, "msg": "not found"})
			return
		}
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write(rf.body)
	})
	return mux
}

type roundTripFunc func(*http.Request) (*http.Response, error)

func (fn roundTripFunc) RoundTrip(req *http.Request) (*http.Response, error) {
	return fn(req)
}

func newTestClient(t *testing.T, handler http.Handler) *Client {
	t.Helper()
	transport := roundTripFunc(func(req *http.Request) (*http.Response, error) {
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		return rec.Result(), nil
	})
	client, err := NewClient("http://pagenest.local", "pn_pat_test", &http.Client{Transport: transport})
	require.NoError(t, err)
	return client
}

func TestDiffFourCategoriesIgnoreAndMtimeFallback(t *testing.T) {
	now := time.Now().UTC().Truncate(time.Second)
	sameContent := []byte("same-bytes")
	remoteModified := []byte("remote-v2")
	localModified := []byte("local-v1!")
	onlyRemoteContent := []byte("remote-only-data")

	srv := &fakeDiffPullServer{
		files: map[string]fakeRemoteFile{
			"/sync/same.txt":       {body: sameContent, sha256: shaHex(sameContent), updatedAt: now},
			"/sync/mod.txt":        {body: remoteModified, sha256: shaHex(remoteModified), updatedAt: now},
			"/sync/sub/new.md":     {body: onlyRemoteContent, sha256: shaHex(onlyRemoteContent), updatedAt: now},
			"/sync/nometa.txt":     {body: sameContent, omitSHA: true, updatedAt: now},
			"/sync/.DS_Store":      {body: []byte("junk"), sha256: shaHex([]byte("junk")), updatedAt: now},
			"/sync/cache.tmp":      {body: []byte("tmp"), sha256: shaHex([]byte("tmp")), updatedAt: now},
			"/sync/build/out.bin":  {body: []byte("bin"), sha256: shaHex([]byte("bin")), updatedAt: now},
		},
	}
	client := newTestClient(t, srv.handler())

	localDir := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(localDir, "same.txt"), sameContent, 0o644))
	require.NoError(t, os.WriteFile(filepath.Join(localDir, "mod.txt"), localModified, 0o644))
	require.NoError(t, os.WriteFile(filepath.Join(localDir, "local_only.txt"), []byte("local"), 0o644))
	noMetaPath := filepath.Join(localDir, "nometa.txt")
	require.NoError(t, os.WriteFile(noMetaPath, sameContent, 0o644))
	require.NoError(t, os.Chtimes(noMetaPath, now, now))
	require.NoError(t, os.WriteFile(filepath.Join(localDir, "scratch.tmp"), []byte("ignore-me"), 0o644))
	require.NoError(t, os.MkdirAll(filepath.Join(localDir, ".git"), 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(localDir, ".git", "HEAD"), []byte("ref"), 0o644))
	require.NoError(t, os.MkdirAll(filepath.Join(localDir, "build"), 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(localDir, "build", "out.bin"), []byte("ignore-dir"), 0o644))

	report, err := Diff(context.Background(), client, DiffOptions{
		LocalDir:  localDir,
		RemoteDir: "/sync",
		Ignore:    []string{"build"},
	})
	require.NoError(t, err)
	require.Equal(t, 1, report.OnlyLocal)
	require.Equal(t, 1, report.OnlyRemote)
	require.Equal(t, 1, report.Modified)
	require.Equal(t, 2, report.Unchanged)

	byPath := map[string]DiffEntry{}
	for _, e := range report.Entries {
		byPath[e.RelPath] = e
	}
	require.Equal(t, DiffStatusOnlyLocal, byPath["local_only.txt"].Status)
	require.Equal(t, DiffStatusOnlyRemote, byPath["sub/new.md"].Status)
	require.Equal(t, DiffStatusModified, byPath["mod.txt"].Status)
	require.Equal(t, "sha256_diff", byPath["mod.txt"].Reason)
	require.Equal(t, DiffStatusUnchanged, byPath["same.txt"].Status)
	require.Equal(t, "sha256_match", byPath["same.txt"].Reason)
	require.Equal(t, DiffStatusUnchanged, byPath["nometa.txt"].Status)
	require.Equal(t, "size_mtime_match", byPath["nometa.txt"].Reason)
}

func TestPullDryRunSkipUnchangedDeleteAndIgnore(t *testing.T) {
	now := time.Now().UTC().Truncate(time.Second)
	same := []byte("unchanged")
	v2 := []byte("updated-remote-body")
	added := []byte("brand-new-remote")

	srv := &fakeDiffPullServer{
		files: map[string]fakeRemoteFile{
			"/notes/same.md":     {body: same, sha256: shaHex(same), updatedAt: now},
			"/notes/changed.md":  {body: v2, sha256: shaHex(v2), updatedAt: now},
			"/notes/sub/add.md":  {body: added, sha256: shaHex(added), updatedAt: now},
			"/notes/skip.tmp":    {body: []byte("tmp"), sha256: shaHex([]byte("tmp")), updatedAt: now},
		},
	}
	client := newTestClient(t, srv.handler())

	localDir := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(localDir, "same.md"), same, 0o644))
	require.NoError(t, os.WriteFile(filepath.Join(localDir, "changed.md"), []byte("old-local"), 0o644))
	require.NoError(t, os.WriteFile(filepath.Join(localDir, "extra.md"), []byte("stale"), 0o644))
	require.NoError(t, os.MkdirAll(filepath.Join(localDir, "stale_dir"), 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(localDir, "stale_dir", "old.md"), []byte("old"), 0o644))
	require.NoError(t, os.WriteFile(filepath.Join(localDir, "keep.tmp"), []byte("keep-ignored"), 0o644))

	// 1. Dry-run must leave local disk untouched.
	dry, err := Pull(context.Background(), client, PullOptions{
		RemoteDir: "/notes",
		LocalDir:  localDir,
		DryRun:    true,
		Delete:    true,
	})
	require.NoError(t, err)
	require.True(t, dry.DryRun)
	require.Equal(t, 1, dry.CreatedDirs)
	require.Equal(t, 2, dry.Downloaded)
	require.Equal(t, 1, dry.Skipped)
	require.Equal(t, 3, dry.Deleted) // extra.md + stale_dir/old.md + stale_dir
	gotLocal, err := os.ReadFile(filepath.Join(localDir, "changed.md"))
	require.NoError(t, err)
	require.Equal(t, "old-local", string(gotLocal))
	_, err = os.Stat(filepath.Join(localDir, "extra.md"))
	require.NoError(t, err)

	// 2. Real pull with --delete syncs remote changes, skips unchanged, removes extras, preserves ignored files.
	real, err := Pull(context.Background(), client, PullOptions{
		RemoteDir: "/notes",
		LocalDir:  localDir,
		Delete:    true,
	})
	require.NoError(t, err)
	require.Equal(t, 1, real.CreatedDirs)
	require.Equal(t, 2, real.Downloaded)
	require.Equal(t, 1, real.Skipped)
	require.Equal(t, 3, real.Deleted)

	gotChanged, err := os.ReadFile(filepath.Join(localDir, "changed.md"))
	require.NoError(t, err)
	require.Equal(t, string(v2), string(gotChanged))

	gotAdded, err := os.ReadFile(filepath.Join(localDir, "sub", "add.md"))
	require.NoError(t, err)
	require.Equal(t, string(added), string(gotAdded))

	_, err = os.Stat(filepath.Join(localDir, "extra.md"))
	require.True(t, os.IsNotExist(err))
	_, err = os.Stat(filepath.Join(localDir, "stale_dir"))
	require.True(t, os.IsNotExist(err))

	// Ignored local file must remain intact.
	_, err = os.Stat(filepath.Join(localDir, "keep.tmp"))
	require.NoError(t, err)
	_, err = os.Stat(filepath.Join(localDir, "skip.tmp"))
	require.True(t, os.IsNotExist(err))
}

func TestResolveSafeLocalPathDefendsAgainstTraversalAndSymlinks(t *testing.T) {
	base := t.TempDir()
	outside := t.TempDir()

	realBase, err := filepath.EvalSymlinks(base)
	require.NoError(t, err)
	// Valid path passes.
	safe, err := resolveSafeLocalPath(base, "sub/file.txt")
	require.NoError(t, err)
	require.True(t, strings.HasPrefix(safe, filepath.Clean(realBase)+string(filepath.Separator)))

	for _, bad := range []string{
		"",
		".",
		"/etc/passwd",
		"../secret.txt",
		"sub/../../escape.txt",
		`..\escape.txt`,
		"sub/a\x00b.txt",
		"C:/Windows/System32/config",
	} {
		_, err := resolveSafeLocalPath(base, bad)
		require.Error(t, err, "expected unsafe path rejection for %q", bad)
	}

	// Symlink escape rejection.
	linkPath := filepath.Join(base, "escape_link")
	if symErr := os.Symlink(outside, linkPath); symErr == nil {
		_, err := resolveSafeLocalPath(base, "escape_link/evil.txt")
		require.Error(t, err)
	}

	// Pull refuses remote response containing traversal filename without writing anything.
	badClient := newTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{
			"code": 0,
			"data": ListResponse{
				Path:  "/bad",
				IsDir: true,
				Items: []FileEntry{
					{Name: "../escaped.txt", Path: "/bad/../escaped.txt", Type: "file", Size: 4},
				},
			},
		})
	}))
	_, err = Pull(context.Background(), badClient, PullOptions{RemoteDir: "/bad", LocalDir: base})
	require.Error(t, err)
}
