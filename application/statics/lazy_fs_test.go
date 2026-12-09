package statics

import (
	"archive/zip"
	"bytes"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/wzf2000/pagenest-drive/application/constants"
	"github.com/wzf2000/pagenest-drive/pkg/logging"
)

var staticTestModTime = time.Date(2020, time.January, 2, 3, 4, 5, 0, time.UTC)

type staticZipTestEntry struct {
	name string
	data []byte
}

func staticTestArchive(t *testing.T, entries ...staticZipTestEntry) string {
	t.Helper()
	var archive bytes.Buffer
	writer := zip.NewWriter(&archive)
	for _, entry := range entries {
		f, err := writer.CreateHeader(&zip.FileHeader{Name: entry.name, Method: zip.Deflate})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := f.Write(entry.data); err != nil {
			t.Fatal(err)
		}
	}
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}
	return archive.String()
}

func staticTestFS(t *testing.T, limit, maxEntry int64, entries ...staticZipTestEntry) *zipFS {
	t.Helper()
	f, err := newZIPFS(staticTestArchive(t, entries...), staticTestModTime, limit, maxEntry)
	if err != nil {
		t.Fatal(err)
	}
	return f
}

func staticTestCacheState(f *zipFS) (used int64, loads uint64, entries int) {
	f.cache.mu.Lock()
	defer f.cache.mu.Unlock()
	return f.cache.used, f.cache.loads, len(f.cache.entries)
}

func staticTestRead(t *testing.T, f fs.FS, name string) []byte {
	t.Helper()
	data, err := fs.ReadFile(f, name)
	if err != nil {
		t.Fatalf("read %s: %v", name, err)
	}
	return data
}

