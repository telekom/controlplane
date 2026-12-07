// Copyright 2026 Deutsche Telekom IT GmbH
//
// SPDX-License-Identifier: Apache-2.0

package testutil

import (
	"github.com/telekom/controlplane/controlplane-api/ent"
	"github.com/telekom/controlplane/controlplane-api/ent/approval"
	"github.com/telekom/controlplane/controlplane-api/ent/listener"
	"github.com/telekom/controlplane/controlplane-api/pkg/model"
)

const (
	teamAlpha = "team-alpha"
	teamBeta  = "team-beta"
)

// SeedData holds references to all entities created by SeedStandard.
type SeedData struct {
	ZoneEU *ent.Zone

	GroupA *ent.Group
	GroupB *ent.Group

	TeamAlpha *ent.Team
	TeamBeta  *ent.Team

	AppAlpha *ent.Application
	AppBeta  *ent.Application

	ExposureAlpha *ent.ApiExposure
	ExposureBeta  *ent.ApiExposure
	APIAlpha      *ent.Api

	Subscription *ent.ApiSubscription

	Approval                 *ent.Approval
	ApprovalRequest          *ent.ApprovalRequest
	ListenerApproval         *ent.Approval
	ListenerConsumerApproval *ent.Approval
	ListenerApprovalRequest  *ent.ApprovalRequest
	ListenerReady            *ent.Listener
	ListenerPending          *ent.Listener

	MemberAlpha *ent.Member
	MemberBeta  *ent.Member

	EventExposureAlpha    *ent.EventExposure
	EventSubscription     *ent.EventSubscription
	FileExposureAlpha     *ent.FileExposure
	FileSubscriptionAlpha *ent.FileSubscription

	PermissionSetAlpha *ent.PermissionSet

	McpServerAlpha         *ent.McpServer
	AgenticExposureAlpha   *ent.AgenticExposure
	AgenticSubscription    *ent.AgenticSubscription
	AgenticApproval        *ent.Approval
	AgenticApprovalRequest *ent.ApprovalRequest
}

