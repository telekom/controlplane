// Copyright 2026 Deutsche Telekom IT GmbH
//
// SPDX-License-Identifier: Apache-2.0

package schema

import (
	"entgo.io/contrib/entgql"
	"entgo.io/ent"
	"entgo.io/ent/schema"
	"entgo.io/ent/schema/edge"
	"entgo.io/ent/schema/field"
	"entgo.io/ent/schema/index"

	schemamixin "github.com/telekom/controlplane/controlplane-api/ent/schema/mixin"
)

// ListenerDelivery holds the Spectre delivery settings of an observer application,
// projected from its SpectreApplication. It is reachable only through
// Application.listenerDelivery, so the team filter on Application and on this entity
// limits it to the observer team; the SSE URL contains the subscription ID.
type ListenerDelivery struct {
	ent.Schema
}

func (ListenerDelivery) Mixin() []ent.Mixin {
	return []ent.Mixin{
		schemamixin.PrivacyMixin{},
	}
}

func (ListenerDelivery) Fields() []ent.Field {
	skip := entgql.Skip(entgql.SkipAll)
	return []ent.Field{
		// Identify the source SpectreApplication; internal only.
		field.Text("namespace").NotEmpty().Annotations(skip),
		field.Text("name").NotEmpty().Annotations(skip),
		field.Text("environment").Optional().Nillable().Annotations(skip),
		field.Enum("delivery_type").
			NamedValues(
				"Callback", "CALLBACK",
				"ServerSentEvent", "SERVER_SENT_EVENT",
			).
			Annotations(entgql.Type("ListenerDeliveryType"), entgql.Skip(entgql.SkipWhereInput)),
		field.Text("callback_url").
			Optional().
			Nillable().
			Comment("Set when deliveryType is CALLBACK.").
			Annotations(entgql.Skip(entgql.SkipWhereInput)),
		field.Text("sse_url").
			Optional().
			Nillable().
			Comment("Set when deliveryType is SERVER_SENT_EVENT, once Spectre has provisioned it.").
			Annotations(entgql.Skip(entgql.SkipWhereInput)),
	}
}

func (ListenerDelivery) Edges() []ent.Edge {
	return []ent.Edge{
		edge.From("application", Application.Type).
			Ref("listener_delivery").
			Required().
			Unique().
			Annotations(entgql.Skip(entgql.SkipAll)),
	}
}

func (ListenerDelivery) Annotations() []schema.Annotation {
	return []schema.Annotation{
		entgql.Skip(entgql.SkipWhereInput, entgql.SkipMutationCreateInput, entgql.SkipMutationUpdateInput),
	}
}

func (ListenerDelivery) Indexes() []ent.Index {
	return []ent.Index{
		index.Fields("namespace", "name").Unique(),
	}
}
