package ext

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/wzf2000/pagenest-drive/application/dependency"
	"github.com/wzf2000/pagenest-drive/ent"
	"github.com/wzf2000/pagenest-drive/inventory"
	"github.com/wzf2000/pagenest-drive/pkg/pat"
	"github.com/wzf2000/pagenest-drive/pkg/serializer"
	"github.com/wzf2000/pagenest-drive/pkg/util"
)

const (
	vaultKDFAlgoPBKDF2SHA256 = "PBKDF2-SHA256"
	vaultMinKDFIterations    = 600_000
	vaultMaxKDFIterations    = 10_000_000
	vaultDefaultAutoLockMins = 15
	vaultMaxAutoLockMins     = 1440
	vaultMaxEncryptedMetaLen = 16 * 1024
	vaultMaxEnvelopeLen      = 16 * 1024

	pnv1Magic      = "PNV1"
	pnv1HeaderSize = 92
	pnv1TagSize    = 16
	pnv1MinChunk   = 4096
	pnv1MaxChunk   = 16 * 1024 * 1024
)

var (
	safeVaultHexIDRegex     = regexp.MustCompile(`^[a-f0-9]{16,64}$`)
	safeVaultStorageKeyRegex = regexp.MustCompile(`^[a-f0-9]{16,64}\.pnv$`)
)

// VaultRootCtx overrides the root vault storage directory in tests.
type VaultRootCtx struct{}

type (
	VaultDTO struct {
		ID                 string `json:"id"`
		Name               string `json:"name"`
		KDFAlgo            string `json:"kdf_algo"`
		KDFIterations      int    `json:"kdf_iterations"`
		KDFSalt            string `json:"kdf_salt"`
		WrappedKeyPassword string `json:"wrapped_key_password"`
		WrappedKeyRecovery string `json:"wrapped_key_recovery"`
		KeyVerifier        string `json:"key_verifier"`
		AutoLockMinutes    int    `json:"auto_lock_minutes"`
		UsedBytes          int64  `json:"used_bytes"`
		QuotaBytes         int64  `json:"quota_bytes"`
		ItemCount          int64  `json:"item_count"`
		FileCount          int64  `json:"file_count"`
		FolderCount        int64  `json:"folder_count"`
		CreatedAt          int64  `json:"created_at"`
		UpdatedAt          int64  `json:"updated_at"`
	}

	VaultStatusResponse struct {
		Exists bool      `json:"exists"`
		Vault  *VaultDTO `json:"vault,omitempty"`
	}

	CreateVaultInput struct {
		Name               string `json:"name"`
		KDFAlgo            string `json:"kdf_algo" binding:"required"`
		KDFIterations      int    `json:"kdf_iterations" binding:"required"`
		KDFSalt            string `json:"kdf_salt" binding:"required"`
		WrappedKeyPassword string `json:"wrapped_key_password" binding:"required"`
		WrappedKeyRecovery string `json:"wrapped_key_recovery" binding:"required"`
		KeyVerifier        string `json:"key_verifier" binding:"required"`
		AutoLockMinutes    int    `json:"auto_lock_minutes"`
	}

	UpdateVaultKeysInput struct {
		Name               *string `json:"name"`
		KDFAlgo            *string `json:"kdf_algo"`
		KDFIterations      *int    `json:"kdf_iterations"`
		KDFSalt            *string `json:"kdf_salt"`
		WrappedKeyPassword *string `json:"wrapped_key_password"`
		WrappedKeyRecovery *string `json:"wrapped_key_recovery"`
		KeyVerifier        *string `json:"key_verifier"`
		AutoLockMinutes    *int    `json:"auto_lock_minutes"`
	}

	DeleteVaultInput struct {
		Confirm bool `json:"confirm"`
	}

	DeleteVaultResponse struct {
		Destroyed    bool  `json:"destroyed"`
		RemovedBlobs int   `json:"removed_blobs"`
		FreedBytes   int64 `json:"freed_bytes"`
	}

	VaultItemDTO struct {
		ID            string `json:"id"`
		VaultID       string `json:"vault_id"`
		ParentID      string `json:"parent_id"`
		IsFolder      bool   `json:"is_folder"`
		EncryptedMeta string `json:"encrypted_meta"`
		CipherSize    int64  `json:"cipher_size"`
		CreatedAt     int64  `json:"created_at"`
		UpdatedAt     int64  `json:"updated_at"`
	}

	VaultItemsResponse struct {
		VaultID    string         `json:"vault_id"`
		ParentID   string         `json:"parent_id"`
		UsedBytes  int64          `json:"used_bytes"`
		QuotaBytes int64          `json:"quota_bytes"`
		Items      []VaultItemDTO `json:"items"`
	}

	CreateVaultFolderInput struct {
		ParentID      string `json:"parent_id"`
		EncryptedMeta string `json:"encrypted_meta" binding:"required"`
	}

	UpdateVaultItemInput struct {
		ParentID      *string `json:"parent_id"`
		EncryptedMeta *string `json:"encrypted_meta"`
	}

	DeleteVaultItemResponse struct {
		DeletedCount int   `json:"deleted_count"`
		FreedBytes   int64 `json:"freed_bytes"`
	}
)

func resolveVaultRootDir(ctx context.Context) string {
	if override, ok := ctx.Value(VaultRootCtx{}).(string); ok && strings.TrimSpace(override) != "" {
		return filepath.Clean(override)
	}
	return util.DataPath("vault")
}

