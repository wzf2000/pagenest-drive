//go:build linux && go1.24

// Package localio implements the file I/O of a negotiated local upload. The
// caller must authorize the entity/policy and hold the durable app writer or
// checking claim. Paths are server-resolved, never values from an HTTP client.
// The supplied root and existing parent directory must be under the server's
// control; this does not serialize unrelated, external filesystem writers.
package localio

import (
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"syscall"
)

const maxExactBytes = 1<<53 - 1

// WriteBufferBytes is the maximum per-chunk streaming buffer, independent of
// the declared upload size. The callback owns its separate prefix buffer.
const WriteBufferBytes = 64 * 1024

var (
	ErrExtent     = errors.New("invalid negotiated upload extent or content length")
	ErrEntity     = errors.New("unexpected negotiated upload file identity or type")
	ErrExcessBody = errors.New("negotiated upload body exceeds its declared length")
)

// Chunk must be derived from the immutable, authorized app binding and the
// validated request header, not a caller-selected file offset.
type Chunk struct {
	Index, ChunkBytes, TotalBytes, ContentLength int64
}

// Extent admits one exact positive-length chunk of a multi-chunk upload. The
// app can call it before taking its claim; WriteChunk checks it again.
func (c Chunk) Extent() (offset, length int64, err error) {
	if c.TotalBytes <= 0 || c.TotalBytes > maxExactBytes || c.ChunkBytes <= 0 || c.ChunkBytes >= c.TotalBytes ||
		c.Index < 0 || c.Index > (c.TotalBytes-1)/c.ChunkBytes {
		return 0, 0, ErrExtent
	}
	offset = c.Index * c.ChunkBytes // The index bound also excludes overflow.
	length = min(c.ChunkBytes, c.TotalBytes-offset)
	if c.ContentLength != length {
		return 0, 0, ErrExtent
	}
	return offset, length, nil
}

type fileStamp struct {
	device, inode, links uint64
	uid, gid, mode       uint32
	size                 int64
	modified, changed    syscall.Timespec
}

func regular(info os.FileInfo) (fileStamp, error) {
	stat, ok := info.Sys().(*syscall.Stat_t)
	if !ok || !info.Mode().IsRegular() || stat.Nlink != 1 || stat.Uid != uint32(os.Geteuid()) {
		return fileStamp{}, ErrEntity
	}
	return fileStamp{uint64(stat.Dev), uint64(stat.Ino), uint64(stat.Nlink), stat.Uid, stat.Gid, stat.Mode,
		info.Size(), stat.Mtim, stat.Ctim}, nil
}

type anchor struct {
	root   *os.Root
	parent *os.Root
	dir    *os.File
	folder string
	leaf   string
	info   os.FileInfo
}

func validRelative(path string) bool {
	return path != "." && filepath.IsLocal(path) && filepath.Clean(path) == path && !strings.ContainsAny(path, "\x00\\")
}

// EnsureParent creates only the server-resolved ancestors of a first chunk.
// Run under the writer and path claims. Check existing components without
// following links and sync each parent, including a concurrently made one.
func EnsureParent(ctx context.Context, root *os.Root, path string) (err error) {
	if ctx == nil || root == nil || !validRelative(path) {
		return ErrEntity
	}
	parent := filepath.Dir(path)
	if parent == "." {
		return ctx.Err()
	}
	current := root
	defer func() {
		if current != root {
			err = errors.Join(err, current.Close())
		}
	}()
	for _, component := range strings.Split(parent, string(filepath.Separator)) {
		if err := ctx.Err(); err != nil {
			return err
		}
		info, err := current.Lstat(component)
		if errors.Is(err, os.ErrNotExist) {
			if err := current.Mkdir(component, 0700); err != nil && !errors.Is(err, os.ErrExist) {
				return err
			}
			info, err = current.Lstat(component)
		}
		if err != nil || !info.IsDir() {
			return errors.Join(ErrEntity, err)
		}
		next, err := current.OpenRoot(component)
		if err != nil {
			return err
		}
		check, statErr := next.Stat(".")
		if statErr != nil || !os.SameFile(info, check) {
			_ = next.Close()
			return errors.Join(ErrEntity, statErr)
		}
		dir, err := current.Open(".")
		if err != nil {
			_ = next.Close()
			return err
		}
		if err := errors.Join(dir.Sync(), dir.Close()); err != nil {
			_ = next.Close()
			return err
		}
		if current != root {
			if err := current.Close(); err != nil {
				_ = next.Close()
				current = root
				return err
			}
		}
		current = next
	}
	return nil
}

