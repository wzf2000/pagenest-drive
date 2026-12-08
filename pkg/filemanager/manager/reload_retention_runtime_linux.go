//go:build linux && go1.24

package manager

import (
	"context"
	"errors"
	"io"
	"path/filepath"
	"reflect"
	"sync"
	"sync/atomic"
	"unicode/utf8"

	"github.com/cloudreve/Cloudreve/v4/application/dependency"
	"github.com/cloudreve/Cloudreve/v4/internal/reloadfence"
	"github.com/cloudreve/Cloudreve/v4/internal/reloadfingerprint"
	"github.com/cloudreve/Cloudreve/v4/internal/reloadflow"
	"github.com/cloudreve/Cloudreve/v4/internal/reloadlocalio"
	"github.com/cloudreve/Cloudreve/v4/internal/reloadobject"
	"github.com/cloudreve/Cloudreve/v4/internal/reloadretention"
	"github.com/cloudreve/Cloudreve/v4/inventory"
	"github.com/cloudreve/Cloudreve/v4/pkg/conf"
	"github.com/cloudreve/Cloudreve/v4/pkg/filemanager/driver/local"
	"github.com/cloudreve/Cloudreve/v4/pkg/filemanager/fs"
	"github.com/cloudreve/Cloudreve/v4/pkg/filemanager/fs/dbfs"
)

type retainedReloadSlot struct {
	turn chan struct{}
	refs int
}

type retainedReloadLeases struct {
	mu    sync.Mutex
	slots map[string]*retainedReloadSlot
}

type retainedLeaseKey struct{}

// Claims on different immutable locators do not serialize their file
// streams. Acquire before *any* DB/path operation that may take a write lock.
// The function is synchronous and its proof cannot escape the lease lifetime.
func (l *retainedReloadLeases) with(ctx context.Context, loc reloadobject.Locator,
	run func(context.Context, reloadobject.WriterProof) error) error {
	exact, err := reloadobject.ForSessionKey(loc.SessionKey)
	if l == nil || ctx == nil || err != nil || exact != loc || run == nil || ctx.Value(retainedLeaseKey{}) != nil ||
		ctx.Value(inventory.TxCtx{}) != nil {
		return uploadfence.ErrRefused
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	l.mu.Lock()
	if l.slots == nil {
		l.slots = make(map[string]*retainedReloadSlot)
	}
	slot := l.slots[loc.SessionKey]
	if slot == nil {
		slot = &retainedReloadSlot{turn: make(chan struct{}, 1)}
		slot.turn <- struct{}{}
		l.slots[loc.SessionKey] = slot
	}
	slot.refs++
	l.mu.Unlock()
	defer func() {
		l.mu.Lock()
		defer l.mu.Unlock()
		slot.refs--
		if slot.refs == 0 {
			delete(l.slots, loc.SessionKey)
		}
	}()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-slot.turn:
	}
	defer func() { slot.turn <- struct{}{} }()
	if err := ctx.Err(); err != nil {
		return err
	}
	active := new(atomic.Bool)
	active.Store(true)
	defer active.Store(false)
	held := context.WithValue(ctx, retainedLeaseKey{}, active)
	return run(held, func(check context.Context, candidate reloadobject.Locator) error {
		if check == nil || check.Err() != nil || !active.Load() || check.Value(retainedLeaseKey{}) != active || candidate != loc {
			return reloadobject.ErrWriterExclusion
		}
		return nil
	})
}

type retainedReloadRuntime struct {
	deployment     dependency.Dep
	path           string
	storage        *reloadobject.StorageRoot
	read           *ReloadCommittedReadAuthority
	leases         *retainedReloadLeases
	closed         atomic.Bool
	scheduleOpened atomic.Bool
}

func (r *ReloadRuntime) closeRetainedRuntime() error {
	if r == nil || r.root == nil {
		return nil
	}
	if r.retained == nil {
		return r.root.Close()
	}
	r.retained.closed.Store(true)
	return errors.Join(r.retained.read.Close(), r.retained.storage.Close(), r.root.Close())
}

