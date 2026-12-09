package schema

import (
	"entgo.io/ent"
	"entgo.io/ent/dialect"
	"entgo.io/ent/dialect/entsql"
	"entgo.io/ent/schema"
	"entgo.io/ent/schema/field"
	"entgo.io/ent/schema/index"
)

// FileSearchIndex stores extracted full-text search payloads per active file.
type FileSearchIndex struct {
	ent.Schema
}

// Annotations pins the SQL table name to file_search_indexes.
func (FileSearchIndex) Annotations() []schema.Annotation {
	return []schema.Annotation{
		entsql.Annotation{Table: "file_search_indexes"},
	}
}

// Fields of the FileSearchIndex.
func (FileSearchIndex) Fields() []ent.Field {
	return []ent.Field{
		field.Int("file_id").
			Unique(),
		field.Int("owner_id"),
		field.String("file_name").
			MaxLen(255),
		field.Text("content_text").
			Optional().
			SchemaType(map[string]string{
				dialect.MySQL: "longtext",
			}),
		field.String("content_sha256").
			MaxLen(64).
			Optional(),
		field.String("extractor").
			MaxLen(32).
			Optional(),
		field.Time("indexed_at").
			SchemaType(map[string]string{
				dialect.MySQL: "datetime",
			}),
	}
}

// Edges of the FileSearchIndex.
func (FileSearchIndex) Edges() []ent.Edge {
	return nil
}

// Indexes of the FileSearchIndex.
func (FileSearchIndex) Indexes() []ent.Index {
	return []ent.Index{
		index.Fields("owner_id", "indexed_at"),
	}
}

// Mixin of the FileSearchIndex.
func (FileSearchIndex) Mixin() []ent.Mixin {
	return []ent.Mixin{
		CommonMixin{},
	}
}
