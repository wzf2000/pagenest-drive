package search

import (
	"context"
	"io"
	"sync"
	"sync/atomic"
	"time"

	"github.com/wzf2000/pagenest-drive/ent"
	"github.com/wzf2000/pagenest-drive/ent/file"
	"github.com/wzf2000/pagenest-drive/inventory"
	"github.com/wzf2000/pagenest-drive/inventory/types"
	"github.com/wzf2000/pagenest-drive/pkg/conf"
	"github.com/wzf2000/pagenest-drive/pkg/logging"
	"github.com/wzf2000/pagenest-drive/pkg/search/extract"
)

const (
	defaultIndexerWorkers   = 2
	defaultIndexerQueueSize = 512
	maxIndexablePlainBytes  = 16 * 1024 * 1024
	maxIndexablePDFBytes    = 32 * 1024 * 1024
)

// ContentOpener opens the primary entity stream of a file for text extraction.
type ContentOpener func(ctx context.Context, owner *ent.User, f *ent.File) (io.ReadCloser, error)

// ContentOpenerFactory constructs a ContentOpener given an application dependency container.
type ContentOpenerFactory func(dep any) ContentOpener

var (
	defaultOpenerMu      sync.RWMutex
	defaultOpenerFactory ContentOpenerFactory
)

// RegisterDefaultContentOpenerFactory registers a process-wide opener factory to avoid package cycles.
func RegisterDefaultContentOpenerFactory(fn ContentOpenerFactory) {
	defaultOpenerMu.Lock()
	defaultOpenerFactory = fn
	defaultOpenerMu.Unlock()
}

// DefaultContentOpener builds a ContentOpener using the registered factory, if any.
func DefaultContentOpener(dep any) ContentOpener {
	defaultOpenerMu.RLock()
	fn := defaultOpenerFactory
	defaultOpenerMu.RUnlock()
	if fn == nil {
		return nil
	}
	return fn(dep)
}

// Indexer schedules asynchronous bounded text extraction and search index maintenance.
type Indexer interface {
	EnqueueFile(ctx context.Context, ownerID, fileID int)
	EnqueueDelete(ctx context.Context, fileIDs ...int)
	StartReindex(ctx context.Context, ownerID int) (started bool)
	IsReindexing(ownerID int) bool
	Stats(ctx context.Context, ownerID int) (*Stats, error)
	Shutdown(ctx context.Context)
}

type indexJobKind int

const (
	jobIndexFile indexJobKind = iota
	jobDeleteFiles
	jobReindexOwner
)

type indexJob struct {
	kind    indexJobKind
	ownerID int
	fileID  int
	fileIDs []int
}

type IndexerOption func(*indexerOptions)

// OCRResolver resolves an optional PDF OCR provider and max PDF byte limit on demand.
type OCRResolver func(ctx context.Context) (extract.OCRProvider, int64)

type indexerOptions struct {
	workerCount int
	queueSize   int
	ocrResolver OCRResolver
}

func WithWorkerCount(n int) IndexerOption {
	return func(o *indexerOptions) {
		if n > 0 {
			o.workerCount = n
		}
	}
}

func WithQueueSize(n int) IndexerOption {
	return func(o *indexerOptions) {
		if n > 0 {
			o.queueSize = n
		}
	}
}

// WithOCRResolver attaches an optional lazy OCR resolver used only when PDF text extraction returns empty_or_scanned.
func WithOCRResolver(resolver OCRResolver) IndexerOption {
	return func(o *indexerOptions) {
		o.ocrResolver = resolver
	}
}

