package ext

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/csv"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"path"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/wzf2000/pagenest-drive/application/dependency"
	"github.com/wzf2000/pagenest-drive/ent"
	"github.com/wzf2000/pagenest-drive/ent/sharedspace"
	"github.com/wzf2000/pagenest-drive/ent/sharedspacemember"
	"github.com/wzf2000/pagenest-drive/inventory"
	"github.com/wzf2000/pagenest-drive/inventory/types"
	"github.com/wzf2000/pagenest-drive/pkg/hashid"
	"github.com/wzf2000/pagenest-drive/pkg/pat"
	"github.com/wzf2000/pagenest-drive/pkg/serializer"
	"github.com/wzf2000/pagenest-drive/pkg/webhook"
)

const (
	CodeTooManyRequests = 429

	maxCommentBodyRunes = 2000
	maxGuestNameRunes   = 64
	maxPickNoteRunes    = 500
	maxTimestampSeconds = 864000.0 // 240h ceiling

	shareCommentRatePerIPWindow    = 6
	shareCommentRatePerShareWindow = 30
	sharePickRatePerIPWindow       = 40
	shareRateWindow                = time.Minute
)

var (
	validSpaceActivityActions = map[string]struct{}{
		inventory.SpaceActivityUpload:       {},
		inventory.SpaceActivityEdit:         {},
		inventory.SpaceActivityRename:       {},
		inventory.SpaceActivityMove:         {},
		inventory.SpaceActivityDelete:       {},
		inventory.SpaceActivityMemberChange: {},
		inventory.SpaceActivityComment:      {},
		inventory.SpaceActivityFolderCreate: {},
		inventory.SpaceActivitySpaceUpdate:  {},
	}

	globalShareRateLimiter = newShareReviewRateLimiter()
)

type shareReviewRateLimiter struct {
	mu      sync.Mutex
	buckets map[string][]time.Time
}

func newShareReviewRateLimiter() *shareReviewRateLimiter {
	return &shareReviewRateLimiter{
		buckets: make(map[string][]time.Time),
	}
}

func (l *shareReviewRateLimiter) allow(key string, limit int, window time.Duration, now time.Time) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	cutoff := now.Add(-window)
	prev := l.buckets[key]
	kept := prev[:0]
	for _, ts := range prev {
		if ts.After(cutoff) {
			kept = append(kept, ts)
		}
	}
	if len(kept) >= limit {
		l.buckets[key] = kept
		return false
	}
	kept = append(kept, now)
	l.buckets[key] = kept
	// Opportunistic prune so bucket map stays bounded.
	if len(l.buckets) > 4096 {
		for k, list := range l.buckets {
			if len(list) == 0 || !list[len(list)-1].After(cutoff) {
				delete(l.buckets, k)
			}
		}
	}
	return true
}

type (
	CreateFileCommentInput struct {
		ParentID     string   `json:"parent_id" binding:"max=64"`
		Body         string   `json:"body" binding:"required,max=4000"`
		TimestampSec *float64 `json:"timestamp_sec"`
		AnchorX      *float64 `json:"anchor_x"`
		AnchorY      *float64 `json:"anchor_y"`
	}

	ResolveFileCommentInput struct {
		Resolved bool `json:"resolved"`
	}

	FileCommentDTO struct {
		ID           string           `json:"id"`
		FileID       string           `json:"file_id"`
		ParentID     string           `json:"parent_id,omitempty"`
		AuthorID     string           `json:"author_id,omitempty"`
		AuthorName   string           `json:"author_name"`
		GuestName    string           `json:"guest_name,omitempty"`
		IsGuest      bool             `json:"is_guest"`
		Body         string           `json:"body"`
		TimestampSec *float64         `json:"timestamp_sec,omitempty"`
		AnchorX      *float64         `json:"anchor_x,omitempty"`
		AnchorY      *float64         `json:"anchor_y,omitempty"`
		ResolvedAt   int64            `json:"resolved_at"`
		Resolved     bool             `json:"resolved"`
		ResolvedBy   string           `json:"resolved_by,omitempty"`
		CanResolve   bool             `json:"can_resolve"`
		CanDelete    bool             `json:"can_delete"`
		CreatedAt    time.Time        `json:"created_at"`
		UpdatedAt    time.Time        `json:"updated_at"`
		Replies      []FileCommentDTO `json:"replies,omitempty"`
	}

	FileCommentsResponse struct {
		FileID          string           `json:"file_id"`
		TotalCount      int              `json:"total_count"`
		UnresolvedCount int              `json:"unresolved_count"`
		CanComment      bool             `json:"can_comment"`
		Items           []FileCommentDTO `json:"items"`
		Pagination      *struct {
			Page     int `json:"page"`
			PageSize int `json:"page_size"`
			Total    int `json:"total"`
		} `json:"pagination,omitempty"`
	}

	SpaceActivityDTO struct {
		ID         string         `json:"id"`
		SpaceID    string         `json:"space_id"`
		ActorID    string         `json:"actor_id,omitempty"`
		ActorName  string         `json:"actor_name"`
		Action     string         `json:"action"`
		TargetName string         `json:"target_name"`
		TargetPath string         `json:"target_path"`
		Metadata   map[string]any `json:"metadata,omitempty"`
		CreatedAt  time.Time      `json:"created_at"`
	}

	SpaceActivitiesResponse struct {
		SpaceID    string                       `json:"space_id"`
		Items      []SpaceActivityDTO           `json:"items"`
		Pagination *inventory.PaginationResults `json:"pagination"`
	}

	CreatePublicShareCommentInput struct {
		Password     string   `json:"password"`
		GuestToken   string   `json:"guest_token" binding:"max=128"`
		GuestName    string   `json:"guest_name" binding:"max=128"`
		FileID       string   `json:"file_id" binding:"max=128"`
		ParentID     string   `json:"parent_id" binding:"max=64"`
		Body         string   `json:"body" binding:"required,max=4000"`
		TimestampSec *float64 `json:"timestamp_sec"`
		AnchorX      *float64 `json:"anchor_x"`
		AnchorY      *float64 `json:"anchor_y"`
	}

	PublicSharePickInput struct {
		Password   string `json:"password"`
		GuestToken string `json:"guest_token" binding:"max=128"`
		GuestName  string `json:"guest_name" binding:"max=128"`
		FileID     string `json:"file_id" binding:"required,max=128"`
		Note       string `json:"note" binding:"max=1000"`
	}

	PublicSharePickItemDTO struct {
		FileID    string    `json:"file_id"`
		FileName  string    `json:"file_name"`
		Note      string    `json:"note,omitempty"`
		GuestName string    `json:"guest_name,omitempty"`
		UpdatedAt time.Time `json:"updated_at"`
	}

	PublicShareReviewResponse struct {
		ShareID             string                   `json:"share_id"`
		Unlocked            bool                     `json:"unlocked"`
		AllowReviewComments bool                     `json:"allow_review_comments"`
		AllowPicks          bool                     `json:"allow_picks"`
		Comments            []FileCommentDTO         `json:"comments"`
		TotalComments       int                      `json:"total_comments"`
		PickCounts          map[string]int           `json:"pick_counts"`
		MyPicks             []PublicSharePickItemDTO `json:"my_picks"`
	}

	SharePickVoterDTO struct {
		GuestName string    `json:"guest_name"`
		Note      string    `json:"note,omitempty"`
		UpdatedAt time.Time `json:"updated_at"`
	}

	SharePickSummaryItemDTO struct {
		FileID    string              `json:"file_id"`
		FileName  string              `json:"file_name"`
		PickCount int                 `json:"pick_count"`
		Voters    []SharePickVoterDTO `json:"voters"`
	}

	SharePicksSummaryResponse struct {
		ShareID      string                    `json:"share_id"`
		ShareName    string                    `json:"share_name"`
		TotalPicks   int                       `json:"total_picks"`
		UniqueGuests int                       `json:"unique_guests"`
		Items        []SharePickSummaryItemDTO `json:"items"`
	}
)

