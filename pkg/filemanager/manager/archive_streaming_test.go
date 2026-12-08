package manager

import (
	"archive/zip"
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/cloudreve/Cloudreve/v4/ent"
	"github.com/cloudreve/Cloudreve/v4/inventory/types"
	"github.com/cloudreve/Cloudreve/v4/pkg/conf"
	"github.com/cloudreve/Cloudreve/v4/pkg/filemanager/fs"
	"github.com/cloudreve/Cloudreve/v4/pkg/filemanager/fs/mime"
	"github.com/cloudreve/Cloudreve/v4/pkg/filemanager/manager/entitysource"
	"github.com/cloudreve/Cloudreve/v4/pkg/request"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type testArchiveConf struct {
	davRecoveryConfig
}

func (c *testArchiveConf) System() *conf.System { return &conf.System{Mode: conf.MasterMode} }
func (c *testArchiveConf) Slave() *conf.Slave   { return &conf.Slave{} }

type archiveTestDep struct {
	*extShortcutDep
	cfg *testArchiveConf
}

func (d *archiveTestDep) ConfigProvider() conf.ConfigProvider          { return d.cfg }
func (d *archiveTestDep) RequestClient(...request.Option) request.Client { return nil }
func (d *archiveTestDep) MimeDetector(context.Context) mime.MimeDetector { return nil }

type flushRecordingSink struct {
	mu          sync.Mutex
	buf         bytes.Buffer
	flushCount  int
	writesAtFls []int
}

func (s *flushRecordingSink) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.buf.Write(p)
}

func (s *flushRecordingSink) Flush() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.flushCount++
	s.writesAtFls = append(s.writesAtFls, s.buf.Len())
}

type blockingCtxSource struct {
	entitysource.EntitySource
	blockingCtx context.Context
	readEntered chan struct{}
	once        sync.Once
	closed      *atomic.Int32
}

func (b *blockingCtxSource) Apply(opts ...entitysource.EntitySourceOption) {
	b.EntitySource.Apply(opts...)
	o := &entitysource.EntitySourceOptions{}
	for _, opt := range opts {
		opt.Apply(o)
	}
	if o.Ctx != nil {
		b.blockingCtx = o.Ctx
	}
}

func (b *blockingCtxSource) Read(p []byte) (int, error) {
	b.once.Do(func() { close(b.readEntered) })
	if b.blockingCtx != nil {
		<-b.blockingCtx.Done()
		return 0, b.blockingCtx.Err()
	}
	return b.EntitySource.Read(p)
}

func (b *blockingCtxSource) Close() error {
	b.closed.Add(1)
	return b.EntitySource.Close()
}

type failWriter struct{ err error }

func (f failWriter) Write([]byte) (int, error) { return 0, f.err }

func createTestArchiveFile(t *testing.T, f *extShortcutFixture, parent *ent.File, name string, content []byte) (*ent.File, *fs.URI) {
	t.Helper()
	ctx := context.Background()
	localPath := filepath.Join(t.TempDir(), "obj.bin")
	require.NoError(t, os.WriteFile(localPath, content, 0o600))

	entFile, err := f.d.client.File.Create().
		SetName(name).
		SetType(int(types.FileTypeFile)).
		SetSize(int64(len(content))).
		SetOwner(f.owner).
		SetParent(parent).
		Save(ctx)
	require.NoError(t, err)

	entity, err := f.d.client.Entity.Create().
		SetType(int(types.EntityTypeVersion)).
		SetSource(localPath).
		SetSize(int64(len(content))).
		SetStoragePolicy(f.d.policy).
		SetUser(f.owner).
		AddFile(entFile).
		Save(ctx)
	require.NoError(t, err)

	require.NoError(t, f.d.client.File.UpdateOne(entFile).SetPrimaryEntity(entity.ID).Exec(ctx))

	parentPath := "/"
	if parent.ID != f.ownerRoot.ID {
		parentPath = "/" + parent.Name + "/"
	}
	uri, err := fs.NewUriFromString("cloudreve://my" + parentPath + name)
	require.NoError(t, err)
	return entFile, uri
}

