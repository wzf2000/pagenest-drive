//go:build linux && go1.24

package entitysource

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"syscall"

	"github.com/wzf2000/pagenest-drive/internal/reloadobject"
)

// OpenGuardedMediaInput is deliberately not an EntitySource requirement.
// It opens a new descriptor through the same guarded driver and exact source
// as normal reads. It never reopens LocalPath or rewinds the shared reader.
func (f *entitySource) OpenGuardedMediaInput(ctx context.Context) (*os.File, error) {
	if ctx == nil || ctx.Err() != nil || f == nil || f.e == nil || f.handler == nil || !f.IsLocal() || f.LocalPath(ctx) != "" {
		return nil, ErrGuardedMediaInput
	}
	return f.handler.Open(ctx, f.e.Source())
}

// OpenGuardedMediaDescriptor serves only a local source whose path was
// intentionally withheld. The caller owns the regular, seekable descriptor
// and must close it after the tool exits or fails to start.
func OpenGuardedMediaDescriptor(ctx context.Context, source EntitySource) (*os.File, error) {
	if ctx == nil || ctx.Err() != nil || source == nil || !source.IsLocal() || source.LocalPath(ctx) != "" || source.Entity() == nil {
		return nil, ErrGuardedMediaInput
	}
	actualSize := source.Entity().Size()
	opener, ok := source.(interface {
		OpenGuardedMediaInput(context.Context) (*os.File, error)
	})
	if !ok || actualSize < 0 {
		return nil, ErrGuardedMediaInput
	}
	fd, err := opener.OpenGuardedMediaInput(ctx)
	if err != nil || fd == nil {
		if fd != nil {
			_ = fd.Close()
		}
		return nil, errors.Join(ErrGuardedMediaInput, err)
	}
	info, err := fd.Stat()
	if err != nil || !info.Mode().IsRegular() || info.Size() != actualSize {
		_ = fd.Close()
		return nil, errors.Join(ErrGuardedMediaInput, err)
	}
	if pos, err := fd.Seek(0, io.SeekStart); err != nil || pos != 0 || ctx.Err() != nil {
		_ = fd.Close()
		return nil, errors.Join(ErrGuardedMediaInput, err, ctx.Err())
	}
	return fd, nil
}

func validMediaExtension(ext string) bool {
	if len(ext) == 0 || len(ext) > 16 {
		return false
	}
	for i := range len(ext) {
		c := ext[i]
		if !(c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9') {
			return false
		}
	}
	return true
}

func trustedMediaDirectory(info os.FileInfo) bool {
	if info == nil || !info.IsDir() || info.Mode().Perm()&0022 != 0 {
		return false
	}
	s, ok := info.Sys().(*syscall.Stat_t)
	return ok && s.Uid == uint32(os.Geteuid())
}

// Open the existing trusted temp base, or establish only its final directory
// under an already verified parent (default data/temp). No relative path or
// symlink alias is used to create anything in the reserved namespace.
func openGuardedMediaTempBase(configured string) (*os.Root, string, error) {
	if configured == "" || filepath.Clean(configured) != configured {
		return nil, "", ErrGuardedMediaInput
	}
	abs, err := filepath.Abs(configured)
	if err != nil || abs == "/" || strings.ContainsAny(abs, "\x00\\") {
		return nil, "", ErrGuardedMediaInput
	}
	for _, part := range strings.Split(abs, "/") {
		if part == reloadobject.Namespace {
			return nil, "", ErrGuardedMediaInput
		}
	}
	if real, err := filepath.EvalSymlinks(filepath.Dir(abs)); err != nil || real != filepath.Dir(abs) {
		return nil, "", ErrGuardedMediaInput
	}
	parent, err := os.OpenRoot(filepath.Dir(abs))
	if err != nil {
		return nil, "", err
	}
	defer parent.Close()
	name := filepath.Base(abs)
	info, err := parent.Lstat(name)
	if errors.Is(err, os.ErrNotExist) {
		parentStat, parentErr := parent.Stat(".")
		if parentErr != nil || !trustedMediaDirectory(parentStat) {
			return nil, "", ErrGuardedMediaInput
		}
		if err = parent.Mkdir(name, 0700); err != nil && !errors.Is(err, os.ErrExist) {
			return nil, "", err
		}
		info, err = parent.Lstat(name)
	}
	if err != nil || !trustedMediaDirectory(info) {
		return nil, "", errors.Join(ErrGuardedMediaInput, err)
	}
	root, err := parent.OpenRoot(name)
	if err != nil {
		return nil, "", err
	}
	bound, err := root.Stat(".")
	visible, pathErr := os.Lstat(abs)
	if err != nil || pathErr != nil || !os.SameFile(info, bound) || !os.SameFile(info, visible) {
		_ = root.Close()
		return nil, "", errors.Join(ErrGuardedMediaInput, err, pathErr)
	}
	return root, abs, nil
}

