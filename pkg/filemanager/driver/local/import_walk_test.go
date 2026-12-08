package local

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/cloudreve/Cloudreve/v4/pkg/filemanager/fs"
)

func TestEXTImportLocalWalkOrderDepthAndStreaming(t *testing.T) {
	root := t.TempDir()
	if err := os.Mkdir(filepath.Join(root, "folder"), 0700); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"a.txt", "folder/nested.txt", "z.txt"} {
		if err := os.WriteFile(filepath.Join(root, name), []byte(name), 0600); err != nil {
			t.Fatal(err)
		}
	}
	d := &Driver{}
	for _, recursive := range []bool{true, false} {
		var names []string
		count := 0
		if err := d.WalkPhysical(context.Background(), root, func(n int) { count += n }, recursive, func(obj fs.PhysicalObject) error {
			names = append(names, obj.RelativePath)
			if !filepath.IsAbs(obj.Source) {
				t.Error("source was not canonical absolute path")
			}
			return nil
		}); err != nil {
			t.Fatal(err)
		}
		want := []string{"a.txt", "folder", "folder/nested.txt", "z.txt"}
		if !recursive {
			want = []string{"a.txt", "folder", "z.txt"}
		}
		if !reflect.DeepEqual(names, want) || count != len(want) {
			t.Fatalf("names=%v count=%d want=%v", names, count, want)
		}
	}
	wantErr := errors.New("consumer stopped")
	visited := 0
	err := d.WalkPhysical(context.Background(), root, nil, true, func(fs.PhysicalObject) error { visited++; return wantErr })
	if !errors.Is(err, wantErr) || visited != 1 {
		t.Fatalf("stream did not stop: %v, visits=%d", err, visited)
	}
}

func TestEXTImportLocalWalkRejectsMissingRootAndSymlinks(t *testing.T) {
	d := &Driver{}
	root := t.TempDir()
	if _, err := d.List(context.Background(), filepath.Join(root, "missing"), nil, true); err == nil || errors.Is(err, fs.ErrInvalidImportSource) {
		t.Fatalf("missing root must remain an ordinary I/O error: %v", err)
	}
	file := filepath.Join(root, "file")
	if err := os.WriteFile(file, []byte("x"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := d.WalkPhysical(context.Background(), file, nil, true, func(fs.PhysicalObject) error { return nil }); err == nil {
		t.Fatal("file root accepted")
	}
	link := filepath.Join(t.TempDir(), "link")
	if err := os.Symlink(root, link); err != nil {
		t.Fatal(err)
	}
	if _, err := d.List(context.Background(), link, nil, true); !errors.Is(err, fs.ErrInvalidImportSource) {
		t.Fatalf("symbolic root must be a structural source error: %v", err)
	}
	if err := os.Symlink(file, filepath.Join(root, "symlink")); err != nil {
		t.Fatal(err)
	}
	if _, err := d.List(context.Background(), root, nil, true); !errors.Is(err, fs.ErrInvalidImportSource) {
		t.Fatalf("symbolic child must be a structural source error: %v", err)
	}
}

func TestEXTImportLocalWalkCancellation(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := (&Driver{}).WalkPhysical(ctx, t.TempDir(), nil, true, func(fs.PhysicalObject) error { t.Fatal("visited after cancellation"); return nil }); !errors.Is(err, context.Canceled) {
		t.Fatalf("got %v", err)
	}
}
