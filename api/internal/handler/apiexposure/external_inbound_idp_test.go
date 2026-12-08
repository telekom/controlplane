// Copyright 2026 Deutsche Telekom IT GmbH
//
// SPDX-License-Identifier: Apache-2.0

package apiexposure

import (
	apiapi "github.com/telekom/controlplane/api/api/v1"
	"github.com/telekom/controlplane/api/internal/handler/util"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
)

var _ = Describe("External inbound IdP exposure policy", func() {
	optIn, optOut := true, false
	accepting := util.ExternalInboundIdpExposure{
		Zone: "zone-a", ZoneFeatureEnabled: true, ZoneAllowedByDefault: true, Visibility: apiapi.VisibilityZone,
	}
	withVisibility := func(exposure util.ExternalInboundIdpExposure, visibility apiapi.Visibility) util.ExternalInboundIdpExposure {
		exposure.Visibility = visibility
		return exposure
	}

	DescribeTable("accepts",
		func(exposure util.ExternalInboundIdpExposure) {
			Expect(externalInboundIdpExposureMustBeValid(exposure)).To(Succeed())
		},
		Entry("an exposure with visibility Zone that follows an accepting zone default", accepting),
		Entry("an exposure with visibility World that opts out of an accepting zone default",
			util.ExternalInboundIdpExposure{
				Zone: "zone-a", ZoneFeatureEnabled: true, ZoneAllowedByDefault: true,
				OptIn: &optOut, Visibility: apiapi.VisibilityWorld,
			}),
		Entry("an exposure with visibility World in a zone whose default does not accept",
			util.ExternalInboundIdpExposure{Zone: "zone-a", ZoneFeatureEnabled: true, Visibility: apiapi.VisibilityWorld}),
		Entry("an exposure with visibility World that follows an accepting default in a zone without the feature",
			util.ExternalInboundIdpExposure{Zone: "zone-a", ZoneAllowedByDefault: true, Visibility: apiapi.VisibilityWorld}),
	)

	DescribeTable("blocks",
		func(exposure util.ExternalInboundIdpExposure, message string) {
			Expect(externalInboundIdpExposureMustBeValid(exposure)).To(MatchError(message))
		},
		Entry("an exposure that opts in, in a zone without the feature",
			util.ExternalInboundIdpExposure{Zone: "zone-a", OptIn: &optIn, Visibility: apiapi.VisibilityZone},
			`the API opts in to external inbound identity providers, but zone "zone-a" does not support them`),
		Entry("an exposure with visibility World that follows an accepting zone default",
			withVisibility(accepting, apiapi.VisibilityWorld),
			`the API accepts external inbound identity providers, but only APIs with visibility "Zone" can accept them`),
		Entry("an exposure with visibility Enterprise that follows an accepting zone default",
			withVisibility(accepting, apiapi.VisibilityEnterprise),
			`the API accepts external inbound identity providers, but only APIs with visibility "Zone" can accept them`),
		Entry("an exposure with provider failover that follows an accepting zone default",
			util.ExternalInboundIdpExposure{
				Zone: "zone-a", ZoneFeatureEnabled: true, ZoneAllowedByDefault: true,
				Visibility: apiapi.VisibilityZone, ProviderFailover: true,
			},
			`the API accepts external inbound identity providers, but it uses provider failover`),
	)
})