// NewIndexer constructs a bounded background search indexer with per-user reindex reentrancy guards.
func NewIndexer(
	client *ent.Client,
	fileClient inventory.FileClient,
	userClient inventory.UserClient,
	provider SearchProvider,
	opener ContentOpener,
	dbType conf.DBType,
	logger logging.Logger,
	opts ...IndexerOption,
) Indexer {
	o := indexerOptions{
		workerCount: defaultIndexerWorkers,
		queueSize:   defaultIndexerQueueSize,
	}
	for _, opt := range opts {
		opt(&o)
	}

	ctx, cancel := context.WithCancel(context.Background())
	idx := &asyncIndexer{
		client:      client,
		fileClient:  fileClient,
		userClient:  userClient,
		indexClient: inventory.NewFileSearchIndexClient(client, dbType),
		provider:    provider,
		opener:      opener,
		ocrResolver: o.ocrResolver,
		logger:      logger,
		ctx:         ctx,
		cancel:      cancel,
		jobs:        make(chan indexJob, o.queueSize),
		pendingFile: make(map[int]struct{}),
		reindexing:  make(map[int]bool),
	}
	for i := 0; i < o.workerCount; i++ {
		idx.wg.Add(1)
		go idx.worker()
	}
	return idx
}

type asyncIndexer struct {
	client      *ent.Client
	fileClient  inventory.FileClient
	userClient  inventory.UserClient
	indexClient inventory.FileSearchIndexClient
	provider    SearchProvider
	opener      ContentOpener
	ocrResolver OCRResolver
	logger      logging.Logger

	ctx      context.Context
	cancel   context.CancelFunc
	jobs     chan indexJob
	wg       sync.WaitGroup
	stopOnce sync.Once
	closed   atomic.Bool

	mu          sync.Mutex
	pendingFile map[int]struct{}
	reindexing  map[int]bool
}

func (i *asyncIndexer) worker() {
	defer i.wg.Done()
	for job := range i.jobs {
		if i.closed.Load() {
			return
		}
		switch job.kind {
		case jobIndexFile:
			i.clearPendingFile(job.fileID)
			i.processFile(i.ctx, job.ownerID, job.fileID)
		case jobDeleteFiles:
			for _, fid := range job.fileIDs {
				if err := i.provider.Delete(i.ctx, fid); err != nil && i.logger != nil {
					i.logger.Warning("Search: failed to delete index for file %d: %s", fid, err)
				}
			}
		case jobReindexOwner:
			i.processReindexOwner(i.ctx, job.ownerID)
		}
	}
}

func (i *asyncIndexer) clearPendingFile(fileID int) {
	i.mu.Lock()
	delete(i.pendingFile, fileID)
	i.mu.Unlock()
}

func (i *asyncIndexer) EnqueueFile(_ context.Context, ownerID, fileID int) {
	if i.closed.Load() || ownerID <= 0 || fileID <= 0 {
		return
	}
	i.mu.Lock()
	if i.closed.Load() {
		i.mu.Unlock()
		return
	}
	if _, exists := i.pendingFile[fileID]; exists {
		i.mu.Unlock()
		return
	}
	i.pendingFile[fileID] = struct{}{}
	select {
	case i.jobs <- indexJob{kind: jobIndexFile, ownerID: ownerID, fileID: fileID}:
		i.mu.Unlock()
	default:
		delete(i.pendingFile, fileID)
		i.mu.Unlock()
		if i.logger != nil {
			i.logger.Warning("Search: index queue full, dropped file %d", fileID)
		}
	}
}

func (i *asyncIndexer) EnqueueDelete(_ context.Context, fileIDs ...int) {
	if i.closed.Load() || len(fileIDs) == 0 {
		return
	}
	copied := append([]int(nil), fileIDs...)
	i.mu.Lock()
	if i.closed.Load() {
		i.mu.Unlock()
		return
	}
	select {
	case i.jobs <- indexJob{kind: jobDeleteFiles, fileIDs: copied}:
		i.mu.Unlock()
	default:
		i.mu.Unlock()
		if i.logger != nil {
			i.logger.Warning("Search: index queue full, dropped delete batch of %d files", len(copied))
		}
	}
}

