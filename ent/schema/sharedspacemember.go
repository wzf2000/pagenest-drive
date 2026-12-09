package schema

import (
	"entgo.io/ent"
	"entgo.io/ent/dialect/entsql"
	"entgo.io/ent/schema"
	"entgo.io/ent/schema/edge"
	"entgo.io/ent/schema/field"
	"entgo.io/ent/schema/index"
)

// SharedSpaceMember holds membership and role assignment for a SharedSpace.
type SharedSpaceMember struct {
	ent.Schema
}

// Annotations pins the SQL table name to shared_space_members.
func (SharedSpaceMember) Annotations() []schema.Annotation {
	return []schema.Annotation{
		entsql.Annotation{Table: "shared_space_members"},
	}
}

// Fields of the SharedSpaceMember.
func (SharedSpaceMember) Fields() []ent.Field {
	return []ent.Field{
		field.Int("space_id"),
		field.Int("user_id"),
		field.Enum("role").
			Values("viewer", "editor", "manager").
			Default("viewer"),
		field.Int("invited_by").
			Optional().
			Nillable(),
	}
}

// Edges of the SharedSpaceMember.
func (SharedSpaceMember) Edges() []ent.Edge {
	return []ent.Edge{
		edge.From("space", SharedSpace.Type).
			Ref("members").
			Field("space_id").
			Unique().
			Required(),
		edge.From("user", User.Type).
			Ref("space_memberships").
			Field("user_id").
			Unique().
			Required(),
	}
}

// Indexes of the SharedSpaceMember.
func (SharedSpaceMember) Indexes() []ent.Index {
	return []ent.Index{
		index.Fields("space_id", "user_id").
			Unique(),
		index.Fields("user_id", "role"),
		index.Fields("space_id", "role"),
	}
}

// Mixin of the SharedSpaceMember.
func (SharedSpaceMember) Mixin() []ent.Mixin {
	return []ent.Mixin{
		CommonMixin{},
	}
}
