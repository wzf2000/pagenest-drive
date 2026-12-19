package cli

import (
	"context"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

const (
	DiffStatusOnlyLocal  = "only_local"
	DiffStatusOnlyRemote = "only_remote"
	DiffStatusModified   = "modified"
	DiffStatusUnchanged  = "unchanged"

	modTimeMatchTolerance = 2 * time.Second
)

// DiffOptions configures recursive comparison between a local directory and remote path.
type DiffOptions struct {
	LocalDir        string
	RemoteDir       string
	Ignore          []string
	NoDefaultIgnore bool
}

// DiffEntry describes the comparison status of one relative file path.
type DiffEntry struct {
	RelPath      string    `json:"rel_path"`
	Status       string    `json:"status"` // only_local | only_remote | modified | unchanged
	LocalSize    int64     `json:"local_size,omitempty"`
	RemoteSize   int64     `json:"remote_size,omitempty"`
	LocalSHA256  string    `json:"local_sha256,omitempty"`
	RemoteSHA256 string    `json:"remote_sha256,omitempty"`
	LocalModTime time.Time `json:"local_mod_time,omitempty"`
	RemoteMod    time.Time `json:"remote_mod_time,omitempty"`
	Reason       string    `json:"reason,omitempty"`
}

// DiffReport summarizes differences between a local directory and a remote directory.
type DiffReport struct {
	LocalDir   string      `json:"local_dir"`
	RemoteDir  string      `json:"remote_dir"`
	OnlyLocal  int         `json:"only_local"`
	OnlyRemote int         `json:"only_remote"`
	Modified   int         `json:"modified"`
	Unchanged  int         `json:"unchanged"`
	Entries    []DiffEntry `json:"entries"`
}

// PullOptions configures incremental remote-to-local directory pulling.
type PullOptions struct {
	RemoteDir       string
	LocalDir        string
	DryRun          bool
	Delete          bool
	Ignore          []string
	NoDefaultIgnore bool
}

// PullAction describes one planned or executed pull operation.
type PullAction struct {
	Action     string `json:"action"` // mkdir | download | delete | skip
	RemotePath string `json:"remote_path,omitempty"`
	LocalPath  string `json:"local_path"`
	RelPath    string `json:"rel_path"`
	Size       int64  `json:"size,omitempty"`
	Reason     string `json:"reason,omitempty"`
}

// PullReport summarizes planned or executed incremental pull actions.
type PullReport struct {
	RemoteDir   string       `json:"remote_dir"`
	LocalDir    string       `json:"local_dir"`
	DryRun      bool         `json:"dry_run"`
	Delete      bool         `json:"delete"`
	CreatedDirs int          `json:"created_dirs"`
	Downloaded  int          `json:"downloaded"`
	Skipped     int          `json:"skipped"`
	Deleted     int          `json:"deleted"`
	Bytes       int64        `json:"bytes"`
	Actions     []PullAction `json:"actions"`
}

type diffLocalFile struct {
	absPath string
	size    int64
	modTime time.Time
	sha256  string
}

// resolveSafeLocalPath joins relSlash under localRoot and guarantees the resulting path
// cannot escape localRoot via traversal segments, absolute paths, backslashes, or symlinks.
func resolveSafeLocalPath(localRoot, relSlash string) (string, error) {
	if strings.ContainsRune(relSlash, '\x00') {
		return "", fmt.Errorf("unsafe path contains NUL byte: %q", relSlash)
	}
	normalized := strings.ReplaceAll(relSlash, "\\", "/")
	if normalized == "" || normalized == "." || strings.HasPrefix(normalized, "/") {
		return "", fmt.Errorf("unsafe relative path %q", relSlash)
	}
	// Reject Windows drive-letter style prefixes too.
	if len(normalized) >= 2 && normalized[1] == ':' && ((normalized[0] >= 'a' && normalized[0] <= 'z') || (normalized[0] >= 'A' && normalized[0] <= 'Z')) {
		return "", fmt.Errorf("unsafe relative path %q", relSlash)
	}
	for _, seg := range strings.Split(normalized, "/") {
		if seg == "" || seg == "." || seg == ".." {
			return "", fmt.Errorf("unsafe path segment %q in %q", seg, relSlash)
		}
	}

	absRoot, err := filepath.Abs(filepath.Clean(localRoot))
	if err != nil {
		return "", fmt.Errorf("resolve local root: %w", err)
	}
	if realRoot, evalErr := filepath.EvalSymlinks(absRoot); evalErr == nil {
		absRoot = realRoot
	}

	target := filepath.Join(absRoot, filepath.FromSlash(normalized))
	absTarget, err := filepath.Abs(target)
	if err != nil {
		return "", fmt.Errorf("resolve target path: %w", err)
	}
	relCheck, err := filepath.Rel(absRoot, absTarget)
	if err != nil || relCheck == "." || relCheck == ".." || strings.HasPrefix(relCheck, ".."+string(filepath.Separator)) {
		return "", fmt.Errorf("path %q escapes local directory boundary", relSlash)
	}

	// Ensure no existing ancestor inside absRoot is a symlink pointing outside.
	cur := absTarget
	for cur != absRoot {
		if realCur, evalErr := filepath.EvalSymlinks(cur); evalErr == nil {
			realRel, rErr := filepath.Rel(absRoot, realCur)
			if rErr != nil || realRel == ".." || strings.HasPrefix(realRel, ".."+string(filepath.Separator)) {
				return "", fmt.Errorf("symlink %q escapes local directory boundary", relSlash)
			}
			break
		}
		parent := filepath.Dir(cur)
		if parent == cur {
			break
		}
		cur = parent
	}
	return absTarget, nil
}

func scanLocalDiffTree(localRoot string, patterns []string, needIfMissing bool) ([]string, map[string]diffLocalFile, error) {
	info, err := os.Stat(localRoot)
	if err != nil {
		if needIfMissing && os.IsNotExist(err) {
			return nil, map[string]diffLocalFile{}, nil
		}
		return nil, nil, fmt.Errorf("stat local directory %s: %w", localRoot, err)
	}
	if !info.IsDir() {
		return nil, nil, fmt.Errorf("local path %s is not a directory", localRoot)
	}

	var dirs []string
	files := make(map[string]diffLocalFile)
	err = filepath.WalkDir(localRoot, func(p string, d fs.DirEntry, walkErr error) error {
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
			return err
		}
		shaHex, err := ComputeFileSHA256(p)
		if err != nil {
			return err
		}
		files[relSlash] = diffLocalFile{
			absPath: p,
			size:    fi.Size(),
			modTime: fi.ModTime(),
			sha256:  shaHex,
		}
		return nil
	})
	if err != nil {
		return nil, nil, err
	}
	sort.Strings(dirs)
	return dirs, files, nil
}

