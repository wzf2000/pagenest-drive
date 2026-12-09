package application

import (
	"bytes"
	"context"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"reflect"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/wzf2000/pagenest-drive/inventory/types"
	"github.com/wzf2000/pagenest-drive/pkg/cache"
	"github.com/wzf2000/pagenest-drive/pkg/conf"
	"github.com/wzf2000/pagenest-drive/pkg/filemanager/fs"
	"github.com/wzf2000/pagenest-drive/pkg/filemanager/lock"
	"github.com/wzf2000/pagenest-drive/pkg/hashid"
	"github.com/wzf2000/pagenest-drive/pkg/logging"
)

func checkpointLocks(t *testing.T) lock.LockSystem {
	t.Helper()
	hasher, err := hashid.New("application-checkpoint-tests")
	if err != nil {
		t.Fatal(err)
	}
	return lock.NewMemLS(hasher, logging.NewConsoleLogger(logging.LevelError))
}

func checkpointLock(t *testing.T, ls lock.LockSystem, now time.Time, duration time.Duration) string {
	t.Helper()
	tokens, err := ls.Create(now, lock.LockDetails{
		Ns: "fixture/my", Root: "/upload.bin", Duration: duration,
		Type: types.FileTypeFile, Owner: lock.Owner{Application: lock.Application{Type: "upload"}},
	})
	if err != nil || len(tokens) != 1 {
		t.Fatalf("create fixture lock: %v", err)
	}
	return tokens[0]
}

func checkpointConfirm(t *testing.T, ls lock.LockSystem, now time.Time, token string) func() {
	t.Helper()
	release, actual, err := ls.Confirm(now, lock.LockInfo{
		Ns: "fixture/my", Root: "/upload.bin", Token: []string{token},
	})
	if err != nil || actual != token {
		t.Fatalf("confirm original lock token: %v", err)
	}
	return release
}

func checkpointFile(t *testing.T, store *cache.MemoStore) (string, []byte) {
	t.Helper()
	path := filepath.Join(t.TempDir(), cache.DefaultCacheFile)
	if err := store.Persist(path); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return path, data
}

func checkpointUnchanged(t *testing.T, path string, expected []byte) {
	t.Helper()
	actual, err := os.ReadFile(path)
	if err != nil || !bytes.Equal(actual, expected) {
		t.Fatalf("checkpoint was consumed or changed before successful validation: %v", err)
	}
}

func TestCheckpointSessionAndOriginalLocksShareOneFile(t *testing.T) {
	originalTime := time.Now().Add(-time.Minute)
	duration := 3 * time.Minute
	ls := checkpointLocks(t)
	token := checkpointLock(t, ls, originalTime, duration)
	uri, err := fs.NewUriFromString("cloudreve://my/upload.bin")
	if err != nil {
		t.Fatal(err)
	}
	session := fs.UploadSession{
		UID: 2, FileID: 3, EntityID: 4, LockToken: token, ChunkSize: 25 << 20,
		Props: &fs.UploadProps{Uri: uri, UploadSessionID: "synthetic-session", Size: 50<<20 + 337, ExpireAt: originalTime.Add(duration)},
	}
	store := cache.NewMemoStore("", nil)
	if err := store.Set("upload:synthetic-session", session, 900); err != nil {
		t.Fatal(err)
	}
	if err := saveFileLockCheckpoint(store, ls); err != nil {
		t.Fatal(err)
	}
	path, originalFile := checkpointFile(t, store)
	restored := cache.NewMemoStoreDeferred(path, nil)
	if err := restored.RestoreError(); err != nil {
		t.Fatal(err)
	}
	newLocks := checkpointLocks(t)
	if err := restoreFileLockCheckpoint(restored, newLocks); err != nil {
		t.Fatal(err)
	}
	checkpointUnchanged(t, path, originalFile)
	if _, exists := restored.Get(fileLockCheckpointKey); exists {
		t.Fatal("startup must remove the now-stale snapshot from live KV")
	}
	value, exists := restored.Get("upload:synthetic-session")
	actual, ok := value.(fs.UploadSession)
	if !exists || !ok || actual.LockToken != token || actual.UID != session.UID || actual.FileID != session.FileID || actual.EntityID != session.EntityID || actual.Props.Uri.String() != uri.String() {
		t.Fatal("upload session and lock token did not restore together")
	}
	checkpointConfirm(t, newLocks, originalTime.Add(2*time.Minute), actual.LockToken)()
	if _, err := newLocks.Create(originalTime.Add(2*time.Minute), lock.LockDetails{Ns: "fixture/my", Root: "/upload.bin/child", Duration: -1}); err == nil {
		t.Fatal("restored lock did not preserve descendant conflict protection")
	}
	if _, _, err := newLocks.Confirm(originalTime.Add(duration), lock.LockInfo{Ns: "fixture/my", Root: "/upload.bin", Token: []string{token}}); !errors.Is(err, lock.ErrConfirmationFailed) {
		t.Fatal("startup extended the original absolute lock expiry")
	}
	if err := consumeMemoryCheckpoint(restored); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatal("validated startup checkpoint was not consumed")
	}
	if err := consumeMemoryCheckpoint(restored); err != nil {
		t.Fatal("checkpoint consumption must be idempotent")
	}
}

