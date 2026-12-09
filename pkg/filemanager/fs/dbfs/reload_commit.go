package dbfs

import (
	"context"
	"errors"
	"maps"
	"strings"
	"time"

	"github.com/wzf2000/pagenest-drive/ent"
	"github.com/wzf2000/pagenest-drive/internal/reloadfence"
	"github.com/wzf2000/pagenest-drive/internal/reloadflow"
	"github.com/wzf2000/pagenest-drive/inventory"
	"github.com/wzf2000/pagenest-drive/inventory/types"
	"github.com/wzf2000/pagenest-drive/pkg/filemanager/fs"
	"github.com/wzf2000/pagenest-drive/pkg/filemanager/lock"
	"github.com/wzf2000/pagenest-drive/pkg/serializer"
)

// ReloadUploadCommit is only for the final durable write of a negotiated,
// fresh local file. The flow's terminal journal update and DBFS promotion
// commit together. No post-commit network/storage work can undo promotion.
func (f *DBFS) ReloadUploadCommit(session *fs.UploadSession, expected uploadflow.Session) uploadflow.TerminalTransaction {
	return f.reloadUploadTerminal(session, expected, nil,
		func(ctx context.Context, fc inventory.FileClient, _ *inventory.Tx, current ReloadUploadAuthority) ([]int, error) {
			model := current.fileModel
			metadata := maps.Clone(session.Props.Metadata)
			// Request metadata is public file data, not a second channel for
			// publishing the upload marker, disabling thumbnails or setting
			// another DBFS-owned flag. The manager should validate this at start.
			for key := range metadata {
				lower := strings.ToLower(key)
				if strings.HasPrefix(lower, MetadataSysPrefix) || strings.HasPrefix(lower, ThumbMetadataPrefix) {
					return nil, uploadfence.ErrRefused
				}
			}
			if err := fc.UpgradePlaceholder(ctx, model, session.Props.LastModified, current.entityModel.ID, types.EntityTypeVersion); err != nil {
				return nil, serializer.NewError(serializer.CodeDBError, "Failed to promote negotiated upload placeholder", err)
			}
			if len(metadata) > 0 {
				if err := fc.UpsertMetadata(ctx, model, metadata, nil); err != nil {
					return nil, serializer.NewError(serializer.CodeDBError, "Failed to apply negotiated upload metadata", err)
				}
			}
			// Do this last so even an equivalent key under a database's
			// collation cannot leave the staging markers on a completed file.
			if err := fc.RemoveMetadata(ctx, model, MetadataUploadSessionID, ThumbDisabledKey); err != nil {
				return nil, serializer.NewError(serializer.CodeDBError, "Failed to clear negotiated upload metadata", err)
			}
			// Authority requires one version entity and no primary, thumbnail,
			// or older version. This cannot require version pruning. The fresh
			// placeholder already reserved its complete size, so add no charge.
			return nil, nil
		})
}

// ReloadUploadCancel deletes only the exact negotiated fresh placeholder and
// deducts its already-reserved quota with the terminal journal update. The
// optional recycler receives exactly that stale entity ID only after commit;
// an enqueue error is warning-only and leaves the ordinary stale-entity sweep
// free to retry. It does not authorize a direct unlink before SQL commit.
func (f *DBFS) ReloadUploadCancel(session *fs.UploadSession, expected uploadflow.Session,
	onCommitted func(context.Context, []int) error) uploadflow.TerminalTransaction {
	return f.reloadUploadTerminal(session, expected, onCommitted,
		func(ctx context.Context, fc inventory.FileClient, tx *inventory.Tx, current ReloadUploadAuthority) ([]int, error) {
			model, object := current.fileModel, current.entityModel
			stale, diff, err := fc.Delete(ctx, []*ent.File{model}, nil)
			if err != nil {
				return nil, serializer.NewError(serializer.CodeDBError, "Failed to cancel negotiated upload placeholder", err)
			}
			if len(stale) != 1 || stale[0] == nil || stale[0].ID != object.ID || stale[0].ReferenceCount != 0 ||
				stale[0].Source != current.Source || len(diff) != 1 || diff[model.OwnerID] != -current.Binding.TotalBytes {
				return nil, uploadfence.ErrRefused
			}
			tx.AppendStorageDiff(diff)
			return []int{object.ID}, nil
		})
}

type reloadUploadMutation func(context.Context, inventory.FileClient, *inventory.Tx, ReloadUploadAuthority) ([]int, error)

type reloadUploadSettlement = func(context.Context, uploadfence.ApplicationTx) error
type reloadUploadTerminalMutation func(context.Context, inventory.FileClient, *inventory.Tx, ReloadUploadAuthority, reloadUploadSettlement) ([]int, error)

// The legacy cancellation and promotion sequence is unchanged. A retained
// manual cancellation instead settles inside the mutation, between its
// private pre-claim check and exact detach/outbox steps, on this same tx.
func (f *DBFS) reloadUploadTerminal(session *fs.UploadSession, expected uploadflow.Session,
	onCommitted func(context.Context, []int) error, mutate reloadUploadMutation) uploadflow.TerminalTransaction {
	if mutate == nil {
		return func(context.Context, reloadUploadSettlement) error { return uploadfence.ErrRefused }
	}
	return f.reloadUploadTerminalIn(session, expected, onCommitted,
		func(ctx context.Context, fc inventory.FileClient, tx *inventory.Tx, current ReloadUploadAuthority, settle reloadUploadSettlement) ([]int, error) {
			stale, err := mutate(ctx, fc, tx, current)
			if err != nil {
				return nil, err
			}
			return stale, settle(ctx, tx)
		})
}