type resolvedCommentAccess struct {
	file           *ent.File
	virtualPath    string
	space          *ent.SharedSpace
	memberRole     sharedspacemember.Role
	isOwner        bool
	isSpaceManager bool
	canComment     bool
}

func requireAuthenticatedActor(ctx context.Context) (dependency.Dep, *ent.User, error) {
	dep := dependency.FromContext(ctx)
	u := inventory.UserFromContext(ctx)
	if u == nil || inventory.IsAnonymousUser(u) || u.ID <= 0 {
		return nil, nil, serializer.NewError(serializer.CodeCheckLogin, "Login required", nil)
	}
	return dep, u, nil
}

func actorDisplayName(u *ent.User) string {
	if u == nil {
		return ""
	}
	if n := strings.TrimSpace(u.Nick); n != "" {
		return n
	}
	if e := strings.TrimSpace(u.Email); e != "" {
		if idx := strings.IndexByte(e, '@'); idx > 0 {
			return e[:idx]
		}
		return e
	}
	return fmt.Sprintf("User %d", u.ID)
}

func findSpaceContainingFile(ctx context.Context, dep dependency.Dep, target *ent.File) (*ent.SharedSpace, string, error) {
	if target == nil || target.ID <= 0 || target.FileChildren <= 0 {
		return nil, "", nil
	}
	fc := dep.FileClient()
	ancestorIDs := make([]int, 0, 8)
	ancestorNames := make([]string, 0, 8)
	visited := map[int]struct{}{target.ID: {}}
	curID := target.FileChildren
	for step := 0; step <= spaceMaxPathDepth && curID > 0; step++ {
		if _, dup := visited[curID]; dup {
			break
		}
		visited[curID] = struct{}{}
		ancestorIDs = append(ancestorIDs, curID)
		parent, err := fc.GetByID(ctx, curID)
		if err != nil {
			break
		}
		ancestorNames = append(ancestorNames, parent.Name)
		curID = parent.FileChildren
	}
	if len(ancestorIDs) == 0 {
		return nil, "", nil
	}

	sp, err := dep.DBClient().SharedSpace.Query().
		Where(sharedspace.RootFileIDIn(ancestorIDs...)).
		Only(ctx)
	if err != nil {
		if ent.IsNotFound(err) {
			return nil, "", nil
		}
		return nil, "", err
	}

	// Build space-relative path from ancestors strictly below sp.RootFileID.
	relSegs := make([]string, 0, len(ancestorNames)+1)
	for i, id := range ancestorIDs {
		if id == sp.RootFileID {
			break
		}
		if i < len(ancestorNames) {
			relSegs = append(relSegs, ancestorNames[i])
		}
	}
	for i, j := 0, len(relSegs)-1; i < j; i, j = i+1, j-1 {
		relSegs[i], relSegs[j] = relSegs[j], relSegs[i]
	}
	relSegs = append(relSegs, target.Name)
	return sp, "/" + strings.Join(relSegs, "/"), nil
}

func resolveFileCommentAccess(ctx context.Context, dep dependency.Dep, u *ent.User, rawFileID string, requireWrite bool) (*resolvedCommentAccess, error) {
	fileID, err := dep.HashIDEncoder().Decode(rawFileID, hashid.FileID)
	if err != nil || fileID <= 0 {
		return nil, serializer.NewError(serializer.CodeNotFound, "File not found", err)
	}
	f, err := dep.FileClient().GetByID(ctx, fileID)
	if err != nil {
		if ent.IsNotFound(err) {
			return nil, serializer.NewError(serializer.CodeNotFound, "File not found", err)
		}
		return nil, serializer.NewError(serializer.CodeDBError, "Failed to load file", err)
	}
	if f == nil || f.DeletedAt != nil || f.IsSymbolic || f.FileChildren == 0 {
		return nil, serializer.NewError(serializer.CodeNotFound, "File not found", nil)
	}

	// Check whether file lives inside a Shared Space (even when actor is the creator).
	sp, spaceRelPath, err := findSpaceContainingFile(ctx, dep, f)
	if err != nil {
		return nil, serializer.NewError(serializer.CodeDBError, "Failed to inspect shared space ancestry", err)
	}
	if sp != nil {
		if f.ID == sp.RootFileID {
			return nil, serializer.NewError(serializer.CodeNotFound, "File not found", nil)
		}
		if ac := pat.FromContext(ctx); ac != nil && ac.PathPrefix != "/" {
			return nil, serializer.NewError(serializer.CodeNoPermissionErr, "Path-scoped personal access tokens cannot access shared spaces", nil)
		}
		member, mErr := dep.SpaceClient().GetMember(ctx, sp.ID, u.ID)
		if mErr != nil {
			if errors.Is(mErr, inventory.ErrSpaceMemberNotFound) {
				return nil, serializer.NewError(serializer.CodeNoPermissionErr, "You do not have access to this file", mErr)
			}
			return nil, serializer.NewError(serializer.CodeDBError, "Failed to verify space membership", mErr)
		}
		canComment := !sp.Archived
		if requireWrite && !canComment {
			return nil, serializer.NewError(serializer.CodeNoPermissionErr, "Archived shared spaces are read-only", nil)
		}
		return &resolvedCommentAccess{
			file:           f,
			virtualPath:    spaceRelPath,
			space:          sp,
			memberRole:     member.Role,
			isOwner:        f.OwnerID == u.ID,
			isSpaceManager: member.Role == sharedspacemember.RoleManager,
			canComment:     canComment,
		}, nil
	}

	// Personal file path: must belong to actor and be active (not in trash).
	if f.OwnerID != u.ID {
		return nil, serializer.NewError(serializer.CodeNoPermissionErr, "You do not have access to this file", nil)
	}
	activePaths, err := dep.FileClient().ActiveFolderVirtualPaths(ctx, u.ID)
	if err != nil {
		return nil, serializer.NewError(serializer.CodeDBError, "Failed to verify file path", err)
	}
	parentPath, active := activePaths[f.FileChildren]
	if !active {
		return nil, serializer.NewError(serializer.CodeNotFound, "File not found", nil)
	}
	vPath := path.Join(path.Clean(parentPath), f.Name)
	if !strings.HasPrefix(vPath, "/") {
		vPath = "/" + vPath
	}
	if ac := pat.FromContext(ctx); ac != nil && !ac.AllowsPath(vPath) {
		return nil, serializer.NewError(serializer.CodeNoPermissionErr, "File is outside token path_prefix boundary", nil)
	}
	return &resolvedCommentAccess{
		file:        f,
		virtualPath: vPath,
		isOwner:     true,
		canComment:  true,
	}, nil
}