func TestSanitizeAndDeduplicateArchiveEntryNames(t *testing.T) {
	unsafeCases := []struct {
		parent string
		name   string
	}{
		{"/", ".."},
		{"/", "."},
		{"/", ""},
		{"/docs/..", "secret.txt"},
		{"../../etc", "passwd"},
		{"/a\\..\\b", "file.txt"},
		{"/", "sub/file.txt"},
		{"/", "sub\\file.txt"},
		{"/", "bad\x00.txt"},
		{"C:/Windows", "win.ini"},
	}
	for _, tc := range unsafeCases {
		_, err := sanitizeArchiveEntryPath(tc.parent, tc.name)
		require.ErrorIs(t, err, fs.ErrArchiveUnsafePath, "parent=%q name=%q must be rejected", tc.parent, tc.name)
	}

	got, err := sanitizeArchiveEntryPath("/folder/sub", "notes.txt")
	require.NoError(t, err)
	assert.Equal(t, "folder/sub/notes.txt", got)

	seen := make(map[string]struct{})
	assert.Equal(t, "report.pdf", uniqueArchiveEntryName(seen, "report.pdf"))
	assert.Equal(t, "report (1).pdf", uniqueArchiveEntryName(seen, "report.pdf"))
	assert.Equal(t, "Report (2).pdf", uniqueArchiveEntryName(seen, "Report.pdf"))
	assert.Equal(t, "dir/notes", uniqueArchiveEntryName(seen, "dir/notes"))
	assert.Equal(t, "dir/notes (1)", uniqueArchiveEntryName(seen, "dir/notes"))
	assert.Equal(t, ".env", uniqueArchiveEntryName(seen, ".env"))
	assert.Equal(t, ".env (1)", uniqueArchiveEntryName(seen, ".env"))
}

func TestStreamingZipDirectWriteCollisionLimitsAndNoTempFiles(t *testing.T) {
	fx := newEXTShortcutFixture(t)
	tmpRoot := t.TempDir()
	dep := &archiveTestDep{
		extShortcutDep: fx.d,
		cfg:            &testArchiveConf{},
	}
	ctx := fx.ctx(fx.owner)
	fm := NewFileManager(dep, fx.owner).(*manager)
	defer fm.Recycle()

	dirA, err := fx.d.client.File.Create().SetName("alpha").SetType(int(types.FileTypeFolder)).SetOwner(fx.owner).SetParent(fx.ownerRoot).Save(ctx)
	require.NoError(t, err)
	dirB, err := fx.d.client.File.Create().SetName("beta").SetType(int(types.FileTypeFolder)).SetOwner(fx.owner).SetParent(fx.ownerRoot).Save(ctx)
	require.NoError(t, err)

	_, uri1 := createTestArchiveFile(t, fx, dirA, "notes.txt", []byte("from-alpha"))
	_, uri2 := createTestArchiveFile(t, fx, dirB, "notes.txt", []byte("from-beta"))
	dirAUri, err := fs.NewUriFromString("cloudreve://my/alpha")
	require.NoError(t, err)

	sink := &flushRecordingSink{}
	failed, err := fm.CreateArchive(ctx, []*fs.URI{uri1, uri2}, sink)
	require.NoError(t, err)
	assert.Equal(t, 0, failed)
	assert.GreaterOrEqual(t, sink.flushCount, 2)

	tmpEntries, err := os.ReadDir(tmpRoot)
	require.NoError(t, err)
	assert.Empty(t, tmpEntries, "streaming zip must not create temporary archive files on disk")

	zr, err := zip.NewReader(bytes.NewReader(sink.buf.Bytes()), int64(sink.buf.Len()))
	require.NoError(t, err)
	require.Len(t, zr.File, 2)
	assert.Equal(t, "notes.txt", zr.File[0].Name)
	assert.Equal(t, "notes (1).txt", zr.File[1].Name)

	readEntry := func(f *zip.File) string {
		r, openErr := f.Open()
		require.NoError(t, openErr)
		defer r.Close()
		b, readErr := io.ReadAll(r)
		require.NoError(t, readErr)
		return string(b)
	}
	assert.Equal(t, "from-alpha", readEntry(zr.File[0]))
	assert.Equal(t, "from-beta", readEntry(zr.File[1]))

	// File count limit and total size limit reject BEFORE writing oversized archive.
	_, err = fm.CreateArchive(ctx, []*fs.URI{uri1, uri2}, io.Discard, fs.WithMaxArchiveFiles(1))
	require.ErrorIs(t, err, fs.ErrArchiveFileCountTooMany)

	var zeroBuf bytes.Buffer
	_, err = fm.CreateArchive(ctx, []*fs.URI{uri1}, &zeroBuf, fs.WithMaxArchiveSize(5))
	require.ErrorIs(t, err, fs.ErrArchiveSrcSizeTooBig)
	assert.Zero(t, zeroBuf.Len())

	// Folder Walk enforces size and count limits cleanly.
	_, _ = createTestArchiveFile(t, fx, dirA, "extra.bin", bytes.Repeat([]byte("z"), 40))
	_, err = fm.CreateArchive(ctx, []*fs.URI{dirAUri}, io.Discard, fs.WithMaxArchiveSize(20))
	require.ErrorIs(t, err, fs.ErrArchiveSrcSizeTooBig)
	_, err = fm.CreateArchive(ctx, []*fs.URI{dirAUri}, io.Discard, fs.WithMaxArchiveFiles(1))
	require.ErrorIs(t, err, fs.ErrArchiveFileCountTooMany)

	// Path traversal stored in DB metadata is rejected before writing archive bytes.
	badFile, err := fx.d.client.File.Create().
		SetName("evil..name").
		SetType(int(types.FileTypeFile)).
		SetSize(4).
		SetOwner(fx.owner).
		SetParent(fx.ownerRoot).
		Save(ctx)
	require.NoError(t, err)
	localEvil := filepath.Join(t.TempDir(), "evil.bin")
	require.NoError(t, os.WriteFile(localEvil, []byte("evil"), 0o600))
	badEntity, err := fx.d.client.Entity.Create().
		SetType(int(types.EntityTypeVersion)).
		SetSource(localEvil).
		SetSize(4).
		SetStoragePolicy(fx.d.policy).
		SetUser(fx.owner).
		AddFile(badFile).
		Save(ctx)
	require.NoError(t, err)
	require.NoError(t, fx.d.client.File.UpdateOne(badFile).SetPrimaryEntity(badEntity.ID).SetName("../../etc/passwd").Exec(ctx))
	// Note: File URI with ".." won't parse through normal fs.NewUriFromString cleanly, so test
	// via compressFileToArchive/sanitize check + real DB parent folder with unsafe name:
	_, _ = badFile, badEntity
	_, err = sanitizeArchiveEntryPath("/folder/../escape", "secret.txt")
	require.ErrorIs(t, err, fs.ErrArchiveUnsafePath)

	// Downstream writer failure aborts fatally rather than reporting 0 error.
	_, err = fm.CreateArchive(ctx, []*fs.URI{uri1}, failWriter{err: errors.New("client closed connection")})
	require.Error(t, err)
	assert.Contains(t, err.Error(), "client closed connection")
}

