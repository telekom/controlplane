// Copyright 2026 Deutsche Telekom IT GmbH
//
// SPDX-License-Identifier: Apache-2.0

package util

import (
	adminapi "github.com/telekom/controlplane/admin/api/v1"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
)

var _ = Describe("External inbound IdP", func() {
	optIn, optOut := true, false

	DescribeTable("an exposure accepts external inbound identity providers",
		func(exposure ExternalInboundIdpExposure, accepts bool) {
			Expect(exposure.AcceptsExternalInboundIdps()).To(Equal(accepts))
		},
		Entry("when it follows an accepting zone default",
			ExternalInboundIdpExposure{ZoneFeatureEnabled: true, ZoneAllowedByDefault: true}, true),
		Entry("not when it follows a zone default that does not accept",
			ExternalInboundIdpExposure{ZoneFeatureEnabled: true}, false),
		Entry("not when it follows an accepting zone default in a zone without the feature",
			ExternalInboundIdpExposure{ZoneAllowedByDefault: true}, false),
		Entry("when it opts in although the zone default does not accept",
			ExternalInboundIdpExposure{ZoneFeatureEnabled: true, OptIn: &optIn}, true),
		Entry("not when it opts out although the zone default accepts",
			ExternalInboundIdpExposure{ZoneFeatureEnabled: true, ZoneAllowedByDefault: true, OptIn: &optOut}, false),
	)

	Context("zone feature", func() {
		enabled := adminapi.Feature{Name: adminapi.FeatureExternalInboundIdp, Enabled: true}
		disabled := adminapi.Feature{Name: adminapi.FeatureExternalInboundIdp, Enabled: false}

		newZone := func(zoneFeatures []adminapi.Feature, defaultPresetFeatures ...adminapi.Feature) *adminapi.Zone {
			zone := &adminapi.Zone{}
			zone.Name = "zone-a"
			zone.Spec.Features = zoneFeatures
			zone.Spec.Presets = []adminapi.Preset{
				{Name: "default", Type: adminapi.GatewayTypeAPI, Default: true, Features: defaultPresetFeatures},
				{Name: "custom", Type: adminapi.GatewayTypeAPI, Features: []adminapi.Feature{enabled}},
			}
			return zone
		}

		DescribeTable("is read from the default API preset",
			func(zone *adminapi.Zone, featureEnabled bool) {
				Expect(ExternalInboundIdpFeatureEnabled(zone)).To(Equal(featureEnabled))
			},
			Entry("enabled on the default preset", newZone(nil, enabled), true),
			Entry("enabled zone-wide and inherited by the default preset", newZone([]adminapi.Feature{enabled}), true),
			Entry("enabled only on another preset", newZone(nil), false),
			Entry("enabled zone-wide but disabled on the default preset", newZone([]adminapi.Feature{enabled}, disabled), false),
		)

		It("fails for a zone without a default API preset", func() {
			zone := newZone(nil, enabled)
			zone.Spec.Presets = []adminapi.Preset{{Name: "ai", Type: adminapi.GatewayTypeAI, Default: true}}

			_, err := ExternalInboundIdpFeatureEnabled(zone)
			Expect(err).To(MatchError(ContainSubstring(
				`zone "zone-a" cannot be checked for external inbound identity provider support`,
			)))
		})
	})
})
