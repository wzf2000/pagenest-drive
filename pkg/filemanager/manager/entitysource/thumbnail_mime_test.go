package entitysource

import (
	"bytes"
	"image"
	"image/jpeg"
	"image/png"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strconv"
	"testing"

	"github.com/cloudreve/Cloudreve/v4/inventory/types"
	"github.com/cloudreve/Cloudreve/v4/pkg/hashid"
)

type thumbnailMIMETestEntity struct {
	resetRequestTestEntity
	entityType types.EntityType
	size       int64
}

func (e thumbnailMIMETestEntity) ID() int                { return 1 }
func (e thumbnailMIMETestEntity) Size() int64            { return e.size }
func (e thumbnailMIMETestEntity) Type() types.EntityType { return e.entityType }

type thumbnailMIMETestDetector struct{}

func (thumbnailMIMETestDetector) TypeByName(string) string { return "image/jpeg" }

func TestLocalThumbnailMIMEUsesStoredImageBytes(t *testing.T) {
	var imagePNG, imageJPEG bytes.Buffer
	img := image.NewGray(image.Rect(0, 0, 2, 1))
	if err := png.Encode(&imagePNG, img); err != nil {
		t.Fatal(err)
	}
	if err := jpeg.Encode(&imageJPEG, img, nil); err != nil {
		t.Fatal(err)
	}
	unknown := []byte("unrecognized cover bytes")
	pngBytes, jpegBytes := imagePNG.Bytes(), imageJPEG.Bytes()
	hasher, err := hashid.New("synthetic thumbnail MIME test")
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name, urlName, method, rangeHeader, header, wantType string
		entityType                                           types.EntityType
		speed                                                int64
		stored, wantBody                                     []byte
		status                                               int
	}{
		{"new PNG", "sample.jpg._thumb", "GET", "", "", "image/png", types.EntityTypeThumbnail, 0, pngBytes, pngBytes, 200},
		{"cached PNG", "sample.jpg.jpg", "GET", "", "", "image/png", types.EntityTypeThumbnail, 0, pngBytes, pngBytes, 200},
		{"cached JPEG", "sample.jpg.jpg", "GET", "", "", "image/jpeg", types.EntityTypeThumbnail, 0, jpegBytes, jpegBytes, 200},
		{"HEAD", "sample.jpg.jpg", "HEAD", "", "", "image/png", types.EntityTypeThumbnail, 0, pngBytes, nil, 200},
		{"range", "sample.jpg.jpg", "GET", "bytes=2-7", "", "image/png", types.EntityTypeThumbnail, 0, pngBytes, pngBytes[2:8], 206},
		{"limited", "sample.jpg.jpg", "GET", "", "", "image/png", types.EntityTypeThumbnail, 1024 * 1024, pngBytes, pngBytes, 200},
		{"unknown cover", "sample.jpg.jpg", "GET", "", "", "application/octet-stream", types.EntityTypeThumbnail, 0, unknown, unknown, 200},
		{"ordinary source", "sample.jpg", "GET", "", "", "image/jpeg", types.EntityTypeVersion, 0, pngBytes, pngBytes, 200},
		{"explicit header", "sample.jpg.jpg", "GET", "", "application/octet-stream", "application/octet-stream", types.EntityTypeThumbnail, 0, pngBytes, pngBytes, 200},
	} {
		t.Run(tc.name, func(t *testing.T) {
			file, err := os.CreateTemp(t.TempDir(), "entity-*")
			if err != nil {
				t.Fatal(err)
			}
			defer file.Close()
			if _, err = file.Write(tc.stored); err != nil {
				t.Fatal(err)
			}
			if _, err = file.Seek(0, io.SeekStart); err != nil {
				t.Fatal(err)
			}
			source := testLocalSource(file)
			source.pos = 0
			source.e = thumbnailMIMETestEntity{entityType: tc.entityType, size: int64(len(tc.stored))}
			source.mime, source.hasher = thumbnailMIMETestDetector{}, hasher
			defer source.Close()
			req := httptest.NewRequest(tc.method, "/"+tc.urlName, nil)
			if tc.rangeHeader != "" {
				req.Header.Set("Range", tc.rangeHeader)
			}
			w := httptest.NewRecorder()
			if tc.header != "" {
				w.Header().Set("Content-Type", tc.header)
			}
			source.Serve(w, req, WithDisplayName(tc.urlName), WithSpeedLimit(tc.speed))
			if w.Code != tc.status || w.Header().Get("Content-Type") != tc.wantType || !bytes.Equal(w.Body.Bytes(), tc.wantBody) {
				t.Fatalf("status=%d content-type=%q body bytes=%d", w.Code, w.Header().Get("Content-Type"), w.Body.Len())
			}
			wantLength := len(tc.stored)
			if tc.status == http.StatusPartialContent {
				wantLength = len(tc.wantBody)
				if got := w.Header().Get("Content-Range"); got != "bytes 2-7/"+strconv.Itoa(len(tc.stored)) {
					t.Fatalf("Content-Range=%q", got)
				}
			}
			if tc.speed > 0 {
				if _, ok := source.rsc.(lrs); !ok {
					t.Fatal("response no longer uses the rate-limited reader")
				}
			}
			if got := w.Header().Get("Content-Length"); got != strconv.Itoa(wantLength) {
				t.Fatalf("Content-Length=%q, want %d", got, wantLength)
			}
		})
	}
}
