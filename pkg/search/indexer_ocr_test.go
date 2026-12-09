package search

import (
	"bytes"
	"context"
	"io"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"github.com/wzf2000/pagenest-drive/ent"
	"github.com/wzf2000/pagenest-drive/pkg/conf"
	"github.com/wzf2000/pagenest-drive/pkg/search/extract"
)

type mockSearchOCRProvider struct {
	calls atomic.Int32
	text  string
}

func (m *mockSearchOCRProvider) Name() string { return "mock-ocr" }
func (m *mockSearchOCRProvider) RecognizePDF(_ context.Context, _ *extract.OCRRequest) (*extract.OCRResult, error) {
	m.calls.Add(1)
	return &extract.OCRResult{Text: m.text, Provider: m.Name()}, nil
}

func TestIndexerOptionalOCRUpgradeOnReindex(t *testing.T) {
	ctx := context.Background()
	client, fc, uc, logger := setupSearchTestDB(t, true)
	provider := NewProvider(ctx, client, fc, conf.SQLiteDB, logger)

	u, root := seedSearchUserAndRoot(t, client, "ocr@example.test")
	sha := strings.Repeat("a", 64)
	pdfFile := createSearchTestFile(t, client, fc, root, "scanned_contract.pdf", 512, sha)

	scannedPDF := []byte("%PDF-1.4\n1 0 obj\n<< /Type /XObject /Subtype /Image /Length 4 >>\nstream\n\xff\xd8\xff\xe0\nendstream\nendobj\n%%EOF\n")
	opener := func(_ context.Context, _ *ent.User, _ *ent.File) (io.ReadCloser, error) {
		return io.NopCloser(bytes.NewReader(scannedPDF)), nil
	}

	var ocrEnabled atomic.Bool
	mockOCR := &mockSearchOCRProvider{text: "Confidential Partnership Agreement 2026"}

	indexer := NewIndexer(
		client,
		fc,
		uc,
		provider,
		opener,
		conf.SQLiteDB,
		logger,
		WithWorkerCount(1),
		WithQueueSize(32),
		WithOCRResolver(func(context.Context) (extract.OCRProvider, int64) {
			if !ocrEnabled.Load() {
				return nil, 0
			}
			return mockOCR, extract.DefaultOCRMaxPDFBytes
		}),
	)
	defer indexer.Shutdown(context.Background())

	// 1. When OCR is disabled, scanned PDF stays filename-indexed with zero OCR calls.
	indexer.EnqueueFile(ctx, u.ID, pdfFile.ID)
	require.Eventually(t, func() bool {
		idxRow, err := indexer.(*asyncIndexer).indexClient.GetByFileID(ctx, pdfFile.ID)
		return err == nil && idxRow != nil && idxRow.Extractor == "pdf"
	}, 3*time.Second, 20*time.Millisecond)
	require.Equal(t, int32(0), mockOCR.calls.Load())

	// 2. When admin enables OCR and triggers reindex, the previously skipped scanned PDF is upgraded via OCR.
	ocrEnabled.Store(true)
	require.True(t, indexer.StartReindex(ctx, u.ID))
	require.Eventually(t, func() bool {
		res, err := provider.Search(ctx, &Query{OwnerID: u.ID, Keyword: "Partnership"})
		return err == nil && res.Total == 1
	}, 3*time.Second, 20*time.Millisecond)
	require.Equal(t, int32(1), mockOCR.calls.Load())

	// 3. Re-enqueuing unchanged SHA with OCR already indexed skips redundant OCR execution.
	indexer.EnqueueFile(ctx, u.ID, pdfFile.ID)
	time.Sleep(80 * time.Millisecond)
	require.Equal(t, int32(1), mockOCR.calls.Load())
}
