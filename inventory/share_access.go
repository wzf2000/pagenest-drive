package inventory

import (
	"context"
	"errors"
	"fmt"

	"github.com/wzf2000/pagenest-drive/ent"
	"github.com/wzf2000/pagenest-drive/ent/share"
	"github.com/wzf2000/pagenest-drive/ent/user"
	"github.com/wzf2000/pagenest-drive/inventory/types"
)

const EXTMaxShareRecipients = 32

var ErrEXTShareAccessDenied = errors.New("named share access denied")

// ValidateEXTShareAccess validates persisted IDs at the inventory boundary, not
// just in the HTTP binder. Empty enabled lists intentionally mean owner-only.
func ValidateEXTShareAccess(ctx context.Context, client *ent.Client, ownerID int, access *types.EXTShareAccess) error {
	if access == nil || !access.Enabled {
		return nil
	}
	if len(access.UserIDs) > EXTMaxShareRecipients {
		return fmt.Errorf("at most %d share recipients are allowed", EXTMaxShareRecipients)
	}
	seen := make(map[int]struct{}, len(access.UserIDs))
	for _, id := range access.UserIDs {
		if id <= 0 || id == ownerID {
			return fmt.Errorf("share recipients must be other registered users")
		}
		if _, ok := seen[id]; ok {
			return fmt.Errorf("share recipients must be unique")
		}
		seen[id] = struct{}{}
	}
	if len(access.UserIDs) == 0 {
		return nil
	}
	if client == nil {
		return fmt.Errorf("share recipient client is not configured")
	}
	count, err := client.User.Query().Where(user.IDIn(access.UserIDs...), user.StatusEQ(user.StatusActive), user.DeletedAtIsNil()).Count(ctx)
	if err != nil {
		return fmt.Errorf("failed to validate share recipients: %w", err)
	}
	if count != len(access.UserIDs) {
		return fmt.Errorf("share recipients must be active registered users")
	}
	return nil
}

// CheckEXTShareAccess supplements, never replaces, password/expiry/download and
// group gates. Administrators do not implicitly bypass named restrictions.
func CheckEXTShareAccess(ctx context.Context, client *ent.Client, shared *ent.Share, actor *ent.User) error {
	if shared == nil {
		return ErrEXTShareAccessDenied
	}
	if shared.Props == nil || shared.Props.EXTAccess == nil || !shared.Props.EXTAccess.Enabled {
		return nil
	}
	access := shared.Props.EXTAccess
	if actor == nil || actor.ID <= 0 || client == nil || len(access.UserIDs) > EXTMaxShareRecipients {
		return ErrEXTShareAccessDenied
	}
	ownerID := 0
	if shared.Edges.User != nil {
		ownerID = shared.Edges.User.ID
	} else {
		owner, err := client.Share.Query().Where(share.ID(shared.ID)).QueryUser().Only(ctx)
		if err != nil {
			return ErrEXTShareAccessDenied
		}
		ownerID = owner.ID
	}
	allowed := actor.ID == ownerID
	seen := make(map[int]struct{}, len(access.UserIDs))
	for _, id := range access.UserIDs {
		if id <= 0 || id == ownerID {
			return ErrEXTShareAccessDenied
		}
		if _, duplicate := seen[id]; duplicate {
			return ErrEXTShareAccessDenied
		}
		seen[id] = struct{}{}
		allowed = allowed || id == actor.ID
	}
	if !allowed {
		return ErrEXTShareAccessDenied
	}
	active, err := client.User.Query().Where(user.ID(actor.ID), user.StatusEQ(user.StatusActive), user.DeletedAtIsNil()).Exist(ctx)
	if err != nil {
		return fmt.Errorf("failed to verify named share recipient: %w", err)
	}
	if !active {
		return ErrEXTShareAccessDenied
	}
	return nil
}
