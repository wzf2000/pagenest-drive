package workflows

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/wzf2000/pagenest-drive/application/dependency"
	"github.com/wzf2000/pagenest-drive/ent"
	"github.com/wzf2000/pagenest-drive/ent/task"
	"github.com/wzf2000/pagenest-drive/inventory"
	"github.com/wzf2000/pagenest-drive/inventory/types"
	"github.com/wzf2000/pagenest-drive/pkg/filemanager/driver"
	"github.com/wzf2000/pagenest-drive/pkg/filemanager/fs"
	"github.com/wzf2000/pagenest-drive/pkg/filemanager/manager"
	"github.com/wzf2000/pagenest-drive/pkg/hashid"
	"github.com/wzf2000/pagenest-drive/pkg/logging"
	"github.com/wzf2000/pagenest-drive/pkg/queue"
)

type (
	ImportTask struct {
		*queue.DBTask

		l        logging.Logger
		state    *ImportTaskState
		progress queue.Progresses
	}
	ImportTaskState struct {
		PolicyID         int             `json:"policy_id"`
		Src              string          `json:"src"`
		Recursive        bool            `json:"is_recursive"`
		Dst              string          `json:"dst"`
		Phase            ImportTaskPhase `json:"phase"`
		Failed           int             `json:"failed,omitempty"`
		ExtractMediaMeta bool            `json:"extract_media_meta"`
		ScopedSource     bool            `json:"ext_scoped_source,omitempty"`
		PreserveSource   bool            `json:"ext_preserve_source,omitempty"`
		Cursor           string          `json:"ext_cursor,omitempty"`
		PrefixSHA256     string          `json:"ext_prefix_sha256,omitempty"`
		Processed        int64           `json:"ext_processed,omitempty"`
	}
	ImportTaskPhase  string
	ImportTaskOption func(*ImportTaskState)
	importTaskRunner interface {
		Create(context.Context, *fs.URI, types.FileType, ...fs.Option) (fs.File, error)
		ImportPhysical(context.Context, *fs.URI, int, fs.PhysicalObject, bool) error
	}
	importTaskWalker interface {
		WalkPhysical(context.Context, string, int, bool, driver.ListProgressFunc, func(fs.PhysicalObject) error) error
	}
)

const (
	ProgressTypeImported     = "imported"
	ProgressTypeIndexed      = "indexed"
	importCheckpointInterval = 32
)

func WithImportMediaMetadata(enabled bool) ImportTaskOption {
	return func(state *ImportTaskState) { state.ExtractMediaMeta = enabled }
}

func WithImportSafety(scoped, preserve bool) ImportTaskOption {
	return func(state *ImportTaskState) {
		state.ScopedSource, state.PreserveSource = scoped, preserve || scoped
	}
}

func init() {
	queue.RegisterResumableTaskFactory(queue.ImportTaskType, NewImportTaskFromModel)
}

func NewImportTask(ctx context.Context, u *ent.User, src string, recursive bool, dst string, policyID int, opts ...ImportTaskOption) (queue.Task, error) {
	state := &ImportTaskState{
		Src:       src,
		Recursive: recursive,
		Dst:       dst,
		PolicyID:  policyID,
	}
	for _, opt := range opts {
		opt(state)
	}
	stateBytes, err := json.Marshal(state)
	if err != nil {
		return nil, fmt.Errorf("failed to marshal state: %w", err)
	}

	t := &ImportTask{
		DBTask: &queue.DBTask{
			Task: &ent.Task{
				Type:          queue.ImportTaskType,
				CorrelationID: logging.CorrelationID(ctx),
				PrivateState:  string(stateBytes),
				PublicState:   &types.TaskPublicState{},
			},
			DirectOwner: u,
		},
	}

	return t, nil
}

func (m *ImportTask) Lane() queue.Lane {
	return queue.LaneBackground
}

func NewImportTaskFromModel(task *ent.Task) queue.Task {
	return &ImportTask{
		DBTask: &queue.DBTask{
			Task: task,
		},
	}
}