func TestCheckpointInvalidLockStatePreservesRecoveryFile(t *testing.T) {
	for name, value := range map[string]any{
		"wrong KV type": "not-bytes",
		"bad JSON":      []byte("not JSON"),
		"wrong version": []byte(`{"version":99,"locks":[]}`),
	} {
		t.Run(name, func(t *testing.T) {
			store := cache.NewMemoStore("", nil)
			if err := store.Set(fileLockCheckpointKey, value, 0); err != nil {
				t.Fatal(err)
			}
			path, data := checkpointFile(t, store)
			restored := cache.NewMemoStoreDeferred(path, nil)
			if err := restored.RestoreError(); err != nil {
				t.Fatal("gob was valid; lock validation must reject this state")
			}
			ls := checkpointLocks(t)
			if err := restoreFileLockCheckpoint(restored, ls); err == nil {
				t.Fatal("invalid lock state was accepted")
			}
			checkpointUnchanged(t, path, data)
			if _, exists := restored.Get(fileLockCheckpointKey); !exists {
				t.Fatal("failed validation erased lock recovery material")
			}
			if err := restored.Persist(path); err == nil {
				t.Fatal("pending invalid checkpoint was allowed to be overwritten")
			}
			checkpointUnchanged(t, path, data)
			checkpointLock(t, ls, time.Now(), time.Minute)
		})
	}
}

func TestCheckpointCorruptCacheFailsClosedAndCannotConsume(t *testing.T) {
	path := filepath.Join(t.TempDir(), cache.DefaultCacheFile)
	data := []byte("truncated cache checkpoint")
	if err := os.WriteFile(path, data, 0600); err != nil {
		t.Fatal(err)
	}
	store := cache.NewMemoStoreDeferred(path, nil)
	if store.RestoreError() == nil {
		t.Fatal("constructor swallowed invalid checkpoint")
	}
	if err := restoreFileLockCheckpoint(store, checkpointLocks(t)); err == nil {
		t.Fatal("invalid checkpoint could enter startup")
	}
	if err := consumeMemoryCheckpoint(store); err == nil {
		t.Fatal("invalid checkpoint could be consumed")
	}
	checkpointUnchanged(t, path, data)
}

func TestCheckpointSlaveRejectsMasterLocksAndLegacyDoesNotInventLocks(t *testing.T) {
	t.Run("master locks in slave", func(t *testing.T) {
		store := cache.NewMemoStore("", nil)
		ls := checkpointLocks(t)
		checkpointLock(t, ls, time.Now(), time.Minute)
		if err := saveFileLockCheckpoint(store, ls); err != nil {
			t.Fatal(err)
		}
		path, data := checkpointFile(t, store)
		restored := cache.NewMemoStoreDeferred(path, nil)
		if err := restoreFileLockCheckpoint(restored, nil); err == nil {
			t.Fatal("slave accepted master lock checkpoint")
		}
		checkpointUnchanged(t, path, data)
	})
	t.Run("legacy session without lock snapshot", func(t *testing.T) {
		store := cache.NewMemoStore("", nil)
		if err := store.Set("legacy-session", []byte("opaque legacy session"), 0); err != nil {
			t.Fatal(err)
		}
		path, _ := checkpointFile(t, store)
		restored := cache.NewMemoStoreDeferred(path, nil)
		ls := checkpointLocks(t)
		if err := restoreFileLockCheckpoint(restored, ls); err != nil {
			t.Fatal(err)
		}
		if _, _, err := ls.Confirm(time.Now(), lock.LockInfo{Ns: "fixture/my", Root: "/upload.bin", Token: []string{"legacy-token"}}); !errors.Is(err, lock.ErrConfirmationFailed) {
			t.Fatal("startup fabricated authority for a legacy missing lock")
		}
		if err := consumeMemoryCheckpoint(restored); err != nil {
			t.Fatal(err)
		}
	})
}

