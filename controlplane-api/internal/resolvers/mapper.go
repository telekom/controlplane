// Copyright 2025 Deutsche Telekom IT GmbH
//
// SPDX-License-Identifier: Apache-2.0

package resolvers

import (
	"context"
	"fmt"

	approvalv1 "github.com/telekom/controlplane/approval/api/v1"
	"github.com/telekom/controlplane/controlplane-api/ent"
	entapplication "github.com/telekom/controlplane/controlplane-api/ent/application"
	"github.com/telekom/controlplane/controlplane-api/ent/approval"
	entlistener "github.com/telekom/controlplane/controlplane-api/ent/listener"
	entteam "github.com/telekom/controlplane/controlplane-api/ent/team"
	gqlmodel "github.com/telekom/controlplane/controlplane-api/internal/resolvers/model"
	"github.com/telekom/controlplane/controlplane-api/internal/viewer"
	"github.com/telekom/controlplane/controlplane-api/pkg/model"
)

func mapTeamInfo(team *ent.Team, group *ent.Group) *model.TeamInfo {
	groupName := ""
	if group != nil {
		groupName = group.Name
	}
	var email *string
	if team.Email != "" {
		email = &team.Email
	}
	return &model.TeamInfo{
		ID:          team.ID,
		Name:        team.Name,
		GroupName:   groupName,
		Email:       email,
		DisplayName: team.DisplayName,
		Description: team.Description,
	}
}

func optionalString(value string) *string {
	if value == "" {
		return nil
	}
	return &value
}

// mapApplicationInfo maps an ent Application together with its zone and owning
// team/group to the reduced cross-tenant safe ApplicationInfo view.
// Zone is a fully public type, so it is returned as-is.
func mapApplicationInfo(app *ent.Application, zone *ent.Zone, team *ent.Team, group *ent.Group) *gqlmodel.ApplicationInfo {
	if app == nil {
		return nil
	}
	return &gqlmodel.ApplicationInfo{
		ID:          app.ID,
		Name:        app.Name,
		ClientID:    app.ClientID,
		ExternalIds: app.ExternalIds,
		Zone:        zone,
		OwnerTeam:   mapTeamInfo(team, group),
	}
}

func mapApiExposureInfo(exposure *ent.ApiExposure, app *ent.Application, zone *ent.Zone, team *ent.Team, group *ent.Group) *gqlmodel.ApiExposureInfo {
	return &gqlmodel.ApiExposureInfo{
		ID:         exposure.ID,
		BasePath:   exposure.BasePath,
		Visibility: string(exposure.Visibility),
		Active:     exposure.Active,
		ApiVersion: exposure.APIVersion,
		Features:   exposure.Features,
		Traffic:    &exposure.Traffic,
		ApprovalConfig: model.ApprovalConfig{
			Strategy:     exposure.ApprovalConfig.Strategy,
			TrustedTeams: exposure.ApprovalConfig.TrustedTeams,
		},
		OwnerApplicationName: app.Name,
		OwnerTeam:            mapTeamInfo(team, group),
		OwnerApplication:     mapApplicationInfo(app, zone, team, group),
	}
}

func mapApiSubscriptionInfo(sub *ent.ApiSubscription, app *ent.Application, zone *ent.Zone, team *ent.Team, group *ent.Group) *gqlmodel.ApiSubscriptionInfo {
	var statusPhase *string
	if sub.StatusPhase != nil {
		s := string(*sub.StatusPhase)
		statusPhase = &s
	}
	return &gqlmodel.ApiSubscriptionInfo{
		ID:                   sub.ID,
		BasePath:             sub.BasePath,
		StatusPhase:          statusPhase,
		StatusMessage:        sub.StatusMessage,
		OwnerApplicationName: app.Name,
		OwnerTeam:            mapTeamInfo(team, group),
		OwnerApplication:     mapApplicationInfo(app, zone, team, group),
	}
}

