//go:build linux

package reloadobject

import "golang.org/x/sys/unix"

// BindsCanonicalRoot confirms this live handle and its pinned namespace still
// describe the configured root at path, not an accidentally different store.
func (s *StorageRoot) BindsCanonicalRoot(path string) bool {
	if s == nil || s.path != path {
		return false
	}
	root, ns, err := s.acquire()
	if err != nil {
		return false
	}
	defer unix.Close(root)
	defer unix.Close(ns)
	return s.visible(root, ns) == nil
}

// ConfirmsRetainedIdentity binds startup composition to the very same root
// and namespace used for ordinary alias exclusion.
func (g *OrdinaryGate) ConfirmsRetainedIdentity(path string, identity StorageIdentity) bool {
	if g == nil {
		return false
	}
	g.mu.RLock()
	defer g.mu.RUnlock()
	return len(g.roots) != 0 && g.reserved != nil && g.reserved.path == path &&
		g.reserved.Identity() == identity && g.checkReserved() == nil
}
