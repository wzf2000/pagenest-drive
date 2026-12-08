package lock

import (
	"errors"
	"testing"
	"time"
)

func TestInspectDoesNotRenewOrMutateLocks(t *testing.T) {
	ls := checkpointSystem()
	now := checkpointNow
	token := mustCreate(t, ls, now, LockDetails{Ns: "user/my", Root: "/folder", Duration: time.Minute, ZeroDepth: true})
	deadline := ls.byToken[token].expiry
	details, err := Inspect(ls, now.Add(time.Second), token)
	if err != nil || !details.ZeroDepth || details.Root != "/folder" {
		t.Fatalf("inspect failed: %v", err)
	}
	details.Root = "/tampered"
	if ls.byToken[token].details.Root != "/folder" || !ls.byToken[token].expiry.Equal(deadline) || ls.byToken[token].held {
		t.Fatal("inspection mutated lock")
	}
	release, _, err := ls.Confirm(now.Add(2*time.Second), LockInfo{Ns: "user/my", Root: "/folder", Token: []string{token}})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := Inspect(ls, now.Add(3*time.Second), token); err != nil {
		t.Fatal("held lock metadata unreadable")
	}
	release()
	if _, err := Inspect(ls, now.Add(2*time.Minute), token); !errors.Is(err, ErrNoSuchLock) {
		t.Fatalf("expired lock inspected: %v", err)
	}
	if _, err := Inspect(nil, now, token); err == nil {
		t.Fatal("unknown implementation accepted")
	}
}