// OpenRetainedReloadRuntime is an explicit composition seam for a dedicated
// master with previously pinned directory identities and an installed
// ordinary writer guard. It is NOT called by the stock router or startup.
// A release must also compose the protected physical worker, startup and
// rollback interlocks, and validate every writer using the same domain.
func OpenRetainedReloadRuntime(ctx context.Context, dep dependency.Dep, storagePath string,
	expected reloadobject.StorageIdentity) (*ReloadRuntime, error) {
	if ctx == nil || ctx.Err() != nil || ctx.Value(inventory.TxCtx{}) != nil || dep == nil ||
		expected.Device == 0 || expected.RootInode == 0 || expected.NamespaceInode == 0 ||
		!local.ReloadLocalIsolationConfirmsIdentity(storagePath, expected) || reloadReadAuthority.Load() != nil {
		return nil, uploadfence.ErrRefused
	}
	if db := dep.DBClient(); db == nil {
		return nil, uploadfence.ErrRefused
	} else if err := proveReloadCleanupRootPool(db); err != nil {
		return nil, err
	}
	r, err := OpenReloadRuntime(ctx, dep, storagePath)
	if err != nil {
		return nil, err
	}
	armed := false
	defer func() {
		if !armed {
			_ = r.Close()
		}
	}()
	var dialect reloadretention.Dialect
	switch dep.ConfigProvider().Database().Type {
	case "", conf.SQLiteDB, conf.SQLite3DB:
		dialect = reloadretention.SQLite
	case conf.MariaDB, conf.MySqlDB:
		dialect = reloadretention.MariaDB
	default:
		return nil, uploadfence.ErrSchemaDialect
	}
	if err := reloadretention.VerifySchema(ctx, r.db, dialect); err != nil {
		return nil, err
	}
	if err := reloadretention.VerifyOutboxSchema(ctx, r.db, dialect); err != nil {
		return nil, err
	}
	if err := reloadretention.VerifyCommittedOrphanSchema(ctx, r.db, dialect); err != nil {
		return nil, err
	}
	if dialect == reloadretention.MariaDB {
		// The source column is TEXT in Ent. The first 191 characters of the
		// additive MariaDB index must include the *whole* reserved locator,
		// not a shared directory prefix followed by a truncated digest.
		probe, err := reloadobject.ForSessionKey("aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa")
		if err != nil {
			return nil, err
		}
		source := filepath.Join(storagePath, filepath.FromSlash(probe.RelativeKey))
		if !utf8.ValidString(source) || utf8.RuneCountInString(source) > inventory.ReloadRetentionMariaSourcePrefixChars {
			return nil, uploadfence.ErrRefused
		}
	}
	if err := inventory.VerifyReloadRetentionReferenceIndexes(ctx, r.db, dialect); err != nil {
		return nil, err
	}
	// A pre-retention active/unknown upload cannot be reinterpreted as owned
	// storage. Refuse to arm this new runtime over any unmatched live fence.
	rows, err := r.db.QueryContext(ctx, `SELECT 1 FROM upload_reload_fence_v1 AS f
		WHERE f.fence_state NOT IN ('committed','canceled') AND NOT EXISTS
		(SELECT 1 FROM upload_reload_retention_v1 AS r WHERE r.session_key=f.session_key AND r.binding_key=f.binding_key) LIMIT 1`)
	if err != nil {
		return nil, err
	}
	legacy := rows.Next()
	if err := errors.Join(rows.Err(), rows.Close()); err != nil || legacy {
		return nil, errors.Join(uploadfence.ErrRefused, err)
	}
	storage, err := reloadobject.OpenStorageRoot(storagePath, expected)
	if err != nil {
		return nil, err
	}
	leases := &retainedReloadLeases{}
	read, err := NewReloadCommittedReadAuthority(r.db, storagePath, expected, func(ctx context.Context, loc reloadobject.Locator,
		run func(context.Context) error) error {
		return leases.with(ctx, loc, func(held context.Context, _ reloadobject.WriterProof) error { return run(held) })
	})
	if err != nil {
		_ = storage.Close()
		return nil, err
	}
	if err := InstallReloadCommittedReadAuthority(read); err != nil {
		_ = read.Close()
		_ = storage.Close()
		return nil, err
	}
	r.retained = &retainedReloadRuntime{deployment: dep, path: storagePath, storage: storage, read: read, leases: leases}
	armed = true
	return r, nil
}

