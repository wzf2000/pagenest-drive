package dbfs

import (
	"context"

	"github.com/cloudreve/Cloudreve/v4/internal/reloadfence"
	"github.com/cloudreve/Cloudreve/v4/inventory"
	"github.com/cloudreve/Cloudreve/v4/pkg/filemanager/fs"
	"github.com/cloudreve/Cloudreve/v4/pkg/hashid"
)

type reloadRegistrationKey struct{}
type ReloadRegistration func(context.Context, *fs.UploadSession, *inventory.Tx) error

// WithReloadRegistration opts in from the authenticated v2 workflow only.
// Calling PrepareUpload without this capability cannot publish a v8 session.
func WithReloadRegistration(ctx context.Context, register ReloadRegistration) context.Context {
	return context.WithValue(ctx, reloadRegistrationKey{}, register)
}

func registerReloadPlaceholder(ctx context.Context, session *fs.UploadSession, tx *inventory.Tx) error {
	register, optedIn := ctx.Value(reloadRegistrationKey{}).(ReloadRegistration)
	reserved := uploadfence.NegotiatedSessionID(session.Props.UploadSessionID)
	if !optedIn && !reserved {
		return nil
	}
	if !reserved || register == nil || session.Policy == nil || session.Policy.Settings == nil {
		return uploadfence.ErrRefused
	}
	session.ChunkSize = session.Policy.Settings.ChunkSize
	return register(ctx, session, tx)
}

// protectsReloadPlaceholder is evaluated on the loaded file, not just the
// requested UUID: legacy cancellation has a missing-session fallback.
func protectsReloadPlaceholder(file fs.File) bool {
	for _, entity := range file.Entities() {
		if id := entity.UploadSessionID(); id != nil && id.Version() == 8 {
			return true
		}
	}
	return false
}

// WithReloadPath holds the existing upload path lock throughout one bounded
// disk operation and re-resolves authority before and after it. It does not
// open an inventory transaction or start a writer lease by itself.
func (f *DBFS) WithReloadPath(ctx context.Context, session *fs.UploadSession, operation func(ReloadUploadAuthority) error) error {
	if session == nil || session.Props == nil || session.Props.Uri == nil || session.LockToken == "" || operation == nil {
		return uploadfence.ErrRefused
	}
	if f == nil || f.user == nil || f.hasher == nil || session.UID != f.user.ID {
		return uploadfence.ErrRefused
	}
	canonical, _, ok := reloadAuthorityTarget(session.Props.Uri, hashid.EncodeUserID(f.hasher, f.user.ID))
	if !ok {
		return uploadfence.ErrRefused
	}
	release, err := f.holdReloadUploadPath(canonical, session.LockToken)
	if err != nil {
		return err
	}
	defer release()
	authority, err := f.ResolveReloadUploadAuthority(ctx, session)
	if err != nil {
		return err
	}
	if authority.CanonicalTarget != canonical {
		return uploadfence.ErrRefused
	}
	if err := operation(authority); err != nil {
		return err
	}
	current, err := f.ResolveReloadUploadAuthority(ctx, session)
	if err != nil {
		return err
	}
	if current.Binding != authority.Binding || current.Source != authority.Source || current.OwnerHash != authority.OwnerHash {
		return uploadfence.ErrRefused
	}
	return nil
}
