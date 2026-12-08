//go:build linux

package reloadobject

import (
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"

	"golang.org/x/sys/unix"
)

var (
	ErrReservedPath   = errors.New("reserved retained-upload or private quarantine path")
	ErrOrdinaryPath   = errors.New("ordinary local path is not under an admitted root")
	ErrOrdinaryObject = errors.New("ordinary local object type or identity differs")
	ErrOrdinaryOffset = errors.New("ordinary local upload offset is not present")
	ErrOrdinaryRemove = errors.New("ordinary local removal left a private quarantine; retained")
)

const ordinaryQuarantine = ".ext-ordinary-delete-"

type ordinaryAnchor struct {
	device, inode, mount uint64
}

type ordinaryRoot struct {
	path string
	fd   int
	id   ordinaryAnchor
}

// OrdinaryGate is opt-in only. The application must route all intended
// ordinary readers, writers and scanners through the gate without fallback.
// Roots must be dedicated to the application and not mutable by other users.
// An administrator or rogue process with the same UID can bypass any such
// cooperative private-storage restriction, and is outside this contract.
type OrdinaryGate struct {
	mu            sync.RWMutex
	roots         []ordinaryRoot
	reserved      *StorageRoot
	reservedMount uint64
}

type OrdinaryWrite struct {
	Exclusive, Truncate, MakeParents bool
	Offset                           int64
	FileMode, DirMode                os.FileMode
}

// TrustedReservedRootPath identifies the explicit local runtime configuration
// bound by this gate. It is immutable and is not a liveness check.
func (g *OrdinaryGate) TrustedReservedRootPath() string {
	if g == nil || g.reserved == nil {
		return ""
	}
	return g.reserved.path
}

func ordinaryMount(fd int) (uint64, error) {
	var sx unix.Statx_t
	err := unix.Statx(fd, "", unix.AT_EMPTY_PATH|unix.AT_STATX_DONT_SYNC, unix.STATX_MNT_ID, &sx)
	if err != nil || sx.Mask&unix.STATX_MNT_ID == 0 || sx.Mnt_id == 0 {
		return 0, errors.Join(ErrOrdinaryPath, err)
	}
	return sx.Mnt_id, nil
}

func ordinaryStat(fd int) (unix.Stat_t, error) {
	var st unix.Stat_t
	if err := unix.Fstat(fd, &st); err != nil {
		return st, err
	}
	kind := st.Mode & unix.S_IFMT
	// The old local driver creates modes such as 0744; require ownership
	// and no writable group/other bits, not a different ordinary file mode.
	if st.Dev == 0 || st.Ino == 0 || st.Uid != uint32(unix.Geteuid()) || st.Mode&07022 != 0 ||
		(kind != unix.S_IFDIR && (kind != unix.S_IFREG || st.Nlink != 1 || st.Size < 0)) {
		return st, ErrOrdinaryObject
	}
	return st, nil
}

func identifyOrdinaryRoot(fd int) (ordinaryAnchor, error) {
	st, err := ordinaryStat(fd)
	if err != nil || st.Mode&unix.S_IFMT != unix.S_IFDIR || st.Mode&0700 != 0700 {
		return ordinaryAnchor{}, errors.Join(ErrOrdinaryPath, err)
	}
	mount, err := ordinaryMount(fd)
	if err != nil {
		return ordinaryAnchor{}, err
	}
	return ordinaryAnchor{uint64(st.Dev), uint64(st.Ino), mount}, nil
}

func ordinaryPrivateName(path string) bool {
	for _, name := range strings.Split(path, string(filepath.Separator)) {
		if name == Namespace || strings.HasPrefix(name, ordinaryQuarantine) {
			return true
		}
	}
	return false
}

func allowedOrdinaryAnchor(id ordinaryAnchor, retained StorageIdentity, retainedMount uint64) bool {
	return id.device != retained.Device || id.mount == retainedMount && id.inode != retained.NamespaceInode
}

