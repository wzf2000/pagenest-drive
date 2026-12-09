package inventory

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"strings"
	"time"

	"entgo.io/ent/dialect"
	"github.com/wzf2000/pagenest-drive/ent"
	"github.com/wzf2000/pagenest-drive/pkg/logging"
)

var (
	// ErrVaultNotFound indicates the user has not initialized a zero-knowledge vault.
	ErrVaultNotFound = errors.New("vault not found")
	// ErrVaultAlreadyExists indicates the user already has an initialized vault.
	ErrVaultAlreadyExists = errors.New("vault already exists")
	// ErrVaultItemNotFound indicates a vault item does not exist or is not owned by the user.
	ErrVaultItemNotFound = errors.New("vault item not found")
	// ErrVaultInvalidParent indicates parent_id is missing, not owned, or not a folder.
	ErrVaultInvalidParent = errors.New("invalid vault parent folder")
	// ErrVaultCycleDetected indicates moving a folder into itself or one of its descendants.
	ErrVaultCycleDetected = errors.New("vault folder cycle detected")
)

// VaultRecord persists per-user zero-knowledge envelope parameters (no plaintext secrets).
type VaultRecord struct {
	ID                 string `json:"id"`
	UserID             int    `json:"-"`
	Name               string `json:"name"`
	KDFAlgo            string `json:"kdf_algo"`
	KDFIterations      int    `json:"kdf_iterations"`
	KDFSalt            string `json:"kdf_salt"`
	WrappedKeyPassword string `json:"wrapped_key_password"`
	WrappedKeyRecovery string `json:"wrapped_key_recovery"`
	KeyVerifier        string `json:"key_verifier"`
	AutoLockMinutes    int    `json:"auto_lock_minutes"`
	CreatedAt          int64  `json:"created_at"`
	UpdatedAt          int64  `json:"updated_at"`
}

// VaultItemRecord persists a client-encrypted vault folder or ciphertext blob reference.
type VaultItemRecord struct {
	ID            string `json:"id"`
	VaultID       string `json:"vault_id"`
	UserID        int    `json:"-"`
	ParentID      string `json:"parent_id"`
	IsFolder      bool   `json:"is_folder"`
	EncryptedMeta string `json:"encrypted_meta"`
	CipherSize    int64  `json:"cipher_size"`
	StorageKey    string `json:"-"`
	CreatedAt     int64  `json:"created_at"`
	UpdatedAt     int64  `json:"updated_at"`
}

// VaultStats captures isolated quota accounting inside a user's zero-knowledge vault.
type VaultStats struct {
	UsedBytes   int64 `json:"used_bytes"`
	ItemCount   int64 `json:"item_count"`
	FileCount   int64 `json:"file_count"`
	FolderCount int64 `json:"folder_count"`
}

// VaultStore provides dialect-safe persistence for zk_vaults and zk_vault_items.
type VaultStore struct {
	client *ent.Client
}

// NewVaultStore constructs a VaultStore backed by the shared ent.Client connection pool.
func NewVaultStore(client *ent.Client) *VaultStore {
	return &VaultStore{client: client}
}