func mapEventSubscriptionInfo(sub *ent.EventSubscription, app *ent.Application, zone *ent.Zone, team *ent.Team, group *ent.Group) *gqlmodel.EventSubscriptionInfo {
	var statusPhase *string
	if sub.StatusPhase != nil {
		s := string(*sub.StatusPhase)
		statusPhase = &s
	}
	return &gqlmodel.EventSubscriptionInfo{
		ID:                   sub.ID,
		EventType:            sub.EventType,
		DeliveryType:         string(sub.DeliveryType),
		StatusPhase:          statusPhase,
		StatusMessage:        sub.StatusMessage,
		OwnerApplicationName: app.Name,
		OwnerTeam:            mapTeamInfo(team, group),
		OwnerApplication:     mapApplicationInfo(app, zone, team, group),
	}
}

func mapFileSubscriptionInfo(sub *ent.FileSubscription, app *ent.Application, zone *ent.Zone, team *ent.Team, group *ent.Group) *gqlmodel.FileSubscriptionInfo {
	var statusPhase *string
	if sub.StatusPhase != nil {
		s := string(*sub.StatusPhase)
		statusPhase = &s
	}
	return &gqlmodel.FileSubscriptionInfo{
		ID:                   sub.ID,
		FileType:             sub.FileType,
		ServiceURL:           optionalString(sub.ServiceURL),
		ServiceExternalURL:   optionalString(sub.ServiceExternalURL),
		StatusPhase:          statusPhase,
		StatusMessage:        sub.StatusMessage,
		OwnerApplicationName: app.Name,
		OwnerTeam:            mapTeamInfo(team, group),
		OwnerApplication:     mapApplicationInfo(app, zone, team, group),
	}
}

func mapFileExposureInfo(exposure *ent.FileExposure, app *ent.Application, zone *ent.Zone, team *ent.Team, group *ent.Group) *gqlmodel.FileExposureInfo {
	return &gqlmodel.FileExposureInfo{
		ID:                 exposure.ID,
		FileType:           exposure.FileType,
		Visibility:         string(exposure.Visibility),
		ServiceURL:         optionalString(exposure.ServiceURL),
		ServiceExternalURL: optionalString(exposure.ServiceExternalURL),
		Active:             exposure.Active,
		ApprovalConfig: model.ApprovalConfig{
			Strategy:     exposure.ApprovalConfig.Strategy,
			TrustedTeams: exposure.ApprovalConfig.TrustedTeams,
		},
		OwnerApplicationName: app.Name,
		OwnerTeam:            mapTeamInfo(team, group),
		OwnerApplication:     mapApplicationInfo(app, zone, team, group),
	}
}

func mapEventExposureInfo(exposure *ent.EventExposure, app *ent.Application, zone *ent.Zone, team *ent.Team, group *ent.Group) *gqlmodel.EventExposureInfo {
	return &gqlmodel.EventExposureInfo{
		ID:         exposure.ID,
		EventType:  exposure.EventType,
		Visibility: string(exposure.Visibility),
		Active:     exposure.Active,
		ApprovalConfig: model.ApprovalConfig{
			Strategy:     exposure.ApprovalConfig.Strategy,
			TrustedTeams: exposure.ApprovalConfig.TrustedTeams,
		},
		OwnerApplicationName: app.Name,
		OwnerTeam:            mapTeamInfo(team, group),
		OwnerApplication:     mapApplicationInfo(app, zone, team, group),
	}
}

