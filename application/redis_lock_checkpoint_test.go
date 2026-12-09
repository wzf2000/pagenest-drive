package application

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/wzf2000/pagenest-drive/inventory/types"
	"github.com/wzf2000/pagenest-drive/pkg/filemanager/lock"
	"github.com/wzf2000/pagenest-drive/pkg/hashid"
	"github.com/wzf2000/pagenest-drive/pkg/logging"
)

type redisCheckpointFake struct {
	mu              sync.Mutex
	epoch           string
	value           []byte
	exists          bool
	readErr         error
	casErr          error
	refuse          bool
	commitThenError bool
	reads, swaps    int
}

func (f *redisCheckpointFake) ReadLockCheckpoint(ctx context.Context, key string) (string, []byte, bool, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.reads++
	if err := ctx.Err(); err != nil {
		return "", nil, false, err
	}
	if f.readErr != nil {
		return "", nil, false, f.readErr
	}
	return f.epoch, append([]byte(nil), f.value...), f.exists, nil
}

func (f *redisCheckpointFake) CompareAndSwapLockCheckpoint(ctx context.Context, key, epoch string, previous, next []byte) (bool, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.swaps++
	if err := ctx.Err(); err != nil {
		return false, err
	}
	if f.casErr != nil && !f.commitThenError {
		return false, f.casErr
	}
	if f.refuse || f.epoch != epoch || (previous == nil && f.exists) || (previous != nil && (!f.exists || !bytes.Equal(previous, f.value))) {
		return false, nil
	}
	f.value, f.exists = append([]byte(nil), next...), true
	if f.casErr != nil {
		return false, f.casErr
	}
	return true, nil
}

func redisCheckpointFixture(t *testing.T) (*redisCheckpointFake, string, string, string) {
	t.Helper()
	if runtime.GOOS != "linux" {
		t.Skip("opt-in Redis anchor protocol currently requires Linux")
	}
	dir := t.TempDir()
	// The numbered TempDir leaf can inherit a group-writable mode under a
	// collaborative umask. Match the protected deployment data directory.
	if err := os.Chmod(dir, 0700); err != nil {
		t.Fatal(err)
	}
	return &redisCheckpointFake{epoch: strings.Repeat("e", 40)}, "test-site", filepath.Join(dir, "ext-redis-lock-anchor.v1"), strings.Repeat("a", 64)
}

func redisCheckpointLocks(t *testing.T) lock.LockSystem {
	t.Helper()
	encoder, err := hashid.New("redis-graceful-lock-tests")
	if err != nil {
		t.Fatal(err)
	}
	return lock.NewMemLS(encoder, logging.NewConsoleLogger(logging.LevelError))
}

func redisCheckpointReadRecord(t *testing.T, backend *redisCheckpointFake) redisLockRecord {
	t.Helper()
	value, err := decodeRedisLockRecord(backend.value)
	if err != nil {
		t.Fatal(err)
	}
	return value
}

func redisCheckpointSeedClean(t *testing.T) (*redisCheckpointFake, string, string, string, redisLockRecord) {
	t.Helper()
	b, id, path, binding := redisCheckpointFixture(t)
	ls := redisCheckpointLocks(t)
	c, err := openRedisLockCheckpoint(context.Background(), b, ls, id, path, binding)
	if err != nil {
		t.Fatal(err)
	}
	if err := c.save(context.Background(), ls); err != nil {
		t.Fatal(err)
	}
	return b, id, path, binding, redisCheckpointReadRecord(t, b)
}

