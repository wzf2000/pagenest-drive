package uploadfence

import (
	"strings"
	"testing"
)

// These forms are taken from the accepted text grammars in the pinned
// gofrs/uuid codec: canonical or hash-like, unadorned, braced or URN.
func sessionNamespaceAliases(canonical string) []string {
	compact := strings.ReplaceAll(canonical, "-", "")
	return []string{
		canonical, strings.ToUpper(canonical), compact, strings.ToUpper(compact),
		"{" + canonical + "}", "{" + strings.ToUpper(canonical) + "}",
		"{" + compact + "}", "{" + strings.ToUpper(compact) + "}",
		"urn:uuid:" + canonical, "urn:uuid:" + strings.ToUpper(canonical),
		"urn:uuid:" + compact, "urn:uuid:" + strings.ToUpper(compact),
	}
}

func TestSessionNamespaceReservesEveryV8AliasAndVariant(t *testing.T) {
	const template = "708ef9be-11d9-80af-Xb12-36fc8b9c4510"
	for _, variant := range "0123456789abcdef" {
		canonical := strings.Replace(template, "X", string(variant), 1)
		for i, alias := range sessionNamespaceAliases(canonical) {
			want := SessionNamespaceDenied
			if i == 0 && strings.ContainsRune("89ab", variant) {
				want = SessionNamespaceV2
			}
			if got := ClassifySessionID(alias); got != want {
				t.Errorf("classify %q: got=%v want=%v", alias, got, want)
			}
		}
		// A single uppercase hexadecimal character also violates admission.
		mixed := strings.Replace(canonical, "80af", "80aF", 1)
		if got := ClassifySessionID(mixed); got != SessionNamespaceDenied {
			t.Errorf("classify mixed-case %q: got=%v, want denial", mixed, got)
		}
	}
}

func TestSessionNamespaceLeavesRecognizedNonV8IDsInLegacyLane(t *testing.T) {
	const template = "708ef9be-11d9-X0af-ab12-36fc8b9c4510"
	for _, version := range "012345679abcdef" {
		canonical := strings.Replace(template, "X", string(version), 1)
		for _, alias := range sessionNamespaceAliases(canonical) {
			if got := ClassifySessionID(alias); got != SessionNamespaceLegacy {
				t.Errorf("classify non-v8 %q: got=%v, want legacy", alias, got)
			}
		}
	}
	if got := ClassifySessionID("00000000-0000-0000-0000-000000000000"); got != SessionNamespaceLegacy {
		t.Errorf("classify nil UUID: got=%v, want legacy", got)
	}
}

func TestSessionNamespaceMalformedIDsCannotReachAnyHandler(t *testing.T) {
	const v8 = "708ef9be-11d9-80af-ab12-36fc8b9c4510"
	const v4 = "708ef9be-11d9-40af-ab12-36fc8b9c4510"
	for _, value := range []string{
		"", "unknown", v8[:35], v8 + "\x00", " " + v8, v8 + "\n", "urn:uuid:{" + v8 + "}",
		"URN:UUID:" + v8, "urn:UUID:" + v4, "xxxx:xxxx" + v4, "[" + v4 + "]", "{" + v4 + "]",
		strings.Replace(v8, "-80af", "_80af", 1), strings.Replace(v8, "-80af", "−80af", 1),
		strings.Replace(v4, "-40af", "-g0af", 1), strings.Replace(v8, "ab12", "%a12", 1),
		strings.Replace(v8, "b9c", "Z9c", 1), strings.Repeat("8", 1024),
	} {
		if got := ClassifySessionID(value); got != SessionNamespaceDenied {
			t.Errorf("classify malformed ID of length %d: got=%v, want denial", len(value), got)
		}
	}
}
