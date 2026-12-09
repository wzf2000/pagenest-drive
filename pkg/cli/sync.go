package cli

import (
	"context"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

// SyncOptions configures a one-way incremental local-to-remote directory sync.
type SyncOptions struct {
	LocalDir  string
	RemoteDir string
	DryRun    bool
	Delete    bool
}

// SyncAction describes a single planned or executed sync operation.
type SyncAction struct {
	Action       string `json:"action"` // mkdir | upload | delete | skip
	LocalPath    string `json:"local_path,omitempty"`
	RemotePath   string `json:"remote_path"`
	Size         int64  `json:"size,omitempty"`
	Reason       string `json:"reason,omitempty"`
	Deduplicated bool   `json:"deduplicated,omitempty"`
	Overwrite    bool   `json:"overwrite,omitempty"`
}

// SyncReport summarizes planned or executed sync operations.
type SyncReport struct {
	LocalDir    string       `json:"local_dir"`
	RemoteDir   string       `json:"remote_dir"`
	DryRun      bool         `json:"dry_run"`
	Delete      bool         `json:"delete"`
	CreatedDirs int          `json:"created_dirs"`
	Uploaded    int          `json:"uploaded"`
	Skipped     int          `json:"skipped"`
	Deleted     int          `json:"deleted"`
	Actions     []SyncAction `json:"actions"`
}

type localEntry struct {
	relPath string
	absPath string
	size    int64
	sha256  string
}

// Sync performs unidirectional incremental sync from opts.LocalDir to opts.RemoteDir
// based on relative paths, byte sizes, and SHA-256 digests.
func Sync(ctx context.Context, client *Client, opts SyncOptions) (*SyncReport, error) {
	if client == nil {
		return nil, fmt.Errorf("cli client is required")
	}
	localRoot := filepath.Clean(opts.LocalDir)
	info, err := os.Stat(localRoot)
	if err != nil {
		return nil, fmt.Errorf("stat local directory %s: %w", localRoot, err)
	}
	if !info.IsDir() {
		return nil, fmt.Errorf("local sync source %s is not a directory", localRoot)
	}

	remoteRoot := NormalizeRemotePath(opts.RemoteDir)

	var (
		localDirs  []string
		localFiles = make(map[string]localEntry)
	)
	if err := filepath.WalkDir(localRoot, func(p string, d fs.DirEntry, walkErr error) error {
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
		if d.IsDir() {
			localDirs = append(localDirs, relSlash)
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
		localFiles[relSlash] = localEntry{
			relPath: relSlash,
			absPath: p,
			size:    fi.Size(),
			sha256:  shaHex,
		}
		return nil
	}); err != nil {
		return nil, err
	}
	sort.Strings(localDirs)

	remoteDirs := make(map[string]FileEntry)
	remoteFiles := make(map[string]FileEntry)
	remoteRootExists, err := walkRemoteTree(ctx, client, remoteRoot, "", remoteDirs, remoteFiles)
	if err != nil {
		return nil, err
	}

	report := &SyncReport{
		LocalDir:  localRoot,
		RemoteDir: remoteRoot,
		DryRun:    opts.DryRun,
		Delete:    opts.Delete,
		Actions:   make([]SyncAction, 0),
	}

	var dirCreations []SyncAction
	if !remoteRootExists && remoteRoot != "/" {
		dirCreations = append(dirCreations, SyncAction{
			Action:     "mkdir",
			RemotePath: remoteRoot,
			Reason:     "missing_root",
		})
	}
	for _, relDir := range localDirs {
		if existingFile, conflict := remoteFiles[relDir]; conflict {
			return nil, fmt.Errorf("sync conflict: local directory %q conflicts with remote file %q", relDir, existingFile.Path)
		}
		if _, exists := remoteDirs[relDir]; !exists {
			dirCreations = append(dirCreations, SyncAction{
				Action:     "mkdir",
				RemotePath: JoinRemotePath(remoteRoot, relDir),
				Reason:     "missing_dir",
			})
		}
	}

	sortedLocalFileKeys := make([]string, 0, len(localFiles))
	for k := range localFiles {
		sortedLocalFileKeys = append(sortedLocalFileKeys, k)
	}
	sort.Strings(sortedLocalFileKeys)

	var uploads []SyncAction
	var skips []SyncAction
	for _, rel := range sortedLocalFileKeys {
		lf := localFiles[rel]
		remotePath := JoinRemotePath(remoteRoot, rel)
		for _, ld := range localDirs {
			if ld == rel {
				return nil, fmt.Errorf("sync conflict: path %q", rel)
			}
		}
		if _, isDir := remoteDirs[rel]; isDir {
			return nil, fmt.Errorf("sync conflict: local file %q conflicts with remote directory %q", rel, remotePath)
		}
		rf, exists := remoteFiles[rel]
		if !exists {
			uploads = append(uploads, SyncAction{
				Action:     "upload",
				LocalPath:  lf.absPath,
				RemotePath: remotePath,
				Size:       lf.size,
				Reason:     "new",
				Overwrite:  false,
			})
			continue
		}
		if rf.Size == lf.size && rf.SHA256 != "" && strings.EqualFold(rf.SHA256, lf.sha256) {
			skips = append(skips, SyncAction{
				Action:     "skip",
				LocalPath:  lf.absPath,
				RemotePath: remotePath,
				Size:       lf.size,
				Reason:     "unchanged",
			})
			continue
		}
		uploads = append(uploads, SyncAction{
			Action:     "upload",
			LocalPath:  lf.absPath,
			RemotePath: remotePath,
			Size:       lf.size,
			Reason:     "changed",
			Overwrite:  true,
		})
	}

	var deletions []SyncAction
	if opts.Delete && remoteRootExists {
		var extraFiles []string
		for rel := range remoteFiles {
			if _, keep := localFiles[rel]; !keep {
				extraFiles = append(extraFiles, rel)
			}
		}
		sort.Strings(extraFiles)
		for _, rel := range extraFiles {
			deletions = append(deletions, SyncAction{
				Action:     "delete",
				RemotePath: JoinRemotePath(remoteRoot, rel),
				Size:       remoteFiles[rel].Size,
				Reason:     "extra_remote_file",
			})
		}

		localDirSet := make(map[string]struct{}, len(localDirs))
		for _, d := range localDirs {
			localDirSet[d] = struct{}{}
		}
		var extraDirs []string
		for rel := range remoteDirs {
			if _, keep := localDirSet[rel]; !keep {
				extraDirs = append(extraDirs, rel)
			}
		}
		// Delete deepest directories first so parent removal won't race or double-fail.
		sort.Slice(extraDirs, func(i, j int) bool {
			di := strings.Count(extraDirs[i], "/")
			dj := strings.Count(extraDirs[j], "/")
			if di != dj {
				return di > dj
			}
			return extraDirs[i] > extraDirs[j]
		})
		for _, rel := range extraDirs {
			// Skip subdirectories whose parent extra dir is already scheduled? Delete children first or delete top-most extra dir!
			// Deleting top-most extra dir removes its children cleanly in one call; check if an ancestor is also extra.
			if hasExtraAncestor(rel, localDirSet, remoteDirs) {
				continue
			}
			deletions = append(deletions, SyncAction{
				Action:     "delete",
				RemotePath: JoinRemotePath(remoteRoot, rel),
				Reason:     "extra_remote_dir",
			})
		}
	}

	if opts.DryRun {
		report.CreatedDirs = len(dirCreations)
		report.Uploaded = len(uploads)
		report.Skipped = len(skips)
		report.Deleted = len(deletions)
		report.Actions = append(report.Actions, dirCreations...)
		report.Actions = append(report.Actions, uploads...)
		report.Actions = append(report.Actions, skips...)
		report.Actions = append(report.Actions, deletions...)
		return report, nil
	}

	for _, act := range dirCreations {
		if _, err := client.Mkdir(ctx, act.RemotePath, true); err != nil {
			return nil, fmt.Errorf("mkdir %s: %w", act.RemotePath, err)
		}
		report.CreatedDirs++
		report.Actions = append(report.Actions, act)
	}

	for _, act := range uploads {
		upResp, err := client.UploadFile(ctx, act.LocalPath, act.RemotePath, act.Overwrite)
		if err != nil {
			return nil, fmt.Errorf("upload %s -> %s: %w", act.LocalPath, act.RemotePath, err)
		}
		if upResp != nil {
			act.Deduplicated = upResp.Deduplicated
		}
		report.Uploaded++
		report.Actions = append(report.Actions, act)
	}

	for _, act := range skips {
		report.Skipped++
		report.Actions = append(report.Actions, act)
	}

	for _, act := range deletions {
		if _, err := client.Rm(ctx, act.RemotePath, false); err != nil {
			return nil, fmt.Errorf("delete %s: %w", act.RemotePath, err)
		}
		report.Deleted++
		report.Actions = append(report.Actions, act)
	}

	return report, nil
}

func hasExtraAncestor(rel string, localDirSet map[string]struct{}, remoteDirs map[string]FileEntry) bool {
	parts := strings.Split(rel, "/")
	for i := 1; i < len(parts); i++ {
		anc := strings.Join(parts[:i], "/")
		if _, inRemote := remoteDirs[anc]; inRemote {
			if _, inLocal := localDirSet[anc]; !inLocal {
				return true
			}
		}
	}
	return false
}

func walkRemoteTree(
	ctx context.Context,
	client *Client,
	remoteRoot string,
	relPrefix string,
	remoteDirs map[string]FileEntry,
	remoteFiles map[string]FileEntry,
) (bool, error) {
	target := JoinRemotePath(remoteRoot, relPrefix)
	res, err := client.ListAll(ctx, target)
	if err != nil {
		if IsNotFound(err) && relPrefix == "" {
			return false, nil
		}
		return false, err
	}
	if !res.IsDir {
		return false, fmt.Errorf("remote sync target %s is a file, not a directory", target)
	}
	for _, item := range res.Items {
		rel := item.Name
		if relPrefix != "" {
			rel = relPrefix + "/" + item.Name
		}
		if item.Type == "folder" {
			remoteDirs[rel] = item
			if _, err := walkRemoteTree(ctx, client, remoteRoot, rel, remoteDirs, remoteFiles); err != nil {
				return false, err
			}
		} else {
			remoteFiles[rel] = item
		}
	}
	return true, nil
}