// EnsureVaultSchemaExtensions idempotently provisions zk_vaults and zk_vault_items
// tables and indexes across SQLite, MySQL/MariaDB, and PostgreSQL.
func EnsureVaultSchemaExtensions(ctx context.Context, _ logging.Logger, client *ent.Client) error {
	if client == nil {
		return errors.New("nil database client")
	}

	var stmts []string
	switch client.Dialect() {
	case dialect.MySQL:
		stmts = []string{
			`CREATE TABLE IF NOT EXISTS zk_vaults (
				id VARCHAR(64) NOT NULL,
				user_id BIGINT NOT NULL,
				name VARCHAR(128) NOT NULL DEFAULT 'Personal Vault',
				kdf_algo VARCHAR(32) NOT NULL,
				kdf_iterations INT NOT NULL,
				kdf_salt VARCHAR(255) NOT NULL,
				wrapped_key_password TEXT NOT NULL,
				wrapped_key_recovery TEXT NOT NULL,
				key_verifier TEXT NOT NULL,
				auto_lock_minutes INT NOT NULL DEFAULT 15,
				created_at BIGINT NOT NULL,
				updated_at BIGINT NOT NULL,
				PRIMARY KEY (id),
				UNIQUE INDEX idx_zk_vaults_user_id (user_id)
			) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_unicode_ci`,
			`CREATE TABLE IF NOT EXISTS zk_vault_items (
				id VARCHAR(64) NOT NULL,
				vault_id VARCHAR(64) NOT NULL,
				user_id BIGINT NOT NULL,
				parent_id VARCHAR(64) NOT NULL DEFAULT '',
				is_folder INT NOT NULL DEFAULT 0,
				encrypted_meta TEXT NOT NULL,
				cipher_size BIGINT NOT NULL DEFAULT 0,
				storage_key VARCHAR(128) NOT NULL DEFAULT '',
				created_at BIGINT NOT NULL,
				updated_at BIGINT NOT NULL,
				PRIMARY KEY (id),
				INDEX idx_zk_vault_items_parent (vault_id, user_id, parent_id, is_folder, created_at),
				INDEX idx_zk_vault_items_user (user_id, vault_id)
			) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_unicode_ci`,
		}
	case dialect.Postgres:
		stmts = []string{
			`CREATE TABLE IF NOT EXISTS zk_vaults (
				id VARCHAR(64) PRIMARY KEY,
				user_id BIGINT NOT NULL,
				name VARCHAR(128) NOT NULL DEFAULT 'Personal Vault',
				kdf_algo VARCHAR(32) NOT NULL,
				kdf_iterations INTEGER NOT NULL,
				kdf_salt VARCHAR(255) NOT NULL,
				wrapped_key_password TEXT NOT NULL,
				wrapped_key_recovery TEXT NOT NULL,
				key_verifier TEXT NOT NULL,
				auto_lock_minutes INTEGER NOT NULL DEFAULT 15,
				created_at BIGINT NOT NULL,
				updated_at BIGINT NOT NULL
			)`,
			`CREATE UNIQUE INDEX IF NOT EXISTS idx_zk_vaults_user_id ON zk_vaults (user_id)`,
			`CREATE TABLE IF NOT EXISTS zk_vault_items (
				id VARCHAR(64) PRIMARY KEY,
				vault_id VARCHAR(64) NOT NULL,
				user_id BIGINT NOT NULL,
				parent_id VARCHAR(64) NOT NULL DEFAULT '',
				is_folder INTEGER NOT NULL DEFAULT 0,
				encrypted_meta TEXT NOT NULL,
				cipher_size BIGINT NOT NULL DEFAULT 0,
				storage_key VARCHAR(128) NOT NULL DEFAULT '',
				created_at BIGINT NOT NULL,
				updated_at BIGINT NOT NULL
			)`,
			`CREATE INDEX IF NOT EXISTS idx_zk_vault_items_parent ON zk_vault_items (vault_id, user_id, parent_id, is_folder, created_at)`,
			`CREATE INDEX IF NOT EXISTS idx_zk_vault_items_user ON zk_vault_items (user_id, vault_id)`,
		}
	default:
		// SQLite
		stmts = []string{
			`CREATE TABLE IF NOT EXISTS zk_vaults (
				id TEXT PRIMARY KEY,
				user_id INTEGER NOT NULL,
				name TEXT NOT NULL DEFAULT 'Personal Vault',
				kdf_algo TEXT NOT NULL,
				kdf_iterations INTEGER NOT NULL,
				kdf_salt TEXT NOT NULL,
				wrapped_key_password TEXT NOT NULL,
				wrapped_key_recovery TEXT NOT NULL,
				key_verifier TEXT NOT NULL,
				auto_lock_minutes INTEGER NOT NULL DEFAULT 15,
				created_at INTEGER NOT NULL,
				updated_at INTEGER NOT NULL
			)`,
			`CREATE UNIQUE INDEX IF NOT EXISTS idx_zk_vaults_user_id ON zk_vaults (user_id)`,
			`CREATE TABLE IF NOT EXISTS zk_vault_items (
				id TEXT PRIMARY KEY,
				vault_id TEXT NOT NULL,
				user_id INTEGER NOT NULL,
				parent_id TEXT NOT NULL DEFAULT '',
				is_folder INTEGER NOT NULL DEFAULT 0,
				encrypted_meta TEXT NOT NULL,
				cipher_size INTEGER NOT NULL DEFAULT 0,
				storage_key TEXT NOT NULL DEFAULT '',
				created_at INTEGER NOT NULL,
				updated_at INTEGER NOT NULL
			)`,
			`CREATE INDEX IF NOT EXISTS idx_zk_vault_items_parent ON zk_vault_items (vault_id, user_id, parent_id, is_folder, created_at)`,
			`CREATE INDEX IF NOT EXISTS idx_zk_vault_items_user ON zk_vault_items (user_id, vault_id)`,
		}
	}

	for _, stmt := range stmts {
		if _, err := client.ExecContext(ctx, stmt); err != nil {
			return fmt.Errorf("apply vault schema statement: %w", err)
		}
	}
	return nil
}