func requireVaultSessionActor(ctx context.Context) (dependency.Dep, *ent.User, *inventory.VaultStore, error) {
	if pat.FromContext(ctx) != nil {
		return nil, nil, nil, serializer.NewError(serializer.CodeNoPermissionErr, "Personal access tokens are not permitted on vault endpoints", nil)
	}
	dep := dependency.FromContext(ctx)
	if dep == nil || dep.DBClient() == nil {
		return nil, nil, nil, serializer.NewError(serializer.CodeInternalSetting, "Database client unavailable", nil)
	}
	u := inventory.UserFromContext(ctx)
	if u == nil || u.ID <= 0 || inventory.IsAnonymousUser(u) {
		return nil, nil, nil, serializer.NewError(serializer.CodeCheckLogin, "Authentication required", nil)
	}
	return dep, u, inventory.NewVaultStore(dep.DBClient()), nil
}

func loadUserWithGroupBestEffort(ctx context.Context, dep dependency.Dep, actor *ent.User) *ent.User {
	if actor == nil {
		return nil
	}
	if actor.Edges.Group != nil {
		return actor
	}
	if dep == nil || dep.UserClient() == nil {
		return actor
	}
	loaded, err := dep.UserClient().GetByID(context.WithValue(ctx, inventory.LoadUserGroup{}, true), actor.ID)
	if err == nil && loaded != nil {
		return loaded
	}
	return actor
}

func resolveVaultQuotaBytes(ctx context.Context, dep dependency.Dep, actor *ent.User) (*ent.User, int64) {
	u := loadUserWithGroupBestEffort(ctx, dep, actor)
	if u != nil && u.Edges.Group != nil && u.Edges.Group.MaxStorage > 0 {
		return u, u.Edges.Group.MaxStorage
	}
	return u, 0
}

func toVaultDTO(rec *inventory.VaultRecord, stats *inventory.VaultStats, quotaBytes int64) *VaultDTO {
	if rec == nil {
		return nil
	}
	dto := &VaultDTO{
		ID:                 rec.ID,
		Name:               rec.Name,
		KDFAlgo:            rec.KDFAlgo,
		KDFIterations:      rec.KDFIterations,
		KDFSalt:            rec.KDFSalt,
		WrappedKeyPassword: rec.WrappedKeyPassword,
		WrappedKeyRecovery: rec.WrappedKeyRecovery,
		KeyVerifier:        rec.KeyVerifier,
		AutoLockMinutes:    rec.AutoLockMinutes,
		QuotaBytes:         quotaBytes,
		CreatedAt:          rec.CreatedAt,
		UpdatedAt:          rec.UpdatedAt,
	}
	if stats != nil {
		dto.UsedBytes = stats.UsedBytes
		dto.ItemCount = stats.ItemCount
		dto.FileCount = stats.FileCount
		dto.FolderCount = stats.FolderCount
	}
	return dto
}

func toVaultItemDTO(rec *inventory.VaultItemRecord) VaultItemDTO {
	return VaultItemDTO{
		ID:            rec.ID,
		VaultID:       rec.VaultID,
		ParentID:      rec.ParentID,
		IsFolder:      rec.IsFolder,
		EncryptedMeta: rec.EncryptedMeta,
		CipherSize:    rec.CipherSize,
		CreatedAt:     rec.CreatedAt,
		UpdatedAt:     rec.UpdatedAt,
	}
}

// GetVault returns the current user's zero-knowledge vault metadata without any plaintext secrets.
func GetVault(ctx context.Context) (*VaultStatusResponse, error) {
	dep, actor, store, err := requireVaultSessionActor(ctx)
	if err != nil {
		return nil, err
	}
	v, err := store.GetVaultByUser(ctx, actor.ID)
	if err != nil {
		if errors.Is(err, inventory.ErrVaultNotFound) {
			return &VaultStatusResponse{Exists: false}, nil
		}
		return nil, serializer.NewError(serializer.CodeDBError, "Failed to query zero-knowledge vault", err)
	}
	stats, err := store.ComputeVaultStats(ctx, actor.ID, v.ID)
	if err != nil {
		return nil, serializer.NewError(serializer.CodeDBError, "Failed to compute vault storage usage", err)
	}
	_, quotaBytes := resolveVaultQuotaBytes(ctx, dep, actor)
	return &VaultStatusResponse{
		Exists: true,
		Vault:  toVaultDTO(v, stats, quotaBytes),
	}, nil
}

