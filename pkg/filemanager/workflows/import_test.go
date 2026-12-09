package workflows

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"testing"
	"time"

	"github.com/wzf2000/pagenest-drive/ent"
	"github.com/wzf2000/pagenest-drive/ent/task"
	"github.com/wzf2000/pagenest-drive/inventory/types"
	"github.com/wzf2000/pagenest-drive/pkg/filemanager/driver"
	"github.com/wzf2000/pagenest-drive/pkg/filemanager/fs"
	"github.com/wzf2000/pagenest-drive/pkg/logging"
	"github.com/wzf2000/pagenest-drive/pkg/queue"
)

type importFixture struct {
	objects []fs.PhysicalObject
	fail    map[string]bool
	failure error
	called  []string
	media   []bool
	after   func()
}

func (f *importFixture) Create(_ context.Context, uri *fs.URI, _ types.FileType, _ ...fs.Option) (fs.File, error) {
	f.called = append(f.called, uri.Name())
	return nil, nil
}
func (f *importFixture) ImportPhysical(_ context.Context, _ *fs.URI, _ int, obj fs.PhysicalObject, media bool) error {
	f.called, f.media = append(f.called, obj.RelativePath), append(f.media, media)
	if f.after != nil {
		f.after()
	}
	if f.fail[obj.RelativePath] {
		if f.failure != nil {
			return f.failure
		}
		return fmt.Errorf("test import failed")
	}
	return nil
}
func (f *importFixture) WalkPhysical(ctx context.Context, _ string, _ int, _ bool, progress driver.ListProgressFunc, visit func(fs.PhysicalObject) error) error {
	for _, obj := range f.objects {
		if err := ctx.Err(); err != nil {
			return err
		}
		progress(1)
		if err := visit(obj); err != nil {
			return err
		}
	}
	return nil
}
func importJob() *ImportTask {
	return &ImportTask{DBTask: &queue.DBTask{Task: &ent.Task{PublicState: &types.TaskPublicState{}}}, l: logging.NewConsoleLogger(logging.LevelError), state: &ImportTaskState{Dst: "cloudreve://my/import", PolicyID: 1, ExtractMediaMeta: true}}
}
func importObjects(n int) []fs.PhysicalObject {
	objects := make([]fs.PhysicalObject, n)
	for i := range objects {
		objects[i] = fs.PhysicalObject{Name: fmt.Sprintf("%03d.txt", i), RelativePath: fmt.Sprintf("%03d.txt", i), Source: fmt.Sprintf("/test/%03d.txt", i), Size: 1, LastModify: time.Unix(1234, 0)}
	}
	return objects
}

func TestEXTImportMediaOptionAndFailureStatus(t *testing.T) {
	taskModel, err := NewImportTask(context.Background(), &ent.User{ID: 5}, "source", true, "cloudreve://my/import", 1, WithImportMediaMetadata(true))
	if err != nil {
		t.Fatal(err)
	}
	state := ImportTaskState{}
	if err := json.Unmarshal([]byte(taskModel.State()), &state); err != nil || !state.ExtractMediaMeta {
		t.Fatalf("media option not persisted: %v", err)
	}
	safeModel, err := NewImportTask(context.Background(), &ent.User{ID: 5}, "source", true, "cloudreve://my/import", 1, WithImportSafety(true, false))
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal([]byte(safeModel.State()), &state); err != nil || !state.ScopedSource || !state.PreserveSource {
		t.Fatalf("scoped safety did not enforce preserved source: %v", err)
	}
	job := importJob()
	fixture := &importFixture{objects: importObjects(4), fail: map[string]bool{"001.txt": true, "003.txt": true}}
	status, err := job.processImport(context.Background(), fixture, fixture, func() error { return nil })
	if status != task.StatusError || err == nil || job.state.Failed != 2 {
		t.Fatalf("false success: status=%s failed=%d err=%v", status, job.state.Failed, err)
	}
	if job.state.Cursor != "000.txt" || job.state.Processed != 1 {
		t.Fatalf("cursor crossed failed item: %+v", job.state)
	}
	for _, media := range fixture.media {
		if !media {
			t.Fatal("extract_media_meta dropped")
		}
	}
	fixture.fail, fixture.called = nil, nil
	status, err = job.processImport(context.Background(), fixture, fixture, func() error { return nil })
	if err != nil || status != task.StatusCompleted || job.state.Failed != 0 {
		t.Fatalf("retry failed: %s %v", status, err)
	}
	if !reflect.DeepEqual(fixture.called, []string{"001.txt", "002.txt", "003.txt"}) {
		t.Fatalf("successful prefix imported again: %v", fixture.called)
	}
}

