// Copyright 2026 Deutsche Telekom IT GmbH
//
// SPDX-License-Identifier: Apache-2.0

package v1

import (
	"fmt"
	"strings"

	"k8s.io/apimachinery/pkg/util/validation/field"

	cerrors "github.com/telekom/controlplane/common/pkg/errors"
	roverv1 "github.com/telekom/controlplane/rover/api/v1"
)

// The external inbound IdP rules run on this shape instead of the Rover YAML types, so a change of
// the public YAML layout only changes the translation functions below.

// pathValue is a value together with the path of the YAML field it was written in.
type pathValue struct {
	Value string
	Path  *field.Path
}

// exposureOptIn is an API exposure's own decision whether it accepts subscriptions with an
// external inbound identity provider. Without it, the exposure inherits the zone's default.
type exposureOptIn struct {
	Allowed bool
	Path    *field.Path
}

// subscriptionExternalInboundIdp is one external inbound identity provider of an API subscription
// and the client ID the subscriber uses there. Either value may be empty; its path still points to
// the field the user must set.
type subscriptionExternalInboundIdp struct {
	Name     pathValue
	ClientId pathValue
}

// subscriptionExternalInboundIdps lists the external inbound identity providers of an API subscription.
type subscriptionExternalInboundIdps struct {
	// Path points to the list itself.
	Path    *field.Path
	Entries []subscriptionExternalInboundIdp
}

// exposureOptInOf returns nil when the exposure inherits the zone's default.
// The public YAML layout has no such field yet, so it always returns nil.
func exposureOptInOf(_ *roverv1.ApiExposure, _ *field.Path) *exposureOptIn {
	return nil
}

// subscriptionExternalInboundIdpsOf returns nil when the subscription names no external inbound
// identity provider. The public YAML layout has no such field yet, so it always returns nil.
func subscriptionExternalInboundIdpsOf(_ *roverv1.ApiSubscription, _ *field.Path) *subscriptionExternalInboundIdps {
	return nil
}

// validateExternalInboundIdps checks the external inbound identity provider rules that read only the
// Rover. The zone's settings and the exposure's opt-in can change after the apply, so the API
// controllers check them and block the exposure or the subscription instead of rejecting the apply.
func validateExternalInboundIdps(valErr *cerrors.ValidationError, rover *roverv1.Rover) {
	for i := range rover.Spec.Exposures {
		exposure := rover.Spec.Exposures[i].Api
		if exposure == nil {
			continue
		}
		apiPath := field.NewPath("spec").Child("exposures").Index(i).Child("api")
		validateExposureOptIn(valErr, exposure, apiPath, exposureOptInOf(exposure, apiPath))
	}

	for i := range rover.Spec.Subscriptions {
		sub := rover.Spec.Subscriptions[i].Api
		if sub == nil {
			continue
		}
		apiPath := field.NewPath("spec").Child("subscriptions").Index(i).Child("api")
		validateSubscriptionExternalInboundIdps(valErr, sub, apiPath, subscriptionExternalInboundIdpsOf(sub, apiPath))
	}
}

// validateExposureOptIn checks an exposure that accepts external inbound identity providers by its
// own setting. An exposure that only inherits the zone's default is not checked here. The API
// exposure controller blocks it if it cannot accept them.
func validateExposureOptIn(valErr *cerrors.ValidationError, exposure *roverv1.ApiExposure, apiPath *field.Path, optIn *exposureOptIn) {
	if optIn == nil || !optIn.Allowed {
		return
	}

	// audit:ignore 12-webhook-validation-prefer-cel/cel-expressible the CRD has no external inbound IdP field yet.
	// These rules move to CEL when the public YAML layout adds it.
	if exposure.Visibility != roverv1.VisibilityZone {
		valErr.AddInvalidError(apiPath.Child("visibility"), exposure.Visibility,
			fmt.Sprintf("an API that accepts external inbound identity providers must have visibility %q", roverv1.VisibilityZone))
	}

	if exposure.Traffic != nil && exposure.Traffic.HasFailover() {
		valErr.AddInvalidError(apiPath.Child("traffic").Child("failover"), exposure.Traffic.Failover.Zones,
			"an API that accepts external inbound identity providers must not use provider failover")
	}
}

func validateSubscriptionExternalInboundIdps(valErr *cerrors.ValidationError, sub *roverv1.ApiSubscription, apiPath *field.Path, idps *subscriptionExternalInboundIdps) {
	if idps == nil || len(idps.Entries) == 0 {
		return
	}

	names := make([]string, 0, len(idps.Entries))
	for _, idp := range idps.Entries {
		if idp.Name.Value == "" {
			valErr.AddRequiredError(idp.Name.Path, "an external inbound identity provider name is required")
		} else {
			names = append(names, fmt.Sprintf("%q", idp.Name.Value))
		}
		if idp.ClientId.Value == "" {
			valErr.AddRequiredError(idp.ClientId.Path, "a client ID is required for each external inbound identity provider")
		}
	}

	// The rover-server input mapper expands the application-level failoverEnabled flag to every API
	// subscription, so this checks the effective setting and covers both ways of enabling failover.
	if sub.Traffic.Failover != nil && sub.Traffic.Failover.Enabled {
		uses := "an external inbound identity provider"
		switch {
		case len(names) == 1:
			uses = "external inbound identity provider " + names[0]
		case len(names) > 1:
			uses = "external inbound identity providers " + strings.Join(names, ", ")
		}
		valErr.AddInvalidError(apiPath.Child("traffic").Child("failover").Child("enabled"), true,
			fmt.Sprintf("subscription %q uses %s. Failover is not supported for subscriptions with an external "+
				"inbound identity provider. failoverEnabled enables failover on every API subscription, "+
				"so it cannot be set while %q uses an external inbound identity provider",
				sub.BasePath, uses, sub.BasePath))
	}
}
