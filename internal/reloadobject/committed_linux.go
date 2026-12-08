//go:build linux

package reloadobject

import (
	"context"
	"errors"
	"os"

	"golang.org/x/sys/unix"
)

// OpenCommitted opens the exact ordinary read descriptor for an already
// authorized live committed object. The caller must independently prove that
// authority and exclude concurrent mutation; the configured storage root and
// a canonical locator alone do not grant access. No quarantined object is a
// readable substitute, and no writer proof, file creation, or mutation is
// performed here.
func (s *StorageRoot) OpenCommitted(ctx context.Context, loc Locator, expectedSize int64) (*os.File, error) {
	known, err := ForSessionKey(loc.SessionKey)
	if err != nil || known != loc {
		return nil, ErrLocator
	}
	if ctx == nil || expectedSize < 0 || expectedSize > maxObjectSize {
		return nil, ErrObjectIdentity
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	root, ns, err := s.acquire()
	if err != nil {
		return nil, err
	}
	defer unix.Close(root)
	defer unix.Close(ns)
	if err := s.visible(root, ns); err != nil {
		return nil, err
	}
	a := &anchored{storage: s, ns: ns, live: loc.SessionKey + ".bin", cold: ".retiring-" + loc.SessionKey}
	before, cold, err := a.pair()
	if err != nil {
		return nil, err
	}
	defer before.close()
	defer cold.close()
	if cold.present() {
		return nil, ErrQuarantine
	}
	if !before.present() || before.identity.Size != expectedSize {
		return nil, ErrObjectIdentity
	}
	fd, err := openat(ns, a.live, unix.O_RDONLY|unix.O_NOFOLLOW|unix.O_CLOEXEC|unix.O_NONBLOCK|unix.O_NOCTTY, underRoot)
	if err != nil {
		return nil, errors.Join(ErrObjectIdentity, err)
	}
	keep := false
	defer func() {
		if !keep {
			_ = unix.Close(fd)
		}
	}()
	var st unix.Stat_t
	err = unix.Fstat(fd, &st)
	if err != nil || st.Mode != unix.S_IFREG|0600 || st.Uid != uint32(unix.Geteuid()) || st.Nlink != 1 ||
		(FileIdentity{Device: uint64(st.Dev), Inode: uint64(st.Ino), Size: st.Size}) != before.identity {
		return nil, errors.Join(ErrObjectIdentity, err)
	}
	after, afterCold, err := a.pair()
	if err != nil {
		return nil, err
	}
	defer after.close()
	defer afterCold.close()
	if afterCold.present() {
		return nil, ErrQuarantine
	}
	if !after.present() || after.identity != before.identity {
		return nil, ErrObjectIdentity
	}
	if err := s.visible(root, ns); err != nil {
		return nil, err
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	file := os.NewFile(uintptr(fd), loc.RelativeKey)
	if file == nil {
		return nil, ErrObjectIdentity
	}
	keep = true
	return file, nil
}