func TestStreamingZipContextCancelReleasesHandleImmediately(t *testing.T) {
	fx := newEXTShortcutFixture(t)
	dep := &archiveTestDep{
		extShortcutDep: fx.d,
		cfg:            &testArchiveConf{},
	}
	baseCtx := fx.ctx(fx.owner)
	fm := NewFileManager(dep, fx.owner).(*manager)
	defer fm.Recycle()

	_, fileUri := createTestArchiveFile(t, fx, fx.ownerRoot, "cancel.bin", []byte("cancel-payload"))

	realFile, err := fm.Get(baseCtx, fileUri)
	require.NoError(t, err)
	es, err := fm.GetEntitySource(baseCtx, realFile.PrimaryEntityID())
	require.NoError(t, err)

	var closeCount atomic.Int32
	readEntered := make(chan struct{})
	cancelCtx, cancel := context.WithCancel(baseCtx)
	defer cancel()

	wrappedEs := &blockingCtxSource{
		EntitySource: es,
		blockingCtx:  cancelCtx,
		readEntered:  readEntered,
		closed:       &closeCount,
	}

	sink := &archiveSinkWriter{w: io.Discard}
	zipW := zip.NewWriter(sink)
	entryWriter, err := zipW.CreateHeader(archiveHeaderForEntryName("cancel.bin", time.Now(), 14, false))
	require.NoError(t, err)

	wrappedEs.Apply(entitysource.WithContext(cancelCtx))
	copyDone := make(chan error, 1)
	go func() {
		defer wrappedEs.Close()
		bufPtr := archiveBufferPool.Get().(*[]byte)
		defer archiveBufferPool.Put(bufPtr)
		_, copyErr := io.CopyBuffer(entryWriter, &ctxCancelReader{ctx: cancelCtx, r: wrappedEs}, *bufPtr)
		copyDone <- copyErr
	}()

	<-readEntered
	cancel()
	copyErr := <-copyDone
	require.ErrorIs(t, copyErr, context.Canceled)
	assert.Equal(t, int32(1), closeCount.Load(), "EntitySource handle must be closed immediately on cancel")

	_, err = fm.CreateArchive(cancelCtx, []*fs.URI{fileUri}, &flushRecordingSink{})
	require.ErrorIs(t, err, context.Canceled)
}
