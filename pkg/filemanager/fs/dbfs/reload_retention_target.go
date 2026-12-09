package dbfs

import (
	"context"
	"path/filepath"

	"github.com/wzf2000/pagenest-drive/ent"
	"github.com/wzf2000/pagenest-drive/internal/reloadfence"
	"github.com/wzf2000/pagenest-drive/internal/reloadobject"
	"github.com/wzf2000/pagenest-drive/inventory/types"
	"github.com/wzf2000/pagenest-drive/pkg/filemanager/driver/local"
	"github.com/wzf2000/pagenest-drive/pkg/filemanager/fs"
)

type reloadRetainedPrepareKey struct{}

type reloadRetainedPrepare struct {
	root    string
	request *fs.UploadRequest
}

func retainedReloadTarget(ctx context.Context, req *fs.UploadRequest, policy *ent.StoragePolicy, fileExisted bool) (bool, error) {
	op, present := ctx.Value(reloadRetainedPrepareKey{}).(reloadRetainedPrepare)
	if !present {
		return false, nil
	}
	if !local.ReloadLocalIsolationOwnsRoot(op.root) || req == nil || req != op.request || req.Props == nil || fileExisted ||
		req.ImportFrom != nil || req.Mode != fs.ModeNone || req.Offset != 0 || req.Props.EntityType != nil || policy == nil ||
		policy.Type != types.PolicyTypeLocal || policy.NodeID != 0 || policy.Settings == nil || policy.Settings.Relay ||
		policy.ID != req.Props.PreferredStoragePolicy || policy.Settings.ChunkSize <= 0 || policy.Settings.ChunkSize >= req.Props.Size {
		return false, uploadfence.ErrRefused
	}
	loc, err := reloadobject.ForSession(req.Props.UploadSessionID)
	if err != nil || req.Props.SavePath != filepath.Join(op.root, filepath.FromSlash(loc.RelativeKey)) {
		return false, uploadfence.ErrRefused
	}
	return true, nil
}
