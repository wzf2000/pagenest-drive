package webdav

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"reflect"
	"testing"
	"time"

	"github.com/wzf2000/pagenest-drive/application/dependency"
	"github.com/wzf2000/pagenest-drive/ent"
	"github.com/wzf2000/pagenest-drive/inventory"
	"github.com/wzf2000/pagenest-drive/inventory/types"
	"github.com/wzf2000/pagenest-drive/pkg/filemanager/fs"
	"github.com/wzf2000/pagenest-drive/pkg/filemanager/fs/dbfs"
	"github.com/wzf2000/pagenest-drive/pkg/filemanager/lock"
	"github.com/wzf2000/pagenest-drive/pkg/filemanager/manager"
	"github.com/wzf2000/pagenest-drive/pkg/hashid"
	"github.com/wzf2000/pagenest-drive/pkg/logging"
	"github.com/gin-gonic/gin"
)

type davCopyTestDep struct {
	dependency.Dep
	hasher hashid.Encoder
}

func (d davCopyTestDep) HashIDEncoder() hashid.Encoder { return d.hasher }

type davCopyTestFile struct {
	fs.File
	uri    *fs.URI
	typeOf types.FileType
	data   []byte
}

func (f *davCopyTestFile) Uri(bool) *fs.URI     { return f.uri }
func (f *davCopyTestFile) Type() types.FileType { return f.typeOf }

type davCopyTestSession string

func (s davCopyTestSession) LastToken() string { return string(s) }

// The fake only implements persistence, not HTTP routing or locking. Tests run
// the actual DAV handler, its header parser and the actual in-memory lock system.
// DBFS transaction/rollback semantics are tested separately in that package.
type davCopyTestManager struct {
	manager.FileManager
	files                map[string]*davCopyTestFile
	ls                   lock.LockSystem
	copyCalls, moveCalls int
	lockPaths            []string
	lastOpts             dbfs.DAVCopyMoveOptions
	cleanupDeferred      bool
}

func (m *davCopyTestManager) SharedAddressTranslation(ctx context.Context, uri *fs.URI, _ ...fs.Option) (fs.File, *fs.URI, error) {
	if f := m.files[uri.String()]; f != nil {
		return f, uri, nil
	}
	for p := uri.DirUri(); ; p = p.DirUri() {
		if f := m.files[p.String()]; f != nil {
			return f, uri, &ent.NotFoundError{}
		}
		if p.IsSame(p.DirUri(), "") {
			break
		}
	}
	return nil, uri, &ent.NotFoundError{}
}

func (m *davCopyTestManager) Lock(ctx context.Context, duration time.Duration, _ *ent.User, zeroDepth bool, app lock.Application, uri *fs.URI, token string) (fs.LockSession, error) {
	m.lockPaths = append(m.lockPaths, uri.Path())
	tokens, err := m.ls.Create(time.Now(), lock.LockDetails{Ns: "test-dav", Root: uri.Path(), Duration: duration, ZeroDepth: zeroDepth, Token: token, Type: types.FileTypeFile, Owner: lock.Owner{Application: app}})
	if err != nil {
		return nil, fs.ErrLockConflict.WithError(err)
	}
	return davCopyTestSession(tokens[0]), nil
}

func (m *davCopyTestManager) Unlock(_ context.Context, tokens ...string) error {
	return m.ls.Unlock(time.Now(), tokens...)
}

func (m *davCopyTestManager) ConfirmLock(_ context.Context, _ fs.File, uri *fs.URI, tokens ...string) (func(), fs.LockSession, error) {
	release, token, err := m.ls.Confirm(time.Now(), lock.LockInfo{Ns: "test-dav", Root: uri.Path(), Token: tokens})
	if err != nil {
		return nil, nil, err
	}
	return release, davCopyTestSession(token), nil
}

