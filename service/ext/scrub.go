package ext

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/cloudreve/Cloudreve/v4/application/dependency"
	"github.com/cloudreve/Cloudreve/v4/ent"
	"github.com/cloudreve/Cloudreve/v4/ent/auditlog"
	"github.com/cloudreve/Cloudreve/v4/ent/storagescrubrun"
	"github.com/cloudreve/Cloudreve/v4/inventory"
	"github.com/cloudreve/Cloudreve/v4/inventory/types"
	"github.com/cloudreve/Cloudreve/v4/pkg/audit"
	"github.com/cloudreve/Cloudreve/v4/pkg/filemanager/manager"
	"github.com/cloudreve/Cloudreve/v4/pkg/hashid"
	"github.com/cloudreve/Cloudreve/v4/pkg/serializer"
	"github.com/cloudreve/Cloudreve/v4/pkg/util"
)

const (
	defaultScrubOrphanGrace = 10 * time.Minute
	scrubQuarantineDirName  = ".pagenest-quarantine"
	maxScrubSummarySamples  = 200
)

type (
	TriggerScrubInput struct {
		PolicyID          *int   `json:"policy_id"`
		Mode              string `json:"mode"`
		FixRefcounts      bool   `json:"fix_refcounts"`
		QuarantineOrphans bool   `json:"quarantine_orphans"`
		DeleteOrphans     bool   `json:"delete_orphans"`
	}

	ScrubRunDTO struct {
		ID                   string                     `json:"id"`
		PolicyID             *int                       `json:"policy_id,omitempty"`
		Mode                 string                     `json:"mode"`
		Status               string                     `json:"status"`
		TriggeredBy          *int                       `json:"triggered_by,omitempty"`
		ScannedEntities      int64                      `json:"scanned_entities"`
		ScannedFilesOnDisk   int64                      `json:"scanned_files_on_disk"`
		MissingPhysicalCount int64                      `json:"missing_physical_count"`
		OrphanFileCount      int64                      `json:"orphan_file_count"`
		OrphanBytes          int64                      `json:"orphan_bytes"`
		RefcountDriftCount   int64                      `json:"refcount_drift_count"`
		RepairedCount        int64                      `json:"repaired_count"`
		Summary              *types.StorageScrubSummary `json:"summary,omitempty"`
		StartedAt            time.Time                  `json:"started_at"`
		FinishedAt           *time.Time                 `json:"finished_at,omitempty"`
		CreatedAt            time.Time                  `json:"created_at"`
	}

	ScrubRunListResponse struct {
		Items      []ScrubRunDTO                `json:"items"`
		Pagination *inventory.PaginationResults `json:"pagination"`
	}

	ScrubOption func(*scrubConfig)

	scrubConfig struct {
		orphanGracePeriod time.Duration
		nowFunc           func() time.Time
	}
)

// WithScrubOrphanGracePeriod overrides the 10-minute new-file protection window (tests only).
func WithScrubOrphanGracePeriod(d time.Duration) ScrubOption {
	return func(c *scrubConfig) {
		c.orphanGracePeriod = d
	}
}

// WithScrubNowFunc overrides the current time source (tests only).
func WithScrubNowFunc(fn func() time.Time) ScrubOption {
	return func(c *scrubConfig) {
		if fn != nil {
			c.nowFunc = fn
		}
	}
}

