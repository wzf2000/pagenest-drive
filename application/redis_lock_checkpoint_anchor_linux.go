//go:build linux

package application

import (
	"errors"
	"os"
	"syscall"
)

func redisAnchorDirectoryGuard(info os.FileInfo) error {
	stat, ok := info.Sys().(*syscall.Stat_t)
	if !ok || !info.IsDir() || info.Mode().Perm()&0022 != 0 || stat.Uid != uint32(os.Geteuid()) {
		return errors.New("Redis lock anchor directory must be owned by this user and not group/other writable")
	}
	return nil
}

func redisAnchorFileGuard(info os.FileInfo) error {
	stat, ok := info.Sys().(*syscall.Stat_t)
	if !ok || !info.Mode().IsRegular() || info.Mode().Perm() != 0600 || stat.Uid != uint32(os.Geteuid()) || stat.Nlink != 1 {
		return errors.New("Redis lock anchor must be an owned, single-link regular file with mode 0600")
	}
	return nil
}

func redisAnchorOpen(path string, flags int) (*os.File, error) {
	fd, err := syscall.Open(path, flags|syscall.O_NOFOLLOW|syscall.O_CLOEXEC, 0600)
	if err != nil {
		return nil, err
	}
	return os.NewFile(uintptr(fd), path), nil
}
