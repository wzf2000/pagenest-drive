//go:build linux && go1.24

package reloadobject

import (
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/wzf2000/pagenest-drive/internal/reloadlocalio"
)

type transferReaderFunc func([]byte) (int, error)

func (f transferReaderFunc) Read(p []byte) (int, error) { return f(p) }

func transferChunk(index int64) localio.Chunk {
	length := int64(4)
	if index == 2 {
		length = 2
	}
	return localio.Chunk{Index: index, ChunkBytes: 4, TotalBytes: 10, ContentLength: length}
}

func TestRetainedTransferExclusiveAppendAndBoundedPrefix(t *testing.T) {
	root, storage, loc := testStorage(t)
	ctx := context.Background()
	live, _ := testPath(root, loc)
	write := func(index int64, data string) error {
		return storage.WriteRetainedChunk(ctx, loc, transferChunk(index), strings.NewReader(data), testProof)
	}
	if err := write(1, "EFGH"); !errors.Is(err, ErrObjectIdentity) {
		t.Fatalf("later chunk must not create a missing object: %v", err)
	}
	if err := write(0, "ABCD"); err != nil {
		t.Fatal(err)
	}
	if err := write(0, "fail"); !errors.Is(err, ErrObjectIdentity) {
		t.Fatalf("first chunk must be exclusive: %v", err)
	}
	if err := write(2, "IJ"); !errors.Is(err, ErrObjectIdentity) {
		t.Fatalf("append requires exact predecessor extent: %v", err)
	}
	testContents(t, live, "ABCD")
	if info, err := os.Lstat(live); err != nil || info.Mode() != 0600 {
		t.Fatalf("expected private regular file: %v (%v)", info, err)
	}
	got, err := storage.WithRetainedPrefix(ctx, loc, 4, func(r io.ReaderAt) (string, error) {
		if _, leaked := r.(interface {
			Outer() (io.ReaderAt, int64, int64)
		}); leaked {
			t.Fatal("read callback could retrieve the unbounded underlying file")
		}
		at := make([]byte, 6)
		if n, err := r.ReadAt(at, 0); n != 4 || !errors.Is(err, io.EOF) || string(at[:n]) != "ABCD" {
			t.Fatalf("bounded prefix: %d %v %q", n, err, at)
		}
		if n, err := r.ReadAt(at, 4); n != 0 || !errors.Is(err, io.EOF) {
			t.Fatalf("read at checkpoint: %d %v", n, err)
		}
		return "digest", nil
	}, testProof)
	if err != nil || got != "digest" {
		t.Fatalf("read retained prefix: %q %v", got, err)
	}
	if err := write(1, "EFGH"); err != nil {
		t.Fatal(err)
	}
	if err := write(2, "IJ"); err != nil {
		t.Fatal(err)
	}
	testContents(t, live, "ABCDEFGHIJ")
}

func TestRetainedTransferRefusesUnsafeWitnessWithoutReading(t *testing.T) {
	ctx := context.Background()
	for _, kind := range []string{"quarantine", "symlink", "hardlink", "permissions"} {
		t.Run(kind, func(t *testing.T) {
			root, storage, loc := testStorage(t)
			live, cold := testPath(root, loc)
			outside := root + "/ordinary"
			testWrite(t, outside, "keep", 0600)
			want := ErrObjectIdentity
			var prepErr error
			switch kind {
			case "quarantine":
				testWrite(t, live, "ABCD", 0600)
				testWrite(t, cold, "hold", 0600)
				want = ErrQuarantine
			case "symlink":
				prepErr = os.Symlink(outside, live)
			case "hardlink":
				prepErr = os.Link(outside, live)
			case "permissions":
				testWrite(t, live, "ABCD", 0600)
				prepErr = os.Chmod(live, 0644)
			}
			if prepErr != nil {
				t.Fatal(prepErr)
			}
			reader := transferReaderFunc(func([]byte) (int, error) {
				t.Fatal("body consumed before authorizing its exact destination")
				return 0, io.EOF
			})
			if err := storage.WriteRetainedChunk(ctx, loc, transferChunk(1), reader, testProof); !errors.Is(err, want) {
				t.Fatalf("write admitted %s: %v", kind, err)
			}
			got, err := storage.WithRetainedPrefix(ctx, loc, 4, func(io.ReaderAt) (string, error) {
				t.Fatal("read callback received an unsafe witness")
				return "", nil
			}, testProof)
			if got != "" || !errors.Is(err, want) {
				t.Fatalf("prefix admitted %s: %q %v", kind, got, err)
			}
			testContents(t, outside, "keep")
			if kind == "quarantine" {
				testContents(t, cold, "hold")
			}
		})
	}
}

func TestRetainedTransferFramingAndWriteBuffer(t *testing.T) {
	ctx := context.Background()
	for _, tc := range []struct {
		name, data, stored string
		want               error
	}{
		{"short", "ABC", "ABC", io.ErrUnexpectedEOF},
		{"excess", "ABCDE", "ABCD", localio.ErrExcessBody},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root, storage, loc := testStorage(t)
			if err := storage.WriteRetainedChunk(ctx, loc, transferChunk(0), strings.NewReader(tc.data), testProof); !errors.Is(err, tc.want) {
				t.Fatalf("wrong framing error: %v", err)
			}
			live, _ := testPath(root, loc)
			testContents(t, live, tc.stored)
		})
	}
	root, storage, loc := testStorage(t)
	size := int64(localio.WriteBufferBytes*2 + 7)
	payload := bytes.Repeat([]byte{'x'}, int(size))
	source := bytes.NewReader(payload)
	reader := transferReaderFunc(func(p []byte) (int, error) {
		if len(p) > localio.WriteBufferBytes {
			t.Fatalf("unbounded read: %d", len(p))
		}
		return source.Read(p)
	})
	chunk := localio.Chunk{ChunkBytes: size, TotalBytes: size + 10, ContentLength: size}
	if err := storage.WriteRetainedChunk(ctx, loc, chunk, reader, testProof); err != nil {
		t.Fatal(err)
	}
	live, _ := testPath(root, loc)
	testContents(t, live, string(payload))
}

