package cache

import (
	"crypto/sha256"
	"encoding/gob"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/wzf2000/pagenest-drive/pkg/logging"
	"github.com/wzf2000/pagenest-drive/pkg/util"
)

// MemoStore 内存存储驱动
type MemoStore struct {
	Store             *sync.Map
	hub               invalidationHub
	persistenceMu     sync.Mutex
	restoreErr        error
	pendingCheckpoint *memoCheckpoint
}

func (store *MemoStore) addInvalidationListener(fn func(InvalidationEvent)) uint64 {
	return store.hub.add(fn)
}

func (store *MemoStore) removeInvalidationListener(id uint64) {
	store.hub.remove(id)
}

// IsCacheCoherent reports that a local in-memory L2 store is always coherent with local L1.
func (store *MemoStore) IsCacheCoherent() bool {
	return true
}

// memoCheckpoint identifies the exact file validated during deferred restore.
// The containing data directory must be private and externally quiescent.
type memoCheckpoint struct {
	path   string
	info   os.FileInfo
	digest [sha256.Size]byte
}

// item 存储的对象
type itemWithTTL struct {
	Expires int64
	Value   interface{}
}

const DefaultCacheFile = "cache_persist.bin"

func newItem(value interface{}, expires int) itemWithTTL {
	expires64 := int64(expires)
	if expires > 0 {
		expires64 = time.Now().Unix() + expires64
	}
	return itemWithTTL{
		Value:   value,
		Expires: expires64,
	}
}

// getValue 从itemWithTTL中取值
func getValue(item any, ok bool) (any, bool) {
	if !ok {
		return nil, ok
	}

	var itemObj itemWithTTL
	if itemObj, ok = item.(itemWithTTL); !ok {
		return item, true
	}

	if itemObj.Expires > 0 && itemObj.Expires < time.Now().Unix() {
		return nil, false
	}

	return itemObj.Value, ok

}

// GarbageCollect 回收已过期的缓存
func (store *MemoStore) GarbageCollect(l logging.Logger) {
	store.Store.Range(func(key, value any) bool {
		if item, ok := value.(itemWithTTL); ok {
			if item.Expires > 0 && item.Expires < time.Now().Unix() {
				l.Debug("Cache %q is garbage collected.", key.(string))
				store.Store.Delete(key)
				if keyStr, ok := key.(string); ok {
					store.hub.notify(InvalidationEvent{Keys: []string{keyStr}})
				}
			}
		}
		return true
	})
}

// NewMemoStore 新建内存存储
func NewMemoStore(persistFile string, l logging.Logger) *MemoStore {
	return newMemoStore(persistFile, l, false)
}

// NewMemoStoreDeferred preserves a successfully decoded checkpoint until the
// caller validates related state and explicitly calls ConsumeCheckpoint. This
// permits file-lock and upload-session state to be validated as one checkpoint.
func NewMemoStoreDeferred(persistFile string, l logging.Logger) *MemoStore {
	return newMemoStore(persistFile, l, true)
}

func newMemoStore(persistFile string, l logging.Logger, deferred bool) *MemoStore {
	store := &MemoStore{
		Store: &sync.Map{},
	}

	if persistFile != "" {
		store.restoreErr = store.restore(persistFile, deferred)
		if err := store.restoreErr; err != nil && l != nil {
			l.Warning("Failed to restore cache from disk: %s", err)
		}
	}

	return store
}

// RestoreError exposes a constructor restore failure so startup can fail closed
// instead of silently serving with empty upload-session and lock state.
func (store *MemoStore) RestoreError() error {
	store.persistenceMu.Lock()
	defer store.persistenceMu.Unlock()
	return store.restoreErr
}

// ConsumeCheckpoint removes only the same checkpoint that deferred restore read.
// Files replaced or modified since validation are retained and startup must stop.
// The caller must keep the private data directory free of concurrent writers.
func (store *MemoStore) ConsumeCheckpoint() error {
	store.persistenceMu.Lock()
	defer store.persistenceMu.Unlock()
	if store.restoreErr != nil {
		return fmt.Errorf("cannot consume invalid cache checkpoint: %w", store.restoreErr)
	}
	if store.pendingCheckpoint == nil {
		return nil
	}
	if err := consumeMemoCheckpoint(store.pendingCheckpoint); err != nil {
		return err
	}
	store.pendingCheckpoint = nil
	return nil
}

