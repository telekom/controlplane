// Copyright 2026 Deutsche Telekom IT GmbH
//
// SPDX-License-Identifier: Apache-2.0

package v1

import (
	gtypes "github.com/onsi/gomega/types"
	"k8s.io/apimachinery/pkg/util/validation/field"

	adminv1 "github.com/telekom/controlplane/admin/api/v1"
	cerrors "github.com/telekom/controlplane/common/pkg/errors"
	roverv1 "github.com/telekom/controlplane/rover/api/v1"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
)

var _ = Describe("Ingress IdP validation", func() {
	apiPath := field.NewPath("spec").Child("exposures").Index(0).Child("api")
	idpsPath := apiPath.Child("security").Child("identityProviders")

	newValErr := func() *cerrors.ValidationError {
		return cerrors.NewValidationError(roverv1.GroupVersion.WithKind("Rover").GroupKind(), &roverv1.Rover{})
	}

	newZone := func(defaultPresetFeatures ...adminv1.Feature) *adminv1.Zone {
		zone := &adminv1.Zone{}
		zone.Name = "zone-a"
		zone.Spec.Presets = []adminv1.Preset{
			{Name: "default", Type: adminv1.GatewayTypeAPI, Default: true, Features: defaultPresetFeatures},
			{Name: "custom", Type: adminv1.GatewayTypeAPI, Features: []adminv1.Feature{{Name: adminv1.FeatureCustomIngressIdp, Enabled: true}}},
		}
		return zone
	}

	enabledZone := func() *adminv1.Zone {
		return newZone(adminv1.Feature{Name: adminv1.FeatureCustomIngressIdp, Enabled: true})
	}

	validExposure := func() *roverv1.ApiExposure {
		return &roverv1.ApiExposure{
			BasePath:   "/partner/v1",
			Visibility: roverv1.VisibilityZone,
			Approval:   roverv1.Approval{Strategy: roverv1.ApprovalStrategySimple},
			Security: &roverv1.Security{M2M: &roverv1.Machine2MachineAuthentication{
				Claims: &roverv1.Claims{Aud: &roverv1.Claim{ValueFrom: roverv1.ClaimValueFromProviderClientId}},
			}},
		}
	}

	oneIdp := func() *exposureIngressIdps {
		return &exposureIngressIdps{
			Path:  idpsPath,
			Names: []pathValue{{Value: "partner-a", Path: idpsPath.Index(0).Child("name")}},
		}
	}

	errorAt := func(path, detail string) gtypes.GomegaMatcher {
		return ContainElement(SatisfyAll(
			HaveField("Field", path),
			HaveField("Detail", ContainSubstring(detail)),
		))
	}

	Context("exposure", func() {
		It("accepts a valid exposure in a zone whose default preset enables the feature", func() {
			valErr := newValErr()
			validateExposureIngressIdps(valErr, enabledZone(), validExposure(), apiPath, oneIdp())
			Expect(valErr.Errors).To(BeEmpty())
		})

		It("ignores an exposure without inbound identity providers", func() {
			exposure := validExposure()
			exposure.Visibility = roverv1.VisibilityWorld
			exposure.Approval.Strategy = roverv1.ApprovalStrategyAuto

			valErr := newValErr()
			validateExposureIngressIdps(valErr, newZone(), exposure, apiPath, nil)
			Expect(valErr.Errors).To(BeEmpty())
		})

		DescribeTable("accepts an audience taken from",
			func(valueFrom roverv1.ClaimValueFrom) {
				exposure := validExposure()
				exposure.Security = &roverv1.Security{M2M: &roverv1.Machine2MachineAuthentication{
					Claims: &roverv1.Claims{Aud: &roverv1.Claim{ValueFrom: valueFrom}},
				}}

				valErr := newValErr()
				validateExposureIngressIdps(valErr, enabledZone(), exposure, apiPath, oneIdp())
				Expect(valErr.Errors).To(BeEmpty())
			},
			Entry("the provider client ID", roverv1.ClaimValueFromProviderClientId),
			Entry("the base path", roverv1.ClaimValueFromBasePath),
		)

		DescribeTable("rejects",
			func(mutate func(*roverv1.ApiExposure, *exposureIngressIdps), path, detail string) {
				exposure := validExposure()
				idps := oneIdp()
				mutate(exposure, idps)

				valErr := newValErr()
				validateExposureIngressIdps(valErr, enabledZone(), exposure, apiPath, idps)
				Expect(valErr.Errors).To(HaveLen(1))
				Expect(valErr.Errors).To(errorAt(path, detail))
			},
			Entry("an empty list", func(_ *roverv1.ApiExposure, idps *exposureIngressIdps) {
				idps.Names = nil
			}, idpsPath.String(), "exactly one inbound identity provider is required"),
			Entry("more than one entry", func(_ *roverv1.ApiExposure, idps *exposureIngressIdps) {
				idps.Names = append(idps.Names, pathValue{Value: "partner-b", Path: idpsPath.Index(1).Child("name")})
			}, idpsPath.String(), "exactly one inbound identity provider is required"),
			Entry("World visibility", func(e *roverv1.ApiExposure, _ *exposureIngressIdps) {
				e.Visibility = roverv1.VisibilityWorld
			}, apiPath.Child("visibility").String(), `must have visibility "Zone"`),
			Entry("Enterprise visibility", func(e *roverv1.ApiExposure, _ *exposureIngressIdps) {
				e.Visibility = roverv1.VisibilityEnterprise
			}, apiPath.Child("visibility").String(), `must have visibility "Zone"`),
			Entry("Auto approval", func(e *roverv1.ApiExposure, _ *exposureIngressIdps) {
				e.Approval.Strategy = roverv1.ApprovalStrategyAuto
			}, apiPath.Child("approval", "strategy").String(), `must not use approval strategy "Auto"`),
			Entry("trusted teams", func(e *roverv1.ApiExposure, _ *exposureIngressIdps) {
				e.Approval.TrustedTeams = []roverv1.TrustedTeam{{Group: "group", Team: "team"}}
			}, apiPath.Child("approval", "trustedTeams").String(), "must not have trusted teams"),
			Entry("provider failover", func(e *roverv1.ApiExposure, _ *exposureIngressIdps) {
				e.Traffic = &roverv1.Traffic{Failover: &roverv1.ProviderFailover{Zones: []string{"zone-b"}}}
			}, apiPath.Child("traffic", "failover").String(), "must not use provider failover"),
			Entry("no security", func(e *roverv1.ApiExposure, _ *exposureIngressIdps) {
				e.Security = nil
			}, apiPath.Child("security", "m2m", "claims", "aud").String(), `"ProviderClientId" or "BasePath"`),
			Entry("no audience", func(e *roverv1.ApiExposure, _ *exposureIngressIdps) {
				e.Security.M2M.Claims = nil
			}, apiPath.Child("security", "m2m", "claims", "aud").String(), `"ProviderClientId" or "BasePath"`),
			Entry("a literal audience", func(e *roverv1.ApiExposure, _ *exposureIngressIdps) {
				e.Security = &roverv1.Security{M2M: &roverv1.Machine2MachineAuthentication{
					Claims: &roverv1.Claims{Aud: &roverv1.Claim{Value: "my-audience"}},
				}}
			}, apiPath.Child("security", "m2m", "claims", "aud").String(), `"ProviderClientId" or "BasePath"`),
			Entry("an audience taken from the consumer client ID", func(e *roverv1.ApiExposure, _ *exposureIngressIdps) {
				e.Security = &roverv1.Security{M2M: &roverv1.Machine2MachineAuthentication{
					Claims: &roverv1.Claims{Aud: &roverv1.Claim{ValueFrom: roverv1.ClaimValueFromConsumerClientId}},
				}}
			}, apiPath.Child("security", "m2m", "claims", "aud").String(), `"ProviderClientId" or "BasePath"`),
		)

		It("accepts failover without zones, which configures no provider failover", func() {
			exposure := validExposure()
			exposure.Traffic = &roverv1.Traffic{Failover: &roverv1.ProviderFailover{}}

			valErr := newValErr()
			validateExposureIngressIdps(valErr, enabledZone(), exposure, apiPath, oneIdp())
			Expect(valErr.Errors).To(BeEmpty())
		})

		It("rejects a zone whose default preset does not enable the feature, even if another preset does", func() {
			valErr := newValErr()
			validateExposureIngressIdps(valErr, newZone(), validExposure(), apiPath, oneIdp())
			Expect(valErr.Errors).To(HaveLen(1))
			Expect(valErr.Errors).To(errorAt(idpsPath.String(),
				`zone "zone-a" does not support inbound identity providers`))
		})

		It("rejects a zone whose default preset disables a zone-wide feature", func() {
			zone := newZone(adminv1.Feature{Name: adminv1.FeatureCustomIngressIdp, Enabled: false})
			zone.Spec.Features = []adminv1.Feature{{Name: adminv1.FeatureCustomIngressIdp, Enabled: true}}

			valErr := newValErr()
			validateExposureIngressIdps(valErr, zone, validExposure(), apiPath, oneIdp())
			Expect(valErr.Errors).To(errorAt(idpsPath.String(), "does not support inbound identity providers"))
		})

		It("accepts a zone-wide feature inherited by the default preset", func() {
			zone := newZone()
			zone.Spec.Features = []adminv1.Feature{{Name: adminv1.FeatureCustomIngressIdp, Enabled: true}}

			valErr := newValErr()
			validateExposureIngressIdps(valErr, zone, validExposure(), apiPath, oneIdp())
			Expect(valErr.Errors).To(BeEmpty())
		})

		It("rejects a zone without a default API preset", func() {
			zone := enabledZone()
			zone.Spec.Presets[0].Type = adminv1.GatewayTypeAI
			zone.Spec.Presets = zone.Spec.Presets[:1]

			valErr := newValErr()
			validateExposureIngressIdps(valErr, zone, validExposure(), apiPath, oneIdp())
			Expect(valErr.Errors).To(errorAt(idpsPath.String(), `zone "zone-a" cannot be checked for inbound identity provider support`))
		})

		It("reports every violated rule", func() {
			exposure := validExposure()
			exposure.Visibility = roverv1.VisibilityWorld
			exposure.Approval.Strategy = roverv1.ApprovalStrategyAuto

			valErr := newValErr()
			validateExposureIngressIdps(valErr, newZone(), exposure, apiPath, oneIdp())
			Expect(valErr.Errors).To(HaveLen(3))
		})
	})

	Context("subscription", func() {
		subPath := field.NewPath("spec").Child("subscriptions").Index(0).Child("api")
		namePath := subPath.Child("security").Child("identityProvider").Child("name")
		clientIdPath := subPath.Child("security").Child("identityProvider").Child("clientId")

		subIdp := func(name, clientId string) *subscriptionIngressIdp {
			return &subscriptionIngressIdp{
				Name:     pathValue{Value: name, Path: namePath},
				ClientId: pathValue{Value: clientId, Path: clientIdPath},
			}
		}

		withFailover := func(enabled bool) *roverv1.ApiSubscription {
			return &roverv1.ApiSubscription{
				BasePath: "/partner/v1",
				Traffic:  roverv1.SubscriberTraffic{Failover: &roverv1.SubscriberFailover{Enabled: enabled}},
			}
		}

		It("accepts an IdP name with a client ID", func() {
			valErr := newValErr()
			validateSubscriptionIngressIdp(valErr, &roverv1.ApiSubscription{BasePath: "/partner/v1"}, subPath, subIdp("partner-a", "client-1"))
			Expect(valErr.Errors).To(BeEmpty())
		})

		It("ignores a subscription without an inbound identity provider", func() {
			valErr := newValErr()
			validateSubscriptionIngressIdp(valErr, withFailover(true), subPath, nil)
			Expect(valErr.Errors).To(BeEmpty())
		})

		It("accepts disabled failover", func() {
			valErr := newValErr()
			validateSubscriptionIngressIdp(valErr, withFailover(false), subPath, subIdp("partner-a", "client-1"))
			Expect(valErr.Errors).To(BeEmpty())
		})

		DescribeTable("rejects",
			func(sub *roverv1.ApiSubscription, idp *subscriptionIngressIdp, path, detail string) {
				valErr := newValErr()
				validateSubscriptionIngressIdp(valErr, sub, subPath, idp)
				Expect(valErr.Errors).To(HaveLen(1))
				Expect(valErr.Errors).To(errorAt(path, detail))
			},
			Entry("an IdP name without a client ID",
				&roverv1.ApiSubscription{}, subIdp("partner-a", ""),
				clientIdPath.String(), "a client ID is required"),
			Entry("a client ID without an IdP name",
				&roverv1.ApiSubscription{}, subIdp("", "client-1"),
				namePath.String(), "an inbound identity provider is required"),
			Entry("an inbound identity provider with failover",
				withFailover(true), subIdp("partner-a", "client-1"),
				subPath.Child("traffic", "failover", "enabled").String(),
				`subscription "/partner/v1" uses inbound identity provider "partner-a". Failover is not supported`),
		)

		It("rejects failoverEnabled only for the subscription with an inbound identity provider", func() {
			rover := &roverv1.Rover{Spec: roverv1.RoverSpec{Subscriptions: []roverv1.Subscription{
				{Api: &roverv1.ApiSubscription{BasePath: "/orders"}},
				{Api: &roverv1.ApiSubscription{BasePath: "/billing"}},
			}}}
			rover.EnableFailoverOnAllSubscriptions()
			idps := []*subscriptionIngressIdp{nil, subIdp("partner-a", "client-1")}

			valErr := newValErr()
			for i := range rover.Spec.Subscriptions {
				path := field.NewPath("spec").Child("subscriptions").Index(i).Child("api")
				validateSubscriptionIngressIdp(valErr, rover.Spec.Subscriptions[i].Api, path, idps[i])
			}

			Expect(valErr.Errors).To(HaveLen(1))
			Expect(valErr.Errors).To(errorAt("spec.subscriptions[1].api.traffic.failover.enabled",
				`subscription "/billing" uses inbound identity provider "partner-a". Failover is not supported for subscriptions `+
					`with an inbound identity provider. failoverEnabled enables failover on every API subscription, `+
					`so it cannot be set while "/billing" uses an inbound identity provider`))
		})
	})

	It("leaves Rovers without inbound identity provider fields unchanged", func() {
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
		validateIngressIdps(valErr, rover, newZone())
		Expect(valErr.Errors).To(BeEmpty())
	})
})
