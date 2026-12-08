package qbittorrent_test

import (
	"context"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/cloudreve/Cloudreve/v4/inventory/types"
	"github.com/cloudreve/Cloudreve/v4/pkg/conf"
	"github.com/cloudreve/Cloudreve/v4/pkg/downloader"
	"github.com/cloudreve/Cloudreve/v4/pkg/downloader/qbittorrent"
	"github.com/cloudreve/Cloudreve/v4/pkg/logging"
	"github.com/cloudreve/Cloudreve/v4/pkg/request"
)

const (
	fixtureUser        = "web-user+fixture"
	fixturePass        = "fixed+web&value"
	fixtureCookieValue = "fixture-session"
)

type testConfig struct{ conf.ConfigProvider }

func (testConfig) System() *conf.System { return conf.SystemConfig }

func newWebAPI(t *testing.T, handler http.HandlerFunc) (downloader.Downloader, string) {
	t.Helper()
	server := httptest.NewServer(handler)
	t.Cleanup(server.Close)
	transport := &http.Transport{}
	t.Cleanup(transport.CloseIdleConnections)
	path := t.TempDir()
	client, err := qbittorrent.NewClient(logging.NewConsoleLogger(logging.LevelError),
		request.NewClient(testConfig{}, request.WithTransport(transport), request.WithTimeout(2*time.Second)),
		nil, &types.QBittorrentSetting{Server: server.URL, User: fixtureUser, Password: fixturePass, TempPath: path})
	if err != nil {
		t.Fatal(err)
	}
	return client, path
}

func TestWebAPILogin(t *testing.T) {
	for _, tc := range []struct {
		name, version, loginBody string
		loginStatus              int
		alwaysForbidden          bool
		wantGETs                 int32
	}{
		{"legacy login and reuse", "v4.6.7", "Ok.", http.StatusOK, false, 3},
		{"modern login and reuse", "v5.2.3", "", http.StatusNoContent, false, 3},
		{"legacy refused login", "", "Fails.", http.StatusOK, false, 1},
		{"modern refused login", "", "", http.StatusUnauthorized, false, 1},
		{"still forbidden after login", "", "", http.StatusNoContent, true, 2},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var gets, logins atomic.Int32
			client, _ := newWebAPI(t, func(w http.ResponseWriter, r *http.Request) {
				cookieName := "SID"
				if tc.loginStatus == http.StatusNoContent {
					_, port, err := net.SplitHostPort(r.Host)
					if err != nil {
						t.Error(err)
						w.WriteHeader(http.StatusBadRequest)
						return
					}
					cookieName = "QBT_SID_" + port
				}
				switch r.Method + " " + r.URL.Path {
				case "GET /api/v2/app/version":
					if gets.Add(1) == 1 {
						if len(r.Cookies()) != 0 {
							t.Error("first version request used a session before login")
						}
						w.WriteHeader(http.StatusForbidden)
						return
					}
					cookie, err := r.Cookie(cookieName)
					if err != nil || cookie.Value != fixtureCookieValue {
						t.Error("version request did not use the login session cookie")
						w.WriteHeader(http.StatusTeapot)
						return
					}
					if tc.alwaysForbidden {
						w.WriteHeader(http.StatusForbidden)
						return
					}
					fmt.Fprint(w, tc.version)
				case "POST /api/v2/auth/login":
					if logins.Add(1) != 1 {
						t.Error("login attempted more than once")
						w.WriteHeader(http.StatusTeapot)
						return
					}
					if err := r.ParseForm(); err != nil || r.PostForm.Get("username") != fixtureUser ||
						r.PostForm.Get("password") != fixturePass {
						t.Error("login request did not send the fixture credentials as form data")
						w.WriteHeader(http.StatusBadRequest)
						return
					}
					if tc.version != "" || tc.alwaysForbidden {
						http.SetCookie(w, &http.Cookie{Name: cookieName, Value: fixtureCookieValue, Path: "/", HttpOnly: true})
					}
					w.WriteHeader(tc.loginStatus)
					if tc.loginBody != "" {
						fmt.Fprint(w, tc.loginBody)
					}
				default:
					t.Errorf("unexpected Web API request %s %s", r.Method, r.URL.Path)
					w.WriteHeader(http.StatusNotFound)
				}
			})

			if tc.version == "" {
				if got, err := client.Test(context.Background()); err == nil || got != "" {
					t.Fatalf("Test() = %q, %v; want a failed version request", got, err)
				}
			} else {
				for range 2 {
					if got, err := client.Test(context.Background()); err != nil || got != tc.version {
						t.Fatalf("Test() = %q, %v; want %q", got, err, tc.version)
					}
				}
			}
			if gets.Load() != tc.wantGETs || logins.Load() != 1 {
				t.Fatalf("version requests = %d, logins = %d; want %d and 1", gets.Load(), logins.Load(), tc.wantGETs)
			}
		})
	}
}

