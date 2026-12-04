// Copyright 2026 Deutsche Telekom IT GmbH
//
// SPDX-License-Identifier: Apache-2.0

package apisubscription

import (
	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
)

var _ = Describe("Ingress IdP policy", func() {
	DescribeTable("accepts",
		func(offeredIdp string, sub subscriptionIngressIdp) {
			Expect(ingressIdpMustMatch(offeredIdp, sub)).To(Succeed())
		},
		Entry("a matching IdP with a client ID", "partner-a", subscriptionIngressIdp{Name: "partner-a", ClientId: "client-1"}),
		Entry("an exposure that uses the zone's identity provider, without external identity", "", subscriptionIngressIdp{}),
	)

	DescribeTable("rejects",
		func(offeredIdp string, sub subscriptionIngressIdp, message string) {
			Expect(ingressIdpMustMatch(offeredIdp, sub)).To(MatchError(message))
		},
		Entry("a different IdP with the same client ID",
			"partner-b", subscriptionIngressIdp{Name: "partner-a", ClientId: "client-1"},
			`subscription uses inbound identity provider "partner-a", but the API accepts only tokens from inbound identity provider "partner-b"`),
		Entry("missing identity on an external exposure",
			"partner-a", subscriptionIngressIdp{},
			`the API accepts only tokens from inbound identity provider "partner-a", but the subscription names no identity provider`),
		Entry("missing identity on an external exposure with only a client ID",
			"partner-a", subscriptionIngressIdp{ClientId: "client-1"},
			`the API accepts only tokens from inbound identity provider "partner-a", but the subscription names no identity provider`),
		Entry("an IdP on an exposure that uses the zone's identity provider",
			"", subscriptionIngressIdp{Name: "partner-a", ClientId: "client-1"},
			`subscription uses inbound identity provider "partner-a", but the API accepts only tokens from the zone's identity provider`),
		Entry("a matching IdP without a client ID",
			"partner-a", subscriptionIngressIdp{Name: "partner-a"},
			`subscription uses inbound identity provider "partner-a" but sets no client ID`),
	)
})
