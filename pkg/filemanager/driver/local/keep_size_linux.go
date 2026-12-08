//go:build linux && ext_upload_keep_size

package local

import (
	"context"
	"os"
	"syscall"

	"github.com/cloudreve/Cloudreve/v4/ent"
	"github.com/cloudreve/Cloudreve/v4/inventory/types"
	"github.com/cloudreve/Cloudreve/v4/pkg/filemanager/fs"
	"github.com/cloudreve/Cloudreve/v4/pkg/filemanager/uploadtrace"
	"github.com/cloudreve/Cloudreve/v4/pkg/request"
)

const KeepSizeFirstChunkEnabled = true
const keepSizeMaxChunkBytes int64 = 25 << 20
const fallocKeepSize uint32 = 0x01 // Linux FALLOC_FL_KEEP_SIZE.

type firstRawChunkKeepSizeKey struct{}

type firstRawChunkKeepSize struct {
	length  int64
	request context.Context
	// Package-private test seam. The production marker never sets this.
	allocate func(fd int, mode uint32, off, length int64) error
}

// WithKeepSizeFirstLocalChunk is only for LocalUpload after it validates the
// authenticated, non-relayed first raw chunk's declared length. requestCtx is
// the raw net/http context so cancellation remains observable even if Gin
// does not delegate its context methods. No other upload calls set this key.
func WithKeepSizeFirstLocalChunk(ctx, requestCtx context.Context, length int64) context.Context {
	if length <= 0 || length > keepSizeMaxChunkBytes || requestCtx == nil || requestCtx.Err() != nil {
		return ctx
	}
	return context.WithValue(ctx, firstRawChunkKeepSizeKey{}, firstRawChunkKeepSize{length: length, request: requestCtx})
}

func reserveFirstChunkKeepSize(ctx context.Context, policy *ent.StoragePolicy, file *fs.UploadRequest, out *os.File, stat os.FileInfo) {
	chunk, ok := ctx.Value(firstRawChunkKeepSizeKey{}).(firstRawChunkKeepSize)
	if !ok || chunk.length <= 0 || chunk.length > keepSizeMaxChunkBytes ||
		chunk.request == nil || chunk.request.Err() != nil || ctx.Err() != nil {
		return
	}
	if policy == nil || policy.Type != types.PolicyTypeLocal || policy.NodeID != 0 || policy.Settings == nil ||
		!policy.Settings.PreAllocate || policy.Settings.Relay || chunk.length > policy.Settings.ChunkSize ||
		file.Mode != fs.ModeOverwrite || file.Offset != 0 || file.ImportFrom != nil || file.Seeker != nil ||
		file.Props == nil || chunk.length > file.Props.Size || !stat.Mode().IsRegular() || stat.Size() != 0 {
		return
	}
	if body, ok := file.File.(request.LimitReaderCloser); !ok || body.Count() != 0 {
		return
	}

	// Keep the previous O_TRUNC and EOF semantics, including retries and short
	// reads. This only attempts to reserve extents before the existing copy.
	// All reservation errors (including ENOSPC) defer to ordinary write errors;
	// no retry, fsync, or visibility/durability guarantee is added.
	allocate := chunk.allocate
	if allocate == nil {
		allocate = syscall.Fallocate
	}
	err := allocate(int(out.Fd()), fallocKeepSize, 0, chunk.length)
	if uploadtrace.Enabled {
		if trace := uploadtrace.FromContext(ctx); trace != nil {
			trace.RecordKeepSize(err == nil)
		}
	}
}
