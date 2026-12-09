package cli

import (
	"context"
	"fmt"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

const (
	// DefaultWatchInterval is the default filesystem polling interval for `watch`.
	DefaultWatchInterval = 2 * time.Second
	// DefaultWatchDebounce is the default stability window before uploading modified files.
	DefaultWatchDebounce = 400 * time.Millisecond
)

// DefaultWatchIgnores lists the default path/filename patterns skipped by `watch`.
var DefaultWatchIgnores = []string{".git", ".DS_Store", "*.tmp"}

// WatchOptions configures continuous local-to-remote directory polling and debounced sync.
type WatchOptions struct {
	LocalDir        string
	RemoteDir       string
	Interval        time.Duration
	Debounce        time.Duration
	Ignore          []string
	NoDefaultIgnore bool
	DryRun          bool
	SkipInitialSync bool
	OnEvent         func(WatchEvent)
}

// WatchEvent records a single action or diagnostic emitted during `watch`.
type WatchEvent struct {
	Timestamp    time.Time `json:"timestamp"`
	Event        string    `json:"event"` // ready | mkdir | upload | skip | error
	LocalPath    string    `json:"local_path,omitempty"`
	RemotePath   string    `json:"remote_path,omitempty"`
	Size         int64     `json:"size,omitempty"`
	Reason       string    `json:"reason,omitempty"` // initial | created | modified | unchanged
	Deduplicated bool      `json:"deduplicated,omitempty"`
	DryRun       bool      `json:"dry_run,omitempty"`
	Error        string    `json:"error,omitempty"`
}

// WatchReport summarizes all operations performed during a `watch` session.
type WatchReport struct {
	LocalDir    string       `json:"local_dir"`
	RemoteDir   string       `json:"remote_dir"`
	DryRun      bool         `json:"dry_run"`
	IntervalMS  int64        `json:"interval_ms"`
	DebounceMS  int64        `json:"debounce_ms"`
	CreatedDirs int          `json:"created_dirs"`
	Uploaded    int          `json:"uploaded"`
	Skipped     int          `json:"skipped"`
	Errors      int          `json:"errors"`
	Events      []WatchEvent `json:"events"`
}

type watchFileMeta struct {
	size        int64
	modTimeNano int64
}

type watchPendingChange struct {
	meta          watchFileMeta
	absPath       string
	lastChangedAt time.Time
	reason        string
}

// BuildIgnorePatterns merges DefaultWatchIgnores (unless disabled) with user-supplied patterns.
func BuildIgnorePatterns(extra []string, noDefault bool) []string {
	seen := make(map[string]struct{})
	out := make([]string, 0, len(DefaultWatchIgnores)+len(extra))
	add := func(raw string) {
		for _, part := range strings.Split(raw, ",") {
			trimmed := strings.TrimSpace(part)
			trimmed = strings.TrimSuffix(trimmed, "/")
			if trimmed == "" {
				continue
			}
			if _, ok := seen[trimmed]; ok {
				continue
			}
			seen[trimmed] = struct{}{}
			out = append(out, trimmed)
		}
	}
	if !noDefault {
		for _, p := range DefaultWatchIgnores {
			add(p)
		}
	}
	for _, p := range extra {
		add(p)
	}
	return out
}

// ShouldIgnorePath reports whether relSlash (forward-slash separated relative path)
// matches any configured ignore pattern.
func ShouldIgnorePath(relSlash string, patterns []string) bool {
	if relSlash == "" || relSlash == "." || len(patterns) == 0 {
		return false
	}
	cleanRel := strings.TrimPrefix(filepath.ToSlash(relSlash), "./")
	segments := strings.Split(cleanRel, "/")
	base := segments[len(segments)-1]

	for _, pat := range patterns {
		if pat == "" {
			continue
		}
		if strings.Contains(pat, "/") {
			if ok, err := path.Match(pat, cleanRel); err == nil && ok {
				return true
			}
			if cleanRel == pat || strings.HasPrefix(cleanRel, pat+"/") {
				return true
			}
			continue
		}
		if ok, err := path.Match(pat, base); err == nil && ok {
			return true
		}
		for _, seg := range segments {
			if ok, err := path.Match(pat, seg); err == nil && ok {
				return true
			}
		}
	}
	return false
}

// Watch polls opts.LocalDir on opts.Interval, debounces file edits over opts.Debounce,
// and uploads created/modified files to opts.RemoteDir until ctx is canceled.
func Watch(ctx context.Context, client *Client, opts WatchOptions) (*WatchReport, error) {
	if client == nil {
		return nil, fmt.Errorf("cli client is required")
	}
	localRoot := filepath.Clean(opts.LocalDir)
	info, err := os.Stat(localRoot)
	if err != nil {
		return nil, fmt.Errorf("stat local directory %s: %w", localRoot, err)
	}
	if !info.IsDir() {
		return nil, fmt.Errorf("local watch source %s is not a directory", localRoot)
	}

	interval := opts.Interval
	if interval <= 0 {
		interval = DefaultWatchInterval
	}
	debounce := opts.Debounce
	if debounce <= 0 {
		debounce = DefaultWatchDebounce
		if interval < debounce {
			debounce = interval
		}
	}
	patterns := BuildIgnorePatterns(opts.Ignore, opts.NoDefaultIgnore)
	remoteRoot := NormalizeRemotePath(opts.RemoteDir)

	report := &WatchReport{
		LocalDir:   localRoot,
		RemoteDir:  remoteRoot,
		DryRun:     opts.DryRun,
		IntervalMS: interval.Milliseconds(),
		DebounceMS: debounce.Milliseconds(),
		Events:     make([]WatchEvent, 0),
	}

	emit := func(ev WatchEvent) {
		if ev.Timestamp.IsZero() {
			ev.Timestamp = time.Now().UTC()
		}
		ev.DryRun = opts.DryRun
		report.Events = append(report.Events, ev)
		switch ev.Event {
		case "mkdir":
			report.CreatedDirs++
		case "upload":
			report.Uploaded++
		case "skip":
			report.Skipped++
		case "error":
			report.Errors++
		}
		if opts.OnEvent != nil {
			opts.OnEvent(ev)
		}
	}

	knownRemoteDirs := make(map[string]struct{})
	synced := make(map[string]watchFileMeta)
	pending := make(map[string]watchPendingChange)

	// Initial pass against remote state.
	initDirs, initFiles, err := scanWatchSnapshot(localRoot, patterns)
	if err != nil {
		return nil, err
	}

	if !opts.SkipInitialSync {
		remoteDirs := make(map[string]FileEntry)
		remoteFiles := make(map[string]FileEntry)
		remoteRootExists, walkErr := walkRemoteTree(ctx, client, remoteRoot, "", remoteDirs, remoteFiles)
		if walkErr != nil {
			if ctx.Err() != nil {
				return report, nil
			}
			return nil, walkErr
		}
		if remoteRootExists {
			knownRemoteDirs[remoteRoot] = struct{}{}
			for rel := range remoteDirs {
				knownRemoteDirs[JoinRemotePath(remoteRoot, rel)] = struct{}{}
			}
		}

		if !remoteRootExists && remoteRoot != "/" {
			if err := ensureRemoteDir(ctx, client, remoteRoot, opts.DryRun, knownRemoteDirs, emit); err != nil {
				if ctx.Err() != nil {
					return report, nil
				}
				emit(WatchEvent{Event: "error", RemotePath: remoteRoot, Reason: "initial", Error: err.Error()})
			}
		}
		for _, relDir := range initDirs {
			if ctx.Err() != nil {
				return report, nil
			}
			targetDir := JoinRemotePath(remoteRoot, relDir)
			if err := ensureRemoteDir(ctx, client, targetDir, opts.DryRun, knownRemoteDirs, emit); err != nil {
				emit(WatchEvent{Event: "error", RemotePath: targetDir, Reason: "initial", Error: err.Error()})
			}
		}

		sortedInit := sortedMetaKeys(initFiles)
		for _, rel := range sortedInit {
			if ctx.Err() != nil {
				return report, nil
			}
			entry := initFiles[rel]
			remotePath := JoinRemotePath(remoteRoot, rel)
			rf, exists := remoteFiles[rel]
			if exists && rf.Size == entry.meta.size && rf.SHA256 != "" {
				shaHex, shaErr := ComputeFileSHA256(entry.absPath)
				if shaErr == nil && strings.EqualFold(rf.SHA256, shaHex) {
					synced[rel] = entry.meta
					emit(WatchEvent{
						Event:      "skip",
						LocalPath:  entry.absPath,
						RemotePath: remotePath,
						Size:       entry.meta.size,
						Reason:     "unchanged",
					})
					continue
				}
			}

			reason := "initial"
			if exists {
				reason = "modified"
			}
			if opts.DryRun {
				synced[rel] = entry.meta
				emit(WatchEvent{
					Event:      "upload",
					LocalPath:  entry.absPath,
					RemotePath: remotePath,
					Size:       entry.meta.size,
					Reason:     reason,
				})
				continue
			}

			upResp, upErr := client.UploadFile(ctx, entry.absPath, remotePath, true)
			if upErr != nil {
				if ctx.Err() != nil {
					return report, nil
				}
				emit(WatchEvent{
					Event:      "error",
					LocalPath:  entry.absPath,
					RemotePath: remotePath,
					Size:       entry.meta.size,
					Reason:     reason,
					Error:      upErr.Error(),
				})
				continue
			}
			synced[rel] = entry.meta
			emit(WatchEvent{
				Event:        "upload",
				LocalPath:    entry.absPath,
				RemotePath:   remotePath,
				Size:         entry.meta.size,
				Reason:       reason,
				Deduplicated: upResp != nil && upResp.Deduplicated,
			})
		}
	} else {
		for rel, entry := range initFiles {
			synced[rel] = entry.meta
		}
	}

	emit(WatchEvent{
		Event:      "ready",
		LocalPath:  localRoot,
		RemotePath: remoteRoot,
	})

	ticker := time.NewTicker(interval)
	defer ticker.Stop()

	for {
		select {
		case <-ctx.Done():
			return report, nil
		case <-ticker.C:
			if ctx.Err() != nil {
				return report, nil
			}
			dirs, files, scanErr := scanWatchSnapshot(localRoot, patterns)
			if scanErr != nil {
				emit(WatchEvent{Event: "error", LocalPath: localRoot, RemotePath: remoteRoot, Error: scanErr.Error()})
				continue
			}
			now := time.Now()

			// Drop pending entries whose local files were removed before debounce completed.
			for rel := range pending {
				if _, stillExists := files[rel]; !stillExists {
					delete(pending, rel)
				}
			}

			// Track newly created or modified files.
			for rel, cur := range files {
				prevMeta, wasSynced := synced[rel]
				if wasSynced && prevMeta == cur.meta {
					delete(pending, rel)
					continue
				}
				reason := "created"
				if wasSynced {
					reason = "modified"
				}
				if pend, exists := pending[rel]; !exists || pend.meta != cur.meta {
					pending[rel] = watchPendingChange{
						meta:          cur.meta,
						absPath:       cur.absPath,
						lastChangedAt: now,
						reason:        reason,
					}
				}
			}

			// Ensure any newly observed directories exist once files in them are ready (or eagerly).
			_ = dirs

			// Flush changes that have been stable for >= debounce.
			readyKeys := make([]string, 0)
			for rel, pend := range pending {
				if now.Sub(pend.lastChangedAt) >= debounce {
					readyKeys = append(readyKeys, rel)
				}
			}
			sort.Strings(readyKeys)

			for _, rel := range readyKeys {
				if ctx.Err() != nil {
					return report, nil
				}
				pend := pending[rel]
				remotePath := JoinRemotePath(remoteRoot, rel)
				parentRel := path.Dir(rel)
				targetDir := remoteRoot
				if parentRel != "." && parentRel != "" {
					targetDir = JoinRemotePath(remoteRoot, parentRel)
				}
				if err := ensureRemoteDir(ctx, client, targetDir, opts.DryRun, knownRemoteDirs, emit); err != nil {
					if ctx.Err() != nil {
						return report, nil
					}
					emit(WatchEvent{
						Event:      "error",
						LocalPath:  pend.absPath,
						RemotePath: targetDir,
						Reason:     pend.reason,
						Error:      err.Error(),
					})
					pend.lastChangedAt = time.Now()
					pending[rel] = pend
					continue
				}

				if opts.DryRun {
					synced[rel] = pend.meta
					delete(pending, rel)
					emit(WatchEvent{
						Event:      "upload",
						LocalPath:  pend.absPath,
						RemotePath: remotePath,
						Size:       pend.meta.size,
						Reason:     pend.reason,
					})
					continue
				}

				upResp, upErr := client.UploadFile(ctx, pend.absPath, remotePath, true)
				if upErr != nil {
					if ctx.Err() != nil {
						return report, nil
					}
					emit(WatchEvent{
						Event:      "error",
						LocalPath:  pend.absPath,
						RemotePath: remotePath,
						Size:       pend.meta.size,
						Reason:     pend.reason,
						Error:      upErr.Error(),
					})
					pend.lastChangedAt = time.Now()
					pending[rel] = pend
					continue
				}

				synced[rel] = pend.meta
				delete(pending, rel)
				emit(WatchEvent{
					Event:        "upload",
					LocalPath:    pend.absPath,
					RemotePath:   remotePath,
					Size:         pend.meta.size,
					Reason:       pend.reason,
					Deduplicated: upResp != nil && upResp.Deduplicated,
				})
			}
		}
	}
}

type scannedWatchFile struct {
	absPath string
	meta    watchFileMeta
}

func scanWatchSnapshot(localRoot string, patterns []string) ([]string, map[string]scannedWatchFile, error) {
	var dirs []string
	files := make(map[string]scannedWatchFile)
	err := filepath.WalkDir(localRoot, func(p string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if d.Type()&os.ModeSymlink != 0 {
			return nil
		}
		relOS, err := filepath.Rel(localRoot, p)
		if err != nil {
			return err
		}
		if relOS == "." {
			return nil
		}
		relSlash := filepath.ToSlash(relOS)
		if ShouldIgnorePath(relSlash, patterns) {
			if d.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		if d.IsDir() {
			dirs = append(dirs, relSlash)
			return nil
		}
		if !d.Type().IsRegular() {
			return nil
		}
		fi, err := d.Info()
		if err != nil {
			// File may be mid-replace or transiently locked; skip this tick safely.
			return nil
		}
		files[relSlash] = scannedWatchFile{
			absPath: p,
			meta: watchFileMeta{
				size:        fi.Size(),
				modTimeNano: fi.ModTime().UnixNano(),
			},
		}
		return nil
	})
	if err != nil {
		return nil, nil, err
	}
	sort.Strings(dirs)
	return dirs, files, nil
}

func sortedMetaKeys(m map[string]scannedWatchFile) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}

func ensureRemoteDir(
	ctx context.Context,
	client *Client,
	remoteDir string,
	dryRun bool,
	knownDirs map[string]struct{},
	emit func(WatchEvent),
) error {
	norm := NormalizeRemotePath(remoteDir)
	if norm == "/" {
		return nil
	}
	if _, ok := knownDirs[norm]; ok {
		return nil
	}
	if !dryRun {
		if _, err := client.Mkdir(ctx, norm, true); err != nil {
			return err
		}
	}
	knownDirs[norm] = struct{}{}
	emit(WatchEvent{
		Event:      "mkdir",
		RemotePath: norm,
		Reason:     "ensure_dir",
	})
	return nil
}