func openAnchor(root *os.Root, path string) (*anchor, error) {
	if root == nil || !validRelative(path) {
		return nil, ErrEntity
	}
	folder, leaf := filepath.Dir(path), filepath.Base(path)
	parent, err := root.OpenRoot(folder)
	if err != nil {
		return nil, err
	}
	dir, err := parent.Open(".")
	if err != nil {
		_ = parent.Close()
		return nil, err
	}
	info, err := dir.Stat()
	if err != nil || !info.IsDir() {
		_ = dir.Close()
		_ = parent.Close()
		if err != nil {
			return nil, err
		}
		return nil, ErrEntity
	}
	a := &anchor{root: root, parent: parent, dir: dir, folder: folder, leaf: leaf, info: info}
	if err := a.checkDirectory(); err != nil {
		_ = a.close()
		return nil, err
	}
	return a, nil
}

func (a *anchor) close() error { return errors.Join(a.dir.Close(), a.parent.Close()) }

func (a *anchor) checkDirectory() error {
	info, err := a.root.Stat(a.folder)
	if err != nil {
		return err
	}
	if !info.IsDir() || !os.SameFile(a.info, info) {
		return ErrEntity
	}
	return nil
}

func (a *anchor) named() (fileStamp, error) {
	if err := a.checkDirectory(); err != nil {
		return fileStamp{}, err
	}
	info, err := a.parent.Lstat(a.leaf)
	if err != nil {
		return fileStamp{}, err
	}
	return regular(info)
}

// Root.OpenFile resolves safe symlinks by design, including when the underlying
// syscall returns ELOOP. Use one Linux openat on the anchored parent descriptor
// for this stricter no-final-symlink contract. leaf is a canonical basename.
func (a *anchor) openLeaf(flags int) (*os.File, error) {
	if err := a.checkDirectory(); err != nil {
		return nil, err
	}
	control, err := a.dir.SyscallConn()
	if err != nil {
		return nil, err
	}
	fd := -1
	var openErr error
	err = control.Control(func(dir uintptr) {
		for {
			fd, openErr = syscall.Openat(int(dir), a.leaf, flags|syscall.O_CLOEXEC|syscall.O_NOFOLLOW|syscall.O_NONBLOCK|syscall.O_NOCTTY|syscall.O_LARGEFILE, 0600)
			if openErr != syscall.EINTR {
				break
			}
		}
	})
	if err != nil || openErr != nil {
		if fd >= 0 {
			_ = syscall.Close(fd)
		}
		return nil, errors.Join(err, openErr)
	}
	return os.NewFile(uintptr(fd), a.leaf), nil
}

func (a *anchor) boundFile(file *os.File) (fileStamp, error) {
	info, err := file.Stat()
	if err != nil {
		return fileStamp{}, err
	}
	held, err := regular(info)
	if err != nil {
		return fileStamp{}, err
	}
	named, err := a.named()
	if err != nil {
		return fileStamp{}, err
	}
	if held != named {
		return fileStamp{}, ErrEntity
	}
	return held, nil
}