func TriggerScrub(ctx context.Context, req *TriggerScrubInput, opts ...ScrubOption) (*ScrubRunDTO, error) {
	dep := dependency.FromContext(ctx)
	if req == nil {
		req = &TriggerScrubInput{}
	}
	modeStr := strings.ToLower(strings.TrimSpace(req.Mode))
	if modeStr == "" {
		modeStr = string(storagescrubrun.ModeDryRun)
	}
	var mode storagescrubrun.Mode
	switch modeStr {
	case string(storagescrubrun.ModeDryRun):
		mode = storagescrubrun.ModeDryRun
	case string(storagescrubrun.ModeRepair):
		mode = storagescrubrun.ModeRepair
	default:
		return nil, serializer.NewError(serializer.CodeParamErr, "Invalid scrub mode", nil)
	}
	if req.QuarantineOrphans && req.DeleteOrphans {
		return nil, serializer.NewError(serializer.CodeParamErr, "quarantine_orphans and delete_orphans are mutually exclusive", nil)
	}
	if mode == storagescrubrun.ModeRepair && !req.FixRefcounts && !req.QuarantineOrphans && !req.DeleteOrphans {
		return nil, serializer.NewError(serializer.CodeParamErr, "Repair mode requires at least one repair action", nil)
	}

	cfg := scrubConfig{
		orphanGracePeriod: defaultScrubOrphanGrace,
		nowFunc:           time.Now,
	}
	for _, opt := range opts {
		if opt != nil {
			opt(&cfg)
		}
	}

	scrubClient := dep.ScrubRunClient()
	policies, err := scrubClient.ListLocalPolicies(ctx, req.PolicyID)
	if err != nil {
		return nil, serializer.NewError(serializer.CodeDBError, "Failed to load local storage policies", err)
	}
	if req.PolicyID != nil && *req.PolicyID > 0 && len(policies) == 0 {
		return nil, serializer.NewError(serializer.CodeNotFound, "Local storage policy not found", nil)
	}

	var triggeredBy *int
	if actor := inventory.UserFromContext(ctx); actor != nil && !inventory.IsAnonymousUser(actor) {
		uid := actor.ID
		triggeredBy = &uid
	}

	run, err := scrubClient.CreateRun(ctx, &inventory.CreateScrubRunParams{
		PolicyID:    req.PolicyID,
		Mode:        mode,
		Status:      storagescrubrun.StatusRunning,
		TriggeredBy: triggeredBy,
		StartedAt:   cfg.nowFunc().UTC(),
		Summary:     &types.StorageScrubSummary{},
	})
	if err != nil {
		return nil, serializer.NewError(serializer.CodeDBError, "Failed to create storage scrub run", err)
	}

	summary := &types.StorageScrubSummary{}
	var (
		scannedEntities      int64
		scannedFilesOnDisk   int64
		missingPhysicalCount int64
		orphanFileCount      int64
		orphanBytes          int64
		refcountDriftCount   int64
		repairedCount        int64
		runStatus            = storagescrubrun.StatusCompleted
	)

	kv := dep.KV()
	for _, policy := range policies {
		knownPaths := make(map[string]struct{})

		// Pass 1: Active entities — detect refcount drifts and missing physical files.
		afterID := 0
		for {
			entities, qErr := scrubClient.ListEntitiesByPolicy(ctx, policy.ID, false, afterID, 500)
			if qErr != nil {
				runStatus = storagescrubrun.StatusFailed
				summary.Errors = appendCappedStr(summary.Errors, qErr.Error(), 50)
				break
			}
			if len(entities) == 0 {
				break
			}
			ids := make([]int, len(entities))
			for i, e := range entities {
				ids[i] = e.ID
				afterID = e.ID
			}
			linkCounts, cErr := scrubClient.CountFileEntityLinks(ctx, ids)
			if cErr != nil {
				runStatus = storagescrubrun.StatusFailed
				summary.Errors = appendCappedStr(summary.Errors, cErr.Error(), 50)
				break
			}

			for _, e := range entities {
				scannedEntities++
				if e.UploadSessionID != nil && kv != nil {
					if _, active := kv.Get(manager.UploadSessionCachePrefix + e.UploadSessionID.String()); active {
						continue
					}
				}
				actualLinks := linkCounts[e.ID]
				if e.ReferenceCount != actualLinks {
					refcountDriftCount++
					if len(summary.RefcountDrifts) < maxScrubSummarySamples {
						summary.RefcountDrifts = append(summary.RefcountDrifts, types.StorageScrubDriftItem{
							EntityID:         e.ID,
							PolicyID:         policy.ID,
							Source:           e.Source,
							RecordedRefCount: e.ReferenceCount,
							ActualLinkCount:  actualLinks,
						})
					} else {
						summary.Truncated = true
					}
					if mode == storagescrubrun.ModeRepair && req.FixRefcounts {
						oldCnt, newCnt, changed, fixErr := scrubClient.FixEntityRefcountAtomic(ctx, e.ID)
						if fixErr != nil {
							summary.Errors = appendCappedStr(summary.Errors, fmt.Sprintf("fix refcount entity %d: %v", e.ID, fixErr), 50)
						} else if changed {
							repairedCount++
							if len(summary.Repaired) < maxScrubSummarySamples {
								summary.Repaired = append(summary.Repaired, types.StorageScrubRepairedItem{
									Kind:   "refcount",
									Target: fmt.Sprintf("entity:%d", e.ID),
									Detail: fmt.Sprintf("%d -> %d", oldCnt, newCnt),
								})
							}
						}
					}
				}

				if e.ReferenceCount <= 0 && actualLinks == 0 {
					continue
				}
				if strings.TrimSpace(e.Source) == "" {
					continue
				}
				absPath, pathErr := canonicalEntityDiskPath(e.Source)
				if pathErr != nil {
					summary.Errors = appendCappedStr(summary.Errors, fmt.Sprintf("invalid source entity %d: %v", e.ID, pathErr), 50)
					continue
				}
				if _, statErr := os.Stat(absPath); statErr != nil && errors.Is(statErr, os.ErrNotExist) {
					missingPhysicalCount++
					if len(summary.MissingPhysical) < maxScrubSummarySamples {
						summary.MissingPhysical = append(summary.MissingPhysical, types.StorageScrubMissingItem{
							EntityID: e.ID,
							PolicyID: policy.ID,
							Source:   e.Source,
							Size:     e.Size,
						})
					} else {
						summary.Truncated = true
					}
				}
			}
		}

		// Pass 2: Collect all entity sources (including soft-deleted/claimed) before walking disk.
		afterAllID := 0
		for {
			allEntities, qErr := scrubClient.ListEntitiesByPolicy(ctx, policy.ID, true, afterAllID, 500)
			if qErr != nil {
				runStatus = storagescrubrun.StatusFailed
				summary.Errors = appendCappedStr(summary.Errors, qErr.Error(), 50)
				break
			}
			if len(allEntities) == 0 {
				break
			}
			for _, e := range allEntities {
				afterAllID = e.ID
				if strings.TrimSpace(e.Source) == "" {
					continue
				}
				if absPath, pErr := canonicalEntityDiskPath(e.Source); pErr == nil {
					knownPaths[absPath] = struct{}{}
				}
			}
		}

		// Pass 3: Walk local policy root to find unreferenced orphan files.
		policyRoot, rootOK, warn := resolveLocalPolicyRoot(policy.DirNameRule)
		if !rootOK {
			if warn != "" {
				summary.Warnings = appendCappedStr(summary.Warnings, fmt.Sprintf("policy %d (%s): %s", policy.ID, policy.Name, warn), 50)
			}
			continue
		}
		rootInfo, statErr := os.Stat(policyRoot)
		if statErr != nil {
			if errors.Is(statErr, os.ErrNotExist) {
				continue
			}
			summary.Warnings = appendCappedStr(summary.Warnings, fmt.Sprintf("policy %d (%s): cannot inspect %s: %v", policy.ID, policy.Name, policyRoot, statErr), 50)
			continue
		}
		if !rootInfo.IsDir() {
			summary.Warnings = appendCappedStr(summary.Warnings, fmt.Sprintf("policy %d (%s): root is not a directory", policy.ID, policy.Name), 50)
			continue
		}

		now := cfg.nowFunc()
		var orphanCandidates []types.StorageScrubOrphanItem
		walkErr := filepath.WalkDir(policyRoot, func(path string, entry fs.DirEntry, wErr error) error {
			if wErr != nil {
				summary.Errors = appendCappedStr(summary.Errors, fmt.Sprintf("walk %s: %v", path, wErr), 50)
				return nil
			}
			if entry.IsDir() {
				if entry.Name() == scrubQuarantineDirName {
					return filepath.SkipDir
				}
				return nil
			}
			if entry.Type()&os.ModeSymlink != 0 {
				return nil
			}
			info, infoErr := entry.Info()
			if infoErr != nil || !info.Mode().IsRegular() {
				return nil
			}
			scannedFilesOnDisk++

			absWalkPath, absErr := canonicalDiskPath(path)
			if absErr != nil {
				return nil
			}
			if _, referenced := knownPaths[absWalkPath]; referenced {
				return nil
			}
			if cfg.orphanGracePeriod > 0 && now.Sub(info.ModTime()) < cfg.orphanGracePeriod {
				// Skip newly created files to avoid racing in-flight upload registration.
				return nil
			}

			relPath, relErr := filepath.Rel(policyRoot, absWalkPath)
			if relErr != nil || relPath == ".." || strings.HasPrefix(relPath, ".."+string(filepath.Separator)) {
				return nil
			}
			relSlash := filepath.ToSlash(relPath)

			orphanFileCount++
			orphanBytes += info.Size()
			item := types.StorageScrubOrphanItem{
				PolicyID:     policy.ID,
				RelativePath: relSlash,
				FullPath:     absWalkPath,
				Size:         info.Size(),
				ModifiedAt:   info.ModTime().UTC(),
			}
			if len(summary.Orphans) < maxScrubSummarySamples {
				summary.Orphans = append(summary.Orphans, item)
			} else {
				summary.Truncated = true
			}
			if mode == storagescrubrun.ModeRepair && (req.QuarantineOrphans || req.DeleteOrphans) {
				orphanCandidates = append(orphanCandidates, item)
			}
			return nil
		})
		if walkErr != nil {
			summary.Errors = appendCappedStr(summary.Errors, walkErr.Error(), 50)
		}

		for _, cand := range orphanCandidates {
			if req.QuarantineOrphans {
				quarantineBase := filepath.Join(policyRoot, scrubQuarantineDirName, fmt.Sprintf("run-%d", run.ID))
				dst := filepath.Join(quarantineBase, filepath.FromSlash(cand.RelativePath))
				relCheck, relErr := filepath.Rel(quarantineBase, dst)
				if relErr != nil || relCheck == ".." || strings.HasPrefix(relCheck, ".."+string(filepath.Separator)) {
					summary.Errors = appendCappedStr(summary.Errors, fmt.Sprintf("unsafe quarantine path for %s", cand.RelativePath), 50)
					continue
				}
				if mkErr := os.MkdirAll(filepath.Dir(dst), 0o755); mkErr != nil {
					summary.Errors = appendCappedStr(summary.Errors, fmt.Sprintf("quarantine mkdir %s: %v", cand.RelativePath, mkErr), 50)
					continue
				}
				if mvErr := os.Rename(cand.FullPath, dst); mvErr != nil {
					summary.Errors = appendCappedStr(summary.Errors, fmt.Sprintf("quarantine %s: %v", cand.RelativePath, mvErr), 50)
					continue
				}
				repairedCount++
				if len(summary.Repaired) < maxScrubSummarySamples {
					summary.Repaired = append(summary.Repaired, types.StorageScrubRepairedItem{
						Kind:   "quarantine_orphan",
						Target: cand.RelativePath,
						Detail: dst,
					})
				}
			} else if req.DeleteOrphans {
				if rmErr := os.Remove(cand.FullPath); rmErr != nil {
					summary.Errors = appendCappedStr(summary.Errors, fmt.Sprintf("delete orphan %s: %v", cand.RelativePath, rmErr), 50)
					continue
				}
				repairedCount++
				if len(summary.Repaired) < maxScrubSummarySamples {
					summary.Repaired = append(summary.Repaired, types.StorageScrubRepairedItem{
						Kind:   "delete_orphan",
						Target: cand.RelativePath,
					})
				}
			}
		}
	}

	finished := cfg.nowFunc().UTC()
	updated, err := scrubClient.UpdateRun(ctx, run.ID, &inventory.UpdateScrubRunParams{
		Status:               runStatus,
		ScannedEntities:      scannedEntities,
		ScannedFilesOnDisk:   scannedFilesOnDisk,
		MissingPhysicalCount: missingPhysicalCount,
		OrphanFileCount:      orphanFileCount,
		OrphanBytes:          orphanBytes,
		RefcountDriftCount:   refcountDriftCount,
		RepairedCount:        repairedCount,
		Summary:              summary,
		FinishedAt:           &finished,
	})
	if err != nil {
		return nil, serializer.NewError(serializer.CodeDBError, "Failed to update storage scrub run", err)
	}

	dto := buildScrubRunDTO(updated, dep.HashIDEncoder())
	action := "admin.scrub_dry_run"
	if mode == storagescrubrun.ModeRepair {
		action = "admin.scrub_repair"
	}
	outcome := auditlog.OutcomeSuccess
	if runStatus == storagescrubrun.StatusFailed {
		outcome = auditlog.OutcomeError
	}
	RecordAudit(ctx, audit.Entry{
		Category:   "admin",
		Action:     action,
		TargetType: "storage_scrub_run",
		TargetID:   dto.ID,
		TargetName: string(mode),
		Outcome:    outcome,
		Details: map[string]any{
			"policy_id":              req.PolicyID,
			"scanned_entities":       scannedEntities,
			"scanned_files_on_disk":  scannedFilesOnDisk,
			"missing_physical_count": missingPhysicalCount,
			"orphan_file_count":      orphanFileCount,
			"orphan_bytes":           orphanBytes,
			"refcount_drift_count":   refcountDriftCount,
			"repaired_count":         repairedCount,
		},
	})
	return &dto, nil
}

