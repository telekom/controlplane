// Copyright 2025 Deutsche Telekom IT GmbH
//
// SPDX-License-Identifier: Apache-2.0

package apisubscription

import (
	"context"
	"fmt"
	"net/url"

	"github.com/go-logr/logr"
	openapi_types "github.com/oapi-codegen/runtime/types"

	adminv1 "github.com/telekom/controlplane/admin/api/v1"
	apiv1 "github.com/telekom/controlplane/api/api/v1"
	applicationv1 "github.com/telekom/controlplane/application/api/v1"
	approvalv1 "github.com/telekom/controlplane/approval/api/v1"
	"github.com/telekom/controlplane/common-server/pkg/store"
	ctypes "github.com/telekom/controlplane/common/pkg/types"
	"github.com/telekom/controlplane/discovery-server/internal/api"
	"github.com/telekom/controlplane/discovery-server/internal/mapper"
	"github.com/telekom/controlplane/discovery-server/internal/mapper/status"
	"github.com/telekom/controlplane/discovery-server/internal/pagination"
	sstore "github.com/telekom/controlplane/discovery-server/pkg/store"
)

// MapResponse maps an ApiSubscription CRD to an ApiSubscriptionResponse,
// resolving cross-resource references (Zone, Application, Approval) from stores.
func MapResponse(ctx context.Context, in *apiv1.ApiSubscription, stores *sstore.Stores) api.ApiSubscriptionResponse {
	resp := api.ApiSubscriptionResponse{
		Name:     mapper.MakeApiName(in, in.Spec.ApiBasePath),
		BasePath: in.Spec.ApiBasePath,
		Zone:     in.Spec.Zone.Name,
		Status:   status.MapStatus(in.GetConditions(), in.GetGeneration()),
	}

	mapSecurity(in, &resp)
	mapFailover(ctx, in, &resp, stores.ZoneStore)
	mapGatewayUrl(ctx, in, &resp, stores.ZoneStore)
	mapTeamAndApplication(ctx, in, &resp, stores.ApplicationStore)
	mapApproval(ctx, in, &resp, stores.ApprovalStore)

	return resp
}

func mapSecurity(in *apiv1.ApiSubscription, out *api.ApiSubscriptionResponse) {
	if in.Spec.Security == nil || in.Spec.Security.M2M == nil {
		return
	}

	m2m := in.Spec.Security.M2M
	hasClientCredentials := m2m.Client != nil && m2m.Client.ClientId != ""

	// Mirrors the gateway rule: username/password with a grant type belong to the external IDP token request.
	if m2m.Basic != nil && !hasClientCredentials && len(m2m.Scopes) == 0 && m2m.GrantType == "" {
		basicAuth := api.BasicAuth{
			Username: m2m.Basic.Username,
			Password: m2m.Basic.Password,
		}
		out.Security = api.SubscriberSecurity{}
		out.Security.FromBasicAuth(basicAuth) //nolint:errcheck,gosec // union setter only fails on JSON marshal of simple struct
		return
	}

	oauth2 := api.OAuth2{}
	if hasClientCredentials {
		oauth2.ClientId = m2m.Client.ClientId
		oauth2.ClientSecret = m2m.Client.ClientSecret
	}
	if m2m.Basic != nil {
		oauth2.Username = m2m.Basic.Username
		oauth2.Password = m2m.Basic.Password
	}
	if len(m2m.Scopes) > 0 {
		oauth2.Scopes = m2m.Scopes
	}
	oauth2.GrantType = string(m2m.GrantType)
	if m2m.TokenRequest != "" {
		oauth2.TokenRequest = mapper.TokenRequestCRDToAPI(m2m.TokenRequest)
	}

	if hasClientCredentials || m2m.Basic != nil || len(m2m.Scopes) > 0 {
		out.Security = api.SubscriberSecurity{}
		out.Security.FromOAuth2(oauth2) //nolint:errcheck,gosec // union setter only fails on JSON marshal of simple struct
	}
}

func mapFailover(ctx context.Context, in *apiv1.ApiSubscription, out *api.ApiSubscriptionResponse, zoneStore store.ObjectStore[*adminv1.Zone]) {
	if in.Spec.Traffic.Failover == nil || !in.Spec.Traffic.Failover.Enabled {
		return
	}
	if len(in.Status.FailoverRoutes) == 0 {
		return
	}

	nsByZone, err := zonesByStatusNamespace(ctx, in.Status.FailoverRoutes, zoneStore)
	if err != nil {
		// Failover is best-effort; the subscription is returned without it.
		logr.FromContextOrDiscard(ctx).Error(err, "Failed to resolve failover zones, omitting failover", "failoverRoutes", len(in.Status.FailoverRoutes))
		return
	}

	failover := make(api.SubscriptionFailover, 0, len(in.Status.FailoverRoutes))
	for _, routeRef := range in.Status.FailoverRoutes {
		zone, ok := nsByZone[routeRef.Namespace]
		if !ok {
			continue
		}
		entry := struct {
			GatewayUrl string `json:"gatewayUrl,omitempty,omitzero"`
			Zone       string `json:"zone,omitempty,omitzero"`
		}{
			Zone:       zone.GetName(),
			GatewayUrl: joinURL(gatewayBaseUrl(zone, true), in.Spec.ApiBasePath),
		}
		failover = append(failover, entry)
	}
	out.Failover = failover
}