type guardedMediaReader struct {
	ctx context.Context
	r   io.Reader
}

func (r guardedMediaReader) Read(p []byte) (int, error) {
	if err := r.ctx.Err(); err != nil {
		return 0, err
	}
	n, err := r.r.Read(p)
	if err == nil && n == 0 && len(p) != 0 {
		return 0, io.ErrNoProgress
	}
	return n, err
}

// StageGuardedMediaInput is only for programs (such as LibreOffice) that need
// a real path with an extension. bound is the existing tool-configured cap;
// exactly the admitted entity bytes are copied into a per-call private file.
// The caller must defer cleanup immediately and keep the file only until exec exits.
func StageGuardedMediaInput(ctx context.Context, source EntitySource, tempBase, ext string, bound int64) (path string, cleanup func() error, err error) {
	if ctx == nil || ctx.Err() != nil || source == nil || source.Entity() == nil || !validMediaExtension(ext) {
		return "", nil, ErrGuardedMediaInput
	}
	size := source.Entity().Size()
	if size < 0 || size > bound {
		return "", nil, ErrGuardedMediaInput
	}
	fd, err := OpenGuardedMediaDescriptor(ctx, source)
	if err != nil {
		return "", nil, err
	}
	defer fd.Close()
	base, abs, err := openGuardedMediaTempBase(tempBase)
	if err != nil {
		return "", nil, err
	}
	var nonce [16]byte
	if _, err := rand.Read(nonce[:]); err != nil {
		_ = base.Close()
		return "", nil, err
	}
	name, leaf := "ext-media-input-"+hex.EncodeToString(nonce[:]), "input."+ext
	if err := base.Mkdir(name, 0700); err != nil {
		_ = base.Close()
		return "", nil, err
	}
	work, err := base.OpenRoot(name)
	if err != nil {
		_ = base.Remove(name)
		_ = base.Close()
		return "", nil, err
	}
	workInfo, err := work.Stat(".")
	if err != nil || !trustedMediaDirectory(workInfo) || workInfo.Mode().Perm() != 0700 {
		_ = work.Close()
		_ = base.Close()
		return "", nil, errors.Join(ErrGuardedMediaInput, err)
	}
	var once sync.Once
	var cleanupErr error
	release := func() error {
		once.Do(func() {
			defer base.Close()
			defer work.Close()
			visible, err := base.Lstat(name)
			if err != nil || !os.SameFile(workInfo, visible) {
				cleanupErr = errors.Join(ErrGuardedMediaInput, err)
				return
			}
			if err := work.Remove(leaf); err != nil && !errors.Is(err, os.ErrNotExist) {
				cleanupErr = err
				return
			}
			// Never recurse through unexpected tool outputs/sites. The verified
			// input is gone; report if the converter left extra entries behind.
			cleanupErr = base.Remove(name)
		})
		return cleanupErr
	}
	defer func() {
		if err != nil {
			err = errors.Join(err, release())
		}
	}()
	out, err := work.OpenFile(leaf, os.O_WRONLY|os.O_EXCL|os.O_CREATE, 0600)
	if err != nil {
		return "", nil, err
	}
	defer out.Close()
	r := guardedMediaReader{ctx, fd}
	if _, err := io.CopyN(out, r, size); err != nil {
		return "", nil, err
	}
	var extra [1]byte
	if n, err := r.Read(extra[:]); n != 0 || !errors.Is(err, io.EOF) || ctx.Err() != nil {
		return "", nil, errors.Join(ErrGuardedMediaInput, err, ctx.Err())
	}
	actual, err := out.Stat()
	if err != nil || actual.Mode().Perm() != 0600 || actual.Size() != size {
		return "", nil, errors.Join(ErrGuardedMediaInput, err)
	}
	if err := out.Close(); err != nil {
		return "", nil, err
	}
	path = filepath.Join(abs, name, leaf)
	if visible, err := os.Lstat(path); err != nil || !os.SameFile(actual, visible) {
		return "", nil, errors.Join(ErrGuardedMediaInput, err)
	}
	return path, release, nil
}
