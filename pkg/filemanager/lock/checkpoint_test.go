package lock

import (
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/wzf2000/pagenest-drive/inventory/types"
	"github.com/wzf2000/pagenest-drive/pkg/logging"
)

var checkpointNow = time.Date(2026, time.November, 14, 0, 0, 0, 0, time.UTC)

func checkpointSystem() *memLS {
	return NewMemLS(nil, logging.NewConsoleLogger(logging.LevelError)).(*memLS)
}

func mustCreate(t *testing.T, ls LockSystem, now time.Time, detail LockDetails) string {
	t.Helper()
	tokens, err := ls.Create(now, detail)
	if err != nil || len(tokens) != 1 {
		t.Fatalf("create lock: %v", err)
	}
	return tokens[0]
}

func mustConfirm(t *testing.T, ls LockSystem, now time.Time, ns, root, token string) {
	t.Helper()
	release, hit, err := ls.Confirm(now, LockInfo{Ns: ns, Root: root, Token: []string{token}})
	if err != nil || hit != token {
		t.Fatalf("confirm restored token: %v", err)
	}
	release()
}

func checkpointBytes(t *testing.T, ls LockSystem, now time.Time) []byte {
	t.Helper()
	data, err := Snapshot(ls, now)
	if err != nil {
		t.Fatal(err)
	}
	return data
}

func encodedCheckpoint(t *testing.T, state checkpoint) []byte {
	t.Helper()
	data, err := json.Marshal(state)
	if err != nil {
		t.Fatal(err)
	}
	return data
}

func checkpointFixture() checkpoint {
	expires := checkpointNow.Add(5 * time.Minute)
	return checkpoint{Version: checkpointVersion, Locks: []checkpointLock{{
		Token: "original-token",
		Details: LockDetails{
			Ns: "user/my", Root: "/upload.bin", Duration: 5 * time.Minute,
			Owner: Owner{Application: Application{Type: "upload", InnerXML: "<owner/>", ViewerID: "viewer"}},
			Type:  types.FileTypeFile,
		},
		ExpiresAt: &expires,
	}}}
}

func TestCheckpointRoundTripPreservesTokenAndMetadata(t *testing.T) {
	source := checkpointSystem()
	detail := checkpointFixture().Locks[0].Details
	// The normal generated-token path leaves LockDetails.Token empty.
	token := mustCreate(t, source, checkpointNow, detail)
	data := checkpointBytes(t, source, checkpointNow.Add(time.Second))
	if again := checkpointBytes(t, source, checkpointNow.Add(2*time.Second)); string(data) != string(again) {
		t.Fatal("quiescent snapshot should be deterministic without renewing deadlines")
	}
	target := checkpointSystem()
	if err := Restore(target, checkpointNow.Add(time.Minute), data); err != nil {
		t.Fatal(err)
	}
	mustConfirm(t, target, checkpointNow.Add(time.Minute), detail.Ns, detail.Root, token)
	if !reflect.DeepEqual(target.byToken[token].details, detail) {
		t.Fatal("lock details changed across restart")
	}
	if !target.byToken[token].expiry.Equal(checkpointNow.Add(5 * time.Minute)) {
		t.Fatal("absolute expiry changed across restart")
	}
	if len(target.byExpiry) != 1 || target.byToken[token].held {
		t.Fatal("restored lock has invalid heap/held state")
	}
}

func TestCheckpointDoesNotExtendTTLAndSkipsExpired(t *testing.T) {
	data := encodedCheckpoint(t, checkpointFixture())
	target := checkpointSystem()
	if err := Restore(target, checkpointNow.Add(4*time.Minute), data); err != nil {
		t.Fatal(err)
	}
	mustConfirm(t, target, checkpointNow.Add(4*time.Minute), "user/my", "/upload.bin", "original-token")
	_, _, err := target.Confirm(checkpointNow.Add(5*time.Minute), LockInfo{Ns: "user/my", Root: "/upload.bin", Token: []string{"original-token"}})
	if !errors.Is(err, ErrConfirmationFailed) {
		t.Fatal("restoring must not renew the original five-minute TTL")
	}
	for _, delta := range []time.Duration{5 * time.Minute, 6 * time.Minute} {
		empty := checkpointSystem()
		if err := Restore(empty, checkpointNow.Add(delta), data); err != nil {
			t.Fatal(err)
		}
		if len(empty.byToken) != 0 || len(empty.byName) != 0 || len(empty.byExpiry) != 0 {
			t.Fatal("already expired lock was restored")
		}
	}
}

