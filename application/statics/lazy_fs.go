package statics

import (
	"archive/zip"
	"bytes"
	"container/list"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"math"
	"path"
	"sort"
	"strings"
	"sync"
	"time"
)

// Only decompressed resources that fit these budgets remain resident after
// Close. Larger resources are shared while open, then released. ZIP bytes are
// already embedded in read-only executable memory and are never copied here.
const staticCacheBytes int64 = 8 << 20
const staticCacheEntryBytes int64 = 2 << 20

type zipFS struct {
	files map[string]*assetInfo
	dirs  map[string][]fs.DirEntry
	cache *assetCache
}

type assetInfo struct {
	fullName string
	modTime  time.Time
	size     int64
	dir      bool
	archive  *zip.File
}

func (f *assetInfo) Name() string               { return path.Base(f.fullName) }
func (f *assetInfo) Size() int64                { return f.size }
func (f *assetInfo) ModTime() time.Time         { return f.modTime }
func (f *assetInfo) IsDir() bool                { return f.dir }
func (f *assetInfo) Sys() any                   { return nil }
func (f *assetInfo) Type() fs.FileMode          { return f.Mode().Type() }
func (f *assetInfo) Info() (fs.FileInfo, error) { return f, nil }
func (f *assetInfo) Mode() fs.FileMode {
	if f.dir {
		return fs.ModeDir | 0555
	}
	return 0444
}

var (
	_ fs.FS         = (*zipFS)(nil)
	_ fs.StatFS     = (*zipFS)(nil)
	_ fs.ReadDirFS  = (*zipFS)(nil)
	_ fs.ReadFileFS = (*zipFS)(nil)
)

func newZIPFS(content string, modTime time.Time, cacheBytes, maxEntryBytes int64) (*zipFS, error) {
	if cacheBytes < 0 || maxEntryBytes < 0 {
		return nil, errors.New("invalid static cache budget")
	}
	zr, err := zip.NewReader(strings.NewReader(content), int64(len(content)))
	if err != nil {
		return nil, err
	}
	f := &zipFS{files: make(map[string]*assetInfo), dirs: make(map[string][]fs.DirEntry), cache: newAssetCache(cacheBytes, maxEntryBytes)}
	// Match the previous embed.FS dotFile metadata (zero root timestamp).
	f.files["."] = &assetInfo{fullName: ".", dir: true}
	explicit := make(map[string]bool, len(zr.File))
	for _, z := range zr.File {
		name := strings.TrimSuffix(z.Name, "/")
		if !fs.ValidPath(name) || name == "." || strings.ContainsAny(name, "\\\x00") || z.UncompressedSize64 > math.MaxInt64 {
			return nil, errors.New("invalid embedded archive path or size")
		}
		isDir := strings.HasSuffix(z.Name, "/")
		if explicit[name] {
			return nil, errors.New("duplicate embedded archive entry")
		}
		explicit[name] = true
		if previous := f.files[name]; previous != nil && (!isDir || !previous.dir) {
			return nil, errors.New("conflicting embedded archive entry")
		}
		for parent := path.Dir(name); parent != "."; parent = path.Dir(parent) {
			if previous := f.files[parent]; previous != nil {
				if !previous.dir {
					return nil, errors.New("embedded archive parent is not a directory")
				}
				continue
			}
			f.files[parent] = &assetInfo{fullName: parent, modTime: modTime, dir: true}
		}
		info := &assetInfo{fullName: name, modTime: modTime, size: int64(z.UncompressedSize64), dir: isDir, archive: z}
		if isDir {
			info.size, info.archive = 0, nil
		}
		f.files[name] = info
	}
	for name, info := range f.files {
		if name != "." {
			parent := path.Dir(name)
			f.dirs[parent] = append(f.dirs[parent], info)
		}
	}
	for _, entries := range f.dirs {
		sort.Slice(entries, func(i, j int) bool { return entries[i].Name() < entries[j].Name() })
	}
	return f, nil
}

func (f *zipFS) lookup(name, operation string) (*assetInfo, error) {
	if !fs.ValidPath(name) {
		return nil, &fs.PathError{Op: operation, Path: name, Err: fs.ErrNotExist}
	}
	info := f.files[name]
	if info == nil {
		return nil, &fs.PathError{Op: operation, Path: name, Err: fs.ErrNotExist}
	}
	return info, nil
}