// CreateVault initializes the user's zero-knowledge vault using client-derived cryptographic envelopes.
func CreateVault(ctx context.Context, input *CreateVaultInput) (*VaultStatusResponse, error) {
	dep, actor, store, err := requireVaultSessionActor(ctx)
	if err != nil {
		return nil, err
	}
	if input == nil {
		return nil, serializer.NewError(serializer.CodeParamErr, "Missing vault initialization payload", nil)
	}

	name, err := normalizeVaultName(input.Name)
	if err != nil {
		return nil, serializer.NewError(serializer.CodeParamErr, err.Error(), err)
	}
	if err := validateVaultKDF(input.KDFAlgo, input.KDFIterations, input.KDFSalt); err != nil {
		return nil, serializer.NewError(serializer.CodeParamErr, err.Error(), err)
	}
	if err := validateCryptoEnvelope(input.WrappedKeyPassword, false); err != nil {
		return nil, serializer.NewError(serializer.CodeParamErr, "Invalid wrapped_key_password envelope: "+err.Error(), err)
	}
	if err := validateCryptoEnvelope(input.WrappedKeyRecovery, true); err != nil {
		return nil, serializer.NewError(serializer.CodeParamErr, "Invalid wrapped_key_recovery envelope: "+err.Error(), err)
	}
	if err := validateCryptoEnvelope(input.KeyVerifier, false); err != nil {
		return nil, serializer.NewError(serializer.CodeParamErr, "Invalid key_verifier envelope: "+err.Error(), err)
	}
	autoLockMins, err := normalizeAutoLockMinutes(input.AutoLockMinutes, true)
	if err != nil {
		return nil, serializer.NewError(serializer.CodeParamErr, err.Error(), err)
	}

	rec := &inventory.VaultRecord{
		UserID:             actor.ID,
		Name:               name,
		KDFAlgo:            strings.TrimSpace(input.KDFAlgo),
		KDFIterations:      input.KDFIterations,
		KDFSalt:            strings.TrimSpace(input.KDFSalt),
		WrappedKeyPassword: strings.TrimSpace(input.WrappedKeyPassword),
		WrappedKeyRecovery: strings.TrimSpace(input.WrappedKeyRecovery),
		KeyVerifier:        strings.TrimSpace(input.KeyVerifier),
		AutoLockMinutes:    autoLockMins,
	}
	created, err := store.CreateVault(ctx, rec)
	if err != nil {
		if errors.Is(err, inventory.ErrVaultAlreadyExists) {
			return nil, serializer.NewError(serializer.CodeConflict, "Zero-knowledge vault already exists for this user", err)
		}
		return nil, serializer.NewError(serializer.CodeDBError, "Failed to initialize zero-knowledge vault", err)
	}

	if vaultDir, dirErr := resolveSafeVaultDir(resolveVaultRootDir(ctx), actor.ID, created.ID); dirErr == nil {
		_ = os.MkdirAll(vaultDir, 0o700)
	}

	_, quotaBytes := resolveVaultQuotaBytes(ctx, dep, actor)
	return &VaultStatusResponse{
		Exists: true,
		Vault:  toVaultDTO(created, &inventory.VaultStats{}, quotaBytes),
	}, nil
}

// UpdateVaultKeys updates wrapped master key parameters (after password change or recovery key reset)
// and/or auto-lock timeout or vault label.
func UpdateVaultKeys(ctx context.Context, input *UpdateVaultKeysInput) (*VaultStatusResponse, error) {
	dep, actor, store, err := requireVaultSessionActor(ctx)
	if err != nil {
		return nil, err
	}
	if input == nil {
		return nil, serializer.NewError(serializer.CodeParamErr, "Missing vault update payload", nil)
	}
	v, err := store.GetVaultByUser(ctx, actor.ID)
	if err != nil {
		if errors.Is(err, inventory.ErrVaultNotFound) {
			return nil, serializer.NewError(serializer.CodeNotFound, "Zero-knowledge vault not initialized", err)
		}
		return nil, serializer.NewError(serializer.CodeDBError, "Failed to load zero-knowledge vault", err)
	}

	changed := false
	if input.Name != nil {
		name, nErr := normalizeVaultName(*input.Name)
		if nErr != nil {
			return nil, serializer.NewError(serializer.CodeParamErr, nErr.Error(), nErr)
		}
		v.Name = name
		changed = true
	}

	keyRotateRequested := input.KDFAlgo != nil || input.KDFIterations != nil || input.KDFSalt != nil || input.WrappedKeyPassword != nil
	if keyRotateRequested {
		if input.KDFAlgo != nil {
			v.KDFAlgo = strings.TrimSpace(*input.KDFAlgo)
		}
		if input.KDFIterations != nil {
			v.KDFIterations = *input.KDFIterations
		}
		if input.KDFSalt != nil {
			v.KDFSalt = strings.TrimSpace(*input.KDFSalt)
		}
		if input.WrappedKeyPassword != nil {
			v.WrappedKeyPassword = strings.TrimSpace(*input.WrappedKeyPassword)
		}
		if input.WrappedKeyPassword == nil || input.KDFSalt == nil {
			return nil, serializer.NewError(serializer.CodeParamErr, "Both kdf_salt and wrapped_key_password are required when updating vault passphrase", nil)
		}
		if err := validateVaultKDF(v.KDFAlgo, v.KDFIterations, v.KDFSalt); err != nil {
			return nil, serializer.NewError(serializer.CodeParamErr, err.Error(), err)
		}
		if err := validateCryptoEnvelope(v.WrappedKeyPassword, false); err != nil {
			return nil, serializer.NewError(serializer.CodeParamErr, "Invalid wrapped_key_password envelope: "+err.Error(), err)
		}
		changed = true
	}

	if input.WrappedKeyRecovery != nil {
		trimmed := strings.TrimSpace(*input.WrappedKeyRecovery)
		if err := validateCryptoEnvelope(trimmed, true); err != nil {
			return nil, serializer.NewError(serializer.CodeParamErr, "Invalid wrapped_key_recovery envelope: "+err.Error(), err)
		}
		v.WrappedKeyRecovery = trimmed
		changed = true
	}

	if input.KeyVerifier != nil {
		trimmed := strings.TrimSpace(*input.KeyVerifier)
		if err := validateCryptoEnvelope(trimmed, false); err != nil {
			return nil, serializer.NewError(serializer.CodeParamErr, "Invalid key_verifier envelope: "+err.Error(), err)
		}
		v.KeyVerifier = trimmed
		changed = true
	}

	if input.AutoLockMinutes != nil {
		mins, mErr := normalizeAutoLockMinutes(*input.AutoLockMinutes, false)
		if mErr != nil {
			return nil, serializer.NewError(serializer.CodeParamErr, mErr.Error(), mErr)
		}
		v.AutoLockMinutes = mins
		changed = true
	}

	if !changed {
		return nil, serializer.NewError(serializer.CodeParamErr, "No vault key or setting updates provided", nil)
	}

	updated, err := store.UpdateVaultKeys(ctx, actor.ID, v)
	if err != nil {
		if errors.Is(err, inventory.ErrVaultNotFound) {
			return nil, serializer.NewError(serializer.CodeNotFound, "Zero-knowledge vault not initialized", err)
		}
		return nil, serializer.NewError(serializer.CodeDBError, "Failed to update zero-knowledge vault keys", err)
	}
	stats, err := store.ComputeVaultStats(ctx, actor.ID, updated.ID)
	if err != nil {
		return nil, serializer.NewError(serializer.CodeDBError, "Failed to compute vault storage usage", err)
	}
	_, quotaBytes := resolveVaultQuotaBytes(ctx, dep, actor)
	return &VaultStatusResponse{
		Exists: true,
		Vault:  toVaultDTO(updated, stats, quotaBytes),
	}, nil
}

