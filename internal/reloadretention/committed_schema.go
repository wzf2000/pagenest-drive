package reloadretention

import (
	"context"
	"fmt"
	"strings"
)

const (
	committedPendingIndex = committedOrphanTable + "_pending"
	committedEntityIndex  = committedOrphanTable + "_entity"
	committedLocatorIndex = committedOrphanTable + "_locator"
	committedColumns      = fieldsSQL + `,
	epoch_key VARCHAR(64) NOT NULL,
	next_index BIGINT NOT NULL,
	orphaned_unix BIGINT NOT NULL,
	physical_identity_key VARCHAR(64) NOT NULL,
	expected_bytes BIGINT NOT NULL,
	done_unix BIGINT NULL DEFAULT NULL
`
)

// CommittedOrphanDDL does not create or change the original v1 journal,
// immutable reservations, or the expired-ready/canceled outbox.
func CommittedOrphanDDL(dialect Dialect) ([]string, error) {
	create := "CREATE TABLE IF NOT EXISTS " + committedOrphanTable
	const pendingFields = " (done_unix, orphaned_unix, session_key)"
	switch dialect {
	case SQLite:
		return []string{
			create + committedColumns + ", UNIQUE (entity_id), UNIQUE (locator_key))",
			"CREATE INDEX IF NOT EXISTS " + committedPendingIndex + " ON " + committedOrphanTable + pendingFields,
		}, nil
	case MariaDB:
		return []string{create + strings.ReplaceAll(committedColumns, "VARCHAR(", "VARBINARY(") +
			", UNIQUE KEY " + committedEntityIndex + " (entity_id), UNIQUE KEY " + committedLocatorIndex + " (locator_key), KEY " +
			committedPendingIndex + pendingFields + ") ENGINE=InnoDB"}, nil
	default:
		return nil, ErrDialect
	}
}

// VerifyCommittedOrphanSchema is a structural, read-only check, subject to
// the same exclusive ownership and connection constraints as VerifySchema.
func VerifyCommittedOrphanSchema(ctx context.Context, db Queryer, dialect Dialect) error {
	ddl, err := CommittedOrphanDDL(dialect)
	if err != nil {
		return err
	}
	c, err := inspectCommittedOrphan(ctx, db, dialect, ddl)
	if err != nil {
		return err
	}
	if !c.table || !c.due {
		return ErrSchemaMissing
	}
	return nil
}

// ProvisionCommittedOrphanSchema is explicit, additive migration only. It
// never repairs an incompatible existing table and is not a request fallback.
func ProvisionCommittedOrphanSchema(ctx context.Context, db Database, dialect Dialect) error {
	ddl, err := CommittedOrphanDDL(dialect)
	if err != nil {
		return err
	}
	c, err := inspectCommittedOrphan(ctx, db, dialect, ddl)
	if err != nil {
		return err
	}
	if c.table && c.due {
		return nil
	}
	if !c.table {
		if _, err := db.ExecContext(ctx, ddl[0]); err != nil {
			return fmt.Errorf("create committed orphan table: %w", err)
		}
	}
	if dialect == SQLite && !c.due {
		if _, err := db.ExecContext(ctx, ddl[1]); err != nil {
			return fmt.Errorf("create committed orphan pending index: %w", err)
		}
	}
	return VerifyCommittedOrphanSchema(ctx, db, dialect)
}

func inspectCommittedOrphan(ctx context.Context, db Queryer, dialect Dialect, ddl []string) (catalog, error) {
	if ctx == nil || nilCapability(db) {
		return catalog{}, ErrCapability
	}
	if err := ctx.Err(); err != nil {
		return catalog{}, err
	}
	if dialect == SQLite {
		return inspectSQLiteNamed(ctx, db, ddl, committedOrphanTable, committedPendingIndex)
	}
	return inspectMariaNamed(ctx, db, committedOrphanTable, committedOrphanFields+",done_unix", map[indexPart]bool{
		{"PRIMARY", "session_key", 0, 1}:               true,
		{committedEntityIndex, "entity_id", 0, 1}:      true,
		{committedLocatorIndex, "locator_key", 0, 1}:   true,
		{committedPendingIndex, "done_unix", 1, 1}:     true,
		{committedPendingIndex, "orphaned_unix", 1, 2}: true,
		{committedPendingIndex, "session_key", 1, 3}:   true,
	})
}
