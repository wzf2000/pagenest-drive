package entitysource

import (
	"bytes"
	"context"
	"errors"
	"io"
	"mime"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/wzf2000/pagenest-drive/inventory/types"
	"github.com/wzf2000/pagenest-drive/pkg/hashid"
	"github.com/juju/ratelimit"
)

type observedDownloadWait struct {
	context.Context
	observed chan struct{}
}

func (c observedDownloadWait) Done() <-chan struct{} {
	select {
	case c.observed <- struct{}{}:
	default:
	}
	return c.Context.Done()
}

type fixedDownloadClock struct{}

func (fixedDownloadClock) Now() time.Time { return time.Unix(1, 0) }
func (fixedDownloadClock) Sleep(time.Duration) {
	panic("the cancellable reader must not call the juju clock's blocking sleep")
}

type countedDownloadRead struct {
	io.Reader
	reads int
}

func (r *countedDownloadRead) Read(p []byte) (int, error) {
	r.reads++
	return r.Reader.Read(p)
}

func TestLocalDownloadRateReaderPreservesJujuBurstAndBytes(t *testing.T) {
	ctx := context.Background()
	body := "0123456789abcdef"
	bucket := ratelimit.NewBucketWithRateAndClock(float64(len(body)), int64(len(body)), fixedDownloadClock{})
	out := &localDownloadRateReader{
		reader: strings.NewReader(body), bucket: bucket, requestContext: &ctx,
	}
	scratch := make([]byte, len(body))
	n, err := io.ReadFull(out, scratch)
	if err != nil || n != len(body) || string(scratch) != body || bucket.Available() != 0 {
		t.Fatalf("initial burst n=%d err=%v body=%q tokens=%d", n, err, scratch, bucket.Available())
	}
	n, err = out.Read(scratch)
	if n != 0 || !errors.Is(err, io.EOF) || bucket.Available() != 0 {
		t.Fatalf("EOF consumed tokens or changed error: n=%d err=%v available=%d", n, err, bucket.Available())
	}
}

func TestLocalDownloadRateReaderCancellationBeforeDiskRead(t *testing.T) {
	realContext, cancel := context.WithCancel(context.Background())
	cancel()
	var ctx context.Context = realContext
	bucket := ratelimit.NewBucketWithRateAndClock(16, 16, fixedDownloadClock{})
	file := &countedDownloadRead{Reader: strings.NewReader("not read")}
	out := &localDownloadRateReader{reader: file, bucket: bucket, requestContext: &ctx}
	n, err := out.Read(make([]byte, 16))
	if n != 0 || !errors.Is(err, context.Canceled) || file.reads != 0 || bucket.Available() != 16 {
		t.Fatalf("canceled read reached disk or bucket: n=%d err=%v reads=%d tokens=%d", n, err, file.reads, bucket.Available())
	}
}

type localRateDownloadTestHandler struct {
	resetRequestTestHandler
	path string
}

func (h localRateDownloadTestHandler) Open(_ context.Context, _ string) (*os.File, error) {
	return os.Open(h.path)
}

func newRateDownloadTestSource(t *testing.T, payload []byte) *entitySource {
	t.Helper()
	path := filepath.Join(t.TempDir(), "payload.bin")
	if err := os.WriteFile(path, payload, 0o600); err != nil {
		t.Fatal(err)
	}
	hasher, err := hashid.New("synthetic local rate cancellation test")
	if err != nil {
		t.Fatal(err)
	}
	f := &entitySource{
		e:       thumbnailMIMETestEntity{entityType: types.EntityTypeVersion, size: int64(len(payload))},
		handler: localRateDownloadTestHandler{path: path},
		hasher:  hasher,
		o:       &EntitySourceOptions{Ctx: context.Background()},
	}
	t.Cleanup(func() { _ = f.Close() })
	return f
}

func serveRateDownload(t *testing.T, f *entitySource, method, byteRange string, ctx context.Context, speed int64) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequestWithContext(ctx, method, "/payload.bin", nil)
	if byteRange != "" {
		req.Header.Set("Range", byteRange)
	}
	reply := httptest.NewRecorder()
	reply.Header().Set("Content-Type", "application/octet-stream")
	f.Serve(reply, req, WithContext(context.Background()), WithSpeedLimit(speed))
	return reply
}

// The same test, without deriving entitysource.go, is the negative control.
// The old code ignores raw request cancellation and writes the entire body.
func TestLocalLimitedDownloadCanceledBeforeRead(t *testing.T) {
	payload := []byte("signed, synthetic local payload")
	f := newRateDownloadTestSource(t, payload)
	f.Apply(WithSpeedLimit(64))
	if err := f.resetRequest(); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	reply := serveRateDownload(t, f, http.MethodGet, "", ctx, 64)
	if reply.Code != http.StatusOK || reply.Body.Len() != 0 || f.pos != 0 {
		t.Fatalf("canceled local download read bytes: status=%d body=%d position=%d", reply.Code, reply.Body.Len(), f.pos)
	}
}

