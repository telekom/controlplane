// Copyright 2025 Deutsche Telekom IT GmbH
//
// SPDX-License-Identifier: Apache-2.0

package apisubscription

import (
	"context"
	"fmt"
	"slices"
	"strings"

	"github.com/pkg/errors"
	"sigs.k8s.io/controller-runtime/pkg/log"

	adminv1 "github.com/telekom/controlplane/admin/api/v1"
	apiapi "github.com/telekom/controlplane/api/api/v1"
	"github.com/telekom/controlplane/api/internal/handler/util"
	cclient "github.com/telekom/controlplane/common/pkg/client"
	"github.com/telekom/controlplane/common/pkg/condition"
	gatewayapi "github.com/telekom/controlplane/gateway/api/v1"
)

// ApiMustExist checks if the ApiSubscription has a corresponding active Api.
// If not, it sets appropriate conditions on the ApiSubscription and cleans up child resources.
func ApiMustExist(ctx context.Context, apiSub *apiapi.ApiSubscription) (*apiapi.Api, error) {
	logger := log.FromContext(ctx)
	scopedClient := cclient.ClientFromContextOrDie(ctx)

	found, api, err := util.FindActiveAPI(ctx, apiSub.Spec.ApiBasePath)
	if err != nil {
		return nil, err
	}
	if !found {
		apiSub.SetCondition(condition.NewNotReadyCondition(condition.ReasonPreconditionNotMet,
			fmt.Sprintf("API %q is not registered. Cannot provision ApiSubscription", apiSub.Spec.ApiBasePath)),
		)
		msg := fmt.Sprintf("API %q is not registered. ApiExposure will be automatically processed, when the API is registered and exposed", apiSub.Spec.ApiBasePath)
		apiSub.SetCondition(condition.NewBlockedCondition(msg))

		deleted, err := scopedClient.Cleanup(ctx, &gatewayapi.ConsumeRouteList{}, cclient.OwnedBy(apiSub))
		if err != nil {
			return nil, errors.Wrapf(err,
				"Unable to cleanup consumeroutes for Apisubscription: %s in namespace: %s", apiSub.GetName(), apiSub.GetNamespace())
		}
		logger.Info("🧹 No active API found. Cleaning up Consumer of ApiSubscription", "basePath", apiSub.Spec.ApiBasePath, "deleted", deleted)
		apiSub.Status.ActiveScopes = nil
	}

	return api, nil
}

func ApiExposureMustExist(ctx context.Context, apiSub *apiapi.ApiSubscription) (*apiapi.ApiExposure, error) {
	logger := log.FromContext(ctx)
	scopedClient := cclient.ClientFromContextOrDie(ctx)

	found, apiExp, err := util.FindActiveAPIExposure(ctx, apiSub.Spec.ApiBasePath)
	if err != nil {
		return nil, err
	}
	if !found {
		logger.Info("no active ApiExposure found", "basePath", apiSub.Spec.ApiBasePath)
		apiSub.SetCondition(condition.NewNotReadyCondition(condition.ReasonPreconditionNotMet,
			fmt.Sprintf("API %q is not exposed. Cannot provision ApiSubscription", apiSub.Spec.ApiBasePath)),
		)
		msg := fmt.Sprintf("API %q is not exposed. ApiSubscription will be automatically processed, when the API is exposed", apiSub.Spec.ApiBasePath)
		apiSub.SetCondition(condition.NewBlockedCondition(msg))

		// clean up consumeRoute subresource
		deleted, err := scopedClient.Cleanup(ctx, &gatewayapi.ConsumeRouteList{}, cclient.OwnedBy(apiSub))
		if err != nil {
			return nil, errors.Wrapf(err,
				"Unable to cleanup consumeroutes for Apisubscription: %s in namespace: %s", apiSub.GetName(), apiSub.GetNamespace())
		}
		logger.Info("🧹 No active API-Exposure found. Cleaning up Consumer of ApiSubscription", "basePath", apiSub.Spec.ApiBasePath, "deleted", deleted)
		apiSub.Status.ActiveScopes = nil
	}

	return apiExp, nil
}

