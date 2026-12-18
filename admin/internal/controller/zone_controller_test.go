// Copyright 2025 Deutsche Telekom IT GmbH
//
// SPDX-License-Identifier: Apache-2.0

package controller

import (
	"strings"

	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/event"
	"sigs.k8s.io/controller-runtime/pkg/reconcile"

	adminv1 "github.com/telekom/controlplane/admin/api/v1"
	"github.com/telekom/controlplane/common/pkg/condition"
	"github.com/telekom/controlplane/common/pkg/config"
	"github.com/telekom/controlplane/common/pkg/types"
	gatewayv1 "github.com/telekom/controlplane/gateway/api/v1"
	identityv1 "github.com/telekom/controlplane/identity/api/v1"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
)

func newZone(name string) *adminv1.Zone {
	identityAdminURL := "https://test-iris.de/auth/admin/realms"

	return &adminv1.Zone{
		ObjectMeta: metav1.ObjectMeta{
			Name:      name,
			Namespace: testEnvironment,
			Labels: map[string]string{
				config.EnvironmentLabelKey: testEnvironment,
			},
		},
		Spec: adminv1.ZoneSpec{
			IdentityProviders: []adminv1.IdentityProviderConfig{{
				Name: "primary",
				Admin: adminv1.IdentityProviderAdminConfig{
					Url:      identityAdminURL,
					ClientId: "test-idp-admin-id",
					UserName: "test-idp-admin-username",
					Password: "test-idp-admin-password",
				},
				IssuerHostname: "test-iris.de",
				TokenUrl:       "https://test-iris.de/auth/realms/test/protocol/openid-connect/token",
			}},
			Gateways: []adminv1.GatewayConfig{{
				Name: "standard",
				Admin: adminv1.GatewayAdminConfig{
					Url:                 "https://test-stargate.de/admin-api",
					IdentityProviderRef: "primary",
				},
			}},
			Presets: []adminv1.Preset{{
				Name: "default", Type: adminv1.GatewayTypeAPI, Default: true, GatewayRef: "standard", IdentityProviderRef: "primary",
				Urls: []adminv1.UrlConfig{{Hostname: "test-stargate.de", BasePath: "/"}},
			}},
			Redis: &adminv1.RedisConfig{
				Host:      "http://test-redis.de/",
				Port:      123,
				Password:  "test-redis-password",
				EnableTLS: true,
			},
			Visibility: adminv1.ZoneVisibilityWorld,
		},
	}
}