func TestCheckpointHeldLockCannotReplacePriorCheckpoint(t *testing.T) {
	store := cache.NewMemoStore("", nil)
	if err := store.Set("prior", "safe checkpoint", 0); err != nil {
		t.Fatal(err)
	}
	path, prior := checkpointFile(t, store)
	ls := checkpointLocks(t)
	token := checkpointLock(t, ls, time.Now(), time.Minute)
	release := checkpointConfirm(t, ls, time.Now(), token)
	if err := saveFileLockCheckpoint(store, ls); err == nil {
		t.Fatal("active confirmation was checkpointed as idle")
	}
	if _, exists := store.Get(fileLockCheckpointKey); exists {
		t.Fatal("failed snapshot inserted a partial lock checkpoint")
	}
	checkpointUnchanged(t, path, prior)
	release()
	if err := saveFileLockCheckpoint(store, ls); err != nil {
		t.Fatal(err)
	}
}

type nonMemoryCheckpointStore struct{ cache.Driver }

func TestCheckpointNonMemoryDriverIsNotTreatedAsDistributedLocks(t *testing.T) {
	kv := nonMemoryCheckpointStore{}
	if err := restoreFileLockCheckpoint(kv, nil); err != nil {
		t.Fatal(err)
	}
	if err := consumeMemoryCheckpoint(kv); err != nil {
		t.Fatal(err)
	}
	if err := saveFileLockCheckpoint(kv, nil); err != nil {
		t.Fatal(err)
	}
}

func TestCheckpointCloseBeforeStartCannotInitializeDependencies(t *testing.T) {
	// Deliberately leave dependency/config nil: touching either after an early
	// shutdown would panic and could start writers after the checkpoint decision.
	s := &server{logger: logging.NewConsoleLogger(logging.LevelError)}
	var calls sync.WaitGroup
	for i := 0; i < 8; i++ {
		calls.Add(1)
		go func() { defer calls.Done(); s.Close() }()
	}
	calls.Wait()
	if !s.closing || s.prepared {
		t.Fatal("close-before-start did not mark the unprepared server closed")
	}
	if err := s.Start(); err == nil {
		t.Fatal("server could start dependencies after close")
	}
	s.Close()
}

type checkpointListenConfig struct{ conf.ConfigProvider }

func (checkpointListenConfig) System() *conf.System {
	return &conf.System{Listen: "invalid-listen-address"}
}
func (checkpointListenConfig) SSL() *conf.SSL   { return &conf.SSL{} }
func (checkpointListenConfig) Unix() *conf.Unix { return &conf.Unix{} }

func TestCheckpointShutdownBeforeTCPListenDoesNotBind(t *testing.T) {
	s := &server{
		logger: logging.NewConsoleLogger(logging.LevelError),
		config: checkpointListenConfig{}, server: &http.Server{},
	}
	if err := s.server.Shutdown(context.Background()); err != nil {
		t.Fatal(err)
	}
	// The deliberately invalid address would fail if listen attempted to bind.
	// An already-shutdown http.Server instead returns ErrServerClosed, which
	// the application correctly treats as a clean stop without opening a port.
	if err := s.listen(); err != nil {
		t.Fatalf("shutdown-before-listen tried to open a listener: %v", err)
	}
}

func closedCheckpointChannel() <-chan struct{} {
	done := make(chan struct{})
	close(done)
	return done
}

func waitCheckpointEvent(t *testing.T, event <-chan struct{}) {
	t.Helper()
	select {
	case <-event:
	case <-time.After(50 * time.Millisecond):
		t.Fatal("shutdown did not reach the synchronized test boundary")
	}
}

func TestDrainCheckpointOrder(t *testing.T) {
	var mu sync.Mutex
	var events []string
	add := func(event string) { mu.Lock(); events = append(events, event); mu.Unlock() }
	cronDone := make(chan struct{})
	err := drainAndCheckpoint(context.Background(), shutdownSteps{
		stopScheduling: func() <-chan struct{} { add("stop scheduling"); return cronDone },
		shutdownHTTP: func(context.Context) error {
			add("HTTP drained")
			add("cron drained")
			close(cronDone)
			return nil
		},
		shutdownDependencies: func(context.Context) error { add("dependencies drained"); return nil },
		persist:              func() error { add("persist"); return nil },
		closeDatabase:        func() error { add("close DB"); return nil },
	})
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"stop scheduling", "HTTP drained", "cron drained", "dependencies drained", "persist", "close DB"}
	if !reflect.DeepEqual(events, want) {
		t.Fatalf("shutdown order = %v, want %v", events, want)
	}
}

