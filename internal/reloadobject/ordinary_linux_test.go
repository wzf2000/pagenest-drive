//go:build linux

package reloadobject

import (
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"syscall"
	"testing"

	"golang.org/x/sys/unix"
)

func testOrdinary(t *testing.T) (string, *StorageRoot, *OrdinaryGate, Locator) {
	t.Helper()
	root, retained, loc := testStorage(t)
	gate, err := OpenOrdinaryGate(retained, root)
	if err != nil {
		t.Fatalf("admit exact ordinary parent: %v", err)
	}
	t.Cleanup(func() { _ = gate.Close() })
	if actual := gate.TrustedReservedRootPath(); actual != root {
		t.Fatalf("trusted retained root differs: %s", actual)
	}
	return root, retained, gate, loc
}

func TestOrdinaryWriteUsesOneDescriptorAndExactOffset(t *testing.T) {
	root, _, gate, _ := testOrdinary(t)
	ctx := context.Background()
	name := filepath.Join(root, "ordinary", "nested", "object")
	file, err := gate.OpenWrite(ctx, name, OrdinaryWrite{Exclusive: true, MakeParents: true, FileMode: 0600, DirMode: 0700})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := io.WriteString(file, "abcdefgh"); err != nil {
		t.Fatal(err)
	}
	if err := file.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err := gate.OpenWrite(ctx, name, OrdinaryWrite{Exclusive: true, Truncate: true}); !errors.Is(err, os.ErrExist) {
		t.Fatalf("exclusive creation replaced an existing inode: %v", err)
	}
	if _, err := gate.OpenWrite(ctx, name, OrdinaryWrite{Offset: 9}); !errors.Is(err, ErrOrdinaryOffset) {
		t.Fatalf("offset beyond physical end accepted: %v", err)
	}
	if _, err := gate.OpenWrite(ctx, filepath.Join(root, "missing", "object"), OrdinaryWrite{Offset: 1, MakeParents: true}); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("continuation fabricated missing parents: %v", err)
	}
	if _, err := os.Lstat(filepath.Join(root, "missing")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("offset failure changed logical tree: %v", err)
	}
	file, err = gate.OpenWrite(ctx, name, OrdinaryWrite{Offset: 2})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := io.WriteString(file, "XY"); err != nil {
		t.Fatal(err)
	}
	if err := file.Close(); err != nil {
		t.Fatal(err)
	}
	read, err := gate.OpenRead(ctx, name)
	if err != nil {
		t.Fatal(err)
	}
	got, err := io.ReadAll(read)
	if err != nil || string(got) != "abXYefgh" {
		t.Fatalf("positive offset truncated or copied wrongly: %q %v", got, err)
	}
	if _, err := read.Write([]byte("z")); err == nil {
		t.Fatal("open read returned a writable descriptor")
	}
	_ = read.Close()
	file, err = gate.OpenWrite(ctx, name, OrdinaryWrite{Truncate: true})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := io.WriteString(file, "x"); err != nil {
		t.Fatal(err)
	}
	_ = file.Close()
	testContents(t, name, "x")
}

func TestOrdinaryLargeSparseWritePreservesInodeAndPreallocation(t *testing.T) {
	root, _, gate, _ := testOrdinary(t)
	ctx := context.Background()
	name := filepath.Join(root, "large")
	f, err := gate.OpenWrite(ctx, name, OrdinaryWrite{Exclusive: true})
	if err != nil {
		t.Fatal(err)
	}
	const logical = 512 * 1024 * 1024
	// The ordinary token handler can use the exact same descriptor for
	// preallocation/truncation; the gate must not grow RAM/disk with file size.
	if err := f.Truncate(logical); err != nil {
		t.Fatal(err)
	}
	first, err := f.Stat()
	if err != nil {
		t.Fatal(err)
	}
	_ = f.Close()
	f, err = gate.OpenWrite(ctx, name, OrdinaryWrite{Offset: logical - 4})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := io.WriteString(f, "tail"); err != nil {
		t.Fatal(err)
	}
	final, err := f.Stat()
	if err != nil {
		t.Fatal(err)
	}
	_ = f.Close()
	blocks := final.Sys().(*syscall.Stat_t).Blocks
	if !os.SameFile(first, final) || final.Size() != logical || blocks*512 > 1024*1024 {
		t.Fatalf("large ordinary write was not sparse on the same inode: size=%d blocks=%d", final.Size(), blocks)
	}
	entries, err := os.ReadDir(root)
	if err != nil || len(entries) != 2 { // object + reserved directory, no staged content
		t.Fatalf("ordinary writer left extra files: %v %v", entries, err)
	}
}