func mapAgenticExposureInfo(exposure *ent.AgenticExposure, app *ent.Application, zone *ent.Zone, team *ent.Team, group *ent.Group) *gqlmodel.AgenticExposureInfo {
	return &gqlmodel.AgenticExposureInfo{
		ID:         exposure.ID,
		BasePath:   exposure.BasePath,
		Visibility: string(exposure.Visibility),
		Variant:    string(exposure.Variant),
		Active:     exposure.Active,
		Traffic:    &exposure.Traffic,
		ApprovalConfig: model.ApprovalConfig{
			Strategy:     exposure.ApprovalConfig.Strategy,
			TrustedTeams: exposure.ApprovalConfig.TrustedTeams,
		},
		OwnerApplicationName: app.Name,
		OwnerTeam:            mapTeamInfo(team, group),
		OwnerApplication:     mapApplicationInfo(app, zone, team, group),
	}
}

func mapAgenticSubscriptionInfo(sub *ent.AgenticSubscription, app *ent.Application, zone *ent.Zone, team *ent.Team, group *ent.Group) *gqlmodel.AgenticSubscriptionInfo {
	var statusPhase *string
	if sub.StatusPhase != nil {
		s := string(*sub.StatusPhase)
		statusPhase = &s
	}
	return &gqlmodel.AgenticSubscriptionInfo{
		ID:                   sub.ID,
		BasePath:             sub.BasePath,
		StatusPhase:          statusPhase,
		StatusMessage:        sub.StatusMessage,
		OwnerApplicationName: app.Name,
		OwnerTeam:            mapTeamInfo(team, group),
		OwnerApplication:     mapApplicationInfo(app, zone, team, group),
	}
}

func loadEdge[T any](ctx context.Context, loaded func() (T, error), query func(context.Context) (T, error)) (T, error) {
	if v, err := loaded(); !ent.IsNotLoaded(err) {
		return v, err
	}
	return query(ctx)
}

// Spectre sets the action of each Listener approval gate to "listen-" plus the gate's approval key.
const listenerActionPrefix = "listen-"

var (
	listenerProviderAction = listenerActionPrefix + approvalv1.ApprovalKeyProvider
	listenerConsumerAction = listenerActionPrefix + approvalv1.ApprovalKeyConsumer
)

// listenerGates holds the Approvals and ApprovalRequests of a Listener's two gates.
type listenerGates struct {
	approvals []*ent.Approval
	requests  []*ent.ApprovalRequest
}

func loadListenerGates(ctx context.Context, l *ent.Listener) (listenerGates, error) {
	approvals, err := loadEdge(ctx, l.Edges.ApprovalsOrErr, l.QueryApprovals().All)
	if err != nil {
		return listenerGates{}, fmt.Errorf("loading approvals for listener %d: %w", l.ID, err)
	}
	requests, err := loadEdge(ctx, l.Edges.ApprovalRequestsOrErr, l.QueryApprovalRequests().All)
	if err != nil {
		return listenerGates{}, fmt.Errorf("loading approval requests for listener %d: %w", l.ID, err)
	}
	return listenerGates{approvals: approvals, requests: requests}, nil
}

func (g listenerGates) approval(action string) *ent.Approval {
	for _, a := range g.approvals {
		if a.Action == action {
			return a
		}
	}
	return nil
}

// state returns the gate's Approval state, else the state of its newest
// ApprovalRequest, or nil when no approval has been requested.
func (g listenerGates) state(action string) *approval.State {
	if a := g.approval(action); a != nil {
		s := a.State
		return &s
	}
	var newest *ent.ApprovalRequest
	for _, r := range g.requests {
		if r.Action == action && (newest == nil || r.ID > newest.ID) {
			newest = r
		}
	}
	if newest == nil {
		return nil
	}
	s := approval.State(newest.State)
	return &s
}

func (g listenerGates) approved() bool {
	provider, consumer := g.approval(listenerProviderAction), g.approval(listenerConsumerAction)
	return provider != nil && provider.State == approval.StateGranted &&
		consumer != nil && consumer.State == approval.StateGranted
}

func isPendingGate(state *approval.State) bool {
	return state != nil && (*state == approval.StatePending || *state == approval.StateSemigranted)
}

