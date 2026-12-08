//go:build linux

package reloadobject

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	"golang.org/x/sys/unix"
)

func testProof(context.Context, Locator) error { return nil }

func privateTestDir(t *testing.T) string {
	t.Helper()
	path := t.TempDir()
	// testing.TempDir has a private parent, but its numbered leaf uses 0777
	// subject to umask. The production admission is intentionally stricter.
	if err := os.Chmod(path, 0700); err != nil {
		t.Fatal(err)
	}
	return path
}

func testStorage(t *testing.T) (string, *StorageRoot, Locator) {
	t.Helper()
	root := privateTestDir(t)
	storage, err := ProvisionStorageRoot(root)
	if err != nil {
		t.Fatalf("provision private storage: %v", err)
	}
	t.Cleanup(func() { _ = storage.Close() })
	loc, err := ForSession("45877bde-fa14-8073-acb9-3b0f73c77aa7")
	if err != nil {
		t.Fatal(err)
	}
	return root, storage, loc
}

func testWrite(t *testing.T, name, text string, mode os.FileMode) {
	t.Helper()
	if err := os.WriteFile(name, []byte(text), mode); err != nil {
		t.Fatal(err)
	}
}

func testContents(t *testing.T, name, wanted string) {
	t.Helper()
	data, err := os.ReadFile(name)
	if err != nil || string(data) != wanted {
		t.Fatalf("unexpected witness at %s: %v", name, err)
	}
}

func testPath(root string, loc Locator) (string, string) {
	return filepath.Join(root, loc.RelativeKey), filepath.Join(root, Namespace, ".retiring-"+loc.SessionKey)
}

func TestStorageOpenPrivateExactAndDoesNotCreateAtRuntime(t *testing.T) {
	path := privateTestDir(t)
	if _, err := OpenStorageRoot(path); !errors.Is(err, ErrStorageRoot) {
		t.Fatalf("missing namespace was not refused: %v", err)
	}
	if _, err := os.Lstat(filepath.Join(path, Namespace)); !os.IsNotExist(err) {
		t.Fatal("ordinary open must not provision a directory")
	}
	root, storage, _ := testStorage(t)
	view, err := OpenStorageRoot(root, storage.Identity())
	if err != nil {
		t.Fatal(err)
	}
	if err := view.Close(); err != nil {
		t.Fatal(err)
	}
	wrong := storage.Identity()
	wrong.NamespaceInode++
	if _, err := OpenStorageRoot(root, wrong); !errors.Is(err, ErrStorageRoot) {
		t.Fatalf("wrong directory identity: %v", err)
	}
	link := filepath.Join(path, "linked-root")
	if err := os.Symlink(root, link); err != nil {
		t.Fatal(err)
	}
	if _, err := OpenStorageRoot(link); !errors.Is(err, ErrStorageRoot) {
		t.Fatalf("root symlink escaped: %v", err)
	}
	if err := os.Symlink(root, filepath.Join(path, Namespace)); err != nil {
		t.Fatal(err)
	}
	if _, err := ProvisionStorageRoot(path); !errors.Is(err, ErrStorageRoot) {
		t.Fatalf("namespace symlink escaped: %v", err)
	}
}

