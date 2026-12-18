// Copyright 2025 Deutsche Telekom IT GmbH
//
// SPDX-License-Identifier: Apache-2.0

package v1

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/stretchr/testify/mock"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/util/validation/field"
	"sigs.k8s.io/controller-runtime/pkg/client"

	adminv1 "github.com/telekom/controlplane/admin/api/v1"
	"github.com/telekom/controlplane/admin/internal/handler/util/naming"
	"github.com/telekom/controlplane/common/pkg/config"
	ctypes "github.com/telekom/controlplane/common/pkg/types"
	identityv1 "github.com/telekom/controlplane/identity/api/v1"
	secretsapi "github.com/telekom/controlplane/secret-manager/api"
	"github.com/telekom/controlplane/secret-manager/api/fake"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
)

type failingZoneReader struct {
	client.Reader
	err error
}

func (r *failingZoneReader) Get(_ context.Context, _ client.ObjectKey, _ client.Object, _ ...client.GetOption) error {
	return r.err
}

func identityProvider(name, password string) adminv1.IdentityProviderConfig {
	adminURL := "https://idp.example.com/admin"
	return adminv1.IdentityProviderConfig{
		Name: name,
		Admin: adminv1.IdentityProviderAdminConfig{
			Url:      adminURL,
			ClientId: "admin-client",
			UserName: "admin",
			Password: password,
		},
		IssuerHostname: "login.example.com",
		TokenUrl:       "https://login.example.com/token",
	}
}

func defaultPreset(name string) adminv1.Preset {
	return adminv1.Preset{
		Name:                name,
		Type:                adminv1.GatewayTypeAPI,
		Default:             true,
		GatewayRef:          "standard",
		IdentityProviderRef: "primary",
		TokenUrl:            "https://login.example.com/token",
		Urls: []adminv1.UrlConfig{{
			Hostname: "api.example.com",
			BasePath: "/api/v1",
		}},
	}
}

func failoverPreset(name string) adminv1.Preset {
	preset := defaultPreset(name)
	preset.Default = false
	preset.Features = []adminv1.Feature{{Name: adminv1.FeatureConsumerFailover, Enabled: true}}
	return preset
}

// aiDefaultPreset is the AI-typed counterpart of defaultPreset. A second preset carrying the
// same feature must be of another traffic type now, and every type present needs its default.
func aiDefaultPreset() adminv1.Preset {
	preset := defaultPreset("ai")
	preset.Type = adminv1.GatewayTypeAI
	return preset
}

func aiFailoverPreset() adminv1.Preset {
	preset := failoverPreset("ai-failover")
	preset.Type = adminv1.GatewayTypeAI
	return preset
}

func validZone() *adminv1.Zone {
	return &adminv1.Zone{
		ObjectMeta: metav1.ObjectMeta{Name: "test-zone", Namespace: "default"},
		Spec: adminv1.ZoneSpec{
			Gateways: []adminv1.GatewayConfig{{
				Name: "standard",
				Admin: adminv1.GatewayAdminConfig{
					IdentityProviderRef: "primary",
					Url:                 "https://gateway.example.com/admin",
				},
			}},
			IdentityProviders: []adminv1.IdentityProviderConfig{identityProvider("primary", "secret")},
			Presets:           []adminv1.Preset{defaultPreset("default"), failoverPreset("failover")},
		},
	}
}