func TestCheckpointHierarchyDepthAndNamespaces(t *testing.T) {
	source := checkpointSystem()
	parent := mustCreate(t, source, checkpointNow, LockDetails{Ns: "one/my", Root: "/parent", Duration: -1, Type: types.FileTypeFolder})
	zero := mustCreate(t, source, checkpointNow, LockDetails{Ns: "one/my", Root: "/zero", Duration: -1, ZeroDepth: true, Type: types.FileTypeFolder})
	child := mustCreate(t, source, checkpointNow, LockDetails{Ns: "one/my", Root: "/zero/child", Duration: -1})
	other := mustCreate(t, source, checkpointNow, LockDetails{Ns: "two/my", Root: "/parent", Duration: -1})
	target := checkpointSystem()
	if err := Restore(target, checkpointNow, checkpointBytes(t, source, checkpointNow)); err != nil {
		t.Fatal(err)
	}
	mustConfirm(t, target, checkpointNow, "one/my", "/parent/child", parent)
	mustConfirm(t, target, checkpointNow, "one/my", "/zero", zero)
	mustConfirm(t, target, checkpointNow, "one/my", "/zero/child", child)
	mustConfirm(t, target, checkpointNow, "two/my", "/parent", other)
	for _, path := range []string{"/parent", "/parent/child", "/"} {
		if _, err := target.Create(checkpointNow, LockDetails{Ns: "one/my", Root: path, Duration: -1}); err == nil {
			t.Fatal("restored hierarchy accepted conflicting lock")
		}
	}
	if _, _, err := target.Confirm(checkpointNow, LockInfo{Ns: "one/my", Root: "/zero/elsewhere", Token: []string{zero}}); !errors.Is(err, ErrConfirmationFailed) {
		t.Fatal("zero-depth lock expanded to descendants")
	}
	mustCreate(t, target, checkpointNow, LockDetails{Ns: "one/my", Root: "/zero/elsewhere", Duration: -1})
	mustCreate(t, target, checkpointNow, LockDetails{Ns: "three/my", Root: "/parent", Duration: -1})
}

func TestCheckpointRejectsInvalidWithoutPartialRestore(t *testing.T) {
	cases := map[string]func(*checkpoint){
		"version":          func(c *checkpoint) { c.Version++ },
		"missing locks":    func(c *checkpoint) { c.Locks = nil },
		"missing token":    func(c *checkpoint) { c.Locks[0].Token = "" },
		"metadata token":   func(c *checkpoint) { c.Locks[0].Details.Token = "different" },
		"namespace":        func(c *checkpoint) { c.Locks[0].Details.Ns = "" },
		"namespace nul":    func(c *checkpoint) { c.Locks[0].Details.Ns = "user\x00/my" },
		"relative root":    func(c *checkpoint) { c.Locks[0].Details.Root = "upload.bin" },
		"unclean root":     func(c *checkpoint) { c.Locks[0].Details.Root = "/x/../upload.bin" },
		"nul root":         func(c *checkpoint) { c.Locks[0].Details.Root = "/upload\x00.bin" },
		"invalid type":     func(c *checkpoint) { c.Locks[0].Details.Type = 42 },
		"missing deadline": func(c *checkpoint) { c.Locks[0].ExpiresAt = nil },
		"zero deadline":    func(c *checkpoint) { zero := time.Time{}; c.Locks[0].ExpiresAt = &zero },
		"infinite deadline": func(c *checkpoint) {
			c.Locks[0].Details.Duration = -1
		},
		"duplicate token": func(c *checkpoint) {
			second := c.Locks[0]
			second.Details.Root = "/another"
			c.Locks = append(c.Locks, second)
		},
		"duplicate resource": func(c *checkpoint) {
			second := c.Locks[0]
			second.Token = "different"
			c.Locks = append(c.Locks, second)
		},
		"infinite parent conflict": func(c *checkpoint) {
			c.Locks = append(c.Locks, checkpointLock{Token: "parent", Details: LockDetails{Ns: "user/my", Root: "/", Duration: -1}})
		},
		"expired parent conflict": func(c *checkpoint) {
			expired := checkpointNow.Add(-time.Second)
			c.Locks = append(c.Locks, checkpointLock{Token: "parent", Details: LockDetails{Ns: "user/my", Root: "/", Duration: time.Minute}, ExpiresAt: &expired})
		},
	}
	for name, mutate := range cases {
		t.Run(name, func(t *testing.T) {
			state := checkpointFixture()
			mutate(&state)
			target := checkpointSystem()
			if err := Restore(target, checkpointNow, encodedCheckpoint(t, state)); err == nil {
				t.Fatal("invalid checkpoint was accepted")
			}
			if len(target.byName) != 0 || len(target.byToken) != 0 || len(target.byExpiry) != 0 {
				t.Fatal("failed restore left a partially restored lock")
			}
		})
	}
}

