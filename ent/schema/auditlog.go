package schema

import (
	"entgo.io/ent"
	"entgo.io/ent/dialect/entsql"
	"entgo.io/ent/schema"
	"entgo.io/ent/schema/field"
	"entgo.io/ent/schema/index"
)

// AuditLog records structured security and operational events.
type AuditLog struct {
	ent.Schema
}

// Annotations pins the SQL table name to audit_logs.
func (AuditLog) Annotations() []schema.Annotation {
	return []schema.Annotation{
		entsql.Annotation{Table: "audit_logs"},
	}
}

// Fields of the AuditLog.
func (AuditLog) Fields() []ent.Field {
	return []ent.Field{
		field.Int("actor_user_id").
			Optional().
			Nillable(),
		field.String("actor_email").
			MaxLen(255).
			Optional(),
		field.String("action").
			MaxLen(96),
		field.String("category").
			MaxLen(32),
		field.String("target_type").
			MaxLen(64).
			Optional(),
		field.String("target_id").
			MaxLen(128).
			Optional(),
		field.String("target_name").
			MaxLen(255).
			Optional(),
		field.Enum("outcome").
			Values("success", "denied", "error").
			Default("success"),
		field.String("ip_address").
			MaxLen(64).
			Optional(),
		field.String("user_agent").
			MaxLen(255).
			Optional(),
		field.String("correlation_id").
			MaxLen(64).
			Optional(),
		field.JSON("details", map[string]any{}).
			Optional(),
	}
}

// Indexes of the AuditLog.
func (AuditLog) Indexes() []ent.Index {
	return []ent.Index{
		index.Fields("created_at"),
		index.Fields("actor_user_id", "created_at"),
		index.Fields("category", "action", "created_at"),
		index.Fields("outcome", "created_at"),
	}
}

// Mixin of the AuditLog.
func (AuditLog) Mixin() []ent.Mixin {
	return []ent.Mixin{
		CommonMixin{},
	}
}