func (f *zipFS) Stat(name string) (fs.FileInfo, error) { return f.lookup(name, "stat") }

func (f *zipFS) Open(name string) (fs.File, error) {
	info, err := f.lookup(name, "open")
	if err != nil {
		return nil, err
	}
	if info.dir {
		return &zipDir{info: info, entries: f.dirs[name]}, nil
	}
	return &zipOpenFile{info: info, acquire: func() (*assetCacheEntry, error) {
		return f.cache.acquire(name, info.size, func() ([]byte, error) { return readArchiveAsset(info) })
	}, releaseEntry: f.cache.release}, nil
}

func readArchiveAsset(info *assetInfo) ([]byte, error) {
	r, err := info.archive.Open()
	if err != nil {
		return nil, err
	}
	defer r.Close()
	// A single exact allocation avoids io.ReadAll's geometric growth and the
	// prior []byte-to-string duplicate. Embedded ZIP sizes are build metadata.
	if info.size > int64(int(^uint(0)>>1)) {
		return nil, errors.New("embedded static resource too large")
	}
	data := make([]byte, int(info.size))
	if _, err := io.ReadFull(r, data); err != nil {
		return nil, err
	}
	// Read through EOF so archive/zip also verifies size and CRC32, including
	// empty files. A full-length Read alone may not observe a trailing error.
	var extra [1]byte
	if n, err := r.Read(extra[:]); n != 0 || err != io.EOF {
		if err == nil || err == io.EOF {
			err = errors.New("embedded static resource size mismatch")
		}
		return nil, err
	}
	return data, nil
}

func (f *zipFS) ReadFile(name string) ([]byte, error) {
	opened, err := f.Open(name)
	if err != nil {
		return nil, err
	}
	defer opened.Close()
	file, ok := opened.(*zipOpenFile)
	if !ok {
		return nil, &fs.PathError{Op: "read", Path: name, Err: errors.New("is a directory")}
	}
	file.mu.Lock()
	defer file.mu.Unlock()
	if err := file.ensureReader(); err != nil {
		return nil, err
	}
	copy := make([]byte, file.reader.Len())
	_, err = file.reader.Read(copy)
	if err == io.EOF && len(copy) == 0 {
		err = nil
	}
	return copy, err
}

func (f *zipFS) ReadDir(name string) ([]fs.DirEntry, error) {
	info, err := f.lookup(name, "readdir")
	if err != nil {
		return nil, err
	}
	if !info.dir {
		return nil, &fs.PathError{Op: "readdir", Path: name, Err: errors.New("not a directory")}
	}
	return append([]fs.DirEntry{}, f.dirs[name]...), nil
}

type assetCache struct {
	mu       sync.Mutex
	limit    int64
	maxEntry int64
	used     int64
	loads    uint64
	entries  map[string]*assetCacheEntry
	lru      *list.List
}

type assetCacheEntry struct {
	key   string
	data  []byte
	err   error
	refs  int
	ready chan struct{}
	node  *list.Element
}

func newAssetCache(limit, maxEntry int64) *assetCache {
	return &assetCache{limit: limit, maxEntry: maxEntry, entries: make(map[string]*assetCacheEntry), lru: list.New()}
}

func (c *assetCache) acquire(key string, size int64, load func() ([]byte, error)) (*assetCacheEntry, error) {
	c.mu.Lock()
	if e := c.entries[key]; e != nil {
		e.refs++ // Reserve before waiting, so the first Close cannot evict us.
		if e.node != nil {
			c.lru.MoveToFront(e.node)
		}
		c.mu.Unlock()
		<-e.ready
		if e.err != nil {
			c.release(e)
			return nil, e.err
		}
		return e, nil
	}
	e := &assetCacheEntry{key: key, refs: 1, ready: make(chan struct{})}
	c.entries[key] = e
	c.loads++
	c.mu.Unlock()
	data, err := load()
	c.mu.Lock()
	e.data, e.err = data, err
	if err == nil && size > 0 && size <= c.maxEntry && size <= c.limit {
		e.node = c.lru.PushFront(e)
		c.used += int64(len(data))
		for c.used > c.limit {
			oldest := c.lru.Back()
			old := oldest.Value.(*assetCacheEntry)
			c.lru.Remove(oldest)
			old.node = nil
			c.used -= int64(len(old.data))
			if old.refs == 0 {
				delete(c.entries, old.key)
				old.data = nil
			}
		}
	}
	close(e.ready)
	c.mu.Unlock()
	if err != nil {
		c.release(e)
		return nil, err
	}
	return e, nil
}

