// Copyright 2026 Deutsche Telekom IT GmbH
//
// SPDX-License-Identifier: Apache-2.0

package schema

import (
	"entgo.io/contrib/entgql"
	"entgo.io/ent"
	"entgo.io/ent/dialect/entsql"
	"entgo.io/ent/schema"
	"entgo.io/ent/schema/edge"
	"entgo.io/ent/schema/field"
	"entgo.io/ent/schema/index"

	schemamixin "github.com/telekom/controlplane/controlplane-api/ent/schema/mixin"
	"github.com/telekom/controlplane/controlplane-api/pkg/model"
)

// Listener holds the schema definition for a Spectre listener.
type Listener struct {
	ent.Schema
}

func (Listener) Mixin() []ent.Mixin {
	return []ent.Mixin{
		schemamixin.PrivacyMixin{},
		schemamixin.TimestampsMixin{},
		schemamixin.EnvironmentMixin{},
		schemamixin.MetadataMixin{},
	}
}

func (Listener) Fields() []ent.Field {
	return []ent.Field{
		// Listener defines its own status fields instead of StatusMixin so that
		// only the Listener phase enum carries BLOCKED.
		field.Enum("status_phase").
			NamedValues(
				"Ready", "READY",
				"Pending", "PENDING",
				"Blocked", "BLOCKED",
				"Error", "ERROR",
				"Unknown", "UNKNOWN",
			).
			Optional().
			Nillable(),
		field.Text("status_message").
			Optional().
			Nillable(),
		field.Text("api_base_path").
			NotEmpty(),
		field.Text("consumer_application_name").
			NotEmpty().
			Annotations(entgql.Skip(entgql.SkipType | entgql.SkipWhereInput)),
		field.Text("consumer_team_name").
			NotEmpty().
			Annotations(entgql.Skip(entgql.SkipType | entgql.SkipWhereInput)),
		field.Text("provider_application_name").
			NotEmpty().
			Annotations(entgql.Skip(entgql.SkipType | entgql.SkipWhereInput)),
		field.Text("provider_team_name").
			NotEmpty().
			Annotations(entgql.Skip(entgql.SkipType | entgql.SkipWhereInput)),
		field.JSON("request_filter", &model.ListenerFilter{}).
			Optional().
			Annotations(entgql.Type("ListenerFilter"), entgql.Skip(entgql.SkipWhereInput)),
		field.JSON("response_filter", &model.ListenerFilter{}).
			Optional().
			Annotations(entgql.Type("ListenerFilter"), entgql.Skip(entgql.SkipWhereInput)),
	}
}

func (Listener) Edges() []ent.Edge {
	return []ent.Edge{
		edge.From("application", Application.Type).
			Ref("listeners").
			Required().
			Unique().
			Annotations(entgql.Skip(entgql.SkipType | entgql.SkipWhereInput)),
		edge.From("subscription", ApiSubscription.Type).
			Ref("listeners").
			Unique().
			Annotations(entgql.Skip(entgql.SkipType | entgql.SkipWhereInput)),
		edge.From("exposure", ApiExposure.Type).
			Ref("listeners").
			Unique().
			Annotations(entgql.Skip(entgql.SkipType | entgql.SkipWhereInput)),
		// One Approval per gate, distinguished by action like approval_requests.
		edge.To("approvals", Approval.Type).
			Annotations(entgql.Skip(entgql.SkipType), entsql.OnDelete(entsql.Cascade)),
		edge.To("approval_requests", ApprovalRequest.Type).
			Annotations(entgql.Skip(entgql.SkipType|entgql.SkipWhereInput), entsql.OnDelete(entsql.Cascade)),
	}
}

func (Listener) Annotations() []schema.Annotation {
	return []schema.Annotation{
		entgql.QueryField(),
		entgql.MultiOrder(),
		entgql.RelayConnection(),
	}
}

func (Listener) Indexes() []ent.Index {
	return []ent.Index{
		// FK lookups for application/subscription/exposure -> listeners traversals,
		// team filter interceptor predicates, and ON DELETE actions.
		index.Edges("application"),
		index.Edges("subscription"),
		index.Edges("exposure"),
		// Team filter predicates for the consumer and provider parties.
		index.Fields("consumer_team_name"),
		index.Fields("provider_team_name"),
	}
}
