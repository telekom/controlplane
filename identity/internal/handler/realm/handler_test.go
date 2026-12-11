// Copyright 2025 Deutsche Telekom IT GmbH
//
// SPDX-License-Identifier: Apache-2.0

package realm

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/stretchr/testify/mock"
	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/client-go/tools/record"
	pkgclient "sigs.k8s.io/controller-runtime/pkg/client"

	"github.com/telekom/controlplane/common/pkg/changeset"
	"github.com/telekom/controlplane/common/pkg/client"
	"github.com/telekom/controlplane/common/pkg/client/fake"
	"github.com/telekom/controlplane/common/pkg/condition"
	"github.com/telekom/controlplane/common/pkg/controller"
	"github.com/telekom/controlplane/common/pkg/errors/ctrlerrors"
	common "github.com/telekom/controlplane/common/pkg/types"
	"github.com/telekom/controlplane/common/pkg/util/contextutil"
	identityv1 "github.com/telekom/controlplane/identity/api/v1"
	"github.com/telekom/controlplane/identity/pkg/keycloak"
	"github.com/telekom/controlplane/identity/test/mocks/keycloakservice"
	secrets "github.com/telekom/controlplane/secret-manager/api"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
)

// notFoundError implements the apierrors interface for testing.
type notFoundError struct{}

func (e *notFoundError) Error() string { return "not found" }
func (e *notFoundError) Status() metav1.Status {
	return metav1.Status{Reason: metav1.StatusReasonNotFound, Code: 404}
}

func newTestContext(mockClient *fake.MockJanitorClient) (context.Context, *record.FakeRecorder) {
	recorder := record.NewFakeRecorder(10)
	ctx := context.Background()
	ctx = client.WithClient(ctx, mockClient)
	ctx = contextutil.WithRecorder(ctx, recorder)
	return ctx, recorder
}

func overrideSecretsGet(fn func(ctx context.Context, secretRef string) (string, error)) {
	original := secrets.Get
	secrets.Get = fn
	DeferCleanup(func() { secrets.Get = original })
}

const testIssuerUrl = "https://iam.example.com/auth/realms/test-realm"

func newValidIdP() *identityv1.IdentityProvider {
	idp := &identityv1.IdentityProvider{
		Spec: identityv1.IdentityProviderSpec{
			AdminUrl:      "https://keycloak.example.com/auth/admin/realms/",
			AdminClientId: "admin-cli",
			AdminUserName: "admin",
			AdminPassword: "$<secret-id>",
		},
		Status: identityv1.IdentityProviderStatus{
			AdminUrl:      "https://keycloak.example.com/auth/admin/realms/",
			AdminTokenUrl: "https://keycloak.example.com/auth/realms/master/protocol/openid-connect/token",
		},
	}
	idp.SetCondition(condition.NewReadyCondition("Ready", "IdP is ready"))
	return idp
}

func newValidRealm() *identityv1.Realm {
	return &identityv1.Realm{
		ObjectMeta: metav1.ObjectMeta{
			Name:      "test-realm",
			Namespace: "default",
		},
		Spec: identityv1.RealmSpec{
			IdentityProvider: &common.ObjectRef{Namespace: "default", Name: "test-idp"},
		},
	}
}