// listenerBlockReasons derives the missing dependencies and pending approval
// gates of a Listener. A missing application is reported instead of the
// subscription or exposure that it would own.
func listenerBlockReasons(ctx context.Context, client *ent.Client, l *ent.Listener, gates listenerGates) ([]gqlmodel.ListenerBlockReason, error) {
	reasons := []gqlmodel.ListenerBlockReason{}
	consumer, err := listenerConsumer(ctx, l)
	if err != nil {
		return nil, err
	}
	if consumer == nil {
		reason, reasonErr := missingDependencyReason(ctx, client, l.ConsumerApplicationName, l.ConsumerTeamName,
			gqlmodel.ListenerBlockReasonConsumerAppMissing, gqlmodel.ListenerBlockReasonSubscriptionMissing)
		if reasonErr != nil {
			return nil, fmt.Errorf("checking consumer application for listener %d: %w", l.ID, reasonErr)
		}
		reasons = append(reasons, reason)
	}
	provider, err := listenerProvider(ctx, l)
	if err != nil {
		return nil, err
	}
	if provider == nil {
		reason, reasonErr := missingDependencyReason(ctx, client, l.ProviderApplicationName, l.ProviderTeamName,
			gqlmodel.ListenerBlockReasonProviderAppMissing, gqlmodel.ListenerBlockReasonExposureMissing)
		if reasonErr != nil {
			return nil, fmt.Errorf("checking provider application for listener %d: %w", l.ID, reasonErr)
		}
		reasons = append(reasons, reason)
	}
	if isPendingGate(gates.state(listenerProviderAction)) {
		reasons = append(reasons, gqlmodel.ListenerBlockReasonProviderApprovalPending)
	}
	if isPendingGate(gates.state(listenerConsumerAction)) {
		reasons = append(reasons, gqlmodel.ListenerBlockReasonConsumerApprovalPending)
	}
	return reasons, nil
}

func missingDependencyReason(
	ctx context.Context,
	client *ent.Client,
	appName, teamName string,
	appMissing, dependencyMissing gqlmodel.ListenerBlockReason,
) (gqlmodel.ListenerBlockReason, error) {
	exists, err := client.Application.Query().
		Where(entapplication.NameEQ(appName), entapplication.HasOwnerTeamWith(entteam.NameEQ(teamName))).
		Exist(ctx)
	if err != nil {
		return "", err
	}
	if !exists {
		return appMissing, nil
	}
	return dependencyMissing, nil
}

// listenerConsumer returns the owner of the Listener's API subscription, or nil without one.
func listenerConsumer(ctx context.Context, l *ent.Listener) (*ent.Application, error) {
	sub, err := loadEdge(ctx, l.Edges.SubscriptionOrErr, l.QuerySubscription().Only)
	if ent.IsNotFound(err) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("loading subscription for listener %d: %w", l.ID, err)
	}
	owner, err := loadEdge(ctx, sub.Edges.OwnerOrErr, sub.QueryOwner().Only)
	if err != nil {
		return nil, fmt.Errorf("loading consumer application for listener %d: %w", l.ID, err)
	}
	return owner, nil
}

// listenerProvider returns the owner of the Listener's API exposure, or nil without one.
func listenerProvider(ctx context.Context, l *ent.Listener) (*ent.Application, error) {
	exposure, err := loadEdge(ctx, l.Edges.ExposureOrErr, l.QueryExposure().Only)
	if ent.IsNotFound(err) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("loading exposure for listener %d: %w", l.ID, err)
	}
	owner, err := loadEdge(ctx, exposure.Edges.OwnerOrErr, exposure.QueryOwner().Only)
	if err != nil {
		return nil, fmt.Errorf("loading provider application for listener %d: %w", l.ID, err)
	}
	return owner, nil
}

func loadOptionalApplicationInfo(ctx context.Context, app *ent.Application) (*gqlmodel.ApplicationInfo, error) {
	if app == nil {
		return nil, nil
	}
	return loadApplicationInfo(ctx, app)
}

