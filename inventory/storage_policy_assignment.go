package inventory

import (
	"context"
	"crypto/rand"
	"fmt"
	"math"
	"math/big"
	"sort"

	"github.com/cloudreve/Cloudreve/v4/ent"
	"github.com/cloudreve/Cloudreve/v4/ent/group"
	"github.com/cloudreve/Cloudreve/v4/ent/storagepolicy"
	"github.com/cloudreve/Cloudreve/v4/inventory/types"
)

const (
	EXTMaxStoragePolicies     = 32
	EXTMaxStoragePolicyWeight = 1000000
)

// EXTWeightedStoragePolicy is an internal selection candidate, not a public API
// response. The policy contains credentials; callers must build their ordinary
// user response using the existing public StoragePolicy serializer.
type EXTWeightedStoragePolicy struct {
	Policy *ent.StoragePolicy `json:"-"`
	Weight int64              `json:"weight"`
}

// EXTStoragePolicyReferenced also covers weight-zero entries: removing a policy
// requires first removing its administrative configuration reference. Use a
// bounded cursor walk instead of dialect-specific JSON SQL or loading every
// group into memory.
func EXTStoragePolicyReferenced(ctx context.Context, client *ent.Client, policyID int) (bool, error) {
	lastID := 0
	for {
		groups, err := client.Group.Query().Where(group.IDGT(lastID), group.DeletedAtIsNil(), storageQuotaCurrentRead).
			Unique(false).Select(group.FieldID, group.FieldSettings).Order(ent.Asc(group.FieldID)).Limit(200).All(ctx)
		if err != nil {
			return false, fmt.Errorf("failed to check weighted storage policy references: %w", err)
		}
		for _, candidate := range groups {
			lastID = candidate.ID
			if candidate.Settings != nil {
				for _, assignment := range candidate.Settings.EXTStoragePolicies {
					if assignment.PolicyID == policyID {
						return true, nil
					}
				}
			}
		}
		if len(groups) < 200 {
			return false, nil
		}
	}
}

// Configuration writes and deletion serialize on the same policy rows. The
// zero-delta UPDATE takes a real database write lock (including SQLite's writer
// lock before any read), while retaining the policy's configured size limit.
// Callers must keep these locks in the transaction containing the group write
// or policy deletion, not perform an advisory check followed by a separate save.
func lockEXTStoragePolicyRows(ctx context.Context, client *ent.Client, ids []int) error {
	ids = append([]int(nil), ids...)
	sort.Ints(ids)
	previous := 0
	for _, id := range ids {
		if id <= 0 {
			return fmt.Errorf("invalid storage policy ID")
		}
		if id == previous {
			continue
		}
		previous = id
		affected, err := client.StoragePolicy.Update().Where(storagepolicy.ID(id), storagepolicy.DeletedAtIsNil()).AddMaxSize(0).Save(ctx)
		if err != nil {
			return fmt.Errorf("failed to lock storage policy: %w", err)
		}
		if affected == 0 {
			// MySQL changed-rows semantics can return zero for a matched row.
			// Check it through a current locking read, never an older RR view.
			if _, err := client.StoragePolicy.Query().Where(storagepolicy.ID(id), storagepolicy.DeletedAtIsNil(), storageQuotaCurrentRead).
				Unique(false).Select(storagepolicy.FieldID).Only(ctx); err != nil {
				return fmt.Errorf("failed to resolve unchanged storage policy lock: %w", err)
			}
		} else if affected != 1 {
			return fmt.Errorf("storage policy lock affected an unexpected number of rows")
		}
	}
	return nil
}

func HasEXTStoragePolicies(group *ent.Group) bool {
	return group != nil && group.Settings != nil && len(group.Settings.EXTStoragePolicies) != 0
}

// EXTStoragePolicySupportsUploads only covers concrete drivers implemented by
// this independent extension. A relay is transport, not an implementation of an
// unknown or commercial placeholder policy type.
func EXTStoragePolicySupportsUploads(policy *ent.StoragePolicy) bool {
	if policy == nil {
		return false
	}
	switch policy.Type {
	case types.PolicyTypeLocal, types.PolicyTypeRemote, types.PolicyTypeOss,
		types.PolicyTypeCos, types.PolicyTypeS3, types.PolicyTypeObs,
		types.PolicyTypeQiniu, types.PolicyTypeUpyun, types.PolicyTypeOd:
		return true
	default:
		return false
	}
}

// ValidateEXTStoragePolicyAssignments is deliberately independent of an actor.
// Only administrator group-management routes can persist these settings. It is
// also invoked by the inventory write boundary, so internal callers cannot
// store invalid pools and make upload authorization fail unpredictably.
func ValidateEXTStoragePolicyAssignments(assignments []types.EXTStoragePolicyAssignment) error {
	if len(assignments) == 0 {
		return nil
	}
	if len(assignments) > EXTMaxStoragePolicies {
		return fmt.Errorf("at most %d storage policy assignments are allowed", EXTMaxStoragePolicies)
	}
	ids := make(map[int]struct{}, len(assignments))
	var total int64
	for _, assignment := range assignments {
		if assignment.PolicyID <= 0 {
			return fmt.Errorf("storage policy IDs must be positive")
		}
		if _, exists := ids[assignment.PolicyID]; exists {
			return fmt.Errorf("storage policy IDs must be unique")
		}
		ids[assignment.PolicyID] = struct{}{}
		if assignment.Weight < 0 || assignment.Weight > EXTMaxStoragePolicyWeight {
			return fmt.Errorf("storage policy weights must be between 0 and %d", EXTMaxStoragePolicyWeight)
		}
		if int64(assignment.Weight) > math.MaxInt64-total {
			return fmt.Errorf("storage policy total weight overflows")
		}
		total += int64(assignment.Weight)
	}
	if total == 0 {
		return fmt.Errorf("at least one storage policy weight must be positive")
	}
	return nil
}

