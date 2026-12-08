//go:build !linux || !ext_upload_keep_size

package local

import (
	"context"
	"os"

	"github.com/cloudreve/Cloudreve/v4/ent"
	"github.com/cloudreve/Cloudreve/v4/pkg/filemanager/fs"
)

const KeepSizeFirstChunkEnabled = false

func WithKeepSizeFirstLocalChunk(ctx, _ context.Context, _ int64) context.Context { return ctx }

func reserveFirstChunkKeepSize(context.Context, *ent.StoragePolicy, *fs.UploadRequest, *os.File, os.FileInfo) {
}