func validateCommentAnchors(ts *float64, ax, ay *float64) (*float64, *float64, *float64, error) {
	var outTS, outX, outY *float64
	if ts != nil {
		if math.IsNaN(*ts) || math.IsInf(*ts, 0) || *ts < 0 || *ts > maxTimestampSeconds {
			return nil, nil, nil, serializer.NewError(serializer.CodeParamErr, "Invalid timestamp_sec anchor", nil)
		}
		v := math.Round(*ts*100) / 100
		outTS = &v
	}
	if ax != nil || ay != nil {
		if ax == nil || ay == nil {
			return nil, nil, nil, serializer.NewError(serializer.CodeParamErr, "anchor_x and anchor_y must be provided together", nil)
		}
		if math.IsNaN(*ax) || math.IsInf(*ax, 0) || *ax < 0 || *ax > 1 ||
			math.IsNaN(*ay) || math.IsInf(*ay, 0) || *ay < 0 || *ay > 1 {
			return nil, nil, nil, serializer.NewError(serializer.CodeParamErr, "Image anchor coordinates must be between 0 and 1", nil)
		}
		vx := math.Round(*ax*10000) / 10000
		vy := math.Round(*ay*10000) / 10000
		outX = &vx
		outY = &vy
	}
	return outTS, outX, outY, nil
}

func normalizeCommentBody(raw string) (string, error) {
	trimmed := strings.TrimSpace(raw)
	runes := []rune(trimmed)
	if len(runes) == 0 {
		return "", serializer.NewError(serializer.CodeParamErr, "Comment body cannot be empty", nil)
	}
	if len(runes) > maxCommentBodyRunes {
		return "", serializer.NewError(serializer.CodeParamErr, fmt.Sprintf("Comment body exceeds %d characters", maxCommentBodyRunes), nil)
	}
	return trimmed, nil
}

func toFileCommentDTO(
	hasher hashid.Encoder,
	rec *inventory.FileCommentRecord,
	actorID int,
	canModerate bool,
	canResolveAll bool,
) FileCommentDTO {
	isGuest := rec.AuthorID <= 0 && rec.GuestName != ""
	authorDisplay := rec.AuthorName
	if isGuest {
		authorDisplay = rec.GuestName
	} else if authorDisplay == "" && rec.GuestName != "" {
		authorDisplay = rec.GuestName
	}
	dto := FileCommentDTO{
		ID:           rec.ID,
		FileID:       hashid.EncodeFileID(hasher, rec.FileID),
		ParentID:     rec.ParentID,
		AuthorName:   authorDisplay,
		GuestName:    rec.GuestName,
		IsGuest:      isGuest,
		Body:         rec.Body,
		TimestampSec: rec.TimestampSec,
		AnchorX:      rec.AnchorX,
		AnchorY:      rec.AnchorY,
		ResolvedAt:   rec.ResolvedAt,
		Resolved:     rec.ResolvedAt > 0,
		CanResolve:   canResolveAll || (actorID > 0 && rec.AuthorID == actorID),
		CanDelete:    canModerate || (actorID > 0 && rec.AuthorID == actorID),
		CreatedAt:    time.Unix(rec.CreatedAt, 0).UTC(),
		UpdatedAt:    time.Unix(rec.UpdatedAt, 0).UTC(),
	}
	if rec.AuthorID > 0 {
		dto.AuthorID = hashid.EncodeUserID(hasher, rec.AuthorID)
	}
	if rec.ResolvedBy > 0 {
		dto.ResolvedBy = hashid.EncodeUserID(hasher, rec.ResolvedBy)
	}
	return dto
}