var _ = Describe("Zone validation", func() {
	var (
		ctx       context.Context
		validator ZoneCustomValidator
	)

	BeforeEach(func() {
		ctx = context.Background()
	})

	It("validates configured credentials on create and update against the existing client", func() {
		restore := enableSecretManager()
		DeferCleanup(restore)
		zone := validZone()
		zone.Namespace = "credential-test"
		zone.Labels = map[string]string{config.EnvironmentLabelKey: zone.Namespace}
		ref := "$<credential-test:::zones/test-zone/admin/rover/clientSecret:>"
		zone.Spec.IdentityProviders[0].RoverClientSecretRef = ref
		values := map[string]string{ref: "matching-password"}
		sm := fake.NewMockSecretManager(GinkgoT())
		sm.EXPECT().Get(mock.Anything, mock.Anything).RunAndReturn(func(_ context.Context, key string) (string, error) {
			value, ok := values[key]
			if !ok {
				return "", secretsapi.ErrNotFound
			}
			return value, nil
		})
		reader, err := client.New(cfg, client.Options{Scheme: k8sClient.Scheme()})
		Expect(err).NotTo(HaveOccurred())
		credentialValidator := ZoneCustomValidator{reader: reader, secretManager: sm}
		namespace := &corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: strings.ToLower(zone.Namespace + "--" + zone.Name)}}
		Expect(reader.Create(ctx, namespace)).To(Succeed())
		DeferCleanup(func() { Expect(reader.Delete(ctx, namespace)).To(Succeed()) })
		_, err = credentialValidator.ValidateCreate(ctx, zone)
		Expect(err).NotTo(HaveOccurred())

		existing := &identityv1.Client{ObjectMeta: metav1.ObjectMeta{
			Name:      naming.ForGatewayAdminClient(naming.ForIdentityProvider(zone, "primary")),
			Namespace: namespace.Name, Labels: map[string]string{config.EnvironmentLabelKey: zone.Namespace},
		}, Spec: identityv1.ClientSpec{
			Realm:    &ctypes.ObjectRef{Name: "rover", Namespace: namespace.Name},
			ClientId: "rover", ClientSecret: "matching-password",
		}}
		Expect(reader.Create(ctx, existing)).To(Succeed())
		_, err = credentialValidator.ValidateUpdate(ctx, zone.DeepCopy(), zone)
		Expect(err).NotTo(HaveOccurred())
		previousRef := "$<credential-test:::previous:>"
		values[previousRef] = "matching-password"
		existing.Spec.ClientSecret = previousRef
		Expect(reader.Update(ctx, existing)).To(Succeed())
		_, err = credentialValidator.ValidateUpdate(ctx, zone.DeepCopy(), zone)
		Expect(err).NotTo(HaveOccurred())
		existing.Spec.ClientSecret = "$<other:::previous:>"
		Expect(reader.Update(ctx, existing)).To(Succeed())
		_, err = credentialValidator.ValidateUpdate(ctx, zone.DeepCopy(), zone)
		Expect(apierrors.IsInvalid(err)).To(BeTrue())
		existing.Spec.ClientSecret = previousRef
		Expect(reader.Update(ctx, existing)).To(Succeed())
		values[ref] = "different-password"
		_, err = credentialValidator.ValidateUpdate(ctx, zone.DeepCopy(), zone)
		Expect(apierrors.IsInvalid(err)).To(BeTrue())
		Expect(err.Error()).NotTo(ContainSubstring("different-password"))
		Expect(err.Error()).NotTo(ContainSubstring("matching-password"))
	})

	It("rejects malformed, cross-environment, missing and empty references", func() {
		restore := enableSecretManager()
		DeferCleanup(restore)
		zone := validZone()
		zone.Namespace = "env"
		zone.Labels = map[string]string{config.EnvironmentLabelKey: "env"}
		ref := "$<env:::zones/test-zone/admin/rover/clientSecret:>"
		sm := fake.NewMockSecretManager(GinkgoT())
		secretErr := error(nil)
		sm.EXPECT().Get(mock.Anything, ref).RunAndReturn(func(context.Context, string) (string, error) {
			return "", secretErr
		})
		credentialValidator := ZoneCustomValidator{reader: k8sClient, secretManager: sm}
		for _, invalidRef := range []string{"inline-secret", "$<other:::zones/test-zone/admin/rover/clientSecret:>", "$<env:team::zones/test-zone/admin/rover/clientSecret:>", "$<env:::wrong:>", ref} {
			zone.Spec.IdentityProviders[0].RoverClientSecretRef = invalidRef
			_, err := credentialValidator.ValidateCreate(ctx, zone)
			Expect(apierrors.IsInvalid(err)).To(BeTrue(), "reference %s", invalidRef)
			Expect(err.Error()).To(ContainSubstring("spec.identityProviders[0].roverClientSecretRef"))
		}
		secretErr = secretsapi.ErrNotFound
		zone.Spec.IdentityProviders[0].RoverClientSecretRef = ref
		_, err := credentialValidator.ValidateCreate(ctx, zone)
		Expect(apierrors.IsInvalid(err)).To(BeTrue())
		secretErr = errors.New("unavailable")
		_, err = credentialValidator.ValidateCreate(ctx, zone)
		Expect(err).To(HaveOccurred())
		Expect(apierrors.IsInvalid(err)).To(BeFalse())
		zone.Namespace = "other"
		_, err = credentialValidator.ValidateCreate(ctx, zone)
		Expect(apierrors.IsInvalid(err)).To(BeTrue())
	})

	It("rejects configured references when the secret-manager is disabled", func() {
		restore := disableSecretManager()
		DeferCleanup(restore)
		zone := validZone()
		zone.Namespace = "env"
		zone.Labels = map[string]string{config.EnvironmentLabelKey: "env"}
		zone.Spec.IdentityProviders[0].RoverClientSecretRef = "$<env:::zones/test-zone/admin/rover/clientSecret:>"
		_, err := validator.ValidateCreate(ctx, zone)
		Expect(apierrors.IsInvalid(err)).To(BeTrue())
	})

	DescribeTable("allows finalizer removal without resolving credentials",
		func(enabled bool, secretErr error) {
			var restore func()
			if enabled {
				restore = enableSecretManager()
			} else {
				restore = disableSecretManager()
			}
			DeferCleanup(restore)
			oldZone := validZone()
			oldZone.Namespace = "env"
			oldZone.Labels = map[string]string{config.EnvironmentLabelKey: "env"}
			oldZone.Spec.IdentityProviders[0].RoverClientSecretRef = "$<env:::zones/test-zone/admin/rover/clientSecret:>"
			oldZone.Spec.Presets = append(oldZone.Spec.Presets, aiDefaultPreset(), aiFailoverPreset())
			now := metav1.Now()
			oldZone.DeletionTimestamp = &now
			oldZone.Finalizers = []string{"admin.cp.ei.telekom.de/finalizer"}
			newZone := oldZone.DeepCopy()
			newZone.Finalizers = nil

			sm := fake.NewMockSecretManager(GinkgoT())
			sm.EXPECT().Get(mock.Anything, mock.Anything).Return("", secretErr).Maybe()
			credentialValidator := ZoneCustomValidator{reader: k8sClient, secretManager: sm}
			warnings, err := credentialValidator.ValidateUpdate(ctx, oldZone, newZone)
			Expect(err).NotTo(HaveOccurred())
			Expect(warnings).To(ConsistOf(ContainSubstring("\"ai-failover\" enables ConsumerFailover for gateway type \"AI\"")))
			sm.AssertNotCalled(GinkgoT(), "Get", mock.Anything, mock.Anything)
		},
		Entry("when the secret is missing", true, secretsapi.ErrNotFound),
		Entry("when secret-manager is unavailable", true, errors.New("unavailable")),
		Entry("when secret-manager is disabled", false, nil),
	)

	It("still validates fields when a deleting Zone is updated", func() {
		oldZone := validZone()
		now := metav1.Now()
		oldZone.DeletionTimestamp = &now
		oldZone.Finalizers = []string{"admin.cp.ei.telekom.de/finalizer"}
		newZone := oldZone.DeepCopy()
		newZone.Finalizers = nil
		newZone.Spec.Gateways[0].Admin.Url = "http://gateway.example.com/admin"
		_, err := validator.ValidateUpdate(ctx, oldZone, newZone)
		Expect(apierrors.IsInvalid(err)).To(BeTrue())
		Expect(err.Error()).To(ContainSubstring("spec.gateways[0].admin.url"))
	})

	It("surfaces client read failures during credential validation", func() {
		restore := enableSecretManager()
		DeferCleanup(restore)
		zone := validZone()
		zone.Namespace = "env"
		zone.Labels = map[string]string{config.EnvironmentLabelKey: "env"}
		ref := "$<env:::zones/test-zone/admin/rover/clientSecret:>"
		zone.Spec.IdentityProviders[0].RoverClientSecretRef = ref
		readErr := errors.New("client read unavailable")
		sm := fake.NewMockSecretManager(GinkgoT())
		sm.EXPECT().Get(mock.Anything, ref).Return("password", nil).Once()
		credentialValidator := ZoneCustomValidator{
			reader:        &failingZoneReader{Reader: k8sClient, err: readErr},
			secretManager: sm,
		}
		_, err := credentialValidator.ValidateCreate(ctx, zone)
		Expect(errors.Is(err, readErr)).To(BeTrue())
		Expect(apierrors.IsInvalid(err)).To(BeFalse())
	})

	It("accepts valid TLS references and rejects invalid ones", func() {
		zone := validZone()
		zone.Spec.Gateways[0].TLS = &ctypes.TLSConfig{ConfigMapRef: ctypes.ConfigMapKeyRef{Name: "custom-ca", Key: "ca.pem"}}
		zone.Spec.IdentityProviders[0].TLS = &ctypes.TLSConfig{ConfigMapRef: ctypes.ConfigMapKeyRef{Name: "custom-ca", Key: "ca.pem"}}
		_, err := validator.ValidateCreate(ctx, zone)
		Expect(err).NotTo(HaveOccurred())

		zone.Spec.Gateways[0].TLS.ConfigMapRef.Name = "Invalid_Name"
		zone.Spec.IdentityProviders[0].TLS.ConfigMapRef.Key = ""
		_, err = validator.ValidateCreate(ctx, zone)
		Expect(apierrors.IsInvalid(err)).To(BeTrue())
		Expect(err).To(MatchError(ContainSubstring("spec.gateways[0].tls.configMapRef.name")))
		Expect(err).To(MatchError(ContainSubstring("spec.identityProviders[0].tls.configMapRef.key")))
	})

	DescribeTable("validates aggregated gateway route limits on create and update",
		func(hostnameCount, pathCount int, normalizedDuplicates bool, expectedError string) {
			zone := validZone()
			zone.Spec.Presets = nil
			count := max(hostnameCount, pathCount)
			for i := 0; i < count; i++ {
				if i%2 == 0 {
					zone.Spec.Presets = append(zone.Spec.Presets, adminv1.Preset{
						Name: fmt.Sprintf("preset-%d", i), Type: adminv1.GatewayTypeAPI, Default: i == 0,
						GatewayRef: "standard", IdentityProviderRef: "primary",
					})
				}
				u := adminv1.UrlConfig{
					Hostname: fmt.Sprintf("host%d.example.com", i%hostnameCount),
					BasePath: fmt.Sprintf("/v%d", i%pathCount),
				}
				preset := &zone.Spec.Presets[len(zone.Spec.Presets)-1]
				preset.Urls = append(preset.Urls, u)
				if normalizedDuplicates {
					u.BasePath += "/nested/.."
					preset.Urls = append(preset.Urls, u)
				}
			}
			_, createErr := validator.ValidateCreate(ctx, zone)
			_, updateErr := validator.ValidateUpdate(ctx, validZone(), zone)
			for _, err := range []error{createErr, updateErr} {
				if expectedError == "" {
					Expect(err).NotTo(HaveOccurred())
				} else {
					Expect(apierrors.IsInvalid(err)).To(BeTrue())
					Expect(err).To(MatchError(ContainSubstring("spec.gateways[0].name")))
					Expect(err).To(MatchError(ContainSubstring(expectedError)))
				}
			}
		},
		Entry("21 hostnames", 21, 1, false, "21 distinct preset hostnames"),
		Entry("11 paths", 1, 11, false, "11 distinct joined preset paths"),
		Entry("exact limits", 20, 10, false, ""),
		Entry("joined duplicates at limits", 20, 10, true, ""),
	)

	It("applies route limits per gateway, not across the entire Zone", func() {
		zone := validZone()
		zone.Spec.Presets = nil
		for _, gatewayName := range []string{"standard", "other"} {
			if gatewayName == "other" {
				zone.Spec.Gateways = append(zone.Spec.Gateways, adminv1.GatewayConfig{
					Name: gatewayName, Admin: zone.Spec.Gateways[0].Admin,
				})
			}
			for i := 0; i < 5; i++ {
				preset := defaultPreset(fmt.Sprintf("%s-%d", gatewayName, i))
				preset.GatewayRef = gatewayName
				preset.Default = gatewayName == "standard" && i == 0
				preset.Urls = nil
				for j := 0; j < 4; j++ {
					preset.Urls = append(preset.Urls, adminv1.UrlConfig{
						Hostname: fmt.Sprintf("%s-%d-%d.example.com", gatewayName, i, j), BasePath: "/",
					})
				}
				zone.Spec.Presets = append(zone.Spec.Presets, preset)
			}
		}
		_, err := validator.ValidateCreate(ctx, zone)
		Expect(err).NotTo(HaveOccurred())
		_, err = validator.ValidateUpdate(ctx, validZone(), zone)
		Expect(err).NotTo(HaveOccurred())
	})

	DescribeTable("reserves the health route name on create and update",
		func(routeType adminv1.ManagedRouteType, routeName string, reserved bool) {
			zone := validZone()
			zone.Spec.ManagedRoutes = &adminv1.ManagedRoutesConfig{Routes: []adminv1.ManagedRouteConfig{
				{Name: "ordinary", Path: "/ordinary", Url: "https://backend.example.com", Type: routeType},
				{Name: routeName, Path: "/custom", Url: "https://backend.example.com", Type: routeType},
			}}
			_, createErr := validator.ValidateCreate(ctx, zone)
			_, updateErr := validator.ValidateUpdate(ctx, validZone(), zone)
			for _, err := range []error{createErr, updateErr} {
				if reserved {
					Expect(apierrors.IsInvalid(err)).To(BeTrue())
					Expect(err).To(MatchError(ContainSubstring("spec.managedRoutes.routes[1].name")))
					Expect(err).To(MatchError(ContainSubstring("reserved for the platform health probe")))
				} else {
					Expect(err).NotTo(HaveOccurred())
				}
			}
		},
		Entry("Proxy collision", adminv1.ManagedRouteTypeProxy, adminv1.ZoneHealthRouteName, true),
		Entry("TeamAPI collision", adminv1.ManagedRouteTypeTeamAPI, adminv1.ZoneHealthRouteName, true),
		Entry("similar name is allowed", adminv1.ManagedRouteTypeProxy, "zone-health-custom", false),
	)

	DescribeTable("rejects invalid preset graphs on create and update",
		func(mutate func(*adminv1.Zone), message string) {
			zone := validZone()
			mutate(zone)
			_, err := validator.ValidateCreate(ctx, zone)
			Expect(err).To(MatchError(ContainSubstring(message)))
			Expect(apierrors.IsInvalid(err)).To(BeTrue())

			oldZone := validZone()
			_, err = validator.ValidateUpdate(ctx, oldZone, zone)
			Expect(err).To(MatchError(ContainSubstring(message)))
			Expect(apierrors.IsInvalid(err)).To(BeTrue())
		},
		Entry("missing gateway", func(z *adminv1.Zone) { z.Spec.Presets[0].GatewayRef = "missing" }, "gatewayRef"),
		Entry("missing runtime IDP", func(z *adminv1.Zone) { z.Spec.Presets[0].IdentityProviderRef = "missing" }, "identityProviderRef"),
		Entry("missing admin IDP", func(z *adminv1.Zone) { z.Spec.Gateways[0].Admin.IdentityProviderRef = "missing" }, "identityProviderRef"),
		Entry("two defaults for one type", func(z *adminv1.Zone) {
			extra := z.Spec.Presets[0]
			extra.Name = "second-default"
			z.Spec.Presets = append(z.Spec.Presets, extra)
		}, "at most one default preset is allowed for gateway type \"API\""),
		Entry("no API preset at all", func(z *adminv1.Zone) {
			z.Spec.Presets = []adminv1.Preset{aiDefaultPreset()}
		}, "is required: it is the zone's representative profile"),
		Entry("gateway referenced by no preset", func(z *adminv1.Zone) {
			z.Spec.Gateways = append(z.Spec.Gateways, adminv1.GatewayConfig{
				Name:  "orphan",
				Admin: adminv1.GatewayAdminConfig{IdentityProviderRef: "primary", Url: "https://orphan.example.com/admin-api"},
			})
		}, "is not referenced by any preset"),
	)

	It("allows external inbound providers to be listed before registration", func() {
		zone := validZone()
		zone.Spec.Features = []adminv1.Feature{{Name: adminv1.FeatureExternalInboundIdp, Enabled: true}}
		updated := zone.DeepCopy()
		updated.Spec.ExternalIdentityProviders = &adminv1.ExternalIdentityProvidersConfig{
			Inbound: &adminv1.ExternalInboundIdentityProvidersConfig{
				Allowed: []adminv1.ExternalIdentityProviderRef{{Name: "partner-a"}},
			},
		}
		_, err := validator.ValidateCreate(ctx, updated)
		Expect(err).NotTo(HaveOccurred())
		_, err = validator.ValidateUpdate(ctx, zone, updated)
		Expect(err).NotTo(HaveOccurred())
	})

	DescribeTable("accepts flexible defaults and feature placement",
		func(mutate func(*adminv1.Zone)) {
			zone := validZone()
			mutate(zone)

			warnings, err := validator.ValidateCreate(ctx, zone)
			Expect(err).NotTo(HaveOccurred())
			Expect(warnings).To(BeEmpty())
		},
		Entry("no default", func(z *adminv1.Zone) { z.Spec.Presets[0].Default = false }),
		Entry("type without a default", func(z *adminv1.Zone) {
			preset := aiDefaultPreset()
			preset.Default = false
			z.Spec.Presets = append(z.Spec.Presets, preset)
		}),
		Entry("default with a feature", func(z *adminv1.Zone) {
			z.Spec.Presets[0].Features = []adminv1.Feature{{Name: adminv1.FeatureBasicAuth, Enabled: true}}
		}),
		Entry("featureless non-default", func(z *adminv1.Zone) {
			preset := defaultPreset("spare")
			preset.Default = false
			z.Spec.Presets = append(z.Spec.Presets, preset)
		}),
		Entry("same feature on multiple presets", func(z *adminv1.Zone) {
			z.Spec.Presets[0].Features = []adminv1.Feature{{Name: adminv1.FeatureBasicAuth, Enabled: true}}
			z.Spec.Presets[1].Features = append(z.Spec.Presets[1].Features, adminv1.Feature{Name: adminv1.FeatureBasicAuth, Enabled: true})
		}),
		Entry("preset overrides zone feature", func(z *adminv1.Zone) {
			z.Spec.Features = []adminv1.Feature{{Name: adminv1.FeatureBasicAuth, Enabled: false}}
			z.Spec.Presets[0].Features = []adminv1.Feature{{Name: adminv1.FeatureBasicAuth, Enabled: true}}
		}),
		Entry("external inbound IdP on the zone", func(z *adminv1.Zone) {
			z.Spec.Features = []adminv1.Feature{{Name: adminv1.FeatureExternalInboundIdp, Enabled: true}}
		}),
		Entry("external inbound IdP on the default preset", func(z *adminv1.Zone) {
			z.Spec.Presets[0].Features = []adminv1.Feature{{Name: adminv1.FeatureExternalInboundIdp, Enabled: true}}
		}),
	)

	// A preset with an empty Type is the shape of a Zone stored before Preset.Type existed.
	// The API server rejects it on write, so the validator only has to skip it: it must not
	// panic, and it must not invent a default-preset error for the empty gateway type.
	It("skips a preset carrying no gateway type", func() {
		zone := validZone()
		legacy := defaultPreset("legacy")
		legacy.Type = ""
		legacy.Default = false
		zone.Spec.Presets = append(zone.Spec.Presets, legacy)

		warnings, err := validator.ValidateCreate(ctx, zone)
		Expect(err).NotTo(HaveOccurred())
		Expect(warnings).To(BeEmpty())

		warnings, err = validator.ValidateUpdate(ctx, validZone(), zone)
		Expect(err).NotTo(HaveOccurred())
		Expect(warnings).To(BeEmpty())
	})

	It("warns about ConsumerFailover outside API traffic", func() {
		zone := validZone()
		zone.Spec.Presets = append(zone.Spec.Presets, aiDefaultPreset(), aiFailoverPreset())
		expected := ConsistOf(ContainSubstring("\"ai-failover\" enables ConsumerFailover for gateway type \"AI\""))

		warnings, err := validator.ValidateCreate(ctx, zone)
		Expect(err).NotTo(HaveOccurred())
		Expect(warnings).To(expected)

		warnings, err = validator.ValidateUpdate(ctx, validZone(), zone)
		Expect(err).NotTo(HaveOccurred())
		Expect(warnings).To(expected)
	})

	It("allows multiple failover presets with one shared override", func() {
		zone := validZone()
		zone.Spec.Presets[1].TokenUrl = "https://dtc-login.example.com/token"
		other := aiFailoverPreset()
		other.TokenUrl = "https://dtc-login.example.com/token"
		zone.Spec.Presets = append(zone.Spec.Presets, other, aiDefaultPreset())

		_, err := validator.ValidateCreate(ctx, zone)
		Expect(err).NotTo(HaveOccurred())
	})

	It("rejects conflicting failover token URL overrides", func() {
		zone := validZone()
		zone.Spec.Presets[1].TokenUrl = "https://dtc-api.example.com/token"
		other := aiFailoverPreset()
		other.TokenUrl = "https://dtc-ai.example.com/token"
		zone.Spec.Presets = append(zone.Spec.Presets, other, aiDefaultPreset())

		_, err := validator.ValidateCreate(ctx, zone)
		Expect(err).To(MatchError(ContainSubstring("all ConsumerFailover presets must use the same token URL")))
		Expect(apierrors.IsInvalid(err)).To(BeTrue())
		var statusError *apierrors.StatusError
		Expect(errors.As(err, &statusError)).To(BeTrue())
		Expect(statusError.ErrStatus.Details.Causes).To(ContainElement(HaveField("Field", "spec.presets[2].tokenUrl")))

		_, err = validator.ValidateUpdate(ctx, validZone(), zone)
		Expect(err).To(MatchError(ContainSubstring("all ConsumerFailover presets must use the same token URL")))
		Expect(apierrors.IsInvalid(err)).To(BeTrue())
	})

	It("rejects mixing an inherited normal URL with a failover override", func() {
		zone := validZone()
		zone.Spec.Presets[1].TokenUrl = "https://dtc-failover.example.com/token"
		other := aiFailoverPreset()
		other.TokenUrl = ""
		zone.Spec.Presets = append(zone.Spec.Presets, other, aiDefaultPreset())

		_, err := validator.ValidateCreate(ctx, zone)
		Expect(err).To(MatchError(ContainSubstring("all ConsumerFailover presets must use the same token URL")))
	})

	It("allows failover token URLs to be discovered", func() {
		zone := validZone()
		zone.Spec.IdentityProviders[0].TokenUrl = ""
		zone.Spec.Presets[1].TokenUrl = ""
		other := aiFailoverPreset()
		other.TokenUrl = ""
		zone.Spec.Presets = append(zone.Spec.Presets, other, aiDefaultPreset())

		_, err := validator.ValidateCreate(ctx, zone)
		Expect(err).NotTo(HaveOccurred())
	})

	It("allows adding and removing non-default presets", func() {
		oldZone := validZone()
		newZone := validZone()
		newZone.Spec.Presets = newZone.Spec.Presets[:1]
		_, err := validator.ValidateUpdate(ctx, oldZone, newZone)
		Expect(err).NotTo(HaveOccurred())

		oldZone = newZone.DeepCopy()
		newZone.Spec.Presets = append(newZone.Spec.Presets, failoverPreset("new-failover"))
		_, err = validator.ValidateUpdate(ctx, oldZone, newZone)
		Expect(err).NotTo(HaveOccurred())
	})

	DescribeTable("requires references to select the sole identity provider",
		func(mutate func(*adminv1.Zone), path string) {
			zone := validZone()
			zone.Spec.IdentityProviders = append(zone.Spec.IdentityProviders, identityProvider("secondary", "secret"))
			mutate(zone)

			errs := validateZoneFields(zone)
			Expect(errs).To(ContainElement(And(
				HaveField("Field", path),
				HaveField("Detail", ContainSubstring("sole identity provider")),
			)))
		},
		Entry("from a gateway", func(z *adminv1.Zone) { z.Spec.Gateways[0].Admin.IdentityProviderRef = "secondary" }, "spec.gateways[0].admin.identityProviderRef"),
		Entry("from a preset", func(z *adminv1.Zone) { z.Spec.Presets[0].IdentityProviderRef = "secondary" }, "spec.presets[0].identityProviderRef"),
	)

	DescribeTable("rejects removal or rename of referenced names",
		func(mutate func(*adminv1.Zone), message string) {
			oldZone := validZone()
			newZone := validZone()
			mutate(newZone)
			_, err := validator.ValidateUpdate(ctx, oldZone, newZone)
			Expect(err).To(MatchError(ContainSubstring(message)))
			Expect(apierrors.IsInvalid(err)).To(BeTrue())
		},
		Entry("gateway rename", func(z *adminv1.Zone) { z.Spec.Gateways[0].Name = "renamed" }, "gateway name"),
		Entry("IDP rename", func(z *adminv1.Zone) { z.Spec.IdentityProviders[0].Name = "renamed" }, "identity provider name"),
	)

	It("allows gateway reordering and prepending a new gateway", func() {
		oldZone := validZone()
		second := oldZone.Spec.Gateways[0]
		second.Name = "secondary"
		oldZone.Spec.Gateways = append(oldZone.Spec.Gateways, second)
		// Every gateway must be reachable through a preset, so move the failover preset onto
		// the second gateway and give the prepended one an AI preset of its own.
		oldZone.Spec.Presets[1].GatewayRef = "secondary"

		newZone := oldZone.DeepCopy()
		prepended := second
		prepended.Name = "prepended"
		newZone.Spec.Gateways = []adminv1.GatewayConfig{prepended, second, oldZone.Spec.Gateways[0]}
		aiPreset := aiDefaultPreset()
		aiPreset.GatewayRef = "prepended"
		newZone.Spec.Presets = append(newZone.Spec.Presets, aiPreset)

		_, err := validator.ValidateUpdate(ctx, oldZone, newZone)
		Expect(err).NotTo(HaveOccurred())
	})

	DescribeTable("rejects duplicate names on create and update",
		func(mutate func(*adminv1.Zone), message string) {
			zone := validZone()
			mutate(zone)
			_, err := validator.ValidateCreate(ctx, zone)
			Expect(err).To(MatchError(ContainSubstring(message)))

			_, err = validator.ValidateUpdate(ctx, validZone(), zone)
			Expect(err).To(MatchError(ContainSubstring(message)))
		},
		Entry("gateway", func(z *adminv1.Zone) {
			z.Spec.Gateways = append(z.Spec.Gateways, z.Spec.Gateways[0])
		}, "duplicate gateway name"),
	)

	DescribeTable("rejects invalid features",
		func(mutate func(*adminv1.Zone), message string) {
			zone := validZone()
			mutate(zone)
			_, err := validator.ValidateCreate(ctx, zone)
			Expect(err).To(MatchError(ContainSubstring(message)))
		},
		Entry("unknown zone feature", func(z *adminv1.Zone) {
			z.Spec.Features = []adminv1.Feature{{Name: adminv1.FeatureName("Unknown"), Enabled: true}}
		}, "unknown feature"),
		Entry("duplicate zone feature", func(z *adminv1.Zone) {
			z.Spec.Features = []adminv1.Feature{
				{Name: adminv1.FeatureBasicAuth, Enabled: true},
				{Name: adminv1.FeatureBasicAuth, Enabled: false},
			}
		}, "duplicate feature"),
		Entry("unknown preset feature", func(z *adminv1.Zone) {
			z.Spec.Presets[0].Features = []adminv1.Feature{{Name: adminv1.FeatureName("Unknown"), Enabled: true}}
		}, "unknown feature"),
		Entry("duplicate preset feature", func(z *adminv1.Zone) {
			z.Spec.Presets[0].Features = []adminv1.Feature{
				{Name: adminv1.FeatureBasicAuth, Enabled: true},
				{Name: adminv1.FeatureBasicAuth, Enabled: false},
			}
		}, "duplicate feature"),
	)

	It("allows deletion", func() {
		warnings, err := validator.ValidateDelete(ctx, validZone())
		Expect(err).NotTo(HaveOccurred())
		Expect(warnings).To(BeEmpty())
	})

	DescribeTable("validates configured URLs",
		func(rawURL string, valid bool) {
			errs := validateHTTPSURL(field.NewPath("spec", "url"), rawURL)
			if valid {
				Expect(errs).To(BeEmpty())
			} else {
				Expect(errs).NotTo(BeEmpty())
			}
		},
		Entry("public host", "https://login.example.com/auth/realms/demo?client=rover", true),
		Entry("cluster-local host", "https://keycloak.identity.svc.cluster.local/auth/admin/realms", true),
		Entry("localhost", "https://localhost:8443/admin", true),
		Entry("IPv4 literal", "https://10.0.0.8:8443/admin", true),
		Entry("HTTP", "http://login.example.com/token", false),
		Entry("relative", "/token", false),
		Entry("userinfo", "https://user:pass@login.example.com/token", false),
		Entry("fragment", "https://login.example.com/token#fragment", false),
		Entry("bad port", "https://login.example.com:invalid/token", false),
		Entry("out-of-range port", "https://login.example.com:65536/token", false),
		Entry("malformed escape", "https://login.example.com/%zz", false),
		Entry("control character", "https://login.example.com/a\nb", false),
	)

	DescribeTable("rejects queries in persisted token URLs",
		func(mutate func(*adminv1.Zone), path string) {
			zone := validZone()
			mutate(zone)
			Expect(validateZoneFields(zone)).To(ContainElement(HaveField("Field", path)))
		},
		Entry("preset token URL", func(z *adminv1.Zone) {
			z.Spec.Presets[0].TokenUrl = "https://login.example.com/token?client=rover"
		}, "spec.presets[0].tokenUrl"),
		Entry("identity provider token URL", func(z *adminv1.Zone) {
			z.Spec.IdentityProviders[0].TokenUrl = "https://login.example.com/token?client=rover"
		}, "spec.identityProviders[0].tokenUrl"),
	)

	DescribeTable("validates configured hostnames",
		func(hostname string, valid bool) {
			errs := validateHostname(field.NewPath("spec", "hostname"), hostname)
			if valid {
				Expect(errs).To(BeEmpty())
			} else {
				Expect(errs).NotTo(BeEmpty())
			}
		},
		Entry("public host", "login.example.com", true),
		Entry("localhost", "localhost", true),
		Entry("IPv4 literal", "10.0.0.8", true),
		Entry("cluster-local host", "keycloak.identity.svc.cluster.local", true),
		Entry("scheme", "https://login.example.com", false),
		Entry("port", "login.example.com:8443", false),
		Entry("wildcard", "*.example.com", false),
		Entry("path", "login.example.com/path", false),
		Entry("userinfo", "user@login.example.com", false),
		Entry("query", "login.example.com?x=1", false),
		Entry("fragment", "login.example.com#fragment", false),
	)

	DescribeTable("validates configured base paths",
		func(basePath string, valid bool) {
			errs := validateBasePath(field.NewPath("spec", "basePath"), basePath)
			if valid {
				Expect(errs).To(BeEmpty())
			} else {
				Expect(errs).NotTo(BeEmpty())
			}
		},
		Entry("root", "/", true),
		Entry("nested", "/api/v1", true),
		Entry("relative", "api/v1", false),
		Entry("query", "/api?x=1", false),
		Entry("fragment", "/api#fragment", false),
	)

	DescribeTable("rejects invalid URL fields through admission",
		func(mutate func(*adminv1.Zone), message string) {
			zone := validZone()
			mutate(zone)
			_, err := validator.ValidateCreate(ctx, zone)
			Expect(err).To(MatchError(ContainSubstring(message)))
			Expect(apierrors.IsInvalid(err)).To(BeTrue())
		},
		Entry("gateway admin HTTP URL", func(z *adminv1.Zone) { z.Spec.Gateways[0].Admin.Url = "http://gateway.example.com" }, "admin.url"),
		Entry("IDP admin HTTP URL", func(z *adminv1.Zone) { z.Spec.IdentityProviders[0].Admin.Url = "http://idp.example.com" }, "admin.url"),
		Entry("IDP token HTTP URL", func(z *adminv1.Zone) { z.Spec.IdentityProviders[0].TokenUrl = "http://idp.example.com/token" }, "tokenUrl"),
		Entry("preset token HTTP URL", func(z *adminv1.Zone) { z.Spec.Presets[0].TokenUrl = "http://idp.example.com/token" }, "tokenUrl"),
		Entry("invalid issuer hostname", func(z *adminv1.Zone) { z.Spec.IdentityProviders[0].IssuerHostname = "https://idp.example.com" }, "issuerHostname"),
		Entry("invalid preset hostname", func(z *adminv1.Zone) { z.Spec.Presets[0].Urls[0].Hostname = "api.example.com:8443" }, "hostname"),
		Entry("invalid preset base path", func(z *adminv1.Zone) { z.Spec.Presets[0].Urls[0].BasePath = "/api?x=1" }, "basePath"),
		Entry("hidden-only URL list", func(z *adminv1.Zone) { z.Spec.Presets[0].Urls[0].Hidden = true }, "non-hidden URL"),
	)

	It("requires the identity provider admin URL", func() {
		zone := validZone()
		zone.Spec.IdentityProviders[0].Admin.Url = ""
		_, err := validator.ValidateCreate(ctx, zone)
		Expect(err).To(MatchError(ContainSubstring("admin.url")))
		Expect(apierrors.IsInvalid(err)).To(BeTrue())
	})

	It("does not require issuerHostname", func() {
		zone := validZone()
		zone.Spec.IdentityProviders[0].IssuerHostname = ""
		_, err := validator.ValidateCreate(ctx, zone)
		Expect(err).NotTo(HaveOccurred())
	})
})