// SeedStandard creates a standard set of test data covering all entity types.
// It uses AllowContext to bypass privacy rules during seeding.
func SeedStandard(client *ent.Client) *SeedData {
	ctx := AllowContext()
	s := &SeedData{}

	// Public reference data
	s.ZoneEU = must(client.Zone.Create().SetName("zone-eu").SetGatewayURL("https://zone-eu.example.com").Save(ctx))
	s.GroupA = must(client.Group.Create().SetNamespace("default").SetName("group-a").SetDisplayName("Group A").Save(ctx))
	s.GroupB = must(client.Group.Create().SetNamespace("default").SetName("group-b").SetDisplayName("Group B").Save(ctx))

	// Teams
	s.TeamAlpha = must(client.Team.Create().
		SetNamespace("default").SetName(teamAlpha).SetEmail("alpha@test.dev").SetGroup(s.GroupA).Save(ctx))
	s.TeamBeta = must(client.Team.Create().
		SetNamespace("default").SetName(teamBeta).SetEmail("beta@test.dev").SetGroup(s.GroupB).Save(ctx))

	// Members
	s.MemberAlpha = must(client.Member.Create().
		SetName("Alice Alpha").SetEmail("alice@test.dev").SetTeam(s.TeamAlpha).Save(ctx))
	s.MemberBeta = must(client.Member.Create().
		SetName("Bob Beta").SetEmail("bob@test.dev").SetTeam(s.TeamBeta).Save(ctx))

	// Applications
	s.AppAlpha = must(client.Application.Create().
		SetNamespace("default").SetName("app-alpha").SetClientID("client-alpha").
		SetOwnerTeam(s.TeamAlpha).SetZone(s.ZoneEU).Save(ctx))
	s.AppBeta = must(client.Application.Create().
		SetNamespace("default").SetName("app-beta").SetClientID("client-beta").
		SetOwnerTeam(s.TeamBeta).SetZone(s.ZoneEU).Save(ctx))

	// API Exposures
	s.APIAlpha = must(client.Api.Create().
		SetNamespace("default").SetName("api-alpha").SetBasePath("/alpha").SetVersion("v1").SetOwner(s.TeamAlpha).Save(ctx))
	s.ExposureAlpha = must(client.ApiExposure.Create().
		SetNamespace("default").SetBasePath("/alpha").SetOwner(s.AppAlpha).SetAPI(s.APIAlpha).Save(ctx))
	s.ExposureBeta = must(client.ApiExposure.Create().
		SetNamespace("default").SetBasePath("/beta").SetOwner(s.AppBeta).Save(ctx))

	// Subscription: app-beta subscribes to exposure-alpha (cross-team)
	s.Subscription = must(client.ApiSubscription.Create().
		SetNamespace("default").
		SetName("sub-alpha").
		SetBasePath("/alpha").
		SetOwner(s.AppBeta).
		SetTarget(s.ExposureAlpha).
		Save(ctx))

	// Approval + ApprovalRequest on that subscription
	s.Approval = must(client.Approval.Create().
		SetNamespace("prod").
		SetName("apisubscription--sub-alpha").
		SetAction("ALLOW").
		SetRequester(model.RequesterInfo{TeamName: teamBeta}).
		SetDecider(model.DeciderInfo{TeamName: teamAlpha}).
		SetDeciderTeamName(teamAlpha).
		SetAPISubscription(s.Subscription).
		Save(ctx))
	s.ApprovalRequest = must(client.ApprovalRequest.Create().
		SetNamespace("prod").
		SetName("apisubscription--sub-alpha--req-1").
		SetAction("ALLOW").
		SetRequester(model.RequesterInfo{TeamName: teamBeta}).
		SetDecider(model.DeciderInfo{TeamName: teamAlpha}).
		SetDeciderTeamName(teamAlpha).
		SetAPISubscription(s.Subscription).
		Save(ctx))

	s.ListenerReady = must(client.Listener.Create().
		SetNamespace("default").
		SetName("listener-ready").
		SetAPIBasePath("/alpha").
		SetStatusPhase(listener.StatusPhaseReady).
		SetRequestFilter(&model.ListenerFilter{Trigger: map[string]any{"method": "GET"}, Payload: []string{"request.id"}}).
		SetResponseFilter(&model.ListenerFilter{Payload: []string{"response.id"}}).
		SetApplication(s.AppBeta).
		SetConsumerApplicationName(s.AppBeta.Name).
		SetConsumerTeamName(teamBeta).
		SetProviderApplicationName(s.AppAlpha.Name).
		SetProviderTeamName(teamAlpha).
		SetSubscription(s.Subscription).
		SetExposure(s.ExposureAlpha).
		Save(ctx))
	s.ListenerPending = must(client.Listener.Create().
		SetNamespace("default").
		SetName("listener-pending").
		SetAPIBasePath("/alpha").
		SetStatusPhase(listener.StatusPhasePending).
		SetApplication(s.AppBeta).
		SetConsumerApplicationName(s.AppBeta.Name).
		SetConsumerTeamName(teamBeta).
		SetProviderApplicationName(s.AppAlpha.Name).
		SetProviderTeamName(teamAlpha).
		SetSubscription(s.Subscription).
		SetExposure(s.ExposureAlpha).
		Save(ctx))
	s.ListenerApproval = must(client.Approval.Create().
		SetNamespace("prod").
		SetName("listener--listener-ready").
		SetAction("listen-provider").
		SetState(approval.StateGranted).
		SetRequester(model.RequesterInfo{TeamName: teamBeta}).
		SetDecider(model.DeciderInfo{TeamName: teamAlpha}).
		SetDeciderTeamName(teamAlpha).
		SetListener(s.ListenerReady).
		Save(ctx))
	s.ListenerConsumerApproval = must(client.Approval.Create().
		SetNamespace("prod").
		SetName("listener--listener-ready--consumer").
		SetAction("listen-consumer").
		SetState(approval.StateGranted).
		SetRequester(model.RequesterInfo{TeamName: teamBeta}).
		SetDecider(model.DeciderInfo{TeamName: teamBeta}).
		SetDeciderTeamName(teamBeta).
		SetConsumerListener(s.ListenerReady).
		Save(ctx))
	s.ListenerApprovalRequest = must(client.ApprovalRequest.Create().
		SetNamespace("prod").
		SetName("listener--listener-ready--req-1").
		SetAction("listen-provider").
		SetRequester(model.RequesterInfo{TeamName: teamBeta}).
		SetDecider(model.DeciderInfo{TeamName: teamAlpha}).
		SetDeciderTeamName(teamAlpha).
		SetListener(s.ListenerReady).
		Save(ctx))

	// Event Exposures
	s.EventExposureAlpha = must(client.EventExposure.Create().
		SetNamespace("default").
		SetEventType("order.created").
		SetOwner(s.AppAlpha).
		Save(ctx))

	// Event Subscriptions: app-beta subscribes to event-exposure-alpha (cross-team)
	s.EventSubscription = must(client.EventSubscription.Create().
		SetNamespace("default").
		SetName("eventsub-order-created").
		SetEventType("order.created").
		SetOwner(s.AppBeta).
		SetTarget(s.EventExposureAlpha).
		Save(ctx))

	// File exposure and subscription: app-beta subscribes to app-alpha's file type (cross-team)
	s.FileExposureAlpha = must(client.FileExposure.Create().
		SetNamespace("default").
		SetFileType("invoice").
		SetZoneName(s.ZoneEU.Name).
		SetActive(true).
		SetOwner(s.AppAlpha).
		SetZone(s.ZoneEU).
		Save(ctx))
	s.FileSubscriptionAlpha = must(client.FileSubscription.Create().
		SetNamespace("default").
		SetName("filesub-invoice").
		SetFileType("invoice").
		SetZoneName(s.ZoneEU.Name).
		SetOwner(s.AppBeta).
		SetTarget(s.FileExposureAlpha).
		SetZone(s.ZoneEU).
		Save(ctx))

	// Permission Set owned by app-alpha
	s.PermissionSetAlpha = must(client.PermissionSet.Create().
		SetNamespace("default").
		SetPermissions([]model.Permission{
			{Role: "admin", Resource: "orders", Actions: []string{"read", "write"}},
		}).
		SetOwnerApplication(s.AppAlpha).
		Save(ctx))

	// MCP server owned by team-alpha, exposed by app-alpha
	s.McpServerAlpha = must(client.McpServer.Create().
		SetNamespace("default").
		SetBasePath("/mcp-alpha").
		SetVersion("1.0.0").
		SetName("mcp-alpha").
		SetOwner(s.TeamAlpha).
		Save(ctx))
	s.AgenticExposureAlpha = must(client.AgenticExposure.Create().
		SetNamespace("default").
		SetBasePath("/mcp-alpha").
		SetOwner(s.AppAlpha).
		SetMcpServer(s.McpServerAlpha).
		SetActive(true).
		Save(ctx))

	// Agentic subscription: app-beta subscribes to agentic-exposure-alpha (cross-team)
	s.AgenticSubscription = must(client.AgenticSubscription.Create().
		SetNamespace("default").
		SetName("agenticsub-alpha").
		SetBasePath("/mcp-alpha").
		SetOwner(s.AppBeta).
		SetTarget(s.AgenticExposureAlpha).
		Save(ctx))

	// Approval + ApprovalRequest on that agentic subscription
	s.AgenticApproval = must(client.Approval.Create().
		SetNamespace("prod").
		SetName("agenticsubscription--agenticsub-alpha").
		SetAction("ALLOW").
		SetRequester(model.RequesterInfo{TeamName: "team-beta"}).
		SetDecider(model.DeciderInfo{TeamName: "team-alpha"}).
		SetDeciderTeamName("team-alpha").
		SetAgenticSubscription(s.AgenticSubscription).
		Save(ctx))
	s.AgenticApprovalRequest = must(client.ApprovalRequest.Create().
		SetNamespace("prod").
		SetName("agenticsubscription--agenticsub-alpha--req-1").
		SetAction("ALLOW").
		SetRequester(model.RequesterInfo{TeamName: "team-beta"}).
		SetDecider(model.DeciderInfo{TeamName: "team-alpha"}).
		SetDeciderTeamName("team-alpha").
		SetAgenticSubscription(s.AgenticSubscription).
		Save(ctx))

	return s
}

func must[T any](v T, err error) T {
	if err != nil {
		panic(err)
	}
	return v
}