func TestRedisLockCheckpointClaimsBeforeLazyDependencies(t *testing.T) {
	b, id, path, binding := redisCheckpointFixture(t)
	c, err := claimRedisLockCheckpoint(context.Background(), b, id, path, binding)
	if err != nil {
		t.Fatal(err)
	}
	if c.restored || c.saved {
		t.Fatal("claim must not pretend to restore locks or publish clean")
	}
	record := redisCheckpointReadRecord(t, b)
	if record.State != "running" || record.ID != id || record.Binding != binding || record.Epoch != b.epoch || len(record.Locks) != 0 {
		t.Fatal("invalid running identity")
	}
	anchor, present, err := readRedisLockAnchor(path, id, binding)
	if err != nil || !present || anchor.value.Owner != record.Owner {
		t.Fatal("durable anchor missing or not bound", err)
	}
	if anchor.info.Mode().Perm() != 0600 {
		t.Fatal("new anchor not private")
	}
	before := append([]byte(nil), b.value...)
	if err := c.save(context.Background(), redisCheckpointLocks(t)); err == nil {
		t.Fatal("unvalidated owner published clean")
	}
	if !bytes.Equal(before, b.value) {
		t.Fatal("save-before-restore changed marker")
	}
	ls := redisCheckpointLocks(t)
	if err := c.restore(ls); err != nil {
		t.Fatal(err)
	}
	if err := c.restore(ls); err == nil {
		t.Fatal("duplicate lock restoration accepted")
	}
	if err := c.save(context.Background(), ls); err != nil {
		t.Fatal(err)
	}
	if redisCheckpointReadRecord(t, b).State != "clean" {
		t.Fatal("drained owner did not publish clean")
	}
	if err := c.save(context.Background(), ls); err == nil {
		t.Fatal("clean published twice")
	}
}

func TestRedisLockCheckpointCleanRestoreKeepsTokenAndAbsoluteExpiry(t *testing.T) {
	b, id, path, binding := redisCheckpointFixture(t)
	ls := redisCheckpointLocks(t)
	first, err := openRedisLockCheckpoint(context.Background(), b, ls, id, path, binding)
	if err != nil {
		t.Fatal(err)
	}
	created := time.Now().Add(-time.Minute)
	duration := 3 * time.Minute
	tokens, err := ls.Create(created, lock.LockDetails{Ns: "fixture/my", Root: "/upload.bin", Duration: duration, Type: types.FileTypeFile})
	if err != nil || len(tokens) != 1 {
		t.Fatal("create upload lock", err)
	}
	if err := first.save(context.Background(), ls); err != nil {
		t.Fatal(err)
	}
	clean := redisCheckpointReadRecord(t, b)
	if clean.State != "clean" || len(clean.Locks) == 0 {
		t.Fatal("clean generation missing original locks")
	}
	second, err := claimRedisLockCheckpoint(context.Background(), b, id, path, binding)
	if err != nil {
		t.Fatal(err)
	}
	if second.record.Generation == first.record.Generation {
		t.Fatal("startup reused old generation")
	}
	if second.restored || len(second.pending) == 0 {
		t.Fatal("claim prematurely consumed pending locks")
	}
	restored := redisCheckpointLocks(t)
	if err := second.restore(restored); err != nil {
		t.Fatal(err)
	}
	if !second.restored || second.pending != nil {
		t.Fatal("successful restore did not consume local pending bytes")
	}
	release, token, err := restored.Confirm(time.Now(), lock.LockInfo{Ns: "fixture/my", Root: "/upload.bin", Token: tokens})
	if err != nil || token != tokens[0] {
		t.Fatal("original token not restored", err)
	}
	release()
	if _, err := restored.Create(time.Now(), lock.LockDetails{Ns: "fixture/my", Root: "/upload.bin/child", Duration: -1, Type: types.FileTypeFile}); err == nil {
		t.Fatal("restored parent lock allowed conflicting child")
	}
	if _, _, err := restored.Confirm(created.Add(duration), lock.LockInfo{Ns: "fixture/my", Root: "/upload.bin", Token: tokens}); !errors.Is(err, lock.ErrConfirmationFailed) {
		t.Fatal("restart extended absolute expiry", err)
	}
}