// OpenOrdinaryGate admits existing configured absolute roots. A separately
// configured mount on a different device can be ordinary storage. A second
// mount ID on the retained device is rejected (including bind aliases of an
// arbitrary retained descendant). Under each admitted root mount crossings
// are refused, even when a path would eventually return to an allowed device.
func OpenOrdinaryGate(retained *StorageRoot, configuredRoots ...string) (_ *OrdinaryGate, err error) {
	if retained == nil || len(configuredRoots) == 0 || len(configuredRoots) > 256 {
		return nil, ErrOrdinaryPath
	}
	root, ns, err := retained.acquire()
	if err != nil {
		return nil, err
	}
	defer unix.Close(root)
	defer unix.Close(ns)
	if err := retained.visible(root, ns); err != nil {
		return nil, err
	}
	mount, err := ordinaryMount(root)
	if err != nil {
		return nil, err
	}
	gate := &OrdinaryGate{reserved: retained, reservedMount: mount}
	defer func() {
		if err != nil {
			_ = gate.Close()
		}
	}()
	seen := make(map[string]bool, len(configuredRoots))
	for _, path := range configuredRoots {
		if !validRoot(path) || seen[path] {
			return nil, ErrOrdinaryPath
		}
		if ordinaryPrivateName(path) || ClassifyResolvedLocalPath(retained.path, path) == PathReserved {
			return nil, ErrReservedPath
		}
		seen[path] = true
		fd, err := openat(unix.AT_FDCWD, path, dirFlags, noSymlinks)
		if err != nil {
			return nil, errors.Join(ErrOrdinaryPath, err)
		}
		id, err := identifyOrdinaryRoot(fd)
		if err != nil || !allowedOrdinaryAnchor(id, retained.id, mount) {
			_ = unix.Close(fd)
			return nil, errors.Join(ErrOrdinaryPath, err)
		}
		gate.roots = append(gate.roots, ordinaryRoot{path: path, fd: fd, id: id})
	}
	return gate, nil
}

