//go:build !linux || !go1.24

package entitysource

import (
	"context"
	"os"
)

// The retained descriptor guard is not available on these platforms.
// Never substitute a raw local path or a network URL for a pathless source.
func OpenGuardedMediaDescriptor(context.Context, EntitySource) (*os.File, error) {
	return nil, ErrGuardedMediaInput
}

func StageGuardedMediaInput(context.Context, EntitySource, string, string, int64) (string, func() error, error) {
	return "", nil, ErrGuardedMediaInput
}