func (m *davCopyTestManager) MoveOrCopy(ctx context.Context, src []*fs.URI, dst *fs.URI, copying bool) error {
	if copying {
		m.copyCalls++
	} else {
		m.moveCalls++
	}
	opts := dbfs.DAVCopyMoveOptionsFromContext(ctx)
	if opts == nil || ctx.Value(fs.LockSessionCtxKey{}) == nil {
		panic("DAV context/lock session was not retained")
	}
	m.lastOpts = *opts
	target := dst.Join(opts.DestinationName)
	existing := m.files[target.String()] != nil
	if existing && !opts.Overwrite {
		return dbfs.ErrDAVDestinationExists
	}
	source := m.files[src[0].String()]
	m.files[target.String()] = &davCopyTestFile{uri: target, typeOf: source.typeOf, data: bytes.Clone(source.data)}
	if !copying {
		delete(m.files, src[0].String())
	}
	opts.Replaced = existing
	opts.CleanupDeferred = m.cleanupDeferred
	return nil
}

func davCopyFixture(t *testing.T) (*ent.User, *davCopyTestManager, hashid.Encoder) {
	t.Helper()
	h, err := hashid.New("webdav-copy-tests")
	if err != nil {
		t.Fatal(err)
	}
	m := &davCopyTestManager{files: map[string]*davCopyTestFile{}, ls: lock.NewMemLS(h, logging.NewConsoleLogger(logging.LevelError))}
	add := func(path string, kind types.FileType, data string) {
		u, err := fs.NewUriFromString("cloudreve://my/scoped" + path)
		if err != nil {
			t.Fatal(err)
		}
		m.files[u.String()] = &davCopyTestFile{uri: u, typeOf: kind, data: []byte(data)}
	}
	add("", types.FileTypeFolder, "")
	add("/source.bin", types.FileTypeFile, "source integrity\x00\xff bytes")
	add("/destination", types.FileTypeFolder, "")
	u := &ent.User{ID: 42, Edges: ent.UserEdges{DavAccounts: []*ent.DavAccount{{URI: "cloudreve://my/scoped"}}}}
	return u, m, h
}

func davCopyRequest(t *testing.T, u *ent.User, m manager.FileManager, h hashid.Encoder, method, src, dst string, headers map[string]string) (int, error) {
	t.Helper()
	c, e := gin.CreateTestContext(httptest.NewRecorder())
	e.ContextWithFallback = true
	c.Request = httptest.NewRequest(method, "http://dav.test"+src, nil)
	if dst != "" {
		c.Request.Header.Set("Destination", dst)
	}
	for key, value := range headers {
		c.Request.Header.Set(key, value)
	}
	c.Request = c.Request.WithContext(context.WithValue(c.Request.Context(), dependency.DepCtx{}, davCopyTestDep{hasher: h}))
	return handleCopyMove(c, u, m)
}

func TestDAVCopyMoveDestinationAndSourceIntegrity(t *testing.T) {
	for _, tc := range []struct {
		name, method, dst                      string
		existing, overwrite, explicitOverwrite bool
		want                                   int
	}{
		{"copy_same_directory_new_name", "COPY", "/dav/copied.bin", false, true, false, 201},
		{"copy_cross_directory_same_name", "COPY", "/dav/destination/source.bin", false, true, false, 201},
		{"copy_cross_directory_new_name", "COPY", "/dav/destination/copied.bin", false, true, true, 201},
		{"copy_replace", "COPY", "/dav/copied.bin", true, true, true, 204},
		{"copy_no_overwrite", "COPY", "/dav/copied.bin", true, false, true, 412},
		{"move_new", "MOVE", "/dav/destination/moved.bin", false, true, false, 201},
		{"move_replace", "MOVE", "/dav/destination/moved.bin", true, true, true, 204},
		{"move_no_overwrite", "MOVE", "/dav/destination/moved.bin", true, false, true, 412},
	} {
		t.Run(tc.name, func(t *testing.T) {
			u, m, h := davCopyFixture(t)
			src := "cloudreve://my/scoped/source.bin"
			target := "cloudreve://my/scoped" + tc.dst[len("/dav"):]
			before := bytes.Clone(m.files[src].data)
			if tc.existing {
				d, _ := fs.NewUriFromString(target)
				m.files[target] = &davCopyTestFile{uri: d, typeOf: types.FileTypeFile, data: []byte("old target")}
			}
			headers := map[string]string{}
			if tc.explicitOverwrite {
				if tc.overwrite {
					headers["Overwrite"] = "T"
				} else {
					headers["Overwrite"] = "F"
				}
			}
			status, err := davCopyRequest(t, u, m, h, tc.method, "/dav/source.bin", tc.dst, headers)
			if status != tc.want || (status < 300 && err != nil) {
				t.Fatalf("status=%d err=%v", status, err)
			}
			if tc.want == 412 {
				if !bytes.Equal(m.files[src].data, before) || string(m.files[target].data) != "old target" {
					t.Fatal("failed precondition mutated files")
				}
				return
			}
			if !bytes.Equal(m.files[target].data, before) {
				t.Fatal("copy/move target integrity mismatch")
			}
			if tc.method == "COPY" {
				if m.files[src] == nil || !bytes.Equal(m.files[src].data, before) || m.moveCalls != 0 || m.copyCalls != 1 {
					t.Fatal("COPY altered source or fell through into MOVE")
				}
			} else if m.files[src] != nil || m.copyCalls != 0 || m.moveCalls != 1 {
				t.Fatal("MOVE did not move exactly once")
			}
			if m.lastOpts.DestinationName != m.files[target].uri.Name() {
				t.Fatal("requested destination name was not forwarded")
			}
		})
	}
}

