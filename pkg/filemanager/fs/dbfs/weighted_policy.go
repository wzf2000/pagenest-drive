package dbfs

import (
	"context"
	"fmt"

	"github.com/cloudreve/Cloudreve/v4/ent"
	"github.com/cloudreve/Cloudreve/v4/ent/entity"
	"github.com/cloudreve/Cloudreve/v4/ent/file"
	"github.com/cloudreve/Cloudreve/v4/inventory"
	"github.com/cloudreve/Cloudreve/v4/inventory/types"
	"github.com/cloudreve/Cloudreve/v4/pkg/filemanager/fs"
	"github.com/cloudreve/Cloudreve/v4/pkg/serializer"
)

// A navigator context hint can hold an older OwnerModel and group settings.
// New upload authorization must read the current owner/group rather than
// retaining a removed assignment or a previous group membership from a hint.
func (f *DBFS) currentUploadOwner(ctx context.Context, ancestor *File) (*ent.User, error) {
	client := inventory.WithCurrentTx(ctx, f.userClient)
	owner, err := client.GetLoginUserByID(ctx, ancestor.OwnerID())
	if err != nil {
		return nil, fmt.Errorf("failed to load current upload owner: %w", err)
	}
	if owner == nil || owner.Edges.Group == nil {
		return nil, fmt.Errorf("upload owner group is not loaded")
	}
	return owner, nil
}

func (f *DBFS) uploadPolicyClient(ctx context.Context) (inventory.StoragePolicyClient, error) {
	return inventory.WithCurrentTx(ctx, f.storagePolicyClient), nil
}

func eligibleEXTStoragePolicies(candidates []inventory.EXTWeightedStoragePolicy, name string, size int64, omitName bool) ([]inventory.EXTWeightedStoragePolicy, error) {
	return eligibleEXTStoragePoliciesForOperation(candidates, name, size, omitName, true)
}

func eligibleEXTStoragePoliciesForOperation(candidates []inventory.EXTWeightedStoragePolicy, name string, size int64, omitName, uploading bool) ([]inventory.EXTWeightedStoragePolicy, error) {
	if size < 0 {
		return nil, fmt.Errorf("file size must not be negative")
	}
	if !omitName {
		if err := validateFileName(name); err != nil {
			return nil, err
		}
	}
	eligible := make([]inventory.EXTWeightedStoragePolicy, 0, len(candidates))
	var extensionError, sizeError error
	for _, candidate := range candidates {
		if candidate.Policy == nil || candidate.Policy.Settings == nil {
			return nil, fmt.Errorf("storage policy settings are missing")
		}
		if uploading && size == 0 && candidate.Policy.Type == types.PolicyTypeOd {
			if sizeError == nil {
				sizeError = serializer.NewError(serializer.CodePolicyNotAllowed, "OneDrive does not support empty-file uploads", nil)
			}
			continue
		}
		if !omitName {
			if err := validateExtension(name, candidate.Policy); err != nil {
				if extensionError == nil {
					extensionError = err
				}
				continue
			}
		}
		if err := validateFileSize(size, candidate.Policy); err != nil {
			if sizeError == nil {
				sizeError = err
			}
			continue
		}
		eligible = append(eligible, candidate)
	}
	if len(eligible) == 0 {
		if sizeError != nil {
			return nil, sizeError
		}
		if extensionError != nil {
			return nil, extensionError
		}
		return nil, serializer.NewError(serializer.CodePolicyNotAllowed, "No eligible storage policy", nil)
	}
	return eligible, nil
}