func TestOrdinaryRefusesReservedDirectSymlinkAndHardLinkAliases(t *testing.T) {
	root, _, gate, loc := testOrdinary(t)
	ctx := context.Background()
	live := filepath.Join(root, loc.RelativeKey)
	testWrite(t, live, "witness", 0600)
	if _, err := gate.OpenWrite(ctx, live, OrdinaryWrite{Truncate: true}); !errors.Is(err, ErrReservedPath) {
		t.Fatalf("direct overwrite of reserved payload not refused: %v", err)
	}
	if _, err := gate.OpenRead(ctx, live); !errors.Is(err, ErrReservedPath) {
		t.Fatalf("direct read of reserved payload not refused: %v", err)
	}
	if err := gate.Remove(ctx, live); !errors.Is(err, ErrReservedPath) {
		t.Fatalf("direct deletion of reserved payload not refused: %v", err)
	}
	nsAlias := filepath.Join(root, "ns-alias")
	if err := os.Symlink(filepath.Join(root, Namespace), nsAlias); err != nil {
		t.Fatal(err)
	}
	fileAlias := filepath.Join(root, "file-alias")
	if err := os.Symlink(live, fileAlias); err != nil {
		t.Fatal(err)
	}
	hardAlias := filepath.Join(root, "hard-alias")
	if err := os.Link(live, hardAlias); err != nil {
		t.Fatal(err)
	}
	for _, alias := range []string{filepath.Join(nsAlias, filepath.Base(live)), fileAlias, hardAlias} {
		if _, err := gate.OpenWrite(ctx, alias, OrdinaryWrite{MakeParents: true, Truncate: true}); err == nil {
			t.Fatalf("ordinary writer followed %s", alias)
		}
		if _, err := gate.OpenRead(ctx, alias); err == nil {
			t.Fatalf("ordinary reader followed %s", alias)
		}
		if err := gate.Remove(ctx, alias); err == nil {
			t.Fatalf("ordinary remover followed %s", alias)
		}
		if _, err := gate.ScanStat(ctx, alias); err == nil {
			t.Fatalf("ordinary scan followed %s", alias)
		}
	}
	testContents(t, live, "witness")
}

func TestOrdinaryAdmitsMultipleCanonicalRootsAndSealedScans(t *testing.T) {
	root, retained, _, _ := testOrdinary(t)
	other := privateTestDir(t)
	outside := privateTestDir(t)
	ctx := context.Background()
	gate, err := OpenOrdinaryGate(retained, root, other)
	if err != nil {
		t.Fatal(err)
	}
	defer gate.Close()
	if _, err := OpenOrdinaryGate(retained, filepath.Join(root, Namespace)); !errors.Is(err, ErrReservedPath) {
		t.Fatalf("private subtree admitted as another policy root: %v", err)
	}
	for _, path := range []string{outside, root + "/../foreign", root + "//aliased", "relative/object"} {
		if _, err := gate.ScanStat(ctx, path); !errors.Is(err, ErrOrdinaryPath) || errors.Is(err, os.ErrNotExist) {
			t.Fatalf("outside path was not distinctly refused: %q %v", path, err)
		}
	}
	for _, base := range []string{root, other} {
		name := filepath.Join(base, "visible")
		testWrite(t, name, "safe", 0600)
		fi, err := gate.ScanStat(ctx, name)
		if err != nil || fi.Size() != 4 || fi.Name() != "visible" {
			t.Fatalf("anchored scan of ordinary object: %v %v", fi, err)
		}
		dir, err := gate.OpenScanDir(ctx, base)
		if err != nil {
			t.Fatal(err)
		}
		entries, err := dir.ReadDir(-1)
		_ = dir.Close()
		if err != nil || len(entries) == 0 {
			t.Fatalf("ordinary descriptor scan failed: %v", err)
		}
	}
	if _, err := gate.OpenScanDir(ctx, filepath.Join(root, Namespace)); !errors.Is(err, ErrReservedPath) {
		t.Fatalf("scan descended into retained namespace: %v", err)
	}
	if _, err := gate.ScanStat(ctx, filepath.Join(root, "missing")); !errors.Is(err, os.ErrNotExist) || errors.Is(err, ErrOrdinaryPath) {
		t.Fatalf("admitted missing leaf was not distinct: %v", err)
	}
}

