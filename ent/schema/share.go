package schema

import (
	"entgo.io/ent"
	"entgo.io/ent/dialect"
	"entgo.io/ent/schema/edge"
	"entgo.io/ent/schema/field"
	"entgo.io/ent/schema/index"
	"github.com/wzf2000/pagenest-drive/inventory/types"
)

// Share holds the schema definition for the Share entity.
type Share struct {
	ent.Schema
}

// Fields of the Share.
func (Share) Fields() []ent.Field {
	return []ent.Field{
		field.String("password").
			Optional(),
		field.Int("views").
			Default(0),
		field.Int("downloads").
			Default(0),
		field.Time("expires").
			Nillable().
			Optional().
			SchemaType(map[string]string{
				dialect.MySQL: "datetime",
			}),
		field.Int("remain_downloads").
			Nillable().
			Optional(),
		field.JSON("props", &types.ShareProps{}).Optional(),
		field.Int("user_shares").
			Optional(),
	}
}

// Edges of the Share.
func (Share) Edges() []ent.Edge {
	return []ent.Edge{
		edge.From("user", User.Type).
			Ref("shares").
			Field("user_shares").
			Unique(),
		edge.From("file", File.Type).
			Ref("shares").Unique(),
		edge.To("access_logs", ShareAccessLog.Type),
	}
}

func (Share) Mixin() []ent.Mixin {
	return []ent.Mixin{
		CommonMixin{},
	}
}

// Indexes of the Share.
func (Share) Indexes() []ent.Index {
	return []ent.Index{
		index.Fields("user_shares", "created_at"),
		index.Fields("expires"),
	}
}
