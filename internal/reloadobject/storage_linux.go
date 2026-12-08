//go:build linux

package reloadobject

import (
	"context"
	"errors"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"golang.org/x/sys/unix"
)

var (
	ErrStorageRoot     = errors.New("retained-upload storage root is not the exact private directory")
	ErrObjectIdentity  = errors.New("retained-upload object identity, type, or size differs")
	ErrWriterExclusion = errors.New("retained-upload writer exclusion is not established")
	ErrQuarantine      = errors.New("unexpected entry in retained-upload quarantine; preserved")
)

const maxObjectSize int64 = 1<<53 - 1

// StorageIdentity binds a configured root and its direct, same-mount reserved
// directory. Match it when opening a second handle for the same storage.
type StorageIdentity struct {
	Device, RootInode, NamespaceInode uint64
}

// FileIdentity is deliberately not a path. A persisted comparison digest
// should also include the validated locator to bind the file to its session.
type FileIdentity struct {
	Device, Inode uint64
	Size          int64
}

// Observation is either a live exact inode or the zero value (both names
// proven absent). Ambiguous states always return an error, not an observation.
type Observation struct {
	Present  bool
	Identity FileIdentity
}

// WriterProof verifies the live application claim and exclusive ownership of
// this exact entry. It is checked several times, including after taking the
// namespace flock and just before mutation. The caller must hold its actual
// lease for the whole operation: a nil-returning callback alone is not a lock.
// For retirement/absence the proof must also confirm the post-commit claim.
// Unrelated filesystem writers must never have access to the reserved subtree;
// neither this callback nor flock defends against a rogue same-UID/root writer.
type WriterProof func(context.Context, Locator) error

// CommittedIdentityProof checks an observed validated inode against the
// durable, opaque physical witness for this exact committed locator. It must
// return nil only on an exact match and must not mutate SQL or filesystem state.
// It may be invoked more than once and must not call back into StorageRoot.
type CommittedIdentityProof func(context.Context, Locator, FileIdentity) error

// StorageRoot is tied to opened descriptors, not just a pathname. Close may
// run concurrently; operations which already captured both descriptors may
// finish, but no new operation can acquire them.
type StorageRoot struct {
	mu        sync.Mutex
	path      string
	id        StorageIdentity
	root, ns  int
	available bool
}

func validRoot(path string) bool {
	return filepath.IsAbs(path) && filepath.Clean(path) == path && path != "/" && !strings.ContainsAny(path, "\x00\\")
}

const (
	noSymlinks = unix.RESOLVE_NO_SYMLINKS | unix.RESOLVE_NO_MAGICLINKS
	underRoot  = noSymlinks | unix.RESOLVE_BENEATH | unix.RESOLVE_NO_XDEV
	dirFlags   = unix.O_RDONLY | unix.O_DIRECTORY | unix.O_NOFOLLOW | unix.O_CLOEXEC
	leafFlags  = unix.O_PATH | unix.O_NOFOLLOW | unix.O_CLOEXEC
)

func openat(dir int, name string, flags, resolve uint64) (int, error) {
	for {
		fd, err := unix.Openat2(dir, name, &unix.OpenHow{Flags: flags, Resolve: resolve})
		if err == nil {
			return fd, nil
		}
		if !errors.Is(err, unix.EINTR) {
			return -1, err
		}
	}
}

func privateDir(fd int) (unix.Stat_t, error) {
	var st unix.Stat_t
	if err := unix.Fstat(fd, &st); err != nil {
		return st, errors.Join(ErrStorageRoot, err)
	}
	if st.Mode != unix.S_IFDIR|0700 || st.Uid != uint32(unix.Geteuid()) || st.Dev == 0 || st.Ino == 0 {
		return st, ErrStorageRoot
	}
	return st, nil
}