// DeleteVault permanently destroys the user's vault metadata and all encrypted blobs on disk.
func DeleteVault(ctx context.Context, confirmed bool) (*DeleteVaultResponse, error) {
	if !confirmed {
		return nil, serializer.NewError(serializer.CodeParamErr, "Explicit confirmation is required to destroy the vault", nil)
	}
	_, actor, store, err := requireVaultSessionActor(ctx)
	if err != nil {
		return nil, err
	}
	v, err := store.GetVaultByUser(ctx, actor.ID)
	if err != nil {
		if errors.Is(err, inventory.ErrVaultNotFound) {
			return nil, serializer.NewError(serializer.CodeNotFound, "Zero-knowledge vault not initialized", err)
		}
		return nil, serializer.NewError(serializer.CodeDBError, "Failed to load zero-knowledge vault", err)
	}
	stats, _ := store.ComputeVaultStats(ctx, actor.ID, v.ID)

	storageKeys, err := store.DeleteVault(ctx, actor.ID, v.ID)
	if err != nil {
		if errors.Is(err, inventory.ErrVaultNotFound) {
			return nil, serializer.NewError(serializer.CodeNotFound, "Zero-knowledge vault not initialized", err)
		}
		return nil, serializer.NewError(serializer.CodeDBError, "Failed to destroy zero-knowledge vault", err)
	}

	removedCount := 0
	if vaultDir, dirErr := resolveSafeVaultDir(resolveVaultRootDir(ctx), actor.ID, v.ID); dirErr == nil {
		for _, key := range storageKeys {
			if blobPath, pErr := resolveSafeVaultBlobPath(vaultDir, key); pErr == nil {
				if rmErr := os.Remove(blobPath); rmErr == nil || os.IsNotExist(rmErr) {
					removedCount++
				}
			}
		}
		_ = os.RemoveAll(vaultDir)
	}

	var freedBytes int64
	if stats != nil {
		freedBytes = stats.UsedBytes
	}
	return &DeleteVaultResponse{
		Destroyed:    true,
		RemovedBlobs: removedCount,
		FreedBytes:   freedBytes,
	}, nil
}

// ListVaultItems lists encrypted items directly inside parentID (empty or "root" for root).
func ListVaultItems(ctx context.Context, rawParentID string) (*VaultItemsResponse, error) {
	dep, actor, store, err := requireVaultSessionActor(ctx)
	if err != nil {
		return nil, err
	}
	v, err := store.GetVaultByUser(ctx, actor.ID)
	if err != nil {
		if errors.Is(err, inventory.ErrVaultNotFound) {
			return nil, serializer.NewError(serializer.CodeNotFound, "Zero-knowledge vault not initialized", err)
		}
		return nil, serializer.NewError(serializer.CodeDBError, "Failed to query zero-knowledge vault", err)
	}

	parentID := normalizeVaultParentID(rawParentID)
	recs, err := store.ListItems(ctx, actor.ID, v.ID, parentID)
	if err != nil {
		if errors.Is(err, inventory.ErrVaultInvalidParent) {
			return nil, serializer.NewError(serializer.CodeNotFound, "Vault parent folder not found", err)
		}
		return nil, serializer.NewError(serializer.CodeDBError, "Failed to list vault items", err)
	}

	stats, err := store.ComputeVaultStats(ctx, actor.ID, v.ID)
	if err != nil {
		return nil, serializer.NewError(serializer.CodeDBError, "Failed to compute vault storage usage", err)
	}
	_, quotaBytes := resolveVaultQuotaBytes(ctx, dep, actor)

	items := make([]VaultItemDTO, 0, len(recs))
	for _, r := range recs {
		items = append(items, toVaultItemDTO(r))
	}
	return &VaultItemsResponse{
		VaultID:    v.ID,
		ParentID:   parentID,
		UsedBytes:  stats.UsedBytes,
		QuotaBytes: quotaBytes,
		Items:      items,
	}, nil
}

