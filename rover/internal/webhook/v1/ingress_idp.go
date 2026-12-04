// Copyright 2026 Deutsche Telekom IT GmbH
//
// SPDX-License-Identifier: Apache-2.0

package v1

import (
	"fmt"

	"k8s.io/apimachinery/pkg/util/validation/field"

	adminv1 "github.com/telekom/controlplane/admin/api/v1"
	cerrors "github.com/telekom/controlplane/common/pkg/errors"
	roverv1 "github.com/telekom/controlplane/rover/api/v1"
)

// The ingress IdP rules run on this shape instead of the Rover YAML types, so a change of the
// public YAML layout only changes the translation functions below.

// pathValue is a value together with the path of the YAML field it was written in.
type pathValue struct {
	Value string
	Path  *field.Path
}

// exposureIngressIdps lists the inbound identity providers of an API exposure.
type exposureIngressIdps struct {
	// Path points to the list itself.
	Path  *field.Path
	Names []pathValue
}

// subscriptionIngressIdp is the inbound identity provider and client ID an API subscription uses.
// Either value may be empty; its path still points to the field the user must set.
type subscriptionIngressIdp struct {
	Name     pathValue
	ClientId pathValue
}

// exposureIngressIdpsOf returns nil when the exposure configures no inbound identity provider.
// The public YAML layout has no inbound identity provider fields yet, so it always returns nil.
func exposureIngressIdpsOf(_ *roverv1.ApiExposure, _ *field.Path) *exposureIngressIdps {
	return nil
}

// subscriptionIngressIdpOf returns nil when the subscription names neither an inbound identity
// provider nor a client ID. The public YAML layout has no such fields yet, so it always returns nil.
func subscriptionIngressIdpOf(_ *roverv1.ApiSubscription, _ *field.Path) *subscriptionIngressIdp {
	return nil
}

// validateIngressIdps checks the inbound identity provider rules that need no target exposure.
// Checks against the subscribed exposure run in the API subscription controller.
func validateIngressIdps(valErr *cerrors.ValidationError, rover *roverv1.Rover, zone *adminv1.Zone) {
	for i := range rover.Spec.Exposures {
		exposure := rover.Spec.Exposures[i].Api
		if exposure == nil {
			continue
		}
		apiPath := field.NewPath("spec").Child("exposures").Index(i).Child("api")
		validateExposureIngressIdps(valErr, zone, exposure, apiPath, exposureIngressIdpsOf(exposure, apiPath))
	}

	for i := range rover.Spec.Subscriptions {
		sub := rover.Spec.Subscriptions[i].Api
		if sub == nil {
			continue
		}
		apiPath := field.NewPath("spec").Child("subscriptions").Index(i).Child("api")
		validateSubscriptionIngressIdp(valErr, sub, apiPath, subscriptionIngressIdpOf(sub, apiPath))
	}
}

func validateExposureIngressIdps(valErr *cerrors.ValidationError, zone *adminv1.Zone, exposure *roverv1.ApiExposure, apiPath *field.Path, idps *exposureIngressIdps) {
	if idps == nil {
		return
	}

	if len(idps.Names) != 1 {
		valErr.AddInvalidError(idps.Path, len(idps.Names), "exactly one inbound identity provider is required")
	}

	// audit:ignore 12-webhook-validation-prefer-cel/cel-expressible the CRD has no inbound IdP field yet.
	// These rules move to CEL when the public YAML layout adds it.
	if exposure.Visibility != roverv1.VisibilityZone {
		valErr.AddInvalidError(apiPath.Child("visibility"), exposure.Visibility,
			fmt.Sprintf("an exposure with an inbound identity provider must have visibility %q", roverv1.VisibilityZone))
	}

	if exposure.Approval.Strategy == roverv1.ApprovalStrategyAuto {
		valErr.AddInvalidError(apiPath.Child("approval").Child("strategy"), exposure.Approval.Strategy,
			fmt.Sprintf("an exposure with an inbound identity provider must not use approval strategy %q", roverv1.ApprovalStrategyAuto))
	}

	if len(exposure.Approval.TrustedTeams) > 0 {
		valErr.AddInvalidError(apiPath.Child("approval").Child("trustedTeams"), len(exposure.Approval.TrustedTeams),
			"an exposure with an inbound identity provider must not have trusted teams")
	}

	if exposure.Traffic != nil && exposure.Traffic.HasFailover() {
		valErr.AddInvalidError(apiPath.Child("traffic").Child("failover"), exposure.Traffic.Failover.Zones,
			"an exposure with an inbound identity provider must not use provider failover")
	}

	audPath := apiPath.Child("security").Child("m2m").Child("claims").Child("aud")
	audMessage := fmt.Sprintf("an exposure with an inbound identity provider must take the audience from %q or %q",
		roverv1.ClaimValueFromProviderClientId, roverv1.ClaimValueFromBasePath)
	switch aud := exposureAudience(exposure); {
	case aud == nil:
		valErr.AddRequiredError(audPath, audMessage)
	case aud.ValueFrom != roverv1.ClaimValueFromProviderClientId && aud.ValueFrom != roverv1.ClaimValueFromBasePath:
		valErr.AddInvalidError(audPath, *aud, audMessage)
	}

	validateZoneSupportsIngressIdp(valErr, zone, idps.Path)
}

func exposureAudience(exposure *roverv1.ApiExposure) *roverv1.Claim {
	if !exposure.HasM2M() || exposure.Security.M2M.Claims == nil {
		return nil
	}
	return exposure.Security.M2M.Claims.Aud
}

// validateZoneSupportsIngressIdp checks the zone's default API preset, because routes always use it.
func validateZoneSupportsIngressIdp(valErr *cerrors.ValidationError, zone *adminv1.Zone, path *field.Path) {
	preset, err := zone.Spec.GetDefaultPreset()
	if err != nil {
		valErr.AddInvalidError(path, zone.Name,
			fmt.Sprintf("zone %q cannot be checked for inbound identity provider support because its gateway configuration is invalid: %v",
				zone.Name, err))
		return
	}
	if !zone.Spec.PresetSupportsFeatures(preset, adminv1.FeatureCustomIngressIdp) {
		valErr.AddInvalidError(path, zone.Name,
			fmt.Sprintf("zone %q does not support inbound identity providers. Remove the inbound identity provider or select a different zone",
				zone.Name))
	}
}

func validateSubscriptionIngressIdp(valErr *cerrors.ValidationError, sub *roverv1.ApiSubscription, apiPath *field.Path, idp *subscriptionIngressIdp) {
	if idp == nil {
		return
	}

	hasName := idp.Name.Value != ""
	hasClientId := idp.ClientId.Value != ""
	switch {
	case hasName && !hasClientId:
		valErr.AddRequiredError(idp.ClientId.Path, "a client ID is required when an inbound identity provider is named")
	case !hasName && hasClientId:
		valErr.AddRequiredError(idp.Name.Path, "an inbound identity provider is required when a client ID is set")
	}

	// The rover-server input mapper expands the application-level failoverEnabled flag to every API
	// subscription, so this checks the effective setting and covers both ways of enabling failover.
	if hasName && sub.Traffic.Failover != nil && sub.Traffic.Failover.Enabled {
		valErr.AddInvalidError(apiPath.Child("traffic").Child("failover").Child("enabled"), true,
			fmt.Sprintf("subscription %q uses inbound identity provider %q. Failover is not supported for subscriptions "+
				"with an inbound identity provider. failoverEnabled enables failover on every API subscription, "+
				"so it cannot be set while %q uses an inbound identity provider",
				sub.BasePath, idp.Name.Value, sub.BasePath))
	}
}
