// Copyright 2025 Deutsche Telekom IT GmbH
//
// SPDX-License-Identifier: Apache-2.0

package zone

import (
	"errors"
	"fmt"
	"strings"

	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/meta"
	"sigs.k8s.io/controller-runtime/pkg/client"

	adminv1 "github.com/telekom/controlplane/admin/api/v1"
	"github.com/telekom/controlplane/admin/internal/handler/util/naming"
	"github.com/telekom/controlplane/common/pkg/condition"
	config "github.com/telekom/controlplane/common/pkg/config"
	"github.com/telekom/controlplane/common/pkg/errors/ctrlerrors"
	"github.com/telekom/controlplane/common/pkg/test/mock"
	ctypes "github.com/telekom/controlplane/common/pkg/types"
	"github.com/telekom/controlplane/common/pkg/util/contextutil"
	gatewayapi "github.com/telekom/controlplane/gateway/api/v1"
	identityapi "github.com/telekom/controlplane/identity/api/v1"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
)

var _ = DescribeTable("gatewayNamePrefix",
	func(current, realmName string, legacyNaming bool, expected string) {
		Expect(gatewayNamePrefix(current, realmName, legacyNaming)).To(Equal(expected))
	},
	Entry("set from the realm", "", "bond", false, "bond"),
	Entry("realm replaces an existing prefix", "old", "bond", false, "bond"),
	Entry("default realm is prefixed without legacy naming", "", "default", false, "default"),
	Entry("legacy naming omits the prefix of the default realm", "", "default", true, ""),
	Entry("legacy naming keeps an existing prefix of the default realm", "default", "default", true, "default"),
	Entry("legacy naming prefixes other realms", "", "bond", true, "bond"),
	Entry("realm name with a double hyphen is no prefix", "", "qa--blue", false, ""),
	Entry("too long realm name is no prefix", "", strings.Repeat("a", 64), false, ""),
	Entry("invalid realm name keeps an existing prefix", "bond", "qa--blue", false, "bond"),
)