func ListScrubRuns(ctx context.Context, page, pageSize int) (*ScrubRunListResponse, error) {
	dep := dependency.FromContext(ctx)
	items, pagination, err := dep.ScrubRunClient().ListRuns(ctx, page, pageSize)
	if err != nil {
		return nil, serializer.NewError(serializer.CodeDBError, "Failed to list storage scrub runs", err)
	}
	hasher := dep.HashIDEncoder()
	dtos := make([]ScrubRunDTO, 0, len(items))
	for _, r := range items {
		dtos = append(dtos, buildScrubRunDTO(r, hasher))
	}
	return &ScrubRunListResponse{
		Items:      dtos,
		Pagination: pagination,
	}, nil
}

func GetScrubRun(ctx context.Context, rawID string) (*ScrubRunDTO, error) {
	dep := dependency.FromContext(ctx)
	id, err := dep.HashIDEncoder().Decode(rawID, hashid.ScrubRunID)
	if err != nil {
		return nil, serializer.NewError(serializer.CodeNotFound, "Storage scrub run not found", err)
	}
	run, err := dep.ScrubRunClient().GetRun(ctx, id)
	if err != nil {
		if errors.Is(err, inventory.ErrScrubRunNotFound) {
			return nil, serializer.NewError(serializer.CodeNotFound, "Storage scrub run not found", err)
		}
		return nil, serializer.NewError(serializer.CodeDBError, "Failed to load storage scrub run", err)
	}
	dto := buildScrubRunDTO(run, dep.HashIDEncoder())
	return &dto, nil
}