// Set 存储值
func (store *MemoStore) Set(key string, value any, ttl int) error {
	store.Store.Store(key, newItem(value, ttl))
	store.hub.notify(InvalidationEvent{Keys: []string{key}, IsSet: true})
	return nil
}

// Get 取值
func (store *MemoStore) Get(key string) (any, bool) {
	return getValue(store.Store.Load(key))
}

// Gets 批量取值
func (store *MemoStore) Gets(keys []string, prefix string) (map[string]any, []string) {
	var res = make(map[string]interface{})
	var notFound = make([]string, 0, len(keys))

	for _, key := range keys {
		if value, ok := getValue(store.Store.Load(prefix + key)); ok {
			res[key] = value
		} else {
			notFound = append(notFound, key)
		}
	}

	return res, notFound
}

// Sets 批量设置值
func (store *MemoStore) Sets(values map[string]any, prefix string) error {
	if len(values) == 0 {
		return nil
	}
	keys := make([]string, 0, len(values))
	for key, value := range values {
		store.Store.Store(prefix+key, newItem(value, 0))
		keys = append(keys, key)
	}
	store.hub.notify(InvalidationEvent{Prefix: prefix, Keys: keys, IsSet: true})
	return nil
}

// Delete 批量删除值
func (store *MemoStore) Delete(prefix string, keys ...string) error {
	for _, key := range keys {
		store.Store.Delete(prefix + key)
	}

	// No key is presented, delete all entries with given prefix.
	if len(keys) == 0 {
		store.Store.Range(func(key, value any) bool {
			if k, ok := key.(string); ok && strings.HasPrefix(k, prefix) {
				store.Store.Delete(key)
			}
			return true
		})
	}
	store.hub.notify(InvalidationEvent{Prefix: prefix, Keys: append([]string(nil), keys...)})
	return nil
}

// Persist write memory store into cache
func (store *MemoStore) Persist(path string) error {
	store.persistenceMu.Lock()
	defer store.persistenceMu.Unlock()
	if store.restoreErr != nil {
		return fmt.Errorf("refuse to overwrite an invalid cache checkpoint: %w", store.restoreErr)
	}
	if store.pendingCheckpoint != nil {
		return fmt.Errorf("refuse to overwrite an unconsumed cache checkpoint")
	}
	persisted := make(map[string]itemWithTTL)
	var invalid error
	store.Store.Range(func(key, value any) bool {
		name, ok := key.(string)
		if !ok {
			invalid = fmt.Errorf("cache checkpoint contains a non-string key")
			return false
		}
		v, ok := value.(itemWithTTL)
		if !ok {
			invalid = fmt.Errorf("cache checkpoint contains an invalid item wrapper")
			return false
		}
		if _, ok := getValue(v, true); ok {
			persisted[name] = v
		}

		return true
	})
	if invalid != nil {
		return invalid
	}

	res, err := serializer(persisted)
	if err != nil {
		return fmt.Errorf("failed to serialize cache: %s", err)
	}

	return writeMemoCheckpoint(path, res)
}

// writeMemoCheckpoint preserves the prior checkpoint until the atomic rename.
// A post-rename directory-sync error means replacement occurred but durability
// was not confirmed; it must not be reported as a successful durable checkpoint.
func writeMemoCheckpoint(path string, data []byte) error {
	dir, err := os.Open(filepath.Dir(path))
	if err != nil {
		return fmt.Errorf("open cache checkpoint directory: %w", err)
	}
	defer dir.Close()
	f, err := os.CreateTemp(filepath.Dir(path), "."+filepath.Base(path)+"-*.tmp")
	if err != nil {
		return fmt.Errorf("create temporary cache checkpoint: %w", err)
	}
	temporary := f.Name()
	renamed := false
	defer func() {
		f.Close()
		if !renamed {
			os.Remove(temporary)
		}
	}()
	if err := f.Chmod(0600); err != nil {
		return fmt.Errorf("restrict cache checkpoint permissions: %w", err)
	}
	if _, err := f.Write(data); err != nil {
		return fmt.Errorf("write cache checkpoint: %w", err)
	}
	if err := f.Sync(); err != nil {
		return fmt.Errorf("sync cache checkpoint: %w", err)
	}
	if err := f.Close(); err != nil {
		return fmt.Errorf("close cache checkpoint: %w", err)
	}
	if err := os.Rename(temporary, path); err != nil {
		return fmt.Errorf("replace cache checkpoint: %w", err)
	}
	renamed = true
	if err := dir.Sync(); err != nil {
		return fmt.Errorf("cache checkpoint replaced but directory sync failed: %w", err)
	}
	return nil
}