// ValidateEXTStoragePolicyReferences checks even disabled entries, since a
// configuration must never retain nonexistent or soft-deleted policy IDs.
func ValidateEXTStoragePolicyReferences(ctx context.Context, client *ent.Client, assignments []types.EXTStoragePolicyAssignment) error {
	if err := ValidateEXTStoragePolicyAssignments(assignments); err != nil {
		return err
	}
	if len(assignments) == 0 {
		return nil
	}
	if client == nil {
		return fmt.Errorf("storage policy client is not configured")
	}
	ids := make([]int, 0, len(assignments))
	for _, assignment := range assignments {
		ids = append(ids, assignment.PolicyID)
	}
	found, err := client.StoragePolicy.Query().Where(storagepolicy.IDIn(ids...), storagepolicy.DeletedAtIsNil()).
		Select(storagepolicy.FieldID, storagepolicy.FieldType).All(ctx)
	if err != nil {
		return fmt.Errorf("failed to validate storage policy references: %w", err)
	}
	if len(found) != len(ids) {
		return fmt.Errorf("storage policy assignments reference missing or deleted policies")
	}
	for _, policy := range found {
		if !EXTStoragePolicySupportsUploads(policy) {
			return fmt.Errorf("storage policy assignments require a supported concrete driver")
		}
	}
	return nil
}

// EXTStoragePolicyCandidates loads only the explicitly configured active pool.
// One uncached SQL query keeps deletion and configuration authorization current;
// a cached full policy must never resurrect a deleted or disabled assignment.
func EXTStoragePolicyCandidates(ctx context.Context, client StoragePolicyClient, group *ent.Group) ([]EXTWeightedStoragePolicy, error) {
	if !HasEXTStoragePolicies(group) {
		return nil, nil
	}
	assignments := group.Settings.EXTStoragePolicies
	if err := ValidateEXTStoragePolicyAssignments(assignments); err != nil {
		return nil, err
	}
	ids := make([]int, 0, len(assignments))
	for _, assignment := range assignments {
		if assignment.Weight > 0 {
			ids = append(ids, assignment.PolicyID)
		}
	}
	if client == nil || client.GetClient() == nil {
		return nil, fmt.Errorf("storage policy client is not configured")
	}
	policies, err := client.GetClient().StoragePolicy.Query().Where(
		storagepolicy.IDIn(ids...), storagepolicy.DeletedAtIsNil(),
	).WithNode().All(ctx)
	if err != nil {
		return nil, fmt.Errorf("failed to load weighted storage policies: %w", err)
	}
	byID := make(map[int]*ent.StoragePolicy, len(policies))
	for _, policy := range policies {
		if !EXTStoragePolicySupportsUploads(policy) {
			return nil, fmt.Errorf("weighted storage policy driver is not supported")
		}
		byID[policy.ID] = policy
	}
	result := make([]EXTWeightedStoragePolicy, 0, len(policies))
	for _, assignment := range assignments {
		if assignment.Weight > 0 {
			policy := byID[assignment.PolicyID]
			if policy == nil {
				return nil, fmt.Errorf("weighted storage policy is missing or deleted")
			}
			result = append(result, EXTWeightedStoragePolicy{Policy: policy, Weight: int64(assignment.Weight)})
		}
	}
	return result, nil
}

func SelectEXTStoragePolicy(candidates []EXTWeightedStoragePolicy) (*ent.StoragePolicy, error) {
	var total int64
	for _, candidate := range candidates {
		if candidate.Policy == nil || candidate.Weight <= 0 || candidate.Weight > math.MaxInt64-total {
			return nil, fmt.Errorf("invalid weighted storage policy candidate")
		}
		total += candidate.Weight
	}
	if total == 0 {
		return nil, fmt.Errorf("no eligible weighted storage policy")
	}
	draw, err := rand.Int(rand.Reader, big.NewInt(total))
	if err != nil {
		return nil, fmt.Errorf("failed to select a storage policy: %w", err)
	}
	return selectEXTStoragePolicyAt(candidates, draw.Int64())
}

func selectEXTStoragePolicyAt(candidates []EXTWeightedStoragePolicy, draw int64) (*ent.StoragePolicy, error) {
	if draw < 0 {
		return nil, fmt.Errorf("invalid storage policy selection")
	}
	for _, candidate := range candidates {
		if candidate.Policy == nil || candidate.Weight <= 0 {
			return nil, fmt.Errorf("invalid weighted storage policy candidate")
		}
		if draw < candidate.Weight {
			return candidate.Policy, nil
		}
		draw -= candidate.Weight
	}
	return nil, fmt.Errorf("storage policy selection is outside the pool")
}
