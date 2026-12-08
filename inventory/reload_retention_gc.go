package inventory

import (
	"context"
	"errors"
	"fmt"

	"entgo.io/ent/dialect"
	"entgo.io/ent/dialect/sql"
	"github.com/cloudreve/Cloudreve/v4/ent/entity"
	"github.com/cloudreve/Cloudreve/v4/ent/predicate"
	"github.com/cloudreve/Cloudreve/v4/internal/reloadretention"
	"github.com/cloudreve/Cloudreve/v4/pkg/conf"
	"github.com/go-sql-driver/mysql"
)

const (
	reloadRetentionOwnerTable   = "upload_reload_retention_v1"
	reloadRetentionCleanupTable = "upload_reload_cleanup_v1"
)

// ErrReloadRetainedEntity tells a generic administrator operation it cannot
// claim this object. Dropping a logical file reference and physical retirement
// of a retained entity are deliberately separate operations.
var ErrReloadRetainedEntity = errors.New("entity is owned by the negotiated upload lifecycle")

var errReloadRetentionCatalog = errors.New("upload lifecycle catalog is not safely recognizable")

type reloadEntityGCGuard struct{ installed bool }

// This check is used only by entity GC/admin destruction, never by a chunk,
// ordinary upload or download. Check the live catalog on the same bound client
// instead of using the HTTP opt-in or caching an absent table for the process.
// DDL is an exclusive maintenance operation; MySQL/MariaDB connections must not
// be allowed to use temporary tables that shadow either lifecycle name.
func (f *fileClient) reloadEntityGCGuard(ctx context.Context) (reloadEntityGCGuard, error) {
	var query, baseType string
	var args []any
	switch f.dbType {
	case "", conf.SQLiteDB, conf.SQLite3DB:
		query = `SELECT name,type,'main' FROM main.sqlite_schema
			WHERE name COLLATE NOCASE IN (?,?)
			UNION ALL SELECT name,type,'temp' FROM temp.sqlite_schema WHERE name COLLATE NOCASE IN (?,?)`
		baseType = "table"
		args = []any{reloadRetentionOwnerTable, reloadRetentionCleanupTable, reloadRetentionOwnerTable, reloadRetentionCleanupTable}
	case conf.MySqlDB, conf.MariaDB:
		query = `SELECT TABLE_NAME,TABLE_TYPE,'main' FROM information_schema.TABLES
			WHERE TABLE_SCHEMA=DATABASE() AND LOWER(TABLE_NAME) IN (?,?)`
		baseType = "BASE TABLE"
		args = []any{reloadRetentionOwnerTable, reloadRetentionCleanupTable}
	default:
		// The lifecycle cannot be installed on the other stock backends.
		return reloadEntityGCGuard{}, nil
	}
	rows, err := f.client.QueryContext(ctx, query, args...)
	if err != nil {
		return reloadEntityGCGuard{}, fmt.Errorf("inspect upload lifecycle catalog: %w", err)
	}
	defer rows.Close()
	var owner, cleanup bool
	for rows.Next() {
		var name, kind, database string
		if err := rows.Scan(&name, &kind, &database); err != nil {
			return reloadEntityGCGuard{}, fmt.Errorf("decode upload lifecycle catalog: %w", err)
		}
		if kind != baseType || database != "main" {
			return reloadEntityGCGuard{}, errReloadRetentionCatalog
		}
		switch name {
		case reloadRetentionOwnerTable:
			if owner {
				return reloadEntityGCGuard{}, errReloadRetentionCatalog
			}
			owner = true
		case reloadRetentionCleanupTable:
			if cleanup {
				return reloadEntityGCGuard{}, errReloadRetentionCatalog
			}
			cleanup = true
		default:
			return reloadEntityGCGuard{}, errReloadRetentionCatalog
		}
	}
	if err := rows.Err(); err != nil {
		return reloadEntityGCGuard{}, fmt.Errorf("complete upload lifecycle catalog: %w", err)
	}
	if err := rows.Close(); err != nil {
		return reloadEntityGCGuard{}, fmt.Errorf("close upload lifecycle catalog: %w", err)
	}
	if cleanup && !owner {
		return reloadEntityGCGuard{}, errReloadRetentionCatalog
	}
	if !owner && baseType == "BASE TABLE" {
		// MariaDB's information_schema is privilege-filtered; an empty result
		// is not proof of a missing table. A real query must report the exact
		// missing-table error. A SELECT denial never enables stock deletion.
		for _, table := range []string{reloadRetentionOwnerTable, reloadRetentionCleanupTable} {
			probe, err := f.client.QueryContext(ctx, "SELECT entity_id FROM "+table+" WHERE 1=0")
			if err == nil {
				_ = probe.Close()
				return reloadEntityGCGuard{}, errReloadRetentionCatalog
			}
			var missing *mysql.MySQLError
			if !errors.As(err, &missing) || missing.Number != 1146 {
				return reloadEntityGCGuard{}, fmt.Errorf("cannot prove old upload lifecycle catalog is absent: %w", err)
			}
		}
	}
	return reloadEntityGCGuard{installed: owner}, nil
}

func (g reloadEntityGCGuard) where(base ...predicate.Entity) []predicate.Entity {
	if !g.installed {
		return base
	}
	return append(base, func(s *sql.Selector) {
		owners := sql.Table(reloadRetentionOwnerTable).As("ext_reload_gc_owner")
		if s.Dialect() == dialect.SQLite {
			// Even a different pooled connection's temp catalog is not a
			// valid source of authority for the actual SELECT/UPDATE/DELETE.
			owners.Schema("main")
		}
		s.Where(sql.NotExists(sql.Select(owners.C("entity_id")).From(owners).
			Where(sql.ColumnsEQ(owners.C("entity_id"), s.C(entity.FieldID)))))
	})
}

// Preflight the full explicit selection before the stock administrator claim
// loop, so a mixed request is refused rather than reported as a partial success.
// This read is not authority: the real claim/update/delete predicates still
// exclude every immutable companion row, including committed entities.
func (g reloadEntityGCGuard) rejectRetainedAdminSelection(ctx context.Context, f *fileClient, ids []int) error {
	if !g.installed {
		return nil
	}
	batch := make([]int64, 0, reloadretention.MaxReservationBatch)
	seen := make(map[int]struct{})
	check := func() error {
		if len(batch) == 0 {
			return nil
		}
		rows, err := reloadretention.FindReservedEntities(ctx, f.client, batch)
		if err != nil {
			return fmt.Errorf("check upload lifecycle entity ownership: %w", err)
		}
		if len(rows) != 0 {
			return ErrReloadRetainedEntity
		}
		batch = batch[:0]
		return nil
	}
	for _, id := range ids {
		if id <= 0 {
			continue // Preserve the stock treatment of nonexistent IDs.
		}
		if _, exists := seen[id]; exists {
			continue
		}
		seen[id] = struct{}{}
		batch = append(batch, int64(id))
		if len(batch) == reloadretention.MaxReservationBatch {
			if err := check(); err != nil {
				return err
			}
		}
	}
	return check()
}