func listenerConsumerRef(l *ent.Listener) *gqlmodel.ApplicationRef {
	return &gqlmodel.ApplicationRef{ApplicationName: l.ConsumerApplicationName, TeamName: l.ConsumerTeamName}
}

func listenerProviderRef(l *ent.Listener) *gqlmodel.ApplicationRef {
	return &gqlmodel.ApplicationRef{ApplicationName: l.ProviderApplicationName, TeamName: l.ProviderTeamName}
}

func mapListenerInfo(ctx context.Context, listener *ent.Listener) (*gqlmodel.ListenerInfo, error) {
	sysCtx := viewer.SystemContext(ctx)
	application, err := loadEdge(sysCtx, listener.Edges.ApplicationOrErr, listener.QueryApplication().Only)
	if err != nil {
		return nil, fmt.Errorf("loading listener application for listener %d: %w", listener.ID, err)
	}
	applicationInfo, err := loadApplicationInfo(sysCtx, application)
	if err != nil {
		return nil, fmt.Errorf("loading listener application info for listener %d: %w", listener.ID, err)
	}
	consumer, err := listenerConsumer(sysCtx, listener)
	if err != nil {
		return nil, err
	}
	consumerInfo, err := loadOptionalApplicationInfo(sysCtx, consumer)
	if err != nil {
		return nil, fmt.Errorf("loading consumer application info for listener %d: %w", listener.ID, err)
	}
	provider, err := listenerProvider(sysCtx, listener)
	if err != nil {
		return nil, err
	}
	providerInfo, err := loadOptionalApplicationInfo(sysCtx, provider)
	if err != nil {
		return nil, fmt.Errorf("loading provider application info for listener %d: %w", listener.ID, err)
	}
	var resourceName *string
	exposure, err := listener.Edges.ExposureOrErr()
	if err != nil && !ent.IsNotFound(err) {
		return nil, fmt.Errorf("loading exposure edge for listener %d: %w", listener.ID, err)
	}
	if exposure != nil {
		apiDefinition, err := exposure.Edges.APIOrErr()
		if err != nil && !ent.IsNotFound(err) {
			return nil, fmt.Errorf("loading api edge for listener %d: %w", listener.ID, err)
		}
		if apiDefinition != nil && apiDefinition.Name != nil && *apiDefinition.Name != "" {
			name := *apiDefinition.Name
			resourceName = &name
		}
	}

	gates, err := loadListenerGates(sysCtx, listener)
	if err != nil {
		return nil, err
	}
	return &gqlmodel.ListenerInfo{
		ID:                    listener.ID,
		ResourceName:          resourceName,
		Approved:              gates.approved(),
		ProviderApprovalState: gates.state(listenerProviderAction),
		ConsumerApprovalState: gates.state(listenerConsumerAction),
		Application:           applicationInfo,
		Consumer:              consumerInfo,
		ConsumerRef:           listenerConsumerRef(listener),
		Provider:              providerInfo,
		ProviderRef:           listenerProviderRef(listener),
		OwnerApplication:      applicationInfo,
	}, nil
}

func withListenerInfo(query *ent.ListenerQuery) *ent.ListenerQuery {
	withAppInfo := func(q *ent.ApplicationQuery) {
		q.WithZone()
		q.WithOwnerTeam(func(q *ent.TeamQuery) { q.WithGroup() })
	}
	return query.
		WithApplication(withAppInfo).
		WithSubscription(func(q *ent.ApiSubscriptionQuery) {
			q.WithOwner(withAppInfo)
		}).
		WithExposure(func(q *ent.ApiExposureQuery) {
			q.WithAPI()
			q.WithOwner(withAppInfo)
		}).
		WithApprovals().
		WithApprovalRequests()
}

