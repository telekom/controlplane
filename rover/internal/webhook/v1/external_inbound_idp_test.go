// Copyright 2026 Deutsche Telekom IT GmbH
//
// SPDX-License-Identifier: Apache-2.0

package v1

import (
	gtypes "github.com/onsi/gomega/types"
	"k8s.io/apimachinery/pkg/util/validation/field"

	cerrors "github.com/telekom/controlplane/common/pkg/errors"
	roverv1 "github.com/telekom/controlplane/rover/api/v1"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
)

var _ = Describe("External inbound IdP validation", func() {
	newValErr := func() *cerrors.ValidationError {
		return cerrors.NewValidationError(roverv1.GroupVersion.WithKind("Rover").GroupKind(), &roverv1.Rover{})
	}

	errorAt := func(path, detail string) gtypes.GomegaMatcher {
		return ContainElement(SatisfyAll(
			HaveField("Field", path),
			HaveField("Detail", ContainSubstring(detail)),
		))
	}

	Context("exposure", func() {
		apiPath := field.NewPath("spec").Child("exposures").Index(0).Child("api")
		optInPath := apiPath.Child("security").Child("externalInboundIdentityProviders").Child("allowed")

		validExposure := func() *roverv1.ApiExposure {
			return &roverv1.ApiExposure{
				BasePath:   "/partner/v1",
				Visibility: roverv1.VisibilityZone,
				Approval:   roverv1.Approval{Strategy: roverv1.ApprovalStrategySimple},
			}
		}

		optIn := func(allowed bool) *exposureOptIn {
			return &exposureOptIn{Allowed: allowed, Path: optInPath}
		}

		It("accepts an opted-in exposure with visibility Zone", func() {
			valErr := newValErr()
			validateExposureOptIn(valErr, validExposure(), apiPath, optIn(true))
			Expect(valErr.Errors).To(BeEmpty())
		})

		It("accepts an opted-in exposure with Auto approval and trusted teams", func() {
			exposure := validExposure()
			exposure.Approval.Strategy = roverv1.ApprovalStrategyAuto
			exposure.Approval.TrustedTeams = []roverv1.TrustedTeam{{Group: "group", Team: "team"}}

			valErr := newValErr()
			validateExposureOptIn(valErr, exposure, apiPath, optIn(true))
			Expect(valErr.Errors).To(BeEmpty())
		})

		DescribeTable("does not check an exposure that",
			func(setting *exposureOptIn) {
				exposure := validExposure()
				exposure.Visibility = roverv1.VisibilityWorld
				exposure.Traffic = &roverv1.Traffic{Failover: &roverv1.ProviderFailover{Zones: []string{"zone-b"}}}

				valErr := newValErr()
				validateExposureOptIn(valErr, exposure, apiPath, setting)
				Expect(valErr.Errors).To(BeEmpty())
			},
			Entry("inherits the zone's default", nil),
			Entry("opts out", optIn(false)),
		)

		DescribeTable("rejects an opted-in exposure with",
			func(mutate func(*roverv1.ApiExposure), path, detail string) {
				exposure := validExposure()
				mutate(exposure)

				valErr := newValErr()
				validateExposureOptIn(valErr, exposure, apiPath, optIn(true))
				Expect(valErr.Errors).To(HaveLen(1))
				Expect(valErr.Errors).To(errorAt(path, detail))
			},
			Entry("World visibility", func(e *roverv1.ApiExposure) {
				e.Visibility = roverv1.VisibilityWorld
			}, apiPath.Child("visibility").String(), `must have visibility "Zone"`),
			Entry("Enterprise visibility", func(e *roverv1.ApiExposure) {
				e.Visibility = roverv1.VisibilityEnterprise
			}, apiPath.Child("visibility").String(), `must have visibility "Zone"`),
			Entry("provider failover", func(e *roverv1.ApiExposure) {
				e.Traffic = &roverv1.Traffic{Failover: &roverv1.ProviderFailover{Zones: []string{"zone-b"}}}
			}, apiPath.Child("traffic", "failover").String(), "must not use provider failover"),
		)

		It("accepts failover without zones, which configures no provider failover", func() {
			exposure := validExposure()
			exposure.Traffic = &roverv1.Traffic{Failover: &roverv1.ProviderFailover{}}

			valErr := newValErr()
			validateExposureOptIn(valErr, exposure, apiPath, optIn(true))
			Expect(valErr.Errors).To(BeEmpty())
		})

		It("accepts any audience setting", func() {
			exposure := validExposure()
			exposure.Security = &roverv1.Security{M2M: &roverv1.Machine2MachineAuthentication{
				Claims: &roverv1.Claims{Aud: &roverv1.Claim{ValueFrom: roverv1.ClaimValueFromConsumerClientId}},
			}}

			valErr := newValErr()
			validateExposureOptIn(valErr, exposure, apiPath, optIn(true))
			Expect(valErr.Errors).To(BeEmpty())
		})

		It("reports every violated rule", func() {
			exposure := validExposure()
			exposure.Visibility = roverv1.VisibilityWorld
			exposure.Traffic = &roverv1.Traffic{Failover: &roverv1.ProviderFailover{Zones: []string{"zone-b"}}}

			valErr := newValErr()
			validateExposureOptIn(valErr, exposure, apiPath, optIn(true))
			Expect(valErr.Errors).To(HaveLen(2))
		})
	})

	Context("subscription", func() {
		subPath := field.NewPath("spec").Child("subscriptions").Index(0).Child("api")
		idpsPath := subPath.Child("security").Child("externalInboundIdentityProviders")

		entry := func(i int, name, clientId string) subscriptionExternalInboundIdp {
			return subscriptionExternalInboundIdp{
				Name:     pathValue{Value: name, Path: idpsPath.Index(i).Child("name")},
				ClientId: pathValue{Value: clientId, Path: idpsPath.Index(i).Child("clientId")},
			}
		}

		idps := func(entries ...subscriptionExternalInboundIdp) *subscriptionExternalInboundIdps {
			return &subscriptionExternalInboundIdps{Path: idpsPath, Entries: entries}
		}

		withFailover := func(enabled bool) *roverv1.ApiSubscription {
			return &roverv1.ApiSubscription{
				BasePath: "/partner/v1",
				Traffic:  roverv1.SubscriberTraffic{Failover: &roverv1.SubscriberFailover{Enabled: enabled}},
			}
		}

		It("accepts several IdPs, each with a client ID", func() {
			valErr := newValErr()
			validateSubscriptionExternalInboundIdps(valErr, &roverv1.ApiSubscription{BasePath: "/partner/v1"}, subPath,
				idps(entry(0, "partner-a", "client-1"), entry(1, "partner-a-v2", "client-1")))
			Expect(valErr.Errors).To(BeEmpty())
		})

		DescribeTable("does not check a subscription without external inbound identity providers",
			func(setting *subscriptionExternalInboundIdps) {
				valErr := newValErr()
				validateSubscriptionExternalInboundIdps(valErr, withFailover(true), subPath, setting)
				Expect(valErr.Errors).To(BeEmpty())
			},
			Entry("when the setting is missing", nil),
			Entry("when the list is empty", idps()),
		)

		It("accepts disabled failover", func() {
			valErr := newValErr()
			validateSubscriptionExternalInboundIdps(valErr, withFailover(false), subPath, idps(entry(0, "partner-a", "client-1")))
			Expect(valErr.Errors).To(BeEmpty())
		})

		DescribeTable("rejects",
			func(sub *roverv1.ApiSubscription, setting *subscriptionExternalInboundIdps, path, detail string) {
				valErr := newValErr()
				validateSubscriptionExternalInboundIdps(valErr, sub, subPath, setting)
				Expect(valErr.Errors).To(HaveLen(1))
				Expect(valErr.Errors).To(errorAt(path, detail))
			},
			Entry("an IdP without a client ID",
				&roverv1.ApiSubscription{}, idps(entry(0, "partner-a", "client-1"), entry(1, "partner-b", "")),
				idpsPath.Index(1).Child("clientId").String(), "a client ID is required"),
			Entry("a client ID without an IdP name",
				&roverv1.ApiSubscription{}, idps(entry(0, "", "client-1")),
				idpsPath.Index(0).Child("name").String(), "an external inbound identity provider name is required"),
			Entry("an external inbound identity provider with failover",
				withFailover(true), idps(entry(0, "partner-a", "client-1")),
				subPath.Child("traffic", "failover", "enabled").String(),
				`subscription "/partner/v1" uses external inbound identity provider "partner-a". Failover is not supported`),
			Entry("several external inbound identity providers with failover",
				withFailover(true), idps(entry(0, "partner-a", "client-1"), entry(1, "partner-b", "client-1")),
				subPath.Child("traffic", "failover", "enabled").String(),
				`subscription "/partner/v1" uses external inbound identity providers "partner-a", "partner-b". Failover is not supported`),
		)

		It("rejects failoverEnabled only for the subscription with an external inbound identity provider", func() {
			rover := &roverv1.Rover{Spec: roverv1.RoverSpec{Subscriptions: []roverv1.Subscription{
				{Api: &roverv1.ApiSubscription{BasePath: "/orders"}},
				{Api: &roverv1.ApiSubscription{BasePath: "/billing"}},
			}}}
			rover.EnableFailoverOnAllSubscriptions()
			settings := []*subscriptionExternalInboundIdps{nil, idps(entry(0, "partner-a", "client-1"))}

			valErr := newValErr()
			for i := range rover.Spec.Subscriptions {
				path := field.NewPath("spec").Child("subscriptions").Index(i).Child("api")
				validateSubscriptionExternalInboundIdps(valErr, rover.Spec.Subscriptions[i].Api, path, settings[i])
			}

			Expect(valErr.Errors).To(HaveLen(1))
			Expect(valErr.Errors).To(errorAt("spec.subscriptions[1].api.traffic.failover.enabled",
				`subscription "/billing" uses external inbound identity provider "partner-a". Failover is not supported for `+
					`subscriptions with an external inbound identity provider. failoverEnabled enables failover on every API `+
					`subscription, so it cannot be set while "/billing" uses an external inbound identity provider`))
		})
	})

	It("leaves Rovers without external inbound identity provider fields unchanged", func() {
		rover := &roverv1.Rover{Spec: roverv1.RoverSpec{
			Exposures: []roverv1.Exposure{{Api: &roverv1.ApiExposure{
				BasePath:   "/world/v1",
				Visibility: roverv1.VisibilityWorld,
				Approval:   roverv1.Approval{Strategy: roverv1.ApprovalStrategyAuto},
			}}},
			Subscriptions: []roverv1.Subscription{{Api: &roverv1.ApiSubscription{
				BasePath: "/world/v1",
				Traffic:  roverv1.SubscriberTraffic{Failover: &roverv1.SubscriberFailover{Enabled: true}},
			}}},
		}}

		valErr := newValErr()
		validateExternalInboundIdps(valErr, rover)
		Expect(valErr.Errors).To(BeEmpty())
	})
})
