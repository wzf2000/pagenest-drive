//go:build linux && go1.24

package manager

import (
	"context"
	"io"
	"os"
	"path/filepath"
	"time"

	"github.com/wzf2000/pagenest-drive/application/constants"
	"github.com/wzf2000/pagenest-drive/application/dependency"
	"github.com/wzf2000/pagenest-drive/ent"
	"github.com/wzf2000/pagenest-drive/internal/reloadfence"
	"github.com/wzf2000/pagenest-drive/internal/reloadfingerprint"
	"github.com/wzf2000/pagenest-drive/internal/reloadflow"
	"github.com/wzf2000/pagenest-drive/internal/reloadlocalio"
	"github.com/wzf2000/pagenest-drive/inventory"
	"github.com/wzf2000/pagenest-drive/pkg/conf"
	"github.com/wzf2000/pagenest-drive/pkg/filemanager/fs"
	"github.com/wzf2000/pagenest-drive/pkg/filemanager/fs/dbfs"
	"github.com/wzf2000/pagenest-drive/pkg/util"
	"github.com/samber/lo"
)

const reloadKVPrefix = "ext_upload_reload_v2_"

// ReloadRuntime is separate from the legacy upload implementation. The
// master instantiates it only on explicit opt-in, after an operator provisions
// the journal. It owns a server-configured local root, never a client path.
type ReloadRuntime struct {
	db   *ent.Client
	root *os.Root
	flow *uploadflow.Flow
	retained *retainedReloadRuntime
}

func OpenReloadRuntime(ctx context.Context, dep dependency.Dep, storageRoot string) (*ReloadRuntime, error) {
	if dep == nil || dep.ConfigProvider().System().Mode != conf.MasterMode || !filepath.IsAbs(storageRoot) ||
		filepath.Clean(storageRoot) != storageRoot || storageRoot == string(filepath.Separator) {
		return nil, uploadfence.ErrRefused
	}
	var dialect uploadfence.SchemaDialect
	switch dep.ConfigProvider().Database().Type {
	case "", conf.SQLiteDB, conf.SQLite3DB:
		dialect = uploadfence.SchemaSQLite
	case conf.MariaDB, conf.MySqlDB:
		dialect = uploadfence.SchemaMariaDB
	default:
		return nil, uploadfence.ErrSchemaDialect
	}
	db := dep.DBClient()
	if err := uploadfence.VerifySchemaAtStartup(ctx, db, dialect, true); err != nil {
		return nil, err
	}
	real, err := filepath.EvalSymlinks(storageRoot)
	if err != nil || real != storageRoot {
		return nil, uploadfence.ErrRefused
	}
	root, err := os.OpenRoot(storageRoot)
	if err != nil {
		return nil, err
	}
	return &ReloadRuntime{db: db, root: root, flow: uploadflow.New(uploadfence.New(db))}, nil
}

func (r *ReloadRuntime) Close() error { return r.closeRetainedRuntime() }

func (r *ReloadRuntime) relative(source string) (string, error) {
	name := filepath.FromSlash(source)
	if name == "" || filepath.Clean(name) != name {
		return "", uploadfence.ErrRefused
	}
	abs, err := filepath.Abs(util.RelativePath(name))
	if err != nil {
		return "", err
	}
	leaf, err := filepath.Rel(r.root.Name(), abs)
	if err != nil || !filepath.IsLocal(leaf) || leaf == "." || filepath.Clean(leaf) != leaf {
		return "", uploadfence.ErrRefused
	}
	return leaf, nil
}

func (r *ReloadRuntime) managers(ctx context.Context, dep dependency.Dep, user *ent.User) (*manager, *dbfs.DBFS, error) {
	if r == nil || ctx == nil || dep == nil || user == nil || user.ID <= 0 || dep.DBClient() != r.db {
		return nil, nil, uploadfence.ErrRefused
	}
	if actor := inventory.UserFromContext(ctx); actor == nil || actor.ID != user.ID || inventory.IsAnonymousUser(actor) {
		return nil, nil, uploadfence.ErrRefused
	}
	m := NewFileManager(dep, user).(*manager)
	f, ok := m.fs.(*dbfs.DBFS)
	if !ok || m.stateless {
		m.Recycle()
		return nil, nil, uploadfence.ErrRefused
	}
	return m, f, nil
}

func reloadFlowSession(a dbfs.ReloadUploadAuthority) uploadflow.Session {
	return uploadflow.Session{Owner: a.OwnerHash, Binding: a.Binding}
}

