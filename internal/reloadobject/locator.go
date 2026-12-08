// Package reloadobject defines the disjoint namespace for future retained uploads.
// These lexical checks do not authorize opening, moving, or unlinking an object.
package reloadobject

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"path"
	"path/filepath"
	"strings"
)

// Namespace is reserved as a direct child of the verified private storage root.
// The entire subtree is reserved, including internally quarantined entries.
const Namespace = ".ext-upload-reload-lifecycle-v1"

var ErrLocator = errors.New("invalid retained-upload locator")

type PathClass uint8

const (
	PathUnknown PathClass = iota
	PathOutsideRoot
	PathUnreserved
	PathReserved
)

// Locator contains only validated non-secret digests and a server-derived
// relative resource key. No client input is used as a file name component.
type Locator struct {
	SessionKey  string
	RelativeKey string
	KeySHA256   string
}

func lowerHex(value byte) bool {
	return value >= '0' && value <= '9' || value >= 'a' && value <= 'f'
}

func isV8(session string) bool {
	if len(session) != 36 || session[14] != '8' || !strings.ContainsRune("89ab", rune(session[19])) {
		return false
	}
	for i := range len(session) {
		switch i {
		case 8, 13, 18, 23:
			if session[i] != '-' {
				return false
			}
		default:
			if !lowerHex(session[i]) {
				return false
			}
		}
	}
	return true
}

func isDigest(value string) bool {
	if len(value) != 64 {
		return false
	}
	for i := range len(value) {
		if !lowerHex(value[i]) {
			return false
		}
	}
	return true
}

func sum(text string) string {
	h := sha256.Sum256([]byte(text))
	return hex.EncodeToString(h[:])
}

// ForSession maps one canonical UUIDv8 to its single private object locator.
// Callers must separately prove the live file/entity, owner and journal binding.
func ForSession(session string) (Locator, error) {
	if !isV8(session) {
		return Locator{}, ErrLocator
	}
	return ForSessionKey(sum(session))
}

// ForSessionKey re-derives a destination after the database has confirmed the
// session digest. A supplied root, leaf name, or absolute position is never used.
func ForSessionKey(key string) (Locator, error) {
	if !isDigest(key) {
		return Locator{}, ErrLocator
	}
	rel := path.Join(Namespace, key+".bin")
	return Locator{SessionKey: key, RelativeKey: rel, KeySHA256: sum(rel)}, nil
}

// Verify checks a durable locator against the independently admitted session.
// The key is slash-separated; aliases are rejected, not normalized into authority.
func Verify(session, relative, expectedDigest string) (Locator, error) {
	loc, err := ForSession(session)
	if err != nil || relative != loc.RelativeKey || expectedDigest != loc.KeySHA256 {
		return Locator{}, ErrLocator
	}
	return loc, nil
}

// ClassifyResolvedLocalPath classifies a *previously resolved and separately
// bound* absolute path for the writer gate. It does not resolve symlinks or
// ensure that a pathname lookup is still the same filesystem object. Only
// PathUnreserved is outside the protected subtree within the configured root;
// callers must not assume PathUnknown or unresolved aliases are safe to write.
func ClassifyResolvedLocalPath(root, target string) PathClass {
	if !filepath.IsAbs(root) || !filepath.IsAbs(target) || filepath.Clean(root) != root ||
		filepath.Clean(target) != target || root == string(filepath.Separator) ||
		strings.ContainsRune(root, 0) || strings.ContainsRune(target, 0) {
		return PathUnknown
	}
	rel, err := filepath.Rel(root, target)
	if err != nil {
		return PathUnknown
	}
	if rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return PathOutsideRoot
	}
	if rel == "." {
		return PathUnknown // a mutation of the root itself may affect the reserved subtree
	}
	first, _, _ := strings.Cut(rel, string(filepath.Separator))
	if first == Namespace {
		return PathReserved
	}
	return PathUnreserved
}
