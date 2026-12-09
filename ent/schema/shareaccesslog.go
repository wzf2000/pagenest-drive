package schema

import (
	"entgo.io/ent"
	"entgo.io/ent/dialect/entsql"
	"entgo.io/ent/schema"
	"entgo.io/ent/schema/edge"
	"entgo.io/ent/schema/field"
	"entgo.io/ent/schema/index"
)

// ShareAccessLog stores view/download/preview/burn audit entries for a Share.
type ShareAccessLog struct {
	ent.Schema
}

// Annotations pins the SQL table name to share_access_logs.
func (ShareAccessLog) Annotations() []schema.Annotation {
	return []schema.Annotation{
		entsql.Annotation{Table: "share_access_logs"},
	}
}

// Fields of the ShareAccessLog.
func (ShareAccessLog) Fields() []ent.Field {
	return []ent.Field{
		field.Int("share_id"),
		field.Enum("event_type").
			Values("view", "download", "preview", "burn"),
		field.String("visitor_ip").
			MaxLen(64).
			Optional(),
		field.String("user_agent").
			MaxLen(255).
			Optional(),
		field.Int("viewer_user_id").
			Optional().
			Nillable(),
		field.String("file_name").
			MaxLen(255).
			Optional(),
	}
}

// Edges of the ShareAccessLog.
func (ShareAccessLog) Edges() []ent.Edge {
	return []ent.Edge{
		edge.From("share", Share.Type).
			Ref("access_logs").
			Field("share_id").
			Unique().
			Required(),
	}
}

// Indexes of the ShareAccessLog.
func (ShareAccessLog) Indexes() []ent.Index {
	return []ent.Index{
		index.Fields("share_id", "created_at"),
		index.Fields("share_id", "event_type"),
	}
}

// Mixin of the ShareAccessLog.
func (ShareAccessLog) Mixin() []ent.Mixin {
	return []ent.Mixin{
		CommonMixin{},
	}
}