func canonicalEntityDiskPath(source string) (string, error) {
	return canonicalDiskPath(util.RelativePath(filepath.FromSlash(strings.TrimSpace(source))))
}

func canonicalDiskPath(path string) (string, error) {
	abs, err := filepath.Abs(path)
	if err != nil {
		return "", err
	}
	cleaned := filepath.Clean(abs)
	if resolved, err := filepath.EvalSymlinks(cleaned); err == nil {
		return resolved, nil
	}
	parent := filepath.Dir(cleaned)
	if resolvedParent, err := filepath.EvalSymlinks(parent); err == nil {
		return filepath.Join(resolvedParent, filepath.Base(cleaned)), nil
	}
	return cleaned, nil
}

func resolveLocalPolicyRoot(dirRule string) (string, bool, string) {
	root := filepath.FromSlash(strings.TrimSpace(dirRule))
	if placeholder := strings.IndexByte(root, '{'); placeholder >= 0 {
		prefix := root[:placeholder]
		if prefix == "" {
			return "", false, "storage policy has no static root prefix"
		}
		if !strings.HasSuffix(prefix, string(filepath.Separator)) {
			prefix = filepath.Dir(prefix)
		}
		root = prefix
	}
	cleaned := filepath.Clean(root)
	if cleaned == "" || cleaned == "." || cleaned == string(filepath.Separator) {
		return "", false, "storage policy has an ambiguous root directory"
	}
	abs, err := canonicalDiskPath(util.RelativePath(cleaned))
	if err != nil {
		return "", false, err.Error()
	}
	return abs, true, ""
}

func appendCappedStr(dst []string, item string, limit int) []string {
	if len(dst) >= limit {
		return dst
	}
	return append(dst, item)
}

func buildScrubRunDTO(r *ent.StorageScrubRun, hasher hashid.Encoder) ScrubRunDTO {
	return ScrubRunDTO{
		ID:                   hashid.EncodeScrubRunID(hasher, r.ID),
		PolicyID:             r.PolicyID,
		Mode:                 string(r.Mode),
		Status:               string(r.Status),
		TriggeredBy:          r.TriggeredBy,
		ScannedEntities:      r.ScannedEntities,
		ScannedFilesOnDisk:   r.ScannedFilesOnDisk,
		MissingPhysicalCount: r.MissingPhysicalCount,
		OrphanFileCount:      r.OrphanFileCount,
		OrphanBytes:          r.OrphanBytes,
		RefcountDriftCount:   r.RefcountDriftCount,
		RepairedCount:        r.RepairedCount,
		Summary:              r.Summary,
		StartedAt:            r.StartedAt,
		FinishedAt:           r.FinishedAt,
		CreatedAt:            r.CreatedAt,
	}
}