func (r *ReloadRuntime) EligibleChunkBytes(ctx context.Context, dep dependency.Dep, user *ent.User, policy int) (int64, error) {
	m, f, err := r.managers(ctx, dep, user)
	if err != nil {
		return 0, err
	}
	defer m.Recycle()
	return f.ReloadEligibleChunkBytes(ctx, policy)
}

// Begin creates a fresh owned placeholder/journal together. The v2 flow
// deliberately never calls the legacy local driver's Token (which truncates
// and can preallocate). No credential escapes until the v2 cache is ready.
func (r *ReloadRuntime) Begin(ctx context.Context, dep dependency.Dep, user *ent.User, input *fs.UploadRequest) (uploadflow.Receipt, error) {
	m, f, err := r.managers(ctx, dep, user)
	if err != nil {
		return uploadflow.Receipt{}, err
	}
	defer m.Recycle()
	if input == nil || input.Props == nil || input.Props.Uri == nil || input.Props.Uri.U == nil ||
		input.Props.Uri.FileSystem() != constants.FileSystemMy || input.ImportFrom != nil || input.File != nil ||
		input.Mode != fs.ModeNone || input.Offset != 0 || input.Props.EntityType != nil ||
		input.Props.Size <= 0 || input.Props.PreferredStoragePolicy <= 0 || input.Props.SavePath != "" || input.Props.PreviousVersion != "" {
		return uploadflow.Receipt{}, uploadfence.ErrRefused
	}
	if err := m.validateMetadata(ctx, lo.MapToSlice(input.Props.Metadata, func(key, value string) fs.MetadataPatch {
		return fs.MetadataPatch{Key: key, Value: value}
	})...); err != nil {
		return uploadflow.Receipt{}, err
	}
	id, err := uploadfence.NewSessionID()
	if err != nil {
		return uploadflow.Receipt{}, err
	}
	request := *input
	request.Props = input.Props.Copy()
	request.Props.UploadSessionID = id
	request.Props.ExpireAt = time.Now().Add(m.settings.UploadSessionTTL(ctx))
	var receipt uploadflow.Receipt
	registration := func(ctx context.Context, provisional *fs.UploadSession, tx *inventory.Tx) error {
		if provisional == nil || provisional.Policy == nil || provisional.Policy.ID != request.Props.PreferredStoragePolicy {
			return uploadfence.ErrRefused
		}
		authority, err := f.ResolveReloadUploadAuthorityInTx(ctx, provisional)
		if err != nil {
			return err
		}
		if _, err := r.relative(authority.Source); err != nil {
			return err
		}
		receipt, err = r.flow.RegisterIn(ctx, reloadFlowSession(authority), tx)
		return err
	}
	var session *fs.UploadSession
	if r.retained != nil {
		if r.retained.closed.Load() {
			return uploadflow.Receipt{}, uploadfence.ErrRefused
		}
		session, err = f.PrepareRetainedReload(ctx, &request, r.retained.path, registration)
	} else {
		session, err = f.PrepareUpload(dbfs.WithReloadRegistration(ctx, registration), &request)
	}
	if err != nil {
		return uploadflow.Receipt{}, err
	}
	if session.LockToken == "" || receipt.SessionID != id || receipt.Generation == "" {
		return uploadflow.Receipt{}, uploadfence.ErrRefused
	}
	ttl := max(1, int(time.Until(request.Props.ExpireAt).Seconds()))
	if err := m.kv.Set(reloadKVPrefix+id, *session, ttl); err != nil {
		// The commit or cache publication may already exist. Do not invoke
		// legacy cleanup or return enough for a client to resume it blindly.
		return uploadflow.Receipt{}, err
	}
	return receipt, nil
}

func resolveReloadSession(ctx context.Context, m *manager, f *dbfs.DBFS, id string) (*fs.UploadSession, uploadflow.Session, error) {
	if uploadfence.ClassifySessionID(id) != uploadfence.SessionNamespaceV2 {
		return nil, uploadflow.Session{}, uploadfence.ErrRefused
	}
	entry, found := m.kv.Get(reloadKVPrefix + id)
	session, ok := entry.(fs.UploadSession)
	if !found || !ok || session.Props == nil || session.Props.UploadSessionID != id || session.UID != m.user.ID || session.LockToken == "" {
		return nil, uploadflow.Session{}, uploadfence.ErrRefused
	}
	authority, err := f.ResolveReloadUploadAuthority(ctx, &session)
	if err != nil {
		return nil, uploadflow.Session{}, err
	}
	return &session, reloadFlowSession(authority), nil
}

