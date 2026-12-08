package entitysource

import (
	"context"
	"io"
	"mime/multipart"
)

const unlimitedRangeScratchMax = 32 * 1024

// unlimitedLocalRangeReader caps each part and checks cancellation around each
// read. It does not expose the source's WriterTo or change its cursor behavior.
type unlimitedLocalRangeReader struct {
	ctx   context.Context
	limit io.LimitedReader
}

func (r *unlimitedLocalRangeReader) Read(p []byte) (int, error) {
	if err := r.ctx.Err(); err != nil {
		return 0, err
	}
	n, readErr := r.limit.Read(p)
	if err := r.ctx.Err(); err != nil {
		return 0, err
	}
	return n, readErr
}

// writeUnlimitedLocalRanges is called only for an unlimited, local multipart
// body. The handler owns the source throughout; HEAD does not call this code.
func writeUnlimitedLocalRanges(ctx context.Context, writer *multipart.Writer, source io.ReadSeeker, ranges []httpRange, contentType string, size int64) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	// Match the old small-part allocation bound without paying it for every
	// part. Allocate lazily, so a header/seek failure or zero-body reply need
	// not allocate any copy scratch.
	var scratchSize int64
	for _, ra := range ranges {
		if ra.length > scratchSize {
			scratchSize = ra.length
			if scratchSize >= unlimitedRangeScratchMax {
				scratchSize = unlimitedRangeScratchMax
				break
			}
		}
	}
	var (
		scratchPtr *[]byte
		scratch    []byte
	)
	defer func() {
		if scratchPtr != nil {
			putCopyBuffer(scratchPtr)
		}
	}()
	reader := unlimitedLocalRangeReader{ctx: ctx, limit: io.LimitedReader{R: source}}
	// Keep ReaderFrom hidden, so io.CopyBuffer always uses the bounded scratch.
	var destination writerOnly
	for _, ra := range ranges {
		if err := ctx.Err(); err != nil {
			return err
		}
		part, err := writer.CreatePart(ra.mimeHeader(contentType, size))
		if err != nil {
			return err
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		if _, err := source.Seek(ra.start, io.SeekStart); err != nil {
			return err
		}
		if ra.length <= 0 {
			continue
		}
		if scratch == nil {
			scratchPtr, scratch = getCopyBuffer(scratchSize)
		}
		reader.limit.N = ra.length
		destination.Writer = part
		n, err := io.CopyBuffer(&destination, &reader, scratch)
		if n != ra.length {
			if err == nil {
				err = io.EOF // Same early-EOF contract as io.CopyN.
			}
			return err
		}
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	return writer.Close()
}
