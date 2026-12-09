package schema

import (
	"entgo.io/ent"
	"entgo.io/ent/dialect/entsql"
	"entgo.io/ent/schema"
	"entgo.io/ent/schema/edge"
	"entgo.io/ent/schema/field"
	"entgo.io/ent/schema/index"
)

// OIDCProvider configures an OIDC or OAuth2 external identity provider.
type OIDCProvider struct {
	ent.Schema
}

// Annotations pins the SQL table name to oidc_providers.
func (OIDCProvider) Annotations() []schema.Annotation {
	return []schema.Annotation{
		entsql.Annotation{Table: "oidc_providers"},
	}
}

// Fields of the OIDCProvider.
func (OIDCProvider) Fields() []ent.Field {
	return []ent.Field{
		field.String("slug").
			MaxLen(64).
			Unique(),
		field.String("name").
			MaxLen(128),
		field.Enum("provider_type").
			Values("oidc", "github", "authentik", "authelia", "keycloak"),
		field.Bool("enabled").
			Default(true),
		field.String("issuer_url").
			MaxLen(512).
			Optional(),
		field.String("auth_url").
			MaxLen(512).
			Optional(),
		field.String("token_url").
			MaxLen(512).
			Optional(),
		field.String("userinfo_url").
			MaxLen(512).
			Optional(),
		field.String("jwks_url").
			MaxLen(512).
			Optional(),
		field.String("client_id").
			MaxLen(255),
		field.String("client_secret").
			MaxLen(512).
			Sensitive(),
		field.String("scopes").
			MaxLen(512).
			Default("openid profile email"),
		field.Bool("auto_register").
			Default(true),
		field.Bool("allow_link_by_email").
			Default(false),
		field.Int("default_group_id").
			Optional().
			Nillable(),
		field.String("group_claim").
			MaxLen(128).
			Default("groups"),
		field.JSON("group_mapping", map[string]int{}).
			Optional(),
		field.String("icon").
			MaxLen(64).
			Optional(),
		field.Int("sort_order").
			Default(0),
	}
}

// Edges of the OIDCProvider.
func (OIDCProvider) Edges() []ent.Edge {
	return []ent.Edge{
		edge.To("identities", OIDCIdentity.Type),
	}
}

// Indexes of the OIDCProvider.
func (OIDCProvider) Indexes() []ent.Index {
	return []ent.Index{
		index.Fields("enabled", "sort_order"),
	}
}

// Mixin of the OIDCProvider.
func (OIDCProvider) Mixin() []ent.Mixin {
	return []ent.Mixin{
		CommonMixin{},
	}
}