var _ = Describe("Zone Controller", func() {
	Context("External inbound identity provider schema", func() {
		// Preserve explicit empty arrays and missing names that typed Go fields cannot express.
		withAllowed := func(allowed []any) *unstructured.Unstructured {
			raw, err := runtime.DefaultUnstructuredConverter.ToUnstructured(newZone("allowlist"))
			Expect(err).NotTo(HaveOccurred())
			zone := &unstructured.Unstructured{Object: raw}
			zone.SetGroupVersionKind(adminv1.GroupVersion.WithKind("Zone"))
			Expect(unstructured.SetNestedField(raw, allowed, "spec", "externalIdentityProviders", "inbound", "allowed")).To(Succeed())
			return zone
		}

		It("accepts an empty allowlist and defaults exposure acceptance to false", func() {
			zone := withAllowed([]any{})
			Expect(k8sClient.Create(ctx, zone, client.DryRunAll)).To(Succeed())
			value, found, err := unstructured.NestedBool(zone.Object, "spec", "externalIdentityProviders", "inbound", "allowedByDefault")
			Expect(err).NotTo(HaveOccurred())
			Expect(found).To(BeTrue())
			Expect(value).To(BeFalse())
		})

		DescribeTable("rejects invalid provider references", func(allowed ...any) {
			err := k8sClient.Create(ctx, withAllowed(allowed), client.DryRunAll)
			Expect(errors.IsInvalid(err)).To(BeTrue())
			Expect(err.Error()).To(ContainSubstring("spec.externalIdentityProviders.inbound.allowed"))
		},
			Entry("missing name", map[string]any{}),
			Entry("empty name", map[string]any{"name": ""}),
			Entry("malformed name", map[string]any{"name": "partner--a"}),
			Entry("overlong name", map[string]any{"name": strings.Repeat("a", 64)}),
			Entry("duplicate names", map[string]any{"name": "partner-a"}, map[string]any{"name": "partner-a"}),
		)
	})

	Context("When reconciling a zone", func() {
		BeforeEach(func() {
			By("creating the Environment prerequisite")
			env := &adminv1.Environment{}
			err := k8sClient.Get(ctx, client.ObjectKey{Name: testEnvironment, Namespace: testEnvironment}, env)
			if errors.IsNotFound(err) {
				env = &adminv1.Environment{
					ObjectMeta: metav1.ObjectMeta{
						Name:      testEnvironment,
						Namespace: testEnvironment,
						Labels:    map[string]string{config.EnvironmentLabelKey: testEnvironment},
					},
					Spec: adminv1.EnvironmentSpec{RealmName: testEnvironment},
				}
				Expect(k8sClient.Create(ctx, env)).To(Succeed())
			} else {
				Expect(err).NotTo(HaveOccurred())
			}
		})

		It("reaches Ready before allowlisted providers are registered", func() {
			zone := newZone("external-providers")
			zone.Spec.Features = []adminv1.Feature{{Name: adminv1.FeatureExternalInboundIdp, Enabled: true}}
			zone.Spec.ExternalIdentityProviders = &adminv1.ExternalIdentityProvidersConfig{
				Inbound: &adminv1.ExternalInboundIdentityProvidersConfig{
					Allowed: []adminv1.ExternalIdentityProviderRef{{Name: "partner-a"}, {Name: "partner-b"}},
				},
			}
			Expect(k8sClient.Create(ctx, zone)).To(Succeed())
			DeferCleanup(func() {
				Expect(client.IgnoreNotFound(k8sClient.Delete(ctx, zone))).To(Succeed())
			})
			Eventually(func(g Gomega) {
				g.Expect(k8sClient.Get(ctx, client.ObjectKeyFromObject(zone), zone)).To(Succeed())
				g.Expect(meta.IsStatusConditionTrue(zone.Status.Conditions, condition.ConditionTypeReady)).To(BeTrue())
				g.Expect(zone.Spec.AllowedExternalInboundIdentityProviderNames()).To(ConsistOf("partner-a", "partner-b"))
			}, timeout, interval).Should(Succeed())

			By("replacing an unused entry and opting exposures in by default")
			Eventually(func(g Gomega) {
				g.Expect(k8sClient.Get(ctx, client.ObjectKeyFromObject(zone), zone)).To(Succeed())
				inbound := zone.Spec.ExternalIdentityProviders.Inbound
				inbound.Allowed = []adminv1.ExternalIdentityProviderRef{{Name: "partner-b"}, {Name: "partner-c"}}
				inbound.AllowedByDefault = true
				g.Expect(k8sClient.Update(ctx, zone)).To(Succeed())
			}, timeout, interval).Should(Succeed())
			Expect(zone.Spec.AllowedExternalInboundIdentityProviderNames()).To(ConsistOf("partner-b", "partner-c"))
			Expect(zone.Spec.ExternalIdentityProviders.Inbound.AllowedByDefault).To(BeTrue())
		})

		It("should reach Ready and populate status", func() {
			zone := newZone("smoke-zone")
			zone.Spec.ManagedRoutes = &adminv1.ManagedRoutesConfig{
				Routes: []adminv1.ManagedRouteConfig{{
					Name: "team-api",
					Path: "/team/v1",
					Url:  "https://team.de/v1",
					Type: adminv1.ManagedRouteTypeTeamAPI,
				}},
			}

			By("creating the Zone resource")
			Expect(k8sClient.Create(ctx, zone)).To(Succeed())
			DeferCleanup(func() {
				Expect(client.IgnoreNotFound(k8sClient.Delete(ctx, zone))).To(Succeed())
			})

			By("waiting for the zone to become Ready")
			Eventually(func(g Gomega) {
				got := &adminv1.Zone{}
				g.Expect(k8sClient.Get(ctx, client.ObjectKeyFromObject(zone), got)).To(Succeed())
				g.Expect(meta.IsStatusConditionTrue(got.Status.Conditions, condition.ConditionTypeReady)).To(BeTrue())

				By("verifying the namespace was created")
				VerifyNamespace(ctx, g, got.Status.Namespace)

				By("verifying core status references are populated")
				g.Expect(got.Status.Namespace).NotTo(BeEmpty())
				g.Expect(got.Status.IdentityProvider).NotTo(BeNil())
				g.Expect(got.Status.IdentityRealm).NotTo(BeNil())
				g.Expect(got.Status.InternalIdentityRealm).NotTo(BeNil())
				g.Expect(got.Status.Gateways).To(HaveLen(1))
				g.Expect(got.Status.Gateways[0].AdminClient).NotTo(BeNil())
				g.Expect(got.Status.TeamApiIdentityRealm).NotTo(BeNil())
				g.Expect(got.Status.ManagedRoutes).NotTo(BeEmpty())

				By("verifying links are populated")
				g.Expect(got.Status.Presets).To(HaveLen(1))
				g.Expect(got.Status.Presets[0].Links.Url).NotTo(BeEmpty())
				g.Expect(got.Status.Presets[0].Links.Issuer).NotTo(BeEmpty())
				g.Expect(got.Status.Presets[0].Links.LmsIssuer).NotTo(BeEmpty())
			}, timeout, interval).Should(Succeed())
		})
	})

	Context("When environment name differs from realmName (decoupling)", func() {
		const (
			decoupledEnvName   = "playground"
			decoupledRealmName = "myrealm"
		)

		It("should create realm CRs with spec.realmName, not metadata.name", func() {
			By("creating the decoupled environment namespace and resource")
			envNs := &corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: decoupledEnvName}}
			Expect(client.IgnoreAlreadyExists(k8sClient.Create(ctx, envNs))).To(Succeed())

			env := &adminv1.Environment{
				ObjectMeta: metav1.ObjectMeta{
					Name:      decoupledEnvName,
					Namespace: decoupledEnvName,
					Labels: map[string]string{
						config.EnvironmentLabelKey: decoupledEnvName,
					},
				},
				Spec: adminv1.EnvironmentSpec{
					RealmName: decoupledRealmName,
				},
			}
			Expect(client.IgnoreAlreadyExists(k8sClient.Create(ctx, env))).To(Succeed())

			By("creating a zone in the decoupled environment")
			zone := newZone("zone-decoupled")
			zone.Namespace = decoupledEnvName
			zone.Labels[config.EnvironmentLabelKey] = decoupledEnvName
			zone.Spec.ManagedRoutes = nil // simplify
			zone.Spec.IdentityProviders[0].AllowedOrigins = []string{"https://app.example.com"}
			Expect(k8sClient.Create(ctx, zone)).To(Succeed())
			DeferCleanup(func() {
				Expect(client.IgnoreNotFound(k8sClient.Delete(ctx, zone))).To(Succeed())
			})

			Eventually(func(g Gomega) {
				got := &adminv1.Zone{}
				err := k8sClient.Get(ctx, client.ObjectKeyFromObject(zone), got)
				g.Expect(err).NotTo(HaveOccurred())
				g.Expect(meta.IsStatusConditionTrue(got.Status.Conditions, condition.ConditionTypeReady)).To(BeTrue())

				expectedNs := decoupledEnvName + "--zone-decoupled"

				// Identity Realm named after realmName, not env name
				identityRealm := &identityv1.Realm{}
				err = k8sClient.Get(ctx, client.ObjectKey{Namespace: expectedNs, Name: decoupledRealmName}, identityRealm)
				g.Expect(err).NotTo(HaveOccurred(), "identity realm should be named %q", decoupledRealmName)
				g.Expect(identityRealm.Labels[config.EnvironmentLabelKey]).To(Equal(decoupledEnvName),
					"environment label should be the env name, not the realm name")
				g.Expect(identityRealm.Spec.AllowedOrigins).To(Equal([]string{"https://app.example.com"}))
				g.Expect(got.Status.RealmName).To(Equal(decoupledRealmName))
				internalRealm := &identityv1.Realm{}
				g.Expect(k8sClient.Get(ctx, client.ObjectKey{Namespace: expectedNs, Name: "rover"}, internalRealm)).To(Succeed())
				g.Expect(internalRealm.Spec.AllowedOrigins).To(BeEmpty())

				// Issuer URLs contain the realmName, not the environment name
				g.Expect(got.Status.Presets[0].Links.Issuer).To(ContainSubstring("/auth/realms/" + decoupledRealmName))
				g.Expect(got.Status.Presets[0].Links.LmsIssuer).To(ContainSubstring("/auth/realms/" + decoupledRealmName))
			}, timeout, interval).Should(Succeed())

			By("removing origins from the zone")
			Expect(k8sClient.Get(ctx, client.ObjectKeyFromObject(zone), zone)).To(Succeed())
			zone.Spec.IdentityProviders[0].AllowedOrigins = nil
			Expect(k8sClient.Update(ctx, zone)).To(Succeed())
			Eventually(func(g Gomega) {
				identityRealm := &identityv1.Realm{}
				g.Expect(k8sClient.Get(ctx, client.ObjectKey{Namespace: decoupledEnvName + "--zone-decoupled", Name: decoupledRealmName}, identityRealm)).To(Succeed())
				g.Expect(identityRealm.Spec.AllowedOrigins).To(BeEmpty())
			}, timeout, interval).Should(Succeed())

			By("rejecting duplicate origins at the Zone CRD boundary")
			duplicateZone := newZone("duplicate-origins")
			duplicateZone.Namespace = decoupledEnvName
			duplicateZone.Labels[config.EnvironmentLabelKey] = decoupledEnvName
			duplicateZone.Spec.IdentityProviders[0].AllowedOrigins = []string{"https://app.example.com", "https://app.example.com"}
			Expect(errors.IsInvalid(k8sClient.Create(ctx, duplicateZone))).To(BeTrue())

			By("rejecting non-origin URL components at the Zone CRD boundary")
			for _, invalidOrigin := range []struct {
				name   string
				origin string
			}{
				{name: "invalid-origin", origin: "not-a-url"},
				{name: "origin-path", origin: "https://example.com/path"},
				{name: "origin-query", origin: "https://example.com?x=1"},
				{name: "origin-fragment", origin: "https://example.com#fragment"},
				{name: "origin-userinfo", origin: "https://user@example.com"},
				{name: "origin-empty-port", origin: "https://example.com:"},
				{name: "origin-port-too-long", origin: "https://example.com:123456"},
			} {
				zone := newZone(invalidOrigin.name)
				zone.Namespace = decoupledEnvName
				zone.Labels[config.EnvironmentLabelKey] = decoupledEnvName
				zone.Spec.IdentityProviders[0].AllowedOrigins = []string{invalidOrigin.origin}
				Expect(errors.IsInvalid(k8sClient.Create(ctx, zone))).To(BeTrue(), invalidOrigin.name)
			}

			By("accepting serialized origins with custom schemes and the wildcard")
			validOriginZone := newZone("valid-origin")
			validOriginZone.Namespace = decoupledEnvName
			validOriginZone.Labels[config.EnvironmentLabelKey] = decoupledEnvName
			validOriginZone.Spec.IdentityProviders[0].AllowedOrigins = []string{"ftp://example.com:21", "custom://service.example.com", "https://localhost:8443", "http://192.168.0.1:8080", "https://[2001:db8::1]:443", "*"}
			Expect(k8sClient.Create(ctx, validOriginZone)).To(Succeed())
			DeferCleanup(func() {
				Expect(client.IgnoreNotFound(k8sClient.Delete(ctx, validOriginZone))).To(Succeed())
			})
		})
	})

	Context("When a managed sub-resource changes readiness", func() {
		It("should map a labeled sub-resource directly to its Zone", func() {
			zone := newZone("direct-map")
			Expect(k8sClient.Create(ctx, zone)).To(Succeed())
			DeferCleanup(func() {
				Expect(client.IgnoreNotFound(k8sClient.Delete(ctx, zone))).To(Succeed())
			})

			child := &identityv1.IdentityProvider{ObjectMeta: metav1.ObjectMeta{Labels: map[string]string{
				config.EnvironmentLabelKey:   testEnvironment,
				config.BuildLabelKey("zone"): zone.Name,
				config.DomainLabelKey:        "admin",
			}}}
			requests := (&ZoneReconciler{Client: k8sClient}).mapSubResourceToZone(ctx, child)
			Expect(requests).To(Equal([]reconcile.Request{{NamespacedName: client.ObjectKeyFromObject(zone)}}))
		})

		It("should ignore a sub-resource from another domain", func() {
			child := &gatewayv1.Route{ObjectMeta: metav1.ObjectMeta{Labels: map[string]string{
				config.EnvironmentLabelKey:   testEnvironment,
				config.BuildLabelKey("zone"): "direct-map",
				config.DomainLabelKey:        "event",
			}}}
			Expect(AdminDomainPredicate.Create(event.CreateEvent{Object: child})).To(BeFalse())
		})

		It("should reconcile the Zone for every managed custom-resource kind", func() {
			zone := newZone("watched-children")
			Expect(k8sClient.Create(ctx, zone)).To(Succeed())
			DeferCleanup(func() {
				Expect(client.IgnoreNotFound(k8sClient.Delete(ctx, zone))).To(Succeed())
			})

			Eventually(func(g Gomega) {
				g.Expect(k8sClient.Get(ctx, client.ObjectKeyFromObject(zone), zone)).To(Succeed())
				g.Expect(meta.IsStatusConditionTrue(zone.Status.Conditions, condition.ConditionTypeReady)).To(BeTrue())
			}, timeout, interval).Should(Succeed())

			children := []struct {
				kind string
				list types.ObjectList
			}{
				{"IdentityProvider", &identityv1.IdentityProviderList{}},
				{"Realm", &identityv1.RealmList{}},
				{"Client", &identityv1.ClientList{}},
				{"Gateway", &gatewayv1.GatewayList{}},
				{"Consumer", &gatewayv1.ConsumerList{}},
				{"Route", &gatewayv1.RouteList{}},
			}
			for _, tc := range children {
				By("degrading " + tc.kind)
				Expect(k8sClient.List(ctx, tc.list, client.InNamespace(zone.Status.Namespace))).To(Succeed())
				items := tc.list.GetItems()
				Expect(items).NotTo(BeEmpty())
				child := items[0]
				child.SetCondition(condition.NewNotReadyCondition("SelfHealing", "waiting for self-healing"))
				Expect(k8sClient.Status().Update(ctx, child)).To(Succeed())

				Eventually(func(g Gomega) {
					events := &corev1.EventList{}
					g.Expect(k8sClient.List(ctx, events, client.InNamespace(zone.Namespace))).To(Succeed())
					g.Expect(events.Items).To(ContainElement(SatisfyAll(
						HaveField("Reason", condition.ReasonSubResourceNotReady),
						HaveField("Message", And(ContainSubstring(tc.kind), ContainSubstring(child.GetName()))),
					)))
				}, timeout, interval).Should(Succeed())
			}
		})
	})
})