// RetainedRouterReady is a lightweight liveness guard for the retained
// handlers. Descriptor and business authority are still checked by the
// operation, so this does not authorize a path or replace any I/O proof.
func (r *ReloadRuntime) RetainedRouterReady() bool {
	return r != nil && r.retained != nil && !r.retained.closed.Load() &&
		reloadReadAuthority.Load() == r.retained.read && local.ReloadLocalIsolationOwnsRoot(r.retained.path)
}

// VerifyRetainedRouterDependency is checked once before assembling a
// privately enabled router. Matching the SQL connection alone is not
// enough: the startup dependency owns the matching auth, caches and locks.
func (r *ReloadRuntime) VerifyRetainedRouterDependency(dep dependency.Dep) error {
	if dep == nil || !reflect.TypeOf(dep).Comparable() || !r.RetainedRouterReady() ||
		r.retained.deployment != dep || dep.DBClient() != r.db ||
		!local.ReloadLocalIsolationConfirmsIdentity(r.retained.path, r.retained.storage.Identity()) {
		return uploadfence.ErrRefused
	}
	return nil
}

// OpenRetentionWorker uses exactly the active upload/read locator domain so
// cleanup cannot race another retained file operation on that locator. The
// launcher still owns bounded scheduling and graceful stop of the worker.
func (r *ReloadRuntime) OpenRetentionWorker(dep dependency.Dep) (*ReloadRetentionWorker, error) {
	if r == nil || r.retained == nil || r.retained.closed.Load() || dep == nil || dep.DBClient() != r.db {
		return nil, uploadfence.ErrRefused
	}
	state := r.retained
	identity := state.storage.Identity()
	if !local.ReloadLocalIsolationConfirmsIdentity(state.path, identity) {
		return nil, uploadfence.ErrRefused
	}
	worker, err := NewReloadRetentionWorker(r.db, dep.FileClient(), state.path, identity, state.leases.with)
	if err != nil {
		return nil, err
	}
	ordinaryActive := worker.active
	worker.active = func() bool { return !state.closed.Load() && ordinaryActive() }
	return worker, nil
}

func (r *ReloadRuntime) withRetainedSession(ctx context.Context, session *fs.UploadSession, binding uploadflow.Session,
	run func(context.Context, reloadobject.Locator, reloadobject.WriterProof) error) error {
	if r == nil || r.retained == nil || r.retained.closed.Load() || session == nil || session.Props == nil || run == nil ||
		!local.ReloadLocalIsolationOwnsRoot(r.retained.path) {
		return uploadfence.ErrRefused
	}
	b := binding.Binding
	loc, err := reloadobject.ForSession(b.SessionID)
	if err != nil || session.Props.UploadSessionID != b.SessionID ||
		session.Props.SavePath != filepath.Join(r.retained.path, filepath.FromSlash(loc.RelativeKey)) {
		return uploadfence.ErrRefused
	}
	return r.retained.leases.with(ctx, loc, func(held context.Context, check reloadobject.WriterProof) error {
		identity, err := b.IdentityHash()
		if err != nil {
			return err
		}
		want := reloadretention.Registration{SessionKey: loc.SessionKey, BindingKey: identity, LocatorKey: loc.KeySHA256,
			OwnerID: b.OwnerID, FileID: b.FileID, EntityID: b.EntityID, PolicyID: b.PolicyID,
			ExpiresUnix: b.ExpiresUnix, TotalBytes: b.TotalBytes, ChunkBytes: b.ChunkBytes}
		reg, err := reloadretention.LookupRegistrationByEntity(held, r.db, b.EntityID)
		if err != nil || reg != want {
			return uploadfence.ErrRefused
		}
		return run(held, loc, check)
	})
}

