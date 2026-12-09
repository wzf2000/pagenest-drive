package share

import (
	"net/url"

	"github.com/wzf2000/pagenest-drive/ent"
	"github.com/wzf2000/pagenest-drive/inventory"
	"github.com/wzf2000/pagenest-drive/inventory/types"
	"github.com/wzf2000/pagenest-drive/pkg/filemanager/fs"
	"github.com/wzf2000/pagenest-drive/pkg/filemanager/fs/dbfs"
	"github.com/wzf2000/pagenest-drive/pkg/hashid"
	"github.com/wzf2000/pagenest-drive/service/explorer"
	"github.com/samber/lo"
)

type ListShareResponse struct {
	Shares     []explorer.Share             `json:"shares"`
	Pagination *inventory.PaginationResults `json:"pagination"`
}

func BuildListShareResponse(res *inventory.ListShareResult, hasher hashid.Encoder, base *url.URL, requester *ent.User, unlocked bool) *ListShareResponse {
	var infos []explorer.Share
	for _, share := range res.Shares {
		// Defense in depth: non-owners cannot see a restricted share here,
		// even if another caller does not request the profile SQL filter.
		if share.Props != nil && share.Props.EXTAccess != nil && share.Props.EXTAccess.Enabled && requester.ID != share.Edges.User.ID {
			continue
		}
		expired := inventory.IsValidShare(share) != nil
		shareName := share.Edges.File.Name
		if share.Edges.File.FileChildren == 0 && len(share.Edges.File.Edges.Metadata) >= 0 {
			// For files in trash bin, read the real name from metadata
			restoreUri, found := lo.Find(share.Edges.File.Edges.Metadata, func(m *ent.Metadata) bool {
				return m.Name == dbfs.MetadataRestoreUri
			})
			if found {
				uri, err := fs.NewUriFromString(restoreUri.Value)
				if err == nil {
					shareName = uri.Name()
				}
			}
		}

		info := explorer.BuildShare(share, base, hasher, requester, share.Edges.User, shareName,
			types.FileType(share.Edges.File.Type), unlocked, expired)
		attachEXTShareAccess(info, share, requester, hasher, unlocked)
		infos = append(infos, *info)
	}

	return &ListShareResponse{
		Shares:     infos,
		Pagination: res.PaginationResults,
	}
}

// Restricted identities are management data, not public share information.
// management must be explicitly requested, in addition to the real owner check.
func attachEXTShareAccess(info *explorer.Share, shared *ent.Share, requester *ent.User, hasher hashid.Encoder, management bool) {
	if !management || info == nil || shared == nil || requester == nil || shared.Edges.User == nil ||
		requester.ID != shared.Edges.User.ID {
		return
	}
	info.EXTDelivery = explorer.BuildShareDeliveryDTO(shared)
	if shared.Props == nil || shared.Props.EXTAccess == nil {
		return
	}
	access := shared.Props.EXTAccess
	info.EXTAccess = &explorer.EXTShareAccessResponse{Enabled: access.Enabled, UserIDs: make([]string, 0, len(access.UserIDs))}
	for _, id := range access.UserIDs {
		info.EXTAccess.UserIDs = append(info.EXTAccess.UserIDs, hashid.EncodeUserID(hasher, id))
	}
}
