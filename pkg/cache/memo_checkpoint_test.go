package cache

import (
	"bytes"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"
)

func checkpointStore() *MemoStore { return NewMemoStore("", nil) }

func checkpointBytes(t *testing.T, value any) []byte {
	t.Helper()
	data, err := serializer(value)
	if err != nil {
		t.Fatal(err)
	}
	return data
}

func checkpointWrite(t *testing.T, path string, data []byte) {
	t.Helper()
	if err := os.WriteFile(path, data, 0600); err != nil {
		t.Fatal(err)
	}
}

func checkpointRead(t *testing.T, path string) []byte {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return data
}

func checkpointNoTemporaryFiles(t *testing.T, dir string) {
	t.Helper()
	files, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	for _, file := range files {
		if strings.HasPrefix(file.Name(), ".cache_persist.bin-") && strings.HasSuffix(file.Name(), ".tmp") {
			t.Fatalf("temporary checkpoint not reclaimed: %s", file.Name())
		}
	}
}

func TestMemoCheckpointRoundTripAndPermissions(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, DefaultCacheFile)
	checkpointWrite(t, path, []byte("prior checkpoint"))
	if err := os.Chmod(path, 0644); err != nil {
		t.Fatal(err)
	}
	store := checkpointStore()
	snapshot := []byte(`{"version":1,"locks":[]}`)
	if err := store.Set("lock-checkpoint", snapshot, 0); err != nil {
		t.Fatal(err)
	}
	if err := store.Set("session", "upload-session", 90); err != nil {
		t.Fatal(err)
	}
	store.Store.Store("expired", itemWithTTL{Expires: time.Now().Unix() - 10, Value: "expired-value"})
	if err := store.Persist(path); err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if runtime.GOOS != "windows" && info.Mode().Perm() != 0600 {
		t.Fatalf("checkpoint permission = %o, want 600", info.Mode().Perm())
	}
	checkpointNoTemporaryFiles(t, dir)
	restored := checkpointStore()
	if err := restored.Restore(path); err != nil {
		t.Fatal(err)
	}
	value, ok := restored.Get("lock-checkpoint")
	if !ok || !bytes.Equal(value.([]byte), snapshot) {
		t.Fatal("lock snapshot did not roundtrip")
	}
	if value, ok := restored.Get("session"); !ok || value != "upload-session" {
		t.Fatal("session did not roundtrip")
	}
	if _, ok := restored.Get("expired"); ok {
		t.Fatal("expired entry was restored")
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatal("successful immediate restore did not consume checkpoint")
	}
	if err := restored.ConsumeCheckpoint(); err != nil {
		t.Fatal(err)
	}
}

func TestMemoCheckpointLegacyTTLAndInvalidPayloads(t *testing.T) {
	valid := checkpointBytes(t, map[string]itemWithTTL{
		"alive":   {Expires: time.Now().Unix() + 90, Value: "legacy"},
		"expired": {Expires: time.Now().Unix() - 10, Value: "old"},
	})
	t.Run("legacy TTL", func(t *testing.T) {
		path := filepath.Join(t.TempDir(), DefaultCacheFile)
		checkpointWrite(t, path, valid)
		store := checkpointStore()
		if err := store.Restore(path); err != nil {
			t.Fatal(err)
		}
		if v, ok := store.Get("alive"); !ok || v != "legacy" {
			t.Fatal("legacy value missing")
		}
		if _, ok := store.Get("expired"); ok {
			t.Fatal("expired legacy value present")
		}
	})
	for name, data := range map[string][]byte{
		"empty":             {},
		"truncated":         valid[:len(valid)/2],
		"corrupt":           []byte("this is not gob"),
		"invalid-root-type": checkpointBytes(t, "not a checkpoint map"),
		"nil-root":          checkpointBytes(t, nil),
		"trailing-garbage":  append(append([]byte{}, valid...), 1, 2, 3),
		"two-envelopes":     append(append([]byte{}, valid...), valid...),
	} {
		t.Run(name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), DefaultCacheFile)
			checkpointWrite(t, path, data)
			store := checkpointStore()
			store.Set("sentinel", "unchanged", 0)
			if err := store.Restore(path); err == nil {
				t.Fatal("invalid checkpoint accepted")
			}
			if store.RestoreError() == nil {
				t.Fatal("restore error not observable")
			}
			if got := checkpointRead(t, path); !bytes.Equal(got, data) {
				t.Fatal("invalid checkpoint changed or consumed")
			}
			if v, ok := store.Get("sentinel"); !ok || v != "unchanged" {
				t.Fatal("existing store changed")
			}
			if _, ok := store.Get("alive"); ok {
				t.Fatal("partial decode contaminated store")
			}
			if err := store.Persist(path); err == nil {
				t.Fatal("invalid source checkpoint overwritten")
			}
			if err := store.ConsumeCheckpoint(); err == nil {
				t.Fatal("invalid source checkpoint consumed")
			}
			if got := checkpointRead(t, path); !bytes.Equal(got, data) {
				t.Fatal("invalid source checkpoint lost")
			}
		})
	}
}

