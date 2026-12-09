//go:build linux && go1.24

package local

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"

	"github.com/wzf2000/pagenest-drive/internal/reloadobject"
)

// InstallReloadLocalIsolation takes a preverified, operator-owned authority.
// Install before any queue or handler runs; no request and no retention scan
// may toggle the guard. Closing the gate later fails closed, not to legacy I/O.
func InstallReloadLocalIsolation(gate *reloadobject.OrdinaryGate) error {
	if gate == nil {
		return ErrReloadLocalIsolation
	}
	root := gate.TrustedReservedRootPath()
	if !filepath.IsAbs(root) || filepath.Clean(root) != root || root == "/" {
		return ErrReloadLocalIsolation
	}
	state := &reloadOrdinaryStorage{
		root: root,
		anchor: func(root string, dev, parent, namespace uint64) bool {
			return gate.ConfirmsRetainedIdentity(root, reloadobject.StorageIdentity{Device: dev, RootInode: parent, NamespaceInode: namespace})
		},
		write: func(ctx context.Context, name string, exclusive, truncate bool, offset int64) (*os.File, error) {
			return gate.OpenWrite(ctx, name, reloadobject.OrdinaryWrite{Exclusive: exclusive, Truncate: truncate,
				MakeParents: true, Offset: offset, FileMode: Perm, DirMode: Perm})
		},
		read: gate.OpenRead, remove: gate.Remove, stat: gate.ScanStat, directory: gate.OpenScanDir,
		isReserved: func(err error) bool { return errors.Is(err, reloadobject.ErrReservedPath) },
		retainedKey: func(name string) bool {
			if reloadobject.ClassifyResolvedLocalPath(root, name) != reloadobject.PathReserved || !strings.HasSuffix(name, ".bin") {
				return false
			}
			key := strings.TrimSuffix(filepath.Base(name), ".bin")
			loc, err := reloadobject.ForSessionKey(key)
			return err == nil && filepath.Join(root, filepath.FromSlash(loc.RelativeKey)) == name
		},
	}
	if !reloadOrdinary.CompareAndSwap(nil, state) {
		return ErrReloadLocalIsolation
	}
	return nil
}

func ReloadLocalIsolationConfirmsIdentity(root string, identity reloadobject.StorageIdentity) bool {
	state := reloadOrdinary.Load()
	return state != nil && state.root == root && state.anchor != nil &&
		state.anchor(root, identity.Device, identity.RootInode, identity.NamespaceInode)
}
