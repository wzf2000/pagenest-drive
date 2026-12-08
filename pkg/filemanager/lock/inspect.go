package lock

import (
	"errors"
	"time"
)

// Inspect reads live lock metadata without confirming, releasing or renewing it.
// It is used only to verify whether a DAV collection token covers descendants.
func Inspect(ls LockSystem, now time.Time, token string) (LockDetails, error) {
	m, ok := ls.(*memLS)
	if !ok || m == nil {
		return LockDetails{}, errors.New("memlock: unsupported inspection implementation")
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	m.collectExpiredNodes(now)
	n := m.byToken[token]
	if n == nil {
		return LockDetails{}, ErrNoSuchLock
	}
	return n.details, nil
}
