package schema

import (
	"entgo.io/ent"
	"entgo.io/ent/dialect"
	"entgo.io/ent/schema/edge"
	"entgo.io/ent/schema/field"
	"entgo.io/ent/schema/index"
)

// FileRequest holds the schema definition for write-only drop links.
type FileRequest struct {
	ent.Schema
}

// Fields of the FileRequest.
func (FileRequest) Fields() []ent.Field {
	return []ent.Field{
		field.String("token").
			MaxLen(64).
			Unique(),
		field.Int("file_id"),
		field.Int("user_id"),
		field.String("title").
			MaxLen(255),
		field.Text("description").
			Optional(),
		field.String("password_hash").
			MaxLen(255).
			Optional().
			Sensitive(),
		field.Time("expires_at").
			Optional().
			Nillable().
			SchemaType(map[string]string{
				dialect.MySQL: "datetime",
			}),
		field.Int64("max_file_size").
			Default(0),
		field.Int("max_files").
			Default(0),
		field.JSON("allowed_exts", []string{}).
			Optional(),
		field.Bool("group_by_submitter").
			Default(false),
		field.Enum("status").
			Values("enabled", "closed").
			Default("enabled"),
		field.Int("submitted_count").
			Default(0),
	}
}

// Edges of the FileRequest.
func (FileRequest) Edges() []ent.Edge {
	return []ent.Edge{
		edge.From("owner", User.Type).
			Ref("file_requests").
			Field("user_id").
			Unique().
			Required(),
		edge.From("target", File.Type).
			Ref("file_requests").
			Field("file_id").
			Unique().
			Required(),
		edge.To("submissions", FileRequestSubmission.Type),
	}
}

// Indexes of the FileRequest.
func (FileRequest) Indexes() []ent.Index {
	return []ent.Index{
		index.Fields("user_id", "created_at"),
		index.Fields("file_id"),
		index.Fields("status", "expires_at"),
	}
}

// Mixin of the FileRequest.
func (FileRequest) Mixin() []ent.Mixin {
	return []ent.Mixin{
		CommonMixin{},
	}
}
