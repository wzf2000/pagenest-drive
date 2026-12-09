package schema

import (
	"entgo.io/ent"
	"entgo.io/ent/dialect"
	"entgo.io/ent/schema/edge"
	"entgo.io/ent/schema/field"
	"entgo.io/ent/schema/index"
)

// Webhook defines an outbound event hook endpoint configured by admins.
type Webhook struct {
	ent.Schema
}

// Fields of the Webhook.
func (Webhook) Fields() []ent.Field {
	return []ent.Field{
		field.String("name").
			MaxLen(128),
		field.String("url").
			MaxLen(2048),
		field.String("secret").
			MaxLen(256).
			Sensitive(),
		field.JSON("events", []string{}).
			Optional(),
		field.Bool("enabled").
			Default(true),
		field.Int("max_retries").
			Default(3),
		field.Int("last_status_code").
			Optional().
			Nillable(),
		field.Text("last_error").
			Optional(),
		field.Time("last_delivered_at").
			Optional().
			Nillable().
			SchemaType(map[string]string{
				dialect.MySQL: "datetime",
			}),
	}
}

// Edges of the Webhook.
func (Webhook) Edges() []ent.Edge {
	return []ent.Edge{
		edge.To("deliveries", WebhookDelivery.Type),
	}
}

// Indexes of the Webhook.
func (Webhook) Indexes() []ent.Index {
	return []ent.Index{
		index.Fields("enabled"),
	}
}

// Mixin of the Webhook.
func (Webhook) Mixin() []ent.Mixin {
	return []ent.Mixin{
		CommonMixin{},
	}
}
