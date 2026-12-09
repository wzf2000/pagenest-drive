package local

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"

	"github.com/wzf2000/pagenest-drive/pkg/filemanager/driver"
	"github.com/wzf2000/pagenest-drive/pkg/filemanager/fs"
	"github.com/wzf2000/pagenest-drive/pkg/filemanager/uploadtrace"
	"github.com/wzf2000/pagenest-drive/pkg/util"
)

var ErrReloadLocalIsolation = errors.New("local source cannot be admitted by retained storage isolation")

// Keep platform-specific filesystem access behind a process-lifetime,
// atomically installed adapter. The zero value preserves the stock driver.
// Production cannot uninstall it while a registered object can still exist.
type reloadOrdinaryStorage struct {
	root        string
	anchor      func(string, uint64, uint64, uint64) bool
	write       func(context.Context, string, bool, bool, int64) (*os.File, error)
	read        func(context.Context, string) (*os.File, error)
	remove      func(context.Context, string) error
	stat        func(context.Context, string) (os.FileInfo, error)
	directory   func(context.Context, string) (*os.File, error)
	isReserved  func(error) bool
	retainedKey func(string) bool
}

type retainedLocalOpen struct {
	path string
	open func(context.Context) (*os.File, error)
}

var reloadOrdinary atomic.Pointer[reloadOrdinaryStorage]

func ReloadLocalIsolationActive() bool { return reloadOrdinary.Load() != nil }

// ReloadLocalIsolationOwnsRoot is a composition check, not permission to open
// arbitrary files under root. The descriptor adapter still owns every I/O.
func ReloadLocalIsolationOwnsRoot(root string) bool {
	gate := reloadOrdinary.Load()
	return gate != nil && root != "" && gate.root == root
}

// Paths are resolved using the same executable/working-directory policy as
// legacy local I/O. Refuse parent aliases *before* RelativePath can clean them;
// actual admission still comes from the descriptor gate, not this string.
func reloadAbsoluteSource(source string) (string, error) {
	if source == "" || strings.ContainsAny(source, "\\\x00") {
		return "", ErrReloadLocalIsolation
	}
	for _, part := range strings.Split(source, "/") {
		if part == ".." {
			return "", ErrReloadLocalIsolation
		}
	}
	return filepath.Abs(util.RelativePath(filepath.FromSlash(source)))
}

// WithReloadCommittedRead is used only by the normal entity authorization
// path after it has proved a live, indexed, committed retained object. It
// clones the driver for one exact canonical stored source; it never permits
// writing, exposing a raw local path, or opening any different source.
func (h *Driver) WithReloadCommittedRead(source string, open func(context.Context) (*os.File, error)) (*Driver, error) {
	gate := reloadOrdinary.Load()
	if h == nil || gate == nil || open == nil || !filepath.IsAbs(source) || filepath.Clean(source) != source || !gate.retainedKey(source) {
		return nil, ErrReloadLocalIsolation
	}
	copy := *h
	copy.reloadCommittedRead = &retainedLocalOpen{path: source, open: open}
	return &copy, nil
}

func (handler *Driver) Open(ctx context.Context, path string) (*os.File, error) {
	gate := reloadOrdinary.Load()
	if admitted := handler.reloadCommittedRead; admitted != nil {
		if gate == nil || path != admitted.path {
			return nil, ErrReloadLocalIsolation
		}
		return admitted.open(ctx)
	}
	if gate == nil {
		return handler.legacyOpen(ctx, path)
	}
	name, err := reloadAbsoluteSource(path)
	if err != nil {
		return nil, err
	}
	return gate.read(ctx, name)
}

func (handler *Driver) LocalPath(ctx context.Context, path string) string {
	if handler.reloadCommittedRead != nil || ReloadLocalIsolationActive() {
		// Do not let a subprocess reopen a path after descriptor admission.
		// The future activation gate requires the guarded media consumers to
		// use the stream/private temporary-file path instead.
		return ""
	}
	return handler.legacyLocalPath(ctx, path)
}

func (handler *Driver) Put(ctx context.Context, file *fs.UploadRequest) error {
	gate := reloadOrdinary.Load()
	if gate == nil {
		return handler.legacyPut(ctx, file)
	}
	if file == nil {
		return ErrReloadLocalIsolation
	}
	defer file.Close()
	if file.Props == nil || file.Offset < 0 {
		return ErrReloadLocalIsolation
	}
	name, err := reloadAbsoluteSource(file.Props.SavePath)
	if err != nil {
		return err
	}
	var trace *uploadtrace.Trace
	if uploadtrace.Enabled {
		trace = uploadtrace.FromContext(ctx)
		if trace != nil {
			trace.BeginOpen()
		}
	}
	overwrite := file.Mode&fs.ModeOverwrite == fs.ModeOverwrite
	out, err := gate.write(ctx, name, !overwrite, overwrite && file.Offset == 0, file.Offset)
	if err != nil {
		return err
	}
	if trace != nil {
		defer trace.Close(out)
	} else {
		defer out.Close()
	}
	if KeepSizeFirstChunkEnabled {
		st, err := out.Stat()
		if err != nil {
			return err
		}
		reserveFirstChunkKeepSize(ctx, handler.Policy, file, out, st)
	}
	if trace != nil {
		trace.EndOpen()
		_, err = trace.Copy(out, file)
	} else {
		_, err = io.Copy(out, file)
	}
	return err
}

