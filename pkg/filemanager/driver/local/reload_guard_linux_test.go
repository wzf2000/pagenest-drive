//go:build linux && go1.24

package local

import (
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/cloudreve/Cloudreve/v4/ent"
	"github.com/cloudreve/Cloudreve/v4/internal/reloadobject"
	"github.com/cloudreve/Cloudreve/v4/inventory/types"
	"github.com/cloudreve/Cloudreve/v4/pkg/filemanager/fs"
	"github.com/cloudreve/Cloudreve/v4/pkg/logging"
)

func reloadDriverWrite(path, content string, mode fs.WriteMode, offset int64) *fs.UploadRequest {
	return &fs.UploadRequest{Props: &fs.UploadProps{SavePath: path, Size: int64(len(content))}, Mode: mode,
		Offset: offset, File: io.NopCloser(strings.NewReader(content))}
}

func TestReloadGuardedLocalDriverPreservesOrdinaryWritesAndProtectsReservedObjects(t *testing.T) {
	ctx := context.Background()
	handler := &Driver{Policy: &ent.StoragePolicy{Type: types.PolicyTypeLocal,
		Settings: &types.PolicySetting{ChunkSize: 4, PreAllocate: true}}, l: logging.NewConsoleLogger(logging.LevelError)}
	outside := filepath.Join(t.TempDir(), "legacy.bin")
	if ReloadLocalIsolationActive() || handler.Put(ctx, reloadDriverWrite(outside, "legacy", fs.ModeNone, 0)) != nil {
		t.Fatal("zero value changed legacy local writes")
	}
	root := t.TempDir()
	if err := os.Chmod(root, 0700); err != nil {
		t.Fatal(err)
	}
	retained, err := reloadobject.ProvisionStorageRoot(root)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = retained.Close() })
	gate, err := reloadobject.OpenOrdinaryGate(retained, root)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = gate.Close() })
	if err := InstallReloadLocalIsolation(gate); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { reloadOrdinary.Store(nil) }) // This binary's synthetic singleton only.
	if err := InstallReloadLocalIsolation(gate); err == nil {
		t.Fatal("gate allowed a second install")
	}
	loc, err := reloadobject.ForSession("7e4c8e9e-46f7-8a5f-ad9c-7bc8f7a1d4b2")
	if err != nil {
		t.Fatal(err)
	}
	reserved := filepath.Join(root, loc.RelativeKey)
	if err := os.WriteFile(reserved, []byte("finisheddocument"), 0600); err != nil {
		t.Fatal(err)
	}
	ordinary := filepath.Join(root, "ordinary", "valid.bin")
	if err := GuardLocalTarget(ctx, ordinary); err != nil {
		t.Fatalf("new ordinary target was rejected: %v", err)
	}
	reserve := &fs.UploadSession{Props: &fs.UploadProps{SavePath: ordinary, Size: 8, UploadSessionID: "fixture-v4-local"}}
	cred, err := handler.Token(ctx, reserve, reloadDriverWrite(ordinary, "", fs.ModeNone, 0))
	if err != nil || cred.ChunkSize != 4 || cred.SessionID != "fixture-v4-local" {
		t.Fatalf("ordinary credential differs: %v", err)
	}
	if err := handler.Put(ctx, reloadDriverWrite(ordinary, "abcd", fs.ModeOverwrite, 0)); err != nil {
		t.Fatal(err)
	}
	if err := handler.Put(ctx, reloadDriverWrite(ordinary, "efgh", fs.ModeOverwrite, 4)); err != nil {
		t.Fatal(err)
	}
	if err := handler.Put(ctx, reloadDriverWrite(ordinary, "sparse gap", fs.ModeOverwrite, 100)); err == nil {
		t.Fatal("ordinary writer created an unconfirmed gap")
	}
	read, err := handler.Open(ctx, ordinary)
	if err != nil {
		t.Fatal(err)
	}
	raw, err := io.ReadAll(read)
	_ = read.Close()
	if err != nil || string(raw) != "abcdefgh" {
		t.Fatalf("ordinary upload did not preserve chunk offsets: %v", err)
	}
	objects, err := handler.List(ctx, root, nil, true)
	if err != nil || len(objects) != 2 || !objects[0].IsDir || objects[1].Source != ordinary {
		t.Fatalf("physical listing left reserved metadata or lost ordinary files: %+v %v", objects, err)
	}
	if err := GuardLocalImport(ctx, objects[1]); err != nil {
		t.Fatalf("ordinary import admission failed: %v", err)
	}
	physical, err := os.Stat(reserved)
	if err != nil {
		t.Fatal(err)
	}
	alias := filepath.Join(root, "ordinary", "alias.bin")
	if err := os.Symlink(reserved, alias); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{reserved, alias, outside} {
		if f, err := handler.Open(ctx, name); err == nil {
			_ = f.Close()
			t.Fatalf("ordinary Open escaped its authority: %s", name)
		}
		if err := handler.Put(ctx, reloadDriverWrite(name, "BAD", fs.ModeOverwrite, 0)); err == nil {
			t.Fatalf("ordinary Put escaped its authority: %s", name)
		}
		request := &fs.UploadSession{Props: &fs.UploadProps{SavePath: name, Size: 8}}
		if _, err := handler.Token(ctx, request, reloadDriverWrite(name, "", fs.ModeOverwrite, 0)); err == nil {
			t.Fatalf("ordinary Token escaped its authority: %s", name)
		}
		if err := GuardLocalTarget(ctx, name); err == nil {
			t.Fatalf("ordinary destination was admitted: %s", name)
		}
		if err := GuardLocalImport(ctx, fs.PhysicalObject{Source: name, Size: physical.Size(), LastModify: physical.ModTime()}); err == nil {
			t.Fatalf("ordinary import was admitted: %s", name)
		}
	}
	if touched, err := handler.Delete(ctx, reserved, ordinary, alias, outside); err == nil || len(touched) != 3 ||
		touched[0] != reserved || touched[1] != alias || touched[2] != outside {
		t.Fatalf("ordinary delete did not report only protected paths: %v %v", touched, err)
	}
	if _, err := os.Stat(ordinary); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("ordinary live path didn't disappear: %v", err)
	}
	if raw, err := os.ReadFile(reserved); err != nil || string(raw) != "finisheddocument" {
		t.Fatalf("negative mutations changed protected bytes: %v", err)
	}
	verified, err := handler.WithReloadCommittedRead(reserved, func(ctx context.Context) (*os.File, error) {
		return retained.OpenCommitted(ctx, loc, physical.Size())
	})
	if err != nil || verified.LocalPath(ctx, reserved) != "" {
		t.Fatalf("bound reader should not expose raw filesystem names: %v", err)
	}
	read, err = verified.Open(ctx, reserved)
	if err != nil {
		t.Fatal(err)
	}
	defer read.Close()
	part := make([]byte, 8)
	if _, err := read.ReadAt(part, 8); err != nil || string(part) != "document" {
		t.Fatalf("bound descriptor did not preserve exact offset reads: %s %v", part, err)
	}
	if f, err := verified.Open(ctx, alias); err == nil {
		_ = f.Close()
		t.Fatal("single-source committed reader followed another name")
	}
	if err := gate.Close(); err != nil {
		t.Fatal(err)
	}
	if err := handler.Put(ctx, reloadDriverWrite(outside, "unsafe legacy fallback", fs.ModeOverwrite, 0)); err == nil {
		t.Fatal("closed authority silently fell back to unguarded I/O")
	}
	// Defensive behavior even if a fixture tears down the process-wide
	// guard: an already-bound reader must never fall back to an os.Open.
	reloadOrdinary.Store(nil)
	if f, err := verified.Open(ctx, reserved); err == nil {
		_ = f.Close()
		t.Fatal("bound reader silently fell back when isolation disappeared")
	}
}
