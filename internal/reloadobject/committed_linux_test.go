//go:build linux

package reloadobject

import (
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"testing"

	"golang.org/x/sys/unix"
)

func TestOpenCommittedBindsReadOnlyDescriptorAndSize(t *testing.T) {
	root, s, loc := testStorage(t)
	ctx := context.Background()
	live, _ := testPath(root, loc)
	testWrite(t, live, "0123456789", 0600)
	bad := loc
	bad.RelativeKey = filepath.Join(Namespace, "other.bin")
	if f, err := s.OpenCommitted(ctx, bad, 10); f != nil || !errors.Is(err, ErrLocator) {
		t.Fatalf("noncanonical locator returned %v, %v", f, err)
	}
	if f, err := s.OpenCommitted(ctx, loc, 9); f != nil || !errors.Is(err, ErrObjectIdentity) {
		t.Fatalf("wrong size returned %v, %v", f, err)
	}
	cancelled, cancel := context.WithCancel(ctx)
	cancel()
	if f, err := s.OpenCommitted(cancelled, loc, 10); f != nil || !errors.Is(err, context.Canceled) {
		t.Fatalf("cancelled open returned %v, %v", f, err)
	}
	f, err := s.OpenCommitted(ctx, loc, 10)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if _, err := f.WriteAt([]byte("x"), 0); err == nil {
		t.Fatal("opened descriptor permitted writes")
	}
	if _, err := f.Seek(3, io.SeekStart); err != nil {
		t.Fatal(err)
	}
	if got, err := io.ReadAll(f); err != nil || string(got) != "3456789" {
		t.Fatalf("descriptor read = %q, %v", got, err)
	}
	testContents(t, live, "0123456789")
}

func TestOpenCommittedRefusesNonregularLinkAndMovedNamespace(t *testing.T) {
	root, s, loc := testStorage(t)
	ctx := context.Background()
	live, _ := testPath(root, loc)
	ordinary := filepath.Join(root, "ordinary")
	testWrite(t, ordinary, "secret", 0600)
	for _, check := range []struct {
		name string
		make func() error
	}{
		{"hard link", func() error { return os.Link(ordinary, live) }},
		{"symlink", func() error { return os.Symlink(ordinary, live) }},
		{"directory", func() error { return os.Mkdir(live, 0700) }},
		{"fifo", func() error { return unix.Mkfifo(live, 0600) }},
		{"wrong mode", func() error {
			if err := os.WriteFile(live, []byte("secret"), 0600); err != nil {
				return err
			}
			return os.Chmod(live, 0644)
		}},
	} {
		t.Run(check.name, func(t *testing.T) {
			if err := check.make(); err != nil {
				t.Fatal(err)
			}
			defer os.Remove(live)
			if f, err := s.OpenCommitted(ctx, loc, 6); f != nil || !errors.Is(err, ErrObjectIdentity) {
				t.Fatalf("unsafe entry returned %v, %v", f, err)
			}
		})
	}
	moved := filepath.Join(root, "moved-namespace")
	if err := os.Rename(filepath.Join(root, Namespace), moved); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(filepath.Join(root, Namespace), 0700); err != nil {
		t.Fatal(err)
	}
	testWrite(t, live, "secret", 0600)
	if f, err := s.OpenCommitted(ctx, loc, 6); f != nil || !errors.Is(err, ErrStorageRoot) {
		t.Fatalf("different namespace inode returned %v, %v", f, err)
	}
}

func TestOpenCommittedRefusesQuarantineWithoutFallback(t *testing.T) {
	root, s, loc := testStorage(t)
	ctx := context.Background()
	live, cold := testPath(root, loc)
	if f, err := s.OpenCommitted(ctx, loc, 4); f != nil || !errors.Is(err, ErrObjectIdentity) {
		t.Fatalf("missing entry returned %v, %v", f, err)
	}
	testWrite(t, live, "live", 0600)
	testWrite(t, cold, "cold", 0600)
	if f, err := s.OpenCommitted(ctx, loc, 4); f != nil || !errors.Is(err, ErrQuarantine) {
		t.Fatalf("both names returned %v, %v", f, err)
	}
	if err := os.Remove(live); err != nil {
		t.Fatal(err)
	}
	if f, err := s.OpenCommitted(ctx, loc, 4); f != nil || !errors.Is(err, ErrQuarantine) {
		t.Fatalf("quarantine fallback returned %v, %v", f, err)
	}
	testContents(t, cold, "cold")
}