func TestWebAPIAddSingleTorrent(t *testing.T) {
	const source = "magnet:?xt=urn:btih:0123456789abcdef0123456789abcdef01234567"
	for _, tc := range []struct {
		name, body string
		status     int
		wantTask   bool
	}{
		{"legacy accepted", `Ok.`, 200, true},
		{"modern immediate", `{"success_count":1,"failure_count":0,"pending_count":0,"added_torrent_ids":["torrent-id"]}`, 200, true},
		{"modern pending", `{"success_count":0,"failure_count":0,"pending_count":1,"added_torrent_ids":[]}`, 202, true},
		{"legacy refused", `Fails.`, 200, false},
		{"empty no content", ``, 204, false},
		{"malformed JSON", `{"success_count":1,`, 200, false},
		{"no torrent accepted", `{"success_count":0,"failure_count":0,"pending_count":0,"added_torrent_ids":[]}`, 200, false},
		{"submission failed", `{"success_count":0,"failure_count":1,"pending_count":0,"added_torrent_ids":[]}`, 200, false},
		{"partial failure", `{"success_count":1,"failure_count":1,"pending_count":0,"added_torrent_ids":["torrent-id"]}`, 200, false},
		{"accepted two torrents", `{"success_count":2,"failure_count":0,"pending_count":0,"added_torrent_ids":["first","second"]}`, 200, false},
		{"pending must use 202", `{"success_count":0,"failure_count":0,"pending_count":1,"added_torrent_ids":[]}`, 200, false},
		{"legacy token requires 200", `Ok.`, 202, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			type submission struct{ tag, path string }
			seen := make(chan submission, 1)
			client, temp := newWebAPI(t, func(w http.ResponseWriter, r *http.Request) {
				if r.Method != http.MethodPost || r.URL.Path != "/api/v2/torrents/add" {
					t.Errorf("unexpected Web API request %s %s", r.Method, r.URL.Path)
					w.WriteHeader(http.StatusNotFound)
					return
				}
				if err := r.ParseMultipartForm(32 << 10); err != nil {
					t.Errorf("invalid torrent add form: %v", err)
					w.WriteHeader(http.StatusBadRequest)
					return
				}
				if urls := r.PostForm["urls"]; !slices.Equal(urls, []string{source}) {
					t.Errorf("add must submit exactly one source, got %v", urls)
				}
				select {
				case seen <- submission{tag: r.PostForm.Get("tags"), path: r.PostForm.Get("savepath")}:
				default:
					t.Error("unexpected replay of the torrent submission")
				}
				if strings.HasPrefix(tc.body, "{") {
					w.Header().Set("Content-Type", "application/json")
				}
				w.WriteHeader(tc.status)
				if tc.body != "" {
					fmt.Fprint(w, tc.body)
				}
			})

			handle, err := client.CreateTask(context.Background(), source, nil)
			select {
			case form := <-seen:
				if tc.wantTask {
					if err != nil || handle == nil || handle.ID == "" {
						t.Fatalf("CreateTask() = %v, %v; want a task handle", handle, err)
					}
					if form.tag != "cr-"+handle.ID || form.path != filepath.Join(temp, "qbittorrent", handle.ID) {
						t.Fatalf("task handle did not match the submitted tag and temporary path")
					}
				} else if err == nil || handle != nil {
					t.Fatalf("CreateTask() = %v, %v; want an error and no task handle", handle, err)
				}
			default:
				t.Fatalf("no single-source add reached Web API; CreateTask() error = %v", err)
			}
		})
	}
}

func TestWebAPICancelAndFilePriority(t *testing.T) {
	for _, tc := range []struct {
		name   string
		status int
	}{
		{"legacy 200", http.StatusOK},
		{"modern 204", http.StatusNoContent},
	} {
		t.Run(tc.name, func(t *testing.T) {
			handle := &downloader.TaskHandle{ID: "fixture-task", Hash: "fixture-hash"}
			var lock sync.Mutex
			var calls []string
			client, _ := newWebAPI(t, func(w http.ResponseWriter, r *http.Request) {
				if r.Method != http.MethodPost {
					t.Errorf("unexpected mutation method %s", r.Method)
					w.WriteHeader(http.StatusMethodNotAllowed)
					return
				}
				if err := r.ParseMultipartForm(32 << 10); err != nil {
					t.Errorf("invalid mutation form: %v", err)
					w.WriteHeader(http.StatusBadRequest)
					return
				}
				var call string
				switch r.URL.Path {
				case "/api/v2/torrents/filePrio":
					call = strings.Join([]string{"priority", r.PostForm.Get("hash"), r.PostForm.Get("id"), r.PostForm.Get("priority")}, " ")
				case "/api/v2/torrents/delete":
					call = strings.Join([]string{"delete", r.PostForm.Get("hashes"), r.PostForm.Get("deleteFiles")}, " ")
				case "/api/v2/torrents/deleteTags":
					call = "delete-tag " + r.PostForm.Get("tags")
				default:
					t.Errorf("unexpected mutation path %s", r.URL.Path)
					w.WriteHeader(http.StatusNotFound)
					return
				}
				lock.Lock()
				calls = append(calls, call)
				lock.Unlock()
				w.WriteHeader(tc.status)
			})

			if err := client.SetFilesToDownload(context.Background(), handle,
				&downloader.SetFileToDownloadArgs{Index: 2, Download: true},
				&downloader.SetFileToDownloadArgs{Index: 5, Download: true},
				&downloader.SetFileToDownloadArgs{Index: 3}); err != nil {
				t.Fatal(err)
			}
			if err := client.Cancel(context.Background(), handle); err != nil {
				t.Fatal(err)
			}
			want := []string{"priority fixture-hash 2|5 1", "priority fixture-hash 3 0", "delete fixture-hash true", "delete-tag cr-fixture-task"}
			lock.Lock()
			defer lock.Unlock()
			if !slices.Equal(calls, want) {
				t.Fatalf("mutation requests = %v; want %v", calls, want)
			}
		})
	}
}