type davCopyErrorManager struct {
	manager.FileManager
	err error
}

func (m davCopyErrorManager) MoveOrCopy(context.Context, []*fs.URI, *fs.URI, bool) error {
	return m.err
}

func TestDAVCopyClassifiesStaleEntityConflict(t *testing.T) {
	u, m, h := davCopyFixture(t)
	const destination = "/dav/destination/copied.bin"
	stale := fmt.Errorf("DAV copy transaction failed: %w",
		fs.ErrModified.WithError(inventory.ErrStaleEntityReference))
	status, err := davCopyRequest(t, u, davCopyErrorManager{FileManager: m, err: stale}, h,
		"COPY", "/dav/source.bin", destination, nil)
	if status != http.StatusConflict || !errors.Is(err, inventory.ErrStaleEntityReference) {
		t.Fatalf("stale source: status=%d, err=%v", status, err)
	}
	status, err = davCopyRequest(t, u, m, h, "COPY", "/dav/absent.bin", destination, nil)
	if status != http.StatusNotFound || !ent.IsNotFound(err) {
		t.Fatalf("absent source: status=%d, err=%v", status, err)
	}
}

func TestDAVCopyMoveRejectsInvalidHeadersWithoutMutation(t *testing.T) {
	for _, tc := range []struct {
		name, method, src, dst string
		headers                map[string]string
		want                   int
	}{
		{"missing_destination", "COPY", "/dav/source.bin", "", nil, 400},
		{"foreign_host", "COPY", "/dav/source.bin", "http://other.test/dav/copy.bin", nil, 502},
		{"bad_scheme", "COPY", "/dav/source.bin", "ftp://dav.test/dav/copy.bin", nil, 400},
		{"user_info", "COPY", "/dav/source.bin", "http://user@dav.test/dav/copy.bin", nil, 400},
		{"destination_query", "COPY", "/dav/source.bin", "/dav/copy.bin?a=b", nil, 400},
		{"destination_fragment", "COPY", "/dav/source.bin", "/dav/copy.bin#fragment", nil, 400},
		{"prefix_boundary", "COPY", "/dav/source.bin", "/davish/copy.bin", nil, 400},
		{"dot_escape", "COPY", "/dav/source.bin", "/dav/../copy.bin", nil, 400},
		{"encoded_dot_escape", "COPY", "/dav/source.bin", "/dav/%2e%2e/copy.bin", nil, 400},
		{"source_escape", "COPY", "/dav/../source.bin", "/dav/copy.bin", nil, 400},
		{"invalid_overwrite", "COPY", "/dav/source.bin", "/dav/copy.bin", map[string]string{"Overwrite": "false"}, 400},
		{"invalid_copy_depth", "COPY", "/dav/source.bin", "/dav/copy.bin", map[string]string{"Depth": "1"}, 400},
		{"invalid_move_depth", "MOVE", "/dav/source.bin", "/dav/copy.bin", map[string]string{"Depth": "0"}, 400},
		{"same_resource", "COPY", "/dav/source.bin", "/dav/source.bin", nil, 403},
		{"missing_parent", "COPY", "/dav/source.bin", "/dav/missing/copy.bin", nil, 409},
	} {
		t.Run(tc.name, func(t *testing.T) {
			u, m, h := davCopyFixture(t)
			status, _ := davCopyRequest(t, u, m, h, tc.method, tc.src, tc.dst, tc.headers)
			if status != tc.want || m.copyCalls+m.moveCalls != 0 || len(m.files) != 3 {
				t.Fatalf("status=%d want=%d operations=%d", status, tc.want, m.copyCalls+m.moveCalls)
			}
		})
	}
}