func (s *VaultStore) bindQuery(query string) string {
	if s.client.Dialect() != dialect.Postgres {
		return query
	}
	var out strings.Builder
	out.Grow(len(query) + 16)
	idx := 1
	for i := 0; i < len(query); i++ {
		if query[i] == '?' {
			fmt.Fprintf(&out, "$%d", idx)
			idx++
		} else {
			out.WriteByte(query[i])
		}
	}
	return out.String()
}

// GetVaultByUser returns the user's vault record or ErrVaultNotFound if uninitialized.
func (s *VaultStore) GetVaultByUser(ctx context.Context, userID int) (*VaultRecord, error) {
	q := s.bindQuery(`SELECT id, user_id, name, kdf_algo, kdf_iterations, kdf_salt, wrapped_key_password, wrapped_key_recovery, key_verifier, auto_lock_minutes, created_at, updated_at
		FROM zk_vaults WHERE user_id = ?`)
	rows, err := s.client.QueryContext(ctx, q, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	if !rows.Next() {
		if err := rows.Err(); err != nil {
			return nil, err
		}
		return nil, ErrVaultNotFound
	}
	rec, err := scanVaultRow(rows)
	if err != nil {
		return nil, err
	}
	return rec, rows.Err()
}

// CreateVault creates a single vault for userID if one does not already exist.
func (s *VaultStore) CreateVault(ctx context.Context, rec *VaultRecord) (*VaultRecord, error) {
	existing, err := s.GetVaultByUser(ctx, rec.UserID)
	if err == nil && existing != nil {
		return nil, ErrVaultAlreadyExists
	}
	if err != nil && !errors.Is(err, ErrVaultNotFound) {
		return nil, err
	}

	now := time.Now().UnixMilli()
	if rec.ID == "" {
		id, err := newVaultID()
		if err != nil {
			return nil, err
		}
		rec.ID = id
	}
	if rec.Name == "" {
		rec.Name = "Personal Vault"
	}
	if rec.AutoLockMinutes <= 0 {
		rec.AutoLockMinutes = 15
	}
	if rec.CreatedAt <= 0 {
		rec.CreatedAt = now
	}
	if rec.UpdatedAt <= 0 {
		rec.UpdatedAt = now
	}

	q := s.bindQuery(`INSERT INTO zk_vaults
		(id, user_id, name, kdf_algo, kdf_iterations, kdf_salt, wrapped_key_password, wrapped_key_recovery, key_verifier, auto_lock_minutes, created_at, updated_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`)
	if _, err := s.client.ExecContext(ctx, q,
		rec.ID, rec.UserID, rec.Name, rec.KDFAlgo, rec.KDFIterations, rec.KDFSalt,
		rec.WrappedKeyPassword, rec.WrappedKeyRecovery, rec.KeyVerifier, rec.AutoLockMinutes,
		rec.CreatedAt, rec.UpdatedAt,
	); err != nil {
		if cur, readErr := s.GetVaultByUser(ctx, rec.UserID); readErr == nil && cur != nil {
			return nil, ErrVaultAlreadyExists
		}
		return nil, err
	}
	return rec, nil
}

// UpdateVaultKeys updates the user's wrapped keys, KDF settings, auto-lock timeout, or name.
func (s *VaultStore) UpdateVaultKeys(ctx context.Context, userID int, rec *VaultRecord) (*VaultRecord, error) {
	rec.UpdatedAt = time.Now().UnixMilli()
	q := s.bindQuery(`UPDATE zk_vaults
		SET name = ?, kdf_algo = ?, kdf_iterations = ?, kdf_salt = ?, wrapped_key_password = ?, wrapped_key_recovery = ?, key_verifier = ?, auto_lock_minutes = ?, updated_at = ?
		WHERE id = ? AND user_id = ?`)
	res, err := s.client.ExecContext(ctx, q,
		rec.Name, rec.KDFAlgo, rec.KDFIterations, rec.KDFSalt,
		rec.WrappedKeyPassword, rec.WrappedKeyRecovery, rec.KeyVerifier, rec.AutoLockMinutes, rec.UpdatedAt,
		rec.ID, userID,
	)
	if err != nil {
		return nil, err
	}
	if affected, aErr := res.RowsAffected(); aErr == nil && affected == 0 {
		return nil, ErrVaultNotFound
	}
	return s.GetVaultByUser(ctx, userID)
}

// DeleteVault removes the user's vault and all item rows atomically, returning storage keys to delete from disk.
func (s *VaultStore) DeleteVault(ctx context.Context, userID int, vaultID string) ([]string, error) {
	tx, err := s.client.Tx(ctx)
	if err != nil {
		return nil, err
	}
	txStore := NewVaultStore(tx.Client())

	qSelect := txStore.bindQuery(`SELECT storage_key FROM zk_vault_items WHERE vault_id = ? AND user_id = ? AND is_folder = 0 AND storage_key <> ''`)
	rows, err := tx.Client().QueryContext(ctx, qSelect, vaultID, userID)
	if err != nil {
		_ = tx.Rollback()
		return nil, err
	}
	storageKeys := make([]string, 0)
	for rows.Next() {
		var key string
		if err := rows.Scan(&key); err != nil {
			_ = rows.Close()
			_ = tx.Rollback()
			return nil, err
		}
		if key != "" {
			storageKeys = append(storageKeys, key)
		}
	}
	if err := rows.Err(); err != nil {
		_ = rows.Close()
		_ = tx.Rollback()
		return nil, err
	}
	_ = rows.Close()

	qDelItems := txStore.bindQuery(`DELETE FROM zk_vault_items WHERE vault_id = ? AND user_id = ?`)
	if _, err := tx.Client().ExecContext(ctx, qDelItems, vaultID, userID); err != nil {
		_ = tx.Rollback()
		return nil, err
	}

	qDelVault := txStore.bindQuery(`DELETE FROM zk_vaults WHERE id = ? AND user_id = ?`)
	res, err := tx.Client().ExecContext(ctx, qDelVault, vaultID, userID)
	if err != nil {
		_ = tx.Rollback()
		return nil, err
	}
	affected, aErr := res.RowsAffected()
	if aErr != nil && !errors.Is(aErr, sql.ErrNoRows) {
		_ = tx.Rollback()
		return nil, aErr
	}
	if affected == 0 {
		_ = tx.Rollback()
		return nil, ErrVaultNotFound
	}

	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return storageKeys, nil
}

// ComputeVaultStats returns aggregate item/file/folder counts and ciphertext bytes for a vault.
func (s *VaultStore) ComputeVaultStats(ctx context.Context, userID int, vaultID string) (*VaultStats, error) {
	q := s.bindQuery(`SELECT
		COUNT(*),
		COALESCE(SUM(CASE WHEN is_folder = 0 THEN 1 ELSE 0 END), 0),
		COALESCE(SUM(CASE WHEN is_folder = 1 THEN 1 ELSE 0 END), 0),
		COALESCE(SUM(CASE WHEN is_folder = 0 THEN cipher_size ELSE 0 END), 0)
		FROM zk_vault_items WHERE vault_id = ? AND user_id = ?`)
	rows, err := s.client.QueryContext(ctx, q, vaultID, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	stats := &VaultStats{}
	if rows.Next() {
		if err := rows.Scan(&stats.ItemCount, &stats.FileCount, &stats.FolderCount, &stats.UsedBytes); err != nil {
			return nil, err
		}
	}
	return stats, rows.Err()
}

// GetItem fetches a single vault item owned by userID in vaultID.
func (s *VaultStore) GetItem(ctx context.Context, userID int, vaultID string, itemID string) (*VaultItemRecord, error) {
	q := s.bindQuery(`SELECT id, vault_id, user_id, parent_id, is_folder, encrypted_meta, cipher_size, storage_key, created_at, updated_at
		FROM zk_vault_items WHERE id = ? AND vault_id = ? AND user_id = ?`)
	rows, err := s.client.QueryContext(ctx, q, itemID, vaultID, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	if !rows.Next() {
		if err := rows.Err(); err != nil {
			return nil, err
		}
		return nil, ErrVaultItemNotFound
	}
	rec, err := scanVaultItemRow(rows)
	if err != nil {
		return nil, err
	}
	return rec, rows.Err()
}

// ListItems lists encrypted items directly under parentID ("" for root) in vaultID owned by userID.
func (s *VaultStore) ListItems(ctx context.Context, userID int, vaultID string, parentID string) ([]*VaultItemRecord, error) {
	if parentID != "" {
		parent, err := s.GetItem(ctx, userID, vaultID, parentID)
		if err != nil {
			if errors.Is(err, ErrVaultItemNotFound) {
				return nil, ErrVaultInvalidParent
			}
			return nil, err
		}
		if !parent.IsFolder {
			return nil, ErrVaultInvalidParent
		}
	}

	q := s.bindQuery(`SELECT id, vault_id, user_id, parent_id, is_folder, encrypted_meta, cipher_size, storage_key, created_at, updated_at
		FROM zk_vault_items WHERE vault_id = ? AND user_id = ? AND parent_id = ?
		ORDER BY is_folder DESC, created_at DESC, id ASC`)
	rows, err := s.client.QueryContext(ctx, q, vaultID, userID, parentID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	items := make([]*VaultItemRecord, 0)
	for rows.Next() {
		rec, err := scanVaultItemRow(rows)
		if err != nil {
			return nil, err
		}
		items = append(items, rec)
	}
	return items, rows.Err()
}

// CreateItem inserts a new encrypted folder or file metadata row after verifying parent_id ownership.
func (s *VaultStore) CreateItem(ctx context.Context, rec *VaultItemRecord) (*VaultItemRecord, error) {
	if rec.ParentID != "" {
		parent, err := s.GetItem(ctx, rec.UserID, rec.VaultID, rec.ParentID)
		if err != nil {
			if errors.Is(err, ErrVaultItemNotFound) {
				return nil, ErrVaultInvalidParent
			}
			return nil, err
		}
		if !parent.IsFolder {
			return nil, ErrVaultInvalidParent
		}
	}

	now := time.Now().UnixMilli()
	if rec.ID == "" {
		id, err := newVaultItemID()
		if err != nil {
			return nil, err
		}
		rec.ID = id
	}
	if rec.CreatedAt <= 0 {
		rec.CreatedAt = now
	}
	if rec.UpdatedAt <= 0 {
		rec.UpdatedAt = now
	}

	isFolderVal := 0
	if rec.IsFolder {
		isFolderVal = 1
		rec.CipherSize = 0
		rec.StorageKey = ""
	}

	q := s.bindQuery(`INSERT INTO zk_vault_items
		(id, vault_id, user_id, parent_id, is_folder, encrypted_meta, cipher_size, storage_key, created_at, updated_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`)
	if _, err := s.client.ExecContext(ctx, q,
		rec.ID, rec.VaultID, rec.UserID, rec.ParentID, isFolderVal,
		rec.EncryptedMeta, rec.CipherSize, rec.StorageKey, rec.CreatedAt, rec.UpdatedAt,
	); err != nil {
		return nil, err
	}
	return rec, nil
}

// UpdateItem updates encrypted_meta and/or moves parent_id within the same vault while preventing cycles.
func (s *VaultStore) UpdateItem(ctx context.Context, userID int, vaultID string, itemID string, encryptedMeta *string, parentID *string) (*VaultItemRecord, error) {
	existing, err := s.GetItem(ctx, userID, vaultID, itemID)
	if err != nil {
		return nil, err
	}

	if parentID != nil {
		targetParentID := strings.TrimSpace(*parentID)
		if targetParentID == "root" {
			targetParentID = ""
		}
		if targetParentID == itemID {
			return nil, ErrVaultCycleDetected
		}
		if targetParentID != "" {
			if err := s.verifyValidTargetParent(ctx, userID, vaultID, itemID, existing.IsFolder, targetParentID); err != nil {
				return nil, err
			}
		}
		existing.ParentID = targetParentID
	}

	if encryptedMeta != nil {
		existing.EncryptedMeta = *encryptedMeta
	}
	existing.UpdatedAt = time.Now().UnixMilli()

	q := s.bindQuery(`UPDATE zk_vault_items
		SET parent_id = ?, encrypted_meta = ?, updated_at = ?
		WHERE id = ? AND vault_id = ? AND user_id = ?`)
	res, err := s.client.ExecContext(ctx, q,
		existing.ParentID, existing.EncryptedMeta, existing.UpdatedAt,
		itemID, vaultID, userID,
	)
	if err != nil {
		return nil, err
	}
	if affected, aErr := res.RowsAffected(); aErr == nil && affected == 0 {
		return nil, ErrVaultItemNotFound
	}
	return existing, nil
}

func (s *VaultStore) verifyValidTargetParent(ctx context.Context, userID int, vaultID string, movingID string, movingIsFolder bool, targetParentID string) error {
	curID := targetParentID
	seen := make(map[string]struct{}, 16)
	for depth := 0; curID != ""; depth++ {
		if depth > 256 {
			return ErrVaultCycleDetected
		}
		if curID == movingID {
			return ErrVaultCycleDetected
		}
		if _, dup := seen[curID]; dup {
			return ErrVaultCycleDetected
		}
		seen[curID] = struct{}{}

		node, err := s.GetItem(ctx, userID, vaultID, curID)
		if err != nil {
			if errors.Is(err, ErrVaultItemNotFound) {
				return ErrVaultInvalidParent
			}
			return err
		}
		if !node.IsFolder {
			return ErrVaultInvalidParent
		}
		if !movingIsFolder {
			// A file only needs its immediate target parent verified as an owned folder.
			return nil
		}
		curID = node.ParentID
	}
	return nil
}

// DeleteItemRecursive removes itemID (and all descendants if it is a folder) inside a DB transaction,
// returning deleted item count, storage keys requiring physical cleanup, and total freed ciphertext bytes.
func (s *VaultStore) DeleteItemRecursive(ctx context.Context, userID int, vaultID string, itemID string) (int, []string, int64, error) {
	tx, err := s.client.Tx(ctx)
	if err != nil {
		return 0, nil, 0, err
	}
	txStore := NewVaultStore(tx.Client())

	root, err := txStore.GetItem(ctx, userID, vaultID, itemID)
	if err != nil {
		_ = tx.Rollback()
		return 0, nil, 0, err
	}

	toDelete := make([]string, 0, 16)
	storageKeys := make([]string, 0, 16)
	var freedBytes int64
	visited := make(map[string]struct{}, 16)

	queue := []*VaultItemRecord{root}
	for len(queue) > 0 {
		cur := queue[0]
		queue = queue[1:]
		if _, ok := visited[cur.ID]; ok {
			continue
		}
		visited[cur.ID] = struct{}{}
		toDelete = append(toDelete, cur.ID)
		if !cur.IsFolder {
			freedBytes += cur.CipherSize
			if cur.StorageKey != "" {
				storageKeys = append(storageKeys, cur.StorageKey)
			}
			continue
		}

		children, cErr := txStore.listDirectChildrenForDelete(ctx, userID, vaultID, cur.ID)
		if cErr != nil {
			_ = tx.Rollback()
			return 0, nil, 0, cErr
		}
		queue = append(queue, children...)
	}

	const batchSize = 200
	for start := 0; start < len(toDelete); start += batchSize {
		end := start + batchSize
		if end > len(toDelete) {
			end = len(toDelete)
		}
		batch := toDelete[start:end]
		placeholders := make([]string, len(batch))
		args := make([]any, 0, len(batch)+2)
		args = append(args, vaultID, userID)
		for i, id := range batch {
			placeholders[i] = "?"
			args = append(args, id)
		}
		q := txStore.bindQuery(`DELETE FROM zk_vault_items WHERE vault_id = ? AND user_id = ? AND id IN (` + strings.Join(placeholders, ",") + `)`)
		if _, err := tx.Client().ExecContext(ctx, q, args...); err != nil {
			_ = tx.Rollback()
			return 0, nil, 0, err
		}
	}

	if err := tx.Commit(); err != nil {
		return 0, nil, 0, err
	}
	return len(toDelete), storageKeys, freedBytes, nil
}

func (s *VaultStore) listDirectChildrenForDelete(ctx context.Context, userID int, vaultID string, parentID string) ([]*VaultItemRecord, error) {
	q := s.bindQuery(`SELECT id, vault_id, user_id, parent_id, is_folder, encrypted_meta, cipher_size, storage_key, created_at, updated_at
		FROM zk_vault_items WHERE vault_id = ? AND user_id = ? AND parent_id = ?`)
	rows, err := s.client.QueryContext(ctx, q, vaultID, userID, parentID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	children := make([]*VaultItemRecord, 0)
	for rows.Next() {
		rec, err := scanVaultItemRow(rows)
		if err != nil {
			return nil, err
		}
		children = append(children, rec)
	}
	return children, rows.Err()
}

func scanVaultRow(rows *sql.Rows) (*VaultRecord, error) {
	var rec VaultRecord
	if err := rows.Scan(
		&rec.ID, &rec.UserID, &rec.Name,
		&rec.KDFAlgo, &rec.KDFIterations, &rec.KDFSalt,
		&rec.WrappedKeyPassword, &rec.WrappedKeyRecovery, &rec.KeyVerifier,
		&rec.AutoLockMinutes, &rec.CreatedAt, &rec.UpdatedAt,
	); err != nil {
		return nil, err
	}
	return &rec, nil
}

func scanVaultItemRow(rows *sql.Rows) (*VaultItemRecord, error) {
	var (
		rec         VaultItemRecord
		isFolderInt int
	)
	if err := rows.Scan(
		&rec.ID, &rec.VaultID, &rec.UserID, &rec.ParentID, &isFolderInt,
		&rec.EncryptedMeta, &rec.CipherSize, &rec.StorageKey,
		&rec.CreatedAt, &rec.UpdatedAt,
	); err != nil {
		return nil, err
	}
	rec.IsFolder = isFolderInt != 0
	return &rec, nil
}

func newVaultID() (string, error) {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", err
	}
	return hex.EncodeToString(b[:]), nil
}

func newVaultItemID() (string, error) {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", err
	}
	return hex.EncodeToString(b[:]), nil
}
