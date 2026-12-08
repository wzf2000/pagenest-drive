//go:build !linux

package application

import (
	"errors"
	"os"
)

func redisAnchorDirectoryGuard(os.FileInfo) error {
	return errors.New("Redis graceful lock checkpoints currently require Linux anchor guards")
}
func redisAnchorFileGuard(os.FileInfo) error {
	return errors.New("Redis graceful lock checkpoints currently require Linux anchor guards")
}
func redisAnchorOpen(string, int) (*os.File, error) {
	return nil, errors.New("Redis graceful lock checkpoints currently require Linux anchor guards")
}
