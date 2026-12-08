//go:build ext_upload_trace

// Package uploadtrace is an isolated-build diagnostic for one synchronous
// authenticated local raw upload. It records durations and counts, not inputs.
package uploadtrace

import (
	"context"
	"fmt"
	"io"
	"time"
)

const Enabled = true
const ResponseHeader = "X-EXT-Upload-Server-Timing"
const KeepSizeResponseHeader = "X-EXT-Upload-Keep-Size"

type phase uint8

const (
	invalid phase = iota
	started
	enteringUpload
	opening
	opened
	copied
	closed
	committing
	committed
)

type contextKey struct{}

type keepSizeOutcome uint8

const (
	keepSizeNotAttempted keepSizeOutcome = iota
	keepSizeAllocated
	keepSizeFallback
)

// Trace is request-local and only called synchronously. A failed or incomplete
// lifecycle does not emit an observation. Expand neither use nor storage.
type Trace struct {
	keepSize                                      keepSizeOutcome
	phase                                         phase
	start, phaseStart                             time.Time
	setup, open, copy, read, write, close, commit time.Duration
	readCalls, writeCalls, bytes                  int64
}

func Start() *Trace { return &Trace{phase: started, start: time.Now()} }

func FromContext(ctx context.Context) *Trace {
	trace, _ := ctx.Value(contextKey{}).(*Trace)
	return trace
}

func (t *Trace) WithUpload(ctx context.Context) context.Context {
	if !t.move(started, enteringUpload) {
		return ctx
	}
	withTrace := context.WithValue(ctx, contextKey{}, t)
	t.setup = time.Since(t.start)
	return withTrace
}

func (t *Trace) move(from, to phase) bool {
	if t.phase != from {
		t.phase = invalid
		return false
	}
	t.phase = to
	return true
}

func (t *Trace) BeginOpen() {
	if t.move(enteringUpload, opening) {
		t.phaseStart = time.Now()
	}
}

func (t *Trace) EndOpen() {
	if t.move(opening, opened) {
		t.open = time.Since(t.phaseStart)
	}
}

// RecordKeepSize only records the outcome of an actual syscall during open.
// It intentionally stores neither the errno nor any file or request data.
func (t *Trace) RecordKeepSize(succeeded bool) {
	if t.phase != opening || t.keepSize != keepSizeNotAttempted {
		return
	}
	t.keepSize = keepSizeFallback
	if succeeded {
		t.keepSize = keepSizeAllocated
	}
}

// KeepSizeHeader accompanies, but never replaces, the existing valid timing
// header. It returns only the fixed outcome of a completed upload part.
func (t *Trace) KeepSizeHeader() string {
	if t.phase != closed && t.phase != committed {
		return ""
	}
	switch t.keepSize {
	case keepSizeAllocated:
		return "allocated"
	case keepSizeFallback:
		return "fallback"
	default:
		return ""
	}
}

type timedReader struct {
	r io.Reader
	t *Trace
}

func (r timedReader) Read(p []byte) (int, error) {
	start := time.Now()
	n, err := r.r.Read(p)
	r.t.read += time.Since(start)
	r.t.readCalls++
	return n, err
}

type timedWriter struct {
	w io.Writer
	t *Trace
}

func (w timedWriter) Write(p []byte) (int, error) {
	start := time.Now()
	n, err := w.w.Write(p)
	w.t.write += time.Since(start)
	w.t.writeCalls++
	w.t.bytes += int64(n)
	return n, err
}

func (t *Trace) Copy(dst io.Writer, src io.Reader) (int64, error) {
	if t.phase != opened {
		t.phase = invalid
		return io.Copy(dst, src)
	}
	// UploadRequest hides zero-copy source capabilities, so the normal
	// os.File.ReadFrom already falls back to a generic 32 KiB copy. The timed
	// wrappers take that same generic path directly, adding clocks per call;
	// these timings must not substitute for the uninstrumented benchmark.
	start := time.Now()
	n, err := io.Copy(timedWriter{w: dst, t: t}, timedReader{r: src, t: t})
	t.copy = time.Since(start)
	if err != nil || t.bytes != n {
		t.phase = invalid
	} else {
		t.phase = copied
	}
	return n, err
}

// Close preserves the existing deferred close behavior: always close once,
// and do not return its error, but omit the observation if close failed.
func (t *Trace) Close(dst io.Closer) {
	start := time.Now()
	err := dst.Close()
	elapsed := time.Since(start)
	if err != nil {
		t.phase = invalid
	} else if t.move(copied, closed) {
		t.close = elapsed
	}
}

func (t *Trace) BeginCommit() {
	if t.move(closed, committing) {
		t.phaseStart = time.Now()
	}
}

func (t *Trace) EndCommit() {
	if t.move(committing, committed) {
		t.commit = time.Since(t.phaseStart)
	}
}

func (t *Trace) Header(expectedBytes int64, last bool) (string, bool) {
	wantPhase := closed
	if last {
		wantPhase = committed
	}
	if t.phase != wantPhase || expectedBytes < 0 || t.bytes != expectedBytes || t.readCalls == 0 || (t.bytes > 0 && t.writeCalls == 0) {
		return "", false
	}
	total := time.Since(t.start)
	return fmt.Sprintf("v=1,total_us=%d,setup_us=%d,open_us=%d,copy_us=%d,read_us=%d,write_us=%d,close_us=%d,commit_us=%d,read_calls=%d,write_calls=%d,bytes=%d",
		total.Microseconds(), t.setup.Microseconds(), t.open.Microseconds(), t.copy.Microseconds(),
		t.read.Microseconds(), t.write.Microseconds(), t.close.Microseconds(), t.commit.Microseconds(),
		t.readCalls, t.writeCalls, t.bytes), true
}
