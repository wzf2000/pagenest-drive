//go:build !ext_upload_trace

package uploadtrace

import (
	"context"
	"testing"
)

func TestReleaseTracingDisabled(t *testing.T) {
	ctx := context.Background()
	if Enabled || Start() != nil || FromContext(ctx) != nil {
		t.Fatal("release build enabled upload tracing")
	}
	var trace *Trace
	if trace.WithUpload(ctx) != ctx {
		t.Fatal("release build changed the request context")
	}
	if value, ok := trace.Header(0, true); value != "" || ok {
		t.Fatal("release build exposed upload timing")
	}
	trace.RecordKeepSize(true)
	if trace.KeepSizeHeader() != "" {
		t.Fatal("release build exposed reservation timing proof")
	}
}