func TestMemoCheckpointPersistFailuresPreservePrevious(t *testing.T) {
	for _, failure := range []string{"unserializable-value", "invalid-wrapper", "invalid-key"} {
		t.Run(failure, func(t *testing.T) {
			dir := t.TempDir()
			path := filepath.Join(dir, DefaultCacheFile)
			original := checkpointBytes(t, map[string]itemWithTTL{"old": {Value: "preserve"}})
			checkpointWrite(t, path, original)
			store := checkpointStore()
			switch failure {
			case "unserializable-value":
				store.Set("bad", make(chan int), 0)
			case "invalid-wrapper":
				store.Store.Store("bad", "not an item wrapper")
			case "invalid-key":
				store.Store.Store(1, itemWithTTL{Value: "bad key"})
			}
			if err := store.Persist(path); err == nil {
				t.Fatal("invalid memory store accepted")
			}
			if got := checkpointRead(t, path); !bytes.Equal(got, original) {
				t.Fatal("previous checkpoint replaced on failure")
			}
			checkpointNoTemporaryFiles(t, dir)
		})
	}
	t.Run("rename failure", func(t *testing.T) {
		dir := t.TempDir()
		path := filepath.Join(dir, DefaultCacheFile)
		if err := os.Mkdir(path, 0700); err != nil {
			t.Fatal(err)
		}
		marker := filepath.Join(path, "existing-marker")
		checkpointWrite(t, marker, []byte("untouched"))
		store := checkpointStore()
		store.Set("new", "value", 0)
		if err := store.Persist(path); err == nil {
			t.Fatal("rename onto directory unexpectedly succeeded")
		}
		if string(checkpointRead(t, marker)) != "untouched" {
			t.Fatal("rename failure damaged previous target")
		}
		checkpointNoTemporaryFiles(t, dir)
	})
}

func TestMemoCheckpointDeferredConsume(t *testing.T) {
	path := filepath.Join(t.TempDir(), DefaultCacheFile)
	data := checkpointBytes(t, map[string]itemWithTTL{"checkpoint": {Value: []byte("same-generation")}})
	checkpointWrite(t, path, data)
	store := NewMemoStoreDeferred(path, nil)
	if err := store.RestoreError(); err != nil {
		t.Fatal(err)
	}
	if got := checkpointRead(t, path); !bytes.Equal(got, data) {
		t.Fatal("deferred restore consumed source")
	}
	if v, ok := store.Get("checkpoint"); !ok || !bytes.Equal(v.([]byte), []byte("same-generation")) {
		t.Fatal("deferred restore missing value")
	}
	if err := store.Persist(path); err == nil {
		t.Fatal("unconsumed source overwritten")
	}
	if err := store.ConsumeCheckpoint(); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatal("validated deferred source not consumed")
	}
	if err := store.ConsumeCheckpoint(); err != nil {
		t.Fatal("second consumption must be no-op")
	}
	if err := store.Persist(path); err != nil {
		t.Fatal("new checkpoint failed after consumption", err)
	}
}

func TestMemoCheckpointDeferredRejectsChangedSource(t *testing.T) {
	for _, change := range []string{"replacement", "in-place modification", "symlink replacement", "missing source"} {
		t.Run(change, func(t *testing.T) {
			dir := t.TempDir()
			path := filepath.Join(dir, DefaultCacheFile)
			original := checkpointBytes(t, map[string]itemWithTTL{"key": {Value: "original"}})
			changed := checkpointBytes(t, map[string]itemWithTTL{"key": {Value: "changed"}})
			checkpointWrite(t, path, original)
			store := NewMemoStoreDeferred(path, nil)
			if err := store.RestoreError(); err != nil {
				t.Fatal(err)
			}
			switch change {
			case "replacement":
				tmp := filepath.Join(dir, "replacement")
				checkpointWrite(t, tmp, changed)
				if err := os.Rename(tmp, path); err != nil {
					t.Fatal(err)
				}
			case "in-place modification":
				checkpointWrite(t, path, changed)
			case "symlink replacement":
				if runtime.GOOS == "windows" {
					t.Skip("symlink setup requires Unix privileges")
				}
				target := filepath.Join(dir, "target")
				checkpointWrite(t, target, original)
				if err := os.Remove(path); err != nil {
					t.Fatal(err)
				}
				if err := os.Symlink(target, path); err != nil {
					t.Fatal(err)
				}
			case "missing source":
				if err := os.Remove(path); err != nil {
					t.Fatal(err)
				}
			}
			if err := store.ConsumeCheckpoint(); err == nil {
				t.Fatal("changed source consumed")
			}
			if err := store.Persist(path); err == nil {
				t.Fatal("unconsumed changed source overwritten")
			}
			if change == "replacement" || change == "in-place modification" {
				if got := checkpointRead(t, path); !bytes.Equal(got, changed) {
					t.Fatal("changed source not retained")
				}
			} else if change == "symlink replacement" {
				if got := checkpointRead(t, filepath.Join(dir, "target")); !bytes.Equal(got, original) {
					t.Fatal("symlink target changed")
				}
				if _, err := os.Lstat(path); err != nil {
					t.Fatal("unexpected symlink removed")
				}
			}
		})
	}
}