// zonesByStatusNamespace queries each distinct route namespace and drains its results.
func zonesByStatusNamespace(ctx context.Context, routes []ctypes.ObjectRef, zoneStore store.ObjectStore[*adminv1.Zone]) (map[string]*adminv1.Zone, error) {
	zonesByNamespace := make(map[string]*adminv1.Zone, len(routes))
	queried := make(map[string]struct{}, len(routes))
	for _, route := range routes {
		if _, done := queried[route.Namespace]; done {
			continue
		}
		queried[route.Namespace] = struct{}{}
		opts := store.NewListOpts()
		opts.Filters = []store.Filter{{Path: "status.namespace", Op: store.OpEqual, Value: route.Namespace}}
		zones, err := pagination.FetchAll(ctx, zoneStore, opts)
		if err != nil {
			return nil, fmt.Errorf("listing zones for namespace %q: %w", route.Namespace, err)
		}
		for _, zone := range zones {
			if zone != nil && zone.Status.Namespace == route.Namespace {
				zonesByNamespace[route.Namespace] = zone
			}
		}
	}
	return zonesByNamespace, nil
}

func mapGatewayUrl(ctx context.Context, in *apiv1.ApiSubscription, out *api.ApiSubscriptionResponse, zoneStore store.ObjectStore[*adminv1.Zone]) {
	zone, err := zoneStore.Get(ctx, in.Spec.Zone.Namespace, in.Spec.Zone.Name)
	if err != nil || zone == nil {
		return
	}

	out.GatewayUrl = joinURL(gatewayBaseUrl(zone, in.HasFailover()), in.Spec.ApiBasePath)
}

func mapTeamAndApplication(ctx context.Context, in *apiv1.ApiSubscription, out *api.ApiSubscriptionResponse, appStore store.ObjectStore[*applicationv1.Application]) {
	appRef := in.Spec.Requestor.Application
	app, err := appStore.Get(ctx, appRef.Namespace, appRef.Name)
	if err != nil || app == nil {
		// Best effort — fill what we can from the namespace.
		nsInfo := mapper.ParseNamespace(in.GetNamespace())
		out.Team = api.TeamRef{
			Hub:  nsInfo.Group,
			Name: nsInfo.Team,
		}
		out.Application = api.ApplicationRef{
			Name: appRef.Name,
		}
		return
	}

	nsInfo := mapper.ParseNamespace(app.GetNamespace())
	out.Team = api.TeamRef{
		Hub:   nsInfo.Group,
		Name:  nsInfo.Team,
		Email: openapi_types.Email(app.Spec.TeamEmail),
	}
	out.Application = api.ApplicationRef{
		Name: app.GetName(),
		Icto: mapper.ExternalId(app.Spec.ExternalIds, mapper.IctoScheme),
	}
}

func mapApproval(ctx context.Context, in *apiv1.ApiSubscription, out *api.ApiSubscriptionResponse, approvalStore store.ObjectStore[*approvalv1.Approval]) {
	if in.Status.Approval == nil {
		return
	}

	approval, err := approvalStore.Get(ctx, in.Status.Approval.Namespace, in.Status.Approval.Name)
	if err != nil || approval == nil {
		return
	}

	out.Approval = api.Approval{
		Status: string(approval.Spec.State),
	}

	// Add the latest decision details if available.
	if len(approval.Spec.Decisions) > 0 {
		latest := approval.Spec.Decisions[len(approval.Spec.Decisions)-1]
		out.Approval.Decider = latest.Email
		out.Approval.Comment = latest.Comment
	}
}

func joinURL(base, path string) string {
	if base == "" {
		return ""
	}
	joined, err := url.JoinPath(base, path)
	if err != nil {
		return ""
	}
	return joined
}

// gatewayBaseUrl returns the appropriate gateway base URL for a zone.
func gatewayBaseUrl(zone *adminv1.Zone, failover bool) string {
	var preset *adminv1.Preset
	var err error
	if failover {
		preset, err = zone.Spec.SelectPreset(adminv1.GatewayTypeAPI, adminv1.FeatureConsumerFailover)
	} else {
		preset, err = zone.Spec.GetDefaultPreset()
	}
	if err != nil {
		return ""
	}
	return preset.GetDefaultURL()
}