func TestRedisLockCheckpointRunningLostAndForeignRefuse(t *testing.T) {
	t.Run("running blocks repeated process", func(t *testing.T) {
		b, id, path, binding := redisCheckpointFixture(t)
		if _, err := claimRedisLockCheckpoint(context.Background(), b, id, path, binding); err != nil {
			t.Fatal(err)
		}
		previous := append([]byte(nil), b.value...)
		if _, err := claimRedisLockCheckpoint(context.Background(), b, id, path, binding); err == nil {
			t.Fatal("running marker taken over")
		}
		if !bytes.Equal(previous, b.value) {
			t.Fatal("refused startup changed running marker")
		}
	})
	t.Run("existing anchor and absent marker", func(t *testing.T) {
		b, id, path, binding, _ := redisCheckpointSeedClean(t)
		b.exists, b.value = false, nil
		if _, err := claimRedisLockCheckpoint(context.Background(), b, id, path, binding); err == nil {
			t.Fatal("lost Redis state bootstrapped over existing anchor")
		}
		if b.exists {
			t.Fatal("lost marker recreated")
		}
	})
	t.Run("marker without local anchor", func(t *testing.T) {
		b, id, path, binding, _ := redisCheckpointSeedClean(t)
		if err := os.Remove(path); err != nil {
			t.Fatal(err)
		}
		if _, err := claimRedisLockCheckpoint(context.Background(), b, id, path, binding); err == nil {
			t.Fatal("foreign marker adopted")
		}
		if _, err := os.Lstat(path); !os.IsNotExist(err) {
			t.Fatal("foreign marker caused a new anchor")
		}
	})
	t.Run("Redis epoch changed", func(t *testing.T) {
		b, id, path, binding, _ := redisCheckpointSeedClean(t)
		b.epoch = strings.Repeat("f", 40)
		if _, err := claimRedisLockCheckpoint(context.Background(), b, id, path, binding); err == nil {
			t.Fatal("new Redis process accepted old lock authority")
		}
	})
	t.Run("configuration binding changed", func(t *testing.T) {
		b, id, path, _, _ := redisCheckpointSeedClean(t)
		if _, err := claimRedisLockCheckpoint(context.Background(), b, id, path, strings.Repeat("b", 64)); err == nil {
			t.Fatal("new DB/Redis binding reused anchor")
		}
	})
	for name, mutate := range map[string]func(*redisLockRecord){
		"foreign owner":   func(r *redisLockRecord) { r.Owner = strings.Repeat("b", 64) },
		"foreign ID":      func(r *redisLockRecord) { r.ID = "another-site" },
		"foreign binding": func(r *redisLockRecord) { r.Binding = strings.Repeat("b", 64) },
	} {
		t.Run(name, func(t *testing.T) {
			b, id, path, binding, record := redisCheckpointSeedClean(t)
			mutate(&record)
			data, err := encodeRedisLockRecord(record)
			if err != nil {
				t.Fatal(err)
			}
			b.value = data
			if _, err := claimRedisLockCheckpoint(context.Background(), b, id, path, binding); err == nil {
				t.Fatal("foreign record accepted")
			}
			if !bytes.Equal(b.value, data) {
				t.Fatal("foreign record overwritten")
			}
		})
	}
}

