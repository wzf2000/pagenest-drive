package middleware

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/cloudreve/Cloudreve/v4/application/dependency"
	"github.com/cloudreve/Cloudreve/v4/ent"
	"github.com/cloudreve/Cloudreve/v4/inventory"
	"github.com/cloudreve/Cloudreve/v4/inventory/types"
	"github.com/cloudreve/Cloudreve/v4/pkg/cache"
	"github.com/cloudreve/Cloudreve/v4/pkg/filemanager/manager"
	"github.com/cloudreve/Cloudreve/v4/pkg/hashid"
	"github.com/cloudreve/Cloudreve/v4/pkg/setting"
	"github.com/cloudreve/Cloudreve/v4/pkg/util"
	"github.com/cloudreve/Cloudreve/v4/pkg/wopi"
	"github.com/gin-gonic/gin"
)

// Only the methods exercised by the real middleware are overridden. Calls to
// any unexpected dependency fail instead of accidentally querying a real DB.
type wopiTokenTestDep struct {
	dependency.Dep
	store    cache.Driver
	users    *wopiTokenTestUsers
	settings *wopiTokenTestSettings
}

func (d *wopiTokenTestDep) KV() cache.Driver                 { return d.store }
func (d *wopiTokenTestDep) UserClient() inventory.UserClient { return d.users }
func (d *wopiTokenTestDep) SettingProvider() setting.Provider {
	return d.settings
}

type wopiTokenTestUsers struct {
	inventory.UserClient
	called []int
	err    error
}

func (u *wopiTokenTestUsers) GetLoginUserByID(_ context.Context, id int) (*ent.User, error) {
	u.called = append(u.called, id)
	if u.err != nil {
		return nil, u.err
	}
	return &ent.User{ID: id}, nil
}

type wopiTokenTestSettings struct {
	setting.Provider
	viewers []types.ViewerGroup
	called  int
}

func (s *wopiTokenTestSettings) FileViewers(context.Context) []types.ViewerGroup {
	s.called++
	return s.viewers
}

type wopiTokenTestFixture struct {
	dep      *wopiTokenTestDep
	session  manager.ViewerSessionCache
	fileID   int
	actorID  int
	reached  bool
	observed *manager.ViewerSessionCache
	userID   int
	viewerID string
}

func newWopiTokenTestFixture(t *testing.T) *wopiTokenTestFixture {
	t.Helper()
	id := "ca38c107-3ab8-4462-80fb-68e90ecea55e"
	f := &wopiTokenTestFixture{
		session: manager.ViewerSessionCache{
			ID: id, UserID: 17, FileID: 23, ViewerID: "synthetic-wopi-viewer",
			Uri: "cloudreve://my/synthetic.docx", Token: id + "." + strings.Repeat("a", 128),
		},
		fileID: 23,
		// WOPI authorizes the bearer session owner, not any other ambient user.
		actorID: 91,
	}
	f.dep = &wopiTokenTestDep{
		store: cache.NewMemoStore("", nil), users: &wopiTokenTestUsers{},
		settings: &wopiTokenTestSettings{viewers: []types.ViewerGroup{{Viewers: []types.Viewer{{
			ID: f.session.ViewerID, Type: types.ViewerTypeWopi,
		}}}}},
	}
	if err := f.dep.store.Set(manager.ViewerSessionCachePrefix+id, f.session, 0); err != nil {
		t.Fatal(err)
	}
	return f
}

func (f *wopiTokenTestFixture) request(token string) *httptest.ResponseRecorder {
	gin.SetMode(gin.TestMode)
	r := gin.New()
	r.ContextWithFallback = true
	r.Use(func(c *gin.Context) {
		util.WithValue(c, dependency.DepCtx{}, f.dep)
		util.WithValue(c, hashid.ObjectIDCtx{}, f.fileID)
		util.WithValue(c, inventory.UserCtx{}, &ent.User{ID: f.actorID})
		c.Next()
	})
	r.GET("/file/wopi/synthetic", ViewerSessionValidation(), func(c *gin.Context) {
		f.reached = true
		f.observed = manager.ViewerSessionFromContext(c)
		f.viewerID = manager.ViewerFromContext(c).ID
		f.userID = inventory.UserFromContext(c).ID
		c.Status(http.StatusNoContent)
	})
	w := httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(http.MethodGet,
		"/file/wopi/synthetic?"+url.Values{wopi.AccessTokenQuery: {token}}.Encode(), nil))
	return w
}

