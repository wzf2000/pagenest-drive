package inventory

import (
	"context"
	"fmt"

	"github.com/cloudreve/Cloudreve/v4/ent"
	"github.com/cloudreve/Cloudreve/v4/ent/setting"
	"github.com/cloudreve/Cloudreve/v4/pkg/logging"
)

const (
	// SchemaRevisionSettingName stores the application's additive schema revision
	// without colliding with stock `db_version_*` validation keys.
	SchemaRevisionSettingName = "app_schema_revision"
	// CurrentSchemaRevision tracks the Milestone 2A additive indexes & columns.
	CurrentSchemaRevision = "milestone-2a"
)

// EnsureAdditiveSchemaRevision applies idempotent additive schema updates on
// an already-validated existing database when app_schema_revision is behind.
func EnsureAdditiveSchemaRevision(ctx context.Context, l logging.Logger, client *ent.Client) error {
	upgradeNeeded, err := needsSchemaRevisionUpgrade(ctx, client)
	if err != nil {
		return fmt.Errorf("inspect database schema revision: %w", err)
	}
	if !upgradeNeeded {
		return nil
	}
	return applyAdditiveSchemaRevision(l, client, ctx)
}

func needsSchemaRevisionUpgrade(ctx context.Context, client *ent.Client) (bool, error) {
	s, err := client.Setting.Query().
		Where(setting.Name(SchemaRevisionSettingName)).
		Only(ctx)
	if err != nil {
		if ent.IsNotFound(err) {
			return true, nil
		}
		return false, err
	}
	return s.Value != CurrentSchemaRevision, nil
}

func applyAdditiveSchemaRevision(l logging.Logger, client *ent.Client, ctx context.Context) error {
	if err := client.Schema.Create(ctx); err != nil {
		return fmt.Errorf("apply additive schema updates: %w", err)
	}
	if err := recordSchemaRevision(ctx, client); err != nil {
		return fmt.Errorf("record schema revision: %w", err)
	}
	l.Info("Applied additive database schema revision %q.", CurrentSchemaRevision)
	return nil
}

func recordSchemaRevision(ctx context.Context, client *ent.Client) error {
	existing, err := client.Setting.Query().
		Where(setting.Name(SchemaRevisionSettingName)).
		Only(ctx)
	if err != nil {
		if ent.IsNotFound(err) {
			return client.Setting.Create().
				SetName(SchemaRevisionSettingName).
				SetValue(CurrentSchemaRevision).
				Exec(ctx)
		}
		return err
	}
	if existing.Value == CurrentSchemaRevision {
		return nil
	}
	return client.Setting.UpdateOneID(existing.ID).
		SetValue(CurrentSchemaRevision).
		Exec(ctx)
}
