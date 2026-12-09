package extract

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func buildScannedTestPDF() []byte {
	return []byte("%PDF-1.4\n1 0 obj\n<< /Type /XObject /Subtype /Image /Filter /DCTDecode /Length 4 >>\nstream\n\xff\xd8\xff\xe0\nendstream\nendobj\n%%EOF\n")
}

func TestNewOCRProviderDisabledZeroOverhead(t *testing.T) {
	prov, err := NewOCRProvider(OCRConfig{Enabled: false, Endpoint: "http://127.0.0.1:9999/ocr"})
	require.NoError(t, err)
	require.Nil(t, prov)

	var called atomic.Int32
	res, err := ExtractWithOptions(context.Background(), "scan.pdf", bytes.NewReader(buildScannedTestPDF()), ExtractOptions{
		OCRResolver: func(context.Context) (OCRProvider, int64) {
			called.Add(1)
			return nil, 0
		},
	})
	require.NoError(t, err)
	require.True(t, res.Skipped)
	require.Equal(t, "empty_or_scanned", res.SkipReason)
	require.Equal(t, int32(1), called.Load())
}

func TestExtractPDFWithHTTPOcrProviderAndFallback(t *testing.T) {
	var ocrCalls atomic.Int32
	var gotAuth string
	var gotFilename string

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ocrCalls.Add(1)
		gotAuth = r.Header.Get("Authorization")
		mr, err := r.MultipartReader()
		require.NoError(t, err)
		part, err := mr.NextPart()
		require.NoError(t, err)
		gotFilename = part.FileName()
		_, _ = io.ReadAll(part)

		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"pages":[{"text":"Scanned Invoice #2026"},{"text":"Total $128.00"}]}`))
	}))
	defer srv.Close()

	prov, err := NewOCRProvider(OCRConfig{
		Enabled:             true,
		Mode:                "http",
		Endpoint:            srv.URL,
		Token:               "ocr-secret-token",
		Timeout:             5 * time.Second,
		MaxPDFBytes:         5 * 1024 * 1024,
		AllowPrivateNetwork: true,
	})
	require.NoError(t, err)

	// 1. Normal text-layer PDF must NOT trigger OCR at all.
	normalPDF := buildTestPDF([][]byte{[]byte("BT (Digital Text Layer) Tj ET")}, false, "")
	normalRes, err := ExtractWithOptions(context.Background(), "digital.pdf", bytes.NewReader(normalPDF), ExtractOptions{
		OCR: prov,
	})
	require.NoError(t, err)
	require.False(t, normalRes.Skipped)
	require.Equal(t, "pdf", normalRes.Extractor)
	require.Equal(t, int32(0), ocrCalls.Load())

	// 2. Scanned image-only PDF invokes OCR and returns searchable text.
	scanRes, err := ExtractWithOptions(context.Background(), "receipt.pdf", bytes.NewReader(buildScannedTestPDF()), ExtractOptions{
		FileID: 42,
		OCR:    prov,
	})
	require.NoError(t, err)
	require.False(t, scanRes.Skipped)
	require.Equal(t, "pdf+ocr", scanRes.Extractor)
	require.Equal(t, "Bearer ocr-secret-token", gotAuth)
	require.Equal(t, "receipt.pdf", gotFilename)
	require.Contains(t, scanRes.Text, "Scanned Invoice #2026")
	require.Contains(t, scanRes.Text, "Total $128.00")
	require.Equal(t, int32(1), ocrCalls.Load())

	// 3. Size cap skips OCR gracefully without failing extraction.
	oversizeRes, err := ExtractWithOptions(context.Background(), "big_scan.pdf", bytes.NewReader(buildScannedTestPDF()), ExtractOptions{
		OCR:         prov,
		MaxOCRBytes: 16,
	})
	require.NoError(t, err)
	require.True(t, oversizeRes.Skipped)
	require.Equal(t, "empty_or_scanned", oversizeRes.SkipReason)
	require.Equal(t, int32(1), ocrCalls.Load())

	// 4. SSRF-blocked endpoint (AllowPrivateNetwork: false) degrades gracefully.
	ssrfProv, err := NewOCRProvider(OCRConfig{
		Enabled:             true,
		Mode:                "http",
		Endpoint:            srv.URL,
		AllowPrivateNetwork: false,
	})
	require.NoError(t, err)
	ssrfRes, err := ExtractWithOptions(context.Background(), "blocked.pdf", bytes.NewReader(buildScannedTestPDF()), ExtractOptions{
		OCR: ssrfProv,
	})
	require.NoError(t, err)
	require.True(t, ssrfRes.Skipped)
	require.Equal(t, "empty_or_scanned", ssrfRes.SkipReason)
	require.Equal(t, int32(1), ocrCalls.Load())
}

func TestHTTPOcrTimeoutAndErrorDegradeGracefully(t *testing.T) {
	slowSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		time.Sleep(150 * time.Millisecond)
		w.WriteHeader(http.StatusInternalServerError)
	}))
	defer slowSrv.Close()

	prov, err := NewOCRProvider(OCRConfig{
		Enabled:             true,
		Mode:                "http",
		Endpoint:            slowSrv.URL,
		Timeout:             40 * time.Millisecond,
		AllowPrivateNetwork: true,
	})
	require.NoError(t, err)

	res, err := ExtractWithOptions(context.Background(), "timeout.pdf", bytes.NewReader(buildScannedTestPDF()), ExtractOptions{
		OCR: prov,
	})
	require.NoError(t, err)
	require.True(t, res.Skipped)
	require.Equal(t, "empty_or_scanned", res.SkipReason)
}

func TestParseControlledOCRCommandAndHelperExecution(t *testing.T) {
	_, _, err := ParseControlledOCRCommand("tesseract {file} stdout; rm -rf /")
	require.ErrorIs(t, err, ErrOCRUnsafeCommand)

	_, _, err = ParseControlledOCRCommand("sh -c 'cat {file}'")
	require.ErrorIs(t, err, ErrOCRUnsafeCommand)

	_, _, err = ParseControlledOCRCommand("ocr-bin {file} | grep foo")
	require.ErrorIs(t, err, ErrOCRUnsafeCommand)

	exe, err := os.Executable()
	require.NoError(t, err)
	t.Setenv("GO_WANT_PAGENEST_OCR_HELPER", "1")

	prov := &CommandOCRProvider{
		Binary:      exe,
		Args:        []string{"-test.run=TestOCRHelperProcess", "{file}"},
		Timeout:     5 * time.Second,
		MaxPDFBytes: 1024 * 1024,
	}
	res, err := ExtractWithOptions(context.Background(), "helper.pdf", bytes.NewReader(buildScannedTestPDF()), ExtractOptions{
		OCR: prov,
	})
	require.NoError(t, err)
	require.False(t, res.Skipped)
	require.Equal(t, "pdf+ocr", res.Extractor)
	require.Contains(t, res.Text, "Command OCR Recognized Text")
}

func TestOCRHelperProcess(t *testing.T) {
	if os.Getenv("GO_WANT_PAGENEST_OCR_HELPER") != "1" {
		return
	}
	pdfPath := os.Args[len(os.Args)-1]
	data, err := os.ReadFile(pdfPath)
	if err != nil || !bytes.Contains(data, []byte("%PDF-")) {
		os.Exit(2)
	}
	fmt.Println("Command OCR Recognized Text")
	os.Exit(0)
}
