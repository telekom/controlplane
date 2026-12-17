// Copyright 2026 Deutsche Telekom IT GmbH
//
// SPDX-License-Identifier: Apache-2.0

package apisubscription

import (
	adminv1 "github.com/telekom/controlplane/admin/api/v1"
	apiapi "github.com/telekom/controlplane/api/api/v1"
	"github.com/telekom/controlplane/api/internal/handler/util"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
)

var _ = Describe("External inbound IdP subscription policy", func() {
	zone := externalInboundIdpZone{Name: "zone-a", FeatureEnabled: true, Allowlist: []string{"partner-a", "partner-b"}}

	Context("zone trust", func() {
		DescribeTable("accepts",
			func(subZone externalInboundIdpZone, idpNames []string) {
				untrusted, err := externalInboundIdpsMustBeTrusted(subZone, idpNames)
				Expect(err).NotTo(HaveOccurred())
				Expect(untrusted).To(BeEmpty())
			},
			Entry("allowlisted IdPs", zone, []string{"partner-a", "partner-b"}),
			Entry("a subscription without IdPs in a zone without the feature", externalInboundIdpZone{Name: "zone-a"}, nil),
		)

		DescribeTable("blocks and returns only the untrusted IdPs for",
			func(subZone externalInboundIdpZone, idpNames, expectedUntrusted []string, message string) {
				untrusted, err := externalInboundIdpsMustBeTrusted(subZone, idpNames)
				Expect(err).To(MatchError(message))
				Expect(untrusted).To(Equal(expectedUntrusted))
			},
			Entry("a subscriber zone without the feature",
				externalInboundIdpZone{Name: "zone-a", Allowlist: []string{"partner-a"}},
				[]string{"partner-a", "partner-b"}, []string{"partner-a", "partner-b"},
				`zone "zone-a" does not support external inbound identity providers`),
			Entry("an IdP the subscriber zone does not allow",
				zone, []string{"partner-a", "partner-c"}, []string{"partner-c"},
				`zone "zone-a" does not allow external inbound identity provider "partner-c"`),
			Entry("several IdPs the subscriber zone does not allow",
				zone, []string{"partner-c", "partner-a", "partner-d"}, []string{"partner-c", "partner-d"},
				`zone "zone-a" does not allow external inbound identity providers "partner-c", "partner-d"`),
		)
	})

	Context("exposure acceptance", func() {
		optIn, optOut := true, false

		DescribeTable("accepts",
			func(exposure util.ExternalInboundIdpExposure, idpNames []string) {
				Expect(externalInboundIdpsMustBeAccepted(exposure, idpNames)).To(Succeed())
			},
			Entry("an exposure that follows an accepting zone default",
				util.ExternalInboundIdpExposure{ZoneFeatureEnabled: true, ZoneAllowedByDefault: true}, []string{"partner-a"}),
			Entry("an exposure that opts in although the zone default does not accept",
				util.ExternalInboundIdpExposure{ZoneFeatureEnabled: true, OptIn: &optIn}, []string{"partner-a"}),
			Entry("a subscription without IdPs on an exposure that does not accept them",
				util.ExternalInboundIdpExposure{Visibility: apiapi.VisibilityWorld}, nil),
		)

		DescribeTable("blocks",
			func(exposure util.ExternalInboundIdpExposure) {
				err := externalInboundIdpsMustBeAccepted(exposure, []string{"partner-a"})
				Expect(err).To(MatchError("the API does not accept external inbound identity providers"))
			},
			Entry("an exposure without an opt-in in a zone whose default does not accept",
				util.ExternalInboundIdpExposure{ZoneFeatureEnabled: true}),
			Entry("an exposure that opts out although the zone default accepts",
				util.ExternalInboundIdpExposure{ZoneFeatureEnabled: true, ZoneAllowedByDefault: true, OptIn: &optOut}),
		)
	})

	It("reads the subscriber zone's feature from its default API preset", func() {
		zone := &adminv1.Zone{}
		zone.Name = "zone-a"
		zone.Spec.Presets = []adminv1.Preset{{
			Name: "default", Type: adminv1.GatewayTypeAPI, Default: true,
			Features: []adminv1.Feature{{Name: adminv1.FeatureExternalInboundIdp, Enabled: true}},
		}}

		Expect(externalInboundIdpZoneOf(zone)).To(Equal(externalInboundIdpZone{Name: "zone-a", FeatureEnabled: true}))
	})
})