// Restore memory cache from disk file
func (store *MemoStore) Restore(path string) error {
	store.persistenceMu.Lock()
	defer store.persistenceMu.Unlock()
	if store.pendingCheckpoint != nil {
		return fmt.Errorf("cannot restore over an unconsumed cache checkpoint")
	}
	store.restoreErr = store.restore(path, false)
	return store.restoreErr
}

// restore validates the entire legacy-compatible gob envelope before changing
// Store or consuming the source. It requires no concurrent cache traffic.
func (store *MemoStore) restore(path string, deferred bool) error {
	pathInfo, err := os.Lstat(path)
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("failed to read cache file: %w", err)
	}
	if !pathInfo.Mode().IsRegular() {
		return fmt.Errorf("cache checkpoint must be a regular file, not a symlink or directory")
	}
	f, err := os.Open(path)
	if err != nil {
		return fmt.Errorf("failed to open cache file: %w", err)
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil || !info.Mode().IsRegular() || !os.SameFile(pathInfo, info) {
		return fmt.Errorf("cache checkpoint is not the same readable regular file")
	}
	hash := sha256.New()
	var persisted item
	dec := gob.NewDecoder(io.TeeReader(f, hash))
	if err := dec.Decode(&persisted); err != nil {
		return fmt.Errorf("unknown cache file format: %w", err)
	}
	var extra any
	if err := dec.Decode(&extra); err != io.EOF {
		return fmt.Errorf("cache checkpoint has trailing or corrupt data")
	}
	items, ok := persisted.Value.(map[string]itemWithTTL)
	if !ok {
		return fmt.Errorf("cache checkpoint has an invalid root value type")
	}
	loaded := make(map[string]itemWithTTL, len(items))
	for k, v := range items {
		if _, ok := getValue(v, true); ok {
			loaded[k] = v
		}
	}
	var digest [sha256.Size]byte
	copy(digest[:], hash.Sum(nil))
	checkpoint := &memoCheckpoint{path: path, info: info, digest: digest}
	if err := f.Close(); err != nil {
		return fmt.Errorf("close restored cache checkpoint: %w", err)
	}
	if !deferred {
		if err := consumeMemoCheckpoint(checkpoint); err != nil {
			return err
		}
	}
	for k, v := range loaded {
		store.Store.Store(k, v)
	}
	store.hub.notify(InvalidationEvent{All: true})
	if deferred {
		store.pendingCheckpoint = checkpoint
	}
	util.Log().Info("Restored %d items from %q into memory cache.", len(loaded), path)
	return nil
}

func consumeMemoCheckpoint(checkpoint *memoCheckpoint) error {
	pathInfo, err := os.Lstat(checkpoint.path)
	if err != nil || !pathInfo.Mode().IsRegular() || !os.SameFile(checkpoint.info, pathInfo) {
		return fmt.Errorf("cache checkpoint identity changed before consumption")
	}
	f, err := os.Open(checkpoint.path)
	if err != nil {
		return fmt.Errorf("reopen cache checkpoint before consumption: %w", err)
	}
	info, err := f.Stat()
	if err != nil || !os.SameFile(checkpoint.info, info) {
		f.Close()
		return fmt.Errorf("cache checkpoint identity changed before consumption")
	}
	hash := sha256.New()
	_, readErr := io.Copy(hash, f)
	closeErr := f.Close()
	if readErr != nil {
		return fmt.Errorf("verify cache checkpoint before consumption: %w", readErr)
	}
	if closeErr != nil {
		return fmt.Errorf("close verified cache checkpoint: %w", closeErr)
	}
	var digest [sha256.Size]byte
	copy(digest[:], hash.Sum(nil))
	if digest != checkpoint.digest {
		return fmt.Errorf("cache checkpoint content changed before consumption")
	}
	// Recheck the pathname after reading, before unlinking in the private directory.
	pathInfo, err = os.Lstat(checkpoint.path)
	if err != nil || !pathInfo.Mode().IsRegular() || !os.SameFile(checkpoint.info, pathInfo) {
		return fmt.Errorf("cache checkpoint identity changed before consumption")
	}
	if err := os.Remove(checkpoint.path); err != nil {
		return fmt.Errorf("consume restored cache checkpoint: %w", err)
	}
	return nil
}

func (store *MemoStore) DeleteAll() error {
	store.Store.Range(func(key any, value any) bool {
		store.Store.Delete(key)
		return true
	})
	store.hub.notify(InvalidationEvent{All: true})

	return nil
}
