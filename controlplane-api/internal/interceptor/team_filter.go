// Copyright 2025 Deutsche Telekom IT GmbH
//
// SPDX-License-Identifier: Apache-2.0

package interceptor

import (
	"context"
	"fmt"

	"entgo.io/ent"

	entgen "github.com/telekom/controlplane/controlplane-api/ent"
	"github.com/telekom/controlplane/controlplane-api/ent/agenticexposure"
	"github.com/telekom/controlplane/controlplane-api/ent/agenticsubscription"
	"github.com/telekom/controlplane/controlplane-api/ent/apiexposure"
	"github.com/telekom/controlplane/controlplane-api/ent/apisubscription"
	"github.com/telekom/controlplane/controlplane-api/ent/application"
	"github.com/telekom/controlplane/controlplane-api/ent/approval"
	"github.com/telekom/controlplane/controlplane-api/ent/approvalrequest"
	"github.com/telekom/controlplane/controlplane-api/ent/eventexposure"
	"github.com/telekom/controlplane/controlplane-api/ent/eventsubscription"
	"github.com/telekom/controlplane/controlplane-api/ent/fileexposure"
	"github.com/telekom/controlplane/controlplane-api/ent/filesubscription"
	"github.com/telekom/controlplane/controlplane-api/ent/listener"
	"github.com/telekom/controlplane/controlplane-api/ent/listenerdelivery"
	"github.com/telekom/controlplane/controlplane-api/ent/member"
	"github.com/telekom/controlplane/controlplane-api/ent/permissionset"
	"github.com/telekom/controlplane/controlplane-api/ent/predicate"
	"github.com/telekom/controlplane/controlplane-api/ent/privacy"
	"github.com/telekom/controlplane/controlplane-api/ent/team"
	"github.com/telekom/controlplane/controlplane-api/internal/viewer"
)

