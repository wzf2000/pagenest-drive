//go:build linux && go1.24

package dbfs

import (
	"context"
	"path/filepath"

	"github.com/wzf2000/pagenest-drive/internal/reloadfence"
	"github.com/wzf2000/pagenest-drive/internal/reloadobject"
	"github.com/wzf2000/pagenest-drive/inventory"
	"github.com/wzf2000/pagenest-drive/pkg/filemanager/driver/local"
	"github.com/wzf2000/pagenest-drive/pkg/filemanager/fs"
)

// PrepareRetainedReload assigns a private disk locator to one fresh v8 upload.
// Only a server-composed storage root with installed ordinary exclusion is
// admitted. The caller has already generated the UUID and checked metadata.
// Publish the original upload journal via register on the same inventory Tx;
// the companion record is inserted before any placeholder/quotas commit.
func (f *DBFS) PrepareRetainedReload(ctx context.Context, input *fs.UploadRequest, storageRoot string,
	register ReloadRegistration) (*fs.UploadSession, error) {
	if ctx == nil || ctx.Value(inventory.TxCtx{}) != nil || ctx.Value(reloadRetainedPrepareKey{}) != nil || f == nil ||
		input == nil || input.Props == nil || input.Props.Uri == nil || input.Props.SavePath != "" || input.Props.EntityType != nil ||
		input.ImportFrom != nil || input.File != nil || input.Mode != fs.ModeNone || input.Offset != 0 || register == nil ||
		!local.ReloadLocalIsolationOwnsRoot(storageRoot) {
		return nil, uploadfence.ErrRefused
	}
	loc, err := reloadobject.ForSession(input.Props.UploadSessionID)
	if err != nil {
		return nil, uploadfence.ErrRefused
	}
	req := *input
	req.Props = input.Props.Copy()
	req.Props.SavePath = filepath.Join(storageRoot, filepath.FromSlash(loc.RelativeKey))
	ctx = context.WithValue(ctx, reloadRetainedPrepareKey{}, reloadRetainedPrepare{root: storageRoot, request: &req})
	ctx = WithReloadRegistration(ctx, func(ctx context.Context, s *fs.UploadSession, tx *inventory.Tx) error {
		a, err := f.ResolveReloadUploadAuthorityInTx(ctx, s)
		if err != nil {
			return err
		}
		if err := register(ctx, s, tx); err != nil {
			return err
		}
		return f.registerRetainedReloadOn(ctx, a, tx, storageRoot)
	})
	return f.PrepareUpload(ctx, &req)
}