func compareLocalAndRemote(lf diffLocalFile, rf FileEntry) (identical bool, reason string) {
	if lf.size != rf.Size {
		return false, "size_diff"
	}
	if rf.SHA256 != "" && lf.sha256 != "" {
		if strings.EqualFold(rf.SHA256, lf.sha256) {
			return true, "sha256_match"
		}
		return false, "sha256_diff"
	}
	if !rf.UpdatedAt.IsZero() && !lf.modTime.IsZero() {
		diff := rf.UpdatedAt.Sub(lf.modTime)
		if diff < 0 {
			diff = -diff
		}
		if diff <= modTimeMatchTolerance {
			return true, "size_mtime_match"
		}
		return false, "mtime_diff"
	}
	return false, "missing_remote_checksum"
}

// Diff recursively compares opts.LocalDir against opts.RemoteDir and classifies files into
// only_local, only_remote, modified, and unchanged.
func Diff(ctx context.Context, client *Client, opts DiffOptions) (*DiffReport, error) {
	if client == nil {
		return nil, fmt.Errorf("cli client is required")
	}
	localRoot := filepath.Clean(opts.LocalDir)
	remoteRoot := NormalizeRemotePath(opts.RemoteDir)
	patterns := BuildIgnorePatterns(opts.Ignore, opts.NoDefaultIgnore)

	_, localFiles, err := scanLocalDiffTree(localRoot, patterns, false)
	if err != nil {
		return nil, err
	}

	remoteDirs := make(map[string]FileEntry)
	remoteFiles := make(map[string]FileEntry)
	if _, err := walkRemoteTree(ctx, client, remoteRoot, "", remoteDirs, remoteFiles); err != nil {
		return nil, err
	}

	allKeys := make(map[string]struct{}, len(localFiles)+len(remoteFiles))
	for rel := range localFiles {
		allKeys[rel] = struct{}{}
	}
	for rel := range remoteFiles {
		if ShouldIgnorePath(rel, patterns) {
			continue
		}
		if _, err := resolveSafeLocalPath(localRoot, rel); err != nil {
			return nil, fmt.Errorf("unsafe remote path in diff: %w", err)
		}
		allKeys[rel] = struct{}{}
	}

	sortedKeys := make([]string, 0, len(allKeys))
	for rel := range allKeys {
		sortedKeys = append(sortedKeys, rel)
	}
	sort.Strings(sortedKeys)

	report := &DiffReport{
		LocalDir:  localRoot,
		RemoteDir: remoteRoot,
		Entries:   make([]DiffEntry, 0, len(sortedKeys)),
	}

	for _, rel := range sortedKeys {
		lf, hasLocal := localFiles[rel]
		rf, hasRemote := remoteFiles[rel]
		switch {
		case hasLocal && !hasRemote:
			report.OnlyLocal++
			report.Entries = append(report.Entries, DiffEntry{
				RelPath:      rel,
				Status:       DiffStatusOnlyLocal,
				LocalSize:    lf.size,
				LocalSHA256:  lf.sha256,
				LocalModTime: lf.modTime,
				Reason:       "missing_remote",
			})
		case !hasLocal && hasRemote:
			report.OnlyRemote++
			report.Entries = append(report.Entries, DiffEntry{
				RelPath:      rel,
				Status:       DiffStatusOnlyRemote,
				RemoteSize:   rf.Size,
				RemoteSHA256: rf.SHA256,
				RemoteMod:    rf.UpdatedAt,
				Reason:       "missing_local",
			})
		default:
			same, reason := compareLocalAndRemote(lf, rf)
			status := DiffStatusModified
			if same {
				status = DiffStatusUnchanged
				report.Unchanged++
			} else {
				report.Modified++
			}
			report.Entries = append(report.Entries, DiffEntry{
				RelPath:      rel,
				Status:       status,
				LocalSize:    lf.size,
				RemoteSize:   rf.Size,
				LocalSHA256:  lf.sha256,
				RemoteSHA256: rf.SHA256,
				LocalModTime: lf.modTime,
				RemoteMod:    rf.UpdatedAt,
				Reason:       reason,
			})
		}
	}
	return report, nil
}

