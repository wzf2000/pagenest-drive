package manager

import (
	"archive/zip"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"path"
	"strings"
	"sync"
	"time"

	"github.com/wzf2000/pagenest-drive/inventory/types"
	"github.com/wzf2000/pagenest-drive/pkg/filemanager/fs"
	"github.com/wzf2000/pagenest-drive/pkg/filemanager/fs/dbfs"
	"github.com/wzf2000/pagenest-drive/pkg/filemanager/manager/entitysource"
	"golang.org/x/tools/container/intsets"
)

const archiveCopyBufSize = 32 * 1024

var archiveBufferPool = sync.Pool{
	New: func() any {
		buf := make([]byte, archiveCopyBufSize)
		return &buf
	},
}

type archiveFatalError struct {
	err error
}

func (e *archiveFatalError) Error() string { return e.err.Error() }
func (e *archiveFatalError) Unwrap() error { return e.err }

type archiveSinkWriter struct {
	w   io.Writer
	err error
}

func (s *archiveSinkWriter) Write(p []byte) (int, error) {
	n, err := s.w.Write(p)
	if err != nil && s.err == nil {
		s.err = err
	}
	return n, err
}

type ctxCancelReader struct {
	ctx context.Context
	r   io.Reader
}

func (c *ctxCancelReader) Read(p []byte) (int, error) {
	if err := c.ctx.Err(); err != nil {
		return 0, err
	}
	n, err := c.r.Read(p)
	if ctxErr := c.ctx.Err(); ctxErr != nil {
		return 0, ctxErr
	}
	return n, err
}

func isFatalArchiveErr(err error) bool {
	if err == nil {
		return false
	}
	var fatal *archiveFatalError
	return errors.As(err, &fatal) ||
		errors.Is(err, context.Canceled) ||
		errors.Is(err, context.DeadlineExceeded) ||
		errors.Is(err, fs.ErrArchiveSrcSizeTooBig) ||
		errors.Is(err, fs.ErrArchiveFileCountTooMany) ||
		errors.Is(err, fs.ErrArchiveUnsafePath)
}

func (m *manager) CreateArchive(ctx context.Context, uris []*fs.URI, writer io.Writer, opts ...fs.Option) (int, error) {
	o := newOption()
	for _, opt := range opts {
		opt.Apply(o)
	}

	if err := ctx.Err(); err != nil {
		return 0, err
	}

	failed := 0

	// List all top level files
	files := make([]fs.File, 0, len(uris))
	for _, uri := range uris {
		if err := ctx.Err(); err != nil {
			return 0, err
		}
		file, err := m.Get(ctx, uri, dbfs.WithFileEntities(), dbfs.WithRequiredCapabilities(dbfs.NavigatorCapabilityDownloadFile), dbfs.WithNotRoot())
		if err != nil {
			return 0, fmt.Errorf("failed to get file %s: %w", uri, err)
		}

		files = append(files, file)
	}

	sink := &archiveSinkWriter{w: writer}
	zipWriter := zip.NewWriter(sink)
	flusher, _ := writer.(http.Flusher)

	var (
		compressed int64
		fileCount  int
		seenNames  = make(map[string]struct{})
	)

	addFile := func(parent string, f fs.File) error {
		if err := ctx.Err(); err != nil {
			return err
		}

		entryName, err := sanitizeArchiveEntryPath(parent, f.DisplayName())
		if err != nil {
			return err
		}

		fileSize := f.Size()
		if o.MaxArchiveFiles > 0 && fileCount+1 > o.MaxArchiveFiles {
			return fs.ErrArchiveFileCountTooMany
		}
		if o.MaxArchiveSize > 0 && (fileSize < 0 || compressed > o.MaxArchiveSize-fileSize) {
			return fs.ErrArchiveSrcSizeTooBig
		}

		entryName = uniqueArchiveEntryName(seenNames, entryName)
		fileCount++
		compressed += fileSize

		if err := m.compressFileToArchive(ctx, entryName, f, zipWriter, sink, flusher, o.ArchiveCompression, o.DryRun); err != nil {
			if sink.err != nil {
				return &archiveFatalError{err: sink.err}
			}
			if isFatalArchiveErr(err) {
				return err
			}
			failed++
			m.l.Warning("Failed to compress file %s: %s, skipping it...", f.Uri(false), err)
		}

		if o.ProgressFunc != nil {
			o.ProgressFunc(compressed, fileSize, 0)
		}
		return nil
	}

	for _, file := range files {
		if file.Type() == types.FileTypeFile {
			if err := addFile("/", file); err != nil {
				return failed, err
			}
		} else {
			err := m.Walk(ctx, file.Uri(false), intsets.MaxInt, func(f fs.File, level int) error {
				if err := ctx.Err(); err != nil {
					return err
				}
				if f.Type() == types.FileTypeFolder || f.IsSymbolic() {
					return nil
				}
				return addFile(strings.TrimPrefix(f.Uri(false).Dir(), file.Uri(false).Dir()), f)
			})
			if err != nil {
				if sink.err != nil {
					return failed, &archiveFatalError{err: sink.err}
				}
				if isFatalArchiveErr(err) {
					return failed, err
				}
				m.l.Warning("Failed to walk folder %s: %s, skipping it...", file.Uri(false), err)
				failed++
			}
		}
	}

	if err := zipWriter.Close(); err != nil {
		return failed, err
	}
	if flusher != nil && o.DryRun == nil {
		flusher.Flush()
	}

	return failed, nil
}

