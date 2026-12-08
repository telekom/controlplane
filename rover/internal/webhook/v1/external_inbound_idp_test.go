// Copyright 2026 Deutsche Telekom IT GmbH
//
// SPDX-License-Identifier: Apache-2.0

package v1

import (
	"encoding/json"
	"errors"
	"strings"

	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/utils/ptr"
	"sigs.k8s.io/controller-runtime/pkg/client"

	adminv1 "github.com/telekom/controlplane/admin/api/v1"
	organizationv1 "github.com/telekom/controlplane/organization/api/v1"
	roverv1 "github.com/telekom/controlplane/rover/api/v1"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
)

var _ = Describe("External inbound IdP admission", Ordered, func() {
	var (
		roverObj     *roverv1.Rover
		trustedTeam  *organizationv1.Team
		failoverZone *adminv1.Zone
	)

	BeforeAll(func() {
		trustedTeam = &organizationv1.Team{
			ObjectMeta: metav1.ObjectMeta{
				Name:      "ext-idp-group--ext-idp-team",
				Namespace: testNamespace,
			},
			Spec: organizationv1.TeamSpec{
				Name:     "ext-idp-team",
				Group:    "ext-idp-group",
				Email:    "ext-idp-team@example.com",
				Category: organizationv1.TeamCategoryCustomer,
				Members:  []organizationv1.Member{{Name: "member", Email: "member@example.com"}},
			},
		}
		Expect(k8sClient.Create(ctx, trustedTeam)).To(Succeed())

		failoverZone = NewZone("ext-idp-failover-zone", testNamespace)
		failoverZone.Spec.Presets[0].Features = []adminv1.Feature{{Name: adminv1.FeatureConsumerFailover, Enabled: true}}
		Expect(k8sClient.Create(ctx, failoverZone)).To(Succeed())
	})

	AfterAll(func() {
		Expect(k8sClient.Delete(ctx, trustedTeam)).To(Succeed())
		Expect(k8sClient.Delete(ctx, failoverZone)).To(Succeed())
	})

	BeforeEach(func() {
		roverObj = NewRover(testZone)
		roverObj.Name = "ext-inbound-idp-test"
	})

	causesOf := func(err error) []metav1.StatusCause {
		Expect(err).To(HaveOccurred())
		Expect(apierrors.IsInvalid(err)).To(BeTrue(), "expected Invalid status error, got: %v", err)
		statusErr := &apierrors.StatusError{}
		Expect(errors.As(err, &statusErr)).To(BeTrue())
		Expect(statusErr.ErrStatus.Details).NotTo(BeNil())
		return statusErr.ErrStatus.Details.Causes
	}

	causeAt := func(fieldPath, messageSubstring string) OmegaMatcher {
		return ContainElement(SatisfyAll(
			HaveField("Field", fieldPath),
			HaveField("Message", ContainSubstring(messageSubstring)),
		))
	}

	validExposure := func() *roverv1.ApiExposure {
		return &roverv1.ApiExposure{
			BasePath:   "/partner/v1",
			Upstreams:  []roverv1.Upstream{{URL: "https://backend.example.com/v1"}},
			Visibility: roverv1.VisibilityZone,
			Approval:   roverv1.Approval{Strategy: roverv1.ApprovalStrategySimple},
		}
	}

	Context("exposure", func() {
		It("accepts an opted-in exposure with visibility Zone", func() {
			exposure := validExposure()
			exposure.Security = &roverv1.Security{
				ExternalInboundIdentityProviders: &roverv1.ExposureExternalInboundIdentityProviders{
					Allowed: ptr.To(true),
				},
			}
			roverObj.Spec.Exposures = []roverv1.Exposure{{Api: exposure}}

			Expect(k8sClient.Create(ctx, roverObj, client.DryRunAll)).To(Succeed())
		})

		It("accepts an opted-in exposure with Auto approval and trusted teams", func() {
			exposure := validExposure()
			exposure.Approval = roverv1.Approval{
				Strategy:     roverv1.ApprovalStrategyAuto,
				TrustedTeams: []roverv1.TrustedTeam{{Group: "ext-idp-group", Team: "ext-idp-team"}},
			}
			exposure.Security = &roverv1.Security{
				ExternalInboundIdentityProviders: &roverv1.ExposureExternalInboundIdentityProviders{
					Allowed: ptr.To(true),
				},
			}
			roverObj.Spec.Exposures = []roverv1.Exposure{{Api: exposure}}

			Expect(k8sClient.Create(ctx, roverObj, client.DryRunAll)).To(Succeed())
		})

		It("accepts an opted-in exposure with audience claims and empty failover", func() {
			exposure := validExposure()
			exposure.Traffic = &roverv1.Traffic{Failover: &roverv1.ProviderFailover{}}
			exposure.Security = &roverv1.Security{
				M2M: &roverv1.Machine2MachineAuthentication{
					Claims: &roverv1.Claims{Aud: &roverv1.Claim{ValueFrom: roverv1.ClaimValueFromConsumerClientId}},
				},
				ExternalInboundIdentityProviders: &roverv1.ExposureExternalInboundIdentityProviders{
					Allowed: ptr.To(true),
				},
			}
			roverObj.Spec.Exposures = []roverv1.Exposure{{Api: exposure}}

			Expect(k8sClient.Create(ctx, roverObj, client.DryRunAll)).To(Succeed())
		})

		DescribeTable("does not reject non-Zone or failover exposure when opt-in is not true",
			func(setting *roverv1.ExposureExternalInboundIdentityProviders) {
				exposure := validExposure()
				exposure.Visibility = roverv1.VisibilityWorld
				exposure.Traffic = &roverv1.Traffic{Failover: &roverv1.ProviderFailover{Zones: []string{"zone-b"}}}
				if setting != nil {
					exposure.Security = &roverv1.Security{ExternalInboundIdentityProviders: setting}
				}
				roverObj.Spec.Exposures = []roverv1.Exposure{{Api: exposure}}

				Expect(k8sClient.Create(ctx, roverObj, client.DryRunAll)).To(Succeed())
			},
			Entry("when omitted (inherits zone default)", nil),
			Entry("when allowed is nil (inherits zone default)", &roverv1.ExposureExternalInboundIdentityProviders{}),
			Entry("when opted out", &roverv1.ExposureExternalInboundIdentityProviders{Allowed: ptr.To(false)}),
		)

		DescribeTable("rejects an opted-in exposure with",
			func(mutate func(*roverv1.ApiExposure), fieldPath, detail string) {
				exposure := validExposure()
				exposure.Security = &roverv1.Security{
					ExternalInboundIdentityProviders: &roverv1.ExposureExternalInboundIdentityProviders{
						Allowed: ptr.To(true),
					},
				}
				mutate(exposure)
				roverObj.Spec.Exposures = []roverv1.Exposure{{Api: exposure}}

				causes := causesOf(k8sClient.Create(ctx, roverObj, client.DryRunAll))
				Expect(causes).To(HaveLen(1))
				Expect(causes).To(causeAt(fieldPath, detail))
			},
			Entry("World visibility", func(e *roverv1.ApiExposure) {
				e.Visibility = roverv1.VisibilityWorld
			}, "spec.exposures[0].api.visibility", `must have visibility "Zone"`),
			Entry("Enterprise visibility", func(e *roverv1.ApiExposure) {
				e.Visibility = roverv1.VisibilityEnterprise
			}, "spec.exposures[0].api.visibility", `must have visibility "Zone"`),
			Entry("provider failover", func(e *roverv1.ApiExposure) {
				e.Traffic = &roverv1.Traffic{Failover: &roverv1.ProviderFailover{Zones: []string{"zone-b"}}}
			}, "spec.exposures[0].api.traffic.failover", "must not use provider failover"),
		)

		It("reports both visibility and failover errors when both are violated", func() {
			exposure := validExposure()
			exposure.Visibility = roverv1.VisibilityWorld
			exposure.Traffic = &roverv1.Traffic{Failover: &roverv1.ProviderFailover{Zones: []string{"zone-b"}}}
			exposure.Security = &roverv1.Security{
				ExternalInboundIdentityProviders: &roverv1.ExposureExternalInboundIdentityProviders{
					Allowed: ptr.To(true),
				},
			}
			roverObj.Spec.Exposures = []roverv1.Exposure{{Api: exposure}}

			causes := causesOf(k8sClient.Create(ctx, roverObj, client.DryRunAll))
			Expect(causes).To(HaveLen(2))
			Expect(causes).To(causeAt("spec.exposures[0].api.visibility", `must have visibility "Zone"`))
			Expect(causes).To(causeAt("spec.exposures[0].api.traffic.failover", "must not use provider failover"))
		})
	})

	Context("subscription", func() {
		withFailover := func(enabled bool) *roverv1.ApiSubscription {
			return &roverv1.ApiSubscription{
				BasePath: "/partner/v1",
				Traffic:  roverv1.SubscriberTraffic{Failover: &roverv1.SubscriberFailover{Enabled: enabled}},
			}
		}

		It("accepts several external inbound IdPs in a zone without the ExternalInboundIdp feature", func() {
			roverObj.Spec.Subscriptions = []roverv1.Subscription{{
				Api: &roverv1.ApiSubscription{
					BasePath: "/partner/v1",
					Security: &roverv1.SubscriberSecurity{
						ExternalInboundIdentityProviders: []roverv1.ExternalInboundIdentityProvider{
							{Name: "partner-a", ClientId: "client-1"},
							{Name: "partner-a-v2", ClientId: "client-1"},
						},
					},
				},
			}}

			Expect(k8sClient.Create(ctx, roverObj, client.DryRunAll)).To(Succeed())
		})

		It("accepts disabled failover with external inbound IdPs", func() {
			sub := withFailover(false)
			sub.Security = &roverv1.SubscriberSecurity{
				ExternalInboundIdentityProviders: []roverv1.ExternalInboundIdentityProvider{
					{Name: "partner-a", ClientId: "client-1"},
				},
			}
			roverObj.Spec.Subscriptions = []roverv1.Subscription{{Api: sub}}

			Expect(k8sClient.Create(ctx, roverObj, client.DryRunAll)).To(Succeed())
		})

		DescribeTable("accepts failover when external inbound IdPs are absent or empty",
			func(security *roverv1.SubscriberSecurity) {
				roverObj = NewRover(failoverZone)
				roverObj.Name = "ext-inbound-idp-failover-ok"
				sub := withFailover(true)
				sub.Security = security
				roverObj.Spec.Subscriptions = []roverv1.Subscription{{Api: sub}}

				Expect(k8sClient.Create(ctx, roverObj, client.DryRunAll)).To(Succeed())
			},
			Entry("when security is nil", nil),
			Entry("when list is empty", &roverv1.SubscriberSecurity{
				ExternalInboundIdentityProviders: []roverv1.ExternalInboundIdentityProvider{},
			}),
		)

		It("accepts subscriptions with base paths longer than 512 characters without external inbound IdPs", func() {
			roverObj.Spec.Subscriptions = []roverv1.Subscription{{
				Api: &roverv1.ApiSubscription{
					BasePath: "/" + strings.Repeat("a", 600),
				},
			}}

			Expect(k8sClient.Create(ctx, roverObj, client.DryRunAll)).To(Succeed())
		})

		It("truncates long subscription base paths in the failover diagnostic message", func() {
			longPath := "/" + strings.Repeat("a", 600)
			roverObj = NewRover(failoverZone)
			roverObj.Name = "ext-inbound-idp-long-path"
			roverObj.Spec.Subscriptions = []roverv1.Subscription{{
				Api: &roverv1.ApiSubscription{
					BasePath: longPath,
					Traffic:  roverv1.SubscriberTraffic{Failover: &roverv1.SubscriberFailover{Enabled: true}},
					Security: &roverv1.SubscriberSecurity{
						ExternalInboundIdentityProviders: []roverv1.ExternalInboundIdentityProvider{
							{Name: "partner-a", ClientId: "client-1"},
						},
					},
				},
			}}

			causes := causesOf(k8sClient.Create(ctx, roverObj, client.DryRunAll))
			Expect(causes).To(HaveLen(1))
			Expect(causes).To(causeAt(
				"spec.subscriptions[0].api.traffic.failover.enabled",
				`subscription "`+longPath[:256]+`..." uses external inbound identity provider "partner-a"`,
			))
		})

		DescribeTable("rejects",
			func(sub *roverv1.ApiSubscription, fieldPath, detail string) {
				roverObj.Spec.Subscriptions = []roverv1.Subscription{{Api: sub}}

				causes := causesOf(k8sClient.Create(ctx, roverObj, client.DryRunAll))
				Expect(causes).To(causeAt(fieldPath, detail))
			},
			Entry("an IdP without a client ID",
				&roverv1.ApiSubscription{
					BasePath: "/partner/v1",
					Security: &roverv1.SubscriberSecurity{
						ExternalInboundIdentityProviders: []roverv1.ExternalInboundIdentityProvider{
							{Name: "partner-a", ClientId: "client-1"},
							{Name: "partner-b"},
						},
					},
				},
				"spec.subscriptions[0].api.security.externalInboundIdentityProviders[1].clientId",
				"at least 1",
			),
			Entry("a client ID without an IdP name",
				&roverv1.ApiSubscription{
					BasePath: "/partner/v1",
					Security: &roverv1.SubscriberSecurity{
						ExternalInboundIdentityProviders: []roverv1.ExternalInboundIdentityProvider{
							{ClientId: "client-1"},
						},
					},
				},
				"spec.subscriptions[0].api.security.externalInboundIdentityProviders[0].name",
				"at least 1",
			),
			Entry("an invalid IdP resource-name format",
				&roverv1.ApiSubscription{
					BasePath: "/partner/v1",
					Security: &roverv1.SubscriberSecurity{
						ExternalInboundIdentityProviders: []roverv1.ExternalInboundIdentityProvider{
							{Name: "partner_a", ClientId: "client-1"},
						},
					},
				},
				"spec.subscriptions[0].api.security.externalInboundIdentityProviders[0].name",
				"should match",
			),
			Entry("duplicate IdP name with the same clientId",
				&roverv1.ApiSubscription{
					BasePath: "/partner/v1",
					Security: &roverv1.SubscriberSecurity{
						ExternalInboundIdentityProviders: []roverv1.ExternalInboundIdentityProvider{
							{Name: "partner-a", ClientId: "client-1"},
							{Name: "partner-a", ClientId: "client-1"},
						},
					},
				},
				"spec.subscriptions[0].api.security.externalInboundIdentityProviders[1]",
				"Duplicate value",
			),
			Entry("duplicate IdP name with a different clientId",
				&roverv1.ApiSubscription{
					BasePath: "/partner/v1",
					Security: &roverv1.SubscriberSecurity{
						ExternalInboundIdentityProviders: []roverv1.ExternalInboundIdentityProvider{
							{Name: "partner-a", ClientId: "client-1"},
							{Name: "partner-a", ClientId: "client-2"},
						},
					},
				},
				"spec.subscriptions[0].api.security.externalInboundIdentityProviders[1]",
				"Duplicate value",
			),
			Entry("an external inbound identity provider with failover",
				&roverv1.ApiSubscription{
					BasePath: "/partner/v1",
					Traffic:  roverv1.SubscriberTraffic{Failover: &roverv1.SubscriberFailover{Enabled: true}},
					Security: &roverv1.SubscriberSecurity{
						ExternalInboundIdentityProviders: []roverv1.ExternalInboundIdentityProvider{
							{Name: "partner-a", ClientId: "client-1"},
						},
					},
				},
				"spec.subscriptions[0].api.traffic.failover.enabled",
				`subscription "/partner/v1" uses external inbound identity provider "partner-a". Failover is not supported`,
			),
			Entry("several external inbound identity providers with failover",
				&roverv1.ApiSubscription{
					BasePath: "/partner/v1",
					Traffic:  roverv1.SubscriberTraffic{Failover: &roverv1.SubscriberFailover{Enabled: true}},
					Security: &roverv1.SubscriberSecurity{
						ExternalInboundIdentityProviders: []roverv1.ExternalInboundIdentityProvider{
							{Name: "partner-a", ClientId: "client-1"},
							{Name: "partner-b", ClientId: "client-1"},
						},
					},
				},
				"spec.subscriptions[0].api.traffic.failover.enabled",
				`subscription "/partner/v1" uses external inbound identity providers "partner-a", "partner-b". Failover is not supported`,
			),
		)

		It("rejects EnableFailoverOnAllSubscriptions only for the subscription with an external inbound IdP", func() {
			roverObj.Spec.Subscriptions = []roverv1.Subscription{
				{Api: &roverv1.ApiSubscription{BasePath: "/orders"}},
				{Api: &roverv1.ApiSubscription{
					BasePath: "/billing",
					Security: &roverv1.SubscriberSecurity{
						ExternalInboundIdentityProviders: []roverv1.ExternalInboundIdentityProvider{
							{Name: "partner-a", ClientId: "client-1"},
						},
					},
				}},
			}
			roverObj.EnableFailoverOnAllSubscriptions()

			causes := causesOf(k8sClient.Create(ctx, roverObj, client.DryRunAll))
			Expect(causes).To(HaveLen(1))
			Expect(causes).To(causeAt(
				"spec.subscriptions[1].api.traffic.failover.enabled",
				`subscription "/billing" uses external inbound identity provider "partner-a". Failover is not supported for `+
					`subscriptions with an external inbound identity provider. failoverEnabled enables failover on every API `+
					`subscription, so it cannot be set while "/billing" uses an external inbound identity provider`,
			))
		})

		It("accepts the same clientId for an IdP and distinct IdPs across subscriptions of one Rover", func() {
			roverObj.Spec.Subscriptions = []roverv1.Subscription{
				{Api: &roverv1.ApiSubscription{
					BasePath: "/orders/v1",
					Security: &roverv1.SubscriberSecurity{
						ExternalInboundIdentityProviders: []roverv1.ExternalInboundIdentityProvider{
							{Name: "partner-a", ClientId: "client-1"},
						},
					},
				}},
				{Api: &roverv1.ApiSubscription{
					BasePath: "/billing/v1",
					Security: &roverv1.SubscriberSecurity{
						ExternalInboundIdentityProviders: []roverv1.ExternalInboundIdentityProvider{
							{Name: "partner-a", ClientId: "client-1"},
							{Name: "partner-b", ClientId: "client-2"},
						},
					},
				}},
			}

			Expect(k8sClient.Create(ctx, roverObj, client.DryRunAll)).To(Succeed())
		})

		It("rejects conflicting clientIds for the same IdP across subscriptions of one Rover", func() {
			roverObj.Spec.Subscriptions = []roverv1.Subscription{
				{Api: &roverv1.ApiSubscription{
					BasePath: "/orders/v1",
					Security: &roverv1.SubscriberSecurity{
						ExternalInboundIdentityProviders: []roverv1.ExternalInboundIdentityProvider{
							{Name: "partner-a", ClientId: "client-1"},
						},
					},
				}},
				{Api: &roverv1.ApiSubscription{
					BasePath: "/billing/v1",
					Security: &roverv1.SubscriberSecurity{
						ExternalInboundIdentityProviders: []roverv1.ExternalInboundIdentityProvider{
							{Name: "partner-a", ClientId: "client-2"},
						},
					},
				}},
				{Api: &roverv1.ApiSubscription{
					BasePath: "/shipping/v1",
					Security: &roverv1.SubscriberSecurity{
						ExternalInboundIdentityProviders: []roverv1.ExternalInboundIdentityProvider{
							{Name: "partner-b", ClientId: "client-b"},
							{Name: "partner-a", ClientId: "client-3"},
						},
					},
				}},
			}

			causes := causesOf(k8sClient.Create(ctx, roverObj, client.DryRunAll))
			Expect(causes).To(HaveLen(2))
			Expect(causes).To(causeAt(
				"spec.subscriptions[1].api.security.externalInboundIdentityProviders[0].clientId",
				`external inbound identity provider "partner-a" already uses clientId "client-1" on subscription "/orders/v1"`,
			))
			Expect(causes).To(causeAt(
				"spec.subscriptions[2].api.security.externalInboundIdentityProviders[1].clientId",
				`external inbound identity provider "partner-a" already uses clientId "client-1" on subscription "/orders/v1"`,
			))
		})

		It("truncates long subscription base paths in cross-subscription clientId conflict diagnostics", func() {
			longPath := "/" + strings.Repeat("a", 600)
			roverObj.Spec.Subscriptions = []roverv1.Subscription{
				{Api: &roverv1.ApiSubscription{
					BasePath: longPath,
					Security: &roverv1.SubscriberSecurity{
						ExternalInboundIdentityProviders: []roverv1.ExternalInboundIdentityProvider{
							{Name: "partner-a", ClientId: "client-1"},
						},
					},
				}},
				{Api: &roverv1.ApiSubscription{
					BasePath: "/billing/v1",
					Security: &roverv1.SubscriberSecurity{
						ExternalInboundIdentityProviders: []roverv1.ExternalInboundIdentityProvider{
							{Name: "partner-a", ClientId: "client-2"},
						},
					},
				}},
			}

			causes := causesOf(k8sClient.Create(ctx, roverObj, client.DryRunAll))
			Expect(causes).To(HaveLen(1))
			Expect(causes).To(causeAt(
				"spec.subscriptions[1].api.security.externalInboundIdentityProviders[0].clientId",
				`external inbound identity provider "partner-a" already uses clientId "client-1" on subscription "`+longPath[:256]+`..."`,
			))
		})
	})

	Context("agentic exposures and subscriptions", func() {
		It("rejects externalInboundIdentityProviders on an agentic exposure", func() {
			roverObj.Spec.Exposures = []roverv1.Exposure{{
				Agentic: &roverv1.AgenticExposure{
					BasePath:   "/agent/v1",
					Variant:    roverv1.AgenticVariantMCP,
					Upstreams:  []roverv1.Upstream{{URL: "https://agent.example.com/v1"}},
					Visibility: roverv1.VisibilityZone,
					Approval:   roverv1.Approval{Strategy: roverv1.ApprovalStrategySimple},
					Security: &roverv1.Security{
						ExternalInboundIdentityProviders: &roverv1.ExposureExternalInboundIdentityProviders{
							Allowed: ptr.To(true),
						},
					},
				},
			}}

			causes := causesOf(k8sClient.Create(ctx, roverObj, client.DryRunAll))
			Expect(causes).To(causeAt(
				"spec.exposures[0].agentic.security.externalInboundIdentityProviders",
				"externalInboundIdentityProviders is only supported for API exposures",
			))
		})

		It("rejects externalInboundIdentityProviders on an agentic subscription", func() {
			roverObj.Spec.Subscriptions = []roverv1.Subscription{{
				Agentic: &roverv1.AgenticSubscription{
					BasePath: "/agent/v1",
					Security: &roverv1.SubscriberSecurity{
						ExternalInboundIdentityProviders: []roverv1.ExternalInboundIdentityProvider{
							{Name: "partner-a", ClientId: "client-1"},
						},
					},
				},
			}}

			causes := causesOf(k8sClient.Create(ctx, roverObj, client.DryRunAll))
			Expect(causes).To(causeAt(
				"spec.subscriptions[0].agentic.security.externalInboundIdentityProviders",
				"externalInboundIdentityProviders is only supported for API subscriptions",
			))
		})

		It("rejects an explicit empty externalInboundIdentityProviders list on an agentic subscription", func() {
			// Marshal via unstructured JSON so Go omitempty does not strip the empty slice.
			rawRover := &unstructured.Unstructured{}
			rawJSON, err := json.Marshal(map[string]any{
				"apiVersion": roverv1.GroupVersion.String(),
				"kind":       "Rover",
				"metadata": map[string]any{
					"name":      roverObj.Name,
					"namespace": roverObj.Namespace,
					"labels":    roverObj.Labels,
				},
				"spec": map[string]any{
					"zone": roverObj.Spec.Zone,
					"subscriptions": []any{
						map[string]any{
							"agentic": map[string]any{
								"basePath": "/agent/v1",
								"security": map[string]any{
									"externalInboundIdentityProviders": []any{},
								},
							},
						},
					},
				},
			})
			Expect(err).NotTo(HaveOccurred())
			Expect(rawRover.UnmarshalJSON(rawJSON)).To(Succeed())

			causes := causesOf(k8sClient.Create(ctx, rawRover, client.DryRunAll))
			Expect(causes).To(causeAt(
				"spec.subscriptions[0].agentic.security.externalInboundIdentityProviders",
				"externalInboundIdentityProviders is only supported for API subscriptions",
			))
		})
	})
})