func TestRetainedTransferRechecksClaimNameAndReadMetadata(t *testing.T) {
	ctx := context.Background()
	t.Run("write rechecks claim after streaming", func(t *testing.T) {
		root, storage, loc := testStorage(t)
		lost := errors.New("test writer claim ended")
		checks := 0
		proof := func(context.Context, Locator) error {
			checks++
			if checks > 1 {
				return lost
			}
			return nil
		}
		if err := storage.WriteRetainedChunk(ctx, loc, transferChunk(0), strings.NewReader("ABCD"), proof); !errors.Is(err, ErrWriterExclusion) || !errors.Is(err, lost) {
			t.Fatalf("failed claim must not acknowledge a completed write: %v", err)
		}
		live, _ := testPath(root, loc)
		testContents(t, live, "ABCD")
	})
	t.Run("write refuses post-copy replacement and preserves names", func(t *testing.T) {
		root, storage, loc := testStorage(t)
		live, _ := testPath(root, loc)
		saved := root + "/old-inode"
		source := strings.NewReader("ABCD")
		changed := false
		reader := transferReaderFunc(func(p []byte) (int, error) {
			if !changed {
				changed = true
				if err := os.Rename(live, saved); err != nil {
					t.Fatal(err)
				}
				testWrite(t, live, "keep", 0600)
			}
			return source.Read(p)
		})
		if err := storage.WriteRetainedChunk(ctx, loc, transferChunk(0), reader, testProof); !errors.Is(err, ErrObjectIdentity) {
			t.Fatalf("mismatched name was acknowledged: %v", err)
		}
		testContents(t, saved, "ABCD")
		testContents(t, live, "keep")
	})
	t.Run("same-size metadata change suppresses digest", func(t *testing.T) {
		root, storage, loc := testStorage(t)
		live, _ := testPath(root, loc)
		testWrite(t, live, "ABCD", 0600)
		got, err := storage.WithRetainedPrefix(ctx, loc, 4, func(r io.ReaderAt) (string, error) {
			buffer := make([]byte, 4)
			if n, err := r.ReadAt(buffer, 0); n != len(buffer) || err != nil || string(buffer) != "ABCD" {
				t.Fatalf("prefix witness: %q %v", buffer, err)
			}
			different := time.Unix(100, 0)
			if err := os.Chtimes(live, different, different); err != nil {
				t.Fatal(err)
			}
			return "digest", nil
		}, testProof)
		if got != "" || !errors.Is(err, ErrObjectIdentity) {
			t.Fatalf("changed metadata should fail verification: %q %v", got, err)
		}
	})
}

func TestRetainedTransferAllowsIndependentStreamDuringBlockedBodyOrPrefix(t *testing.T) {
	for _, first := range []string{"write", "prefix"} {
		t.Run(first, func(t *testing.T) {
			root, storage, loc := testStorage(t)
			second, err := OpenStorageRoot(root, storage.Identity())
			if err != nil {
				t.Fatal(err)
			}
			defer second.Close()
			other, err := ForSession("45877bde-fa14-8073-acb9-3b0f73c77aa8")
			if err != nil {
				t.Fatal(err)
			}
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			ready := make(chan struct{})
			unblock := make(chan struct{})
			done := make(chan error, 1)
			gate := func() error {
				close(ready)
				select {
				case <-unblock:
					return nil
				case <-ctx.Done():
					return ctx.Err()
				}
			}
			if first == "prefix" {
				live, _ := testPath(root, loc)
				testWrite(t, live, "ABCD", 0600)
				go func() {
					_, err := storage.WithRetainedPrefix(ctx, loc, 4, func(io.ReaderAt) (string, error) {
						return "digest", gate()
					}, testProof)
					done <- err
				}()
			} else {
				source := strings.NewReader("ABCD")
				entered := false
				reader := transferReaderFunc(func(p []byte) (int, error) {
					if !entered {
						entered = true
						if err := gate(); err != nil {
							return 0, err
						}
					}
					return source.Read(p)
				})
				go func() { done <- storage.WriteRetainedChunk(ctx, loc, transferChunk(0), reader, testProof) }()
			}
			select {
			case <-ready:
			case err := <-done:
				t.Fatalf("first transfer failed before the gate: %v", err)
			case <-ctx.Done():
				t.Fatal("first transfer did not start")
			}
			independentCtx, stop := context.WithTimeout(ctx, 2*time.Second)
			err = second.WriteRetainedChunk(independentCtx, other, transferChunk(0), strings.NewReader("WXYZ"), testProof)
			stop()
			close(unblock)
			if firstErr := <-done; firstErr != nil || err != nil {
				t.Fatalf("global lock blocked another upload: first %v, independent %v", firstErr, err)
			}
			otherLive, _ := testPath(root, other)
			testContents(t, otherLive, "WXYZ")
		})
	}
}
