package schema

import (
	"entgo.io/ent"
	"entgo.io/ent/dialect"
	"entgo.io/ent/dialect/entsql"
	"entgo.io/ent/schema"
	"entgo.io/ent/schema/field"
	"entgo.io/ent/schema/index"
	"github.com/cloudreve/Cloudreve/v4/inventory/types"
)

// StorageScrubRun records dry-run and repair executions for local storage consistency checks.
type StorageScrubRun struct {
	ent.Schema
}

// Annotations pins the SQL table name to storage_scrub_runs.
func (StorageScrubRun) Annotations() []schema.Annotation {
	return []schema.Annotation{
		entsql.Annotation{Table: "storage_scrub_runs"},
	}
}

// Fields of the StorageScrubRun.
func (StorageScrubRun) Fields() []ent.Field {
	return []ent.Field{
		field.Int("policy_id").
			Optional().
			Nillable(),
		field.Enum("mode").
			Values("dry_run", "repair"),
		field.Enum("status").
			Values("running", "completed", "failed"),
		field.Int("triggered_by").
			Optional().
			Nillable(),
		field.Int64("scanned_entities").
			Default(0),
		field.Int64("scanned_files_on_disk").
			Default(0),
		field.Int64("missing_physical_count").
			Default(0),
		field.Int64("orphan_file_count").
			Default(0),
		field.Int64("orphan_bytes").
			Default(0),
		field.Int64("refcount_drift_count").
			Default(0),
		field.Int64("repaired_count").
			Default(0),
		field.JSON("summary", &types.StorageScrubSummary{}).
			Optional(),
		field.Time("started_at").
			SchemaType(map[string]string{
				dialect.MySQL: "datetime",
			}),
		field.Time("finished_at").
			Optional().
			Nillable().
			SchemaType(map[string]string{
				dialect.MySQL: "datetime",
			}),
	}
}

// Indexes of the StorageScrubRun.
func (StorageScrubRun) Indexes() []ent.Index {
	return []ent.Index{
		index.Fields("created_at"),
		index.Fields("policy_id", "created_at"),
	}
}

// Mixin of the StorageScrubRun.
func (StorageScrubRun) Mixin() []ent.Mixin {
	return []ent.Mixin{
		CommonMixin{},
	}
}