func TestStorageFreshObservationAndDurableIdempotentRetirement(t *testing.T) {
	root, storage, loc := testStorage(t)
	ctx := context.Background()
	live, cold := testPath(root, loc)
	if marker, err := storage.Observe(ctx, loc, 7, testProof); err != nil || marker != (Observation{}) {
		t.Fatalf("empty observation: %#v: %v", marker, err)
	}
	testWrite(t, live, "witness", 0600)
	testWrite(t, filepath.Join(root, "normal-file"), "keep", 0600)
	if _, err := storage.Observe(ctx, loc, 8, testProof); !errors.Is(err, ErrObjectIdentity) {
		t.Fatalf("wrong extent was not refused: %v", err)
	}
	seen, err := storage.Observe(ctx, loc, 7, testProof)
	if err != nil || !seen.Present || seen.Identity.Device != storage.Identity().Device ||
		seen.Identity.Inode == 0 || seen.Identity.Size != 7 {
		t.Fatalf("live observation: %#v: %v", seen, err)
	}
	if err := storage.VerifyAbsent(ctx, loc, testProof); !errors.Is(err, ErrObjectIdentity) {
		t.Fatalf("live path was not refused: %v", err)
	}
	if err := storage.RetireAfterCommit(ctx, loc, Observation{}, testProof); !errors.Is(err, ErrObjectIdentity) {
		t.Fatalf("absent marker removed a present object: %v", err)
	}
	wrong := seen
	wrong.Identity.Inode++
	if err := storage.RetireAfterCommit(ctx, loc, wrong, testProof); !errors.Is(err, ErrObjectIdentity) {
		t.Fatalf("wrong observed inode was not refused: %v", err)
	}
	testContents(t, live, "witness")
	if err := storage.RetireAfterCommit(ctx, loc, seen, testProof); err != nil {
		t.Fatal(err)
	}
	independent, err := OpenStorageRoot(root, storage.Identity())
	if err != nil {
		t.Fatal(err)
	}
	defer independent.Close()
	if err := independent.VerifyAbsent(ctx, loc, testProof); err != nil {
		t.Fatal(err)
	}
	if err := independent.RetireAfterCommit(ctx, loc, seen, testProof); err != nil {
		t.Fatalf("repeat after acknowledged removal: %v", err)
	}
	for _, name := range []string{live, cold} {
		if _, err := os.Lstat(name); !os.IsNotExist(err) {
			t.Fatalf("path was not removed: %v", err)
		}
	}
	testContents(t, filepath.Join(root, "normal-file"), "keep")
}

func TestStorageRefusesSymlinkHardLinkSpecialModeAndNamespaceReplacement(t *testing.T) {
	root, storage, loc := testStorage(t)
	ctx := context.Background()
	live, _ := testPath(root, loc)
	outside := filepath.Join(root, "outside")
	testWrite(t, outside, "witness", 0600)
	for _, item := range []struct {
		name string
		make func() error
	}{
		{"symlink", func() error { return os.Symlink(outside, live) }},
		{"hardlink", func() error { return os.Link(outside, live) }},
		{"fifo", func() error { return unix.Mkfifo(live, 0600) }},
		{"directory", func() error { return os.Mkdir(live, 0700) }},
		{"wrong mode", func() error {
			if err := os.WriteFile(live, []byte("witness"), 0600); err != nil {
				return err
			}
			return os.Chmod(live, 0644)
		}},
	} {
		t.Run(item.name, func(t *testing.T) {
			if err := item.make(); err != nil {
				t.Fatal(err)
			}
			defer os.Remove(live)
			if _, err := storage.Observe(ctx, loc, 7, testProof); !errors.Is(err, ErrObjectIdentity) {
				t.Fatalf("unsafe entry was not refused: %v", err)
			}
			if err := storage.RetireAfterCommit(ctx, loc, Observation{}, testProof); !errors.Is(err, ErrObjectIdentity) {
				t.Fatalf("unsafe entry was not retained: %v", err)
			}
		})
	}
	testContents(t, outside, "witness")
	coldNS := filepath.Join(root, "old-namespace")
	if err := os.Rename(filepath.Join(root, Namespace), coldNS); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(filepath.Join(root, Namespace), 0700); err != nil {
		t.Fatal(err)
	}
	if err := storage.VerifyAbsent(ctx, loc, testProof); !errors.Is(err, ErrStorageRoot) {
		t.Fatalf("different directory inode was accepted: %v", err)
	}
}