// Pull incrementally downloads remote changes into opts.LocalDir with strict local path containment.
func Pull(ctx context.Context, client *Client, opts PullOptions) (*PullReport, error) {
	if client == nil {
		return nil, fmt.Errorf("cli client is required")
	}
	remoteRoot := NormalizeRemotePath(opts.RemoteDir)
	localRoot := filepath.Clean(opts.LocalDir)
	patterns := BuildIgnorePatterns(opts.Ignore, opts.NoDefaultIgnore)

	if !opts.DryRun {
		if err := os.MkdirAll(localRoot, 0o755); err != nil {
			return nil, fmt.Errorf("create local directory %s: %w", localRoot, err)
		}
	}

	localDirs, localFiles, err := scanLocalDiffTree(localRoot, patterns, true)
	if err != nil {
		return nil, err
	}

	remoteDirs := make(map[string]FileEntry)
	remoteFiles := make(map[string]FileEntry)
	remoteExists, err := walkRemoteTree(ctx, client, remoteRoot, "", remoteDirs, remoteFiles)
	if err != nil {
		return nil, err
	}
	if !remoteExists {
		return nil, fmt.Errorf("remote directory %s not found", remoteRoot)
	}

	// Validate every non-ignored remote dir and file path against localRoot containment BEFORE mutating anything.
	filteredRemoteDirs := make([]string, 0, len(remoteDirs))
	for rel := range remoteDirs {
		if ShouldIgnorePath(rel, patterns) {
			continue
		}
		if _, err := resolveSafeLocalPath(localRoot, rel); err != nil {
			return nil, fmt.Errorf("refusing unsafe remote directory %q: %w", rel, err)
		}
		filteredRemoteDirs = append(filteredRemoteDirs, rel)
	}
	sort.Strings(filteredRemoteDirs)

	filteredRemoteFiles := make(map[string]FileEntry, len(remoteFiles))
	sortedRemoteFiles := make([]string, 0, len(remoteFiles))
	for rel, rf := range remoteFiles {
		if ShouldIgnorePath(rel, patterns) {
			continue
		}
		if _, err := resolveSafeLocalPath(localRoot, rel); err != nil {
			return nil, fmt.Errorf("refusing unsafe remote file %q: %w", rel, err)
		}
		filteredRemoteFiles[rel] = rf
		sortedRemoteFiles = append(sortedRemoteFiles, rel)
	}
	sort.Strings(sortedRemoteFiles)

	localDirSet := make(map[string]struct{}, len(localDirs))
	for _, d := range localDirs {
		localDirSet[d] = struct{}{}
	}

	report := &PullReport{
		RemoteDir: remoteRoot,
		LocalDir:  localRoot,
		DryRun:    opts.DryRun,
		Delete:    opts.Delete,
		Actions:   make([]PullAction, 0),
	}

	var dirCreates []PullAction
	for _, relDir := range filteredRemoteDirs {
		if _, isFile := localFiles[relDir]; isFile {
			return nil, fmt.Errorf("pull conflict: remote directory %q conflicts with local file", relDir)
		}
		if _, exists := localDirSet[relDir]; !exists {
			absDir, err := resolveSafeLocalPath(localRoot, relDir)
			if err != nil {
				return nil, err
			}
			dirCreates = append(dirCreates, PullAction{
				Action:     "mkdir",
				RemotePath: JoinRemotePath(remoteRoot, relDir),
				LocalPath:  absDir,
				RelPath:    relDir,
				Reason:     "missing_dir",
			})
		}
	}

	var downloads []PullAction
	var skips []PullAction
	for _, rel := range sortedRemoteFiles {
		if _, isDir := localDirSet[rel]; isDir {
			return nil, fmt.Errorf("pull conflict: remote file %q conflicts with local directory", rel)
		}
		rf := filteredRemoteFiles[rel]
		absTarget, err := resolveSafeLocalPath(localRoot, rel)
		if err != nil {
			return nil, err
		}
		remotePath := JoinRemotePath(remoteRoot, rel)
		lf, exists := localFiles[rel]
		if !exists {
			downloads = append(downloads, PullAction{
				Action:     "download",
				RemotePath: remotePath,
				LocalPath:  absTarget,
				RelPath:    rel,
				Size:       rf.Size,
				Reason:     "new",
			})
			continue
		}
		same, reason := compareLocalAndRemote(lf, rf)
		if same {
			skips = append(skips, PullAction{
				Action:     "skip",
				RemotePath: remotePath,
				LocalPath:  absTarget,
				RelPath:    rel,
				Size:       rf.Size,
				Reason:     reason,
			})
			continue
		}
		downloads = append(downloads, PullAction{
			Action:     "download",
			RemotePath: remotePath,
			LocalPath:  absTarget,
			RelPath:    rel,
			Size:       rf.Size,
			Reason:     reason,
		})
	}

	var deletions []PullAction
	if opts.Delete {
		var extraFiles []string
		for rel := range localFiles {
			if _, keep := filteredRemoteFiles[rel]; !keep {
				extraFiles = append(extraFiles, rel)
			}
		}
		sort.Strings(extraFiles)
		for _, rel := range extraFiles {
			absTarget, err := resolveSafeLocalPath(localRoot, rel)
			if err != nil {
				return nil, fmt.Errorf("refusing unsafe local delete %q: %w", rel, err)
			}
			deletions = append(deletions, PullAction{
				Action:    "delete",
				LocalPath: absTarget,
				RelPath:   rel,
				Size:      localFiles[rel].size,
				Reason:    "extra_local_file",
			})
		}

		remoteDirSet := make(map[string]struct{}, len(filteredRemoteDirs))
		for _, d := range filteredRemoteDirs {
			remoteDirSet[d] = struct{}{}
		}
		var extraDirs []string
		for _, rel := range localDirs {
			if _, keep := remoteDirSet[rel]; !keep {
				extraDirs = append(extraDirs, rel)
			}
		}
		sort.Slice(extraDirs, func(i, j int) bool {
			di := strings.Count(extraDirs[i], "/")
			dj := strings.Count(extraDirs[j], "/")
			if di != dj {
				return di > dj
			}
			return extraDirs[i] > extraDirs[j]
		})
		for _, rel := range extraDirs {
			absDir, err := resolveSafeLocalPath(localRoot, rel)
			if err != nil {
				return nil, fmt.Errorf("refusing unsafe local dir delete %q: %w", rel, err)
			}
			deletions = append(deletions, PullAction{
				Action:    "delete",
				LocalPath: absDir,
				RelPath:   rel,
				Reason:    "extra_local_dir",
			})
		}
	}

	if opts.DryRun {
		report.CreatedDirs = len(dirCreates)
		report.Downloaded = len(downloads)
		report.Skipped = len(skips)
		report.Deleted = len(deletions)
		for _, dl := range downloads {
			report.Bytes += dl.Size
		}
		report.Actions = append(report.Actions, dirCreates...)
		report.Actions = append(report.Actions, downloads...)
		report.Actions = append(report.Actions, skips...)
		report.Actions = append(report.Actions, deletions...)
		return report, nil
	}

	for _, act := range dirCreates {
		if err := os.MkdirAll(act.LocalPath, 0o755); err != nil {
			return nil, fmt.Errorf("mkdir %s: %w", act.LocalPath, err)
		}
		report.CreatedDirs++
		report.Actions = append(report.Actions, act)
	}

	for _, act := range downloads {
		// Re-check containment immediately prior to write.
		safePath, err := resolveSafeLocalPath(localRoot, act.RelPath)
		if err != nil {
			return nil, err
		}
		written, _, err := client.Download(ctx, act.RemotePath, safePath, nil)
		if err != nil {
			return nil, fmt.Errorf("download %s -> %s: %w", act.RemotePath, safePath, err)
		}
		if rf, ok := filteredRemoteFiles[act.RelPath]; ok && !rf.UpdatedAt.IsZero() {
			_ = os.Chtimes(safePath, rf.UpdatedAt, rf.UpdatedAt)
		}
		act.Size = written
		report.Downloaded++
		report.Bytes += written
		report.Actions = append(report.Actions, act)
	}

	for _, act := range skips {
		report.Skipped++
		report.Actions = append(report.Actions, act)
	}

	for _, act := range deletions {
		safePath, err := resolveSafeLocalPath(localRoot, act.RelPath)
		if err != nil {
			return nil, err
		}
		if act.Reason == "extra_local_dir" {
			// Only remove extra dir if empty so ignored files (e.g. .git) are never nuked unexpectedly.
			if rmErr := os.Remove(safePath); rmErr == nil {
				report.Deleted++
				report.Actions = append(report.Actions, act)
			}
			continue
		}
		if err := os.Remove(safePath); err != nil && !os.IsNotExist(err) {
			return nil, fmt.Errorf("delete %s: %w", safePath, err)
		}
		report.Deleted++
		report.Actions = append(report.Actions, act)
	}

	return report, nil
}