func (handler *Driver) Token(ctx context.Context, session *fs.UploadSession, file *fs.UploadRequest) (*fs.UploadCredential, error) {
	gate := reloadOrdinary.Load()
	if gate == nil {
		return handler.legacyToken(ctx, session, file)
	}
	if session == nil || session.Props == nil || file == nil || handler.Policy == nil || handler.Policy.Settings == nil {
		return nil, ErrReloadLocalIsolation
	}
	name, err := reloadAbsoluteSource(session.Props.SavePath)
	if err != nil {
		return nil, err
	}
	f, err := gate.write(ctx, name, file.Mode&fs.ModeOverwrite != fs.ModeOverwrite, true, 0)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	if handler.Policy.Settings.PreAllocate {
		if err := Fallocate(f, 0, session.Props.Size); err != nil && handler.l != nil {
			handler.l.Warning("Failed to preallocate guarded local storage")
		}
	}
	return &fs.UploadCredential{SessionID: session.Props.UploadSessionID, ChunkSize: handler.Policy.Settings.ChunkSize}, nil
}

func (handler *Driver) Delete(ctx context.Context, files ...string) ([]string, error) {
	gate := reloadOrdinary.Load()
	if gate == nil {
		return handler.legacyDelete(ctx, files...)
	}
	var failure error
	failed := make([]string, 0)
	for _, file := range files {
		name, err := reloadAbsoluteSource(file)
		if err == nil {
			err = gate.remove(ctx, name)
		}
		if err != nil {
			failed = append(failed, file)
			failure = err
		}
	}
	return failed, failure
}

// GuardLocalImport is rechecked before creating the database entity, including
// for a source provided without listing. Recording an ordinary path never
// becomes a capability to follow aliases later: Open uses the same FD gate.
func GuardLocalImport(ctx context.Context, object fs.PhysicalObject) error {
	gate := reloadOrdinary.Load()
	if gate == nil {
		return nil
	}
	name, err := reloadAbsoluteSource(object.Source)
	if err != nil {
		return err
	}
	st, err := gate.stat(ctx, name)
	if err != nil {
		return err
	}
	if !st.Mode().IsRegular() || st.Size() != object.Size || !st.ModTime().Equal(object.LastModify) {
		return ErrReloadLocalIsolation
	}
	return nil
}

// GuardLocalTarget prevents publishing an ordinary database reservation in
// the reserved tree before Token/Put get the chance to refuse its bytes.
// Missing names are allowed only when the gate has validated their root and
// every existing ancestor. It does not create directories or open a writer.
func GuardLocalTarget(ctx context.Context, source string) error {
	gate := reloadOrdinary.Load()
	if gate == nil {
		return nil
	}
	name, err := reloadAbsoluteSource(source)
	if err != nil {
		return err
	}
	st, err := gate.stat(ctx, name)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	if !st.Mode().IsRegular() {
		return ErrReloadLocalIsolation
	}
	return nil
}

func (handler *Driver) WalkPhysical(ctx context.Context, source string, onProgress driver.ListProgressFunc,
	recursive bool, visit func(fs.PhysicalObject) error) error {
	gate := reloadOrdinary.Load()
	if gate == nil {
		return handler.legacyWalkPhysical(ctx, source, onProgress, recursive, visit)
	}
	root, err := reloadAbsoluteSource(source)
	if err != nil || ctx == nil || visit == nil {
		return ErrReloadLocalIsolation
	}
	var walk func(string, int) error
	walk = func(name string, depth int) error {
		if depth > 128 {
			return ErrReloadLocalIsolation
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		dir, err := gate.directory(ctx, name)
		if err != nil {
			return err
		}
		defer dir.Close()
		for {
			entries, readErr := dir.ReadDir(64)
			for _, e := range entries {
				child := filepath.Join(name, e.Name())
				st, err := gate.stat(ctx, child)
				if err != nil && gate.isReserved(err) {
					continue // hidden directory and all of its children
				}
				if err != nil {
					return err
				}
				rel, err := filepath.Rel(root, child)
				if err != nil || fs.ValidatePhysicalRelativePath(filepath.ToSlash(rel)) != nil {
					return ErrReloadLocalIsolation
				}
				if onProgress != nil {
					onProgress(1)
				}
				if err := visit(fs.PhysicalObject{Name: e.Name(), RelativePath: filepath.ToSlash(rel), Source: child, Size: st.Size(),
					LastModify: st.ModTime(), IsDir: st.IsDir()}); err != nil {
					return err
				}
				if st.IsDir() && recursive {
					if err := walk(child, depth+1); err != nil {
						return err
					}
				}
			}
			if readErr != nil {
				if errors.Is(readErr, io.EOF) {
					return nil
				}
				return fmt.Errorf("enumerate admitted local directory: %w", readErr)
			}
		}
	}
	return walk(root, 0)
}