func TestStorageRecoversExactCrashQuarantineButNeverForeignQuarantine(t *testing.T) {
	root, storage, loc := testStorage(t)
	ctx := context.Background()
	live, cold := testPath(root, loc)
	testWrite(t, live, "witness", 0600)
	expected, err := storage.Observe(ctx, loc, 7, testProof)
	if err != nil {
		t.Fatal(err)
	}
	other := filepath.Join(root, "saved")
	if err := os.Rename(live, other); err != nil {
		t.Fatal(err)
	}
	testWrite(t, cold, "foreign", 0600)
	if err := storage.RetireAfterCommit(ctx, loc, expected, testProof); !errors.Is(err, ErrObjectIdentity) {
		t.Fatalf("foreign quarantine was not refused: %v", err)
	}
	testContents(t, cold, "foreign")
	testContents(t, other, "witness")
	if err := os.Remove(cold); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(other, cold); err != nil {
		t.Fatal(err)
	}
	if _, err := storage.Observe(ctx, loc, 7, testProof); !errors.Is(err, ErrQuarantine) {
		t.Fatalf("precommit observation used a quarantine entry: %v", err)
	}
	if err := storage.RetireAfterCommit(ctx, loc, expected, testProof); err != nil {
		t.Fatal(err)
	}
	if err := storage.VerifyAbsent(ctx, loc, testProof); err != nil {
		t.Fatal(err)
	}
}

func TestStorageRetainsReplacementRacedIntoRename(t *testing.T) {
	root, storage, loc := testStorage(t)
	ctx := context.Background()
	live, cold := testPath(root, loc)
	testWrite(t, live, "witness", 0600)
	expected, err := storage.Observe(ctx, loc, 7, testProof)
	if err != nil {
		t.Fatal(err)
	}
	saved := filepath.Join(root, "saved")
	calls := 0
	replaced := func(context.Context, Locator) error {
		calls++
		if calls == 2 {
			if err := os.Rename(live, saved); err != nil {
				return err
			}
			return os.WriteFile(live, []byte("foreign"), 0600)
		}
		return nil
	}
	if err := storage.RetireAfterCommit(ctx, loc, expected, replaced); !errors.Is(err, ErrQuarantine) {
		t.Fatalf("late replacement was not retained: %v", err)
	}
	testContents(t, saved, "witness")
	testContents(t, cold, "foreign")
}

func TestStorageRetainsBothNamesWhenNewObjectAppearsAfterRename(t *testing.T) {
	root, storage, loc := testStorage(t)
	ctx := context.Background()
	live, cold := testPath(root, loc)
	testWrite(t, live, "witness", 0600)
	expected, err := storage.Observe(ctx, loc, 7, testProof)
	if err != nil {
		t.Fatal(err)
	}
	calls := 0
	newLive := func(context.Context, Locator) error {
		calls++
		if calls == 3 {
			return os.WriteFile(live, []byte("foreign"), 0600)
		}
		return nil
	}
	if err := storage.RetireAfterCommit(ctx, loc, expected, newLive); !errors.Is(err, ErrQuarantine) {
		t.Fatalf("late writer did not retain both inode witnesses: %v", err)
	}
	testContents(t, live, "foreign")
	testContents(t, cold, "witness")
}

func TestStorageChecksProofAndSerializesIndependentDescriptors(t *testing.T) {
	root, storage, loc := testStorage(t)
	ctx := context.Background()
	live, _ := testPath(root, loc)
	if _, err := storage.Observe(ctx, loc, 1, nil); !errors.Is(err, ErrWriterExclusion) {
		t.Fatalf("missing proof accepted: %v", err)
	}
	check := errors.New("lease lost")
	if _, err := storage.Observe(ctx, loc, 1, func(context.Context, Locator) error { return check }); !errors.Is(err, check) {
		t.Fatalf("invalid live claim accepted: %v", err)
	}
	another, err := OpenStorageRoot(root, storage.Identity())
	if err != nil {
		t.Fatal(err)
	}
	defer another.Close()
	lockFD, err := unix.Open(filepath.Join(root, Namespace), unix.O_RDONLY|unix.O_DIRECTORY|unix.O_CLOEXEC, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer unix.Close(lockFD)
	if err := unix.Flock(lockFD, unix.LOCK_EX|unix.LOCK_NB); err != nil {
		t.Fatal(err)
	}
	wait, cancel := context.WithTimeout(ctx, 60*time.Millisecond)
	defer cancel()
	if _, err := another.Observe(wait, loc, 1, testProof); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("independent handle bypassed namespace lock: %v", err)
	}
	if err := unix.Flock(lockFD, unix.LOCK_UN); err != nil {
		t.Fatal(err)
	}
	newObject := func(context.Context, Locator) error {
		return os.WriteFile(live, []byte("x"), 0600)
	}
	if err := another.VerifyAbsent(ctx, loc, newObject); !errors.Is(err, ErrObjectIdentity) {
		t.Fatalf("postcommit absence trusted stale lookup: %v", err)
	}
	testContents(t, live, "x")
}