func TestDAVCopyDepthAndSourceLock(t *testing.T) {
	u, m, h := davCopyFixture(t)
	token, err := m.ls.Create(time.Now(), lock.LockDetails{Ns: "test-dav", Root: "/scoped/source.bin", Duration: time.Hour, ZeroDepth: true, Type: types.FileTypeFile})
	if err != nil {
		t.Fatal(err)
	}
	status, err := davCopyRequest(t, u, m, h, "COPY", "/dav/source.bin", "/dav/copied.bin", map[string]string{"Depth": "0"})
	if status != 201 || err != nil || m.lastOpts.Depth != 0 {
		t.Fatalf("COPY of locked source status=%d err=%v", status, err)
	}
	if !reflect.DeepEqual(m.lockPaths, []string{"/scoped/copied.bin"}) {
		t.Fatalf("COPY locked source: %v", m.lockPaths)
	}
	status, _ = davCopyRequest(t, u, m, h, "MOVE", "/dav/source.bin", "/dav/moved.bin", nil)
	if status != 423 || m.moveCalls != 0 {
		t.Fatalf("MOVE bypassed source lock: %d", status)
	}
	if err := m.ls.Unlock(time.Now(), token...); err != nil {
		t.Fatal(err)
	}
}

func TestDAVCopyRespectsDestinationLockAndIfHeader(t *testing.T) {
	u, m, h := davCopyFixture(t)
	tokens, err := m.ls.Create(time.Now(), lock.LockDetails{Ns: "test-dav", Root: "/scoped/copied.bin", Duration: time.Hour, ZeroDepth: true, Type: types.FileTypeFile})
	if err != nil {
		t.Fatal(err)
	}
	status, _ := davCopyRequest(t, u, m, h, "COPY", "/dav/source.bin", "/dav/copied.bin", nil)
	if status != 423 || m.copyCalls != 0 {
		t.Fatalf("COPY bypassed destination lock: %d", status)
	}
	status, _ = davCopyRequest(t, u, m, h, "COPY", "/dav/source.bin", "/dav/copied.bin", map[string]string{"If": "(<wrong-token>)"})
	if status != 412 || m.copyCalls != 0 {
		t.Fatalf("COPY accepted invalid If: %d", status)
	}
	status, err = davCopyRequest(t, u, m, h, "COPY", "/dav/source.bin", "/dav/copied.bin", map[string]string{"If": "(<" + tokens[0] + ">)"})
	if status != 201 || err != nil || m.copyCalls != 1 {
		t.Fatalf("COPY rejected valid destination lock: %d %v", status, err)
	}
	release, _, err := m.ls.Confirm(time.Now(), lock.LockInfo{Ns: "test-dav", Root: "/scoped/copied.bin", Token: tokens})
	if err != nil {
		t.Fatal("request removed caller-owned lock", err)
	}
	release()
}