func (i *asyncIndexer) StartReindex(_ context.Context, ownerID int) bool {
	if i.closed.Load() || ownerID <= 0 {
		return false
	}
	i.mu.Lock()
	if i.closed.Load() || i.reindexing[ownerID] {
		i.mu.Unlock()
		return false
	}
	i.reindexing[ownerID] = true
	select {
	case i.jobs <- indexJob{kind: jobReindexOwner, ownerID: ownerID}:
		i.mu.Unlock()
		return true
	default:
		delete(i.reindexing, ownerID)
		i.mu.Unlock()
		return false
	}
}

func (i *asyncIndexer) IsReindexing(ownerID int) bool {
	i.mu.Lock()
	defer i.mu.Unlock()
	return i.reindexing[ownerID]
}

func (i *asyncIndexer) Stats(ctx context.Context, ownerID int) (*Stats, error) {
	stats, err := i.provider.Stats(ctx, ownerID)
	if err != nil {
		return nil, err
	}
	stats.Reindexing = i.IsReindexing(ownerID)
	return stats, nil
}

func (i *asyncIndexer) Shutdown(ctx context.Context) {
	i.stopOnce.Do(func() {
		i.mu.Lock()
		i.closed.Store(true)
		close(i.jobs)
		i.mu.Unlock()
		i.cancel()
	})
	done := make(chan struct{})
	go func() {
		i.wg.Wait()
		close(done)
	}()
	select {
	case <-done:
	case <-ctx.Done():
	}
}

func (i *asyncIndexer) processFile(ctx context.Context, ownerID, fileID int) {
	if ctx.Err() != nil {
		return
	}

	fi, err := i.client.File.Query().
		Where(
			file.ID(fileID),
			file.OwnerID(ownerID),
			file.Type(int(types.FileTypeFile)),
			file.IsSymbolic(false),
			file.FileChildrenNotNil(),
			file.DeletedAtIsNil(),
		).
		WithEntities().
		Only(ctx)
	if err != nil {
		if ent.IsNotFound(err) {
			_ = i.provider.Delete(ctx, fileID)
		}
		return
	}

	activePaths, err := i.fileClient.ActiveFolderVirtualPaths(ctx, ownerID)
	if err != nil {
		return
	}
	if _, active := activePaths[fi.FileChildren]; !active {
		_ = i.provider.Delete(ctx, fileID)
		return
	}

	kind := extract.DetectExtractor(fi.Name)
	if kind == "" {
		return
	}

	maxSize := int64(maxIndexablePlainBytes)
	if kind == "pdf" {
		maxSize = int64(maxIndexablePDFBytes)
	}
	if fi.Size > maxSize {
		return
	}

	var primary *ent.Entity
	for _, e := range fi.Edges.Entities {
		if e.ID == fi.PrimaryEntity && e.UploadSessionID == nil && e.DeletedAt == nil {
			primary = e
			break
		}
	}
	if primary == nil {
		return
	}

	// Skip re-extracting bytes when content SHA-256 is unchanged; only refresh filename if renamed.
	// If a previously skipped PDF now has an active OCR provider, allow re-extraction via OCR.
	if existing, err := i.indexClient.GetByFileID(ctx, fi.ID); err == nil && existing != nil {
		extractorMatches := existing.Extractor == kind || (kind == "pdf" && existing.Extractor == "pdf+ocr")
		needsOCRRetry := kind == "pdf" && existing.ContentText == "" && i.hasActiveOCR(ctx)
		if existing.ContentSha256 != "" && primary.ContentSha256 != "" &&
			existing.ContentSha256 == primary.ContentSha256 && extractorMatches && !needsOCRRetry {
			if existing.FileName != fi.Name {
				_ = i.provider.Index(ctx, &Document{
					FileID:        fi.ID,
					OwnerID:       ownerID,
					FileName:      fi.Name,
					ContentText:   existing.ContentText,
					ContentSHA256: existing.ContentSha256,
					Extractor:     existing.Extractor,
					IndexedAt:     time.Now().UTC(),
				})
			}
			return
		}
	}

	if i.opener == nil {
		return
	}
	ownerCtx := context.WithValue(ctx, inventory.LoadUserGroup{}, true)
	owner, err := i.userClient.GetByID(ownerCtx, ownerID)
	if err != nil {
		return
	}
	rc, err := i.opener(ctx, owner, fi)
	if err != nil {
		if i.logger != nil {
			i.logger.Debug("Search: open content failed for file %d: %s", fi.ID, err)
		}
		return
	}
	defer rc.Close()

	res, err := extract.ExtractWithOptions(ctx, fi.Name, rc, extract.ExtractOptions{
		FileID:      fi.ID,
		OCRResolver: i.ocrResolver,
	})
	if err != nil || res == nil {
		return
	}
	if res.Skipped {
		// Still index filename-only marker for skipped PDFs/binaries so Stats/name match stay accurate,
		// or skip empty content while preserving safe filename metadata.
		_ = i.provider.Index(ctx, &Document{
			FileID:        fi.ID,
			OwnerID:       ownerID,
			FileName:      fi.Name,
			ContentText:   "",
			ContentSHA256: primary.ContentSha256,
			Extractor:     res.Extractor,
			IndexedAt:     time.Now().UTC(),
		})
		return
	}

	if err := i.provider.Index(ctx, &Document{
		FileID:        fi.ID,
		OwnerID:       ownerID,
		FileName:      fi.Name,
		ContentText:   res.Text,
		ContentSHA256: primary.ContentSha256,
		Extractor:     res.Extractor,
		IndexedAt:     time.Now().UTC(),
	}); err != nil && i.logger != nil {
		i.logger.Warning("Search: failed to persist index for file %d: %s", fi.ID, err)
	}
}