func TestStorageReplayUsesOnlyOpaqueWitnessAcrossQuarantineAndRepeat(t *testing.T) {
	root, storage, loc := testStorage(t)
	ctx := context.Background()
	live, cold := testPath(root, loc)
	testWrite(t, live, "witness", 0600)
	digest := func(l Locator, f FileIdentity) [sha256.Size]byte {
		return sha256.Sum256(fmt.Appendf(nil, "%s/%d/%d/%d", l.KeySHA256, f.Device, f.Inode, f.Size))
	}
	witness := func() [sha256.Size]byte {
		// Simulate persisting only the digest, discarding the original stat.
		observation, err := storage.Observe(ctx, loc, 7, testProof)
		if err != nil || !observation.Present {
			t.Fatalf("expected an exact physical witness: %v", err)
		}
		return digest(loc, observation.Identity)
	}()
	matches := 0
	match := func(_ context.Context, l Locator, f FileIdentity) error {
		matches++
		if digest(l, f) != witness {
			return ErrObjectIdentity
		}
		return nil
	}
	saved := filepath.Join(root, "saved")
	if err := os.Rename(live, saved); err != nil {
		t.Fatal(err)
	}
	testWrite(t, cold, "foreign", 0600)
	independent, err := OpenStorageRoot(root, storage.Identity())
	if err != nil {
		t.Fatal(err)
	}
	defer independent.Close()
	if err := independent.ReplayAfterCommit(ctx, loc, true, match, testProof); !errors.Is(err, ErrObjectIdentity) {
		t.Fatalf("unrelated same-size inode was not refused: %v", err)
	}
	testContents(t, cold, "foreign")
	if err := os.Remove(cold); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(saved, cold); err != nil {
		t.Fatal(err)
	}
	// This is the only name a process restarting after rename sees.
	if _, err := independent.Observe(ctx, loc, 7, testProof); !errors.Is(err, ErrQuarantine) {
		t.Fatalf("precommit identity lookup should still refuse a quarantine: %v", err)
	}
	if err := independent.ReplayAfterCommit(ctx, loc, true, match, testProof); err != nil {
		t.Fatalf("opaque replay of exact quarantine: %v", err)
	}
	if matches != 3 {
		t.Fatalf("opaque witness was not checked before and after durable quarantine: %d", matches)
	}
	if err := independent.ReplayAfterCommit(ctx, loc, true, match, testProof); err != nil || matches != 3 {
		t.Fatalf("idempotent empty replay should not need a stat: %v", err)
	}
	if err := storage.VerifyAbsent(ctx, loc, testProof); err != nil {
		t.Fatalf("independent absence not proven: %v", err)
	}
}

func TestStorageReplayChecksResultOneLastTimeBeforeUnlink(t *testing.T) {
	root, storage, loc := testStorage(t)
	ctx := context.Background()
	live, cold := testPath(root, loc)
	testWrite(t, live, "witness", 0600)
	if err := storage.ReplayAfterCommit(ctx, loc, true, nil, testProof); !errors.Is(err, ErrObjectIdentity) {
		t.Fatalf("missing matcher for a present claim: %v", err)
	}
	if err := storage.ReplayAfterCommit(ctx, loc, false, nil, testProof); !errors.Is(err, ErrObjectIdentity) {
		t.Fatalf("absent claim accepted a live entry: %v", err)
	}
	count := 0
	refusal := errors.New("last comparison refused")
	match := func(context.Context, Locator, FileIdentity) error {
		count++
		if count == 2 {
			return refusal
		}
		return nil
	}
	if err := storage.ReplayAfterCommit(ctx, loc, true, match, testProof); !errors.Is(err, refusal) {
		t.Fatalf("refused final match returned success: %v", err)
	}
	testContents(t, cold, "witness")
	if _, err := os.Lstat(live); !os.IsNotExist(err) {
		t.Fatalf("exact quarantine must be the only remaining name: %v", err)
	}
}