func TestDrainCheckpointWaitsForCronAndDependencies(t *testing.T) {
	cronDone, httpDone, dependenciesStarted, dependenciesDone := make(chan struct{}), make(chan struct{}), make(chan struct{}), make(chan struct{})
	var cronRelease, dependencyRelease sync.Once
	releaseCron := func() { cronRelease.Do(func() { close(cronDone) }) }
	releaseDependencies := func() { dependencyRelease.Do(func() { close(dependenciesDone) }) }
	defer releaseCron()
	defer releaseDependencies()
	var persists, closes atomic.Int32
	result := make(chan error, 1)
	go func() {
		result <- drainAndCheckpoint(context.Background(), shutdownSteps{
			stopScheduling:       func() <-chan struct{} { return cronDone },
			shutdownHTTP:         func(context.Context) error { close(httpDone); return nil },
			shutdownDependencies: func(context.Context) error { close(dependenciesStarted); <-dependenciesDone; return nil },
			persist:              func() error { persists.Add(1); return nil },
			closeDatabase:        func() error { closes.Add(1); return nil },
		})
	}()
	waitCheckpointEvent(t, httpDone)
	select {
	case <-dependenciesStarted:
		t.Fatal("dependencies shut down while cron jobs were still writing")
	default:
	}
	releaseCron()
	waitCheckpointEvent(t, dependenciesStarted)
	if persists.Load() != 0 || closes.Load() != 0 {
		t.Fatal("checkpoint or DB close occurred while dependencies were writing")
	}
	releaseDependencies()
	select {
	case err := <-result:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(50 * time.Millisecond):
		t.Fatal("shutdown did not finish after all writers drained")
	}
	if persists.Load() != 1 || closes.Load() != 1 {
		t.Fatal("quiescent shutdown did not checkpoint and close exactly once")
	}
}

func TestDrainCheckpointFailuresNeverPersistOrCloseActiveDatabase(t *testing.T) {
	for _, scenario := range []string{"HTTP error", "cron timeout", "dependency error", "dependency timeout", "already expired"} {
		t.Run(scenario, func(t *testing.T) {
			var persists, closes atomic.Int32
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			cronDone := closedCheckpointChannel()
			httpShutdown := func(context.Context) error { return nil }
			depsShutdown := func(context.Context) error { return nil }
			var release chan struct{}
			var exited chan struct{}
			switch scenario {
			case "HTTP error":
				httpShutdown = func(context.Context) error { return errors.New("active HTTP handler") }
			case "cron timeout":
				cronDone = make(chan struct{})
				httpShutdown = func(context.Context) error { cancel(); return nil }
			case "dependency error":
				depsShutdown = func(context.Context) error { return errors.New("active dependency") }
			case "dependency timeout":
				release, exited = make(chan struct{}), make(chan struct{})
				depsShutdown = func(context.Context) error { defer close(exited); cancel(); <-release; return nil }
			case "already expired":
				cancel()
			}
			err := drainAndCheckpoint(ctx, shutdownSteps{
				stopScheduling: func() <-chan struct{} { return cronDone },
				shutdownHTTP:   httpShutdown, shutdownDependencies: depsShutdown,
				persist:       func() error { persists.Add(1); return nil },
				closeDatabase: func() error { closes.Add(1); return nil },
			})
			if release != nil {
				close(release)
				waitCheckpointEvent(t, exited)
			}
			if err == nil || persists.Load() != 0 || closes.Load() != 0 {
				t.Fatalf("non-quiescent shutdown: err=%v persist=%d close=%d", err, persists.Load(), closes.Load())
			}
		})
	}
}

func TestDrainCheckpointPersistenceFailureStillClosesQuiescentDatabase(t *testing.T) {
	for _, scenario := range []string{"persist", "database", "both"} {
		t.Run(scenario, func(t *testing.T) {
			persistFailure, dbFailure := errors.New("checkpoint write failed"), errors.New("DB close failed")
			var persists, closes int
			err := drainAndCheckpoint(context.Background(), shutdownSteps{
				stopScheduling:       func() <-chan struct{} { return closedCheckpointChannel() },
				shutdownHTTP:         func(context.Context) error { return nil },
				shutdownDependencies: func(context.Context) error { return nil },
				persist: func() error {
					persists++
					if scenario != "database" {
						return persistFailure
					}
					return nil
				},
				closeDatabase: func() error {
					closes++
					if scenario != "persist" {
						return dbFailure
					}
					return nil
				},
			})
			if persists != 1 || closes != 1 || err == nil {
				t.Fatalf("quiescent cleanup = persist %d close %d err %v", persists, closes, err)
			}
			if scenario != "database" && !errors.Is(err, persistFailure) {
				t.Fatal("lost checkpoint error")
			}
			if scenario != "persist" && !errors.Is(err, dbFailure) {
				t.Fatal("lost database error")
			}
		})
	}
}