func TestRedisLockCheckpointTransportAndCASFailClosed(t *testing.T) {
	t.Run("read error leaves no new anchor", func(t *testing.T) {
		b, id, path, binding := redisCheckpointFixture(t)
		b.readErr = errors.New("offline")
		if _, err := claimRedisLockCheckpoint(context.Background(), b, id, path, binding); err == nil {
			t.Fatal("read failure treated as absent")
		}
		if _, err := os.Lstat(path); !os.IsNotExist(err) {
			t.Fatal("failed first read left a new anchor")
		}
	})
	for _, name := range []string{"refused", "uncertain without commit", "uncertain after commit"} {
		t.Run(name, func(t *testing.T) {
			b, id, path, binding := redisCheckpointFixture(t)
			if name == "refused" {
				b.refuse = true
			} else {
				b.casErr = errors.New("unconfirmed transport")
				b.commitThenError = name == "uncertain after commit"
			}
			if _, err := claimRedisLockCheckpoint(context.Background(), b, id, path, binding); err == nil {
				t.Fatal("unconfirmed ownership accepted")
			}
			if _, present, err := readRedisLockAnchor(path, id, binding); err != nil || !present {
				t.Fatal("uncertain CAS discarded recovery anchor", err)
			}
			b.refuse, b.casErr, b.commitThenError = false, nil, false
			if _, err := claimRedisLockCheckpoint(context.Background(), b, id, path, binding); err == nil {
				t.Fatal("uncertain bootstrap automatically recovered")
			}
		})
	}
	t.Run("save ownership changed", func(t *testing.T) {
		b, id, path, binding := redisCheckpointFixture(t)
		ls := redisCheckpointLocks(t)
		c, err := openRedisLockCheckpoint(context.Background(), b, ls, id, path, binding)
		if err != nil {
			t.Fatal(err)
		}
		b.value = []byte("foreign generation")
		if err := c.save(context.Background(), ls); err == nil {
			t.Fatal("save overwrote different owner state")
		}
		if string(b.value) != "foreign generation" {
			t.Fatal("failed CAS changed marker")
		}
	})
	t.Run("save Redis epoch changed", func(t *testing.T) {
		b, id, path, binding := redisCheckpointFixture(t)
		ls := redisCheckpointLocks(t)
		c, err := openRedisLockCheckpoint(context.Background(), b, ls, id, path, binding)
		if err != nil {
			t.Fatal(err)
		}
		b.epoch = strings.Repeat("f", 40)
		if err := c.save(context.Background(), ls); err == nil {
			t.Fatal("save accepted new Redis process")
		}
	})
}

func TestRedisLockCheckpointStrictMarkerShape(t *testing.T) {
	base := redisLockRecord{Version: 1, ID: "test", Binding: strings.Repeat("a", 64), Owner: strings.Repeat("b", 64), Epoch: strings.Repeat("e", 40), State: "running", Generation: strings.Repeat("c", 64)}
	valid, err := encodeRedisLockRecord(base)
	if err != nil {
		t.Fatal(err)
	}
	for name, data := range map[string][]byte{
		"empty":                  nil,
		"malformed":              []byte("not JSON"),
		"duplicate field":        bytes.Replace(valid, []byte(`"version":1`), []byte(`"version":1,"version":1`), 1),
		"case alias":             bytes.Replace(valid, []byte(`"owner"`), []byte(`"Owner"`), 1),
		"unknown field":          bytes.Replace(valid, []byte(`"version":1`), []byte(`"version":1,"extra":true`), 1),
		"trailing value":         append(append([]byte(nil), valid...), []byte(`{}`)...),
		"wrong version":          bytes.Replace(valid, []byte(`"version":1`), []byte(`"version":2`), 1),
		"missing owner":          bytes.Replace(valid, []byte(`"owner":"`+base.Owner+`",`), nil, 1),
		"wrong field type":       bytes.Replace(valid, []byte(`"version":1`), []byte(`"version":"1"`), 1),
		"running snapshot":       bytes.Replace(valid, []byte(`"version":1`), []byte(`"version":1,"locks":"e30="`), 1),
		"running null snapshot":  bytes.Replace(valid, []byte(`"version":1`), []byte(`"version":1,"locks":null`), 1),
		"clean without snapshot": bytes.Replace(valid, []byte(`"running"`), []byte(`"clean"`), 1),
		"invalid UTF8":           append(append([]byte(nil), valid...), 0xff),
	} {
		t.Run(name, func(t *testing.T) {
			if _, err := decodeRedisLockRecord(data); err == nil {
				t.Fatal("invalid record accepted")
			}
		})
	}
	t.Run("corrupt clean rejected before claim", func(t *testing.T) {
		b, id, path, binding, _ := redisCheckpointSeedClean(t)
		b.value = []byte("broken record")
		if _, err := claimRedisLockCheckpoint(context.Background(), b, id, path, binding); err == nil {
			t.Fatal("corrupt marker accepted")
		}
		if string(b.value) != "broken record" {
			t.Fatal("corrupt marker overwritten")
		}
	})
}