func TestWOPICompleteViewerTokenIsRequired(t *testing.T) {
	cases := []struct {
		name   string
		token  func(manager.ViewerSessionCache) string
		mutate func(*wopiTokenTestFixture)
		header string
	}{
		{name: "same UUID with substituted suffix", token: func(s manager.ViewerSessionCache) string { return s.ID + "." + strings.Repeat("b", 128) }, header: "invalid access token"},
		{name: "same UUID with shortened suffix", token: func(s manager.ViewerSessionCache) string { return s.Token[:len(s.Token)-1] }, header: "invalid access token"},
		{name: "UUID alone", token: func(s manager.ViewerSessionCache) string { return s.ID }, header: "malformed access token"},
		{name: "empty token", token: func(manager.ViewerSessionCache) string { return "" }, header: "malformed access token"},
		{name: "empty session ID", token: func(manager.ViewerSessionCache) string { return ".suffix" }, header: "malformed access token"},
		{name: "empty secret suffix", token: func(s manager.ViewerSessionCache) string { return s.ID + "." }, header: "malformed access token"},
		{name: "extra segment", token: func(s manager.ViewerSessionCache) string { return s.Token + ".extra" }, header: "malformed access token"},
		{name: "different UUID", token: func(s manager.ViewerSessionCache) string { return "missing-id." + strings.Repeat("a", 128) }, header: "invalid access token"},
		{name: "wrong cache value type", mutate: func(f *wopiTokenTestFixture) {
			_ = f.dep.store.Set(manager.ViewerSessionCachePrefix+f.session.ID, "not a viewer session", 0)
		}, header: "invalid access token"},
		{name: "nil cache value", mutate: func(f *wopiTokenTestFixture) {
			_ = f.dep.store.Set(manager.ViewerSessionCachePrefix+f.session.ID, nil, 0)
		}, header: "invalid access token"},
		{name: "unexpected session pointer", mutate: func(f *wopiTokenTestFixture) {
			_ = f.dep.store.Set(manager.ViewerSessionCachePrefix+f.session.ID, &f.session, 0)
		}, header: "invalid access token"},
		{name: "cached session ID mismatch", mutate: func(f *wopiTokenTestFixture) {
			session := f.session
			session.ID = "another-session-id"
			_ = f.dep.store.Set(manager.ViewerSessionCachePrefix+f.session.ID, session, 0)
		}, header: "invalid access token"},
		{name: "cached token absent", mutate: func(f *wopiTokenTestFixture) {
			session := f.session
			session.Token = ""
			_ = f.dep.store.Set(manager.ViewerSessionCachePrefix+f.session.ID, session, 0)
		}, header: "invalid access token"},
		{name: "cache session deleted", mutate: func(f *wopiTokenTestFixture) {
			_ = f.dep.store.Delete(manager.ViewerSessionCachePrefix, f.session.ID)
		}, header: "invalid access token"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			f := newWopiTokenTestFixture(t)
			token := f.session.Token
			if tc.token != nil {
				token = tc.token(f.session)
			}
			if tc.mutate != nil {
				tc.mutate(f)
			}
			w := f.request(token)
			if w.Code != http.StatusForbidden || f.reached || len(f.dep.users.called) != 0 || f.dep.settings.called != 0 {
				t.Fatalf("token rejected too late or incorrectly: status=%d reached=%t userCalls=%d viewerCalls=%d", w.Code, f.reached, len(f.dep.users.called), f.dep.settings.called)
			}
			if w.Header().Get(wopi.ServerErrorHeader) != tc.header || w.Body.Len() != 0 {
				t.Fatal("error response must remain generic and have no credential body")
			}
			if strings.Contains(w.Header().Get(wopi.ServerErrorHeader), f.session.Token) {
				t.Fatal("error response exposed token")
			}
		})
	}
}

func TestWOPIValidViewerTokenPreservesSessionOwnerAndFile(t *testing.T) {
	f := newWopiTokenTestFixture(t)
	w := f.request(f.session.Token)
	if w.Code != http.StatusNoContent || !f.reached || f.observed == nil || *f.observed != f.session {
		t.Fatal("valid complete viewer token did not reach its session")
	}
	if len(f.dep.users.called) != 1 || f.dep.users.called[0] != f.session.UserID || f.userID != f.session.UserID || f.viewerID != f.session.ViewerID {
		t.Fatal("viewer token must retain its own user and viewer, not an ambient actor")
	}
}

func TestWOPIViewerTokenRetainsFileViewerAndUserChecks(t *testing.T) {
	cases := []struct {
		name   string
		mutate func(*wopiTokenTestFixture)
		status int
		header string
	}{
		{name: "different file", mutate: func(f *wopiTokenTestFixture) { f.fileID++ }, status: http.StatusForbidden, header: "invalid file"},
		{name: "missing viewer", mutate: func(f *wopiTokenTestFixture) { f.dep.settings.viewers = nil }, status: http.StatusInternalServerError, header: "viewer not found"},
		{name: "disabled viewer", mutate: func(f *wopiTokenTestFixture) { f.dep.settings.viewers[0].Viewers[0].Disabled = true }, status: http.StatusInternalServerError, header: "viewer not found"},
		{name: "user no longer active", mutate: func(f *wopiTokenTestFixture) { f.dep.users.err = errors.New("synthetic missing/inactive user") }, status: http.StatusInternalServerError, header: "user not found"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			f := newWopiTokenTestFixture(t)
			tc.mutate(f)
			w := f.request(f.session.Token)
			if w.Code != tc.status || f.reached || w.Header().Get(wopi.ServerErrorHeader) != tc.header {
				t.Fatalf("existing scope check changed: status=%d reached=%t", w.Code, f.reached)
			}
		})
	}
}

func TestWOPIExpiredViewerTokenCannotLoadUser(t *testing.T) {
	f := newWopiTokenTestFixture(t)
	key := manager.ViewerSessionCachePrefix + f.session.ID
	if err := f.dep.store.Set(key, f.session, 1); err != nil {
		t.Fatal(err)
	}
	// Exercise the real MemoStore TTL rather than treating an absent mock as
	// proof of expiry. It expires on Unix-second boundaries, at most two away.
	deadline := time.Now().Add(3 * time.Second)
	for {
		if _, exists := f.dep.store.Get(key); !exists {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("synthetic viewer token failed to expire")
		}
		time.Sleep(25 * time.Millisecond)
	}
	w := f.request(f.session.Token)
	if w.Code != http.StatusForbidden || f.reached || len(f.dep.users.called) != 0 || f.dep.settings.called != 0 {
		t.Fatal("expired session must be rejected before user/file/viewer access")
	}
}