var _ = Describe("HandlerRealm", func() {
	var (
		mockK8s *fake.MockJanitorClient
		ctx     context.Context
	)

	BeforeEach(func() {
		mockK8s = fake.NewMockJanitorClient(GinkgoT())
		ctx, _ = newTestContext(mockK8s)
	})

	Context("CreateOrUpdate", func() {
		It("should return an error when the realm is nil", func() {
			handler := NewHandlerRealm(unusedFactory)
			err := handler.CreateOrUpdate(context.Background(), nil)

			Expect(err).To(HaveOccurred())
			Expect(err.Error()).To(ContainSubstring("realm is nil"))
		})

		It("should return a BlockedError when the IdP is not found", func() {
			realm := newValidRealm()

			By("simulating IdP not found")
			mockK8s.EXPECT().
				Get(mock.Anything, types.NamespacedName{Namespace: "default", Name: "test-idp"}, mock.AnythingOfType("*v1.IdentityProvider"), mock.Anything).
				Return(&notFoundError{})

			handler := NewHandlerRealm(unusedFactory)
			err := handler.CreateOrUpdate(ctx, realm)

			By("expecting a BlockedError")
			Expect(err).To(HaveOccurred())
			var be ctrlerrors.BlockedError
			Expect(errors.As(err, &be)).To(BeTrue(), "error should be a BlockedError")
			Expect(err.Error()).To(ContainSubstring("not found"))
		})

		It("should return an error when the IdP is not ready", func() {
			realm := newValidRealm()

			By("returning an IdP without Ready condition")
			idpNotReady := &identityv1.IdentityProvider{
				Spec: identityv1.IdentityProviderSpec{
					AdminUrl:      "https://keycloak.example.com/auth/admin/realms/",
					AdminClientId: "admin-cli",
					AdminUserName: "admin",
					AdminPassword: "secret",
				},
			}
			mockK8s.EXPECT().
				Get(mock.Anything, types.NamespacedName{Namespace: "default", Name: "test-idp"}, mock.AnythingOfType("*v1.IdentityProvider"), mock.Anything).
				Run(func(_ context.Context, _ types.NamespacedName, obj pkgclient.Object, _ ...pkgclient.GetOption) {
					*obj.(*identityv1.IdentityProvider) = *idpNotReady
				}).
				Return(nil)

			handler := NewHandlerRealm(unusedFactory)
			err := handler.CreateOrUpdate(ctx, realm)

			Expect(err).To(HaveOccurred())
			Expect(err.Error()).To(ContainSubstring("not ready"))
		})

		It("should return a BlockedError when IdP validation fails", func() {
			realm := newValidRealm()

			By("returning an IdP that is Ready but has empty required fields")
			idp := &identityv1.IdentityProvider{}
			idp.SetCondition(condition.NewReadyCondition("Ready", "IdP is ready"))

			mockK8s.EXPECT().
				Get(mock.Anything, types.NamespacedName{Namespace: "default", Name: "test-idp"}, mock.AnythingOfType("*v1.IdentityProvider"), mock.Anything).
				Run(func(_ context.Context, _ types.NamespacedName, obj pkgclient.Object, _ ...pkgclient.GetOption) {
					*obj.(*identityv1.IdentityProvider) = *idp
				}).
				Return(nil)

			handler := NewHandlerRealm(unusedFactory)
			err := handler.CreateOrUpdate(ctx, realm)

			Expect(err).To(HaveOccurred())
			var be ctrlerrors.BlockedError
			Expect(errors.As(err, &be)).To(BeTrue(), "error should be a BlockedError")
			Expect(err.Error()).To(ContainSubstring("not valid"))
		})

		It("should return an error when secret resolution fails", func() {
			realm := newValidRealm()
			idp := newValidIdP()

			mockK8s.EXPECT().
				Get(mock.Anything, types.NamespacedName{Namespace: "default", Name: "test-idp"}, mock.AnythingOfType("*v1.IdentityProvider"), mock.Anything).
				Run(func(_ context.Context, _ types.NamespacedName, obj pkgclient.Object, _ ...pkgclient.GetOption) {
					*obj.(*identityv1.IdentityProvider) = *idp
				}).
				Return(nil)

			overrideSecretsGet(func(_ context.Context, _ string) (string, error) {
				return "", fmt.Errorf("secret manager unavailable")
			})

			handler := NewHandlerRealm(unusedFactory)
			err := handler.CreateOrUpdate(ctx, realm)

			Expect(err).To(HaveOccurred())
			Expect(err.Error()).To(ContainSubstring("failed to retrieve password from secret manager"))
		})

		It("should return an error when the client factory fails", func() {
			realm := newValidRealm()
			idp := newValidIdP()

			mockK8s.EXPECT().
				Get(mock.Anything, types.NamespacedName{Namespace: "default", Name: "test-idp"}, mock.AnythingOfType("*v1.IdentityProvider"), mock.Anything).
				Run(func(_ context.Context, _ types.NamespacedName, obj pkgclient.Object, _ ...pkgclient.GetOption) {
					*obj.(*identityv1.IdentityProvider) = *idp
				}).
				Return(nil)

			overrideSecretsGet(func(_ context.Context, _ string) (string, error) {
				return "resolved-password", nil
			})

			factoryErr := fmt.Errorf("oauth2 token failure")
			factory := keycloak.ServiceFactoryFunc(func(_ context.Context, _ *identityv1.Realm, _ identityv1.RealmStatus) (keycloak.KeycloakService, func(), error) {
				return nil, nil, factoryErr
			})

			handler := NewHandlerRealm(factory)
			err := handler.CreateOrUpdate(ctx, realm)

			Expect(err).To(HaveOccurred())
			Expect(err.Error()).To(ContainSubstring("failed to get keycloak client"))
			Expect(errors.Is(err, factoryErr)).To(BeTrue())
		})

		It("should return an error when Keycloak CreateOrReplaceRealm fails", func() {
			realm := newValidRealm()
			idp := newValidIdP()

			mockK8s.EXPECT().
				Get(mock.Anything, types.NamespacedName{Namespace: "default", Name: "test-idp"}, mock.AnythingOfType("*v1.IdentityProvider"), mock.Anything).
				Run(func(_ context.Context, _ types.NamespacedName, obj pkgclient.Object, _ ...pkgclient.GetOption) {
					*obj.(*identityv1.IdentityProvider) = *idp
				}).
				Return(nil)

			overrideSecretsGet(func(_ context.Context, _ string) (string, error) {
				return "resolved-password", nil
			})

			mockSvc := keycloakservice.NewMockKeycloakService(GinkgoT())
			mockSvc.EXPECT().
				CreateOrReplaceRealm(mock.Anything, mock.Anything).
				Return(nil, fmt.Errorf("keycloak 503: service unavailable"))

			factory := keycloak.ServiceFactoryFunc(func(_ context.Context, _ *identityv1.Realm, _ identityv1.RealmStatus) (keycloak.KeycloakService, func(), error) {
				return mockSvc, func() {}, nil
			})

			handler := NewHandlerRealm(factory)
			err := handler.CreateOrUpdate(ctx, realm)

			Expect(err).To(HaveOccurred())
			Expect(err.Error()).To(ContainSubstring("failed to create or update realm"))
			Expect(err.Error()).To(ContainSubstring("keycloak 503"))
		})

		It("should set Ready condition on success", func() {
			realm := newValidRealm()
			idp := newValidIdP()

			mockK8s.EXPECT().
				Get(mock.Anything, types.NamespacedName{Namespace: "default", Name: "test-idp"}, mock.AnythingOfType("*v1.IdentityProvider"), mock.Anything).
				Run(func(_ context.Context, _ types.NamespacedName, obj pkgclient.Object, _ ...pkgclient.GetOption) {
					*obj.(*identityv1.IdentityProvider) = *idp
				}).
				Return(nil)

			overrideSecretsGet(func(_ context.Context, _ string) (string, error) {
				return "resolved-password", nil
			})

			mockSvc := keycloakservice.NewMockKeycloakService(GinkgoT())
			mockSvc.EXPECT().
				CreateOrReplaceRealm(mock.Anything, mock.Anything).
				Return(&keycloak.RealmSyncResult{}, nil)
			mockSvc.EXPECT().
				ResolveIssuerUrl(mock.Anything, "test-realm", "").
				Return(testIssuerUrl, nil)
			mockSvc.EXPECT().
				DeleteSecretRotationPolicy(mock.Anything, "test-realm").
				Return(nil)
			mockSvc.EXPECT().
				ConfigureClientScopes(mock.Anything, "test-realm", mock.Anything).
				Return(nil)

			factory := keycloak.ServiceFactoryFunc(func(_ context.Context, _ *identityv1.Realm, _ identityv1.RealmStatus) (keycloak.KeycloakService, func(), error) {
				return mockSvc, func() {}, nil
			})

			handler := NewHandlerRealm(factory)
			err := handler.CreateOrUpdate(ctx, realm)

			Expect(err).ToNot(HaveOccurred())

			By("verifying the Ready condition is set")
			conditions := realm.GetConditions()
			Expect(conditions).ToNot(BeEmpty())

			var readyFound bool
			for _, c := range conditions {
				if c.Type == condition.ConditionTypeReady && c.Status == metav1.ConditionTrue {
					readyFound = true
				}
			}
			Expect(readyFound).To(BeTrue(), "realm should have Ready=True condition after successful CreateOrUpdate")

			By("verifying realm status fields are populated from the IdentityProvider")
			Expect(realm.Status.IssuerUrl).To(Equal(testIssuerUrl))
			Expect(realm.Status.AdminClientId).To(Equal(idp.Spec.AdminClientId))
			Expect(realm.Status.AdminUserName).To(Equal(idp.Spec.AdminUserName))
			Expect(realm.Status.AdminPassword).To(Equal(idp.Spec.AdminPassword))
			Expect(realm.Status.AdminUrl).To(Equal(idp.Status.AdminUrl))
			Expect(realm.Status.AdminTokenUrl).To(Equal(idp.Status.AdminTokenUrl))
		})

		It("should call DeleteSecretRotationPolicy when SecretRotation is nil", func() {
			realm := newValidRealm()
			idp := newValidIdP()

			mockK8s.EXPECT().
				Get(mock.Anything, types.NamespacedName{Namespace: "default", Name: "test-idp"}, mock.AnythingOfType("*v1.IdentityProvider"), mock.Anything).
				Run(func(_ context.Context, _ types.NamespacedName, obj pkgclient.Object, _ ...pkgclient.GetOption) {
					*obj.(*identityv1.IdentityProvider) = *idp
				}).
				Return(nil)

			overrideSecretsGet(func(_ context.Context, _ string) (string, error) {
				return "resolved-password", nil
			})

			mockSvc := keycloakservice.NewMockKeycloakService(GinkgoT())
			mockSvc.EXPECT().
				CreateOrReplaceRealm(mock.Anything, mock.Anything).
				Return(&keycloak.RealmSyncResult{}, nil)
			mockSvc.EXPECT().
				ResolveIssuerUrl(mock.Anything, "test-realm", "").
				Return(testIssuerUrl, nil)
			mockSvc.EXPECT().
				DeleteSecretRotationPolicy(mock.Anything, "test-realm").
				Return(nil)
			mockSvc.EXPECT().
				ConfigureClientScopes(mock.Anything, "test-realm", mock.Anything).
				Return(nil)
			// ConfigureSecretRotationPolicy should NOT be called — mockery
			// will fail the test if it is called unexpectedly.

			factory := keycloak.ServiceFactoryFunc(func(_ context.Context, _ *identityv1.Realm, _ identityv1.RealmStatus) (keycloak.KeycloakService, func(), error) {
				return mockSvc, func() {}, nil
			})

			handler := NewHandlerRealm(factory)
			err := handler.CreateOrUpdate(ctx, realm)

			Expect(err).ToNot(HaveOccurred())
		})

		It("should call ConfigureSecretRotationPolicy when SecretRotation is set", func() {
			realm := newValidRealm()
			realm.Spec.SecretRotation = &identityv1.SecretRotationConfig{
				GracePeriod:             metav1.Duration{Duration: 5 * time.Minute},
				ExpirationPeriod:        metav1.Duration{Duration: 29 * 24 * time.Hour},
				RemainingRotationPeriod: metav1.Duration{Duration: 10 * 24 * time.Hour},
			}
			idp := newValidIdP()

			mockK8s.EXPECT().
				Get(mock.Anything, types.NamespacedName{Namespace: "default", Name: "test-idp"}, mock.AnythingOfType("*v1.IdentityProvider"), mock.Anything).
				Run(func(_ context.Context, _ types.NamespacedName, obj pkgclient.Object, _ ...pkgclient.GetOption) {
					*obj.(*identityv1.IdentityProvider) = *idp
				}).
				Return(nil)

			overrideSecretsGet(func(_ context.Context, _ string) (string, error) {
				return "resolved-password", nil
			})

			mockSvc := keycloakservice.NewMockKeycloakService(GinkgoT())
			mockSvc.EXPECT().
				CreateOrReplaceRealm(mock.Anything, mock.Anything).
				Return(&keycloak.RealmSyncResult{}, nil)
			mockSvc.EXPECT().
				ResolveIssuerUrl(mock.Anything, "test-realm", "").
				Return(testIssuerUrl, nil)
			mockSvc.EXPECT().
				ConfigureSecretRotationPolicy(mock.Anything, "test-realm", realm.Spec.SecretRotation).
				Return(nil)
			mockSvc.EXPECT().
				ConfigureClientScopes(mock.Anything, "test-realm", mock.Anything).
				Return(nil)

			factory := keycloak.ServiceFactoryFunc(func(_ context.Context, _ *identityv1.Realm, _ identityv1.RealmStatus) (keycloak.KeycloakService, func(), error) {
				return mockSvc, func() {}, nil
			})

			handler := NewHandlerRealm(factory)
			err := handler.CreateOrUpdate(ctx, realm)

			Expect(err).ToNot(HaveOccurred())

			By("verifying the Ready condition is still set")
			var readyFound bool
			for _, c := range realm.GetConditions() {
				if c.Type == condition.ConditionTypeReady && c.Status == metav1.ConditionTrue {
					readyFound = true
				}
			}
			Expect(readyFound).To(BeTrue())
		})

		It("should return an error when ConfigureSecretRotationPolicy fails", func() {
			realm := newValidRealm()
			realm.Spec.SecretRotation = &identityv1.SecretRotationConfig{
				GracePeriod:             metav1.Duration{Duration: 10 * time.Minute},
				ExpirationPeriod:        metav1.Duration{Duration: 29 * 24 * time.Hour},
				RemainingRotationPeriod: metav1.Duration{Duration: 10 * 24 * time.Hour},
			}
			idp := newValidIdP()

			mockK8s.EXPECT().
				Get(mock.Anything, types.NamespacedName{Namespace: "default", Name: "test-idp"}, mock.AnythingOfType("*v1.IdentityProvider"), mock.Anything).
				Run(func(_ context.Context, _ types.NamespacedName, obj pkgclient.Object, _ ...pkgclient.GetOption) {
					*obj.(*identityv1.IdentityProvider) = *idp
				}).
				Return(nil)

			overrideSecretsGet(func(_ context.Context, _ string) (string, error) {
				return "resolved-password", nil
			})

			mockSvc := keycloakservice.NewMockKeycloakService(GinkgoT())
			mockSvc.EXPECT().
				CreateOrReplaceRealm(mock.Anything, mock.Anything).
				Return(&keycloak.RealmSyncResult{}, nil)
			mockSvc.EXPECT().
				ResolveIssuerUrl(mock.Anything, "test-realm", "").
				Return(testIssuerUrl, nil)
			mockSvc.EXPECT().
				ConfigureSecretRotationPolicy(mock.Anything, "test-realm", realm.Spec.SecretRotation).
				Return(fmt.Errorf("keycloak 403: forbidden"))

			factory := keycloak.ServiceFactoryFunc(func(_ context.Context, _ *identityv1.Realm, _ identityv1.RealmStatus) (keycloak.KeycloakService, func(), error) {
				return mockSvc, func() {}, nil
			})

			handler := NewHandlerRealm(factory)
			err := handler.CreateOrUpdate(ctx, realm)

			Expect(err).To(HaveOccurred())
			Expect(err.Error()).To(ContainSubstring("failed to configure secret rotation policy"))
			Expect(err.Error()).To(ContainSubstring("keycloak 403"))
		})

		It("should return an error when DeleteSecretRotationPolicy fails", func() {
			realm := newValidRealm()
			idp := newValidIdP()

			mockK8s.EXPECT().
				Get(mock.Anything, types.NamespacedName{Namespace: "default", Name: "test-idp"}, mock.AnythingOfType("*v1.IdentityProvider"), mock.Anything).
				Run(func(_ context.Context, _ types.NamespacedName, obj pkgclient.Object, _ ...pkgclient.GetOption) {
					*obj.(*identityv1.IdentityProvider) = *idp
				}).
				Return(nil)

			overrideSecretsGet(func(_ context.Context, _ string) (string, error) {
				return "resolved-password", nil
			})

			mockSvc := keycloakservice.NewMockKeycloakService(GinkgoT())
			mockSvc.EXPECT().
				CreateOrReplaceRealm(mock.Anything, mock.Anything).
				Return(&keycloak.RealmSyncResult{}, nil)
			mockSvc.EXPECT().
				ResolveIssuerUrl(mock.Anything, "test-realm", "").
				Return(testIssuerUrl, nil)
			mockSvc.EXPECT().
				DeleteSecretRotationPolicy(mock.Anything, "test-realm").
				Return(fmt.Errorf("keycloak 500: internal server error"))

			factory := keycloak.ServiceFactoryFunc(func(_ context.Context, _ *identityv1.Realm, _ identityv1.RealmStatus) (keycloak.KeycloakService, func(), error) {
				return mockSvc, func() {}, nil
			})

			handler := NewHandlerRealm(factory)
			err := handler.CreateOrUpdate(ctx, realm)

			Expect(err).To(HaveOccurred())
			Expect(err.Error()).To(ContainSubstring("failed to delete secret rotation policy"))
			Expect(err.Error()).To(ContainSubstring("keycloak 500"))
		})
	})

	Context("CreateOrUpdate with attributes", func() {
		var idp *identityv1.IdentityProvider

		expectIdP := func() {
			mockK8s.EXPECT().
				Get(mock.Anything, types.NamespacedName{Namespace: "default", Name: "test-idp"}, mock.AnythingOfType("*v1.IdentityProvider"), mock.Anything).
				Run(func(_ context.Context, _ types.NamespacedName, obj pkgclient.Object, _ ...pkgclient.GetOption) {
					*obj.(*identityv1.IdentityProvider) = *idp
				}).
				Return(nil)
			overrideSecretsGet(func(_ context.Context, _ string) (string, error) {
				return "resolved-password", nil
			})
		}

		handlerFor := func(svc keycloak.KeycloakService) *HandlerRealm {
			return NewHandlerRealm(keycloak.ServiceFactoryFunc(func(context.Context, *identityv1.Realm, identityv1.RealmStatus) (keycloak.KeycloakService, func(), error) {
				return svc, func() {}, nil
			}))
		}

		BeforeEach(func() {
			idp = newValidIdP()
		})

		It("should sync an invalid frontendUrl and resolve the issuer via Keycloak", func() {
			realm := newValidRealm()
			realm.Spec.Attributes = map[string]string{"frontendUrl": "not a url"}
			expectIdP()

			mockSvc := keycloakservice.NewMockKeycloakService(GinkgoT())
			mockSvc.EXPECT().CreateOrReplaceRealm(mock.Anything, realm).
				Return(&keycloak.RealmSyncResult{ManagedAttributes: []string{"frontendUrl"}, FrontendUrl: "not a url"}, nil)
			mockSvc.EXPECT().ResolveIssuerUrl(mock.Anything, "test-realm", "not a url").
				Return("https://public.example.com/realms/test-realm", nil)
			mockSvc.EXPECT().DeleteSecretRotationPolicy(mock.Anything, "test-realm").Return(nil)
			mockSvc.EXPECT().ConfigureClientScopes(mock.Anything, "test-realm", mock.Anything).Return(nil)

			Expect(handlerFor(mockSvc).CreateOrUpdate(ctx, realm)).To(Succeed())
			Expect(realm.Status.IssuerUrl).To(Equal("https://public.example.com/realms/test-realm"))
		})

		It("should not require a previous issuer URL to sync", func() {
			realm := newValidRealm()
			realm.Status.IssuerUrl = ""
			expectIdP()

			mockSvc := keycloakservice.NewMockKeycloakService(GinkgoT())
			mockSvc.EXPECT().CreateOrReplaceRealm(mock.Anything, realm).
				Return(&keycloak.RealmSyncResult{}, nil)
			mockSvc.EXPECT().ResolveIssuerUrl(mock.Anything, "test-realm", "").
				Return("https://public.example.com/realms/test-realm", nil)
			mockSvc.EXPECT().DeleteSecretRotationPolicy(mock.Anything, "test-realm").Return(nil)
			mockSvc.EXPECT().ConfigureClientScopes(mock.Anything, "test-realm", mock.Anything).Return(nil)

			Expect(handlerFor(mockSvc).CreateOrUpdate(ctx, realm)).To(Succeed())

			By("using the discovered issuer rather than the management URL")
			Expect(realm.Status.IssuerUrl).To(Equal("https://public.example.com/realms/test-realm"))
			managementIssuer, err := keycloak.DetermineIssuerUrlFrom(idp.Spec.AdminUrl, realm.Name)
			Expect(err).ToNot(HaveOccurred())
			Expect(realm.Status.IssuerUrl).ToNot(Equal(managementIssuer))
		})

		It("should store sorted managed attributes and the issuer from the effective frontendUrl", func() {
			realm := newValidRealm()
			realm.Spec.Attributes = map[string]string{"frontendUrl": "https://iam.example.com/auth", "a": "1"}
			expectIdP()

			mockSvc := keycloakservice.NewMockKeycloakService(GinkgoT())
			mockSvc.EXPECT().CreateOrReplaceRealm(mock.Anything, realm).
				Return(&keycloak.RealmSyncResult{
					ManagedAttributes: []string{"a", "frontendUrl"},
					FrontendUrl:       "https://iam.example.com/auth",
				}, nil)
			mockSvc.EXPECT().ResolveIssuerUrl(mock.Anything, "test-realm", "https://iam.example.com/auth").
				Return(testIssuerUrl, nil)
			mockSvc.EXPECT().DeleteSecretRotationPolicy(mock.Anything, "test-realm").Return(nil)
			mockSvc.EXPECT().ConfigureClientScopes(mock.Anything, "test-realm", mock.Anything).Return(nil)

			Expect(handlerFor(mockSvc).CreateOrUpdate(ctx, realm)).To(Succeed())
			Expect(realm.Status.ManagedAttributes).To(Equal([]string{"a", "frontendUrl"}))
			Expect(realm.Status.IssuerUrl).To(Equal(testIssuerUrl))
		})

		It("should clear the issuer and keep attribute ownership when issuer resolution fails", func() {
			realm := newValidRealm()
			realm.Spec.Attributes = map[string]string{"a": "1"}
			realm.Status.IssuerUrl = "https://keycloak.example.com/auth/realms/test-realm"
			expectIdP()

			mockSvc := keycloakservice.NewMockKeycloakService(GinkgoT())
			mockSvc.EXPECT().CreateOrReplaceRealm(mock.Anything, realm).
				Return(&keycloak.RealmSyncResult{ManagedAttributes: []string{"a"}}, nil)
			mockSvc.EXPECT().ResolveIssuerUrl(mock.Anything, "test-realm", "").
				Return("", ctrlerrors.RetryableErrorf("connection refused"))

			err := handlerFor(mockSvc).CreateOrUpdate(ctx, realm)

			Expect(err).To(MatchError(ContainSubstring("failed to resolve issuer URL")))
			var re ctrlerrors.RetryableError
			Expect(errors.As(err, &re)).To(BeTrue())
			Expect(realm.Status.IssuerUrl).To(BeEmpty())
			Expect(realm.Status.ManagedAttributes).To(Equal([]string{"a"}))
			Expect(meta.IsStatusConditionTrue(realm.Status.Conditions, condition.ConditionTypeReady)).To(BeFalse())
		})

		It("should clear the issuer when issuer resolution fails while planning", func() {
			realm := newValidRealm()
			realm.Status.IssuerUrl = "https://keycloak.example.com/auth/realms/test-realm"
			expectIdP()
			gate, err := changeset.Load(changeset.Options{Mode: changeset.ModeOff, Kinds: keycloak.EntityKinds}, "")
			Expect(err).NotTo(HaveOccurred())

			mockSvc := keycloakservice.NewMockKeycloakService(GinkgoT())
			mockSvc.EXPECT().CreateOrReplaceRealm(mock.Anything, mock.Anything).
				Return(&keycloak.RealmSyncResult{}, nil)
			mockSvc.EXPECT().ResolveIssuerUrl(mock.Anything, "test-realm", "").
				Return("", ctrlerrors.RetryableErrorf("connection refused"))
			h := handlerFor(mockSvc)
			h.Gate = gate

			err = h.CreateOrUpdate(ctx, realm)
			Expect(err).To(MatchError(ContainSubstring("failed to resolve issuer URL")))
			Expect(realm.Status.IssuerUrl).To(BeEmpty())

			By("reporting the technical error as not ready, unlike a Migration Mode block")
			controller.EnsureNotReadyOnError(ctx, nil, realm, err)
			ready := meta.FindStatusCondition(realm.GetConditions(), condition.ConditionTypeReady)
			Expect(ready).NotTo(BeNil())
			Expect(ready.Status).To(Equal(metav1.ConditionFalse))
			Expect(ready.Reason).NotTo(Equal(condition.ReasonMigrationBlocked))
		})

		It("should keep attribute ownership when a later step fails", func() {
			realm := newValidRealm()
			expectIdP()

			mockSvc := keycloakservice.NewMockKeycloakService(GinkgoT())
			mockSvc.EXPECT().CreateOrReplaceRealm(mock.Anything, realm).
				Return(&keycloak.RealmSyncResult{ManagedAttributes: []string{"a"}}, nil)
			mockSvc.EXPECT().ResolveIssuerUrl(mock.Anything, "test-realm", "").Return(testIssuerUrl, nil)
			mockSvc.EXPECT().DeleteSecretRotationPolicy(mock.Anything, "test-realm").Return(nil)
			mockSvc.EXPECT().ConfigureClientScopes(mock.Anything, "test-realm", mock.Anything).
				Return(fmt.Errorf("scope failure"))

			Expect(handlerFor(mockSvc).CreateOrUpdate(ctx, realm)).ToNot(Succeed())
			Expect(realm.Status.ManagedAttributes).To(Equal([]string{"a"}))
		})

		It("should publish the planned issuer of a Realm that Migration Mode blocks", func() {
			realm := newValidRealm()
			expectIdP()
			gate, err := changeset.Load(changeset.Options{Mode: changeset.ModeStrict, Kinds: keycloak.EntityKinds}, "")
			Expect(err).NotTo(HaveOccurred())

			mockSvc := keycloakservice.NewMockKeycloakService(GinkgoT())
			mockSvc.EXPECT().CreateOrReplaceRealm(mock.Anything, mock.Anything).
				RunAndReturn(func(ctx context.Context, r *identityv1.Realm) (*keycloak.RealmSyncResult, error) {
					_, writeErr := gate.CheckWrite(ctx, changeset.Ref{Kind: "realm", Name: r.Name},
						map[string]any{"displayName": "new"}, map[string]any{"displayName": "old"}, true)
					return &keycloak.RealmSyncResult{}, writeErr
				})
			mockSvc.EXPECT().ResolveIssuerUrl(mock.Anything, "test-realm", "").Return(testIssuerUrl, nil)
			mockSvc.EXPECT().DeleteSecretRotationPolicy(mock.Anything, "test-realm").Return(nil)
			mockSvc.EXPECT().ConfigureClientScopes(mock.Anything, "test-realm", mock.Anything).Return(nil)
			h := handlerFor(mockSvc)
			h.Gate = gate

			err = h.CreateOrUpdate(ctx, realm)
			Expect(errors.As(err, new(changeset.MigrationBlockedError))).To(BeTrue())
			Expect(realm.Status.Migration).NotTo(BeNil())
			Expect(realm.Status.IssuerUrl).To(Equal(testIssuerUrl))

			By("keeping an issuer that was already confirmed")
			realm.Status.IssuerUrl = "https://confirmed.example.com/realms/test-realm"
			Expect(errors.As(h.CreateOrUpdate(ctx, realm), new(changeset.MigrationBlockedError))).To(BeTrue())
			Expect(realm.Status.IssuerUrl).To(Equal("https://confirmed.example.com/realms/test-realm"))
		})

		It("should not publish the planned issuer of a blocked frontendUrl change", func() {
			realm := newValidRealm()
			expectIdP()
			gate, err := changeset.Load(changeset.Options{Mode: changeset.ModeStrict, Kinds: keycloak.EntityKinds}, "")
			Expect(err).NotTo(HaveOccurred())

			mockSvc := keycloakservice.NewMockKeycloakService(GinkgoT())
			mockSvc.EXPECT().CreateOrReplaceRealm(mock.Anything, mock.Anything).
				RunAndReturn(func(ctx context.Context, r *identityv1.Realm) (*keycloak.RealmSyncResult, error) {
					_, writeErr := gate.CheckWrite(ctx, changeset.Ref{Kind: "realm", Name: r.Name},
						map[string]any{"attributes": map[string]any{"frontendUrl": "https://new.example.com/auth"}},
						map[string]any{"attributes": map[string]any{"frontendUrl": "https://old.example.com/auth"}}, true)
					return &keycloak.RealmSyncResult{FrontendUrl: "https://new.example.com/auth"}, writeErr
				})
			mockSvc.EXPECT().ResolveIssuerUrl(mock.Anything, "test-realm", "https://new.example.com/auth").
				Return("https://new.example.com/auth/realms/test-realm", nil)
			mockSvc.EXPECT().DeleteSecretRotationPolicy(mock.Anything, "test-realm").Return(nil)
			mockSvc.EXPECT().ConfigureClientScopes(mock.Anything, "test-realm", mock.Anything).Return(nil)
			h := handlerFor(mockSvc)
			h.Gate = gate

			Expect(errors.As(h.CreateOrUpdate(ctx, realm), new(changeset.MigrationBlockedError))).To(BeTrue())
			Expect(realm.Status.IssuerUrl).To(BeEmpty())
		})

		It("should keep previous ownership when the realm sync fails", func() {
			realm := newValidRealm()
			realm.Status.ManagedAttributes = []string{"old"}
			expectIdP()

			mockSvc := keycloakservice.NewMockKeycloakService(GinkgoT())
			mockSvc.EXPECT().CreateOrReplaceRealm(mock.Anything, realm).
				Return(nil, fmt.Errorf("keycloak 500"))

			Expect(handlerFor(mockSvc).CreateOrUpdate(ctx, realm)).ToNot(Succeed())
			Expect(realm.Status.ManagedAttributes).To(Equal([]string{"old"}))
		})
	})

	Context("Delete", func() {
		It("should succeed and not mutate the admin password", func() {
			realm := newValidRealm()
			realm.Status = identityv1.RealmStatus{
				IssuerUrl:     "https://keycloak.example.com/auth/realms/test-realm",
				AdminClientId: "admin-cli",
				AdminUserName: "admin",
				AdminPassword: "$<secret-id>",
				AdminUrl:      "https://keycloak.example.com/auth/admin/realms/",
				AdminTokenUrl: "https://keycloak.example.com/auth/realms/master/protocol/openid-connect/token",
			}

			overrideSecretsGet(func(_ context.Context, _ string) (string, error) {
				return "resolved-password", nil
			})

			mockSvc := keycloakservice.NewMockKeycloakService(GinkgoT())
			mockSvc.EXPECT().
				DeleteRealm(mock.Anything, "test-realm").
				Return(nil)

			factory := keycloak.ServiceFactoryFunc(func(_ context.Context, _ *identityv1.Realm, _ identityv1.RealmStatus) (keycloak.KeycloakService, func(), error) {
				return mockSvc, func() {}, nil
			})

			handler := NewHandlerRealm(factory)
			err := handler.Delete(ctx, realm)

			Expect(err).ToNot(HaveOccurred())

			By("verifying the admin password was not mutated")
			Expect(realm.Status.AdminPassword).To(Equal("$<secret-id>"),
				"realm.Status.AdminPassword should not be mutated with resolved plaintext")
		})

		It("should return an error when secret resolution fails", func() {
			realm := newValidRealm()
			realm.Status.AdminPassword = "$<secret-id>"

			overrideSecretsGet(func(_ context.Context, _ string) (string, error) {
				return "", fmt.Errorf("secret manager unavailable")
			})

			handler := NewHandlerRealm(unusedFactory)
			err := handler.Delete(ctx, realm)

			Expect(err).To(HaveOccurred())
			Expect(err.Error()).To(ContainSubstring("failed to retrieve password from secret manager"))
		})

		It("should return an error when the client factory fails", func() {
			realm := newValidRealm()
			realm.Status = identityv1.RealmStatus{
				AdminPassword: "plain-password",
				AdminUrl:      "https://keycloak.example.com/auth/admin/realms/",
				AdminTokenUrl: "https://keycloak.example.com/auth/realms/master/protocol/openid-connect/token",
				IssuerUrl:     "https://keycloak.example.com/auth/realms/test-realm",
				AdminClientId: "admin-cli",
				AdminUserName: "admin",
			}

			overrideSecretsGet(func(_ context.Context, ref string) (string, error) {
				return ref, nil
			})

			factoryErr := fmt.Errorf("oauth2 token failure")
			factory := keycloak.ServiceFactoryFunc(func(_ context.Context, _ *identityv1.Realm, _ identityv1.RealmStatus) (keycloak.KeycloakService, func(), error) {
				return nil, nil, factoryErr
			})

			handler := NewHandlerRealm(factory)
			err := handler.Delete(ctx, realm)

			Expect(err).To(HaveOccurred())
			Expect(err.Error()).To(ContainSubstring("failed to get keycloak client"))
			Expect(errors.Is(err, factoryErr)).To(BeTrue())
		})

		It("should return an error when Keycloak DeleteRealm fails", func() {
			realm := newValidRealm()
			realm.Status = identityv1.RealmStatus{
				AdminPassword: "plain-password",
				AdminUrl:      "https://keycloak.example.com/auth/admin/realms/",
				AdminTokenUrl: "https://keycloak.example.com/auth/realms/master/protocol/openid-connect/token",
				IssuerUrl:     "https://keycloak.example.com/auth/realms/test-realm",
				AdminClientId: "admin-cli",
				AdminUserName: "admin",
			}

			overrideSecretsGet(func(_ context.Context, ref string) (string, error) {
				return ref, nil
			})

			mockSvc := keycloakservice.NewMockKeycloakService(GinkgoT())
			mockSvc.EXPECT().
				DeleteRealm(mock.Anything, "test-realm").
				Return(fmt.Errorf("keycloak 500: internal server error"))

			factory := keycloak.ServiceFactoryFunc(func(_ context.Context, _ *identityv1.Realm, _ identityv1.RealmStatus) (keycloak.KeycloakService, func(), error) {
				return mockSvc, func() {}, nil
			})

			handler := NewHandlerRealm(factory)
			err := handler.Delete(ctx, realm)

			Expect(err).To(HaveOccurred())
			Expect(err.Error()).To(ContainSubstring("failed to delete realm"))
			Expect(err.Error()).To(ContainSubstring("keycloak 500"))
		})
	})
})