func loadListenerInfo(ctx context.Context, client *ent.Client, listener *ent.Listener) (*gqlmodel.ListenerInfo, error) {
	loaded, err := withListenerInfo(client.Listener.Query()).Where(entlistener.IDEQ(listener.ID)).Only(ctx)
	if err != nil {
		return nil, fmt.Errorf("loading listener %d: %w", listener.ID, err)
	}
	return mapListenerInfo(ctx, loaded)
}

func mapListenerInfos(ctx context.Context, listeners []*ent.Listener) ([]*gqlmodel.ListenerInfo, error) {
	result := make([]*gqlmodel.ListenerInfo, len(listeners))
	for i, listener := range listeners {
		info, err := mapListenerInfo(ctx, listener)
		if err != nil {
			return nil, err
		}
		result[i] = info
	}
	return result, nil
}

// loadApplicationChain loads zone, owner team, and optional group for an application,
// reusing eager-loaded edges when present and falling back to DB queries otherwise.
func loadApplicationChain(ctx context.Context, app *ent.Application) (*ent.Zone, *ent.Team, *ent.Group, error) {
	// The zone edge is required in ent, so a not-found is a real error here.
	zone, err := loadEdge(ctx, app.Edges.ZoneOrErr, app.QueryZone().Only)
	if err != nil {
		return nil, nil, nil, fmt.Errorf("loading zone for application %d: %w", app.ID, err)
	}
	team, err := loadEdge(ctx, app.Edges.OwnerTeamOrErr, app.QueryOwnerTeam().Only)
	if err != nil {
		return nil, nil, nil, fmt.Errorf("loading owner team for application %d: %w", app.ID, err)
	}
	group, err := loadEdge(ctx, team.Edges.GroupOrErr, team.QueryGroup().Only)
	if err != nil && !ent.IsNotFound(err) {
		return nil, nil, nil, fmt.Errorf("loading group for team %d: %w", team.ID, err)
	}
	if ent.IsNotFound(err) {
		group = nil
	}
	return zone, team, group, nil
}

// loadOwnerChain traverses subscription → owner application → zone/team → group.
// Used by both API and event subscription info loaders.
func loadOwnerChain(ctx context.Context, ownerQuery interface {
	Only(context.Context) (*ent.Application, error)
},
) (*ent.Application, *ent.Zone, *ent.Team, *ent.Group, error) {
	app, err := ownerQuery.Only(ctx)
	if err != nil {
		return nil, nil, nil, nil, fmt.Errorf("loading owner application: %w", err)
	}
	zone, team, group, err := loadApplicationChain(ctx, app)
	if err != nil {
		return nil, nil, nil, nil, err
	}
	return app, zone, team, group, nil
}

// loadApiSubscriptionInfo loads the full owner chain for an API subscription and maps it to ApiSubscriptionInfo.
func loadApiSubscriptionInfo(ctx context.Context, sub *ent.ApiSubscription) (*gqlmodel.ApiSubscriptionInfo, error) {
	app, err := loadEdge(ctx, sub.Edges.OwnerOrErr, sub.QueryOwner().Only)
	if err != nil {
		return nil, fmt.Errorf("api subscription %d: loading owner application: %w", sub.ID, err)
	}
	zone, team, group, err := loadApplicationChain(ctx, app)
	if err != nil {
		return nil, fmt.Errorf("api subscription %d: %w", sub.ID, err)
	}
	return mapApiSubscriptionInfo(sub, app, zone, team, group), nil
}

// loadEventSubscriptionInfo loads the full owner chain for an event subscription and maps it to EventSubscriptionInfo.
func loadEventSubscriptionInfo(ctx context.Context, sub *ent.EventSubscription) (*gqlmodel.EventSubscriptionInfo, error) {
	app, zone, team, group, err := loadOwnerChain(ctx, sub.QueryOwner())
	if err != nil {
		return nil, fmt.Errorf("event subscription %d: %w", sub.ID, err)
	}
	return mapEventSubscriptionInfo(sub, app, zone, team, group), nil
}

