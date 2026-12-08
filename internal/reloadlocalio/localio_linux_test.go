//go:build linux && go1.25

package localio

import (
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func fixture(t *testing.T) (*os.Root, string) {
	t.Helper()
	dir := t.TempDir()
	if err := os.Mkdir(filepath.Join(dir, "objects"), 0700); err != nil {
		t.Fatal(err)
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := root.Close(); err != nil {
			t.Error(err)
		}
	})
	return root, dir
}

func readOwned(t *testing.T, root *os.Root, path, expected string) {
	t.Helper()
	contents, err := root.ReadFile(path)
	if err != nil || string(contents) != expected {
		t.Fatalf("read %q: got %q, want %q, err=%v", path, contents, expected, err)
	}
}

func TestWriteChunkExactCreateAppendAndTail(t *testing.T) {
	root, _ := fixture(t)
	ctx := context.Background()
	const path = "objects/测试.bin"
	for idx, contents := range []string{"abc", "def", "g"} {
		chunk := Chunk{Index: int64(idx), ChunkBytes: 3, TotalBytes: 7, ContentLength: int64(len(contents))}
		offset, length, err := chunk.Extent()
		if err != nil || offset != int64(idx*3) || length != int64(len(contents)) {
			t.Fatalf("extent: offset=%d length=%d err=%v", offset, length, err)
		}
		if err := WriteChunk(ctx, root, path, chunk, strings.NewReader(contents)); err != nil {
			t.Fatalf("chunk %d: %v", idx, err)
		}
		readOwned(t, root, path, "abcdefg"[:int(offset+length)])
	}
	info, err := root.Lstat(path)
	if err != nil || info.Mode().Perm() != 0600 {
		t.Fatalf("expected private regular file: %v, %v", info, err)
	}
}

func TestEnsureParentCreatesExactAncestorsAndRefusesAliases(t *testing.T) {
	root, _ := fixture(t)
	ctx := context.Background()
	if err := EnsureParent(ctx, root, "a/b/upload.bin"); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"a", "a/b"} {
		info, err := root.Lstat(name)
		if err != nil || !info.IsDir() || info.Mode().Perm() != 0700 {
			t.Fatalf("unexpected private parent %q %v %v", name, info, err)
		}
	}
	if err := root.Symlink("a", "alias"); err != nil {
		t.Fatal(err)
	}
	if err := EnsureParent(ctx, root, "alias/c/upload.bin"); !errors.Is(err, ErrEntity) {
		t.Fatalf("directory alias accepted: %v", err)
	}
	if _, err := root.Stat("a/c"); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("alias created a new descendant: %v", err)
	}
}

type unusableBody struct{}

func (unusableBody) Read([]byte) (int, error) { panic("malformed chunk must not consume its body") }

func TestRejectMalformedGeometryBeforeOpeningAnything(t *testing.T) {
	root, _ := fixture(t)
	ctx := context.Background()
	for _, chunk := range []Chunk{{0, 3, 7, -1}, {0, 3, 7, 2}, {2, 3, 7, 3}, {3, 3, 7, 1}, {-1, 3, 7, 3},
		{maxExactBytes, 3, 7, 3}, {0, 0, 7, 1}, {0, 7, 7, 7}, {0, 3, maxExactBytes + 1, 3}, {0, 3, 0, 3}} {
		if err := WriteChunk(ctx, root, "objects/refused", chunk, unusableBody{}); !errors.Is(err, ErrExtent) {
			t.Fatalf("accepted %+v: %v", chunk, err)
		}
	}
	if _, err := root.Lstat("objects/refused"); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("invalid header created object: %v", err)
	}
	for _, path := range []string{"", "../refused", "objects/../refused", "/tmp/refused", "./objects/refused", "objects//refused", "objects/\x00", "."} {
		if err := WriteChunk(ctx, root, path, Chunk{0, 3, 7, 3}, unusableBody{}); !errors.Is(err, ErrEntity) {
			t.Fatalf("accepted noncanonical path %q: %v", path, err)
		}
	}
}