func (m *manager) compressFileToArchive(
	ctx context.Context,
	entryName string,
	file fs.File,
	zipWriter *zip.Writer,
	sink *archiveSinkWriter,
	flusher http.Flusher,
	compression bool,
	dryrun fs.CreateArchiveDryRunFunc,
) error {
	if err := ctx.Err(); err != nil {
		return err
	}

	es, err := m.GetEntitySource(ctx, file.PrimaryEntityID())
	if err != nil {
		return fmt.Errorf("failed to get entity source for file %s: %w", file.Uri(false), err)
	}
	defer es.Close()

	es.Apply(entitysource.WithContext(ctx))

	if dryrun != nil {
		dryrun(entryName, es.Entity())
		return nil
	}

	header := archiveHeaderForEntryName(entryName, file.UpdatedAt(), uint64(max(file.Size(), 0)), compression)
	m.l.Debug("Compressing %s to archive as %s...", file.Uri(false), entryName)
	writer, err := zipWriter.CreateHeader(header)
	if err != nil {
		return &archiveFatalError{err: fmt.Errorf("failed to create zip header for %s: %w", file.Uri(false), err)}
	}

	bufPtr := archiveBufferPool.Get().(*[]byte)
	defer archiveBufferPool.Put(bufPtr)

	if _, err = io.CopyBuffer(writer, &ctxCancelReader{ctx: ctx, r: es}, *bufPtr); err != nil {
		if sink.err != nil {
			return &archiveFatalError{err: sink.err}
		}
		if ctxErr := ctx.Err(); ctxErr != nil {
			return ctxErr
		}
		return err
	}

	if err := zipWriter.Flush(); err != nil {
		return &archiveFatalError{err: err}
	}
	if flusher != nil {
		flusher.Flush()
	}
	return nil
}

func sanitizeArchiveEntryPath(parent, name string) (string, error) {
	if strings.ContainsRune(parent, '\x00') || strings.ContainsRune(name, '\x00') {
		return "", fs.ErrArchiveUnsafePath
	}

	normName := strings.ReplaceAll(name, "\\", "/")
	if normName == "" || normName == "." || normName == ".." || strings.Contains(normName, "/") {
		return "", fs.ErrArchiveUnsafePath
	}
	if len(normName) >= 2 && normName[1] == ':' {
		return "", fs.ErrArchiveUnsafePath
	}

	normParent := strings.ReplaceAll(parent, "\\", "/")
	segments := make([]string, 0, 8)
	for _, seg := range strings.Split(normParent, "/") {
		if seg == "" || seg == "." {
			continue
		}
		if seg == ".." || (len(seg) >= 2 && seg[1] == ':') {
			return "", fs.ErrArchiveUnsafePath
		}
		segments = append(segments, seg)
	}
	segments = append(segments, normName)

	entry := strings.Join(segments, "/")
	if entry == "" || strings.HasPrefix(entry, "/") || entry == ".." || strings.HasPrefix(entry, "../") {
		return "", fs.ErrArchiveUnsafePath
	}
	return entry, nil
}

func uniqueArchiveEntryName(seen map[string]struct{}, desired string) string {
	key := strings.ToLower(desired)
	if _, exists := seen[key]; !exists {
		seen[key] = struct{}{}
		return desired
	}

	dir, base := path.Split(desired)
	ext := path.Ext(base)
	stem := strings.TrimSuffix(base, ext)
	for n := 1; ; n++ {
		var candidateBase string
		if stem == "" {
			candidateBase = fmt.Sprintf("%s (%d)", base, n)
		} else {
			candidateBase = fmt.Sprintf("%s (%d)%s", stem, n, ext)
		}
		candidate := dir + candidateBase
		candidateKey := strings.ToLower(candidate)
		if _, exists := seen[candidateKey]; !exists {
			seen[candidateKey] = struct{}{}
			return candidate
		}
	}
}

func archiveHeaderForEntryName(entryName string, modified time.Time, size uint64, compression bool) *zip.FileHeader {
	method := uint16(zip.Store)
	if compression {
		method = zip.Deflate
	}
	return &zip.FileHeader{
		Name:               entryName,
		Modified:           modified,
		UncompressedSize64: size,
		Method:             method,
	}
}

func archiveEntryHeader(parent, name string, modified time.Time, size uint64, compression bool) *zip.FileHeader {
	// URI parents can start at '/', but ZIP entry names are relative and use
	// forward slashes on every platform. Keep the selected folder and child paths.
	entryName, err := sanitizeArchiveEntryPath(parent, name)
	if err != nil {
		entryName = strings.TrimPrefix(path.Join(parent, name), "/")
	}
	return archiveHeaderForEntryName(entryName, modified, size, compression)
}