func buildThreadedComments(
	hasher hashid.Encoder,
	records []*inventory.FileCommentRecord,
	actorID int,
	canModerate bool,
	canResolveAll bool,
	includeResolved bool,
) ([]FileCommentDTO, int, int) {
	byID := make(map[string]*inventory.FileCommentRecord, len(records))
	for _, r := range records {
		byID[r.ID] = r
	}

	topOrder := make([]string, 0)
	repliesByRoot := make(map[string][]FileCommentDTO)
	topDTOByID := make(map[string]FileCommentDTO)
	unresolvedCount := 0

	// Pass 1: register all top-level comments first so replies created in the same second attach properly.
	for _, r := range records {
		if r.ParentID == "" {
			if r.ResolvedAt == 0 {
				unresolvedCount++
			}
			topOrder = append(topOrder, r.ID)
			topDTOByID[r.ID] = toFileCommentDTO(hasher, r, actorID, canModerate, canResolveAll)
		}
	}

	// Pass 2: attach replies under their root parent thread.
	for _, r := range records {
		if r.ParentID == "" {
			continue
		}
		// Collapse nested replies under their direct root parent so threads stay readable.
		rootID := r.ParentID
		seen := map[string]struct{}{r.ID: {}}
		for {
			parent, ok := byID[rootID]
			if !ok || parent.ParentID == "" {
				break
			}
			if _, dup := seen[parent.ID]; dup {
				break
			}
			seen[parent.ID] = struct{}{}
			rootID = parent.ParentID
		}
		if _, ok := topDTOByID[rootID]; !ok {
			if r.ResolvedAt == 0 {
				unresolvedCount++
			}
			topOrder = append(topOrder, r.ID)
			topDTOByID[r.ID] = toFileCommentDTO(hasher, r, actorID, canModerate, canResolveAll)
			continue
		}
		repliesByRoot[rootID] = append(repliesByRoot[rootID], toFileCommentDTO(hasher, r, actorID, canModerate, canResolveAll))
	}

	threads := make([]FileCommentDTO, 0, len(topOrder))
	for _, id := range topOrder {
		root := topDTOByID[id]
		if !includeResolved && root.Resolved {
			continue
		}
		if reps := repliesByRoot[id]; len(reps) > 0 {
			root.Replies = reps
		}
		threads = append(threads, root)
	}
	return threads, len(records), unresolvedCount
}

// ListFileComments returns threaded discussion comments for a regular personal or shared-space file.
func ListFileComments(ctx context.Context, rawFileID string, includeResolved bool, page, pageSize int) (*FileCommentsResponse, error) {
	dep, u, err := requireAuthenticatedActor(ctx)
	if err != nil {
		return nil, err
	}
	access, err := resolveFileCommentAccess(ctx, dep, u, rawFileID, false)
	if err != nil {
		return nil, err
	}
	records, err := inventory.NewCollaborationStore(dep.DBClient()).ListFileComments(ctx, access.file.ID)
	if err != nil {
		return nil, serializer.NewError(serializer.CodeDBError, "Failed to load file comments", err)
	}

	canModerate := access.isOwner || access.isSpaceManager
	canResolveAll := canModerate || (access.space != nil && inventory.SpaceRoleRank(access.memberRole) >= inventory.SpaceRoleRank(sharedspacemember.RoleEditor))
	threads, totalAll, unresolved := buildThreadedComments(dep.HashIDEncoder(), records, u.ID, canModerate, canResolveAll, includeResolved)

	if page < 1 {
		page = 1
	}
	if pageSize <= 0 {
		pageSize = 50
	}
	if pageSize > 200 {
		pageSize = 200
	}
	totalThreads := len(threads)
	start := (page - 1) * pageSize
	if start > totalThreads {
		start = totalThreads
	}
	end := start + pageSize
	if end > totalThreads {
		end = totalThreads
	}

	return &FileCommentsResponse{
		FileID:          hashid.EncodeFileID(dep.HashIDEncoder(), access.file.ID),
		TotalCount:      totalAll,
		UnresolvedCount: unresolved,
		CanComment:      access.canComment,
		Items:           threads[start:end],
		Pagination: &struct {
			Page     int `json:"page"`
			PageSize int `json:"page_size"`
			Total    int `json:"total"`
		}{
			Page:     page,
			PageSize: pageSize,
			Total:    totalThreads,
		},
	}, nil
}

// CreateFileComment creates a new thread comment or reply on a regular personal or shared-space file.
func CreateFileComment(ctx context.Context, rawFileID string, input *CreateFileCommentInput) (*FileCommentDTO, error) {
	dep, u, err := requireAuthenticatedActor(ctx)
	if err != nil {
		return nil, err
	}
	if input == nil {
		return nil, serializer.NewError(serializer.CodeParamErr, "Invalid comment payload", nil)
	}
	access, err := resolveFileCommentAccess(ctx, dep, u, rawFileID, true)
	if err != nil {
		return nil, err
	}
	body, err := normalizeCommentBody(input.Body)
	if err != nil {
		return nil, err
	}
	ts, ax, ay, err := validateCommentAnchors(input.TimestampSec, input.AnchorX, input.AnchorY)
	if err != nil {
		return nil, err
	}

	store := inventory.NewCollaborationStore(dep.DBClient())
	parentID := strings.TrimSpace(input.ParentID)
	if parentID != "" {
		parent, pErr := store.GetCommentByID(ctx, parentID)
		if pErr != nil || parent == nil || parent.FileID != access.file.ID {
			return nil, serializer.NewError(serializer.CodeNotFound, "Parent comment not found", pErr)
		}
		// Keep threads flat at 2 levels.
		if parent.ParentID != "" {
			parentID = parent.ParentID
		}
	}

	spaceID := 0
	if access.space != nil {
		spaceID = access.space.ID
	}
	created, err := store.CreateComment(ctx, &inventory.FileCommentRecord{
		FileID:       access.file.ID,
		SpaceID:      spaceID,
		ParentID:     parentID,
		AuthorID:     u.ID,
		AuthorName:   actorDisplayName(u),
		Body:         body,
		TimestampSec: ts,
		AnchorX:      ax,
		AnchorY:      ay,
	})
	if err != nil {
		return nil, serializer.NewError(serializer.CodeDBError, "Failed to save comment", err)
	}

	if access.space != nil {
		meta := map[string]any{"comment_id": created.ID}
		if ts != nil {
			meta["timestamp_sec"] = *ts
		}
		if parentID != "" {
			meta["is_reply"] = true
		}
		RecordSpaceActivitySafe(ctx, dep, access.space.ID, u, inventory.SpaceActivityComment, access.file.Name, access.virtualPath, meta)
	}

	canModerate := access.isOwner || access.isSpaceManager
	canResolveAll := canModerate || (access.space != nil && inventory.SpaceRoleRank(access.memberRole) >= inventory.SpaceRoleRank(sharedspacemember.RoleEditor))
	dto := toFileCommentDTO(dep.HashIDEncoder(), created, u.ID, canModerate, canResolveAll)
	return &dto, nil
}