func TestDAVMoveFailedDestinationConfirmationReleasesSource(t *testing.T) {
	u, m, h := davCopyFixture(t)
	tokens, err := m.ls.Create(time.Now(),
		lock.LockDetails{Ns: "test-dav", Root: "/scoped/source.bin", Duration: time.Hour, ZeroDepth: true, Type: types.FileTypeFile},
		lock.LockDetails{Ns: "test-dav", Root: "/scoped/moved.bin", Duration: time.Hour, ZeroDepth: true, Type: types.FileTypeFile})
	if err != nil {
		t.Fatal(err)
	}
	status, _ := davCopyRequest(t, u, m, h, "MOVE", "/dav/source.bin", "/dav/moved.bin", map[string]string{"If": "(<" + tokens[0] + ">)"})
	if status != 412 || m.moveCalls != 0 {
		t.Fatalf("invalid destination confirmation status=%d", status)
	}
	release, _, err := m.ls.Confirm(time.Now(), lock.LockInfo{Ns: "test-dav", Root: "/scoped/source.bin", Token: tokens[:1]})
	if err != nil {
		t.Fatal("failed request retained source confirmation", err)
	}
	release()
}

func TestDAVCopyMoveRejectsAmbiguousRepeatedHeaders(t *testing.T) {
	for _, key := range []string{"Destination", "Overwrite", "Depth"} {
		t.Run(key, func(t *testing.T) {
			u, m, h := davCopyFixture(t)
			c, engine := gin.CreateTestContext(httptest.NewRecorder())
			engine.ContextWithFallback = true
			c.Request = httptest.NewRequest("COPY", "http://dav.test/dav/source.bin", nil)
			c.Request.Header.Set("Destination", "/dav/copied.bin")
			if key == "Destination" {
				c.Request.Header.Add(key, "/dav/other.bin")
			} else if key == "Overwrite" {
				c.Request.Header.Add(key, "T")
				c.Request.Header.Add(key, "F")
			} else {
				c.Request.Header.Add(key, "0")
				c.Request.Header.Add(key, "infinity")
			}
			c.Request = c.Request.WithContext(context.WithValue(c.Request.Context(), dependency.DepCtx{}, davCopyTestDep{hasher: h}))
			status, _ := handleCopyMove(c, u, m)
			if status != 400 || m.copyCalls+m.moveCalls != 0 {
				t.Fatalf("ambiguous %s status=%d", key, status)
			}
		})
	}
}

func TestDAVCommittedCopyReportsDeferredCleanupWithoutFalseFailure(t *testing.T) {
	for _, tc := range []struct {
		name     string
		replaced bool
		deferred bool
		status   int
	}{
		{name: "created", deferred: true, status: 201},
		{name: "replaced", replaced: true, deferred: true, status: 204},
		{name: "cleanup queued normally", replaced: true, status: 204},
	} {
		t.Run(tc.name, func(t *testing.T) {
			u, m, h := davCopyFixture(t)
			m.cleanupDeferred = tc.deferred
			if tc.replaced {
				uri, _ := fs.NewUriFromString("cloudreve://my/scoped/copied.bin")
				m.files[uri.String()] = &davCopyTestFile{uri: uri, typeOf: types.FileTypeFile, data: []byte("old target")}
			}
			recorder := httptest.NewRecorder()
			c, engine := gin.CreateTestContext(recorder)
			engine.ContextWithFallback = true
			c.Request = httptest.NewRequest("COPY", "http://dav.test/dav/source.bin", nil)
			c.Request.Header.Set("Destination", "/dav/copied.bin")
			c.Request = c.Request.WithContext(context.WithValue(c.Request.Context(), dependency.DepCtx{}, davCopyTestDep{hasher: h}))
			status, err := handleCopyMove(c, u, m)
			if err != nil || status != tc.status || m.copyCalls != 1 || m.moveCalls != 0 {
				t.Fatalf("committed copy status=%d err=%v", status, err)
			}
			wantHeader := ""
			if tc.deferred {
				wantHeader = "true"
			}
			if got := recorder.Header().Get("X-EXT-Cleanup-Deferred"); got != wantHeader {
				t.Fatalf("cleanup warning header=%q want=%q", got, wantHeader)
			}
		})
	}
}
