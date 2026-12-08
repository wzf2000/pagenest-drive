//go:build !ext_upload_trace

package uploadtrace

import (
	"context"
	"io"
)

const Enabled = false
const ResponseHeader = "X-EXT-Upload-Server-Timing"
const KeepSizeResponseHeader = "X-EXT-Upload-Keep-Size"

// The release build has no timing, context lookup or response header.
// Enabled lets callers compile out all diagnostic branches.
type Trace struct{}

func (*Trace) RecordKeepSize(bool)    {}
func (*Trace) KeepSizeHeader() string { return "" }

func Start() *Trace                                             { return nil }
func FromContext(context.Context) *Trace                        { return nil }
func (*Trace) WithUpload(ctx context.Context) context.Context   { return ctx }
func (*Trace) BeginOpen()                                       {}
func (*Trace) EndOpen()                                         {}
func (*Trace) Copy(dst io.Writer, src io.Reader) (int64, error) { return io.Copy(dst, src) }
func (*Trace) Close(dst io.Closer)                              { _ = dst.Close() }
func (*Trace) BeginCommit()                                     {}
func (*Trace) EndCommit()                                       {}
func (*Trace) Header(int64, bool) (string, bool)                { return "", false }