func TestEXTImportCheckpointBoundedResumeAndSourceChange(t *testing.T) {
	job, fixture := importJob(), &importFixture{objects: importObjects(70)}
	checkpoints := 0
	status, err := job.processImport(context.Background(), fixture, fixture, func() error { checkpoints++; _, err := job.encodeImportState(); return err })
	if err != nil || status != task.StatusCompleted || checkpoints != 2 || job.state.Processed != 70 {
		t.Fatalf("status=%s checkpoints=%d err=%v", status, checkpoints, err)
	}
	fixture.called = nil
	if _, err := job.processImport(context.Background(), fixture, fixture, func() error { return nil }); err != nil || len(fixture.called) != 0 {
		t.Fatalf("full prefix imported again: %v %v", fixture.called, err)
	}
	fixture.objects[0].Size = 2
	if status, err := job.processImport(context.Background(), fixture, fixture, func() error { return nil }); err == nil || status != task.StatusError || !errors.Is(err, queue.CriticalErr) {
		t.Fatalf("changed prefix accepted: %s %v", status, err)
	}
}

func TestEXTImportCheckpointFailureAndMissingCursor(t *testing.T) {
	job, fixture := importJob(), &importFixture{objects: importObjects(40)}
	checkpointErr := errors.New("checkpoint unavailable")
	if status, err := job.processImport(context.Background(), fixture, fixture, func() error { return checkpointErr }); status != task.StatusError || !errors.Is(err, checkpointErr) || len(fixture.called) != 32 {
		t.Fatalf("checkpoint failure not stopped: %s %v calls=%d", status, err, len(fixture.called))
	}
	fixture.objects, fixture.called = fixture.objects[:2], nil
	if status, err := job.processImport(context.Background(), fixture, fixture, func() error { return nil }); status != task.StatusError || err == nil || len(fixture.called) != 0 {
		t.Fatalf("missing cursor silently passed: %s %v", status, err)
	}
}

func TestEXTImportCancellationUnsafePathsAndProgressCopies(t *testing.T) {
	job, fixture := importJob(), &importFixture{objects: importObjects(3)}
	ctx, cancel := context.WithCancel(context.Background())
	fixture.after = cancel
	if status, err := job.processImport(ctx, fixture, fixture, func() error { return nil }); status != task.StatusError || !errors.Is(err, context.Canceled) || len(fixture.called) != 1 {
		t.Fatalf("cancellation ignored: %s %v", status, err)
	}
	copy := job.Progress(context.Background())
	copy[ProgressTypeImported].Current = 999
	if job.Progress(context.Background())[ProgressTypeImported].Current == 999 {
		t.Fatal("progress exposes mutable worker fields")
	}
	job, fixture = importJob(), &importFixture{objects: []fs.PhysicalObject{{RelativePath: "../outside"}}}
	if status, err := job.processImport(context.Background(), fixture, fixture, func() error { return nil }); status != task.StatusError || err == nil || len(fixture.called) != 0 {
		t.Fatalf("unsafe object reached runner: %s %v", status, err)
	}
}

func TestEXTImportEarlyCancellationSuspendsButDeadlineFails(t *testing.T) {
	job := importJob()
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if status, err := job.Do(ctx); status != task.StatusSuspending || err != nil || job.ResumeTime() <= 0 {
		t.Fatalf("early canceled import became critical failure: %s %v", status, err)
	}
	if status, err := job.importContextResult(context.DeadlineExceeded); status != task.StatusError || !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("execution deadline was swallowed: %s %v", status, err)
	}
	if err := importSourceError(fmt.Errorf("unsafe entry: %w", fs.ErrInvalidImportSource)); !errors.Is(err, queue.CriticalErr) || !errors.Is(err, fs.ErrInvalidImportSource) {
		t.Fatal("structural source failure remains retryable")
	}
	transient := errors.New("transient storage I/O")
	if err := importSourceError(transient); !errors.Is(err, transient) || errors.Is(err, queue.CriticalErr) {
		t.Fatal("ordinary I/O failure was marked non-retryable")
	}
	lateJob, lateFixture := importJob(), &importFixture{objects: importObjects(2), fail: map[string]bool{"000.txt": true}, failure: fmt.Errorf("late source violation: %w", fs.ErrInvalidImportSource)}
	if status, err := lateJob.processImport(context.Background(), lateFixture, lateFixture, func() error { return nil }); status != task.StatusError || !errors.Is(err, fs.ErrInvalidImportSource) || lateJob.state.Failed != 1 || len(lateFixture.called) != 1 {
		t.Fatalf("per-object structural error lost its non-retryable classification: %s %v", status, err)
	}
	job, fixture := importJob(), &importFixture{objects: importObjects(1)}
	job.state.ScopedSource, job.state.PreserveSource = true, false
	if status, err := job.processImport(context.Background(), fixture, fixture, func() error { return nil }); status != task.StatusError || !errors.Is(err, queue.CriticalErr) || len(fixture.called) != 0 {
		t.Fatalf("unsafe scoped checkpoint accepted: %s %v", status, err)
	}
}
