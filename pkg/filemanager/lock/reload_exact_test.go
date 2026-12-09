package lock

import (
	"errors"
	"testing"
	"time"

	"github.com/wzf2000/pagenest-drive/inventory/types"
	"github.com/wzf2000/pagenest-drive/pkg/logging"
)

func TestReloadExactLockRequiresSameResourceAndCanBeRestored(t *testing.T) {
	now := time.Unix(1770000000, 0)
	ls := NewMemLS(nil, logging.NewConsoleLogger(logging.LevelError)).(*memLS)
	const ns = "owner/my"
	const target = "/folder/file"
	tokens, err := ls.Create(now, LockDetails{Ns: ns, Root: target, Duration: time.Minute, Type: types.FileTypeFile,
		Owner: Owner{Application: Application{Type: "upload"}}})
	if err != nil || len(tokens) != 1 {
		t.Fatalf("arrange exact upload lock: %v", err)
	}
	req := LockInfo{Ns: ns, Root: target, Token: tokens}
	for _, wrong := range []LockInfo{{Ns: "other/my", Root: target, Token: tokens},
		{Ns: ns, Root: target + "/child", Token: tokens}, {Ns: ns, Root: "/folder", Token: tokens},
		{Ns: ns, Root: target, Token: []string{"another-token"}}} {
		if release, err := ls.ConfirmExact(now, wrong, types.FileTypeFile, "upload"); release != nil || !errors.Is(err, ErrConfirmationFailed) {
			t.Fatalf("unexpected exact lock result: %v", err)
		}
	}
	if _, err := ls.ConfirmExact(now, req, types.FileTypeFile, "dav"); !errors.Is(err, ErrConfirmationFailed) {
		t.Fatalf("another application reused the lock: %v", err)
	}
	release, err := ls.ConfirmExact(now, req, types.FileTypeFile, "upload")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := ls.ConfirmExact(now, req, types.FileTypeFile, "upload"); !errors.Is(err, ErrConfirmationFailed) {
		t.Fatalf("double hold: %v", err)
	}
	if _, err := Snapshot(ls, now); err == nil {
		t.Fatal("checkpoint accepted active exact hold")
	}
	release()
	release()
	data, err := Snapshot(ls, now)
	if err != nil {
		t.Fatal(err)
	}
	restored := NewMemLS(nil, logging.NewConsoleLogger(logging.LevelError)).(*memLS)
	if err := Restore(restored, now.Add(time.Second), data); err != nil {
		t.Fatal(err)
	}
	release, err = restored.ConfirmExact(now.Add(time.Second), req, types.FileTypeFile, "upload")
	if err != nil {
		t.Fatalf("restored same token not admitted: %v", err)
	}
	release()
	if _, err := restored.ConfirmExact(now.Add(time.Minute), req, types.FileTypeFile, "upload"); !errors.Is(err, ErrConfirmationFailed) {
		t.Fatalf("checkpoint extended original expiry: %v", err)
	}
}
