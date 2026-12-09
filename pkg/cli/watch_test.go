package cli

import (
	"context"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func TestIgnorePatternsAndDefaults(t *testing.T) {
	patterns := BuildIgnorePatterns([]string{"*.log,dist"}, false)
	require.True(t, ShouldIgnorePath(".git", patterns))
	require.True(t, ShouldIgnorePath(".git/HEAD", patterns))
	require.True(t, ShouldIgnorePath("nested/.DS_Store", patterns))
	require.True(t, ShouldIgnorePath("draft/note.tmp", patterns))
	require.True(t, ShouldIgnorePath("debug.log", patterns))
	require.True(t, ShouldIgnorePath("dist/bundle.js", patterns))

	require.False(t, ShouldIgnorePath("docs/readme.md", patterns))
	require.False(t, ShouldIgnorePath("docs/tmp_notes.md", patterns))

	customOnly := BuildIgnorePatterns([]string{"*.bak"}, true)
	require.False(t, ShouldIgnorePath(".DS_Store", customOnly))
	require.True(t, ShouldIgnorePath("old.bak", customOnly))
}

func TestWatchDebouncedUploadsIgnoresAndDryRun(t *testing.T) {
	const tok = "pn_pat_12345678_secret000000000000000000000000000000000000000000"
	srv := newFakeCLIServer(tok)
	baseURL, httpClient := newPipeHTTPTestServer(t, srv)

	client, err := NewClient(baseURL, tok, httpClient)
	require.NoError(t, err)

	localDir := t.TempDir()
	require.NoError(t, os.MkdirAll(filepath.Join(localDir, ".git"), 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(localDir, ".git", "HEAD"), []byte("ref: refs/heads/main\n"), 0o644))
	require.NoError(t, os.WriteFile(filepath.Join(localDir, ".DS_Store"), []byte("junk"), 0o644))
	require.NoError(t, os.WriteFile(filepath.Join(localDir, "scratch.tmp"), []byte("temp"), 0o644))
	require.NoError(t, os.WriteFile(filepath.Join(localDir, "hello.md"), []byte("# Initial\n"), 0o644))

	// 1. Dry-run watch must preview initial upload without mutating remote server.
	dryCtx, dryCancel := context.WithCancel(context.Background())
	var dryMu sync.Mutex
	dryReady := make(chan struct{})
	go func() {
		<-dryReady
		dryCancel()
	}()
	var dryOnce sync.Once
	dryReport, err := Watch(dryCtx, client, WatchOptions{
		LocalDir:  localDir,
		RemoteDir: "/watch-dry",
		Interval:  15 * time.Millisecond,
		Debounce:  15 * time.Millisecond,
		DryRun:    true,
		OnEvent: func(ev WatchEvent) {
			dryMu.Lock()
			defer dryMu.Unlock()
			if ev.Event == "ready" {
				dryOnce.Do(func() { close(dryReady) })
			}
		},
	})
	require.NoError(t, err)
	require.Equal(t, 1, dryReport.Uploaded)
	srv.mu.Lock()
	_, dryCreatedRemotely := srv.nodes["/watch-dry/hello.md"]
	srv.mu.Unlock()
	require.False(t, dryCreatedRemotely)

	// 2. Live watch: initial sync, ignored files excluded, debounced create + modify.
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	readyCh := make(chan struct{})
	uploadedCh := make(chan string, 16)
	var readyOnce sync.Once

	var wg sync.WaitGroup
	var watchReport *WatchReport
	var watchErr error
	wg.Add(1)
	go func() {
		defer wg.Done()
		watchReport, watchErr = Watch(ctx, client, WatchOptions{
			LocalDir:  localDir,
			RemoteDir: "/notes",
			Interval:  20 * time.Millisecond,
			Debounce:  40 * time.Millisecond,
			Ignore:    []string{"*.bak"},
			OnEvent: func(ev WatchEvent) {
				if ev.Event == "ready" {
					readyOnce.Do(func() { close(readyCh) })
				}
				if ev.Event == "upload" {
					uploadedCh <- ev.RemotePath + ":" + ev.Reason
				}
			},
		})
	}()

	<-readyCh
	// Initial upload of hello.md should arrive.
	first := <-uploadedCh
	require.Equal(t, "/notes/hello.md:initial", first)

	// Write ignored .bak file & nested new markdown file.
	require.NoError(t, os.WriteFile(filepath.Join(localDir, "ignore.bak"), []byte("nope"), 0o644))
	require.NoError(t, os.MkdirAll(filepath.Join(localDir, "sub"), 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(localDir, "sub", "guide.md"), []byte("v1"), 0o644))

	second := <-uploadedCh
	require.Equal(t, "/notes/sub/guide.md:created", second)

	// Rapidly update guide.md twice inside debounce window -> should settle to final v3 content.
	require.NoError(t, os.WriteFile(filepath.Join(localDir, "sub", "guide.md"), []byte("v2-draft"), 0o644))
	time.Sleep(10 * time.Millisecond)
	require.NoError(t, os.WriteFile(filepath.Join(localDir, "sub", "guide.md"), []byte("v3-final-content"), 0o644))

	third := <-uploadedCh
	require.Equal(t, "/notes/sub/guide.md:modified", third)

	cancel()
	wg.Wait()
	require.NoError(t, watchErr)
	require.GreaterOrEqual(t, watchReport.Uploaded, 3)

	srv.mu.Lock()
	defer srv.mu.Unlock()
	require.NotNil(t, srv.nodes["/notes/hello.md"])
	require.Equal(t, "v3-final-content", string(srv.nodes["/notes/sub/guide.md"].content))
	require.Nil(t, srv.nodes["/notes/.git/HEAD"])
	require.Nil(t, srv.nodes["/notes/.DS_Store"])
	require.Nil(t, srv.nodes["/notes/scratch.tmp"])
	require.Nil(t, srv.nodes["/notes/ignore.bak"])
}