func (m *ImportTask) Do(ctx context.Context) (task.Status, error) {
	if err := ctx.Err(); err != nil {
		return m.importContextResult(err)
	}
	dep := dependency.FromContext(ctx)
	m.l = dep.Logger()

	m.Lock()
	m.progress = make(queue.Progresses)
	m.Unlock()

	// unmarshal state
	state := &ImportTaskState{}
	if err := json.Unmarshal([]byte(m.State()), state); err != nil {
		return task.StatusError, fmt.Errorf("failed to unmarshal state: %w", err)
	}
	m.state = state
	if state.ScopedSource && !state.PreserveSource {
		return task.StatusError, fmt.Errorf("scoped import checkpoint lacks source preservation: %w", queue.CriticalErr)
	}

	owner := inventory.UserFromContext(ctx)
	if owner == nil {
		return task.StatusError, fmt.Errorf("import task owner unavailable: %w", queue.CriticalErr)
	}
	fm := manager.NewFileManager(dep, owner)
	defer fm.Recycle()
	if state.PreserveSource {
		ctx = context.WithValue(ctx, inventory.PreserveImportSource{}, true)
	}
	validator, ok := fm.(interface {
		ValidateImportSource(context.Context, string, int, bool) error
	})
	if !ok {
		return task.StatusError, fmt.Errorf("import validation extension unavailable: %w", queue.CriticalErr)
	}
	if err := validator.ValidateImportSource(ctx, state.Src, state.PolicyID, state.ScopedSource); err != nil {
		if ctx.Err() != nil {
			return m.importContextResult(ctx.Err())
		}
		if errors.Is(err, context.Canceled) {
			return m.importContextResult(err)
		}
		return task.StatusError, importSourceError(err)
	}
	walker, ok := fm.(importTaskWalker)
	if !ok {
		return task.StatusError, fmt.Errorf("import walker unavailable: %w", queue.CriticalErr)
	}
	next, err := m.processImport(ctx, fm, walker, func() error {
		encoded, err := m.encodeImportState()
		if err != nil || !m.Persisted() {
			return err
		}
		// Only checkpoint private data; scheduler status/retries remain owned
		// by the queue. Failed suffixes are revisited using source idempotence.
		return dep.TaskClient().GetClient().Task.UpdateOneID(m.ID()).SetPrivateState(encoded).Exec(ctx)
	})

	newStateStr, marshalErr := json.Marshal(m.state)
	if marshalErr != nil {
		return task.StatusError, fmt.Errorf("failed to marshal state: %w", marshalErr)
	}

	m.Lock()
	m.Task.PrivateState = string(newStateStr)
	m.Unlock()
	if errors.Is(err, context.Canceled) {
		return m.importContextResult(err)
	}
	return next, importSourceError(err)
}

func importSourceError(err error) error {
	if errors.Is(err, fs.ErrInvalidImportSource) {
		return fmt.Errorf("invalid import source: %w (%w)", err, queue.CriticalErr)
	}
	return err
}

func (m *ImportTask) importContextResult(err error) (task.Status, error) {
	if errors.Is(err, context.Canceled) {
		m.OnSuspend(time.Now().Unix())
		return task.StatusSuspending, nil
	}
	return task.StatusError, err
}

func (m *ImportTask) encodeImportState() (string, error) {
	encoded, err := json.Marshal(m.state)
	if err != nil {
		return "", fmt.Errorf("failed to marshal import checkpoint: %w", err)
	}
	m.Lock()
	m.Task.PrivateState = string(encoded)
	m.Unlock()
	return string(encoded), nil
}

