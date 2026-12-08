//go:build ext_upload_trace

package uploadtrace

import (
	"bytes"
	"context"
	"errors"
	"io"
	"strconv"
	"strings"
	"testing"
)

type testCloser struct {
	calls int
	err   error
}

func (c *testCloser) Close() error {
	c.calls++
	return c.err
}

func prepare(t *testing.T) *Trace {
	t.Helper()
	ctx := context.Background()
	if FromContext(ctx) != nil {
		t.Fatal("unexpected ambient upload trace")
	}
	trace := Start()
	if FromContext(trace.WithUpload(ctx)) != trace {
		t.Fatal("trace missing in write context")
	}
	trace.BeginOpen()
	trace.EndOpen()
	return trace
}

func checkHeader(t *testing.T, trace *Trace, expectedBytes int64, last bool) {
	t.Helper()
	value, ok := trace.Header(expectedBytes, last)
	if !ok {
		t.Fatal("completed exact request omitted its header")
	}
	keys := strings.Fields("v total_us setup_us open_us copy_us read_us write_us close_us commit_us read_calls write_calls bytes")
	parts := strings.Split(value, ",")
	if len(parts) != len(keys) {
		t.Fatal("unexpected field count")
	}
	numbers := make(map[string]int64)
	for i, part := range parts {
		key, number, ok := strings.Cut(part, "=")
		if !ok || key != keys[i] {
			t.Fatalf("unexpected field key at %d", i)
		}
		parsed, err := strconv.ParseInt(number, 10, 64)
		if err != nil || parsed < 0 || strconv.FormatInt(parsed, 10) != number {
			t.Fatalf("noncanonical numeric field %s", key)
		}
		numbers[key] = parsed
	}
	if numbers["v"] != 1 || numbers["bytes"] != expectedBytes || numbers["read_calls"] < 1 || (expectedBytes > 0 && numbers["write_calls"] < 1) {
		t.Fatal("header does not match the completed copy")
	}
	if numbers["copy_us"] < numbers["read_us"]+numbers["write_us"] ||
		numbers["total_us"] < numbers["setup_us"]+numbers["open_us"]+numbers["copy_us"]+numbers["close_us"]+numbers["commit_us"] {
		t.Fatal("phase timings do not fit their respective envelopes")
	}
	if !last && numbers["commit_us"] != 0 {
		t.Fatal("nonfinal part reported completion work")
	}
}

func TestCompletedRawCopy(t *testing.T) {
	for _, tc := range []struct {
		name, payload string
		last          bool
	}{
		{name: "nonfinal", payload: strings.Repeat("data", 32000)},
		{name: "final", payload: "final bytes", last: true},
		{name: "empty-final", last: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			trace := prepare(t)
			var dst bytes.Buffer
			expected := int64(len(tc.payload))
			// An intentionally beyond-length byte must not enter the output.
			n, err := trace.Copy(&dst, io.LimitReader(strings.NewReader(tc.payload+"!"), expected))
			if err != nil || n != expected || dst.String() != tc.payload {
				t.Fatal("timed copy did not preserve bytes or limit")
			}
			if _, ok := trace.Header(expected, tc.last); ok {
				t.Fatal("emitted header before fd close")
			}
			closer := &testCloser{}
			trace.Close(closer)
			if closer.calls != 1 {
				t.Fatal("instrumented close must close exactly once")
			}
			if tc.last {
				trace.BeginCommit()
				if _, ok := trace.Header(expected, true); ok {
					t.Fatal("emitted header before commit finished")
				}
				trace.EndCommit()
			}
			checkHeader(t, trace, expected, tc.last)
			if _, ok := trace.Header(expected+1, tc.last); ok {
				t.Fatal("emitted header for an unexpected byte count")
			}
			if _, ok := trace.Header(expected, !tc.last); ok {
				t.Fatal("emitted header for wrong final-part status")
			}
		})
	}
}

type shortWriter struct{}

func (shortWriter) Write(p []byte) (int, error) { return len(p) - 1, nil }

func TestSuppressIncompleteOrFailedCopy(t *testing.T) {
	trace := prepare(t)
	n, err := trace.Copy(shortWriter{}, strings.NewReader("bytes"))
	if n != 4 || !errors.Is(err, io.ErrShortWrite) {
		t.Fatal("short write was not propagated")
	}
	closer := &testCloser{}
	trace.Close(closer)
	if closer.calls != 1 {
		t.Fatal("copy failure must still close the file")
	}
	if _, ok := trace.Header(n, false); ok {
		t.Fatal("failed copy exposed timing")
	}
	trace = prepare(t)
	_, err = trace.Copy(io.Discard, strings.NewReader("bytes"))
	if err != nil {
		t.Fatal(err)
	}
	closer = &testCloser{err: errors.New("file close failed")}
	trace.Close(closer)
	if closer.calls != 1 {
		t.Fatal("failed close was not attempted")
	}
	if _, ok := trace.Header(5, false); ok {
		t.Fatal("failed close exposed timing")
	}
}

func TestKeepSizeOutcomeIsSupplemental(t *testing.T) {
	for _, tc := range []struct {
		attempt bool
		success bool
		want    string
	}{
		{},
		{attempt: true, success: true, want: "allocated"},
		{attempt: true, want: "fallback"},
	} {
		trace := Start()
		trace.WithUpload(context.Background())
		trace.BeginOpen()
		if tc.attempt {
			trace.RecordKeepSize(tc.success)
		}
		if trace.KeepSizeHeader() != "" {
			t.Fatal("outcome exposed before successful copy and close")
		}
		trace.EndOpen()
		if _, err := trace.Copy(io.Discard, strings.NewReader("bytes")); err != nil {
			t.Fatal(err)
		}
		trace.Close(&testCloser{})
		checkHeader(t, trace, 5, false)
		if trace.KeepSizeHeader() != tc.want {
			t.Fatalf("unexpected outcome %q; want %q", trace.KeepSizeHeader(), tc.want)
		}
	}
}
