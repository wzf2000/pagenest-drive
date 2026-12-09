package application

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/wzf2000/pagenest-drive/pkg/cache"
	"github.com/wzf2000/pagenest-drive/pkg/filemanager/lock"
)

const fileLockCheckpointKey = "ext:graceful-file-locks:v1"

// The file lock snapshot and upload sessions must share one memory-cache file.
// Redis is deliberately excluded: process-local locks are not distributed locks.
func restoreFileLockCheckpoint(kv cache.Driver, ls lock.LockSystem) error {
	mem, ok := kv.(*cache.MemoStore)
	if !ok {
		return nil
	}
	if err := mem.RestoreError(); err != nil {
		return err
	}
	value, exists := mem.Get(fileLockCheckpointKey)
	if !exists {
		return nil // Older checkpoints cannot reconstruct locks they never saved.
	}
	if ls == nil {
		return errors.New("master file-lock checkpoint cannot be loaded in slave mode")
	}
	data, ok := value.([]byte)
	if !ok {
		return errors.New("invalid file-lock checkpoint value type")
	}
	if err := lock.Restore(ls, time.Now(), data); err != nil {
		return err
	}
	return mem.Delete(fileLockCheckpointKey)
}

func consumeMemoryCheckpoint(kv cache.Driver) error {
	if mem, ok := kv.(*cache.MemoStore); ok {
		if err := mem.ConsumeCheckpoint(); err != nil {
			return fmt.Errorf("failed to consume validated memory checkpoint: %w", err)
		}
	}
	return nil
}

func saveFileLockCheckpoint(kv cache.Driver, ls lock.LockSystem) error {
	if _, ok := kv.(*cache.MemoStore); !ok {
		return nil
	}
	data, err := lock.Snapshot(ls, time.Now())
	if err != nil {
		return fmt.Errorf("refusing inconsistent file-lock checkpoint: %w", err)
	}
	return kv.Set(fileLockCheckpointKey, data, 0)
}

type shutdownSteps struct {
	stopScheduling       func() <-chan struct{}
	shutdownHTTP         func(context.Context) error
	shutdownDependencies func(context.Context) error
	persist              func() error
	closeDatabase        func() error
}

// An expired grace period is not evidence of quiescence. In that case neither
// checkpoint nor DB close is allowed while requests/jobs may still be writing.
func drainAndCheckpoint(ctx context.Context, steps shutdownSteps) error {
	cronDone := steps.stopScheduling()
	if err := steps.shutdownHTTP(ctx); err != nil {
		return fmt.Errorf("HTTP requests did not drain: %w", err)
	}
	select {
	case <-cronDone:
	case <-ctx.Done():
		return fmt.Errorf("cron jobs did not drain: %w", ctx.Err())
	}
	drained := make(chan error, 1)
	go func() { drained <- steps.shutdownDependencies(ctx) }()
	select {
	case err := <-drained:
		if err != nil {
			return fmt.Errorf("background writers did not drain: %w", err)
		}
	case <-ctx.Done():
		return fmt.Errorf("background writers did not drain: %w", ctx.Err())
	}
	if err := ctx.Err(); err != nil {
		return fmt.Errorf("grace period expired before checkpoint: %w", err)
	}
	// Once quiescence is established, close DB even if persistence fails.
	return errors.Join(steps.persist(), steps.closeDatabase())
}