func (f *DBFS) reloadUploadTerminalIn(session *fs.UploadSession, expected uploadflow.Session,
	onCommitted func(context.Context, []int) error, mutate reloadUploadTerminalMutation) uploadflow.TerminalTransaction {
	return func(ctx context.Context, settle reloadUploadSettlement) error {
		if ctx == nil || ctx.Value(inventory.TxCtx{}) != nil || f == nil || f.user == nil || f.userClient == nil ||
			f.ls == nil || session == nil || session.LockToken == "" || settle == nil || mutate == nil {
			return uploadfence.ErrRefused
		}
		// Use pooled reads only before SQL starts. ResolveReloadUploadAuthority
		// proves a canonical ordinary owned path all the way to the user's root.
		before, err := f.ResolveReloadUploadAuthority(ctx, session)
		if err != nil {
			return err
		}
		if before.Binding != expected.Binding || before.OwnerHash != expected.Owner {
			return uploadfence.ErrRefused
		}
		token := session.LockToken
		release, err := f.holdReloadUploadPath(before.CanonicalTarget, token)
		if err != nil {
			return err
		}
		held := true
		defer func() {
			if held {
				release()
			}
		}()

		fc, tx, txCtx, err := inventory.WithTx(ctx, f.fileClient)
		if err != nil {
			return serializer.NewError(serializer.CodeDBError, "Failed to start negotiated upload transaction", err)
		}
		submitted := false
		defer func() {
			if !submitted {
				_ = inventory.Rollback(tx)
			}
		}()
		// Match other DBFS file mutations: path guard, write-current owner
		// lock, and only then file/entity reads and writes on the outer tx.
		if err := f.lockStorageUsers(txCtx, tx, f.user.ID); err != nil {
			return err
		}
		current, err := f.ResolveReloadUploadAuthorityInTx(txCtx, session)
		if err != nil {
			return err
		}
		if current.Binding != expected.Binding || current.OwnerHash != expected.Owner ||
			current.CanonicalTarget != before.CanonicalTarget || current.Source != before.Source ||
			!exactReloadUploadModels(current, f.user.ID) {
			return uploadfence.ErrRefused
		}
		stale, err := mutate(txCtx, fc, tx, current, settle)
		if err != nil {
			return err
		}
		// This method owns counter application/rollback. Once COMMIT is
		// submitted its result may be ambiguous; do not follow with a second
		// rollback, physical removal, or a legacy fallback.
		submitted = true
		if err := inventory.CommitWithStorageDiff(txCtx, tx, f.l, f.userClient); err != nil {
			return serializer.NewError(serializer.CodeDBError, "Failed to commit negotiated upload change", err)
		}

		release()
		held = false
		if err := f.ls.Unlock(time.Now(), token); err != nil && !errors.Is(err, lock.ErrNoSuchLock) && f.l != nil {
			f.l.Warning("Failed to retire a committed negotiated upload lock")
		}
		if onCommitted != nil && len(stale) != 0 {
			// Deliberately pass the pre-transaction context. Callback failure
			// cannot downgrade a known SQL commit to an upload failure.
			if err := onCommitted(ctx, stale); err != nil && f.l != nil {
				f.l.Warning("Failed to queue a committed negotiated upload recycle")
			}
		}
		return nil
	}
}

func exactReloadUploadModels(current ReloadUploadAuthority, owner int) bool {
	f, e := current.fileModel, current.entityModel
	if f == nil || e == nil || f.ID <= 0 || f.OwnerID != owner || int64(f.ID) != current.Binding.FileID ||
		f.Type != int(types.FileTypeFile) || f.Size != 0 || f.PrimaryEntity != 0 || f.IsSymbolic || f.DeletedAt != nil ||
		e.ID <= 0 || int64(e.ID) != current.Binding.EntityID || e.Type != int(types.EntityTypeVersion) ||
		e.ReferenceCount != 1 || e.Size != current.Binding.TotalBytes || e.Source != current.Source || e.DeletedAt != nil ||
		e.UploadSessionID == nil || e.UploadSessionID.String() != current.Binding.SessionID {
		return false
	}
	entities, err := f.Edges.EntitiesOrErr()
	return err == nil && len(entities) == 1 && entities[0] == e
}

func (f *DBFS) holdReloadUploadPath(canonicalTarget, token string) (func(), error) {
	uri, err := fs.NewUriFromString(canonicalTarget)
	if err != nil || uri.Path() == "/" || token == "" {
		return nil, uploadfence.ErrRefused
	}
	exact, ok := f.ls.(interface {
		ConfirmExact(time.Time, lock.LockInfo, types.FileType, string) (func(), error)
	})
	if !ok {
		// Other LockSystem implementations need an atomic exact match of
		// their own: falling back to recursive Confirm is unsafe here.
		return nil, uploadfence.ErrRefused
	}
	ns, target, _ := lockTupleFromUri(uri, f.user, f.hasher)
	release, err := exact.ConfirmExact(time.Now(), lock.LockInfo{Ns: ns, Root: target, Token: []string{token}},
		types.FileTypeFile, string(fs.ApplicationUpload))
	if err != nil {
		return nil, fs.ErrLockExpired.WithError(err)
	}
	if release == nil {
		return nil, uploadfence.ErrRefused
	}
	return release, nil
}
