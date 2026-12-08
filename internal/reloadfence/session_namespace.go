package uploadfence

// SessionNamespace describes which handler may examine a supplied session ID.
// Classifying an ID does not authorize it, normalize it, or establish a session.
type SessionNamespace uint8

const (
	// SessionNamespaceDenied includes malformed IDs and noncanonical or
	// non-RFC-variant members of the reserved version-8 namespace.
	SessionNamespaceDenied SessionNamespace = iota
	SessionNamespaceLegacy
	SessionNamespaceV2
)

// ClassifySessionID must run before any routing, cache lookup, or legacy
// cancellation fallback. Do not branch on only NegotiatedSessionID: that
// would let a UUIDv8 alias fall through to the legacy handler.
func ClassifySessionID(value string) SessionNamespace {
	version, ok := uuidTextVersion(value)
	if !ok {
		return SessionNamespaceDenied
	}
	if version != '8' {
		return SessionNamespaceLegacy
	}
	if NegotiatedSessionID(value) {
		return SessionNamespaceV2
	}
	return SessionNamespaceDenied
}

// Match the UUID text shapes accepted by the application's pinned
// github.com/gofrs/uuid v4.0.0 parser without depending on it. It accepts
// uppercase hex, compact UUIDs, braces, and the literal lowercase urn:uuid:
// prefix. The parser does not validate UUID variant bits, so reserve version 8
// even when those bits would prevent canonical v2 admission.
func uuidTextVersion(value string) (byte, bool) {
	const urnPrefix = "urn:uuid:"
	switch len(value) {
	case 32, 36:
	case 34, 38:
		if value[0] != '{' || value[len(value)-1] != '}' {
			return 0, false
		}
		value = value[1 : len(value)-1]
	case 41, 45:
		if value[:len(urnPrefix)] != urnPrefix {
			return 0, false
		}
		value = value[len(urnPrefix):]
	default:
		return 0, false
	}

	dashed := len(value) == 36
	for i := 0; i < len(value); i++ {
		b := value[i]
		if dashed && (i == 8 || i == 13 || i == 18 || i == 23) {
			if b != '-' {
				return 0, false
			}
			continue
		}
		if !(b >= '0' && b <= '9' || b >= 'a' && b <= 'f' || b >= 'A' && b <= 'F') {
			return 0, false
		}
	}
	if dashed {
		return value[14], true
	}
	return value[12], true
}