// CreateVaultFolder creates a virtual encrypted folder inside the user's vault.
func CreateVaultFolder(ctx context.Context, input *CreateVaultFolderInput) (*VaultItemDTO, error) {
	_, actor, store, err := requireVaultSessionActor(ctx)
	if err != nil {
		return nil, err
	}
	if input == nil {
		return nil, serializer.NewError(serializer.CodeParamErr, "Missing folder payload", nil)
	}
	if err := validateEncryptedMeta(input.EncryptedMeta); err != nil {
		return nil, serializer.NewError(serializer.CodeParamErr, "Invalid encrypted_meta envelope: "+err.Error(), err)
	}
	v, err := store.GetVaultByUser(ctx, actor.ID)
	if err != nil {
		if errors.Is(err, inventory.ErrVaultNotFound) {
			return nil, serializer.NewError(serializer.CodeNotFound, "Zero-knowledge vault not initialized", err)
		}
		return nil, serializer.NewError(serializer.CodeDBError, "Failed to query zero-knowledge vault", err)
	}

	parentID := normalizeVaultParentID(input.ParentID)
	created, err := store.CreateItem(ctx, &inventory.VaultItemRecord{
		VaultID:       v.ID,
		UserID:        actor.ID,
		ParentID:      parentID,
		IsFolder:      true,
		EncryptedMeta: strings.TrimSpace(input.EncryptedMeta),
	})
	if err != nil {
		if errors.Is(err, inventory.ErrVaultInvalidParent) {
			return nil, serializer.NewError(serializer.CodeNotFound, "Target parent folder not found", err)
		}
		return nil, serializer.NewError(serializer.CodeDBError, "Failed to create encrypted folder", err)
	}
	dto := toVaultItemDTO(created)
	return &dto, nil
}

// UploadVaultItem stores an already client-encrypted PNV1 ciphertext blob into isolated vault storage.
func UploadVaultItem(ctx context.Context, rawParentID string, encryptedMeta string, fh *multipart.FileHeader) (*VaultItemDTO, error) {
	dep, actor, store, err := requireVaultSessionActor(ctx)
	if err != nil {
		return nil, err
	}
	if fh == nil {
		return nil, serializer.NewError(serializer.CodeParamErr, "Encrypted blob file is required", nil)
	}
	if err := validateEncryptedMeta(encryptedMeta); err != nil {
		return nil, serializer.NewError(serializer.CodeParamErr, "Invalid encrypted_meta envelope: "+err.Error(), err)
	}
	v, err := store.GetVaultByUser(ctx, actor.ID)
	if err != nil {
		if errors.Is(err, inventory.ErrVaultNotFound) {
			return nil, serializer.NewError(serializer.CodeNotFound, "Zero-knowledge vault not initialized", err)
		}
		return nil, serializer.NewError(serializer.CodeDBError, "Failed to query zero-knowledge vault", err)
	}

	parentID := normalizeVaultParentID(rawParentID)
	if parentID != "" {
		parent, pErr := store.GetItem(ctx, actor.ID, v.ID, parentID)
		if pErr != nil || !parent.IsFolder {
			return nil, serializer.NewError(serializer.CodeNotFound, "Target parent folder not found", pErr)
		}
	}

	// Pre-flight quota verification before streaming ciphertext onto disk.
	stats, err := store.ComputeVaultStats(ctx, actor.ID, v.ID)
	if err != nil {
		return nil, serializer.NewError(serializer.CodeDBError, "Failed to compute vault storage usage", err)
	}
	loadedUser, quotaBytes := resolveVaultQuotaBytes(ctx, dep, actor)
	if quotaBytes > 0 && fh.Size > 0 && loadedUser.Storage+stats.UsedBytes+fh.Size > quotaBytes {
		return nil, serializer.NewError(serializer.CodeInsufficientCapacity, "Storage quota exceeded", nil)
	}

	src, err := fh.Open()
	if err != nil {
		return nil, serializer.NewError(serializer.CodeIOFailed, "Failed to open uploaded ciphertext stream", err)
	}
	defer src.Close()

	var header [pnv1HeaderSize]byte
	if _, err := io.ReadFull(src, header[:]); err != nil {
		return nil, serializer.NewError(serializer.CodeParamErr, "Ciphertext blob is truncated or missing PNV1 header", err)
	}
	expectedCipherSize, err := validatePNV1Header(header[:])
	if err != nil {
		return nil, serializer.NewError(serializer.CodeParamErr, err.Error(), err)
	}
	if quotaBytes > 0 && loadedUser.Storage+stats.UsedBytes+int64(expectedCipherSize) > quotaBytes {
		return nil, serializer.NewError(serializer.CodeInsufficientCapacity, "Storage quota exceeded", nil)
	}

	vaultDir, err := resolveSafeVaultDir(resolveVaultRootDir(ctx), actor.ID, v.ID)
	if err != nil {
		return nil, serializer.NewError(serializer.CodeInternalSetting, "Invalid vault storage path", err)
	}
	if err := os.MkdirAll(vaultDir, 0o700); err != nil {
		return nil, serializer.NewError(serializer.CodeIOFailed, "Failed to initialize vault storage directory", err)
	}

	storageKey, err := newRandomStorageKey()
	if err != nil {
		return nil, serializer.NewError(serializer.CodeEncryptError, "Failed to allocate opaque storage key", err)
	}
	finalPath, err := resolveSafeVaultBlobPath(vaultDir, storageKey)
	if err != nil {
		return nil, serializer.NewError(serializer.CodeInternalSetting, "Invalid vault blob path", err)
	}

	writtenBytes, err := writePNV1StreamAtomically(vaultDir, finalPath, header[:], src, expectedCipherSize)
	if err != nil {
		return nil, err
	}

	// Re-check quota with exact written byte count before committing metadata.
	if quotaBytes > 0 && loadedUser.Storage+stats.UsedBytes+writtenBytes > quotaBytes {
		_ = os.Remove(finalPath)
		return nil, serializer.NewError(serializer.CodeInsufficientCapacity, "Storage quota exceeded", nil)
	}

	created, err := store.CreateItem(ctx, &inventory.VaultItemRecord{
		VaultID:       v.ID,
		UserID:        actor.ID,
		ParentID:      parentID,
		IsFolder:      false,
		EncryptedMeta: strings.TrimSpace(encryptedMeta),
		CipherSize:    writtenBytes,
		StorageKey:    storageKey,
	})
	if err != nil {
		_ = os.Remove(finalPath)
		if errors.Is(err, inventory.ErrVaultInvalidParent) {
			return nil, serializer.NewError(serializer.CodeNotFound, "Target parent folder not found", err)
		}
		return nil, serializer.NewError(serializer.CodeDBError, "Failed to persist encrypted vault item", err)
	}

	dto := toVaultItemDTO(created)
	return &dto, nil
}

