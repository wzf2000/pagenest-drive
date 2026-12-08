package lock

import (
	"sync"
	"time"

	"github.com/cloudreve/Cloudreve/v4/inventory/types"
)

// ConfirmExact is an optional capability; it does not change LockSystem or
// the legacy Confirm semantics. The exact namespace, path and token (plus
// lock type/application) must match the same unheld live record under mutex.
// A recursive parent, another app's lock, or an expired token is not enough.
func (m *memLS) ConfirmExact(now time.Time, request LockInfo, fileType types.FileType, application string) (func(), error) {
	if m == nil || request.Ns == "" || request.Root == "" || len(request.Token) != 1 || request.Token[0] == "" || application == "" {
		return nil, ErrConfirmationFailed
	}
	token := request.Token[0]
	m.mu.Lock()
	defer m.mu.Unlock()
	m.collectExpiredNodes(now)
	n := m.byToken[token]
	if n == nil || n.held || n.token != token || n.details.Ns != request.Ns || n.details.Root != request.Root ||
		n.details.Type != fileType || n.details.Owner.Application.Type != application {
		return nil, ErrConfirmationFailed
	}
	m.hold(n)
	var once sync.Once
	return func() {
		once.Do(func() {
			m.mu.Lock()
			defer m.mu.Unlock()
			m.unhold(n)
		})
	}, nil
}