// loadFileSubscriptionInfo loads the full owner chain for a file subscription and maps it to FileSubscriptionInfo.
func loadFileSubscriptionInfo(ctx context.Context, sub *ent.FileSubscription) (*gqlmodel.FileSubscriptionInfo, error) {
	app, zone, team, group, err := loadOwnerChain(ctx, sub.QueryOwner())
	if err != nil {
		return nil, fmt.Errorf("file subscription %d: %w", sub.ID, err)
	}
	return mapFileSubscriptionInfo(sub, app, zone, team, group), nil
}

// loadFileExposureInfo loads the full owner chain for a file exposure and maps it to FileExposureInfo.
func loadFileExposureInfo(ctx context.Context, exposure *ent.FileExposure) (*gqlmodel.FileExposureInfo, error) {
	app, zone, team, group, err := loadOwnerChain(ctx, exposure.QueryOwner())
	if err != nil {
		return nil, fmt.Errorf("file exposure %d: %w", exposure.ID, err)
	}
	return mapFileExposureInfo(exposure, app, zone, team, group), nil
}

// loadApiExposureInfo loads the full owner chain for an API exposure and maps it to ApiExposureInfo.
func loadApiExposureInfo(ctx context.Context, exposure *ent.ApiExposure) (*gqlmodel.ApiExposureInfo, error) {
	app, err := loadEdge(ctx, exposure.Edges.OwnerOrErr, exposure.QueryOwner().Only)
	if err != nil {
		return nil, fmt.Errorf("api exposure %d: loading owner application: %w", exposure.ID, err)
	}
	zone, team, group, err := loadApplicationChain(ctx, app)
	if err != nil {
		return nil, fmt.Errorf("api exposure %d: %w", exposure.ID, err)
	}
	return mapApiExposureInfo(exposure, app, zone, team, group), nil
}

// loadEventExposureInfo loads the full owner chain for an event exposure and maps it to EventExposureInfo.
func loadEventExposureInfo(ctx context.Context, exposure *ent.EventExposure) (*gqlmodel.EventExposureInfo, error) {
	app, zone, team, group, err := loadOwnerChain(ctx, exposure.QueryOwner())
	if err != nil {
		return nil, fmt.Errorf("event exposure %d: %w", exposure.ID, err)
	}
	return mapEventExposureInfo(exposure, app, zone, team, group), nil
}

// loadAgenticSubscriptionInfo loads the full owner chain for an agentic subscription and maps it to AgenticSubscriptionInfo.
func loadAgenticSubscriptionInfo(ctx context.Context, sub *ent.AgenticSubscription) (*gqlmodel.AgenticSubscriptionInfo, error) {
	app, zone, team, group, err := loadOwnerChain(ctx, sub.QueryOwner())
	if err != nil {
		return nil, fmt.Errorf("agentic subscription %d: %w", sub.ID, err)
	}
	return mapAgenticSubscriptionInfo(sub, app, zone, team, group), nil
}

// loadAgenticExposureInfo loads the full owner chain for an agentic exposure and maps it to AgenticExposureInfo.
func loadAgenticExposureInfo(ctx context.Context, exposure *ent.AgenticExposure) (*gqlmodel.AgenticExposureInfo, error) {
	app, zone, team, group, err := loadOwnerChain(ctx, exposure.QueryOwner())
	if err != nil {
		return nil, fmt.Errorf("agentic exposure %d: %w", exposure.ID, err)
	}
	return mapAgenticExposureInfo(exposure, app, zone, team, group), nil
}

func loadApplicationInfo(ctx context.Context, app *ent.Application) (*gqlmodel.ApplicationInfo, error) {
	zone, team, group, err := loadApplicationChain(ctx, app)
	if err != nil {
		return nil, err
	}
	return mapApplicationInfo(app, zone, team, group), nil
}