func TestLocalLimitedDownloadCancelTokenWaitClosesFile(t *testing.T) {
	f := newRateDownloadTestSource(t, []byte("abc"))
	f.Apply(WithSpeedLimit(1))
	if err := f.resetRequest(); err != nil {
		t.Fatal(err)
	}
	file, ok := f.rsc.(lrs).c.(*os.File)
	if !ok {
		t.Fatal("the local limiter has no owned file")
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	wait := make(chan struct{}, 1)
	req := httptest.NewRequestWithContext(observedDownloadWait{ctx, wait}, http.MethodGet, "/payload.bin", nil)
	reply := httptest.NewRecorder()
	reply.Header().Set("Content-Type", "application/octet-stream")
	done := make(chan error, 1)
	go func() {
		f.Serve(reply, req, WithContext(context.Background()), WithSpeedLimit(1))
		done <- f.Close() // same ownership order as the actual HTTP handler
	}()
	select {
	case <-wait:
	case <-done:
		t.Fatal("handler left without observing a blocked token wait")
	case <-time.After(3 * time.Second):
		cancel()
		<-done
		t.Fatal("did not observe the request waiting on tokens")
	}
	cancel()
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(time.Second):
		// The fixed payload can only incur two seconds of legacy wait.
		// Join the handler before t.Cleanup can touch the same source.
		<-done
		t.Fatal("handler retained its file after cancellation")
	}
	if reply.Code != http.StatusOK || reply.Body.Len() != 0 {
		t.Fatalf("handler unexpectedly sent a canceled body: code=%d bytes=%d", reply.Code, reply.Body.Len())
	}
	if _, err := file.Stat(); !errors.Is(err, os.ErrClosed) {
		t.Fatalf("handler retained file: %v", err)
	}
}

func TestLocalLimitedDownloadRangeAndHeadCompatibility(t *testing.T) {
	payload := []byte("0123456789abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ")
	const speed = 256 // all GET scenarios fit within the initial burst
	get := func(method, byteRange string) *httptest.ResponseRecorder {
		f := newRateDownloadTestSource(t, payload)
		w := serveRateDownload(t, f, method, byteRange, context.Background(), speed)
		if w.Header().Get("Accept-Ranges") != "bytes" || w.Header().Get("ETag") == "" {
			t.Fatalf("range support or ETag missing for %s %s", method, byteRange)
		}
		if method == http.MethodHead {
			var wantPos int64
			if byteRange == "bytes=2-7" {
				wantPos = 2 // retain the legacy single-range short seek
			}
			if w.Body.Len() != 0 || f.pos != wantPos {
				t.Fatalf("HEAD changed body or seek: %s size=%d position=%d", byteRange, w.Body.Len(), f.pos)
			}
		}
		return w
	}
	whole := get(http.MethodGet, "")
	if whole.Code != http.StatusOK || !bytes.Equal(whole.Body.Bytes(), payload) ||
		whole.Header().Get("Content-Length") != strconv.Itoa(len(payload)) {
		t.Fatal("whole limited GET changed")
	}
	total := strconv.Itoa(len(payload))
	for _, method := range []string{http.MethodGet, http.MethodHead} {
		w := get(method, "bytes=2-7")
		if w.Code != http.StatusPartialContent || w.Header().Get("Content-Range") != "bytes 2-7/"+total ||
			w.Header().Get("Content-Length") != "6" {
			t.Fatalf("%s single range headers changed", method)
		}
		if method == http.MethodGet && !bytes.Equal(w.Body.Bytes(), payload[2:8]) {
			t.Fatal("wrong single-range bytes")
		}
	}
	byteRange := "bytes=2-7,16-22"
	want := []struct {
		header string
		body   []byte
	}{{"bytes 2-7/" + total, payload[2:8]}, {"bytes 16-22/" + total, payload[16:23]}}
	response := get(http.MethodGet, byteRange)
	ctype, params, err := mime.ParseMediaType(response.Header().Get("Content-Type"))
	if err != nil || ctype != "multipart/byteranges" || params["boundary"] == "" || response.Code != http.StatusPartialContent ||
		response.Header().Get("Content-Length") != strconv.Itoa(response.Body.Len()) {
		t.Fatalf("multipart GET framing changed: %s %v status=%d", ctype, err, response.Code)
	}
	parts := multipart.NewReader(response.Body, params["boundary"])
	for _, p := range want {
		part, err := parts.NextPart()
		if err != nil {
			t.Fatal(err)
		}
		b, err := io.ReadAll(part)
		if err != nil || part.Header.Get("Content-Range") != p.header ||
			part.Header.Get("Content-Type") != "application/octet-stream" || !bytes.Equal(b, p.body) {
			t.Fatalf("multipart part changed: header=%v read=%v bytes=%q", part.Header, err, b)
		}
	}
	if _, err := parts.NextPart(); !errors.Is(err, io.EOF) {
		t.Fatalf("missing exact multipart terminator: %v", err)
	}
	head := get(http.MethodHead, byteRange)
	ctype, params, err = mime.ParseMediaType(head.Header().Get("Content-Type"))
	if err != nil || ctype != "multipart/byteranges" || params["boundary"] == "" || head.Code != http.StatusPartialContent ||
		head.Header().Get("Content-Length") != response.Header().Get("Content-Length") {
		t.Fatal("multipart HEAD no longer describes GET")
	}
}

func TestLocalLimitedDownloadHeadShortSeekRetainsStaleLengthError(t *testing.T) {
	f := newRateDownloadTestSource(t, []byte("abc"))
	// Model an entity row that still contains the original size after the
	// physical file was truncated. A single-range HEAD must retain the
	// legacy short-seek error instead of emitting a misleading 206.
	f.e = thumbnailMIMETestEntity{entityType: types.EntityTypeVersion, size: 32}
	reply := serveRateDownload(t, f, http.MethodHead, "bytes=10-11", context.Background(), 64)
	if reply.Code != http.StatusRequestedRangeNotSatisfiable {
		t.Fatalf("HEAD of stale length returned %d instead of 416", reply.Code)
	}
}