func TestNoOverwriteNoHolesAndNoSkippingAnExistingExtent(t *testing.T) {
	root, _ := fixture(t)
	ctx := context.Background()
	const path = "objects/existing"
	if err := root.WriteFile(path, []byte("seed"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := WriteChunk(ctx, root, path, Chunk{0, 3, 7, 3}, unusableBody{}); !errors.Is(err, os.ErrExist) {
		t.Fatalf("first chunk did not refuse existing file: %v", err)
	}
	for _, index := range []int64{1, 2} {
		length := min(3, 7-index*3)
		if err := WriteChunk(ctx, root, path, Chunk{index, 3, 7, length}, unusableBody{}); !errors.Is(err, ErrExtent) {
			t.Fatalf("append at wrong extent %d was accepted: %v", index, err)
		}
	}
	if err := WriteChunk(ctx, root, "objects/missing", Chunk{1, 3, 7, 3}, unusableBody{}); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("append created missing object: %v", err)
	}
	readOwned(t, root, path, "seed")
}

func TestShortAndOverlongBodiesAreNotAcknowledgedOrTruncated(t *testing.T) {
	root, _ := fixture(t)
	ctx := context.Background()
	if err := WriteChunk(ctx, root, "objects/short", Chunk{0, 3, 7, 3}, strings.NewReader("ab")); !errors.Is(err, io.ErrUnexpectedEOF) {
		t.Fatalf("short first chunk: %v", err)
	}
	readOwned(t, root, "objects/short", "ab")
	if err := WriteChunk(ctx, root, "objects/short", Chunk{1, 3, 7, 3}, unusableBody{}); !errors.Is(err, ErrExtent) {
		t.Fatalf("partial file permitted a hole: %v", err)
	}
	if err := WriteChunk(ctx, root, "objects/long", Chunk{0, 3, 7, 3}, strings.NewReader("abcd")); !errors.Is(err, ErrExcessBody) {
		t.Fatalf("overlong first chunk: %v", err)
	}
	readOwned(t, root, "objects/long", "abc")
	// The caller must leave the writer claim blocked on those errors. The
	// I/O helper deliberately does not guess which writes may be retried.
}

type boundedBody struct {
	remaining int
	maxRead   int
}

func (b *boundedBody) Read(buf []byte) (int, error) {
	b.maxRead = max(b.maxRead, len(buf))
	if b.remaining == 0 {
		return 0, io.EOF
	}
	n := min(b.remaining, len(buf))
	for i := range buf[:n] {
		buf[i] = 'x'
	}
	b.remaining -= n
	return n, nil
}

func TestStreamingBufferAndPreCanceledRequest(t *testing.T) {
	root, _ := fixture(t)
	const length = 2*WriteBufferBytes + 5
	chunk := Chunk{0, length, length + 1, length}
	body := &boundedBody{remaining: length}
	if err := WriteChunk(context.Background(), root, "objects/streamed", chunk, body); err != nil {
		t.Fatal(err)
	}
	if body.maxRead != WriteBufferBytes || body.remaining != 0 {
		t.Fatalf("unexpected read buffer footprint: %+v", body)
	}
	stuff, err := root.ReadFile("objects/streamed")
	if err != nil || !bytes.Equal(stuff, bytes.Repeat([]byte{'x'}, length)) {
		t.Fatalf("unexpected streamed bytes: %d, %v", len(stuff), err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := WriteChunk(ctx, root, "objects/canceled", chunk, unusableBody{}); !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled request returned %v", err)
	}
	if _, err := root.Lstat("objects/canceled"); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("canceled request created object: %v", err)
	}
}

func TestRejectFinalSymlinksAndHardLinks(t *testing.T) {
	root, dir := fixture(t)
	ctx := context.Background()
	if err := root.WriteFile("objects/owned", []byte("abc"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := root.Symlink("owned", "objects/link"); err != nil {
		t.Fatal(err)
	}
	if err := WriteChunk(ctx, root, "objects/link", Chunk{0, 3, 7, 3}, unusableBody{}); !errors.Is(err, os.ErrExist) {
		t.Fatalf("first chunk followed final symlink: %v", err)
	}
	if err := WriteChunk(ctx, root, "objects/link", Chunk{1, 3, 7, 3}, unusableBody{}); !errors.Is(err, ErrEntity) {
		t.Fatalf("append followed a final symlink: %v", err)
	}
	never := func(io.ReaderAt) (string, error) {
		t.Fatal("unowned object reached prefix callback")
		return "", ErrEntity
	}
	if _, err := WithPrefix(ctx, root, "objects/link", 3, never); !errors.Is(err, ErrEntity) {
		t.Fatalf("prefix followed a final symlink: %v", err)
	}
	readOwned(t, root, "objects/owned", "abc")
	if err := os.Link(filepath.Join(dir, "objects/owned"), filepath.Join(dir, "objects/alias")); err != nil {
		t.Fatal(err)
	}
	if _, err := WithPrefix(ctx, root, "objects/owned", 3, never); !errors.Is(err, ErrEntity) {
		t.Fatalf("prefix accepted a multiply-linked object: %v", err)
	}
}

func TestPrefixUsesBoundedDescriptorAndRefusesReplacement(t *testing.T) {
	root, _ := fixture(t)
	ctx := context.Background()
	const path = "objects/under-check"
	if err := WriteChunk(ctx, root, path, Chunk{0, 3, 7, 3}, strings.NewReader("abc")); err != nil {
		t.Fatal(err)
	}
	valid := func(src io.ReaderAt) (string, error) {
		var buf [4]byte
		n, err := src.ReadAt(buf[:], 0)
		if n != 3 || !errors.Is(err, io.EOF) || string(buf[:n]) != "abc" {
			t.Fatalf("prefix exposed incorrect extent: %d, %q, %v", n, buf[:n], err)
		}
		return "synthetic-digest", nil
	}
	if digest, err := WithPrefix(ctx, root, path, 3, valid); err != nil || digest != "synthetic-digest" {
		t.Fatalf("prefix returned %q, %v", digest, err)
	}
	if digest, err := WithPrefix(ctx, root, path, 2, valid); !errors.Is(err, ErrExtent) || digest != "" {
		t.Fatalf("unconfirmed suffix was accepted: %q, %v", digest, err)
	}
	if digest, err := WithPrefix(ctx, root, path, 3, func(src io.ReaderAt) (string, error) {
		if err := root.Rename(path, "objects/original"); err != nil {
			return "", err
		}
		if err := root.WriteFile(path, []byte("abc"), 0600); err != nil {
			return "", err
		}
		return valid(src)
	}); !errors.Is(err, ErrEntity) || digest != "" {
		t.Fatalf("replacement with identical bytes was admitted: %q, %v", digest, err)
	}
}