func (r *ReloadRuntime) Write(ctx context.Context, dep dependency.Dep, user *ent.User, id, generation string, index, length int64, body io.Reader) (uploadflow.Receipt, error) {
	m, f, err := r.managers(ctx, dep, user)
	if err != nil {
		return uploadflow.Receipt{}, err
	}
	defer m.Recycle()
	session, resolved, err := resolveReloadSession(ctx, m, f, id)
	if err != nil {
		return uploadflow.Receipt{}, err
	}
	if r.retained != nil {
		return r.retainedWrite(ctx, m, f, session, resolved, generation, index, length, body)
	}
	write := func(ctx context.Context, _, _ int64, body io.Reader) error {
		return f.WithReloadPath(ctx, session, func(authority dbfs.ReloadUploadAuthority) error {
			if reloadFlowSession(authority) != resolved {
				return uploadfence.ErrRefused
			}
			path, err := r.relative(authority.Source)
			if err != nil {
				return err
			}
			if index == 0 {
				if err := localio.EnsureParent(ctx, r.root, path); err != nil {
					return err
				}
			}
			return localio.WriteChunk(ctx, r.root, path, localio.Chunk{
				Index: index, ChunkBytes: resolved.Binding.ChunkBytes, TotalBytes: resolved.Binding.TotalBytes, ContentLength: length,
			}, body)
		})
	}
	ack, err := r.flow.Chunk(ctx, resolved, generation, index, length, body, write, f.ReloadUploadCommit(session, resolved))
	if err != nil || ack.AcknowledgedBytes != resolved.Binding.TotalBytes {
		return ack, err
	}
	_ = m.kv.Delete(reloadKVPrefix, id)
	if driver, err := m.GetStorageDriver(ctx, session.Policy); err == nil {
		m.onNewEntityUploaded(ctx, session, driver)
	}
	return ack, nil
}

func (r *ReloadRuntime) Reopen(ctx context.Context, dep dependency.Dep, user *ent.User, id, generation string, acknowledged int64, prefix string) (uploadflow.ReopenReceipt, error) {
	m, f, err := r.managers(ctx, dep, user)
	if err != nil {
		return uploadflow.ReopenReceipt{}, err
	}
	defer m.Recycle()
	session, resolved, err := resolveReloadSession(ctx, m, f, id)
	if err != nil {
		return uploadflow.ReopenReceipt{}, err
	}
	if r.retained != nil {
		return r.retainedReopen(ctx, f, session, resolved, generation, acknowledged, prefix)
	}
	verify := func(ctx context.Context, binding uploadfence.Binding, acknowledged int64) (string, error) {
		var observed string
		err := f.WithReloadPath(ctx, session, func(authority dbfs.ReloadUploadAuthority) error {
			if reloadFlowSession(authority) != resolved || authority.Binding != binding {
				return uploadfence.ErrRefused
			}
			path, err := r.relative(authority.Source)
			if err != nil {
				return err
			}
			observed, err = localio.WithPrefix(ctx, r.root, path, acknowledged, func(reader io.ReaderAt) (string, error) {
				return reloadfingerprint.Prefix(ctx, reader, binding.TotalBytes, acknowledged)
			})
			return err
		})
		return observed, err
	}
	return r.flow.Reopen(ctx, resolved, generation, acknowledged, prefix, verify)
}

func (r *ReloadRuntime) Cancel(ctx context.Context, dep dependency.Dep, user *ent.User, id, generation string, next int64) error {
	m, f, err := r.managers(ctx, dep, user)
	if err != nil {
		return err
	}
	defer m.Recycle()
	session, resolved, err := resolveReloadSession(ctx, m, f, id)
	if err != nil {
		return err
	}
	if r.retained != nil {
		return r.retainedCancel(ctx, m, f, session, resolved, generation, next)
	}
	cancel := f.ReloadUploadCancel(session, resolved, func(ctx context.Context, stale []int) error {
		task, err := newExplicitEntityRecycleTask(ctx, stale)
		if err != nil {
			return err
		}
		return m.dep.EntityRecycleQueue(ctx).QueueTask(ctx, task)
	})
	if err := r.flow.Cancel(ctx, resolved, generation, next, cancel); err != nil {
		return err
	}
	_ = m.kv.Delete(reloadKVPrefix, id)
	return nil
}