// ResolveFileComment toggles resolved state on a file comment thread.
func ResolveFileComment(ctx context.Context, rawFileID, commentID string, resolved bool) (*FileCommentDTO, error) {
	dep, u, err := requireAuthenticatedActor(ctx)
	if err != nil {
		return nil, err
	}
	access, err := resolveFileCommentAccess(ctx, dep, u, rawFileID, true)
	if err != nil {
		return nil, err
	}

	store := inventory.NewCollaborationStore(dep.DBClient())
	existing, err := store.GetCommentByID(ctx, commentID)
	if err != nil || existing == nil || existing.FileID != access.file.ID {
		return nil, serializer.NewError(serializer.CodeNotFound, "Comment not found", err)
	}

	canModerate := access.isOwner || access.isSpaceManager
	canResolveAll := canModerate || (access.space != nil && inventory.SpaceRoleRank(access.memberRole) >= inventory.SpaceRoleRank(sharedspacemember.RoleEditor))
	if !canResolveAll && existing.AuthorID != u.ID {
		return nil, serializer.NewError(serializer.CodeNoPermissionErr, "Permission denied", nil)
	}

	updated, err := store.SetCommentResolved(ctx, access.file.ID, commentID, resolved, u.ID, time.Now().Unix())
	if err != nil {
		if errors.Is(err, inventory.ErrCommentNotFound) {
			return nil, serializer.NewError(serializer.CodeNotFound, "Comment not found", err)
		}
		return nil, serializer.NewError(serializer.CodeDBError, "Failed to update comment status", err)
	}
	dto := toFileCommentDTO(dep.HashIDEncoder(), updated, u.ID, canModerate, canResolveAll)
	return &dto, nil
}

// DeleteFileComment soft-deletes a comment (author, file owner, or space manager).
func DeleteFileComment(ctx context.Context, rawFileID, commentID string) error {
	dep, u, err := requireAuthenticatedActor(ctx)
	if err != nil {
		return err
	}
	access, err := resolveFileCommentAccess(ctx, dep, u, rawFileID, true)
	if err != nil {
		return err
	}

	store := inventory.NewCollaborationStore(dep.DBClient())
	existing, err := store.GetCommentByID(ctx, commentID)
	if err != nil || existing == nil || existing.FileID != access.file.ID {
		return serializer.NewError(serializer.CodeNotFound, "Comment not found", err)
	}
	canModerate := access.isOwner || access.isSpaceManager
	if !canModerate && existing.AuthorID != u.ID {
		return serializer.NewError(serializer.CodeNoPermissionErr, "Permission denied", nil)
	}
	if err := store.SoftDeleteComment(ctx, access.file.ID, commentID, time.Now().Unix()); err != nil {
		if errors.Is(err, inventory.ErrCommentNotFound) {
			return serializer.NewError(serializer.CodeNotFound, "Comment not found", err)
		}
		return serializer.NewError(serializer.CodeDBError, "Failed to delete comment", err)
	}
	return nil
}

// RecordSpaceActivitySafe appends a shared-space collaboration event without failing the caller flow.
func RecordSpaceActivitySafe(
	ctx context.Context,
	dep dependency.Dep,
	spaceID int,
	actor *ent.User,
	action string,
	targetName string,
	targetPath string,
	metadata map[string]any,
) {
	if dep == nil || dep.DBClient() == nil || spaceID <= 0 {
		return
	}
	if _, ok := validSpaceActivityActions[action]; !ok {
		return
	}
	metaStr := "{}"
	if len(metadata) > 0 {
		if b, err := json.Marshal(metadata); err == nil {
			metaStr = string(b)
		}
	}
	actorID := 0
	actorName := "System"
	if actor != nil && actor.ID > 0 {
		actorID = actor.ID
		actorName = actorDisplayName(actor)
	}
	// Detach cancellation slightly? Keep context value-free background timeout so async-safe writes finish reliably.
	actCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 3*time.Second)
	defer cancel()
	_, err := inventory.NewCollaborationStore(dep.DBClient()).RecordSpaceActivity(actCtx, &inventory.SpaceActivityRecord{
		SpaceID:      spaceID,
		ActorID:      actorID,
		ActorName:    actorName,
		Action:       action,
		TargetName:   targetName,
		TargetPath:   targetPath,
		MetadataJSON: metaStr,
	})
	if err != nil && dep.Logger() != nil {
		dep.Logger().Warning("Failed to record space activity %q for space %d: %s", action, spaceID, err)
	}
}

// ListSpaceActivities returns paginated collaboration events for a shared space (members only).
func ListSpaceActivities(ctx context.Context, rawSpaceID, actionFilter string, page, pageSize int) (*SpaceActivitiesResponse, error) {
	dep, u, err := requireAuthenticatedSpaceActor(ctx)
	if err != nil {
		return nil, err
	}
	sp, _, err := resolveSpaceAccess(ctx, dep, u, rawSpaceID, sharedspacemember.RoleViewer)
	if err != nil {
		return nil, err
	}
	action := strings.ToLower(strings.TrimSpace(actionFilter))
	if action != "" && action != "all" {
		if _, ok := validSpaceActivityActions[action]; !ok {
			return nil, serializer.NewError(serializer.CodeParamErr, "Unsupported activity action filter", nil)
		}
	}

	records, pagination, err := inventory.NewCollaborationStore(dep.DBClient()).ListSpaceActivities(ctx, sp.ID, action, page, pageSize)
	if err != nil {
		return nil, serializer.NewError(serializer.CodeDBError, "Failed to load space activities", err)
	}

	hasher := dep.HashIDEncoder()
	encodedSpaceID := hashid.EncodeSpaceID(hasher, sp.ID)
	items := make([]SpaceActivityDTO, 0, len(records))
	for _, r := range records {
		var meta map[string]any
		if r.MetadataJSON != "" && r.MetadataJSON != "{}" {
			_ = json.Unmarshal([]byte(r.MetadataJSON), &meta)
		}
		dto := SpaceActivityDTO{
			ID:         r.ID,
			SpaceID:    encodedSpaceID,
			ActorName:  r.ActorName,
			Action:     r.Action,
			TargetName: r.TargetName,
			TargetPath: r.TargetPath,
			Metadata:   meta,
			CreatedAt:  time.Unix(r.CreatedAt, 0).UTC(),
		}
		if r.ActorID > 0 {
			dto.ActorID = hashid.EncodeUserID(hasher, r.ActorID)
		}
		items = append(items, dto)
	}

	return &SpaceActivitiesResponse{
		SpaceID:    encodedSpaceID,
		Items:      items,
		Pagination: pagination,
	}, nil
}