// chooseUploadPolicy is deliberately separate from getPreferredPolicy. Listing,
// renaming, existing entities, directory policy metadata and DAV copy validation
// must not consume a random election or silently migrate existing storage.
// The returned policy is pinned by PrepareUpload into the new entity/session.
func (f *DBFS) chooseUploadPolicy(ctx context.Context, ancestor *File, req *fs.UploadRequest) (*ent.StoragePolicy, error) {
	owner, err := f.currentUploadOwner(ctx, ancestor)
	if err != nil {
		return nil, err
	}
	ownerGroup := owner.Edges.Group
	client, err := f.uploadPolicyClient(ctx)
	if err != nil {
		return nil, err
	}
	if !inventory.HasEXTStoragePolicies(ownerGroup) {
		// Preserve the community single-policy behavior, including its treatment
		// of the legacy client-supplied preferred policy field.
		return client.GetByGroup(ctx, ownerGroup)
	}

	requested := req.Props.PreferredStoragePolicy
	if requested < 0 {
		return nil, serializer.NewError(serializer.CodePolicyNotAllowed, "Storage policy is not allowed", nil)
	}
	assignments := ownerGroup.Settings.EXTStoragePolicies
	if err := inventory.ValidateEXTStoragePolicyAssignments(assignments); err != nil {
		return nil, serializer.NewError(serializer.CodePolicyNotAllowed, "Invalid storage policy assignment", err)
	}
	allowed := false
	for _, assignment := range assignments {
		if assignment.PolicyID == requested {
			// The configured pool is the complete allowlist. Neither a disabled
			// entry nor the old base policy outside the pool can be forced.
			allowed = assignment.Weight > 0
			break
		}
	}
	if requested > 0 {
		if !allowed {
			return nil, serializer.NewError(serializer.CodePolicyNotAllowed, "Storage policy is not allowed", nil)
		}
		freshCtx := context.WithValue(ctx, inventory.SkipStoragePolicyCache{}, true)
		policy, err := client.GetPolicyByID(freshCtx, requested)
		if err != nil {
			return nil, fmt.Errorf("failed to load requested storage policy: %w", err)
		}
		if policy == nil || policy.DeletedAt != nil || policy.Settings == nil || !inventory.EXTStoragePolicySupportsUploads(policy) {
			return nil, serializer.NewError(serializer.CodePolicyNotAllowed, "Storage policy is unavailable", nil)
		}
		if req.Props.Size == 0 && policy.Type == types.PolicyTypeOd {
			return nil, serializer.NewError(serializer.CodePolicyNotAllowed, "OneDrive does not support empty-file uploads", nil)
		}
		if err := validateNewFile(req.Props.Uri.Name(), req.Props.Size, policy); err != nil {
			return nil, err
		}
		return policy, nil
	}

	candidates, err := inventory.EXTStoragePolicyCandidates(ctx, client, ownerGroup)
	if err != nil {
		return nil, fmt.Errorf("failed to load storage policy assignments: %w", err)
	}
	eligible, err := eligibleEXTStoragePolicies(candidates, req.Props.Uri.Name(), req.Props.Size, false)
	if err != nil {
		return nil, err
	}
	return inventory.SelectEXTStoragePolicy(eligible)
}

// renameStoragePolicy validates an existing file against its current primary
// entity's actual storage policy in weighted mode. Pool configuration changes
// never migrate that entity, and should not make a legal same-suffix rename use
// an unrelated base policy's upload rules. Ownership and path locks remain the
// responsibility of the original Rename/DAV caller.
func (f *DBFS) renameStoragePolicy(ctx context.Context, target *File) (*ent.StoragePolicy, error) {
	owner, err := f.currentUploadOwner(ctx, target)
	if err != nil {
		return nil, err
	}
	pc, err := f.uploadPolicyClient(ctx)
	if err != nil {
		return nil, err
	}
	if !inventory.HasEXTStoragePolicies(owner.Edges.Group) {
		return pc.GetByGroup(ctx, owner.Edges.Group)
	}
	fc := inventory.WithCurrentTx(ctx, f.fileClient)
	current, err := fc.GetClient().File.Query().Where(file.ID(target.ID()), file.OwnerIDEQ(target.OwnerID()), file.DeletedAtIsNil()).Only(ctx)
	if err != nil {
		return nil, fs.ErrPathNotExist.WithError(err)
	}
	policyID := current.StoragePolicyFiles
	if current.PrimaryEntity > 0 {
		primary, err := fc.GetClient().Entity.Query().Where(entity.ID(current.PrimaryEntity), entity.DeletedAtIsNil(), entity.HasFileWith(file.ID(current.ID))).Only(ctx)
		if err != nil {
			return nil, fs.ErrEntityNotExist.WithError(err)
		}
		policyID = primary.StoragePolicyEntities
	}
	policy, err := pc.GetPolicyByID(context.WithValue(ctx, inventory.SkipStoragePolicyCache{}, true), policyID)
	if err != nil {
		return nil, err
	}
	if policy == nil || policy.DeletedAt != nil || policy.Settings == nil {
		return nil, serializer.NewError(serializer.CodePolicyNotAllowed, "Existing file storage policy is unavailable", nil)
	}
	return policy, nil
}

func (f *DBFS) weightedCopyPool(ctx context.Context, destination *File) ([]inventory.EXTWeightedStoragePolicy, error) {
	owner, err := f.currentUploadOwner(ctx, destination)
	if err != nil {
		return nil, err
	}
	if !inventory.HasEXTStoragePolicies(owner.Edges.Group) {
		return nil, nil
	}
	pc, err := f.uploadPolicyClient(ctx)
	if err != nil {
		return nil, err
	}
	return inventory.EXTStoragePolicyCandidates(ctx, pc, owner.Edges.Group)
}

func (f *DBFS) validateCopyDestination(ctx context.Context, destination *File, name string, size int64) error {
	pool, err := f.weightedCopyPool(ctx, destination)
	if err != nil {
		return err
	}
	if len(pool) > 0 {
		_, err := eligibleEXTStoragePoliciesForOperation(pool, name, size, false, false)
		return err
	}
	policy, err := f.getPreferredPolicy(ctx, destination)
	if err != nil {
		return err
	}
	return validateExtension(name, policy)
}
