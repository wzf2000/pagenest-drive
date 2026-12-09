package schema

import (
	"entgo.io/ent"
	"entgo.io/ent/dialect"
	"entgo.io/ent/schema/edge"
	"entgo.io/ent/schema/field"
	"entgo.io/ent/schema/index"
)

// WebhookDelivery records a webhook delivery attempt history entry.
type WebhookDelivery struct {
	ent.Schema
}

// Fields of the WebhookDelivery.
func (WebhookDelivery) Fields() []ent.Field {
	return []ent.Field{
		field.Int("webhook_id"),
		field.String("delivery_id").
			MaxLen(64),
		field.String("event").
			MaxLen(64),
		field.Text("payload"),
		field.Enum("status").
			Values("pending", "success", "failed").
			Default("pending"),
		field.Int("attempt_count").
			Default(0),
		field.Int("http_status").
			Optional().
			Nillable(),
		field.Text("response_body").
			Optional(),
		field.Text("error_message").
			Optional(),
		field.Int64("duration_ms").
			Default(0),
		field.Time("delivered_at").
			Optional().
			Nillable().
			SchemaType(map[string]string{
				dialect.MySQL: "datetime",
			}),
	}
}

// Edges of the WebhookDelivery.
func (WebhookDelivery) Edges() []ent.Edge {
	return []ent.Edge{
		edge.From("webhook", Webhook.Type).
			Ref("deliveries").
			Field("webhook_id").
			Unique().
			Required(),
	}
}

// Indexes of the WebhookDelivery.
func (WebhookDelivery) Indexes() []ent.Index {
	return []ent.Index{
		index.Fields("webhook_id", "created_at"),
		index.Fields("delivery_id"),
		index.Fields("event", "status"),
	}
}

// Mixin of the WebhookDelivery.
func (WebhookDelivery) Mixin() []ent.Mixin {
	return []ent.Mixin{
		CommonMixin{},
	}
}
