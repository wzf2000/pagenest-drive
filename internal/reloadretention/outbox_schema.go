package reloadretention

import (
	"context"
	"fmt"
	"strings"
)

const (
	cleanupPendingIndex = cleanupTable + "_pending"
	cleanupEntityIndex  = cleanupTable + "_entity"
	cleanupLocatorIndex = cleanupTable + "_locator"
)

const outboxColumnsSQL = fieldsSQL + `,
	epoch_key VARCHAR(64) NOT NULL,
	next_index BIGINT NOT NULL,
	retired_unix BIGINT NOT NULL,
	physical_present BIGINT NOT NULL,
	physical_identity_key VARCHAR(64) NOT NULL,
	expected_bytes BIGINT NOT NULL,
	done_unix BIGINT NULL DEFAULT NULL
`

// OutboxDDL returns only the additive outbox DDL shared by expired-ready
// retirement and authenticated manual cancellation. A manual retirement
// time may precede upload expiry. This DDL neither creates nor modifies
// the registration or v1 fence table. Completed rows reserve their IDs.
func OutboxDDL(dialect Dialect) ([]string, error) {
	create := "CREATE TABLE IF NOT EXISTS " + cleanupTable
	const pendingFields = " (done_unix, retired_unix, session_key)"
	switch dialect {
	case SQLite:
		return []string{
			create + outboxColumnsSQL + ", UNIQUE (entity_id), UNIQUE (locator_key))",
			"CREATE INDEX IF NOT EXISTS " + cleanupPendingIndex + " ON " + cleanupTable + pendingFields,
		}, nil
	case MariaDB:
		return []string{create + strings.ReplaceAll(outboxColumnsSQL, "VARCHAR(", "VARBINARY(") +
			", UNIQUE KEY " + cleanupEntityIndex + " (entity_id), UNIQUE KEY " + cleanupLocatorIndex + " (locator_key), KEY " +
			cleanupPendingIndex + pendingFields + ") ENGINE=InnoDB"}, nil
	default:
		return nil, ErrDialect
	}
}

// VerifyOutboxSchema is a read-only startup structural check, subject to
// the same exclusive-ownership and connection assumptions as VerifySchema.
// Run both checks separately before allowing any retention work.
func VerifyOutboxSchema(ctx context.Context, db Queryer, dialect Dialect) error {
	ddl, err := OutboxDDL(dialect)
	if err != nil {
		return err
	}
	c, err := inspectOutbox(ctx, db, dialect, ddl)
	if err != nil {
		return err
	}
	if !c.table || !c.due {
		return ErrSchemaMissing
	}
	return nil
}

// ProvisionOutboxSchema must only run during explicit additive migration
// under exclusive ownership. Refuse incompatible schema without altering
// it. SQLite may finish its separate index after a partial install.
func ProvisionOutboxSchema(ctx context.Context, db Database, dialect Dialect) error {
	ddl, err := OutboxDDL(dialect)
	if err != nil {
		return err
	}
	c, err := inspectOutbox(ctx, db, dialect, ddl)
	if err != nil {
		return err
	}
	if c.table && c.due {
		return nil
	}
	if !c.table {
		if _, err := db.ExecContext(ctx, ddl[0]); err != nil {
			return fmt.Errorf("create upload retention outbox: %w", err)
		}
	}
	if dialect == SQLite && !c.due {
		if _, err := db.ExecContext(ctx, ddl[1]); err != nil {
			return fmt.Errorf("create upload retention outbox pending index: %w", err)
		}
	}
	return VerifyOutboxSchema(ctx, db, dialect)
}

func inspectOutbox(ctx context.Context, db Queryer, dialect Dialect, ddl []string) (catalog, error) {
	if ctx == nil || nilCapability(db) {
		return catalog{}, ErrCapability
	}
	var c catalog
	var err error
	if dialect == SQLite {
		c, err = inspectSQLiteNamed(ctx, db, ddl, cleanupTable, cleanupPendingIndex)
	} else {
		c, err = inspectMariaNamed(ctx, db, cleanupTable, outboxFields+",done_unix", map[indexPart]bool{
			{"PRIMARY", "session_key", 0, 1}:            true,
			{cleanupEntityIndex, "entity_id", 0, 1}:     true,
			{cleanupLocatorIndex, "locator_key", 0, 1}:  true,
			{cleanupPendingIndex, "done_unix", 1, 1}:    true,
			{cleanupPendingIndex, "retired_unix", 1, 2}: true,
			{cleanupPendingIndex, "session_key", 1, 3}:  true,
		})
	}
	if err != nil {
		return catalog{}, fmt.Errorf("inspect upload retention outbox: %w", err)
	}
	return c, nil
}