func resolvePublicShareForReview(c *gin.Context, rawShareID, password string) (dependency.Dep, *ent.Share, *ent.User, bool, error) {
	dep := dependency.FromContext(c)
	u := inventory.UserFromContext(c)
	if u == nil {
		u = &ent.User{}
	}
	shareID, err := dep.HashIDEncoder().Decode(rawShareID, hashid.ShareID)
	if err != nil || shareID <= 0 {
		return nil, nil, nil, false, serializer.NewError(serializer.CodeNotFound, "Share not found", err)
	}

	loadCtx := context.WithValue(c.Request.Context(), inventory.LoadShareUser{}, true)
	loadCtx = context.WithValue(loadCtx, inventory.LoadShareFile{}, true)
	s, err := dep.ShareClient().GetByID(loadCtx, shareID)
	if err != nil {
		return nil, nil, nil, false, serializer.NewError(serializer.CodeNotFound, "Share not found", err)
	}
	if err := inventory.IsValidShare(s); err != nil {
		return nil, nil, nil, false, serializer.NewError(serializer.CodeNotFound, "Share link expired", err)
	}
	if err := inventory.CheckEXTShareAccess(loadCtx, dep.ShareClient().GetClient(), s, u); err != nil {
		return nil, nil, nil, false, serializer.NewError(serializer.CodeNotFound, "Share not found", err)
	}

	if password == "" {
		password = c.GetHeader("X-Share-Password")
	}
	isOwner := !inventory.IsAnonymousUser(u) && s.Edges.User != nil && s.Edges.User.ID == u.ID
	unlocked := s.Password == "" || password == s.Password || isOwner
	return dep, s, u, unlocked, nil
}

func deriveGuestKey(u *ent.User, rawToken, ip, ua string) string {
	if u != nil && !inventory.IsAnonymousUser(u) && u.ID > 0 {
		sum := sha256.Sum256([]byte(fmt.Sprintf("user:%d", u.ID)))
		return "u_" + hex.EncodeToString(sum[:12])
	}
	tok := strings.TrimSpace(rawToken)
	if len(tok) >= 8 && len(tok) <= 128 {
		sum := sha256.Sum256([]byte("tok:" + tok))
		return "g_" + hex.EncodeToString(sum[:12])
	}
	sum := sha256.Sum256([]byte("anon:" + strings.TrimSpace(ip) + "|" + strings.TrimSpace(ua)))
	return "a_" + hex.EncodeToString(sum[:12])
}

func resolveFileInsideShare(ctx context.Context, dep dependency.Dep, s *ent.Share, rawFileID string) (*ent.File, error) {
	root := s.Edges.File
	if root == nil || s.Edges.User == nil {
		return nil, serializer.NewError(serializer.CodeNotFound, "Share source file not found", nil)
	}
	if strings.TrimSpace(rawFileID) == "" {
		return root, nil
	}
	fileID, err := dep.HashIDEncoder().Decode(rawFileID, hashid.FileID)
	if err != nil || fileID <= 0 {
		return nil, serializer.NewError(serializer.CodeNotFound, "File not found in share", err)
	}
	if fileID == root.ID {
		return root, nil
	}
	if root.Type != int(types.FileTypeFolder) {
		return nil, serializer.NewError(serializer.CodeNotFound, "File does not belong to this share", nil)
	}

	fc := dep.FileClient()
	target, err := fc.GetByID(ctx, fileID)
	if err != nil || target == nil || target.DeletedAt != nil || target.IsSymbolic || target.OwnerID != s.Edges.User.ID {
		return nil, serializer.NewError(serializer.CodeNotFound, "File not found in share", err)
	}

	visited := map[int]struct{}{target.ID: {}}
	curID := target.FileChildren
	for step := 0; step <= spaceMaxPathDepth && curID > 0; step++ {
		if curID == root.ID {
			return target, nil
		}
		if _, dup := visited[curID]; dup {
			break
		}
		visited[curID] = struct{}{}
		parent, pErr := fc.GetByID(ctx, curID)
		if pErr != nil {
			break
		}
		curID = parent.FileChildren
	}
	return nil, serializer.NewError(serializer.CodeNotFound, "File does not belong to this share", nil)
}

func sanitizeGuestName(raw string, u *ent.User) string {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" && u != nil && !inventory.IsAnonymousUser(u) {
		trimmed = actorDisplayName(u)
	}
	runes := []rune(trimmed)
	if len(runes) > maxGuestNameRunes {
		return string(runes[:maxGuestNameRunes])
	}
	return trimmed
}

// GetPublicShareReview returns review configuration, pick aggregates, caller picks, and public review comments.
func GetPublicShareReview(c *gin.Context, rawShareID, password, guestToken string) (*PublicShareReviewResponse, error) {
	dep, s, u, unlocked, err := resolvePublicShareForReview(c, rawShareID, password)
	if err != nil {
		return nil, err
	}
	if !unlocked {
		return &PublicShareReviewResponse{
			ShareID:    rawShareID,
			Unlocked:   false,
			Comments:   []FileCommentDTO{},
			PickCounts: map[string]int{},
			MyPicks:    []PublicSharePickItemDTO{},
		}, nil
	}

	allowComments := s.Props != nil && s.Props.AllowReviewComments
	allowPicks := s.Props != nil && s.Props.AllowPicks
	resp := &PublicShareReviewResponse{
		ShareID:             rawShareID,
		Unlocked:            true,
		AllowReviewComments: allowComments,
		AllowPicks:          allowPicks,
		Comments:            []FileCommentDTO{},
		PickCounts:          map[string]int{},
		MyPicks:             []PublicSharePickItemDTO{},
	}
	if !allowComments && !allowPicks {
		return resp, nil
	}

	store := inventory.NewCollaborationStore(dep.DBClient())
	hasher := dep.HashIDEncoder()
	if guestToken == "" {
		guestToken = c.GetHeader("X-Share-Guest-Token")
	}
	guestKey := deriveGuestKey(u, guestToken, c.ClientIP(), c.Request.UserAgent())

	if allowComments {
		records, err := store.ListShareComments(c.Request.Context(), s.ID)
		if err != nil {
			return nil, serializer.NewError(serializer.CodeDBError, "Failed to load share review comments", err)
		}
		isOwner := !inventory.IsAnonymousUser(u) && s.Edges.User != nil && s.Edges.User.ID == u.ID
		threads, total, _ := buildThreadedComments(hasher, records, u.ID, isOwner, isOwner, true)
		resp.Comments = threads
		resp.TotalComments = total
	}

	if allowPicks {
		picks, err := store.ListSharePicks(c.Request.Context(), s.ID)
		if err != nil {
			return nil, serializer.NewError(serializer.CodeDBError, "Failed to load share picks", err)
		}
		for _, p := range picks {
			encodedFileID := hashid.EncodeFileID(hasher, p.FileID)
			resp.PickCounts[encodedFileID]++
			if p.GuestKey == guestKey {
				resp.MyPicks = append(resp.MyPicks, PublicSharePickItemDTO{
					FileID:    encodedFileID,
					FileName:  p.FileName,
					Note:      p.Note,
					GuestName: p.GuestName,
					UpdatedAt: time.Unix(p.UpdatedAt, 0).UTC(),
				})
			}
		}
	}

	return resp, nil
}