func TestMemoCheckpointDeferredMissingAndCorrupt(t *testing.T) {
	for _, path := range []string{"", filepath.Join(t.TempDir(), "absent.bin")} {
		store := NewMemoStoreDeferred(path, nil)
		if err := store.RestoreError(); err != nil {
			t.Fatal(err)
		}
		if err := store.ConsumeCheckpoint(); err != nil {
			t.Fatal(err)
		}
	}
	path := filepath.Join(t.TempDir(), DefaultCacheFile)
	corrupt := []byte("broken checkpoint")
	checkpointWrite(t, path, corrupt)
	store := NewMemoStoreDeferred(path, nil)
	if store.RestoreError() == nil {
		t.Fatal("constructor swallowed restore error")
	}
	if err := store.ConsumeCheckpoint(); err == nil {
		t.Fatal("broken deferred source consumed")
	}
	if err := store.Persist(path); err == nil {
		t.Fatal("broken deferred source overwritten")
	}
	if got := checkpointRead(t, path); !bytes.Equal(got, corrupt) {
		t.Fatal("broken source not retained")
	}
}

func TestMemoCheckpointImmediateConstructorAndInvalidPath(t *testing.T) {
	t.Run("legacy immediate constructor", func(t *testing.T) {
		path := filepath.Join(t.TempDir(), DefaultCacheFile)
		checkpointWrite(t, path, checkpointBytes(t, map[string]itemWithTTL{"legacy": {Value: "loaded"}}))
		store := NewMemoStore(path, nil)
		if err := store.RestoreError(); err != nil {
			t.Fatal(err)
		}
		if value, ok := store.Get("legacy"); !ok || value != "loaded" {
			t.Fatal("legacy constructor did not restore")
		}
		if _, err := os.Stat(path); !os.IsNotExist(err) {
			t.Fatal("legacy constructor did not consume source")
		}
	})
	t.Run("directory rejected", func(t *testing.T) {
		path := t.TempDir()
		store := NewMemoStoreDeferred(path, nil)
		if store.RestoreError() == nil {
			t.Fatal("directory accepted as checkpoint")
		}
		if info, err := os.Stat(path); err != nil || !info.IsDir() {
			t.Fatal("checkpoint directory changed")
		}
	})
	t.Run("symlink rejected before loading", func(t *testing.T) {
		if runtime.GOOS == "windows" {
			t.Skip("symlink setup requires Unix privileges")
		}
		dir := t.TempDir()
		target, link := filepath.Join(dir, "target"), filepath.Join(dir, DefaultCacheFile)
		checkpointWrite(t, target, checkpointBytes(t, map[string]itemWithTTL{"linked": {Value: "must-not-load"}}))
		if err := os.Symlink(target, link); err != nil {
			t.Fatal(err)
		}
		store := NewMemoStoreDeferred(link, nil)
		if store.RestoreError() == nil {
			t.Fatal("symlink accepted as checkpoint")
		}
		if _, ok := store.Get("linked"); ok {
			t.Fatal("symlink content loaded before identity check")
		}
		if _, err := os.Lstat(link); err != nil {
			t.Fatal("symlink removed")
		}
		if _, err := os.Stat(target); err != nil {
			t.Fatal("symlink target removed")
		}
	})
}

func TestMemoCheckpointConcurrentSetAndPersist(t *testing.T) {
	store := checkpointStore()
	path := filepath.Join(t.TempDir(), DefaultCacheFile)
	var wg sync.WaitGroup
	for worker := 0; worker < 4; worker++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := 0; i < 50; i++ {
				store.Set("changing", i, 0)
				store.Get("changing")
			}
		}()
	}
	for i := 0; i < 5; i++ {
		if err := store.Persist(path); err != nil {
			t.Fatal(err)
		}
	}
	wg.Wait()
	restored := NewMemoStoreDeferred(path, nil)
	if err := restored.RestoreError(); err != nil {
		t.Fatal(err)
	}
	if err := restored.ConsumeCheckpoint(); err != nil {
		t.Fatal(err)
	}
}
