// Copyright 2026 Deutsche Telekom IT GmbH
//
// SPDX-License-Identifier: Apache-2.0

package controller

import (
	"errors"
	"strings"

	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/utils/ptr"
	"sigs.k8s.io/controller-runtime/pkg/client"

	apiv1 "github.com/telekom/controlplane/api/api/v1"
	ctypes "github.com/telekom/controlplane/common/pkg/types"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
)

var _ = Describe("External inbound IdP API-domain CRD CEL admission", func() {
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

	newExposure := func(visibility apiv1.Visibility, failoverZones []ctypes.ObjectRef, extInbound *apiv1.ExposureExternalInboundIdentityProviders) *apiv1.ApiExposure {
		exp := &apiv1.ApiExposure{
			ObjectMeta: metav1.ObjectMeta{
				Name:      "ext-inbound-idp-cel-exp",
				Namespace: testNamespace,
			},
			Spec: apiv1.ApiExposureSpec{
				ApiBasePath: "/partner/v1",
				Upstreams:   []apiv1.Upstream{{Url: "https://backend.example.com/v1"}},
				Visibility:  visibility,
				Approval:    apiv1.Approval{Strategy: apiv1.ApprovalStrategySimple},
				Zone:        ctypes.ObjectRef{Name: "zone-a", Namespace: testEnvironment},
			},
		}
		if failoverZones != nil {
			exp.Spec.Traffic.Failover = &apiv1.ProviderFailover{Zones: failoverZones}
		}
		if extInbound != nil {
			exp.Spec.Security = &apiv1.Security{
				ExternalInboundIdentityProviders: extInbound,
			}
		}
		return exp
	}

	newSubscription := func(basePath string, failoverEnabled *bool, providers []apiv1.ExternalInboundIdentityProvider) *apiv1.ApiSubscription {
		sub := &apiv1.ApiSubscription{
			ObjectMeta: metav1.ObjectMeta{
				Name:      "ext-inbound-idp-cel-sub",
				Namespace: testNamespace,
			},
			Spec: apiv1.ApiSubscriptionSpec{
				ApiBasePath: basePath,
				Requestor: apiv1.Requestor{
					Application: ctypes.ObjectRef{Name: "consumer-app", Namespace: testNamespace},
				},
				Zone: ctypes.ObjectRef{Name: "zone-a", Namespace: testEnvironment},
			},
		}
		if failoverEnabled != nil {
			sub.Spec.Traffic.Failover = &apiv1.SubscriberFailover{Enabled: *failoverEnabled}
		}
		if providers != nil {
			sub.Spec.Security = &apiv1.SubscriberSecurity{
				ExternalInboundIdentityProviders: providers,
			}
		}
		return sub
	}

	Context("ApiExposure", func() {
		DescribeTable("accepts valid configurations",
			func(exposure *apiv1.ApiExposure) {
				Expect(k8sClient.Create(ctx, exposure, client.DryRunAll)).To(Succeed())
			},
			Entry("opted-in with visibility Zone and no failover",
				newExposure(apiv1.VisibilityZone, nil, &apiv1.ExposureExternalInboundIdentityProviders{Allowed: ptr.To(true)}),
			),
			Entry("opted-in with visibility Zone and empty failover zones",
				newExposure(apiv1.VisibilityZone, []ctypes.ObjectRef{}, &apiv1.ExposureExternalInboundIdentityProviders{Allowed: ptr.To(true)}),
			),
			Entry("opted-out with visibility World and provider failover",
				newExposure(apiv1.VisibilityWorld, []ctypes.ObjectRef{{Name: "zone-b", Namespace: testEnvironment}}, &apiv1.ExposureExternalInboundIdentityProviders{Allowed: ptr.To(false)}),
			),
			Entry("unset allowed with visibility Enterprise and provider failover",
				newExposure(apiv1.VisibilityEnterprise, []ctypes.ObjectRef{{Name: "zone-b", Namespace: testEnvironment}}, &apiv1.ExposureExternalInboundIdentityProviders{}),
			),
		)

		DescribeTable("rejects invalid opted-in configurations",
			func(exposure *apiv1.ApiExposure, expectedField, expectedMessage string) {
				err := k8sClient.Create(ctx, exposure, client.DryRunAll)
				Expect(causesOf(err)).To(causeAt(expectedField, expectedMessage))
			},
			Entry("visibility World",
				newExposure(apiv1.VisibilityWorld, nil, &apiv1.ExposureExternalInboundIdentityProviders{Allowed: ptr.To(true)}),
				"spec.visibility",
				`an API that accepts external inbound identity providers must have visibility "Zone"`,
			),
			Entry("visibility Enterprise",
				newExposure(apiv1.VisibilityEnterprise, nil, &apiv1.ExposureExternalInboundIdentityProviders{Allowed: ptr.To(true)}),
				"spec.visibility",
				`an API that accepts external inbound identity providers must have visibility "Zone"`,
			),
			Entry("provider failover enabled",
				newExposure(apiv1.VisibilityZone, []ctypes.ObjectRef{{Name: "zone-b", Namespace: testEnvironment}}, &apiv1.ExposureExternalInboundIdentityProviders{Allowed: ptr.To(true)}),
				"spec.traffic.failover",
				"an API that accepts external inbound identity providers must not use provider failover",
			),
		)
	})

	Context("ApiSubscription", func() {
		longBasePath := "/" + strings.Repeat("a", 520)
		truncatedBasePath := longBasePath[:256] + "..."

		DescribeTable("accepts valid configurations",
			func(subscription *apiv1.ApiSubscription) {
				Expect(k8sClient.Create(ctx, subscription, client.DryRunAll)).To(Succeed())
			},
			Entry("external inbound providers without failover",
				newSubscription("/partner/v1", nil, []apiv1.ExternalInboundIdentityProvider{
					{Name: "partner-a", ClientId: "client-1"},
				}),
			),
			Entry("external inbound providers with failover disabled",
				newSubscription("/partner/v1", ptr.To(false), []apiv1.ExternalInboundIdentityProvider{
					{Name: "partner-a", ClientId: "client-1"},
					{Name: "partner-b", ClientId: "client-2"},
				}),
			),
			Entry("failover enabled without external inbound providers and long base path",
				newSubscription(longBasePath, ptr.To(true), nil),
			),
		)

		DescribeTable("rejects failover combined with external inbound identity providers",
			func(basePath string, providers []apiv1.ExternalInboundIdentityProvider, expectedMessage string) {
				sub := newSubscription(basePath, ptr.To(true), providers)
				err := k8sClient.Create(ctx, sub, client.DryRunAll)
				Expect(causesOf(err)).To(ContainElement(SatisfyAll(
					HaveField("Field", "spec.traffic.failover.enabled"),
					HaveField("Message", HaveSuffix(": "+expectedMessage)),
				)))
			},
			Entry("single provider",
				"/partner/v1",
				[]apiv1.ExternalInboundIdentityProvider{{Name: "partner-a", ClientId: "client-1"}},
				`subscription "/partner/v1" uses external inbound identity provider "partner-a". Failover is not supported for subscriptions with an external inbound identity provider`,
			),
			Entry("two providers",
				"/partner/v1",
				[]apiv1.ExternalInboundIdentityProvider{
					{Name: "partner-a", ClientId: "client-1"},
					{Name: "partner-b", ClientId: "client-2"},
				},
				`subscription "/partner/v1" uses external inbound identity providers "partner-a", "partner-b". Failover is not supported for subscriptions with an external inbound identity provider`,
			),
			Entry("three or more providers",
				"/partner/v1",
				[]apiv1.ExternalInboundIdentityProvider{
					{Name: "partner-a", ClientId: "client-1"},
					{Name: "partner-b", ClientId: "client-2"},
					{Name: "partner-c", ClientId: "client-3"},
				},
				`subscription "/partner/v1" uses external inbound identity providers "partner-a", "partner-b" (and others). Failover is not supported for subscriptions with an external inbound identity provider`,
			),
			Entry("long apiBasePath truncated in diagnostic message",
				longBasePath,
				[]apiv1.ExternalInboundIdentityProvider{{Name: "partner-a", ClientId: "client-1"}},
				`subscription "`+truncatedBasePath+`" uses external inbound identity provider "partner-a". Failover is not supported for subscriptions with an external inbound identity provider`,
			),
		)

		DescribeTable("rejects duplicate IdP names within a subscription",
			func(providers []apiv1.ExternalInboundIdentityProvider) {
				sub := newSubscription("/partner/v1", nil, providers)
				err := k8sClient.Create(ctx, sub, client.DryRunAll)
				Expect(causesOf(err)).To(causeAt("spec.security.externalInboundIdentityProviders[1]", "Duplicate value"))
			},
			Entry("with the same clientId", []apiv1.ExternalInboundIdentityProvider{
				{Name: "partner-a", ClientId: "client-1"},
				{Name: "partner-a", ClientId: "client-1"},
			}),
			Entry("with a different clientId", []apiv1.ExternalInboundIdentityProvider{
				{Name: "partner-a", ClientId: "client-1"},
				{Name: "partner-a", ClientId: "client-2"},
			}),
		)

		DescribeTable("rejects invalid IdP resource-name formats",
			func(name string) {
				sub := newSubscription("/partner/v1", nil, []apiv1.ExternalInboundIdentityProvider{
					{Name: name, ClientId: "client-1"},
				})
				err := k8sClient.Create(ctx, sub, client.DryRunAll)
				Expect(causesOf(err)).To(causeAt("spec.security.externalInboundIdentityProviders[0].name", "should match"))
			},
			Entry("uppercase and space", "Partner A"),
			Entry("underscore", "partner_a"),
			Entry("consecutive hyphens", "partner--a"),
		)
	})
})