// CreatePublicShareComment lets a visitor leave a review comment when allow_review_comments is enabled.
func CreatePublicShareComment(c *gin.Context, rawShareID string, input *CreatePublicShareCommentInput) (*FileCommentDTO, error) {
	if input == nil {
		return nil, serializer.NewError(serializer.CodeParamErr, "Invalid comment payload", nil)
	}
	dep, s, u, unlocked, err := resolvePublicShareForReview(c, rawShareID, input.Password)
	if err != nil {
		return nil, err
	}
	if !unlocked {
		return nil, serializer.NewError(serializer.CodeNoPermissionErr, "Share password required", nil)
	}
	if s.Props == nil || !s.Props.AllowReviewComments {
		return nil, serializer.NewError(serializer.CodeNoPermissionErr, "Review comments are disabled for this share", nil)
	}

	now := time.Now()
	ipKey := fmt.Sprintf("cmt:%d:%s", s.ID, strings.TrimSpace(c.ClientIP()))
	shareKey := fmt.Sprintf("cmt_all:%d", s.ID)
	if !globalShareRateLimiter.allow(ipKey, shareCommentRatePerIPWindow, shareRateWindow, now) ||
		!globalShareRateLimiter.allow(shareKey, shareCommentRatePerShareWindow, shareRateWindow, now) {
		return nil, serializer.NewError(CodeTooManyRequests, "Too many review comments; please try again shortly", nil)
	}

	guestName := sanitizeGuestName(input.GuestName, u)
	if guestName == "" {
		return nil, serializer.NewError(serializer.CodeParamErr, "Visitor name is required", nil)
	}
	body, err := normalizeCommentBody(input.Body)
	if err != nil {
		return nil, err
	}
	ts, ax, ay, err := validateCommentAnchors(input.TimestampSec, input.AnchorX, input.AnchorY)
	if err != nil {
		return nil, err
	}

	targetFile, err := resolveFileInsideShare(c.Request.Context(), dep, s, input.FileID)
	if err != nil {
		return nil, err
	}

	store := inventory.NewCollaborationStore(dep.DBClient())
	parentID := strings.TrimSpace(input.ParentID)
	if parentID != "" {
		parent, pErr := store.GetCommentByID(c.Request.Context(), parentID)
		if pErr != nil || parent == nil || parent.ShareID != s.ID {
			return nil, serializer.NewError(serializer.CodeNotFound, "Parent comment not found", pErr)
		}
		if parent.ParentID != "" {
			parentID = parent.ParentID
		}
	}

	authorID := 0
	authorName := guestName
	storedGuest := guestName
	if u != nil && !inventory.IsAnonymousUser(u) && u.ID > 0 {
		authorID = u.ID
		authorName = actorDisplayName(u)
		if strings.TrimSpace(input.GuestName) == "" {
			storedGuest = ""
		}
	}

	created, err := store.CreateComment(c.Request.Context(), &inventory.FileCommentRecord{
		FileID:       targetFile.ID,
		ShareID:      s.ID,
		ParentID:     parentID,
		AuthorID:     authorID,
		AuthorName:   authorName,
		GuestName:    storedGuest,
		Body:         body,
		TimestampSec: ts,
		AnchorX:      ax,
		AnchorY:      ay,
	})
	if err != nil {
		return nil, serializer.NewError(serializer.CodeDBError, "Failed to save review comment", err)
	}

	// Emit share.commented webhook to notify owner integrations.
	shareName := ""
	if s.Edges.File != nil {
		shareName = s.Edges.File.Name
	}
	previewRunes := []rune(body)
	preview := body
	if len(previewRunes) > 160 {
		preview = string(previewRunes[:160]) + "…"
	}
	webhook.EmitShareCommented(c.Request.Context(), dep.WebhookDispatcher(), rawShareID, shareName, targetFile.Name, guestName, created.ID, preview)

	isOwner := !inventory.IsAnonymousUser(u) && s.Edges.User != nil && s.Edges.User.ID == u.ID
	dto := toFileCommentDTO(dep.HashIDEncoder(), created, u.ID, isOwner, isOwner)
	return &dto, nil
}

// UpsertPublicSharePick idempotently adds or updates a visitor's pick/star on a file in a review share.
func UpsertPublicSharePick(c *gin.Context, rawShareID string, input *PublicSharePickInput) (*PublicSharePickItemDTO, int, error) {
	if input == nil {
		return nil, 0, serializer.NewError(serializer.CodeParamErr, "Invalid pick payload", nil)
	}
	dep, s, u, unlocked, err := resolvePublicShareForReview(c, rawShareID, input.Password)
	if err != nil {
		return nil, 0, err
	}
	if !unlocked {
		return nil, 0, serializer.NewError(serializer.CodeNoPermissionErr, "Share password required", nil)
	}
	if s.Props == nil || !s.Props.AllowPicks {
		return nil, 0, serializer.NewError(serializer.CodeNoPermissionErr, "Client picks are disabled for this share", nil)
	}

	ipKey := fmt.Sprintf("pck:%d:%s", s.ID, strings.TrimSpace(c.ClientIP()))
	if !globalShareRateLimiter.allow(ipKey, sharePickRatePerIPWindow, shareRateWindow, time.Now()) {
		return nil, 0, serializer.NewError(CodeTooManyRequests, "Too many pick requests; please try again shortly", nil)
	}

	targetFile, err := resolveFileInsideShare(c.Request.Context(), dep, s, input.FileID)
	if err != nil {
		return nil, 0, err
	}
	guestToken := input.GuestToken
	if guestToken == "" {
		guestToken = c.GetHeader("X-Share-Guest-Token")
	}
	guestKey := deriveGuestKey(u, guestToken, c.ClientIP(), c.Request.UserAgent())
	guestName := sanitizeGuestName(input.GuestName, u)
	if guestName == "" {
		guestName = "Guest"
	}
	note := strings.TrimSpace(input.Note)
	if len([]rune(note)) > maxPickNoteRunes {
		return nil, 0, serializer.NewError(serializer.CodeParamErr, fmt.Sprintf("Pick note exceeds %d characters", maxPickNoteRunes), nil)
	}

	store := inventory.NewCollaborationStore(dep.DBClient())
	saved, err := store.UpsertSharePick(c.Request.Context(), &inventory.SharePickRecord{
		ShareID:   s.ID,
		FileID:    targetFile.ID,
		FileName:  targetFile.Name,
		GuestKey:  guestKey,
		GuestName: guestName,
		Note:      note,
	})
	if err != nil {
		return nil, 0, serializer.NewError(serializer.CodeDBError, "Failed to save pick", err)
	}

	picks, _ := store.ListSharePicks(c.Request.Context(), s.ID)
	count := 0
	for _, p := range picks {
		if p.FileID == targetFile.ID {
			count++
		}
	}
	return &PublicSharePickItemDTO{
		FileID:    hashid.EncodeFileID(dep.HashIDEncoder(), saved.FileID),
		FileName:  saved.FileName,
		Note:      saved.Note,
		GuestName: saved.GuestName,
		UpdatedAt: time.Unix(saved.UpdatedAt, 0).UTC(),
	}, count, nil
}