// StreamVaultItemBlob streams the opaque PNV1 ciphertext blob to the browser for client-side decryption.
func StreamVaultItemBlob(c *gin.Context, itemID string) error {
	ctx := c.Request.Context()
	_, actor, store, err := requireVaultSessionActor(ctx)
	if err != nil {
		return err
	}
	v, err := store.GetVaultByUser(ctx, actor.ID)
	if err != nil {
		if errors.Is(err, inventory.ErrVaultNotFound) {
			return serializer.NewError(serializer.CodeNotFound, "Zero-knowledge vault not initialized", err)
		}
		return serializer.NewError(serializer.CodeDBError, "Failed to query zero-knowledge vault", err)
	}
	item, err := store.GetItem(ctx, actor.ID, v.ID, strings.TrimSpace(itemID))
	if err != nil {
		if errors.Is(err, inventory.ErrVaultItemNotFound) {
			return serializer.NewError(serializer.CodeNotFound, "Vault item not found", err)
		}
		return serializer.NewError(serializer.CodeDBError, "Failed to load vault item", err)
	}
	if item.IsFolder || item.StorageKey == "" {
		return serializer.NewError(serializer.CodeParamErr, "Vault folder has no ciphertext blob", nil)
	}

	vaultDir, err := resolveSafeVaultDir(resolveVaultRootDir(ctx), actor.ID, v.ID)
	if err != nil {
		return serializer.NewError(serializer.CodeInternalSetting, "Invalid vault directory", err)
	}
	blobPath, err := resolveSafeVaultBlobPath(vaultDir, item.StorageKey)
	if err != nil {
		return serializer.NewError(serializer.CodeInternalSetting, "Invalid vault blob path", err)
	}

	f, err := os.Open(blobPath)
	if err != nil {
		if os.IsNotExist(err) {
			return serializer.NewError(serializer.CodeNotFound, "Vault ciphertext blob not found on disk", err)
		}
		return serializer.NewError(serializer.CodeIOFailed, "Failed to open vault ciphertext blob", err)
	}
	defer f.Close()

	c.Header("Content-Type", "application/octet-stream")
	c.Header("Cache-Control", "private, no-store")
	c.Header("X-Content-Type-Options", "nosniff")
	c.Header("Content-Disposition", `attachment; filename="vault-blob.pnv"`)
	http.ServeContent(c.Writer, c.Request, "vault-blob.pnv", time.UnixMilli(item.UpdatedAt), f)
	return nil
}

// UpdateVaultItem updates encrypted metadata (e.g. client-side rename) and/or moves parent_id within the vault.
func UpdateVaultItem(ctx context.Context, itemID string, input *UpdateVaultItemInput) (*VaultItemDTO, error) {
	_, actor, store, err := requireVaultSessionActor(ctx)
	if err != nil {
		return nil, err
	}
	if input == nil || (input.EncryptedMeta == nil && input.ParentID == nil) {
		return nil, serializer.NewError(serializer.CodeParamErr, "No vault item updates provided", nil)
	}

	var nextMeta *string
	if input.EncryptedMeta != nil {
		trimmed := strings.TrimSpace(*input.EncryptedMeta)
		if err := validateEncryptedMeta(trimmed); err != nil {
			return nil, serializer.NewError(serializer.CodeParamErr, "Invalid encrypted_meta envelope: "+err.Error(), err)
		}
		nextMeta = &trimmed
	}

	v, err := store.GetVaultByUser(ctx, actor.ID)
	if err != nil {
		if errors.Is(err, inventory.ErrVaultNotFound) {
			return nil, serializer.NewError(serializer.CodeNotFound, "Zero-knowledge vault not initialized", err)
		}
		return nil, serializer.NewError(serializer.CodeDBError, "Failed to query zero-knowledge vault", err)
	}

	updated, err := store.UpdateItem(ctx, actor.ID, v.ID, strings.TrimSpace(itemID), nextMeta, input.ParentID)
	if err != nil {
		switch {
		case errors.Is(err, inventory.ErrVaultItemNotFound):
			return nil, serializer.NewError(serializer.CodeNotFound, "Vault item not found", err)
		case errors.Is(err, inventory.ErrVaultInvalidParent):
			return nil, serializer.NewError(serializer.CodeNotFound, "Target parent folder not found", err)
		case errors.Is(err, inventory.ErrVaultCycleDetected):
			return nil, serializer.NewError(serializer.CodeConflict, "Cannot move a vault folder into itself or its descendant", err)
		default:
			return nil, serializer.NewError(serializer.CodeDBError, "Failed to update vault item", err)
		}
	}

	dto := toVaultItemDTO(updated)
	return &dto, nil
}

