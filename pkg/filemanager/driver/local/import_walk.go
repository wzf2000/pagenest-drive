package local

import (
	"context"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"

	"github.com/cloudreve/Cloudreve/v4/pkg/filemanager/driver"
	cloudfs "github.com/cloudreve/Cloudreve/v4/pkg/filemanager/fs"
)

// WalkPhysical streams a local inventory in deterministic depth-first order.
// The source must be trusted and quiescent: path checks reject observed links,
// but are not a sandbox against an attacker concurrently replacing path parts.
func (handler *Driver) legacyWalkPhysical(ctx context.Context, source string, onProgress driver.ListProgressFunc, recursive bool, visit func(cloudfs.PhysicalObject) error) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	root, err := filepath.Abs(handler.legacyLocalPath(ctx, source))
	if err != nil {
		return fmt.Errorf("invalid import source: %w", err)
	}
	if err := rejectImportSymlinks(root); err != nil {
		return err
	}
	info, err := os.Lstat(root)
	if err != nil {
		return fmt.Errorf("cannot inspect import source: %w", err)
	}
	if !info.IsDir() {
		return fmt.Errorf("import source must be a directory: %w", cloudfs.ErrInvalidImportSource)
	}
	return filepath.WalkDir(root, func(name string, entry fs.DirEntry, walkErr error) error {
		if err := ctx.Err(); err != nil {
			return err
		}
		if walkErr != nil {
			return fmt.Errorf("cannot enumerate import source: %w", walkErr)
		}
		if name == root {
			return nil
		}
		if entry.Type()&os.ModeSymlink != 0 {
			return fmt.Errorf("symbolic links are not supported as import sources: %w", cloudfs.ErrInvalidImportSource)
		}
		info, err := entry.Info()
		if err != nil {
			return fmt.Errorf("cannot inspect import object: %w", err)
		}
		if !info.IsDir() && !info.Mode().IsRegular() {
			return fmt.Errorf("only directories and regular files can be imported: %w", cloudfs.ErrInvalidImportSource)
		}
		rel, err := filepath.Rel(root, name)
		if err != nil {
			return err
		}
		rel = filepath.ToSlash(rel)
		if err := cloudfs.ValidatePhysicalRelativePath(rel); err != nil {
			return err
		}
		if onProgress != nil {
			onProgress(1)
		}
		if err := visit(cloudfs.PhysicalObject{Name: info.Name(), RelativePath: rel, Source: name, Size: info.Size(), IsDir: info.IsDir(), LastModify: info.ModTime()}); err != nil {
			return err
		}
		if info.IsDir() && !recursive {
			return filepath.SkipDir
		}
		return nil
	})
}

func rejectImportSymlinks(name string) error {
	for {
		info, err := os.Lstat(name)
		if err != nil {
			return fmt.Errorf("cannot inspect import path component: %w", err)
		}
		if info.Mode()&os.ModeSymlink != 0 {
			return fmt.Errorf("symbolic import path components are not supported: %w", cloudfs.ErrInvalidImportSource)
		}
		parent := filepath.Dir(name)
		if parent == name {
			return nil
		}
		name = parent
	}
}