func (i *asyncIndexer) hasActiveOCR(ctx context.Context) bool {
	if i.ocrResolver == nil {
		return false
	}
	p, _ := i.ocrResolver(ctx)
	return p != nil
}

func (i *asyncIndexer) processReindexOwner(ctx context.Context, ownerID int) {
	defer func() {
		i.mu.Lock()
		delete(i.reindexing, ownerID)
		i.mu.Unlock()
	}()

	activePaths, err := i.fileClient.ActiveFolderVirtualPaths(ctx, ownerID)
	if err != nil {
		if i.logger != nil {
			i.logger.Warning("Search: reindex failed to resolve folders for owner %d: %s", ownerID, err)
		}
		return
	}

	files, err := i.client.File.Query().
		Where(
			file.OwnerID(ownerID),
			file.Type(int(types.FileTypeFile)),
			file.IsSymbolic(false),
			file.FileChildrenNotNil(),
			file.DeletedAtIsNil(),
		).
		Select(file.FieldID, file.FieldName, file.FieldFileChildren, file.FieldSize).
		All(ctx)
	if err != nil {
		if i.logger != nil {
			i.logger.Warning("Search: reindex failed to list files for owner %d: %s", ownerID, err)
		}
		return
	}

	activeIDs := make(map[int]struct{}, len(files))
	for _, fi := range files {
		if _, active := activePaths[fi.FileChildren]; !active {
			continue
		}
		activeIDs[fi.ID] = struct{}{}
	}

	// Prune orphaned index entries (trashed or deleted files) for this user.
	if deletedOrphans, err := i.indexClient.DeleteOrphansForOwner(ctx, ownerID, activeIDs); err == nil && deletedOrphans > 0 {
		if i.client.Dialect() == "sqlite3" {
			_, _ = i.client.ExecContext(
				ctx,
				`DELETE FROM file_search_fts WHERE owner_id = ? AND file_id NOT IN (SELECT file_id FROM file_search_indexes WHERE owner_id = ? AND deleted_at IS NULL)`,
				ownerID, ownerID,
			)
		}
	}

	for _, fi := range files {
		if ctx.Err() != nil {
			return
		}
		if _, active := activeIDs[fi.ID]; !active {
			continue
		}
		if !extract.IsIndexable(fi.Name) {
			continue
		}
		i.processFile(ctx, ownerID, fi.ID)
	}
}
