//go:build !linux || !ext_upload_keep_size

package local

import (
	"context"
	"testing"
)

func TestKeepSizeDefaultDoesNotEnableOrMutateContext(t *testing.T) {
	ctx := context.Background()
	if KeepSizeFirstChunkEnabled || WithKeepSizeFirstLocalChunk(ctx, ctx, 25<<20) != ctx {
		t.Fatal("ordinary build must not enable or attach the experiment")
	}
}