func (c *assetCache) release(e *assetCacheEntry) {
	c.mu.Lock()
	defer c.mu.Unlock()
	e.refs--
	if e.refs == 0 && e.node == nil {
		delete(c.entries, e.key)
		e.data = nil
	}
}

type zipOpenFile struct {
	mu           sync.Mutex
	info         *assetInfo
	reader       *bytes.Reader
	offset       int64
	acquire      func() (*assetCacheEntry, error)
	releaseEntry func(*assetCacheEntry)
	entry        *assetCacheEntry
	closed       bool
}

// Open, Stat, Seek and HEAD requests use metadata only. Inflate is delayed
// until content is actually read, so a conditional/HEAD request costs no decode.
func (f *zipOpenFile) ensureReader() error {
	if f.reader != nil {
		return nil
	}
	entry, err := f.acquire()
	if err != nil {
		return &fs.PathError{Op: "read", Path: f.info.fullName, Err: err}
	}
	f.entry = entry
	f.reader = bytes.NewReader(entry.data)
	_, err = f.reader.Seek(f.offset, io.SeekStart)
	return err
}

func (f *zipOpenFile) Close() error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if !f.closed {
		f.closed = true
		if f.reader != nil {
			f.reader.Reset(nil)
		}
		if f.entry != nil {
			f.releaseEntry(f.entry)
		}
		f.entry, f.acquire, f.releaseEntry = nil, nil, nil
	}
	return nil
}

func (f *zipOpenFile) Stat() (fs.FileInfo, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.closed {
		return nil, fs.ErrClosed
	}
	return f.info, nil
}

func (f *zipOpenFile) Read(b []byte) (int, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.closed {
		return 0, fs.ErrClosed
	}
	if f.offset >= f.info.size {
		return 0, io.EOF
	}
	if err := f.ensureReader(); err != nil {
		return 0, err
	}
	n, err := f.reader.Read(b)
	f.offset += int64(n)
	return n, err
}

func (f *zipOpenFile) Seek(offset int64, whence int) (int64, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.closed {
		return 0, fs.ErrClosed
	}
	position := offset
	switch whence {
	case io.SeekStart:
	case io.SeekCurrent:
		position += f.offset
	case io.SeekEnd:
		position += f.info.size
	default:
		return 0, &fs.PathError{Op: "seek", Path: f.info.fullName, Err: fs.ErrInvalid}
	}
	if position < 0 || position > f.info.size {
		return 0, &fs.PathError{Op: "seek", Path: f.info.fullName, Err: fs.ErrInvalid}
	}
	f.offset = position
	if f.reader != nil {
		return f.reader.Seek(position, io.SeekStart)
	}
	return position, nil
}

type zipDir struct {
	mu      sync.Mutex
	info    *assetInfo
	entries []fs.DirEntry
	offset  int
	closed  bool
}

func (d *zipDir) Close() error {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.closed = true
	return nil
}
func (d *zipDir) Stat() (fs.FileInfo, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.closed {
		return nil, fs.ErrClosed
	}
	return d.info, nil
}
func (d *zipDir) Read([]byte) (int, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.closed {
		return 0, fs.ErrClosed
	}
	return 0, &fs.PathError{Op: "read", Path: d.info.fullName, Err: errors.New("is a directory")}
}
func (d *zipDir) ReadDir(count int) ([]fs.DirEntry, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.closed {
		return nil, fs.ErrClosed
	}
	remaining := len(d.entries) - d.offset
	if remaining == 0 && count > 0 {
		return nil, io.EOF
	}
	if count > 0 && remaining > count {
		remaining = count
	}
	result := make([]fs.DirEntry, remaining)
	copy(result, d.entries[d.offset:d.offset+remaining])
	d.offset += remaining
	return result, nil
}

// Keep a compile-time check for HTTP's range-capable content path.
var _ io.ReadSeekCloser = (*zipOpenFile)(nil)

func (f *zipFS) String() string {
	return fmt.Sprintf("embedded ZIP metadata (%d entries, %d-byte cache)", len(f.files), f.cache.limit)
}