func openStorage(path string, provision bool, expected ...StorageIdentity) (*StorageRoot, error) {
	if !validRoot(path) || len(expected) > 1 || provision && len(expected) != 0 {
		return nil, ErrStorageRoot
	}
	root, err := openat(unix.AT_FDCWD, path, dirFlags, noSymlinks)
	if err != nil {
		return nil, errors.Join(ErrStorageRoot, err)
	}
	ns := -1
	keep := false
	defer func() {
		if !keep {
			_ = unix.Close(root)
			if ns >= 0 {
				_ = unix.Close(ns)
			}
		}
	}()
	rootStat, err := privateDir(root)
	if err != nil {
		return nil, err
	}
	if provision {
		if err := unix.Mkdirat(root, Namespace, 0700); err != nil && !errors.Is(err, unix.EEXIST) {
			return nil, errors.Join(ErrStorageRoot, err)
		}
	}
	ns, err = openat(root, Namespace, dirFlags, underRoot)
	if err != nil {
		return nil, errors.Join(ErrStorageRoot, err)
	}
	nsStat, err := privateDir(ns)
	if err != nil || rootStat.Dev != nsStat.Dev {
		return nil, errors.Join(ErrStorageRoot, err)
	}
	id := StorageIdentity{Device: uint64(rootStat.Dev), RootInode: uint64(rootStat.Ino), NamespaceInode: uint64(nsStat.Ino)}
	if len(expected) == 1 && expected[0] != id {
		return nil, ErrStorageRoot
	}
	s := &StorageRoot{path: path, id: id, root: root, ns: ns, available: true}
	if err := s.visible(root, ns); err != nil {
		return nil, err
	}
	if provision {
		if err := unix.Fsync(root); err != nil {
			return nil, errors.Join(ErrStorageRoot, err)
		}
	}
	keep = true
	return s, nil
}

// OpenStorageRoot only opens existing directories. Linux openat2 support is
// required; there is no path-based fallback. With a supplied identity both
// directory inodes and their device must match exactly.
func OpenStorageRoot(path string, expected ...StorageIdentity) (*StorageRoot, error) {
	return openStorage(path, false, expected...)
}

// ProvisionStorageRoot explicitly creates the direct reserved directory on
// a trusted existing private root before workers start. No retire/observe
// operation creates or repairs a directory.
func ProvisionStorageRoot(path string) (*StorageRoot, error) {
	return openStorage(path, true)
}

func (s *StorageRoot) Identity() StorageIdentity {
	if s == nil {
		return StorageIdentity{}
	}
	return s.id
}

