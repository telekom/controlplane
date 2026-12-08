// Copyright 2026 Deutsche Telekom IT GmbH
//
// SPDX-License-Identifier: Apache-2.0

package util

import (
	"fmt"

	adminapi "github.com/telekom/controlplane/admin/api/v1"
	apiv1 "github.com/telekom/controlplane/api/api/v1"
)

// ExternalInboundIdpExposure is what decides whether an ApiExposure accepts subscriptions with an
// external inbound identity provider.
type ExternalInboundIdpExposure struct {
	// Zone is the name of the exposure's zone.
	Zone string
	// ZoneFeatureEnabled tells whether the exposure's zone enables the ExternalInboundIdp feature.
	ZoneFeatureEnabled bool
	// ZoneAllowedByDefault is the allowedByDefault setting of the exposure's zone.
	ZoneAllowedByDefault bool
	// OptIn is the exposure's own setting. Nil means the exposure follows the zone's default.
	OptIn            *bool
	Visibility       apiv1.Visibility
	ProviderFailover bool
}

// AcceptsExternalInboundIdps tells whether the exposure accepts subscriptions with an external inbound
// identity provider. Its own setting wins over the zone's default, which counts only where the zone
// enables the feature.
func (e ExternalInboundIdpExposure) AcceptsExternalInboundIdps() bool {
	if e.OptIn != nil {
		return *e.OptIn
	}
	return e.ZoneFeatureEnabled && e.ZoneAllowedByDefault
}

// ExternalInboundIdpFeatureEnabled tells whether the zone enables the ExternalInboundIdp feature. Only
// the zone's default API preset counts, because routes always use it.
func ExternalInboundIdpFeatureEnabled(zone *adminapi.Zone) (bool, error) {
	preset, err := zone.Spec.GetDefaultPreset()
	if err != nil {
		return false, fmt.Errorf(
			"zone %q cannot be checked for external inbound identity provider support: %w", zone.Name, err,
		)
	}
	return zone.Spec.PresetSupportsFeatures(preset, adminapi.FeatureExternalInboundIdp), nil
}
