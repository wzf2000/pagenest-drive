//go:build linux && ext_upload_keep_size

package local

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"

	"github.com/wzf2000/pagenest-drive/ent"
	"github.com/wzf2000/pagenest-drive/inventory/types"
	"github.com/wzf2000/pagenest-drive/pkg/filemanager/fs"
	"github.com/wzf2000/pagenest-drive/pkg/filemanager/uploadtrace"
	"github.com/wzf2000/pagenest-drive/pkg/logging"
	"github.com/wzf2000/pagenest-drive/pkg/request"
)

func keepSizeTestDriver() *Driver {
	return &Driver{
		Policy: &ent.StoragePolicy{Type: types.PolicyTypeLocal, Settings: &types.PolicySetting{
			PreAllocate: true, ChunkSize: keepSizeMaxChunkBytes,
		}},
		l: logging.NewConsoleLogger(logging.LevelError),
	}
}

func keepSizeRawRequest(t *testing.T, path string, source io.Reader, length int64) (*fs.UploadRequest, request.LimitReaderCloser) {
	t.Helper()
	r := http.Request{Header: make(http.Header), Body: io.NopCloser(source)}
	r.Header.Set("Content-Length", strconv.FormatInt(length, 10))
	body, size, err := request.SniffContentLength(&r)
	if err != nil || size != length {
		t.Fatalf("fixture Content-Length gate: size=%d err=%v", size, err)
	}
	return &fs.UploadRequest{Props: &fs.UploadProps{SavePath: path, Size: length}, Mode: fs.ModeOverwrite, File: body}, body
}

func keepSizeStub(t *testing.T, ctx, requestCtx context.Context, length int64, allocate func(int, uint32, int64, int64) error) context.Context {
	t.Helper()
	withChunk := WithKeepSizeFirstLocalChunk(ctx, requestCtx, length)
	marker, ok := withChunk.Value(firstRawChunkKeepSizeKey{}).(firstRawChunkKeepSize)
	if !ok {
		t.Fatal("test needs an eligible marker")
	}
	marker.allocate = allocate
	return context.WithValue(ctx, firstRawChunkKeepSizeKey{}, marker)
}

func checkKeepSizeSyscall(t *testing.T, fd int, flags uint32, offset, length, want int64) {
	t.Helper()
	var st syscall.Stat_t
	if err := syscall.Fstat(fd, &st); err != nil {
		t.Fatal(err)
	}
	if flags != fallocKeepSize || offset != 0 || length != want || st.Size != 0 {
		t.Fatalf("reserve must act after O_TRUNC on exactly the first chunk: flags=%#x offset=%d len=%d logical=%d", flags, offset, length, st.Size)
	}
}

func keepSizeAssertFile(t *testing.T, path, want string) {
	t.Helper()
	got, err := os.ReadFile(path)
	if err != nil || string(got) != want {
		t.Fatalf("wrong exact output: size=%d want=%d err=%v", len(got), len(want), err)
	}
}

func TestKeepSizeFirstChunkRetryAndLengthVisibility(t *testing.T) {
	d := keepSizeTestDriver()
	path := filepath.Join(t.TempDir(), "only-object")
	if err := os.WriteFile(path, []byte("stale body that must be truncated"), 0o600); err != nil {
		t.Fatal(err)
	}
	const expected = int64(8)
	ctx := context.Background()
	allocations, reservations := 0, 0
	marked := keepSizeStub(t, ctx, ctx, expected, func(fd int, mode uint32, off, length int64) error {
		allocations++
		checkKeepSizeSyscall(t, fd, mode, off, length, expected)
		err := syscall.Fallocate(fd, mode, off, length)
		if err == nil {
			reservations++
			checkKeepSizeSyscall(t, fd, mode, off, length, expected)
		}
		return err
	})
	// As in the real service, the driver returns successful io.Copy on a short
	// EOF and the outer raw-body Count rejects that request. KEEP_SIZE must not
	// manufacture trailing zeros or change the count on which that gate relies.
	req, body := keepSizeRawRequest(t, path, strings.NewReader("short"), expected)
	if err := d.Put(marked, req); err != nil || body.Count() != 5 {
		t.Fatalf("short input changed semantics: count=%d err=%v", body.Count(), err)
	}
	keepSizeAssertFile(t, path, "short")
	req, body = keepSizeRawRequest(t, path, strings.NewReader("retry123ignored"), expected)
	if err := d.Put(marked, req); err != nil || body.Count() != expected {
		t.Fatalf("retry changed semantics: count=%d err=%v", body.Count(), err)
	}
	keepSizeAssertFile(t, path, "retry123")
	if allocations != 2 {
		t.Fatalf("first-part reserve attempts=%d want 2", allocations)
	}
	if reservations != 2 {
		t.Logf("%d/2 Linux reservations succeeded on this filesystem; fallback bytes independently verified", reservations)
	}
}

