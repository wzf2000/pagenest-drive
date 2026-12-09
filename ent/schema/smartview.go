package schema

import (
	"entgo.io/ent"
	"entgo.io/ent/dialect/entsql"
	"entgo.io/ent/schema"
	"entgo.io/ent/schema/edge"
	"entgo.io/ent/schema/field"
	"entgo.io/ent/schema/index"
	"github.com/cloudreve/Cloudreve/v4/inventory/types"
)

// SmartView stores a user-defined saved dynamic filter view.
type SmartView struct {
	ent.Schema
}

// Annotations pins the SQL table name.
func (SmartView) Annotations() []schema.Annotation {
	return []schema.Annotation{
		entsql.Annotation{Table: "smart_views"},
	}
}

// Fields of the SmartView.
func (SmartView) Fields() []ent.Field {
	return []ent.Field{
		field.Int("user_id"),
		field.String("name").
			MaxLen(128),
		field.String("icon").
			MaxLen(64).
			Optional(),
		field.String("color").
			MaxLen(32).
			Optional(),
		field.Bool("pinned").
			Default(false),
		field.Int("sort_order").
			Default(0),
		field.JSON("query", &types.SmartViewQuery{}).
			Default(&types.SmartViewQuery{}),
	}
}

// Edges of the SmartView.
func (SmartView) Edges() []ent.Edge {
	return []ent.Edge{
		edge.From("owner", User.Type).
			Ref("smart_views").
			Field("user_id").
			Unique().
			Required(),
	}
}

// Indexes of the SmartView.
func (SmartView) Indexes() []ent.Index {
	return []ent.Index{
		index.Fields("user_id", "pinned", "sort_order"),
		index.Fields("user_id", "created_at"),
	}
}

// Mixin of the SmartView.
func (SmartView) Mixin() []ent.Mixin {
	return []ent.Mixin{
		CommonMixin{},
	}
}
