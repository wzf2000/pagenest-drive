package schema

import (
	"entgo.io/ent"
	"entgo.io/ent/schema/edge"
	"entgo.io/ent/schema/field"
	"entgo.io/ent/schema/index"
)

// FileRequestSubmission records a single file uploaded via a FileRequest link.
type FileRequestSubmission struct {
	ent.Schema
}

// Fields of the FileRequestSubmission.
func (FileRequestSubmission) Fields() []ent.Field {
	return []ent.Field{
		field.Int("file_request_id"),
		field.Int("uploaded_file_id").
			Optional().
			Nillable(),
		field.String("file_name").
			MaxLen(255),
		field.Int64("file_size").
			Default(0),
		field.String("submitter_name").
			MaxLen(128).
			Optional(),
		field.Text("submitter_note").
			Optional(),
		field.String("submitter_ip").
			MaxLen(64).
			Optional(),
		field.String("target_subpath").
			MaxLen(255).
			Optional(),
	}
}

// Edges of the FileRequestSubmission.
func (FileRequestSubmission) Edges() []ent.Edge {
	return []ent.Edge{
		edge.From("file_request", FileRequest.Type).
			Ref("submissions").
			Field("file_request_id").
			Unique().
			Required(),
	}
}

// Indexes of the FileRequestSubmission.
func (FileRequestSubmission) Indexes() []ent.Index {
	return []ent.Index{
		index.Fields("file_request_id", "created_at"),
	}
}

// Mixin of the FileRequestSubmission.
func (FileRequestSubmission) Mixin() []ent.Mixin {
	return []ent.Mixin{
		CommonMixin{},
	}
}
