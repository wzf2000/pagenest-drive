package entitysource

import (
	"bytes"
	"context"
	"io"
	"mime"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/cloudreve/Cloudreve/v4/ent"
	"github.com/cloudreve/Cloudreve/v4/inventory/types"
	"github.com/cloudreve/Cloudreve/v4/pkg/boolset"
	"github.com/cloudreve/Cloudreve/v4/pkg/filemanager/driver"
	"github.com/cloudreve/Cloudreve/v4/pkg/filemanager/fs"
	"github.com/cloudreve/Cloudreve/v4/pkg/hashid"
	"github.com/cloudreve/Cloudreve/v4/pkg/logging"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type localPoolTestEntity struct {
	fs.Entity
	id     int
	size   int64
	source string
}

func (e *localPoolTestEntity) ID() int               { return e.id }
func (e *localPoolTestEntity) Size() int64           { return e.size }
func (e *localPoolTestEntity) Source() string        { return e.source }
func (e *localPoolTestEntity) Type() types.EntityType { return types.EntityTypeVersion }

type localPoolTestHandler struct {
	driver.Handler
}

func (h *localPoolTestHandler) Open(_ context.Context, path string) (*os.File, error) {
	return os.Open(path)
}

func (h *localPoolTestHandler) Capabilities() *driver.Capabilities {
	features := &boolset.BooleanSet{}
	boolset.Sets(map[driver.HandlerCapability]bool{
		driver.HandlerCapabilityInboundGet: true,
	}, features)
	return &driver.Capabilities{StaticFeatures: features}
}

type staticMimeDetector struct{}

func (staticMimeDetector) TypeByName(string) string { return "application/octet-stream" }

type recordingReaderFromWriter struct {
	*httptest.ResponseRecorder
	readFromCalls int
	readFromBytes int64
}

func (w *recordingReaderFromWriter) ReadFrom(r io.Reader) (int64, error) {
	w.readFromCalls++
	n, err := io.Copy(w.ResponseRecorder, r)
	w.readFromBytes += n
	return n, err
}

func newTestLocalEntitySource(t *testing.T, payload []byte) *entitySource {
	t.Helper()
	path := filepath.Join(t.TempDir(), "payload.bin")
	require.NoError(t, os.WriteFile(path, payload, 0o600))

	hasher, err := hashid.New("pool-test-salt")
	require.NoError(t, err)

	return &entitySource{
		e: &localPoolTestEntity{
			id:     17,
			size:   int64(len(payload)),
			source: path,
		},
		handler: &localPoolTestHandler{},
		policy:  &ent.StoragePolicy{Type: types.PolicyTypeLocal},
		hasher:  hasher,
		l:       logging.NewConsoleLogger(logging.LevelError),
		mime:    staticMimeDetector{},
		o:       &EntitySourceOptions{Ctx: context.Background(), DisplayName: "payload.bin"},
	}
}

func TestUnlimitedLocalServeUsesReaderFromZeroCopyAndRange(t *testing.T) {
	payload := bytes.Repeat([]byte("0123456789abcdef"), 64) // 1KB (> shortSeekBytes)
	src := newTestLocalEntitySource(t, payload)
	defer src.Close()

	// Full download directly against io.ReaderFrom ResponseWriter.
	rw := &recordingReaderFromWriter{ResponseRecorder: httptest.NewRecorder()}
	req := httptest.NewRequest(http.MethodGet, "https://download.example.com/file", nil)
	src.Serve(rw, req, WithContext(req.Context()), WithSpeedLimit(0))

	assert.Equal(t, http.StatusOK, rw.Code)
	assert.Equal(t, 1, rw.readFromCalls)
	assert.Equal(t, int64(len(payload)), rw.readFromBytes)
	assert.Equal(t, payload, rw.Body.Bytes())

	// Single range beyond shortSeekBytes (reopens *os.File and uses ReaderFrom).
	require.NoError(t, src.Close())
	src2 := newTestLocalEntitySource(t, payload)
	defer src2.Close()

	rw2 := &recordingReaderFromWriter{ResponseRecorder: httptest.NewRecorder()}
	req2 := httptest.NewRequest(http.MethodGet, "https://download.example.com/file", nil)
	req2.Header.Set("Range", "bytes=600-699")
	src2.Serve(rw2, req2, WithContext(req2.Context()), WithSpeedLimit(0))

	assert.Equal(t, http.StatusPartialContent, rw2.Code)
	assert.Equal(t, 1, rw2.readFromCalls)
	assert.Equal(t, payload[600:700], rw2.Body.Bytes())
}

type ginZeroCopyRecorder struct {
	gin.ResponseWriter
	inner       *recordingReaderFromWriter
	headerOnly  bool
	writtenFlag bool
}

func (g *ginZeroCopyRecorder) Header() http.Header { return g.inner.Header() }
func (g *ginZeroCopyRecorder) WriteHeader(code int) {
	g.inner.Code = code
}
func (g *ginZeroCopyRecorder) WriteHeaderNow() { g.headerOnly = true }
func (g *ginZeroCopyRecorder) Written() bool     { return g.writtenFlag }
func (g *ginZeroCopyRecorder) Write(p []byte) (int, error) {
	g.writtenFlag = true
	return g.inner.Write(p)
}
func (g *ginZeroCopyRecorder) Unwrap() http.ResponseWriter { return g.inner }

func TestUnlimitedLocalServeUnwrapsGinWhenUncompressedAndSkipsWhenGzipped(t *testing.T) {
	payload := []byte("abcdefghijklmnopqrstuvwxyz012345")

	// Uncompressed gin.ResponseWriter unwraps to underlying io.ReaderFrom.
	src1 := newTestLocalEntitySource(t, payload)
	defer src1.Close()
	inner1 := &recordingReaderFromWriter{ResponseRecorder: httptest.NewRecorder()}
	gw1 := &ginZeroCopyRecorder{inner: inner1}
	req1 := httptest.NewRequest(http.MethodGet, "https://download.example.com/file", nil)
	src1.Serve(gw1, req1, WithContext(req1.Context()))
	assert.True(t, gw1.headerOnly)
	assert.Equal(t, 1, inner1.readFromCalls)
	assert.Equal(t, payload, inner1.Body.Bytes())

	// Pre-set Content-Encoding: gzip must NOT unwrap past gzip encoder.
	src2 := newTestLocalEntitySource(t, payload)
	defer src2.Close()
	inner2 := &recordingReaderFromWriter{ResponseRecorder: httptest.NewRecorder()}
	gw2 := &ginZeroCopyRecorder{inner: inner2}
	gw2.Header().Set("Content-Encoding", "gzip")
	req2 := httptest.NewRequest(http.MethodGet, "https://download.example.com/file", nil)
	src2.Serve(gw2, req2, WithContext(req2.Context()))
	assert.Equal(t, 0, inner2.readFromCalls, "must never bypass Content-Encoding wrapper")
	assert.Equal(t, payload, inner2.Body.Bytes())
}

func TestMultipartRangesAndRateLimitedServeWithBufferPool(t *testing.T) {
	payload := bytes.Repeat([]byte("0123456789"), 20) // 200 bytes

	// Unlimited multipart range copy reuses buffer pool and emits exact parts.
	srcUnlimited := newTestLocalEntitySource(t, payload)
	defer srcUnlimited.Close()
	rec1 := httptest.NewRecorder()
	req1 := httptest.NewRequest(http.MethodGet, "https://download.example.com/multi", nil)
	req1.Header.Set("Range", "bytes=0-9,25-34")
	srcUnlimited.Serve(rec1, req1, WithContext(req1.Context()))
	assert.Equal(t, http.StatusPartialContent, rec1.Code)
	_, params1, err := mime.ParseMediaType(rec1.Header().Get("Content-Type"))
	require.NoError(t, err)
	mr1 := multipart.NewReader(rec1.Body, params1["boundary"])
	p1, err := mr1.NextPart()
	require.NoError(t, err)
	b1, err := io.ReadAll(p1)
	require.NoError(t, err)
	assert.Equal(t, payload[0:10], b1)
	p2, err := mr1.NextPart()
	require.NoError(t, err)
	b2, err := io.ReadAll(p2)
	require.NoError(t, err)
	assert.Equal(t, payload[25:35], b2)

	// Rate-limited multipart range copy also works cleanly with pooled scratch buffer.
	srcLimited := newTestLocalEntitySource(t, payload)
	defer srcLimited.Close()
	rec2 := httptest.NewRecorder()
	req2 := httptest.NewRequest(http.MethodGet, "https://download.example.com/limited-multi", nil)
	req2.Header.Set("Range", "bytes=1-4,10-15")
	start := time.Now()
	srcLimited.Serve(rec2, req2, WithContext(req2.Context()), WithSpeedLimit(100000))
	assert.Less(t, time.Since(start), 2*time.Second)
	assert.Equal(t, http.StatusPartialContent, rec2.Code)
	_, params2, err := mime.ParseMediaType(rec2.Header().Get("Content-Type"))
	require.NoError(t, err)
	mr2 := multipart.NewReader(rec2.Body, params2["boundary"])
	lp1, err := mr2.NextPart()
	require.NoError(t, err)
	lb1, err := io.ReadAll(lp1)
	require.NoError(t, err)
	assert.Equal(t, payload[1:5], lb1)
	lp2, err := mr2.NextPart()
	require.NoError(t, err)
	lb2, err := io.ReadAll(lp2)
	require.NoError(t, err)
	assert.Equal(t, payload[10:16], lb2)

	// Unused import guard check if mime pkg evolves: verify copyNWithPool truncation error.
	n, copyErr := copyNWithPool(io.Discard, strings.NewReader("abc"), 5)
	assert.Equal(t, int64(3), n)
	assert.ErrorIs(t, copyErr, io.EOF)
}