// DeleteVaultItem recursively deletes a vault item or folder and immediately removes its .pnv ciphertext blobs.
func DeleteVaultItem(ctx context.Context, itemID string) (*DeleteVaultItemResponse, error) {
	_, actor, store, err := requireVaultSessionActor(ctx)
	if err != nil {
		return nil, err
	}
	v, err := store.GetVaultByUser(ctx, actor.ID)
	if err != nil {
		if errors.Is(err, inventory.ErrVaultNotFound) {
			return nil, serializer.NewError(serializer.CodeNotFound, "Zero-knowledge vault not initialized", err)
		}
		return nil, serializer.NewError(serializer.CodeDBError, "Failed to query zero-knowledge vault", err)
	}

	deletedCount, storageKeys, freedBytes, err := store.DeleteItemRecursive(ctx, actor.ID, v.ID, strings.TrimSpace(itemID))
	if err != nil {
		if errors.Is(err, inventory.ErrVaultItemNotFound) {
			return nil, serializer.NewError(serializer.CodeNotFound, "Vault item not found", err)
		}
		return nil, serializer.NewError(serializer.CodeDBError, "Failed to delete vault item", err)
	}

	if len(storageKeys) > 0 {
		if vaultDir, dirErr := resolveSafeVaultDir(resolveVaultRootDir(ctx), actor.ID, v.ID); dirErr == nil {
			for _, key := range storageKeys {
				if blobPath, pErr := resolveSafeVaultBlobPath(vaultDir, key); pErr == nil {
					_ = os.Remove(blobPath)
				}
			}
		}
	}

	return &DeleteVaultItemResponse{
		DeletedCount: deletedCount,
		FreedBytes:   freedBytes,
	}, nil
}

func normalizeVaultName(raw string) (string, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return "Personal Vault", nil
	}
	if len([]rune(trimmed)) > 128 {
		return "", errors.New("vault name exceeds 128 characters")
	}
	for _, r := range trimmed {
		if r < 0x20 || r == 0x7f {
			return "", errors.New("vault name contains invalid control characters")
		}
	}
	return trimmed, nil
}

func normalizeVaultParentID(raw string) string {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" || trimmed == "root" {
		return ""
	}
	return trimmed
}

func normalizeAutoLockMinutes(val int, allowZeroDefault bool) (int, error) {
	if val == 0 && allowZeroDefault {
		return vaultDefaultAutoLockMins, nil
	}
	if val < 1 || val > vaultMaxAutoLockMins {
		return 0, fmt.Errorf("auto_lock_minutes must be between 1 and %d", vaultMaxAutoLockMins)
	}
	return val, nil
}

func validateVaultKDF(algo string, iterations int, salt string) error {
	if strings.TrimSpace(algo) != vaultKDFAlgoPBKDF2SHA256 {
		return errors.New("kdf_algo must be PBKDF2-SHA256")
	}
	if iterations < vaultMinKDFIterations || iterations > vaultMaxKDFIterations {
		return fmt.Errorf("kdf_iterations must be between %d and %d", vaultMinKDFIterations, vaultMaxKDFIterations)
	}
	trimmedSalt := strings.TrimSpace(salt)
	if trimmedSalt == "" || len(trimmedSalt) > 255 {
		return errors.New("invalid kdf_salt length")
	}
	saltBytes, err := base64.StdEncoding.DecodeString(trimmedSalt)
	if err != nil || len(saltBytes) < 16 {
		return errors.New("kdf_salt must decode to at least 16 bytes")
	}
	return nil
}

func validateCryptoEnvelope(raw string, requireRecoveryKDF bool) error {
	return validateEnvelopePayload(raw, vaultMaxEnvelopeLen, requireRecoveryKDF, false)
}

func validateEncryptedMeta(raw string) error {
	return validateEnvelopePayload(raw, vaultMaxEncryptedMetaLen, false, true)
}

func validateEnvelopePayload(raw string, maxLen int, requireRecoveryKDF bool, strictMetaKeys bool) error {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" || len(trimmed) > maxLen {
		return errors.New("invalid envelope length")
	}
	var fields map[string]any
	if err := json.Unmarshal([]byte(trimmed), &fields); err != nil {
		return errors.New("envelope must be valid JSON")
	}
	if err := checkForbiddenPlaintextKeys(fields); err != nil {
		return err
	}
	if strictMetaKeys && len(fields) != 3 {
		return errors.New("encrypted_meta must contain only v, iv, ct fields")
	}
	vNum, ok := fields["v"].(float64)
	if !ok || int(vNum) != 1 {
		return errors.New("unsupported envelope version")
	}
	ivStr, ok := fields["iv"].(string)
	if !ok {
		return errors.New("missing iv")
	}
	ivBytes, err := base64.StdEncoding.DecodeString(ivStr)
	if err != nil || len(ivBytes) != 12 {
		return errors.New("iv must decode to 12 bytes")
	}
	ctStr, ok := fields["ct"].(string)
	if !ok {
		return errors.New("missing ct")
	}
	ctBytes, err := base64.StdEncoding.DecodeString(ctStr)
	if err != nil || len(ctBytes) < 16 {
		return errors.New("ct must decode to at least 16 bytes")
	}
	if requireRecoveryKDF {
		kdfStr, ok := fields["kdf"].(string)
		if !ok || strings.TrimSpace(kdfStr) == "" {
			return errors.New("missing recovery kdf")
		}
		saltStr, ok := fields["salt"].(string)
		if !ok {
			return errors.New("missing recovery salt")
		}
		saltBytes, err := base64.StdEncoding.DecodeString(saltStr)
		if err != nil || len(saltBytes) < 16 {
			return errors.New("recovery salt must decode to at least 16 bytes")
		}
	}
	return nil
}