type keepSizeErrorReader func([]byte) (int, error)

func (f keepSizeErrorReader) Read(p []byte) (int, error) { return f(p) }

func TestKeepSizeFallbackAndBodyErrors(t *testing.T) {
	for _, allocErr := range []error{syscall.ENOSPC, syscall.EOPNOTSUPP} {
		t.Run(allocErr.Error(), func(t *testing.T) {
			d, ctx, path := keepSizeTestDriver(), context.Background(), filepath.Join(t.TempDir(), "only-object")
			calls := 0
			marked := keepSizeStub(t, ctx, ctx, 8, func(fd int, mode uint32, off, length int64) error {
				calls++
				checkKeepSizeSyscall(t, fd, mode, off, length, 8)
				return allocErr
			})
			req, _ := keepSizeRawRequest(t, path, strings.NewReader("fallback"), 8)
			if err := d.Put(marked, req); err != nil {
				t.Fatalf("reservation failure must not prevent normal copy: %v", err)
			}
			keepSizeAssertFile(t, path, "fallback")
			readErr := errors.New("synthetic read failed")
			body := io.MultiReader(strings.NewReader("abc"), keepSizeErrorReader(func([]byte) (int, error) { return 0, readErr }))
			req, counted := keepSizeRawRequest(t, path, body, 8)
			if err := d.Put(marked, req); !errors.Is(err, readErr) || counted.Count() != 3 {
				t.Fatalf("copy error/count must survive allocation failure: %v / %d", err, counted.Count())
			}
			keepSizeAssertFile(t, path, "abc")
			if calls != 2 {
				t.Fatalf("calls=%d want 2", calls)
			}
		})
	}
}

func TestKeepSizeCanceledRawRequestUsesOrdinaryBodySemantics(t *testing.T) {
	ctx := context.Background()
	raw, cancel := context.WithCancel(ctx)
	defer cancel()
	marked := keepSizeStub(t, ctx, raw, 8, func(int, uint32, int64, int64) error {
		t.Fatal("canceled request should not allocate")
		return nil
	})
	cancel()
	path := filepath.Join(t.TempDir(), "only-object")
	req, counted := keepSizeRawRequest(t, path, keepSizeErrorReader(func([]byte) (int, error) {
		return 0, raw.Err()
	}), 8)
	if err := keepSizeTestDriver().Put(marked, req); !errors.Is(err, context.Canceled) || counted.Count() != 0 {
		t.Fatalf("expected the original body cancellation, got %v / %d", err, counted.Count())
	}
	keepSizeAssertFile(t, path, "")
}