func TestOrdinaryRemovalOnlyRegularFilesAndRefusesExistingQuarantine(t *testing.T) {
	root, _, gate, _ := testOrdinary(t)
	ctx := context.Background()
	name := filepath.Join(root, "normal")
	testWrite(t, name, "outside scope", 0600)
	cold := filepath.Join(root, ordinaryQuarantine+sum(filepath.Base(name)))
	testWrite(t, cold, "kept evidence", 0600)
	if err := gate.Remove(ctx, name); !errors.Is(err, ErrOrdinaryRemove) {
		t.Fatalf("removal ignored prior quarantine: %v", err)
	}
	testContents(t, name, "outside scope")
	testContents(t, cold, "kept evidence")
	if _, err := gate.ScanStat(ctx, cold); !errors.Is(err, ErrReservedPath) {
		t.Fatalf("quarantine discoverable as normal file: %v", err)
	}
	if err := os.Remove(cold); err != nil {
		t.Fatal(err)
	}
	if err := gate.Remove(ctx, name); err != nil {
		t.Fatal(err)
	}
	if err := gate.Remove(ctx, name); err != nil {
		t.Fatalf("ordinary missing delete must be idempotent: %v", err)
	}
	for _, path := range []string{name, cold} {
		if _, err := os.Lstat(path); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("removed files/temporary quarantine must be gone: %v", err)
		}
	}
	fifo := filepath.Join(root, "fifo")
	if err := unix.Mkfifo(fifo, 0600); err != nil {
		t.Fatal(err)
	}
	if err := gate.Remove(ctx, fifo); !errors.Is(err, ErrOrdinaryObject) {
		t.Fatalf("remove did not reject special entry: %v", err)
	}
}

func TestOrdinaryRootSubstituteAndPotentialMountAliasAreRefused(t *testing.T) {
	root, retained, _, _ := testOrdinary(t)
	other := filepath.Join(privateTestDir(t), "other")
	if err := os.Mkdir(other, 0700); err != nil {
		t.Fatal(err)
	}
	gate, err := OpenOrdinaryGate(retained, root, other)
	if err != nil {
		t.Fatal(err)
	}
	defer gate.Close()
	if err := os.Rename(other, other+"-old"); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(other, 0700); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(other, "untouched")
	if _, err := gate.OpenWrite(context.Background(), path, OrdinaryWrite{}); !errors.Is(err, ErrOrdinaryPath) {
		t.Fatalf("replaced configured root accepted: %v", err)
	}
	if _, err := os.Lstat(path); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("foreign root was written: %v", err)
	}
	protected := StorageIdentity{Device: 1, RootInode: 10, NamespaceInode: 11}
	for _, check := range []struct {
		a    ordinaryAnchor
		want bool
	}{
		{ordinaryAnchor{1, 10, 100}, true},
		{ordinaryAnchor{1, 11, 100}, false},
		{ordinaryAnchor{1, 999, 200}, false}, // same-device bind may target ANY protected descendant
		{ordinaryAnchor{2, 10, 200}, true},
	} {
		if got := allowedOrdinaryAnchor(check.a, protected, 100); got != check.want {
			t.Fatalf("mount/root policy mismatch: %+v got=%t", check.a, got)
		}
	}
}