func checkForbiddenPlaintextKeys(fields map[string]any) error {
	for _, k := range []string{"name", "filename", "mime", "ext", "plaintext", "password", "passphrase", "master_key", "masterKey", "recovery_key", "recoveryKey"} {
		if _, exists := fields[k]; exists {
			return fmt.Errorf("plaintext field %q is not permitted in zero-knowledge envelope", k)
		}
	}
	return nil
}

func validatePNV1Header(header []byte) (uint64, error) {
	if len(header) != pnv1HeaderSize {
		return 0, errors.New("invalid PNV1 header size")
	}
	if string(header[0:4]) != pnv1Magic {
		return 0, errors.New("ciphertext blob must begin with PNV1 magic header")
	}
	chunkSize := binary.BigEndian.Uint32(header[4:8])
	if chunkSize < pnv1MinChunk || chunkSize > pnv1MaxChunk {
		return 0, errors.New("invalid PNV1 chunk size")
	}
	plainSize := binary.BigEndian.Uint64(header[8:16])
	const maxPlainSize = uint64(1) << 50
	if plainSize > maxPlainSize {
		return 0, errors.New("PNV1 plain size exceeds supported bounds")
	}
	var totalChunks uint64 = 1
	if plainSize > 0 {
		totalChunks = (plainSize + uint64(chunkSize) - 1) / uint64(chunkSize)
	}
	expectedCipher := uint64(pnv1HeaderSize) + plainSize + totalChunks*uint64(pnv1TagSize)
	return expectedCipher, nil
}

func writePNV1StreamAtomically(vaultDir, finalPath string, header []byte, body io.Reader, expectedTotal uint64) (int64, error) {
	tmpSuffix, err := newRandomHex(8)
	if err != nil {
		return 0, serializer.NewError(serializer.CodeIOFailed, "Failed to allocate temp blob name", err)
	}
	tmpPath := filepath.Join(vaultDir, ".tmp-"+tmpSuffix+".pnv")
	f, err := os.OpenFile(tmpPath, os.O_CREATE|os.O_WRONLY|os.O_EXCL, 0o600)
	if err != nil {
		return 0, serializer.NewError(serializer.CodeIOFailed, "Failed to create vault blob file", err)
	}

	cleanup := func() {
		_ = f.Close()
		_ = os.Remove(tmpPath)
	}

	if _, err := f.Write(header); err != nil {
		cleanup()
		return 0, serializer.NewError(serializer.CodeIOFailed, "Failed to write vault blob header", err)
	}

	// Copy bounded stream up to expectedTotal - len(header) + 1 so trailing junk is caught cleanly.
	remainingExpected := int64(expectedTotal) - int64(len(header))
	limited := io.LimitReader(body, remainingExpected+1)
	copied, err := io.Copy(f, limited)
	if err != nil {
		cleanup()
		return 0, serializer.NewError(serializer.CodeIOFailed, "Failed to stream ciphertext blob", err)
	}
	if copied != remainingExpected {
		cleanup()
		return 0, serializer.NewError(serializer.CodeParamErr, "Ciphertext blob size does not match PNV1 header framing", nil)
	}
	if err := f.Sync(); err != nil {
		cleanup()
		return 0, serializer.NewError(serializer.CodeIOFailed, "Failed to flush vault blob", err)
	}
	if err := f.Close(); err != nil {
		_ = os.Remove(tmpPath)
		return 0, serializer.NewError(serializer.CodeIOFailed, "Failed to close vault blob", err)
	}
	if err := os.Rename(tmpPath, finalPath); err != nil {
		_ = os.Remove(tmpPath)
		return 0, serializer.NewError(serializer.CodeIOFailed, "Failed to finalize vault blob", err)
	}
	_ = os.Chmod(finalPath, 0o600)
	return int64(expectedTotal), nil
}

func resolveSafeVaultDir(rootDir string, userID int, vaultID string) (string, error) {
	if userID <= 0 {
		return "", errors.New("invalid user id")
	}
	if !safeVaultHexIDRegex.MatchString(vaultID) {
		return "", errors.New("invalid vault id")
	}
	absRoot, err := filepath.Abs(filepath.Clean(rootDir))
	if err != nil {
		return "", err
	}
	userSeg := strconv.Itoa(userID)
	target := filepath.Join(absRoot, userSeg, vaultID)
	rel, err := filepath.Rel(absRoot, target)
	if err != nil {
		return "", err
	}
	expectedRel := filepath.Join(userSeg, vaultID)
	if rel != expectedRel || strings.HasPrefix(rel, "..") {
		return "", errors.New("vault directory escapes storage root")
	}
	return target, nil
}

func resolveSafeVaultBlobPath(vaultDir string, storageKey string) (string, error) {
	if !safeVaultStorageKeyRegex.MatchString(storageKey) {
		return "", errors.New("invalid vault storage key")
	}
	absVaultDir, err := filepath.Abs(filepath.Clean(vaultDir))
	if err != nil {
		return "", err
	}
	target := filepath.Join(absVaultDir, storageKey)
	rel, err := filepath.Rel(absVaultDir, target)
	if err != nil || rel != storageKey || strings.ContainsAny(rel, `/\`) {
		return "", errors.New("vault blob path traversal detected")
	}
	return target, nil
}

func newRandomStorageKey() (string, error) {
	h, err := newRandomHex(16)
	if err != nil {
		return "", err
	}
	return h + ".pnv", nil
}

func newRandomHex(nBytes int) (string, error) {
	b := make([]byte, nBytes)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return hex.EncodeToString(b), nil
}