func TestCheckpointRejectsMalformedJSON(t *testing.T) {
	valid := string(encodedCheckpoint(t, checkpointFixture()))
	cases := []string{
		"", "{", "null", "[]", "{}", valid + "{}", valid[:len(valid)-1],
		`{"version":1,"version":1,"locks":[]}`,
		`{"version":1,"Version":1,"locks":[]}`,
		`{"version":1,"locks":[],"unexpected":true}`,
		strings.Replace(valid, `"details":{`, `"details":{"Unexpected":1,`, 1),
		string([]byte{0xff}), strings.Repeat(" ", maxCheckpointBytes+1),
	}
	for index, data := range cases {
		t.Run(fmt.Sprint(index), func(t *testing.T) {
			target := checkpointSystem()
			if err := Restore(target, checkpointNow, []byte(data)); err == nil {
				t.Fatal("malformed checkpoint was accepted")
			}
			if len(target.byToken) != 0 {
				t.Fatal("malformed input modified destination")
			}
		})
	}
}

func TestCheckpointRequiresEmptyAndQuiescentSystems(t *testing.T) {
	ls := checkpointSystem()
	token := mustCreate(t, ls, checkpointNow, LockDetails{Ns: "user/my", Root: "/a", Duration: time.Minute})
	release, _, err := ls.Confirm(checkpointNow, LockInfo{Ns: "user/my", Root: "/a", Token: []string{token}})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := Snapshot(ls, checkpointNow.Add(2*time.Minute)); err == nil {
		t.Fatal("snapshot accepted held lock even though its deadline has passed")
	}
	release()
	empty := checkpointSystem()
	if err := Restore(ls, checkpointNow, checkpointBytes(t, empty, checkpointNow)); err == nil {
		t.Fatal("restore accepted a nonempty destination")
	}
	mustConfirm(t, ls, checkpointNow, "user/my", "/a", token)
	if _, err := Snapshot(nil, checkpointNow); err == nil {
		t.Fatal("unsupported snapshot must fail")
	}
	if err := Restore(nil, checkpointNow, []byte(`{"version":1,"locks":[]}`)); err == nil {
		t.Fatal("unsupported restore must fail")
	}
}

func TestCreateRejectsDuplicateCustomTokensAtomically(t *testing.T) {
	ls := checkpointSystem()
	detail := LockDetails{Ns: "one/my", Root: "/a", Duration: time.Minute, Token: "custom"}
	mustCreate(t, ls, checkpointNow, detail)
	var conflict ConflictError
	if _, err := ls.Create(checkpointNow, detail); !errors.As(err, &conflict) {
		t.Fatal("same-resource conflict must retain its existing error semantics")
	}
	if _, err := ls.Create(checkpointNow, LockDetails{Ns: "two/my", Root: "/b", Duration: -1, Token: "custom"}); !errors.Is(err, ErrTokenInUse) {
		t.Fatal("custom token was allowed to overwrite another namespace's lock")
	}
	_, err := ls.Create(checkpointNow,
		LockDetails{Ns: "two/my", Root: "/b", Duration: -1, Token: "batch"},
		LockDetails{Ns: "two/my", Root: "/c", Duration: -1, Token: "batch"},
	)
	if !errors.Is(err, ErrTokenInUse) || len(ls.byToken) != 1 {
		t.Fatal("duplicate batch was not rejected atomically")
	}
	mustConfirm(t, ls, checkpointNow, detail.Ns, detail.Root, detail.Token)
	if err := ls.Unlock(checkpointNow, detail.Token); err != nil {
		t.Fatal(err)
	}
	mustCreate(t, ls, checkpointNow, detail)
}

func TestCheckpointConcurrentCreateAndSnapshot(t *testing.T) {
	ls := checkpointSystem()
	var wg sync.WaitGroup
	errorsFound := make(chan error, 8)
	for worker := 0; worker < 4; worker++ {
		wg.Add(1)
		go func(worker int) {
			defer wg.Done()
			for index := 0; index < 30; index++ {
				tokens, err := ls.Create(checkpointNow, LockDetails{Ns: "user/my", Root: fmt.Sprintf("/worker-%d-%d", worker, index), Duration: time.Minute})
				if err != nil {
					errorsFound <- err
					return
				}
				if err := ls.Unlock(checkpointNow, tokens...); err != nil {
					errorsFound <- err
					return
				}
			}
		}(worker)
	}
	for index := 0; index < 30; index++ {
		data, err := Snapshot(ls, checkpointNow)
		if err != nil {
			t.Fatal(err)
		}
		if err := Restore(checkpointSystem(), checkpointNow, data); err != nil {
			t.Fatal(err)
		}
	}
	wg.Wait()
	close(errorsFound)
	for err := range errorsFound {
		t.Error(err)
	}
}