// DeletePublicSharePick removes the caller's pick for a file inside a review share.
func DeletePublicSharePick(c *gin.Context, rawShareID, rawFileID, password, guestToken string) (int, error) {
	dep, s, u, unlocked, err := resolvePublicShareForReview(c, rawShareID, password)
	if err != nil {
		return 0, err
	}
	if !unlocked {
		return 0, serializer.NewError(serializer.CodeNoPermissionErr, "Share password required", nil)
	}
	if s.Props == nil || !s.Props.AllowPicks {
		return 0, serializer.NewError(serializer.CodeNoPermissionErr, "Client picks are disabled for this share", nil)
	}
	targetFile, err := resolveFileInsideShare(c.Request.Context(), dep, s, rawFileID)
	if err != nil {
		return 0, err
	}
	if guestToken == "" {
		guestToken = c.GetHeader("X-Share-Guest-Token")
	}
	guestKey := deriveGuestKey(u, guestToken, c.ClientIP(), c.Request.UserAgent())

	store := inventory.NewCollaborationStore(dep.DBClient())
	if err := store.DeleteSharePick(c.Request.Context(), s.ID, targetFile.ID, guestKey); err != nil {
		return 0, serializer.NewError(serializer.CodeDBError, "Failed to remove pick", err)
	}
	picks, _ := store.ListSharePicks(c.Request.Context(), s.ID)
	count := 0
	for _, p := range picks {
		if p.FileID == targetFile.ID {
			count++
		}
	}
	return count, nil
}

// GetSharePicksSummary returns owner/admin aggregated pick counts and visitor notes for a share.
func GetSharePicksSummary(ctx context.Context, rawShareID string) (*SharePicksSummaryResponse, error) {
	dep := dependency.FromContext(ctx)
	u := inventory.UserFromContext(ctx)
	s, _, err := resolveAuthorizedManageShare(ctx, dep, u, rawShareID)
	if err != nil {
		return nil, err
	}

	picks, err := inventory.NewCollaborationStore(dep.DBClient()).ListSharePicks(ctx, s.ID)
	if err != nil {
		return nil, serializer.NewError(serializer.CodeDBError, "Failed to load share picks summary", err)
	}

	hasher := dep.HashIDEncoder()
	guests := make(map[string]struct{})
	byFile := make(map[int]*SharePickSummaryItemDTO)
	for _, p := range picks {
		guests[p.GuestKey] = struct{}{}
		entry, ok := byFile[p.FileID]
		if !ok {
			entry = &SharePickSummaryItemDTO{
				FileID:   hashid.EncodeFileID(hasher, p.FileID),
				FileName: p.FileName,
				Voters:   make([]SharePickVoterDTO, 0, 2),
			}
			byFile[p.FileID] = entry
		}
		entry.PickCount++
		entry.Voters = append(entry.Voters, SharePickVoterDTO{
			GuestName: p.GuestName,
			Note:      p.Note,
			UpdatedAt: time.Unix(p.UpdatedAt, 0).UTC(),
		})
	}

	items := make([]SharePickSummaryItemDTO, 0, len(byFile))
	for _, entry := range byFile {
		items = append(items, *entry)
	}
	sort.Slice(items, func(i, j int) bool {
		if items[i].PickCount != items[j].PickCount {
			return items[i].PickCount > items[j].PickCount
		}
		return items[i].FileName < items[j].FileName
	})

	shareName := ""
	if s.Edges.File != nil {
		shareName = s.Edges.File.Name
	}
	return &SharePicksSummaryResponse{
		ShareID:      hashid.EncodeShareID(hasher, s.ID),
		ShareName:    shareName,
		TotalPicks:   len(picks),
		UniqueGuests: len(guests),
		Items:        items,
	}, nil
}

func csvSafeCell(v string) string {
	if v == "" {
		return ""
	}
	switch v[0] {
	case '=', '+', '-', '@', '\t', '\r':
		return "'" + v
	default:
		return v
	}
}

// ExportSharePicksText renders the picked filenames list (one per line).
func ExportSharePicksText(summary *SharePicksSummaryResponse) string {
	if summary == nil || len(summary.Items) == 0 {
		return ""
	}
	var b strings.Builder
	for i, item := range summary.Items {
		if i > 0 {
			b.WriteByte('\n')
		}
		b.WriteString(item.FileName)
	}
	return b.String()
}

// ExportSharePicksCSV renders picks summary as RFC-4180 CSV with UTF-8 BOM and formula neutralization.
func ExportSharePicksCSV(summary *SharePicksSummaryResponse) ([]byte, error) {
	var buf bytes.Buffer
	buf.Write([]byte{0xEF, 0xBB, 0xBF})
	w := csv.NewWriter(&buf)
	if err := w.Write([]string{"file_name", "picks", "guest_name", "note", "updated_at"}); err != nil {
		return nil, err
	}
	if summary != nil {
		for _, item := range summary.Items {
			for _, v := range item.Voters {
				if err := w.Write([]string{
					csvSafeCell(item.FileName),
					strconv.Itoa(item.PickCount),
					csvSafeCell(v.GuestName),
					csvSafeCell(v.Note),
					v.UpdatedAt.UTC().Format(time.RFC3339),
				}); err != nil {
					return nil, err
				}
			}
		}
	}
	w.Flush()
	return buf.Bytes(), w.Error()
}