func TestRedisLockCheckpointBadNestedSnapshotNeverPublishesClean(t *testing.T) {
	b, id, path, binding, record := redisCheckpointSeedClean(t)
	record.Locks = []byte(`{"version":99,"locks":[]}`)
	data, err := encodeRedisLockRecord(record)
	if err != nil {
		t.Fatal(err)
	}
	b.value = data
	c, err := claimRedisLockCheckpoint(context.Background(), b, id, path, binding)
	if err != nil {
		t.Fatal("pure ownership claim should not initialize the lock system", err)
	}
	before := append([]byte(nil), c.pending...)
	if err := c.restore(redisCheckpointLocks(t)); err == nil {
		t.Fatal("invalid nested lock schema restored")
	}
	if c.restored || !bytes.Equal(before, c.pending) {
		t.Fatal("failed restore consumed pending recovery state")
	}
	if err := c.save(context.Background(), redisCheckpointLocks(t)); err == nil {
		t.Fatal("failed restore published clean")
	}
	if redisCheckpointReadRecord(t, b).State != "running" {
		t.Fatal("failed preflight rolled marker back to clean")
	}
	if _, err := claimRedisLockCheckpoint(context.Background(), b, id, path, binding); err == nil {
		t.Fatal("failed preflight automatically taken over")
	}
}

func TestRedisLockCheckpointAnchorRefusesTampering(t *testing.T) {
	for _, name := range []string{"replacement", "modified content", "mode", "hardlink", "symlink", "missing"} {
		t.Run(name, func(t *testing.T) {
			b, id, path, binding := redisCheckpointFixture(t)
			ls := redisCheckpointLocks(t)
			c, err := openRedisLockCheckpoint(context.Background(), b, ls, id, path, binding)
			if err != nil {
				t.Fatal(err)
			}
			data, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			switch name {
			case "replacement":
				tmp := path + ".replacement"
				if err := os.WriteFile(tmp, data, 0600); err != nil {
					t.Fatal(err)
				}
				if err := os.Rename(tmp, path); err != nil {
					t.Fatal(err)
				}
			case "modified content":
				if err := os.WriteFile(path, append(data, '\n'), 0600); err != nil {
					t.Fatal(err)
				}
			case "mode":
				if err := os.Chmod(path, 0644); err != nil {
					t.Fatal(err)
				}
			case "hardlink":
				if err := os.Link(path, path+".linked"); err != nil {
					t.Fatal(err)
				}
			case "symlink":
				target := path + ".target"
				if err := os.Rename(path, target); err != nil {
					t.Fatal(err)
				}
				if err := os.Symlink(target, path); err != nil {
					t.Fatal(err)
				}
			case "missing":
				if err := os.Remove(path); err != nil {
					t.Fatal(err)
				}
			}
			before := append([]byte(nil), b.value...)
			if err := c.save(context.Background(), ls); err == nil {
				t.Fatal("changed anchor published clean")
			}
			if !bytes.Equal(before, b.value) {
				t.Fatal("anchor refusal changed running marker")
			}
		})
	}
}

