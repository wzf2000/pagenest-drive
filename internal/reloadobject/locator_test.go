package reloadobject

import (
	"errors"
	"path/filepath"
	"strings"
	"testing"
)

const session = "8f43f2a4-62cb-82ff-9a8e-c8a7e9ce11af"

func TestLocatorDerivesOnlyFromCanonicalSession(t *testing.T) {
	loc, err := ForSession(session)
	if err != nil || loc.SessionKey != sum(session) || loc.RelativeKey != Namespace+"/"+loc.SessionKey+".bin" || loc.KeySHA256 != sum(loc.RelativeKey) {
		t.Fatalf("invalid deterministic locator: %#v (%v)", loc, err)
	}
	byDigest, err := ForSessionKey(loc.SessionKey)
	if err != nil || loc != byDigest {
		t.Fatal("durable digest does not reproduce the same locator")
	}
	for _, invalid := range []string{"", strings.ToUpper(session), "../" + session, " " + session,
		"8f43f2a4-62cb-42ff-9a8e-c8a7e9ce11af", "8f43f2a4-62cb-82ff-0a8e-c8a7e9ce11af"} {
		if got, err := ForSession(invalid); !errors.Is(err, ErrLocator) || got != (Locator{}) {
			t.Fatalf("unexpectedly accepted noncanonical session: %q", invalid)
		}
	}
	for _, invalid := range []string{"", "../x", strings.ToUpper(loc.SessionKey), loc.SessionKey + "/x"} {
		if got, err := ForSessionKey(invalid); !errors.Is(err, ErrLocator) || got != (Locator{}) {
			t.Fatalf("unexpectedly accepted noncanonical digest: %q", invalid)
		}
	}
}

func TestVerificationNeverCanonicalizesAliases(t *testing.T) {
	loc, err := ForSession(session)
	if err != nil {
		t.Fatal(err)
	}
	if got, err := Verify(session, loc.RelativeKey, loc.KeySHA256); err != nil || got != loc {
		t.Fatal("genuine locator was not recognized")
	}
	for _, aliased := range []string{"./" + loc.RelativeKey, "/" + loc.RelativeKey,
		Namespace + "//" + loc.SessionKey + ".bin", Namespace + "/sub/../" + loc.SessionKey + ".bin", strings.ReplaceAll(loc.RelativeKey, "/", "\\")} {
		if _, err := Verify(session, aliased, loc.KeySHA256); !errors.Is(err, ErrLocator) {
			t.Fatalf("alias was admitted: %q", aliased)
		}
	}
	if _, err := Verify(session, loc.RelativeKey, strings.Repeat("0", 64)); !errors.Is(err, ErrLocator) {
		t.Fatal("substituted locator digest was accepted")
	}
}

func TestResolvedPathClassificationProtectsEntireSubtree(t *testing.T) {
	root := filepath.Join(string(filepath.Separator), "fixture", "data", "uploads")
	for _, tc := range []struct {
		root, target string
		class        PathClass
	}{
		{root, filepath.Join(root, Namespace), PathReserved},
		{root, filepath.Join(root, Namespace, "quarantine", "other"), PathReserved},
		{root, filepath.Join(root, Namespace+"-ordinary", "file"), PathUnreserved},
		{root, filepath.Join(root, "unrelated", Namespace), PathUnreserved},
		{root, filepath.Join(root+"-neighbor", Namespace), PathOutsideRoot},
		{root, root, PathUnknown},
		{root, root + "/" + Namespace + "/../file", PathUnknown},
		{root, "relative", PathUnknown},
		{root, root + "/file\x00", PathUnknown},
		{string(filepath.Separator), root, PathUnknown},
	} {
		if got := ClassifyResolvedLocalPath(tc.root, tc.target); got != tc.class {
			t.Errorf("classify %q within %q: got %d, want %d", tc.target, tc.root, got, tc.class)
		}
	}
}