func (r *ReloadRuntime) retainedWrite(ctx context.Context, m *manager, f *dbfs.DBFS, session *fs.UploadSession,
	binding uploadflow.Session, generation string, index, length int64, body io.Reader) (ack uploadflow.Receipt, err error) {
	err = r.withRetainedSession(ctx, session, binding, func(held context.Context, loc reloadobject.Locator, prove reloadobject.WriterProof) error {
		write := func(ctx context.Context, _, _ int64, data io.Reader) error {
			return f.WithReloadPath(ctx, session, func(a dbfs.ReloadUploadAuthority) error {
				if reloadFlowSession(a) != binding || a.Source != session.Props.SavePath {
					return uploadfence.ErrRefused
				}
				return r.retained.storage.WriteRetainedChunk(ctx, loc, localio.Chunk{Index: index,
					ChunkBytes: binding.Binding.ChunkBytes, TotalBytes: binding.Binding.TotalBytes, ContentLength: length}, data, prove)
			})
		}
		var err error
		ack, err = r.flow.Chunk(held, binding, generation, index, length, body, write, f.ReloadUploadCommit(session, binding))
		return err
	})
	if err != nil || ack.AcknowledgedBytes != binding.Binding.TotalBytes {
		return ack, err
	}
	// Release the locator before the upload-completion hook; later media
	// work may itself need a committed read lease.
	_ = m.kv.Delete(reloadKVPrefix, binding.Binding.SessionID)
	if driver, err := m.GetStorageDriver(ctx, session.Policy); err == nil {
		m.onNewEntityUploaded(ctx, session, driver)
	}
	return ack, nil
}

func (r *ReloadRuntime) retainedReopen(ctx context.Context, f *dbfs.DBFS, session *fs.UploadSession,
	binding uploadflow.Session, generation string, acknowledged int64, prefix string) (receipt uploadflow.ReopenReceipt, err error) {
	err = r.withRetainedSession(ctx, session, binding, func(held context.Context, loc reloadobject.Locator, prove reloadobject.WriterProof) error {
		verify := func(ctx context.Context, b uploadfence.Binding, count int64) (digest string, err error) {
			err = f.WithReloadPath(ctx, session, func(a dbfs.ReloadUploadAuthority) error {
				if reloadFlowSession(a) != binding || a.Binding != b || a.Source != session.Props.SavePath {
					return uploadfence.ErrRefused
				}
				var err error
				digest, err = r.retained.storage.WithRetainedPrefix(ctx, loc, count, func(reader io.ReaderAt) (string, error) {
					return reloadfingerprint.Prefix(ctx, reader, b.TotalBytes, count)
				}, prove)
				return err
			})
			return digest, err
		}
		var err error
		receipt, err = r.flow.Reopen(held, binding, generation, acknowledged, prefix, verify)
		return err
	})
	return receipt, err
}

func (r *ReloadRuntime) retainedCancel(ctx context.Context, m *manager, f *dbfs.DBFS, session *fs.UploadSession,
	binding uploadflow.Session, generation string, next int64) error {
	if err := r.withRetainedSession(ctx, session, binding, func(held context.Context, _ reloadobject.Locator, prove reloadobject.WriterProof) error {
		return r.flow.Cancel(held, binding, generation, next, f.ReloadRetainedUploadCancel(session, binding, generation, next,
			r.retained.path, r.retained.storage, prove))
	}); err != nil {
		return err
	}
	_ = m.kv.Delete(reloadKVPrefix, binding.Binding.SessionID)
	return nil
}
