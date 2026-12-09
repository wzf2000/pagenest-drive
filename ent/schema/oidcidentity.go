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

// OIDCIdentity links an external OIDC/OAuth2 subject to a PageNest user.
type OIDCIdentity struct {
	ent.Schema
}

// Annotations pins the SQL table name to oidc_identities.
func (OIDCIdentity) Annotations() []schema.Annotation {
	return []schema.Annotation{
		entsql.Annotation{Table: "oidc_identities"},
	}
}

// Fields of the OIDCIdentity.
func (OIDCIdentity) Fields() []ent.Field {
	return []ent.Field{
		field.Int("provider_id"),
		field.Int("user_id"),
		field.String("subject").
			MaxLen(255),
		field.String("email").
			MaxLen(255).
			Optional(),
		field.String("display_name").
			MaxLen(255).
			Optional(),
		field.JSON("raw_groups", []string{}).
			Optional(),
		field.Time("last_login_at").
			Optional().
			Nillable().
			SchemaType(map[string]string{
				dialect.MySQL: "datetime",
			}),
	}
}

// Edges of the OIDCIdentity.
func (OIDCIdentity) Edges() []ent.Edge {
	return []ent.Edge{
		edge.From("provider", OIDCProvider.Type).
			Ref("identities").
			Field("provider_id").
			Unique().
			Required(),
		edge.From("user", User.Type).
			Ref("oidc_identities").
			Field("user_id").
			Unique().
			Required(),
	}
}

// Indexes of the OIDCIdentity.
func (OIDCIdentity) Indexes() []ent.Index {
	return []ent.Index{
		index.Fields("provider_id", "subject").Unique(),
		index.Fields("user_id"),
	}
}

// Mixin of the OIDCIdentity.
func (OIDCIdentity) Mixin() []ent.Mixin {
	return []ent.Mixin{
		CommonMixin{},
	}
}