func TestRedisLockCheckpointAnchorAndConfigValidation(t *testing.T) {
	for _, id := range []string{"", "Upper", "_initial", "bad.space", strings.Repeat("a", 65)} {
		t.Run("ID-"+id, func(t *testing.T) {
			b, _, path, binding := redisCheckpointFixture(t)
			if _, err := claimRedisLockCheckpoint(context.Background(), b, id, path, binding); err == nil {
				t.Fatal("invalid ID accepted")
			}
			if b.reads != 0 {
				t.Fatal("invalid config accessed Redis")
			}
		})
	}
	t.Run("invalid binding", func(t *testing.T) {
		b, id, path, _ := redisCheckpointFixture(t)
		if _, err := claimRedisLockCheckpoint(context.Background(), b, id, path, "bad"); err == nil {
			t.Fatal("invalid binding accepted")
		}
	})
	t.Run("unsafe directory", func(t *testing.T) {
		b, id, path, binding := redisCheckpointFixture(t)
		if err := os.Chmod(filepath.Dir(path), 0777); err != nil {
			t.Fatal(err)
		}
		if _, err := claimRedisLockCheckpoint(context.Background(), b, id, path, binding); err == nil {
			t.Fatal("writable directory accepted")
		}
	})
	t.Run("symlink directory", func(t *testing.T) {
		b, id, path, binding := redisCheckpointFixture(t)
		link := filepath.Join(t.TempDir(), "linked-directory")
		if err := os.Symlink(filepath.Dir(path), link); err != nil {
			t.Fatal(err)
		}
		if _, err := claimRedisLockCheckpoint(context.Background(), b, id, filepath.Join(link, filepath.Base(path)), binding); err == nil {
			t.Fatal("noncanonical directory accepted")
		}
	})
	t.Run("truncated anchor retained", func(t *testing.T) {
		b, id, path, binding := redisCheckpointFixture(t)
		if err := os.WriteFile(path, []byte("broken"), 0600); err != nil {
			t.Fatal(err)
		}
		if _, err := claimRedisLockCheckpoint(context.Background(), b, id, path, binding); err == nil {
			t.Fatal("broken anchor accepted")
		}
		data, err := os.ReadFile(path)
		if err != nil || string(data) != "broken" {
			t.Fatal("broken anchor removed or modified", err)
		}
	})
	t.Run("canceled context", func(t *testing.T) {
		b, id, path, binding := redisCheckpointFixture(t)
		ctx, cancel := context.WithCancel(context.Background())
		cancel()
		if _, err := claimRedisLockCheckpoint(ctx, b, id, path, binding); err == nil {
			t.Fatal("canceled claim accepted")
		}
		if b.reads != 0 {
			t.Fatal("canceled claim contacted backend")
		}
	})
}

func TestRedisLockCheckpointHeldLockRefusesCleanPublication(t *testing.T) {
	b, id, path, binding := redisCheckpointFixture(t)
	ls := redisCheckpointLocks(t)
	c, err := openRedisLockCheckpoint(context.Background(), b, ls, id, path, binding)
	if err != nil {
		t.Fatal(err)
	}
	tokens, err := ls.Create(time.Now(), lock.LockDetails{Ns: "fixture/my", Root: "/held", Duration: time.Minute, Type: types.FileTypeFile})
	if err != nil {
		t.Fatal(err)
	}
	release, _, err := ls.Confirm(time.Now(), lock.LockInfo{Ns: "fixture/my", Root: "/held", Token: tokens})
	if err != nil {
		t.Fatal(err)
	}
	before := append([]byte(nil), b.value...)
	if err := c.save(context.Background(), ls); err == nil {
		t.Fatal("held lock published as quiescent")
	}
	if !bytes.Equal(before, b.value) {
		t.Fatal("failed snapshot changed Redis marker")
	}
	release()
	if err := c.save(context.Background(), ls); err != nil {
		t.Fatal(err)
	}
}

func TestRedisLockCheckpointReadOnlyFakeUsesStrictCAS(t *testing.T) {
	// A second directory cannot join an already running deployment even though
	// it supplies the same explicit deployment ID and configuration binding.
	b, id, path, binding := redisCheckpointFixture(t)
	if _, err := claimRedisLockCheckpoint(context.Background(), b, id, path, binding); err != nil {
		t.Fatal(err)
	}
	second := filepath.Join(t.TempDir(), filepath.Base(path))
	if _, err := claimRedisLockCheckpoint(context.Background(), b, id, second, binding); err == nil {
		t.Fatal("second local owner joined running deployment")
	}
	if _, err := os.Lstat(second); !os.IsNotExist(err) {
		t.Fatal("foreign owner claim created anchor")
	}
	// Marshal roundtrip verifies the marker remains finite and strict, rather
	// than a fake cache.Driver wrapper which conflates errors and absence.
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(b.value, &fields); err != nil {
		t.Fatal(err)
	}
	if _, ok := fields["locks"]; ok {
		t.Fatal("running marker contains old locks")
	}
}
