package schema

import (
	"entgo.io/ent"
	"entgo.io/ent/dialect"
	"entgo.io/ent/dialect/entsql"
	"entgo.io/ent/schema"
	"entgo.io/ent/schema/edge"
	"entgo.io/ent/schema/field"
	"entgo.io/ent/schema/index"
)

// SharedSpace holds the schema definition for team/project shared workspaces.
type SharedSpace struct {
	ent.Schema
}

// Annotations pins the SQL table name to shared_spaces.
func (SharedSpace) Annotations() []schema.Annotation {
	return []schema.Annotation{
		entsql.Annotation{Table: "shared_spaces"},
	}
}

// Fields of the SharedSpace.
func (SharedSpace) Fields() []ent.Field {
	return []ent.Field{
		field.String("name").
			MaxLen(128),
		field.String("slug").
			MaxLen(128).
			Unique(),
		field.Text("description").
			Optional().
			SchemaType(map[string]string{
				dialect.MySQL: "longtext",
			}),
		field.String("icon").
			MaxLen(64).
			Optional(),
		field.String("color").
			MaxLen(32).
			Optional(),
		field.Int("root_file_id").
			Unique(),
		field.Int("creator_id"),
		field.Int64("storage_quota").
			Default(0),
		field.Bool("archived").
			Default(false),
	}
}

// Edges of the SharedSpace.
func (SharedSpace) Edges() []ent.Edge {
	return []ent.Edge{
		edge.From("root_file", File.Type).
			Ref("shared_space").
			Field("root_file_id").
			Unique().
			Required(),
		edge.From("creator", User.Type).
			Ref("created_spaces").
			Field("creator_id").
			Unique().
			Required(),
		edge.To("members", SharedSpaceMember.Type),
	}
}

// Indexes of the SharedSpace.
func (SharedSpace) Indexes() []ent.Index {
	return []ent.Index{
		index.Fields("creator_id", "created_at"),
		index.Fields("archived", "updated_at"),
	}
}

// Mixin of the SharedSpace.
func (SharedSpace) Mixin() []ent.Mixin {
	return []ent.Mixin{
		CommonMixin{},
	}
}