func TestKeepSizeApplicability(t *testing.T) {
	ctx := context.Background()
	for _, n := range []int64{-1, 0, keepSizeMaxChunkBytes + 1} {
		if got := WithKeepSizeFirstLocalChunk(ctx, ctx, n); got != ctx {
			t.Fatalf("outside bounds accepted: %d", n)
		}
	}
	if got := WithKeepSizeFirstLocalChunk(ctx, ctx, keepSizeMaxChunkBytes); got == ctx {
		t.Fatal("exact 25 MiB boundary rejected")
	}
	for _, tc := range []struct {
		name   string
		change func(*ent.StoragePolicy, *fs.UploadRequest)
	}{
		{"preallocate-off", func(p *ent.StoragePolicy, _ *fs.UploadRequest) { p.Settings.PreAllocate = false }},
		{"relay", func(p *ent.StoragePolicy, _ *fs.UploadRequest) { p.Settings.Relay = true }},
		{"node", func(p *ent.StoragePolicy, _ *fs.UploadRequest) { p.NodeID = 1 }},
		{"nonlocal", func(p *ent.StoragePolicy, _ *fs.UploadRequest) { p.Type = types.PolicyTypeRemote }},
		{"no-settings", func(p *ent.StoragePolicy, _ *fs.UploadRequest) { p.Settings = nil }},
		{"exceeds-policy", func(p *ent.StoragePolicy, _ *fs.UploadRequest) { p.Settings.ChunkSize = 7 }},
		{"exceeds-file", func(_ *ent.StoragePolicy, r *fs.UploadRequest) { r.Props.Size = 7 }},
		{"later-part", func(_ *ent.StoragePolicy, r *fs.UploadRequest) { r.Offset = 8 }},
		{"no-overwrite", func(_ *ent.StoragePolicy, r *fs.UploadRequest) { r.Mode = fs.ModeNone }},
		{"import", func(_ *ent.StoragePolicy, r *fs.UploadRequest) { r.ImportFrom = &fs.PhysicalObject{} }},
		{"seekable-body", func(_ *ent.StoragePolicy, r *fs.UploadRequest) { r.Seeker = strings.NewReader("ignored") }},
		{"non-http-body", func(_ *ent.StoragePolicy, r *fs.UploadRequest) { r.File = io.NopCloser(strings.NewReader("ignored")) }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			d := keepSizeTestDriver()
			out, err := os.CreateTemp(t.TempDir(), "object")
			if err != nil {
				t.Fatal(err)
			}
			defer out.Close()
			info, err := out.Stat()
			if err != nil {
				t.Fatal(err)
			}
			req, _ := keepSizeRawRequest(t, out.Name(), strings.NewReader("12345678"), 8)
			defer req.Close()
			tc.change(d.Policy, req)
			marked := keepSizeStub(t, ctx, ctx, 8, func(int, uint32, int64, int64) error {
				t.Fatal("inapplicable writer allocated")
				return nil
			})
			reserveFirstChunkKeepSize(marked, d.Policy, req, out, info)
		})
	}
}

func TestKeepSizeConcurrentDistinctPaths(t *testing.T) {
	d, dir := keepSizeTestDriver(), t.TempDir()
	for i := 0; i < 8; i++ {
		t.Run(strconv.Itoa(i), func(t *testing.T) {
			t.Parallel()
			ctx := context.Background()
			length := int64(32 + i)
			path, payload := filepath.Join(dir, fmt.Sprintf("part-%d", i)), strings.Repeat(strconv.Itoa(i), int(length))
			calls := 0
			marked := keepSizeStub(t, ctx, ctx, length, func(fd int, mode uint32, off, n int64) error {
				calls++
				checkKeepSizeSyscall(t, fd, mode, off, n, length)
				return nil
			})
			req, _ := keepSizeRawRequest(t, path, strings.NewReader(payload), length)
			if err := d.Put(marked, req); err != nil || calls != 1 {
				t.Fatalf("distinct writer did not retain own marker: err=%v calls=%d", err, calls)
			}
			keepSizeAssertFile(t, path, payload)
		})
	}
}

func TestKeepSizeTracedPutReportsActualOutcome(t *testing.T) {
	if !uploadtrace.Enabled {
		t.Skip("requires ext_upload_trace as well")
	}
	for _, tc := range []struct {
		allocErr error
		outcome  string
	}{
		{outcome: "allocated"},
		{allocErr: syscall.ENOSPC, outcome: "fallback"},
	} {
		t.Run(tc.outcome, func(t *testing.T) {
			ctx, path := context.Background(), filepath.Join(t.TempDir(), "only-object")
			trace := uploadtrace.Start()
			marked := keepSizeStub(t, ctx, ctx, 8, func(fd int, mode uint32, off, length int64) error {
				checkKeepSizeSyscall(t, fd, mode, off, length, 8)
				return tc.allocErr
			})
			req, _ := keepSizeRawRequest(t, path, strings.NewReader("evidence"), 8)
			if err := keepSizeTestDriver().Put(trace.WithUpload(marked), req); err != nil {
				t.Fatal(err)
			}
			if _, ok := trace.Header(8, false); !ok || trace.KeepSizeHeader() != tc.outcome {
				t.Fatalf("valid copy did not retain fixed reservation outcome %q", tc.outcome)
			}
			keepSizeAssertFile(t, path, "evidence")
		})
	}
}