// TeamFilterInterceptor returns an interceptor that filters queries based on team membership.
func TeamFilterInterceptor() ent.Interceptor {
	return ent.InterceptFunc(func(next ent.Querier) ent.Querier {
		return ent.QuerierFunc(func(ctx context.Context, query ent.Query) (ent.Value, error) {
			// If privacy.Allow set in the context? If so, skip team filtering (e.g. for system resolvers)
			if _, ok := privacy.DecisionFromContext(ctx); ok {
				return next.Query(ctx, query)
			}

			v := viewer.FromContext(ctx)
			if v == nil || v.Admin {
				return next.Query(ctx, query)
			}
			if len(v.Teams) == 0 {
				// Let privacy rules handle the denial
				return next.Query(ctx, query)
			}

			teams := v.Teams
			listenerVisibleToTeam := listener.Or(
				listener.HasApplicationWith(
					application.HasOwnerTeamWith(team.NameIn(teams...)),
				),
				listener.ConsumerTeamNameIn(teams...),
				listener.ProviderTeamNameIn(teams...),
			)
			// A Listener gate is visible to its decider and to the observer that requested it.
			listenerObservedByTeam := listener.HasApplicationWith(
				application.HasOwnerTeamWith(team.NameIn(teams...)),
			)

			switch q := query.(type) {
			case *entgen.TeamQuery:
				q.Where(team.NameIn(teams...))

			case *entgen.ApplicationQuery:
				q.Where(application.HasOwnerTeamWith(team.NameIn(teams...)))

			case *entgen.ListenerQuery:
				q.Where(listenerVisibleToTeam)

			case *entgen.ApprovalQuery:
				q.Where(approval.Or(
					approval.HasAPISubscriptionWith(
						apisubscription.HasOwnerWith(
							application.HasOwnerTeamWith(team.NameIn(teams...)),
						),
					),
					approval.HasAPISubscriptionWith(
						apisubscription.HasTargetWith(
							apiexposure.HasOwnerWith(
								application.HasOwnerTeamWith(team.NameIn(teams...)),
							),
						),
					),
					approval.HasEventSubscriptionWith(
						eventsubscription.HasOwnerWith(
							application.HasOwnerTeamWith(team.NameIn(teams...)),
						),
					),
					approval.HasEventSubscriptionWith(
						eventsubscription.HasTargetWith(
							eventexposure.HasOwnerWith(
								application.HasOwnerTeamWith(team.NameIn(teams...)),
							),
						),
					),
					approval.HasAgenticSubscriptionWith(
						agenticsubscription.HasOwnerWith(
							application.HasOwnerTeamWith(team.NameIn(teams...)),
						),
					),
					approval.HasAgenticSubscriptionWith(
						agenticsubscription.HasTargetWith(
							agenticexposure.HasOwnerWith(
								application.HasOwnerTeamWith(team.NameIn(teams...)),
							),
						),
					),
					approval.HasFileSubscriptionWith(
						filesubscription.HasOwnerWith(
							application.HasOwnerTeamWith(team.NameIn(teams...)),
						),
					),
					approval.HasFileSubscriptionWith(
						filesubscription.HasTargetWith(
							fileexposure.HasOwnerWith(
								application.HasOwnerTeamWith(team.NameIn(teams...)),
							),
						),
					),
					approval.And(
						approval.HasListener(),
						approval.Or(
							approval.DeciderTeamNameIn(teams...),
							approval.HasListenerWith(listenerObservedByTeam),
						),
					),
				))

			case *entgen.ApprovalRequestQuery:
				q.Where(approvalrequest.Or(
					approvalrequest.HasAPISubscriptionWith(
						apisubscription.HasOwnerWith(
							application.HasOwnerTeamWith(team.NameIn(teams...)),
						),
					),
					approvalrequest.HasAPISubscriptionWith(
						apisubscription.HasTargetWith(
							apiexposure.HasOwnerWith(
								application.HasOwnerTeamWith(team.NameIn(teams...)),
							),
						),
					),
					approvalrequest.HasEventSubscriptionWith(
						eventsubscription.HasOwnerWith(
							application.HasOwnerTeamWith(team.NameIn(teams...)),
						),
					),
					approvalrequest.HasEventSubscriptionWith(
						eventsubscription.HasTargetWith(
							eventexposure.HasOwnerWith(
								application.HasOwnerTeamWith(team.NameIn(teams...)),
							),
						),
					),
					approvalrequest.HasAgenticSubscriptionWith(
						agenticsubscription.HasOwnerWith(
							application.HasOwnerTeamWith(team.NameIn(teams...)),
						),
					),
					approvalrequest.HasAgenticSubscriptionWith(
						agenticsubscription.HasTargetWith(
							agenticexposure.HasOwnerWith(
								application.HasOwnerTeamWith(team.NameIn(teams...)),
							),
						),
					),
					approvalrequest.HasFileSubscriptionWith(
						filesubscription.HasOwnerWith(
							application.HasOwnerTeamWith(team.NameIn(teams...)),
						),
					),
					approvalrequest.HasFileSubscriptionWith(
						filesubscription.HasTargetWith(
							fileexposure.HasOwnerWith(
								application.HasOwnerTeamWith(team.NameIn(teams...)),
							),
						),
					),
					approvalrequest.And(
						approvalrequest.HasListener(),
						approvalrequest.Or(
							approvalrequest.DeciderTeamNameIn(teams...),
							approvalrequest.HasListenerWith(listenerObservedByTeam),
						),
					),
				))

			case *entgen.MemberQuery:
				q.Where(member.HasTeamWith(team.NameIn(teams...)))

			case *entgen.GroupQuery, *entgen.ZoneQuery, *entgen.APIQuery, *entgen.EventTypeQuery, *entgen.FileTypeQuery,
				*entgen.McpServerQuery, *entgen.AgentCardQuery:
				// No team filtering for public/catalogue entities
			default:
				if !filterApplicationOwned(query, application.HasOwnerTeamWith(team.NameIn(teams...))) {
					return nil, fmt.Errorf("team filter: unsupported query type %T", query)
				}
			}

			return next.Query(ctx, query)
		})
	})
}

// filterApplicationOwned restricts queries of entities owned by an Application to
// applications matching owned. It reports false for unsupported query types.
func filterApplicationOwned(query ent.Query, owned predicate.Application) bool {
	switch q := query.(type) {
	case *entgen.ApiExposureQuery:
		q.Where(apiexposure.HasOwnerWith(owned))
	case *entgen.ApiSubscriptionQuery:
		q.Where(apisubscription.HasOwnerWith(owned))
	case *entgen.FileExposureQuery:
		q.Where(fileexposure.HasOwnerWith(owned))
	case *entgen.FileSubscriptionQuery:
		q.Where(filesubscription.HasOwnerWith(owned))
	case *entgen.EventExposureQuery:
		q.Where(eventexposure.HasOwnerWith(owned))
	case *entgen.EventSubscriptionQuery:
		q.Where(eventsubscription.HasOwnerWith(owned))
	case *entgen.PermissionSetQuery:
		q.Where(permissionset.HasOwnerApplicationWith(owned))
	case *entgen.AgenticExposureQuery:
		q.Where(agenticexposure.HasOwnerWith(owned))
	case *entgen.AgenticSubscriptionQuery:
		q.Where(agenticsubscription.HasOwnerWith(owned))
	// Delivery settings contain the SSE subscription ID; only the observer team may read them.
	case *entgen.ListenerDeliveryQuery:
		q.Where(listenerdelivery.HasApplicationWith(owned))
	default:
		return false
	}
	return true
}