func (g *OrdinaryGate) Close() error {
	if g == nil {
		return ErrOrdinaryPath
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	var err error
	for _, root := range g.roots {
		err = errors.Join(err, unix.Close(root.fd))
	}
	g.roots = nil
	return err
}

type ordinaryPath struct {
	root ordinaryRoot
	rel  string
}

func (g *OrdinaryGate) selectPath(path string, allowRoot bool) (ordinaryPath, error) {
	if !validRoot(path) {
		return ordinaryPath{}, ErrOrdinaryPath
	}
	if ordinaryPrivateName(path) || ClassifyResolvedLocalPath(g.reserved.path, path) == PathReserved {
		return ordinaryPath{}, ErrReservedPath
	}
	var best ordinaryRoot
	for _, root := range g.roots {
		if (root.path == path || strings.HasPrefix(path, root.path+"/")) && len(root.path) > len(best.path) {
			best = root
		}
	}
	if best.path == "" || !allowRoot && path == best.path {
		return ordinaryPath{}, ErrOrdinaryPath
	}
	rel := strings.TrimPrefix(strings.TrimPrefix(path, best.path), "/")
	return ordinaryPath{best, rel}, nil
}

func (g *OrdinaryGate) checkReserved() error {
	root, ns, err := g.reserved.acquire()
	if err != nil {
		return err
	}
	defer unix.Close(root)
	defer unix.Close(ns)
	if err := g.reserved.visible(root, ns); err != nil {
		return err
	}
	mount, err := ordinaryMount(root)
	if err != nil || mount != g.reservedMount {
		return errors.Join(ErrOrdinaryPath, err)
	}
	return nil
}

func (p ordinaryPath) reopen() (int, error) {
	fd, err := openat(unix.AT_FDCWD, p.root.path, dirFlags, noSymlinks)
	if err != nil {
		return -1, errors.Join(ErrOrdinaryPath, err)
	}
	id, err := identifyOrdinaryRoot(fd)
	if err != nil || id != p.root.id {
		_ = unix.Close(fd)
		return -1, errors.Join(ErrOrdinaryPath, err)
	}
	return fd, nil
}

func (g *OrdinaryGate) use(ctx context.Context, path string, allowRoot bool, work func(ordinaryPath) error) error {
	if ctx == nil || g == nil {
		return ErrOrdinaryPath
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	g.mu.RLock()
	defer g.mu.RUnlock()
	if len(g.roots) == 0 {
		return ErrOrdinaryPath
	}
	p, err := g.selectPath(path, allowRoot)
	if err != nil {
		return err
	}
	if err := g.checkReserved(); err != nil {
		return err
	}
	return work(p)
}

func (p ordinaryPath) directory(ctx context.Context, dir string, create bool, mode uint32) (int, error) {
	current, err := p.reopen()
	if err != nil || dir == "" {
		return current, err
	}
	for _, part := range strings.Split(dir, "/") {
		if err := ctx.Err(); err != nil {
			_ = unix.Close(current)
			return -1, err
		}
		next, err := openat(current, part, dirFlags, underRoot)
		if create && errors.Is(err, unix.ENOENT) {
			err = unix.Mkdirat(current, part, mode)
			if err == nil || errors.Is(err, unix.EEXIST) {
				next, err = openat(current, part, dirFlags, underRoot)
			}
		}
		_ = unix.Close(current)
		if err != nil {
			return -1, err
		}
		st, err := ordinaryStat(next)
		if err != nil || uint64(st.Dev) != p.root.id.device || st.Mode&unix.S_IFMT != unix.S_IFDIR {
			_ = unix.Close(next)
			return -1, errors.Join(ErrOrdinaryPath, err)
		}
		current = next
	}
	return current, nil
}

func (p ordinaryPath) leaf(ctx context.Context, create bool, mode uint32) (int, string, error) {
	dir, leaf := filepath.Split(p.rel)
	fd, err := p.directory(ctx, strings.TrimSuffix(dir, "/"), create, mode)
	return fd, leaf, err
}

func ordinaryRegular(fd int, wantDevice uint64) (unix.Stat_t, error) {
	st, err := ordinaryStat(fd)
	if err != nil || st.Mode&unix.S_IFMT != unix.S_IFREG || uint64(st.Dev) != wantDevice {
		return st, errors.Join(ErrOrdinaryObject, err)
	}
	return st, nil
}

func sameOrdinaryFile(a, b unix.Stat_t) bool {
	return a.Dev == b.Dev && a.Ino == b.Ino
}

func ordinaryLeaf(parent int, name string, flags int, mode uint32) (int, error) {
	for {
		fd, err := unix.Openat2(parent, name, &unix.OpenHow{
			Flags: uint64(flags | unix.O_CLOEXEC | unix.O_NOFOLLOW | unix.O_NOCTTY | unix.O_NONBLOCK),
			Mode:  uint64(mode), Resolve: underRoot,
		})
		if !errors.Is(err, unix.EINTR) {
			return fd, err
		}
	}
}

func (p ordinaryPath) verifyNamed(parent int, leaf string, expected unix.Stat_t) error {
	fd, err := openat(parent, leaf, leafFlags, underRoot)
	if err != nil {
		return errors.Join(ErrOrdinaryObject, err)
	}
	defer unix.Close(fd)
	st, err := ordinaryRegular(fd, p.root.id.device)
	if err != nil || !sameOrdinaryFile(st, expected) {
		return errors.Join(ErrOrdinaryObject, err)
	}
	return nil
}

// OpenWrite never supplies O_TRUNC to name resolution. An existing target
// is classified first, and any truncation and seek affect only the confirmed
// descriptor. It returns that fd directly for streaming and preallocation;
// it does not copy data or hold a shared flush/content lock during streaming.
func (g *OrdinaryGate) OpenWrite(ctx context.Context, absolute string, opts OrdinaryWrite) (file *os.File, err error) {
	if opts.FileMode == 0 {
		opts.FileMode = 0744
	}
	if opts.DirMode == 0 {
		opts.DirMode = 0744
	}
	if opts.Offset < 0 || opts.Offset > maxObjectSize || opts.Truncate && opts.Offset != 0 || opts.Exclusive && opts.Offset != 0 {
		return nil, ErrOrdinaryOffset
	}
	if opts.FileMode&^os.FileMode(0777) != 0 || opts.FileMode&0600 != 0600 || opts.FileMode&0022 != 0 ||
		opts.DirMode&^os.FileMode(0777) != 0 || opts.DirMode&0700 != 0700 || opts.DirMode&0022 != 0 {
		return nil, ErrOrdinaryPath
	}
	err = g.use(ctx, absolute, false, func(p ordinaryPath) error {
		parent, leaf, err := p.leaf(ctx, opts.MakeParents && opts.Offset == 0, uint32(opts.DirMode))
		if err != nil {
			return err
		}
		defer unix.Close(parent)
		if err := flockContext(ctx, parent); err != nil {
			return err
		}
		defer unix.Flock(parent, unix.LOCK_UN)
		known, err := openat(parent, leaf, leafFlags, underRoot)
		fd := -1
		var expected unix.Stat_t
		if errors.Is(err, unix.ENOENT) {
			if opts.Offset != 0 {
				return ErrOrdinaryOffset
			}
			fd, err = ordinaryLeaf(parent, leaf, unix.O_RDWR|unix.O_CREAT|unix.O_EXCL, uint32(opts.FileMode))
		} else if err == nil {
			defer unix.Close(known)
			expected, err = ordinaryRegular(known, p.root.id.device)
			if err != nil {
				return err
			}
			if opts.Exclusive {
				return unix.EEXIST
			}
			fd, err = ordinaryLeaf(parent, leaf, unix.O_RDWR, 0)
		}
		if err != nil {
			return err
		}
		opened := os.NewFile(uintptr(fd), absolute)
		keep := false
		defer func() {
			if !keep {
				_ = opened.Close()
			}
		}()
		observed, err := ordinaryRegular(fd, p.root.id.device)
		if err != nil || expected.Ino != 0 && !sameOrdinaryFile(expected, observed) {
			return errors.Join(ErrOrdinaryObject, err)
		}
		if observed.Size < opts.Offset {
			return ErrOrdinaryOffset
		}
		if err := p.verifyNamed(parent, leaf, observed); err != nil {
			return err
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		if opts.Truncate {
			if err := opened.Truncate(0); err != nil {
				return err
			}
		}
		if _, err := opened.Seek(opts.Offset, io.SeekStart); err != nil {
			return err
		}
		keep, file = true, opened
		return nil
	})
	return file, err
}

// OpenRead obtains the exact ordinary inode, rejecting outside roots, symlink
// and magic-link traversal, directory/mount substitution, and hard links.
func (g *OrdinaryGate) OpenRead(ctx context.Context, absolute string) (file *os.File, err error) {
	err = g.use(ctx, absolute, false, func(p ordinaryPath) error {
		parent, leaf, err := p.leaf(ctx, false, 0)
		if err != nil {
			return err
		}
		defer unix.Close(parent)
		known, err := openat(parent, leaf, leafFlags, underRoot)
		if err != nil {
			return err
		}
		defer unix.Close(known)
		expected, err := ordinaryRegular(known, p.root.id.device)
		if err != nil {
			return err
		}
		fd, err := ordinaryLeaf(parent, leaf, unix.O_RDONLY, 0)
		if err != nil {
			return err
		}
		st, err := ordinaryRegular(fd, p.root.id.device)
		if err != nil || !sameOrdinaryFile(expected, st) {
			_ = unix.Close(fd)
			return errors.Join(ErrOrdinaryObject, err)
		}
		if err := p.verifyNamed(parent, leaf, st); err != nil {
			_ = unix.Close(fd)
			return err
		}
		if err := ctx.Err(); err != nil {
			_ = unix.Close(fd)
			return err
		}
		file = os.NewFile(uintptr(fd), absolute)
		return nil
	})
	return file, err
}

// Remove is idempotent on a missing ordinary name. It moves only within its
// verified parent, never overwrites quarantine, and refuses to unlink any
// different inode. An interrupted or conflicting quarantine is not swept
// automatically: unlike retained retirement there is no durable record
// allowing a later call to prove its old identity.
func (g *OrdinaryGate) Remove(ctx context.Context, absolute string) error {
	return g.use(ctx, absolute, false, func(p ordinaryPath) error {
		parent, leaf, err := p.leaf(ctx, false, 0)
		if errors.Is(err, unix.ENOENT) {
			return nil
		}
		if err != nil {
			return err
		}
		defer unix.Close(parent)
		if err := flockContext(ctx, parent); err != nil {
			return err
		}
		defer unix.Flock(parent, unix.LOCK_UN)
		cold := ordinaryQuarantine + sum(leaf)
		if fd, err := openat(parent, cold, leafFlags, underRoot); !errors.Is(err, unix.ENOENT) {
			if err == nil {
				_ = unix.Close(fd)
			}
			return errors.Join(ErrOrdinaryRemove, err)
		}
		held, err := openat(parent, leaf, leafFlags, underRoot)
		if errors.Is(err, unix.ENOENT) {
			return nil
		}
		if err != nil {
			return err
		}
		defer unix.Close(held)
		expected, err := ordinaryRegular(held, p.root.id.device)
		if err != nil {
			return err
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		if err := unix.Renameat2(parent, leaf, parent, cold, unix.RENAME_NOREPLACE); err != nil {
			return errors.Join(ErrOrdinaryRemove, err)
		}
		if err := p.verifyNamed(parent, cold, expected); err != nil {
			return errors.Join(ErrOrdinaryRemove, err)
		}
		if fd, err := openat(parent, leaf, leafFlags, underRoot); !errors.Is(err, unix.ENOENT) {
			if err == nil {
				_ = unix.Close(fd)
			}
			return errors.Join(ErrOrdinaryRemove, err)
		}
		if err := unix.Unlinkat(parent, cold, 0); err != nil {
			return errors.Join(ErrOrdinaryRemove, err)
		}
		return nil
	})
}

// ScanStat validates one point without walking an untrusted pathname. Missing
// entries below an admitted root report ENOENT; other roots are not absence.
func (g *OrdinaryGate) ScanStat(ctx context.Context, absolute string) (info os.FileInfo, err error) {
	err = g.use(ctx, absolute, true, func(p ordinaryPath) error {
		var fd int
		var err error
		if p.rel == "" {
			fd, err = p.reopen()
		} else {
			parent, leaf, err := p.leaf(ctx, false, 0)
			if err != nil {
				return err
			}
			defer unix.Close(parent)
			fd, err = openat(parent, leaf, leafFlags, underRoot)
			if err != nil {
				return err
			}
		}
		if err != nil {
			return err
		}
		f := os.NewFile(uintptr(fd), absolute)
		defer f.Close()
		st, err := ordinaryStat(fd)
		if err != nil || uint64(st.Dev) != p.root.id.device {
			return errors.Join(ErrOrdinaryObject, err)
		}
		info, err = f.Stat()
		return err
	})
	return info, err
}

// OpenScanDir lets an ordinary importer enumerate held directory descriptors.
// The caller should ask ScanStat/OpenScanDir for each child before reporting
// it, skip ErrReservedPath, and never fall back to filepath.Walk on refusal.
func (g *OrdinaryGate) OpenScanDir(ctx context.Context, absolute string) (file *os.File, err error) {
	err = g.use(ctx, absolute, true, func(p ordinaryPath) error {
		fd, err := p.directory(ctx, p.rel, false, 0)
		if err != nil {
			return err
		}
		file = os.NewFile(uintptr(fd), absolute)
		return nil
	})
	return file, err
}