// WriteChunk streams one exact chunk after the app takes its durable writer
// claim. Index zero creates a new file exclusively. Later chunks append to the
// exact preceding size. A nil result requires file sync, parent sync and a
// stable named descriptor with the new size. On any error, some bytes may have
// been written: do not acknowledge, re-open, truncate, or unlink here. The app
// keeps the claim blocked or ambiguous. An HTTP body must be context-bound so
// a blocked Read is canceled by the owning request's transport.
func WriteChunk(ctx context.Context, root *os.Root, relativePath string, chunk Chunk, body io.Reader) (err error) {
	offset, length, err := chunk.Extent()
	if err != nil {
		return err
	}
	if ctx == nil || body == nil {
		return ErrExtent
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	a, err := openAnchor(root, relativePath)
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, a.close()) }()

	var prior fileStamp
	flags := syscall.O_WRONLY | syscall.O_CREAT | syscall.O_EXCL
	if offset > 0 {
		prior, err = a.named()
		if err != nil {
			return err
		}
		if prior.size != offset {
			return ErrExtent
		}
		flags = syscall.O_WRONLY | syscall.O_APPEND
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	file, err := a.openLeaf(flags)
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, file.Close()) }()
	before, err := a.boundFile(file)
	if err != nil {
		return err
	}
	if before.size != offset || offset > 0 && before != prior {
		return ErrEntity
	}
	if err := copyExact(ctx, file, body, length); err != nil {
		return err
	}
	if err := file.Sync(); err != nil {
		return err
	}
	if err := a.dir.Sync(); err != nil {
		return err
	}
	after, err := a.boundFile(file)
	if err != nil {
		return err
	}
	if after.device != before.device || after.inode != before.inode || after.uid != before.uid || after.gid != before.gid ||
		after.mode != before.mode || after.size != offset+length {
		return ErrEntity
	}
	return ctx.Err()
}

func copyExact(ctx context.Context, dst io.Writer, src io.Reader, length int64) error {
	buf := make([]byte, min(length, WriteBufferBytes))
	empty := 0
	for length > 0 {
		if err := ctx.Err(); err != nil {
			return err
		}
		part := buf[:min(length, int64(len(buf)))]
		n, readErr := src.Read(part)
		if n < 0 || n > len(part) {
			return ErrExtent
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		if n > 0 {
			written, writeErr := dst.Write(part[:n])
			if writeErr != nil {
				return writeErr
			}
			if written != n {
				return io.ErrShortWrite
			}
			length -= int64(n)
			empty = 0
		} else {
			empty++
		}
		if errors.Is(readErr, io.EOF) {
			if length == 0 {
				return nil
			}
			return io.ErrUnexpectedEOF
		}
		if readErr != nil {
			return readErr
		}
		if empty >= 100 {
			return io.ErrNoProgress
		}
	}
	// A conforming HTTP body returns EOF once its framing length is read. A
	// longer reader is rejected rather than silently accepting its prefix.
	var extra [1]byte
	for range 100 {
		if err := ctx.Err(); err != nil {
			return err
		}
		n, err := src.Read(extra[:])
		if n != 0 {
			return ErrExcessBody
		}
		if errors.Is(err, io.EOF) {
			return nil
		}
		if err != nil {
			return err
		}
	}
	return io.ErrNoProgress
}

// WithPrefix gives the app's already authorized checking callback a bounded
// read-only descriptor. It exposes no bytes after the confirmed checkpoint
// and returns no digest if the extent, inode, metadata or name changed. The
// callback must not retain the reader after returning.
func WithPrefix(ctx context.Context, root *os.Root, relativePath string, acknowledgedBytes int64,
	verify func(io.ReaderAt) (string, error)) (digest string, err error) {
	if ctx == nil || verify == nil || acknowledgedBytes <= 0 || acknowledgedBytes > maxExactBytes {
		return "", ErrExtent
	}
	if err := ctx.Err(); err != nil {
		return "", err
	}
	a, err := openAnchor(root, relativePath)
	if err != nil {
		return "", err
	}
	defer func() {
		if closeErr := a.close(); closeErr != nil {
			digest, err = "", errors.Join(err, closeErr)
		}
	}()
	prior, err := a.named()
	if err != nil {
		return "", err
	}
	if prior.size != acknowledgedBytes {
		return "", ErrExtent
	}
	file, err := a.openLeaf(syscall.O_RDONLY)
	if err != nil {
		return "", err
	}
	defer func() {
		if closeErr := file.Close(); closeErr != nil {
			digest, err = "", errors.Join(err, closeErr)
		}
	}()
	before, err := a.boundFile(file)
	if err != nil {
		return "", err
	}
	if before != prior {
		return "", ErrEntity
	}
	if err := ctx.Err(); err != nil {
		return "", err
	}
	digest, err = verify(io.NewSectionReader(file, 0, acknowledgedBytes))
	if err != nil {
		return "", err
	}
	after, err := a.boundFile(file)
	if err != nil {
		return "", err
	}
	if digest == "" || after != before {
		return "", ErrEntity
	}
	if err := ctx.Err(); err != nil {
		return "", err
	}
	return digest, nil
}
