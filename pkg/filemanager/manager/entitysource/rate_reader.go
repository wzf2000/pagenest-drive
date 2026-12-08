package entitysource

import (
	"context"
	"io"
	"mime/multipart"
	"time"
)

type localDownloadTokenBucket interface {
	Take(int64) time.Duration
}

// localDownloadRateReader preserves juju/ratelimit's read-then-take behavior
// and only changes how an HTTP request waits for its reserved tokens.
type localDownloadRateReader struct {
	reader io.Reader
	bucket localDownloadTokenBucket
	// Serve and its local limited body both run on the owning handler
	// goroutine. A pointer to the source's context slot also covers readers
	// opened before Serve or reopened by a Range seek within Serve.
	requestContext *context.Context
}

func (r *localDownloadRateReader) Read(p []byte) (int, error) {
	ctx := *r.requestContext
	if ctx != nil {
		if err := ctx.Err(); err != nil {
			return 0, err
		}
	}
	n, readErr := r.reader.Read(p)
	if n <= 0 {
		return n, readErr
	}
	if ctx != nil {
		if err := ctx.Err(); err != nil {
			return 0, err
		}
	}
	wait := r.bucket.Take(int64(n))
	if wait > 0 {
		if ctx == nil {
			// Non-HTTP callers retain the legacy blocking wait.
			time.Sleep(wait)
		} else {
			timer := time.NewTimer(wait)
			defer timer.Stop()
			select {
			case <-ctx.Done():
				return 0, ctx.Err()
			case <-timer.C:
			}
		}
	}
	if ctx != nil {
		if err := ctx.Err(); err != nil {
			return 0, err
		}
	}
	return n, readErr
}

// A local limited multipart response writes in the handler goroutine. There
// is no producer to retain the file, wait after a failed response write, or
// race the source's Close when the parent handler returns.
func writeLocalLimitedRanges(ctx context.Context, writer *multipart.Writer, source io.ReadSeeker, ranges []httpRange, contentType string, size int64) error {
	for _, ra := range ranges {
		if err := ctx.Err(); err != nil {
			return err
		}
		part, err := writer.CreatePart(ra.mimeHeader(contentType, size))
		if err != nil {
			return err
		}
		if _, err := source.Seek(ra.start, io.SeekStart); err != nil {
			return err
		}
		if _, err := io.CopyN(part, source, ra.length); err != nil {
			return err
		}
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	return writer.Close()
}