func (s *StorageRoot) Close() error {
	if s == nil {
		return ErrStorageRoot
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.available {
		return nil
	}
	s.available = false
	return errors.Join(unix.Close(s.ns), unix.Close(s.root))
}

func (s *StorageRoot) acquire() (root, originalNS int, err error) {
	if s == nil {
		return -1, -1, ErrStorageRoot
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.available {
		return -1, -1, ErrStorageRoot
	}
	root, err = unix.FcntlInt(uintptr(s.root), unix.F_DUPFD_CLOEXEC, 0)
	if err != nil {
		return -1, -1, err
	}
	originalNS, err = unix.FcntlInt(uintptr(s.ns), unix.F_DUPFD_CLOEXEC, 0)
	if err != nil {
		_ = unix.Close(root)
		return -1, -1, err
	}
	return root, originalNS, nil
}

func (s *StorageRoot) visible(root, ns int) error {
	dirs, err := privateDir(root)
	if err != nil || uint64(dirs.Dev) != s.id.Device || uint64(dirs.Ino) != s.id.RootInode {
		return errors.Join(ErrStorageRoot, err)
	}
	nss, err := privateDir(ns)
	if err != nil || uint64(nss.Dev) != s.id.Device || uint64(nss.Ino) != s.id.NamespaceInode {
		return errors.Join(ErrStorageRoot, err)
	}
	// Compare fresh name resolution to the still-open originals. Keeping both
	// originals held also prevents inode reuse from masquerading as equality.
	checkRoot, err := openat(unix.AT_FDCWD, s.path, dirFlags, noSymlinks)
	if err != nil {
		return errors.Join(ErrStorageRoot, err)
	}
	defer unix.Close(checkRoot)
	rs, err := privateDir(checkRoot)
	if err != nil || rs.Dev != dirs.Dev || rs.Ino != dirs.Ino {
		return errors.Join(ErrStorageRoot, err)
	}
	checkNS, err := openat(checkRoot, Namespace, dirFlags, underRoot)
	if err != nil {
		return errors.Join(ErrStorageRoot, err)
	}
	defer unix.Close(checkNS)
	cs, err := privateDir(checkNS)
	if err != nil || cs.Dev != nss.Dev || cs.Ino != nss.Ino {
		return errors.Join(ErrStorageRoot, err)
	}
	return nil
}

func flockContext(ctx context.Context, fd int) error {
	tick := time.NewTicker(10 * time.Millisecond)
	defer tick.Stop()
	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		err := unix.Flock(fd, unix.LOCK_EX|unix.LOCK_NB)
		if err == nil {
			return nil
		}
		if errors.Is(err, unix.EINTR) {
			continue
		}
		if !errors.Is(err, unix.EWOULDBLOCK) {
			return errors.Join(ErrWriterExclusion, err)
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-tick.C:
		}
	}
}

type anchored struct {
	root, ns   int
	storage    *StorageRoot
	ctx        context.Context
	loc        Locator
	proof      WriterProof
	live, cold string
}

func (s *StorageRoot) use(ctx context.Context, loc Locator, proof WriterProof, work func(*anchored) error) error {
	known, err := ForSessionKey(loc.SessionKey)
	if err != nil || known != loc {
		return ErrLocator
	}
	if ctx == nil || proof == nil {
		return ErrWriterExclusion
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	root, originalNS, err := s.acquire()
	if err != nil {
		return err
	}
	defer unix.Close(root)
	defer unix.Close(originalNS)
	if err := s.visible(root, originalNS); err != nil {
		return err
	}
	// A fresh open description is necessary: a dup would share flock ownership.
	ns, err := openat(root, Namespace, dirFlags, underRoot)
	if err != nil {
		return errors.Join(ErrStorageRoot, err)
	}
	defer unix.Close(ns)
	if err := s.visible(root, ns); err != nil {
		return err
	}
	if err := flockContext(ctx, ns); err != nil {
		return err
	}
	defer unix.Flock(ns, unix.LOCK_UN)
	a := &anchored{root: root, ns: ns, storage: s, ctx: ctx, loc: loc, proof: proof,
		live: loc.SessionKey + ".bin", cold: ".retiring-" + loc.SessionKey}
	if err := a.verify(); err != nil {
		return err
	}
	return work(a)
}

func (a *anchored) verify() error {
	if err := a.ctx.Err(); err != nil {
		return err
	}
	if err := a.proof(a.ctx, a.loc); err != nil {
		return errors.Join(ErrWriterExclusion, err)
	}
	return a.storage.visible(a.root, a.ns)
}

// opened retains evidence while names are compared; a value without a
// descriptor denotes only ENOENT on the verified namespace descriptor.
type opened struct {
	identity FileIdentity
	fd       int
}

func (o opened) present() bool { return o.fd >= 0 }
func (o opened) close() {
	if o.present() {
		_ = unix.Close(o.fd)
	}
}

func (a *anchored) read(name string) (opened, error) {
	zero := opened{fd: -1}
	fd, err := openat(a.ns, name, leafFlags, underRoot)
	if errors.Is(err, unix.ENOENT) {
		return zero, nil
	}
	if err != nil {
		return zero, errors.Join(ErrObjectIdentity, err)
	}
	var st unix.Stat_t
	err = unix.Fstat(fd, &st)
	if err != nil || st.Mode != unix.S_IFREG|0600 || st.Uid != uint32(unix.Geteuid()) || st.Nlink != 1 ||
		uint64(st.Dev) != a.storage.id.Device || st.Ino == 0 || st.Size < 0 || st.Size > maxObjectSize {
		_ = unix.Close(fd)
		return zero, errors.Join(ErrObjectIdentity, err)
	}
	return opened{fd: fd, identity: FileIdentity{Device: uint64(st.Dev), Inode: uint64(st.Ino), Size: st.Size}}, nil
}

func (a *anchored) pair() (live, cold opened, err error) {
	live, err = a.read(a.live)
	if err != nil {
		return live, opened{fd: -1}, err
	}
	cold, err = a.read(a.cold)
	if err != nil {
		live.close()
		return opened{fd: -1}, cold, errors.Join(ErrQuarantine, err)
	}
	return live, cold, nil
}

// Observe records precommit identity under trusted exclusive ownership. A
// quarantine entry is disagreement, not a substitute for the live object.
func (s *StorageRoot) Observe(ctx context.Context, loc Locator, expectedSize int64, proof WriterProof) (Observation, error) {
	got := Observation{}
	if expectedSize < 0 || expectedSize > maxObjectSize {
		return got, ErrObjectIdentity
	}
	err := s.use(ctx, loc, proof, func(a *anchored) error {
		live, cold, err := a.pair()
		if err != nil {
			return err
		}
		defer live.close()
		defer cold.close()
		if cold.present() {
			return ErrQuarantine
		}
		if live.present() {
			if live.identity.Size != expectedSize {
				return ErrObjectIdentity
			}
			got = Observation{Present: true, Identity: live.identity}
		}
		if err := a.verify(); err != nil {
			return err
		}
		finalLive, finalCold, err := a.pair()
		if err != nil {
			return err
		}
		defer finalLive.close()
		defer finalCold.close()
		if finalCold.present() || live.present() != finalLive.present() || live.identity != finalLive.identity {
			return ErrObjectIdentity
		}
		return a.storage.visible(a.root, a.ns)
	})
	if err != nil {
		return Observation{}, err
	}
	return got, nil
}

func (a *anchored) absence() error {
	if err := a.verify(); err != nil {
		return err
	}
	live, cold, err := a.pair()
	if err != nil {
		return err
	}
	defer live.close()
	defer cold.close()
	if live.present() || cold.present() {
		return ErrObjectIdentity
	}
	return a.storage.visible(a.root, a.ns)
}

// RetireAfterCommit is the convenience form for a caller that still has the
// original precommit identity. Crash replay from an opaque digest should use
// ReplayAfterCommit instead.
func (s *StorageRoot) RetireAfterCommit(ctx context.Context, loc Locator, expected Observation, proof WriterProof) error {
	if !expected.Present {
		if expected.Identity != (FileIdentity{}) {
			return ErrObjectIdentity
		}
		return s.ReplayAfterCommit(ctx, loc, false, nil, proof)
	}
	id := expected.Identity
	if s == nil || id.Device != s.id.Device || id.Inode == 0 || id.Size < 0 || id.Size > maxObjectSize {
		return ErrObjectIdentity
	}
	match := func(_ context.Context, _ Locator, observed FileIdentity) error {
		if observed != id {
			return ErrObjectIdentity
		}
		return nil
	}
	return s.ReplayAfterCommit(ctx, loc, true, match, proof)
}

// ReplayAfterCommit makes an explicitly committed, unique locator absent. A
// worker only needs the persisted presence bit and a checker for the opaque
// committed identity. It can independently observe an exact live entry or
// an exact quarantine left by a previous attempt. If both names are absent,
// postcommit writer proof plus directory sync is a successful idempotent
// replay. A committed absent marker never authorizes unlink of any object.
//
// The no-replace rename and quarantine identity check ensure that a wrong
// source observed after rename is preserved (under quarantine), not removed.
// We never overwrite an existing name or "restore" a foreign entry. All
// supported writers must cooperate with the private writer exclusion, which
// is the race boundary for the final verify+unlink. A power failure between
// rename, sync and unlink is retried with the same committed observation;
// disagreement preserves both names for diagnosis.
func (s *StorageRoot) ReplayAfterCommit(ctx context.Context, loc Locator, expectedPresent bool, match CommittedIdentityProof, proof WriterProof) error {
	if expectedPresent != (match != nil) {
		return ErrObjectIdentity
	}
	return s.use(ctx, loc, proof, func(a *anchored) error {
		live, cold, err := a.pair()
		if err != nil {
			return err
		}
		defer live.close()
		defer cold.close()
		if !live.present() && !cold.present() {
			// Also establishes durability on retry after a prior unlink without
			// an observed sync acknowledgement.
			if err := unix.Fsync(a.ns); err != nil {
				return err
			}
			return a.absence()
		}
		if !expectedPresent {
			return ErrObjectIdentity
		}
		if live.present() && cold.present() {
			return ErrQuarantine
		}
		candidate := cold
		if live.present() {
			candidate = live
		}
		if err := match(a.ctx, a.loc, candidate.identity); err != nil {
			return errors.Join(ErrObjectIdentity, err)
		}
		if err := a.verify(); err != nil {
			return err
		}
		if live.present() {
			if err := unix.Renameat2(a.ns, a.live, a.ns, a.cold, unix.RENAME_NOREPLACE); err != nil {
				return errors.Join(ErrQuarantine, err)
			}
		}
		if err := unix.Fsync(a.ns); err != nil {
			return err
		}
		if err := a.verify(); err != nil {
			return err
		}
		nowLive, nowCold, err := a.pair()
		if err != nil {
			return err
		}
		defer nowLive.close()
		defer nowCold.close()
		if nowLive.present() || !nowCold.present() || nowCold.identity != candidate.identity {
			return ErrQuarantine
		}
		if err := match(a.ctx, a.loc, nowCold.identity); err != nil {
			return errors.Join(ErrQuarantine, err)
		}
		if err := a.ctx.Err(); err != nil {
			return err
		}
		if err := a.storage.visible(a.root, a.ns); err != nil {
			return err
		}
		if err := unix.Unlinkat(a.ns, a.cold, 0); err != nil {
			return errors.Join(ErrQuarantine, err)
		}
		if err := unix.Fsync(a.ns); err != nil {
			return err
		}
		return a.absence()
	})
}

// VerifyAbsent is the independent, read-only postcommit name observation;
// neither a successful unlink return nor an arbitrary missing path suffices.
func (s *StorageRoot) VerifyAbsent(ctx context.Context, loc Locator, proof WriterProof) error {
	return s.use(ctx, loc, proof, func(a *anchored) error { return a.absence() })
}