var _ = Describe("Zone Handler", func() {
	var zone *adminv1.Zone
	var zoneIdx int

	BeforeEach(func() {
		zoneIdx++
		zone = newTestZone(fmt.Sprintf("zone-%d", zoneIdx))
		Expect(k8sClient.Create(ctx, zone)).To(Succeed())
		Expect(k8sClient.Get(ctx, client.ObjectKeyFromObject(zone), zone)).To(Succeed())
	})

	AfterEach(func() { Expect(client.IgnoreNotFound(k8sClient.Delete(ctx, zone))).To(Succeed()) })

	It("reconciles named infrastructure and publishes sorted preset status", func() {
		zone.Spec.Gateways = append(zone.Spec.Gateways, adminv1.GatewayConfig{
			Name: "ai", Admin: adminv1.GatewayAdminConfig{IdentityProviderRef: "primary", Url: "https://ai.example.com/admin-api"},
		})
		zone.Spec.Presets = append(zone.Spec.Presets,
			adminv1.Preset{Name: "consumer-failover", Type: adminv1.GatewayTypeAPI, GatewayRef: "standard", IdentityProviderRef: "primary", TokenUrl: "https://tokens.example.com/failover", Urls: []adminv1.UrlConfig{{Hostname: "failover.example.com", BasePath: "/"}}, Features: []adminv1.Feature{{Name: adminv1.FeatureConsumerFailover, Enabled: true}}},
			adminv1.Preset{Name: "ai", Type: adminv1.GatewayTypeAI, Default: true, GatewayRef: "ai", IdentityProviderRef: "primary", Urls: []adminv1.UrlConfig{{Hostname: "ai.example.com", BasePath: "/"}}},
		)

		handler := newTestHandler()
		Expect(handler.CreateOrUpdate(newTestContext(zone), zone)).To(Succeed())
		markSubResourcesReady(zone)
		Expect(handler.CreateOrUpdate(newTestContext(zone), zone)).To(Succeed())
		Expect(zone.Status.Gateways).To(HaveLen(2))
		Expect(zone.Status.Presets).To(HaveLen(3))
		Expect(zone.Status.Presets[0].Name).To(Equal("ai"))
		defaultStatus, err := zone.Status.GetPreset("default")
		Expect(err).NotTo(HaveOccurred())
		Expect(defaultStatus.GatewayRef.Name).To(Equal(naming.ForGateway(zone, "standard")))
		Expect(defaultStatus.IdentityProviderRef.Name).To(Equal(naming.ForIdentityProvider(zone, "primary")))
		failover, err := zone.Status.GetPreset("consumer-failover")
		Expect(err).NotTo(HaveOccurred())
		Expect(failover.Links.Url).To(Equal("https://failover.example.com/"))
		Expect(failover.Links.TokenUrl).To(Equal("https://tokens.example.com/failover"))
		ai, err := zone.Status.GetPreset("ai")
		Expect(err).NotTo(HaveOccurred())
		Expect(ai.GatewayRef.Name).To(Equal(naming.ForGateway(zone, "ai")))
		Expect(zone.Spec.FeaturesSupported(adminv1.GatewayTypeAI)).To(BeTrue())

		idps := &identityapi.IdentityProviderList{}
		gateways := &gatewayapi.GatewayList{}
		consumers := &gatewayapi.ConsumerList{}
		clients := &identityapi.ClientList{}
		Expect(k8sClient.List(ctx, idps, client.InNamespace(zone.Status.Namespace))).To(Succeed())
		Expect(k8sClient.List(ctx, gateways, client.InNamespace(zone.Status.Namespace))).To(Succeed())
		Expect(k8sClient.List(ctx, consumers, client.InNamespace(zone.Status.Namespace))).To(Succeed())
		Expect(k8sClient.List(ctx, clients, client.InNamespace(zone.Status.Namespace))).To(Succeed())
		Expect(idps.Items).To(HaveLen(1))
		Expect(gateways.Items).To(HaveLen(2))
		Expect(consumers.Items).To(HaveLen(2))
		Expect(consumers.Items).To(ContainElements(
			HaveField("Name", naming.ForGatewayConsumer(zone, "standard")),
			HaveField("Name", naming.ForGatewayConsumer(zone, "ai")),
		))
		Expect(clients.Items).To(HaveLen(1))
		Expect(clients.Items[0].Name).To(Equal(naming.ForGatewayAdminClient(naming.ForIdentityProvider(zone, "primary"))))
		Expect(clients.Items[0].Spec.ClientId).To(Equal("rover"))
		Expect(clients.Items[0].Spec.ClientSecret).NotTo(BeEmpty())
		Expect(zone.Status.RealmName).NotTo(BeEmpty())
		for i := range gateways.Items {
			Expect(gateways.Items[i].Spec.NamePrefix).To(Equal(zone.Status.RealmName))
			Expect(gateways.Items[i].Spec.Admin.ClientId).To(Equal("rover"))
			Expect(gateways.Items[i].Spec.Admin.ClientSecret).To(Equal(clients.Items[0].Spec.ClientSecret))
		}
		for _, gw := range zone.Status.Gateways {
			Expect(gw.AdminClient.Name).To(Equal(clients.Items[0].Name))
		}

		zone.Spec.Presets = append(zone.Spec.Presets[:1], zone.Spec.Presets[2:]...)
		Expect(handler.CreateOrUpdate(newTestContext(zone), zone)).To(Succeed())
		Expect(zone.Status.Presets).To(HaveLen(2))
		Expect(zone.Status.Gateways).To(HaveLen(2))
	})

	It("publishes the union of preset types on each gateway status", func() {
		zone.Spec.Presets = append(zone.Spec.Presets, adminv1.Preset{
			Name: "ai", Type: adminv1.GatewayTypeAI, Default: true, GatewayRef: "standard", IdentityProviderRef: "primary",
			Urls: []adminv1.UrlConfig{{Hostname: "ai.example.com", BasePath: "/"}},
		})

		handler := newTestHandler()
		Expect(handler.CreateOrUpdate(newTestContext(zone), zone)).To(Succeed())
		markSubResourcesReady(zone)
		Expect(handler.CreateOrUpdate(newTestContext(zone), zone)).To(Succeed())

		status, err := zone.Status.GetGateway("standard")
		Expect(err).NotTo(HaveOccurred())
		Expect(status.Types).To(ConsistOf(adminv1.GatewayTypeAPI, adminv1.GatewayTypeAI))
	})

	It("creates identity routes on an AI-only gateway", func() {
		zone.Spec.Gateways = append(zone.Spec.Gateways, adminv1.GatewayConfig{
			Name:  "ai",
			Admin: adminv1.GatewayAdminConfig{IdentityProviderRef: "primary", Url: "https://ai.example.com/admin-api"},
		})
		zone.Spec.Presets = append(zone.Spec.Presets, adminv1.Preset{
			Name: "ai", Type: adminv1.GatewayTypeAI, Default: true, GatewayRef: "ai", IdentityProviderRef: "primary",
			Urls: []adminv1.UrlConfig{{Hostname: "ai.example.com", BasePath: "/"}},
		})

		handler := newTestHandler()
		Expect(handler.CreateOrUpdate(newTestContext(zone), zone)).To(Succeed())
		markSubResourcesReady(zone)
		Expect(handler.CreateOrUpdate(newTestContext(zone), zone)).To(Succeed())

		route := &gatewayapi.Route{}
		key := client.ObjectKey{
			Namespace: zone.Status.Namespace,
			Name:      naming.ForGateway(zone, "ai") + "--" + zone.Status.RealmName + "--issuer",
		}
		Expect(k8sClient.Get(ctx, key, route)).To(Succeed())
		Expect(route.Spec.Hostnames).To(ConsistOf("ai.example.com"))

		// Each gateway serves both the default and internal realms. The fixture
		// declares no managed routes, so there is no team-api realm.
		routes := &gatewayapi.RouteList{}
		Expect(k8sClient.List(ctx, routes, client.InNamespace(zone.Status.Namespace))).To(Succeed())
		Expect(routes.Items).To(HaveLen(2*2*len(identityRouteConfigs) + 2))
		Expect(zone.Status.IdentityRoutes).To(HaveLen(2 * 2 * len(identityRouteConfigs)))
		for _, ref := range zone.Status.IdentityRoutes {
			Expect(k8sClient.Get(ctx, ref.K8s(), &gatewayapi.Route{})).To(Succeed())
		}
	})

	DescribeTable("serves internal realm OIDC metadata on every gateway",
		func(visibility adminv1.ZoneVisibility, prefix string) {
			zone.Spec.Visibility = visibility
			zone.Spec.Presets[0].Urls[0].BasePath = "/v1"
			zone.Spec.Gateways = append(zone.Spec.Gateways, adminv1.GatewayConfig{
				Name: "ai", Admin: adminv1.GatewayAdminConfig{IdentityProviderRef: "primary", Url: "https://ai.example.com/admin-api"},
			})
			zone.Spec.Presets = append(zone.Spec.Presets, adminv1.Preset{
				Name: "ai", Type: adminv1.GatewayTypeAI, Default: true, GatewayRef: "ai", IdentityProviderRef: "primary",
				Urls: []adminv1.UrlConfig{{Hostname: "ai.example.com", BasePath: "/v1"}},
			})
			handler := newTestHandler()
			Expect(handler.CreateOrUpdate(newTestContext(zone), zone)).To(Succeed())
			markSubResourcesReady(zone)
			Expect(handler.CreateOrUpdate(newTestContext(zone), zone)).To(Succeed())

			for _, gateway := range zone.Spec.Gateways {
				for _, cfg := range identityRouteConfigs {
					route := &gatewayapi.Route{}
					Expect(k8sClient.Get(ctx, client.ObjectKey{
						Namespace: zone.Status.Namespace,
						Name:      naming.ForGateway(zone, gateway.Name) + "--" + zone.Status.InternalIdentityRealm.Name + "--" + cfg.suffix,
					}, route)).To(Succeed())
					Expect(route.Spec.Paths).To(ConsistOf(prefix + fmt.Sprintf(cfg.downstreamPathFmt, "rover")))
					Expect(route.Spec.Backend.Upstreams).To(HaveLen(1))
					Expect(route.Spec.Backend.Upstreams[0].Hostname).To(Equal("localhost"))
					Expect(route.Spec.Backend.Upstreams[0].Port).To(Equal(jumperIdentityPort))
					Expect(route.Spec.Backend.Upstreams[0].Path).To(Equal(fmt.Sprintf(cfg.upstreamPathFmt, "rover")))
					Expect(route.Spec.PassThrough).To(BeTrue())
					Expect(route.Labels).To(HaveKeyWithValue(config.DomainLabelKey, domainName))
				}
			}
		},
		Entry("enterprise", adminv1.ZoneVisibilityEnterprise, ""),
		Entry("world", adminv1.ZoneVisibilityWorld, spacegatePathPrefix),
	)

	It("uses the resolved internal realm issuer for gateway admin and presets in world zones", func() {
		zone.Spec.Visibility = adminv1.ZoneVisibilityWorld
		handler := newTestHandler()
		Expect(handler.CreateOrUpdate(newTestContext(zone), zone)).To(Succeed())
		markSubResourcesReady(zone)
		Expect(handler.CreateOrUpdate(newTestContext(zone), zone)).To(Succeed())

		internalIssuer := "https://" + testInternalIssuerHost + "/auth/realms/" + zone.Status.InternalIdentityRealm.Name
		Expect(zone.Status.Gateways).NotTo(BeEmpty())
		for _, status := range zone.Status.Gateways {
			gateway := &gatewayapi.Gateway{}
			Expect(k8sClient.Get(ctx, status.Gateway.K8s(), gateway)).To(Succeed())
			Expect(gateway.Spec.Admin.IssuerUrl).To(Equal(internalIssuer))
		}
		Expect(zone.Status.Presets).NotTo(BeEmpty())
		for _, preset := range zone.Status.Presets {
			Expect(preset.Links.Issuer).To(Equal("https://test-iris.de/auth/realms/" + zone.Status.IdentityRealm.Name))
			Expect(preset.Links.InternalIssuer).To(Equal(internalIssuer))
		}
	})

	It("serves identity routes without the preset base path so LmsIssuer resolves", func() {
		zone.Spec.Presets[0].Urls[0].BasePath = "/v1"

		handler := newTestHandler()
		Expect(handler.CreateOrUpdate(newTestContext(zone), zone)).To(Succeed())
		markSubResourcesReady(zone)
		Expect(handler.CreateOrUpdate(newTestContext(zone), zone)).To(Succeed())

		route := &gatewayapi.Route{}
		key := client.ObjectKey{
			Namespace: zone.Status.Namespace,
			Name:      naming.ForGateway(zone, "standard") + "--" + zone.Status.RealmName + "--issuer",
		}
		Expect(k8sClient.Get(ctx, key, route)).To(Succeed())
		// The fixture zone is World-visible, so the advertised LmsIssuer is
		// https://<host>/spacegate/auth/realms/<realm>; the base path is not part of it.
		Expect(route.Spec.Paths).To(ConsistOf(spacegatePathPrefix + "/auth/realms/" + zone.Status.RealmName))

		preset, err := zone.Status.GetPreset("default")
		Expect(err).NotTo(HaveOccurred())
		Expect(preset.Links.LmsIssuer).To(Equal("https://test-stargate.de" + route.Spec.Paths[0]))
		Expect(preset.Links.Url).To(Equal("https://test-stargate.de/v1"))
	})

	It("preserves managed route behavior on the default preset", func() {
		zone.Spec.ManagedRoutes = &adminv1.ManagedRoutesConfig{Routes: []adminv1.ManagedRouteConfig{{Name: "proxy", Path: "/proxy", Url: "https://backend.example.com/base", Type: adminv1.ManagedRouteTypeProxy}}}
		handler := newTestHandler()
		Expect(handler.CreateOrUpdate(newTestContext(zone), zone)).To(Succeed())
		markSubResourcesReady(zone)
		Expect(handler.CreateOrUpdate(newTestContext(zone), zone)).To(Succeed())
		route := &gatewayapi.Route{}
		Expect(k8sClient.Get(ctx, client.ObjectKey{Namespace: zone.Status.Namespace, Name: naming.ForGateway(zone, "standard") + "--proxy"}, route)).To(Succeed())
		Expect(route.Spec.GatewayRef.Name).To(Equal(naming.ForGateway(zone, "standard")))
		Expect(route.Spec.Hostnames).To(Equal([]string{"test-stargate.de"}))
	})

	It("keeps the percent-encoding of the managed route upstream path", func() {
		zone.Spec.ManagedRoutes = &adminv1.ManagedRoutesConfig{Routes: []adminv1.ManagedRouteConfig{{Name: "proxy", Path: "/proxy", Url: "https://backend.example.com/api/url%20encoded%20path", Type: adminv1.ManagedRouteTypeProxy}}}
		handler := newTestHandler()
		Expect(handler.CreateOrUpdate(newTestContext(zone), zone)).To(Succeed())
		markSubResourcesReady(zone)
		Expect(handler.CreateOrUpdate(newTestContext(zone), zone)).To(Succeed())
		route := &gatewayapi.Route{}
		Expect(k8sClient.Get(ctx, client.ObjectKey{Namespace: zone.Status.Namespace, Name: naming.ForGateway(zone, "standard") + "--proxy"}, route)).To(Succeed())
		Expect(route.Spec.Backend.Upstreams).To(HaveLen(1))
		Expect(route.Spec.Backend.Upstreams[0].Path).To(Equal("/api/url%20encoded%20path"))
	})

	It("deduplicates TeamAPI managed route paths and hostnames shared by preset URLs", func() {
		zone.Spec.Presets[0].Urls = []adminv1.UrlConfig{
			{Hostname: "irix.example.com", BasePath: "/"},
			{Hostname: "irix-internal.example.com", BasePath: "/"},
			{Hostname: "irix.example.com", BasePath: "/v2"},
		}
		zone.Spec.ManagedRoutes = &adminv1.ManagedRoutesConfig{Routes: []adminv1.ManagedRouteConfig{
			{Name: "rover-api", Path: "/rover/api", Url: "https://rover.example.com/api", Type: adminv1.ManagedRouteTypeTeamAPI},
		}}

		handler := newTestHandler()
		Expect(handler.CreateOrUpdate(newTestContext(zone), zone)).To(Succeed())
		markSubResourcesReady(zone)
		Expect(handler.CreateOrUpdate(newTestContext(zone), zone)).To(HaveOccurred())

		teamRealm := &identityapi.Realm{}
		Expect(k8sClient.Get(ctx, zone.Status.TeamApiIdentityRealm.K8s(), teamRealm)).To(Succeed())
		teamRealm.Status.IssuerUrl = "https://public.example.com/realms/" + teamRealm.Name
		Expect(k8sClient.Status().Update(ctx, teamRealm)).To(Succeed())
		Expect(handler.CreateOrUpdate(newTestContext(zone), zone)).To(Succeed())

		route := &gatewayapi.Route{}
		Expect(k8sClient.Get(ctx, client.ObjectKey{Namespace: zone.Status.Namespace, Name: naming.ForGateway(zone, "standard") + "--rover-api"}, route)).To(Succeed())
		Expect(route.Spec.Hostnames).To(Equal([]string{"irix.example.com", "irix-internal.example.com"}))
		Expect(route.Spec.Paths).To(Equal([]string{"/rover/api", "/v2/rover/api"}))
	})

	It("does not prepend preset basePath to Proxy managed routes", func() {
		zone.Spec.Presets[0].Urls = []adminv1.UrlConfig{
			{Hostname: "irix.example.com", BasePath: "/sit"},
			{Hostname: "irix-internal.example.com", BasePath: "/sit"},
			{Hostname: "irix.example.com", BasePath: "/v2"},
		}
		zone.Spec.ManagedRoutes = &adminv1.ManagedRoutesConfig{Routes: []adminv1.ManagedRouteConfig{
			{Name: "irix", Path: "/auth/realms/sit", Url: "http://irix.qa-gateway:80/auth/realms/sit", Type: adminv1.ManagedRouteTypeProxy},
		}}

		handler := newTestHandler()
		Expect(handler.CreateOrUpdate(newTestContext(zone), zone)).To(Succeed())
		markSubResourcesReady(zone)
		Expect(handler.CreateOrUpdate(newTestContext(zone), zone)).To(Succeed())

		route := &gatewayapi.Route{}
		Expect(k8sClient.Get(ctx, client.ObjectKey{Namespace: zone.Status.Namespace, Name: naming.ForGateway(zone, "standard") + "--irix"}, route)).To(Succeed())
		Expect(route.Spec.Hostnames).To(Equal([]string{"irix.example.com", "irix-internal.example.com"}))
		Expect(route.Spec.Paths).To(Equal([]string{"/auth/realms/sit"}))
	})

	It("uses the owning zone realm for every route", func() {
		zone.Spec.ManagedRoutes = &adminv1.ManagedRoutesConfig{Routes: []adminv1.ManagedRouteConfig{
			{Name: "team-api", Path: "/team-api", Url: "https://team.example.com", Type: adminv1.ManagedRouteTypeTeamAPI},
			{Name: "proxy", Path: "/proxy", Url: "https://backend.example.com", Type: adminv1.ManagedRouteTypeProxy},
		}}
		handler := newTestHandler()
		Expect(handler.CreateOrUpdate(newTestContext(zone), zone)).To(Succeed())
		markSubResourcesReady(zone)
		// The team API realm issuer is not resolved yet, so the authenticated route waits for it.
		err := handler.CreateOrUpdate(newTestContext(zone), zone)
		var retryable ctrlerrors.RetryableError
		Expect(errors.As(err, &retryable)).To(BeTrue())
		Expect(err).To(MatchError(ContainSubstring("has no resolved issuer URL")))

		teamIssuer := "https://public.example.com/realms/" + zone.Status.TeamApiIdentityRealm.Name
		teamRealm := &identityapi.Realm{}
		Expect(k8sClient.Get(ctx, zone.Status.TeamApiIdentityRealm.K8s(), teamRealm)).To(Succeed())
		teamRealm.Status.IssuerUrl = teamIssuer
		Expect(k8sClient.Status().Update(ctx, teamRealm)).To(Succeed())
		Expect(handler.CreateOrUpdate(newTestContext(zone), zone)).To(Succeed())

		routes := &gatewayapi.RouteList{}
		Expect(k8sClient.List(ctx, routes, client.InNamespace(zone.Status.Namespace), client.MatchingLabels{
			config.OwnerUidLabelKey: string(zone.UID),
		})).To(Succeed())
		Expect(routes.Items).NotTo(BeEmpty())
		for _, route := range routes.Items {
			Expect(route.Spec.Security.RealmName).To(Equal(zone.Status.RealmName), route.Name)
		}

		teamRoute := &gatewayapi.Route{}
		Expect(k8sClient.Get(ctx, client.ObjectKey{Namespace: zone.Status.Namespace, Name: naming.ForGateway(zone, "standard") + "--team-api"}, teamRoute)).To(Succeed())
		Expect(teamRoute.Spec.Security.TrustedIssuers).To(Equal([]string{teamIssuer}))
		for _, preset := range zone.Status.Presets {
			Expect(preset.Links.TeamIssuer).To(Equal(teamIssuer))
		}
		Expect(teamRoute.Spec.Security.RealmName).NotTo(Equal(zone.Status.TeamApiIdentityRealm.Name))
	})

	It("is ready after identity resources are ready and reconciliation is unchanged", func() {
		handler := newTestHandler()
		Expect(handler.CreateOrUpdate(newTestContext(zone), zone)).To(Succeed())
		Expect(meta.IsStatusConditionFalse(zone.Status.Conditions, condition.ConditionTypeReady)).To(BeTrue())
		markSubResourcesReady(zone)
		Expect(handler.CreateOrUpdate(newTestContext(zone), zone)).To(Succeed())
		Expect(meta.IsStatusConditionFalse(zone.Status.Conditions, condition.ConditionTypeReady)).To(BeTrue())
		Expect(handler.CreateOrUpdate(newTestContext(zone), zone)).To(Succeed())
		Expect(meta.IsStatusConditionTrue(zone.Status.Conditions, condition.ConditionTypeReady)).To(BeTrue())
		Expect(zone.Status.Namespace).To(Equal(strings.ToLower(testEnvironment + "--" + zone.Name)))
	})

	It("sets the realm frontendUrl from the issuer hostname on zone realms", func() {
		handler := newTestHandler()
		Expect(handler.CreateOrUpdate(newTestContext(zone), zone)).To(Succeed())
		Expect(zone.Status.IdentityRealm).NotTo(BeNil())
		Expect(zone.Status.InternalIdentityRealm).NotTo(BeNil())

		realm := &identityapi.Realm{}
		Expect(k8sClient.Get(ctx, zone.Status.IdentityRealm.K8s(), realm)).To(Succeed())
		Expect(realm.Spec.Attributes).To(Equal(map[string]string{"frontendUrl": "https://test-iris.de/auth"}), realm.Name)
	})

	It("does not set the realm frontendUrl on the internal (rover) realm", func() {
		handler := newTestHandler()
		Expect(handler.CreateOrUpdate(newTestContext(zone), zone)).To(Succeed())
		Expect(zone.Status.InternalIdentityRealm).NotTo(BeNil())

		realm := &identityapi.Realm{}
		Expect(k8sClient.Get(ctx, zone.Status.InternalIdentityRealm.K8s(), realm)).To(Succeed())
		Expect(realm.Spec.Attributes).To(BeEmpty(), realm.Name)
	})

	It("overwrites modified realm attributes with the frontendUrl on world zones", func() {
		handler := newTestHandler()
		Expect(handler.CreateOrUpdate(newTestContext(zone), zone)).To(Succeed())

		realm := &identityapi.Realm{}
		Expect(k8sClient.Get(ctx, zone.Status.IdentityRealm.K8s(), realm)).To(Succeed())
		realm.Spec.Attributes = map[string]string{"frontendUrl": "not a url", "custom": "value"}
		Expect(k8sClient.Update(ctx, realm)).To(Succeed())

		Expect(handler.CreateOrUpdate(newTestContext(zone), zone)).To(Succeed())

		Expect(k8sClient.Get(ctx, zone.Status.IdentityRealm.K8s(), realm)).To(Succeed())
		Expect(realm.Spec.Attributes).To(Equal(map[string]string{"frontendUrl": "https://test-iris.de/auth"}))
		Expect(realm.Spec.IdentityProvider).NotTo(BeNil())
	})

	It("does not set realm attributes on enterprise zones", func() {
		zone.Spec.Visibility = adminv1.ZoneVisibilityEnterprise
		handler := newTestHandler()
		Expect(handler.CreateOrUpdate(newTestContext(zone), zone)).To(Succeed())

		for _, ref := range []*ctypes.ObjectRef{zone.Status.IdentityRealm, zone.Status.InternalIdentityRealm} {
			realm := &identityapi.Realm{}
			Expect(k8sClient.Get(ctx, ref.K8s(), realm)).To(Succeed())
			Expect(realm.Spec.Attributes).To(BeEmpty(), realm.Name)
		}
	})

	It("updates the realm frontendUrl when the issuer hostname changes", func() {
		handler := newTestHandler()
		Expect(handler.CreateOrUpdate(newTestContext(zone), zone)).To(Succeed())

		zone.Spec.IdentityProviders[0].IssuerHostname = "iam.example.com"
		Expect(handler.CreateOrUpdate(newTestContext(zone), zone)).To(Succeed())

		realm := &identityapi.Realm{}
		Expect(k8sClient.Get(ctx, zone.Status.IdentityRealm.K8s(), realm)).To(Succeed())
		Expect(realm.Spec.Attributes).To(HaveKeyWithValue("frontendUrl", "https://iam.example.com/auth"), realm.Name)
	})

	It("waits for identity resources before creating gateways", func() {
		handler := newTestHandler()
		Expect(handler.CreateOrUpdate(newTestContext(zone), zone)).To(Succeed())
		Expect(zone.Status.IdentityProvider).NotTo(BeNil())
		Expect(zone.Status.IdentityRealm).NotTo(BeNil())
		Expect(zone.Status.InternalIdentityRealm).NotTo(BeNil())
		Expect(zone.Status.Gateways).To(BeEmpty())

		ready := meta.FindStatusCondition(zone.Status.Conditions, condition.ConditionTypeReady)
		Expect(ready.Reason).To(Equal(condition.ReasonSubResourceNotReady))
		Expect(ready.Message).To(ContainSubstring(zone.Status.IdentityProvider.Name))

		markSubResourcesReady(zone)
		Expect(handler.CreateOrUpdate(newTestContext(zone), zone)).To(Succeed())
		Expect(zone.Status.Gateways).To(HaveLen(1))
	})

	It("keeps a provisioned zone ready and reports a degraded gateway", func() {
		handler := newTestHandler()
		Expect(handler.CreateOrUpdate(newTestContext(zone), zone)).To(Succeed())
		markSubResourcesReady(zone)
		Expect(handler.CreateOrUpdate(newTestContext(zone), zone)).To(Succeed())
		Expect(handler.CreateOrUpdate(newTestContext(zone), zone)).To(Succeed())
		Expect(meta.IsStatusConditionTrue(zone.Status.Conditions, condition.ConditionTypeReady)).To(BeTrue())

		gateway := &gatewayapi.Gateway{}
		Expect(k8sClient.Get(ctx, zone.Status.Gateways[0].Gateway.K8s(), gateway)).To(Succeed())
		gateway.SetCondition(condition.NewNotReadyCondition("GatewayUnavailable", "health check failed"))
		Expect(k8sClient.Status().Update(ctx, gateway)).To(Succeed())

		recorder := &mock.EventRecorder{}
		testCtx := contextutil.WithRecorder(newTestContext(zone), recorder)
		Expect(handler.CreateOrUpdate(testCtx, zone)).To(Succeed())
		Expect(meta.IsStatusConditionTrue(zone.Status.Conditions, condition.ConditionTypeReady)).To(BeTrue())
		Expect(recorder.GetEvent(zone, corev1.EventTypeWarning)).To(ContainElement(SatisfyAll(
			HaveField("Reason", condition.ReasonSubResourceNotReady),
			HaveField("Message", And(ContainSubstring("Gateway"), ContainSubstring(gateway.Name), ContainSubstring("health check failed"))),
		)))
	})

	It("returns blocked errors when a preset gateway is absent from the handling context", func() {
		hc := newTestHandlingContext(newTestContext(zone), zone)
		hc.Gateways = map[string]*gatewayapi.Gateway{}
		_, err := createManagedRoute(newTestContext(zone), hc, adminv1.ManagedRouteConfig{Name: "proxy", Url: "https://backend.example.com", Path: "/proxy"}, &zone.Spec.Presets[0], true)
		var blocked ctrlerrors.BlockedError
		Expect(err).To(HaveOccurred())
		Expect(errors.As(err, &blocked)).To(BeTrue())

		hc.DefaultIdentityRealm = &identityapi.Realm{}
		hc.InternalIdentityRealm = &identityapi.Realm{}
		err = createIdentityRoutes(newTestContext(zone), hc)
		Expect(err).To(MatchError(ContainSubstring("cannot resolve gateway")))
		Expect(errors.As(err, &blocked)).To(BeTrue())
	})

	It("removes the controller-set frontendUrl once issuerHostname is cleared", func() {
		handler := newTestHandler()
		Expect(handler.CreateOrUpdate(newTestContext(zone), zone)).To(Succeed())

		realm := &identityapi.Realm{}
		Expect(k8sClient.Get(ctx, zone.Status.IdentityRealm.K8s(), realm)).To(Succeed())
		Expect(realm.Spec.Attributes).To(HaveKey("frontendUrl"))

		zone.Spec.IdentityProviders[0].IssuerHostname = ""
		Expect(handler.CreateOrUpdate(newTestContext(zone), zone)).To(Succeed())

		Expect(k8sClient.Get(ctx, zone.Status.IdentityRealm.K8s(), realm)).To(Succeed())
		Expect(realm.Spec.Attributes).To(BeEmpty())
	})

	It("never derives the issuer from the admin URL", func() {
		zone.Spec.IdentityProviders[0].IssuerHostname = ""
		zone.Spec.IdentityProviders[0].Admin.Url = "https://iam-admin.internal.example.com/auth/admin/realms"
		handler := newTestHandler()
		Expect(handler.CreateOrUpdate(newTestContext(zone), zone)).To(Succeed())

		idp := &identityapi.IdentityProvider{}
		Expect(k8sClient.Get(ctx, zone.Status.IdentityProvider.K8s(), idp)).To(Succeed())
		Expect(idp.Spec.AdminUrl).To(Equal("https://iam-admin.internal.example.com/auth/admin/realms"))

		for _, ref := range []*ctypes.ObjectRef{zone.Status.IdentityRealm, zone.Status.InternalIdentityRealm} {
			realm := &identityapi.Realm{}
			Expect(k8sClient.Get(ctx, ref.K8s(), realm)).To(Succeed())
			Expect(realm.Spec.Attributes).To(BeEmpty(), realm.Name)
		}

		markSubResourcesReady(zone)
		Expect(handler.CreateOrUpdate(newTestContext(zone), zone)).To(Succeed())
		Expect(zone.Status.Presets).NotTo(BeEmpty())
		for _, preset := range zone.Status.Presets {
			Expect(preset.Links.Issuer).To(Equal("https://test-iris.de/auth/realms/" + zone.Status.IdentityRealm.Name))
		}
	})

	It("returns a blocked error when the admin URL is missing", func() {
		zone.Spec.IdentityProviders[0].Admin.Url = ""
		hc := newTestHandlingContext(newTestContext(zone), zone)
		err := createIdentityProvider(newTestContext(zone), hc)
		var blocked ctrlerrors.BlockedError
		Expect(errors.As(err, &blocked)).To(BeTrue())
		Expect(err).To(MatchError(ContainSubstring("admin.url")))
	})

	It("builds the realm frontend URL from the issuer hostname", func() {
		Expect(realmFrontendURL("iam.example.com")).To(Equal("https://iam.example.com/auth"))
		Expect(realmFrontendURL("iam.example.com:8443")).To(Equal("https://iam.example.com:8443/auth"))
	})
})