func (m *ImportTask) processImport(ctx context.Context, fm importTaskRunner, walker importTaskWalker, checkpoint func() error) (task.Status, error) {
	if err := ctx.Err(); err != nil {
		return task.StatusError, err
	}
	state := m.state
	if state.ScopedSource && !state.PreserveSource {
		return task.StatusError, fmt.Errorf("scoped import checkpoint lacks source preservation: %w", queue.CriticalErr)
	}
	if (state.Cursor == "") != (state.PrefixSHA256 == "") || state.Processed < 0 || (state.Cursor == "") != (state.Processed == 0) {
		return task.StatusError, fmt.Errorf("invalid import checkpoint: %w", queue.CriticalErr)
	}
	if state.Cursor != "" {
		decoded, err := hex.DecodeString(state.PrefixSHA256)
		if err != nil || len(decoded) != sha256.Size {
			return task.StatusError, fmt.Errorf("invalid import checkpoint fingerprint: %w", queue.CriticalErr)
		}
	}
	dst, err := fs.NewUriFromString(state.Dst)
	if err != nil {
		return task.StatusError, fmt.Errorf("invalid import destination: %w", queue.CriticalErr)
	}
	state.Failed, state.Phase = 0, "importing"
	m.Lock()
	m.progress = queue.Progresses{ProgressTypeIndexed: {}, ProgressTypeImported: {Current: state.Processed, Total: state.Processed}}
	m.Unlock()
	digest := sha256.New()
	resuming, prefixHealthy := state.Cursor != "", true
	checkpointPending := 0
	enumerated := int64(0)
	err = walker.WalkPhysical(ctx, state.Src, state.PolicyID, state.Recursive, func(count int) {
		m.Lock()
		m.progress[ProgressTypeIndexed].Current += int64(count)
		if m.progress[ProgressTypeIndexed].Current > m.progress[ProgressTypeImported].Total {
			m.progress[ProgressTypeImported].Total = m.progress[ProgressTypeIndexed].Current
		}
		m.Unlock()
	}, func(object fs.PhysicalObject) error {
		if err := ctx.Err(); err != nil {
			return err
		}
		if err := fs.ValidatePhysicalRelativePath(object.RelativePath); err != nil {
			return fmt.Errorf("invalid import inventory: %w", err)
		}
		enumerated++
		// This is a metadata fingerprint, not a source-content hash or a
		// sandbox against concurrent local writers. Sources must be quiescent.
		fingerprint := object
		if fingerprint.IsDir {
			fingerprint.Size, fingerprint.LastModify = 0, time.Time{}
		}
		encoded, err := json.Marshal(fingerprint)
		if err != nil {
			return err
		}
		digest.Write(encoded)
		digest.Write([]byte{'\n'})
		if resuming {
			if object.RelativePath == state.Cursor {
				if enumerated != state.Processed || hex.EncodeToString(digest.Sum(nil)) != state.PrefixSHA256 {
					return fmt.Errorf("import source prefix changed: %w", queue.CriticalErr)
				}
				resuming = false
			}
			return nil
		}
		if object.IsDir {
			_, err = fm.Create(ctx, dst.Join(object.RelativePath), types.FileTypeFolder)
		} else {
			err = fm.ImportPhysical(ctx, dst, state.PolicyID, object, state.ExtractMediaMeta)
		}
		if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
			return err
		}
		m.Lock()
		m.progress[ProgressTypeImported].Current++
		if m.progress[ProgressTypeImported].Current > m.progress[ProgressTypeImported].Total {
			m.progress[ProgressTypeImported].Total = m.progress[ProgressTypeImported].Current
		}
		m.Unlock()
		if err != nil {
			state.Failed++
			if errors.Is(err, fs.ErrInvalidImportSource) {
				return err
			}
			prefixHealthy = false
			m.l.Warning("Failed to import object %s: %s", object.RelativePath, err)
		} else if prefixHealthy {
			// Freeze at the first failure, so retries revisit failures but
			// never re-import the already successful contiguous prefix.
			state.Cursor, state.PrefixSHA256 = object.RelativePath, hex.EncodeToString(digest.Sum(nil))
			state.Processed++
			checkpointPending++
			if checkpointPending == importCheckpointInterval {
				checkpointPending = 0
				if err := checkpoint(); err != nil {
					return fmt.Errorf("failed to persist import checkpoint: %w", err)
				}
			}
		}
		return nil
	})
	if err != nil {
		return task.StatusError, fmt.Errorf("failed to enumerate/import source: %w", err)
	}
	if resuming {
		return task.StatusError, fmt.Errorf("import cursor no longer exists: %w", queue.CriticalErr)
	}
	if state.Failed > 0 {
		return task.StatusError, fmt.Errorf("failed to import %d objects", state.Failed)
	}
	state.Phase = "completed"
	return task.StatusCompleted, nil
}

func (m *ImportTask) Progress(ctx context.Context) queue.Progresses {
	m.Lock()
	defer m.Unlock()
	copy := make(queue.Progresses, len(m.progress))
	for name, progress := range m.progress {
		value := *progress
		copy[name] = &value
	}
	return copy
}

func (m *ImportTask) Summarize(hasher hashid.Encoder) *queue.Summary {
	// Summaries read the encoded, mutex-protected checkpoint, not the
	// worker-owned mutable cursor structure.
	state := &ImportTaskState{}
	if err := json.Unmarshal([]byte(m.State()), state); err != nil {
		return nil
	}

	return &queue.Summary{
		Phase: string(state.Phase),
		Props: map[string]any{
			SummaryKeyDst:            state.Dst,
			SummaryKeySrcStr:         state.Src,
			SummaryKeyFailed:         state.Failed,
			SummaryKeySrcDstPolicyID: hashid.EncodePolicyID(hasher, state.PolicyID),
		},
	}
}