func TestStaticLazyEmbeddedResourcesRetainExactBytes(t *testing.T) {
	logger := logging.NewConsoleLogger(logging.LevelError)
	f, ok := NewStaticFS(logger).(*zipFS)
	if !ok {
		t.Fatal("NewStaticFS did not return the on-demand ZIP filesystem")
	}
	if used, loads, entries := staticTestCacheState(f); used != 0 || loads != 0 || entries != 0 {
		t.Fatalf("metadata construction inflated resources: bytes=%d loads=%d entries=%d", used, loads, entries)
	}
	original, err := zip.NewReader(strings.NewReader(zipContent), int64(len(zipContent)))
	if err != nil {
		t.Fatal(err)
	}
	files := 0
	for _, entry := range original.File {
		if entry.FileInfo().IsDir() {
			continue
		}
		files++
		reader, err := entry.Open()
		if err != nil {
			t.Fatal(err)
		}
		want, readErr := io.ReadAll(reader)
		closeErr := reader.Close()
		if readErr != nil || closeErr != nil {
			t.Fatalf("original resource %s: read=%v close=%v", entry.Name, readErr, closeErr)
		}
		got := staticTestRead(t, f, entry.Name)
		if len(got) != len(want) || sha256.Sum256(got) != sha256.Sum256(want) {
			t.Fatalf("resource bytes changed: %s", entry.Name)
		}
		info, err := fs.Stat(f, entry.Name)
		if err != nil || info.IsDir() || info.Size() != int64(len(want)) || info.Mode().Perm() != 0444 {
			t.Fatalf("resource metadata changed for %s: info=%v err=%v", entry.Name, info, err)
		}
		if used, _, _ := staticTestCacheState(f); used > 8<<20 {
			t.Fatalf("resource cache exceeds its 8MiB bound after %s: %d", entry.Name, used)
		}
	}
	// Feature frontend builds legitimately change the chunk inventory. Compare
	// every embedded entry and its metadata above, rather than mistaking the
	// historical production archive's count for a source-build invariant.
	if files == 0 {
		t.Fatal("embedded frontend archive is empty")
	}
	served, err := fs.Sub(f, "assets/build")
	if err != nil {
		t.Fatal(err)
	}
	for _, required := range []string{"index.html", "static/img/logo.svg", "static/img/logo_light.svg"} {
		if info, err := fs.Stat(served, required); err != nil || info.IsDir() || info.Size() == 0 {
			t.Fatalf("required frontend resource missing or empty: %s (%v)", required, err)
		}
	}
	walked := 0
	if err := fs.WalkDir(f, ".", func(_ string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if !entry.IsDir() {
			walked++
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if walked != files {
		t.Fatalf("walk inventory mismatch: got %d want %d", walked, files)
	}
}

func TestStaticLazyMetadataDirectoryAndInvalidPaths(t *testing.T) {
	f := staticTestFS(t, 64, 64,
		staticZipTestEntry{"z.txt", []byte("last")},
		staticZipTestEntry{"dir/b.txt", []byte("beta")},
		staticZipTestEntry{"dir/a.txt", []byte("alpha")},
		staticZipTestEntry{"dir/nested/中文.txt", []byte("hello")},
	)
	for _, name := range []string{".", "dir", "dir/nested", "dir/a.txt"} {
		info, err := fs.Stat(f, name)
		if err != nil || (name != "." && !info.ModTime().Equal(staticTestModTime)) {
			t.Fatalf("stat %q: info=%v err=%v", name, info, err)
		}
		if name == "." && !info.ModTime().IsZero() {
			t.Fatalf("synthetic root modification time changed from the legacy zero value: %v", info.ModTime())
		}
		if name != "dir/a.txt" && (!info.IsDir() || info.Mode().Perm() != 0555) {
			t.Fatalf("directory metadata for %q is incorrect: %v", name, info)
		}
	}
	children, err := fs.ReadDir(f, "dir")
	if err != nil {
		t.Fatal(err)
	}
	names := make([]string, len(children))
	for i, child := range children {
		names[i] = child.Name()
		info, err := child.Info()
		if err != nil || !info.ModTime().Equal(staticTestModTime) {
			t.Fatalf("direntry info %q: %v", child.Name(), err)
		}
	}
	if strings.Join(names, ",") != "a.txt,b.txt,nested" || !sort.StringsAreSorted(names) {
		t.Fatalf("directory ordering: %v", names)
	}
	directory, err := f.Open("dir")
	if err != nil {
		t.Fatal(err)
	}
	defer directory.Close()
	dr, ok := directory.(fs.ReadDirFile)
	if !ok {
		t.Fatal("directory handle is not fs.ReadDirFile")
	}
	for i := 0; i < len(names); i++ {
		part, err := dr.ReadDir(1)
		if err != nil || len(part) != 1 || part[0].Name() != names[i] {
			t.Fatalf("directory cursor %d: entries=%v err=%v", i, part, err)
		}
	}
	if part, err := dr.ReadDir(1); len(part) != 0 || !errors.Is(err, io.EOF) {
		t.Fatalf("positive-count directory EOF: %v %v", part, err)
	}
	if part, err := dr.ReadDir(-1); len(part) != 0 || err != nil {
		t.Fatalf("all-entry directory EOF: %v %v", part, err)
	}
	for _, name := range []string{"", "/", "/z.txt", "../z.txt", "dir/../z.txt", "dir//a.txt", "dir/./a.txt", "dir/", "missing", "dir/a.txt/child", "\x00"} {
		if file, err := f.Open(name); err == nil {
			file.Close()
			t.Errorf("unsafe or missing path opened: %q", name)
		}
	}
	if _, err := fs.ReadDir(f, "dir/a.txt"); err == nil {
		t.Fatal("reading a regular file as a directory succeeded")
	}
	if used, loads, entries := staticTestCacheState(f); used != 0 || loads != 0 || entries != 0 {
		t.Fatalf("stat/read-directory/invalid paths inflated data: bytes=%d loads=%d entries=%d", used, loads, entries)
	}
}

func TestStaticLazySeekCloseAndReadFileCopies(t *testing.T) {
	want := []byte("0123456789abcdef")
	f := staticTestFS(t, 64, 64, staticZipTestEntry{"file.txt", want})
	file, err := f.Open("file.txt")
	if err != nil {
		t.Fatal(err)
	}
	seeker, ok := file.(io.Seeker)
	if !ok {
		t.Fatal("regular static file does not support seeking")
	}
	if position, err := seeker.Seek(4, io.SeekStart); err != nil || position != 4 {
		t.Fatalf("seek from start: %d %v", position, err)
	}
	part := make([]byte, 3)
	if _, err := io.ReadFull(file, part); err != nil || !bytes.Equal(part, []byte("456")) {
		t.Fatalf("read after seek: %q %v", part, err)
	}
	if position, err := seeker.Seek(-2, io.SeekCurrent); err != nil || position != 5 {
		t.Fatalf("seek from current: %d %v", position, err)
	}
	if position, err := seeker.Seek(-3, io.SeekEnd); err != nil || position != 13 {
		t.Fatalf("seek from end: %d %v", position, err)
	}
	tail, err := io.ReadAll(file)
	if err != nil || !bytes.Equal(tail, []byte("def")) {
		t.Fatalf("read tail: %q %v", tail, err)
	}
	for _, request := range []struct {
		offset int64
		whence int
	}{{-1, io.SeekStart}, {17, io.SeekStart}, {0, 99}} {
		if _, err := seeker.Seek(request.offset, request.whence); err == nil {
			t.Errorf("invalid seek accepted: %+v", request)
		}
	}
	if err := file.Close(); err != nil {
		t.Fatal(err)
	}
	if err := file.Close(); err != nil {
		t.Fatalf("idempotent close: %v", err)
	}
	if _, err := file.Read(part); !errors.Is(err, fs.ErrClosed) {
		t.Fatalf("read after close: %v", err)
	}
	if _, err := seeker.Seek(0, io.SeekStart); !errors.Is(err, fs.ErrClosed) {
		t.Fatalf("seek after close: %v", err)
	}
	first := staticTestRead(t, f, "file.txt")
	first[0] = 'X'
	second := staticTestRead(t, f, "file.txt")
	if !bytes.Equal(second, want) {
		t.Fatal("caller mutation of ReadFile bytes corrupted cache")
	}
}

func TestStaticLazyLRUBoundAndDisabledCache(t *testing.T) {
	f := staticTestFS(t, 12, 8,
		staticZipTestEntry{"a.txt", []byte("aaaaaa")},
		staticZipTestEntry{"b.txt", []byte("bbbbbb")},
		staticZipTestEntry{"c.txt", []byte("cccccc")},
	)
	for _, name := range []string{"a.txt", "b.txt", "a.txt", "c.txt"} {
		staticTestRead(t, f, name)
		if used, _, _ := staticTestCacheState(f); used > 12 {
			t.Fatalf("LRU exceeds declared byte bound: %d", used)
		}
	}
	if used, loads, entries := staticTestCacheState(f); used != 12 || loads != 3 || entries != 2 {
		t.Fatalf("LRU state after touch/evict: bytes=%d loads=%d entries=%d", used, loads, entries)
	}
	staticTestRead(t, f, "a.txt")
	if _, loads, _ := staticTestCacheState(f); loads != 3 {
		t.Fatalf("recently touched asset was incorrectly evicted: loads=%d", loads)
	}
	staticTestRead(t, f, "b.txt")
	if used, loads, entries := staticTestCacheState(f); used != 12 || loads != 4 || entries != 2 {
		t.Fatalf("evicted asset reload: bytes=%d loads=%d entries=%d", used, loads, entries)
	}
	disabled := staticTestFS(t, 0, 0, staticZipTestEntry{"small.txt", []byte("small")})
	for i := 0; i < 2; i++ {
		staticTestRead(t, disabled, "small.txt")
		if used, loads, entries := staticTestCacheState(disabled); used != 0 || loads != uint64(i+1) || entries != 0 {
			t.Fatalf("disabled cache retained bytes: bytes=%d loads=%d entries=%d", used, loads, entries)
		}
	}
}

func TestStaticLazyLargeConcurrentHandlesShareAndRelease(t *testing.T) {
	want := bytes.Repeat([]byte("on-demand-static-data\x00"), 1024)
	f := staticTestFS(t, 4096, 1024, staticZipTestEntry{"large.bin", want})
	held, err := f.Open("large.bin")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := held.Read(make([]byte, 1)); err != nil {
		t.Fatal(err)
	}
	if used, loads, entries := staticTestCacheState(f); used != 0 || loads != 1 || entries != 1 {
		t.Fatalf("large open should be active but not cached: bytes=%d loads=%d entries=%d", used, loads, entries)
	}
	const workers = 64
	var wg sync.WaitGroup
	errorsFound := make(chan error, workers)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			file, err := f.Open("large.bin")
			if err != nil {
				errorsFound <- err
				return
			}
			got, readErr := io.ReadAll(file)
			closeErr := file.Close()
			if readErr != nil || closeErr != nil || !bytes.Equal(got, want) {
				errorsFound <- fmt.Errorf("shared asset: read=%v close=%v equal=%v", readErr, closeErr, bytes.Equal(got, want))
			}
		}()
	}
	wg.Wait()
	close(errorsFound)
	for err := range errorsFound {
		t.Error(err)
	}
	if used, loads, entries := staticTestCacheState(f); used != 0 || loads != 1 || entries != 1 {
		t.Fatalf("same active resource repeatedly decompressed: bytes=%d loads=%d entries=%d", used, loads, entries)
	}
	if err := held.Close(); err != nil {
		t.Fatal(err)
	}
	if used, loads, entries := staticTestCacheState(f); used != 0 || loads != 1 || entries != 0 {
		t.Fatalf("last close retained uncached resource: bytes=%d loads=%d entries=%d", used, loads, entries)
	}
	if got := staticTestRead(t, f, "large.bin"); !bytes.Equal(got, want) {
		t.Fatal("large resource changed after eviction")
	}
	if used, loads, entries := staticTestCacheState(f); used != 0 || loads != 2 || entries != 0 {
		t.Fatalf("large resource second lifecycle: bytes=%d loads=%d entries=%d", used, loads, entries)
	}
}

func TestStaticLazyHTTPGetHeadRangeAndConditional(t *testing.T) {
	want := []byte("0123456789abcdef")
	f := staticTestFS(t, 64, 64, staticZipTestEntry{"file.txt", want})
	handler := http.FileServer(http.FS(f))
	request := func(method string, headers map[string]string) *httptest.ResponseRecorder {
		t.Helper()
		req := httptest.NewRequest(method, "/file.txt", nil)
		for key, value := range headers {
			req.Header.Set(key, value)
		}
		recorder := httptest.NewRecorder()
		handler.ServeHTTP(recorder, req)
		return recorder
	}
	// HEAD and conditional hits must not inflate an asset merely to obtain
	// its size, modification time or seek position.
	head := request(http.MethodHead, nil)
	if head.Code != http.StatusOK || head.Body.Len() != 0 || head.Header().Get("Content-Length") != "16" {
		t.Fatalf("HEAD: code=%d body=%d headers=%v", head.Code, head.Body.Len(), head.Header())
	}
	notModified := request(http.MethodGet, map[string]string{"If-Modified-Since": staticTestModTime.Format(http.TimeFormat)})
	if notModified.Code != http.StatusNotModified || notModified.Body.Len() != 0 {
		t.Fatalf("conditional GET: code=%d body=%q", notModified.Code, notModified.Body.Bytes())
	}
	if used, loads, entries := staticTestCacheState(f); used != 0 || loads != 0 || entries != 0 {
		t.Fatalf("HEAD/304 inflated resource: bytes=%d loads=%d entries=%d", used, loads, entries)
	}
	full := request(http.MethodGet, nil)
	if full.Code != http.StatusOK || !bytes.Equal(full.Body.Bytes(), want) {
		t.Fatalf("GET: code=%d body=%q", full.Code, full.Body.Bytes())
	}
	if full.Header().Get("Last-Modified") != staticTestModTime.Format(http.TimeFormat) {
		t.Fatalf("Last-Modified changed: %q", full.Header().Get("Last-Modified"))
	}
	if full.Header().Get("Content-Length") != "16" || full.Header().Get("Accept-Ranges") != "bytes" {
		t.Fatalf("GET transfer headers: %v", full.Header())
	}
	head = request(http.MethodHead, nil)
	if head.Code != http.StatusOK || head.Body.Len() != 0 || head.Header().Get("Content-Length") != "16" {
		t.Fatalf("HEAD: code=%d body=%d headers=%v", head.Code, head.Body.Len(), head.Header())
	}
	partial := request(http.MethodGet, map[string]string{"Range": "bytes=3-7"})
	if partial.Code != http.StatusPartialContent || !bytes.Equal(partial.Body.Bytes(), want[3:8]) || partial.Header().Get("Content-Range") != "bytes 3-7/16" {
		t.Fatalf("Range: code=%d body=%q headers=%v", partial.Code, partial.Body.Bytes(), partial.Header())
	}
	notModified = request(http.MethodGet, map[string]string{"If-Modified-Since": full.Header().Get("Last-Modified")})
	if notModified.Code != http.StatusNotModified || notModified.Body.Len() != 0 {
		t.Fatalf("conditional GET: code=%d body=%q", notModified.Code, notModified.Body.Bytes())
	}
	invalidRange := request(http.MethodGet, map[string]string{"Range": "bytes=99-100"})
	if invalidRange.Code != http.StatusRequestedRangeNotSatisfiable {
		t.Fatalf("unsatisfiable Range: %d", invalidRange.Code)
	}
}

func TestStaticLazyGinExistsDoesNotInflate(t *testing.T) {
	f := staticTestFS(t, 64, 64, staticZipTestEntry{"nested/file.txt", []byte("unchanged")})
	ginFS := &GinFS{FS: http.FS(f), metadata: f}
	for _, name := range []string{"/nested/file.txt", "nested/file.txt", "/nested", "/"} {
		if !ginFS.Exists("/", name) {
			t.Errorf("existing static resource not found: %q", name)
		}
	}
	for _, name := range []string{"/missing", "/../nested/file.txt", "/nested/../file.txt"} {
		if ginFS.Exists("/", name) {
			t.Errorf("unsafe or missing static resource reported present: %q", name)
		}
	}
	if used, loads, entries := staticTestCacheState(f); used != 0 || loads != 0 || entries != 0 {
		t.Fatalf("Exists inflated data: bytes=%d loads=%d entries=%d", used, loads, entries)
	}
}

func TestStaticLazyDiskPriorityVersionCloseAndEject(t *testing.T) {
	logger := logging.NewConsoleLogger(logging.LevelError)
	versionBytes := []byte(fmt.Sprintf(`{"name":"pagenest-drive-frontend","version":%q}`, constants.BackendVersion))
	archive := staticTestFS(t, 1024, 1024,
		staticZipTestEntry{"assets/build/version.json", versionBytes},
		staticZipTestEntry{"assets/build/index.html", []byte("<html>unchanged</html>")},
		staticZipTestEntry{"assets/build/nested/中文.txt", []byte("bytes\x00retained\n")},
	)
	missingDirectory := filepath.Join(t.TempDir(), "does-not-exist")
	supplierCalls := 0
	embedded, err := newServerStaticFSAt(logger, func() fs.FS {
		supplierCalls++
		return archive
	}, false, missingDirectory)
	if err != nil || supplierCalls != 1 {
		t.Fatalf("embedded resource initialization: calls=%d err=%v", supplierCalls, err)
	}
	if !embedded.Exists("/", "/index.html") {
		t.Fatal("embedded resource unavailable after version validation")
	}
	archive.cache.mu.Lock()
	for key, entry := range archive.cache.entries {
		if entry.refs != 0 {
			t.Errorf("version validation leaked active handle %s: %d refs", key, entry.refs)
		}
	}
	archive.cache.mu.Unlock()
	destination := filepath.Join(t.TempDir(), "ejected-static")
	if err := ejectTo(logger, archive, destination); err != nil {
		t.Fatal(err)
	}
	for name, want := range map[string][]byte{
		"version.json":  versionBytes,
		"index.html":    []byte("<html>unchanged</html>"),
		"nested/中文.txt": []byte("bytes\x00retained\n"),
	} {
		got, err := os.ReadFile(filepath.Join(destination, name))
		if err != nil || !bytes.Equal(got, want) {
			t.Fatalf("ejected %s changed: equal=%v err=%v", name, bytes.Equal(got, want), err)
		}
	}
	supplierCalls = 0
	disk, err := newServerStaticFSAt(logger, func() fs.FS {
		supplierCalls++
		panic("disk directory must bypass embedded supplier")
	}, false, destination)
	if err != nil || supplierCalls != 0 {
		t.Fatalf("disk priority initialized embedded resources: calls=%d err=%v", supplierCalls, err)
	}
	opened, err := disk.Open("nested/中文.txt")
	if err != nil {
		t.Fatal(err)
	}
	got, readErr := io.ReadAll(opened)
	closeErr := opened.Close()
	if readErr != nil || closeErr != nil || !bytes.Equal(got, []byte("bytes\x00retained\n")) {
		t.Fatalf("disk-backed resource: read=%v close=%v equal=%v", readErr, closeErr, bytes.Equal(got, []byte("bytes\x00retained\n")))
	}
}

func TestStaticLazyRejectsInvalidArchives(t *testing.T) {
	for name, data := range map[string]string{
		"empty":                    "",
		"not-zip":                  "not a zip archive",
		"duplicate-file":           staticTestArchive(t, staticZipTestEntry{"a", []byte("1")}, staticZipTestEntry{"a", []byte("2")}),
		"absolute-path":            staticTestArchive(t, staticZipTestEntry{"/a", []byte("1")}),
		"traversal-path":           staticTestArchive(t, staticZipTestEntry{"../a", []byte("1")}),
		"unclean-path":             staticTestArchive(t, staticZipTestEntry{"a/../b", []byte("1")}),
		"file-directory-collision": staticTestArchive(t, staticZipTestEntry{"a", []byte("1")}, staticZipTestEntry{"a/b", []byte("2")}),
	} {
		t.Run(name, func(t *testing.T) {
			if _, err := newZIPFS(data, staticTestModTime, 64, 64); err == nil {
				t.Fatal("invalid resource archive accepted")
			}
		})
	}
}

func TestStaticLazyCorruptContentIsRejectedAndNotCached(t *testing.T) {
	var buffer bytes.Buffer
	writer := zip.NewWriter(&buffer)
	file, err := writer.CreateHeader(&zip.FileHeader{Name: "corrupt.bin", Method: zip.Store})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := file.Write([]byte("synthetic-crc-validation")); err != nil {
		t.Fatal(err)
	}
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}
	data := append([]byte{}, buffer.Bytes()...)
	original, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		t.Fatal(err)
	}
	offset, err := original.File[0].DataOffset()
	if err != nil {
		t.Fatal(err)
	}
	data[int(offset)] ^= 0xff // Keep the original central-directory CRC.
	f, err := newZIPFS(string(data), staticTestModTime, 1024, 1024)
	if err != nil {
		t.Fatal(err)
	}
	for attempt := 1; attempt <= 2; attempt++ {
		if _, err := fs.ReadFile(f, "corrupt.bin"); !errors.Is(err, zip.ErrChecksum) {
			t.Fatalf("corrupt asset did not fail CRC on attempt %d: %v", attempt, err)
		}
		if used, loads, entries := staticTestCacheState(f); used != 0 || loads != uint64(attempt) || entries != 0 {
			t.Fatalf("failed load poisoned cache on attempt %d: bytes=%d loads=%d entries=%d", attempt, used, loads, entries)
		}
	}
}
