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

// PersonalAccessToken stores fine-grained personal access tokens scoped by user, permissions, and virtual path prefix.
type PersonalAccessToken struct {
	ent.Schema
}

// Annotations pins the SQL table name to personal_access_tokens.
func (PersonalAccessToken) Annotations() []schema.Annotation {
	return []schema.Annotation{
		entsql.Annotation{Table: "personal_access_tokens"},
	}
}

// Fields of the PersonalAccessToken.
func (PersonalAccessToken) Fields() []ent.Field {
	return []ent.Field{
		field.Int("user_id"),
		field.String("name").
			MaxLen(128),
		field.String("token_prefix").
			MaxLen(24),
		field.String("token_hash").
			MaxLen(64).
			Unique().
			Sensitive(),
		field.JSON("scopes", []string{}),
		field.String("path_prefix").
			MaxLen(512).
			Default("/"),
		field.Time("expires_at").
			Optional().
			Nillable().
			SchemaType(map[string]string{
				dialect.MySQL: "datetime",
			}),
		field.Time("last_used_at").
			Optional().
			Nillable().
			SchemaType(map[string]string{
				dialect.MySQL: "datetime",
			}),
		field.String("last_used_ip").
			MaxLen(64).
			Optional(),
		field.Time("revoked_at").
			Optional().
			Nillable().
			SchemaType(map[string]string{
				dialect.MySQL: "datetime",
			}),
	}
}

// Edges of the PersonalAccessToken.
func (PersonalAccessToken) Edges() []ent.Edge {
	return []ent.Edge{
		edge.From("user", User.Type).
			Ref("personal_access_tokens").
			Field("user_id").
			Unique().
			Required(),
	}
}

// Indexes of the PersonalAccessToken.
func (PersonalAccessToken) Indexes() []ent.Index {
	return []ent.Index{
		index.Fields("user_id", "created_at"),
		index.Fields("token_prefix"),
	}
}

// Mixin of the PersonalAccessToken.
func (PersonalAccessToken) Mixin() []ent.Mixin {
	return []ent.Mixin{
		CommonMixin{},
	}
}