// ApiVisibilityMustBeValid checks if the ApiSubscription is valid for the given ApiExposure visibility
func ApiVisibilityMustBeValid(ctx context.Context, apiExposure *apiapi.ApiExposure, apiSubscription *apiapi.ApiSubscription) (bool, error) {
	scopedClient := cclient.ClientFromContextOrDie(ctx)
	logger := log.FromContext(ctx)

	exposureVisibility := apiExposure.Spec.Visibility

	// any subscription is valid for a WORLD exposure
	if exposureVisibility == apiapi.VisibilityWorld {
		return true, nil
	}

	// get the subscription zone
	subZone := &adminv1.Zone{}
	err := scopedClient.Get(ctx, apiSubscription.Spec.Zone.K8s(), subZone)
	if err != nil {
		logger.Error(err, "unable to get zone", "name", apiSubscription.Spec.Zone.K8s())
		return false, errors.Wrapf(err, "Zone '%s' not found", apiSubscription.Spec.Zone.GetName())
	}

	// only same zone
	if exposureVisibility == apiapi.VisibilityZone {
		if apiExposure.Spec.Zone.GetName() != subZone.GetName() {
			logger.Info(fmt.Sprintf("Exposure visibility is ZONE and it doesnt match the subscription zone '%s'", subZone.GetName()))
			return false, nil
		}
	}

	// only enterprise zones
	if exposureVisibility == apiapi.VisibilityEnterprise {
		if subZone.Spec.Visibility != adminv1.ZoneVisibilityEnterprise {
			logger.Info(fmt.Sprintf("Api is exposed with visibility '%s', but subscriptions is from zone with visibility '%s'", apiapi.VisibilityEnterprise, subZone.Spec.Visibility))
			return false, nil
		}
	}
	return true, nil
}

// externalInboundIdpZone is the subscriber's zone. Its gateway validates the external token, so its
// feature and allowlist decide which identity providers the subscription can use.
type externalInboundIdpZone struct {
	Name           string
	FeatureEnabled bool
	// Allowlist holds the allowlisted identity providers that exist in the environment, so a deleted
	// identity provider counts as not allowed.
	Allowlist []string
}

// externalInboundIdpZoneOf reads the external inbound identity provider settings of the subscriber's
// zone. The zone has no allowlist field yet, so the allowlist stays empty.
func externalInboundIdpZoneOf(zone *adminv1.Zone) (externalInboundIdpZone, error) {
	featureEnabled, err := util.ExternalInboundIdpFeatureEnabled(zone)
	if err != nil {
		return externalInboundIdpZone{}, err
	}
	return externalInboundIdpZone{Name: zone.Name, FeatureEnabled: featureEnabled}, nil
}

// externalInboundIdpsMustBeTrusted checks the external inbound identity providers an ApiSubscription
// names against the subscriber's zone. A violation blocks the subscription and returns the untrusted
// identity providers whose access must be removed; valid external identity providers on the
// subscription and the zone's identity provider keep working. Check it before
// externalInboundIdpsMustBeAccepted, whose violations keep the access.
func externalInboundIdpsMustBeTrusted(subZone externalInboundIdpZone, idpNames []string) ([]string, error) {
	if len(idpNames) == 0 {
		return nil, nil
	}
	if !subZone.FeatureEnabled {
		return slices.Clone(idpNames), fmt.Errorf("zone %q does not support external inbound identity providers", subZone.Name)
	}

	var untrusted []string
	var formatted []string
	for _, name := range idpNames {
		if !slices.Contains(subZone.Allowlist, name) {
			untrusted = append(untrusted, name)
			formatted = append(formatted, fmt.Sprintf("%q", name))
		}
	}
	switch {
	case len(untrusted) == 1:
		return untrusted, fmt.Errorf("zone %q does not allow external inbound identity provider %s", subZone.Name, formatted[0])
	case len(untrusted) > 1:
		return untrusted, fmt.Errorf("zone %q does not allow external inbound identity providers %s", subZone.Name, strings.Join(formatted, ", "))
	}
	return nil, nil
}

// externalInboundIdpsMustBeAccepted checks that the exposure accepts subscriptions with an external
// inbound identity provider. A violation blocks the subscription and keeps its existing access. The
// exposure must be ready: the ApiExposure handler blocks an exposure that accepts external inbound
// identity providers but cannot, for example because of its visibility or provider failover.
func externalInboundIdpsMustBeAccepted(exposure util.ExternalInboundIdpExposure, idpNames []string) error {
	if len(idpNames) == 0 || exposure.AcceptsExternalInboundIdps() {
		return nil
	}
	return errors.New("the API does not accept external inbound identity providers")
}
