// Copyright 2025 Deutsche Telekom IT GmbH
//
// SPDX-License-Identifier: Apache-2.0

package controller

import (
	"context"

	ghErrors "github.com/pkg/errors"
	"k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/meta"
	"sigs.k8s.io/controller-runtime/pkg/client"

	"github.com/telekom/controlplane/common/pkg/condition"
	identityv1 "github.com/telekom/controlplane/identity/api/v1"
	identityproviderModel "github.com/telekom/controlplane/identity/internal/testutil/fixtures/identityprovider"
	realmModel "github.com/telekom/controlplane/identity/internal/testutil/fixtures/realm"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
)

var _ = Describe("Realm Controller", func() {
	Context("When reconciling a resource", func() {
		// IDP related
		realmIdpName := "keycloak-test-realm"
		realmIdpRef := client.ObjectKey{
			Name:      realmIdpName,
			Namespace: testNamespace,
		}
		realmIdp := identityproviderModel.NewIdentityProvider(realmIdpName, testNamespace, testEnvironment)

		// Realm related
		realmName := "test-realm"
		realmRef := client.ObjectKey{
			Name:      realmName,
			Namespace: testNamespace,
		}
		testRealm := realmModel.NewRealm(realmName, testNamespace, testEnvironment, realmIdpName)

		expectedRealmStatus := identityv1.RealmStatus{
			IssuerUrl:     "https://iris-distcp1-dataplane1.dev.dhei.telekom.de/auth/realms/test-realm",
			AdminClientId: "admin-cli",
			AdminUserName: "admin",
			AdminPassword: "password",
			AdminUrl:      "https://iris-distcp1-dataplane1.dev.dhei.telekom.de/auth/admin/realms/",
			AdminTokenUrl: "https://iris-distcp1-dataplane1.dev.dhei.telekom.de/auth/realms/master/protocol/openid-connect/token",
		}

		BeforeEach(func() {
			By("creating the custom resource for the Kind IdentityProvider")
			NewIdentityProvider(ctx, realmIdpRef, realmIdp)

			By("creating the custom resource for the Kind Realm")
			NewRealm(ctx, realmRef, testRealm)
		})

		AfterEach(func() {
			By("Cleanup the specific resource instance Realm")
			DeleteRealm(ctx, realmRef)

			By("deleting the custom resource for the Kind IdentityProvider")
			DeleteIdentityProvider(ctx, realmIdpRef)
		})
		It("should successfully reconcile the resource", func() {
			Eventually(func(g Gomega) {
				VerifyRealm(ctx, g, realmRef, testRealm, expectedRealmStatus)
			}, timeout, interval).Should(Succeed())
		})
	})
})

//nolint:gocritic // Test helper compares the full expected status structure.
func VerifyRealm(ctx context.Context, gomega Gomega, namespacedName client.ObjectKey, realmToVerify *identityv1.Realm, expectedRealmStatus identityv1.RealmStatus) {
	realmResource := &identityv1.Realm{}
	err := k8sClient.Get(ctx, namespacedName, realmResource)

	gomega.Expect(err).NotTo(HaveOccurred())

	gomega.Expect(realmResource.Spec).To(Equal(realmToVerify.Spec))
	gomega.Expect(realmResource.Status.Conditions).To(HaveLen(2))
	gomega.Expect(realmResource.Status.IssuerUrl).To(Equal(expectedRealmStatus.IssuerUrl))
	gomega.Expect(realmResource.Status.AdminClientId).To(Equal(expectedRealmStatus.AdminClientId))
	gomega.Expect(realmResource.Status.AdminUserName).To(Equal(expectedRealmStatus.AdminUserName))
	gomega.Expect(realmResource.Status.AdminPassword).To(Equal(expectedRealmStatus.AdminPassword))
	gomega.Expect(realmResource.Status.AdminUrl).To(Equal(expectedRealmStatus.AdminUrl))
	gomega.Expect(realmResource.Status.AdminTokenUrl).To(Equal(expectedRealmStatus.AdminTokenUrl))
	gomega.Expect(meta.IsStatusConditionTrue(realmResource.Status.Conditions, condition.ConditionTypeProcessing)).To(BeFalse())
	gomega.Expect(meta.IsStatusConditionTrue(realmResource.Status.Conditions, condition.ConditionTypeReady)).To(BeTrue())
}

func VerifyRealmIsAvailable(clientRealmRef client.ObjectKey) {
	Eventually(func() error {
		return GetRealm(ctx, clientRealmRef)
	}, timeout, interval).Should(Succeed())
}

func GetRealm(ctx context.Context, namespacedName client.ObjectKey) error {
	realmResource := &identityv1.Realm{}
	err := k8sClient.Get(ctx, namespacedName, realmResource)
	if err != nil {
		return err
	}
	if realmResource.Status.IssuerUrl == "" {
		return ghErrors.New("Realm not ready yet. IssuerUrl is empty.")
	}
	return nil
}

func NewRealm(ctx context.Context, namespacedName client.ObjectKey, realm *identityv1.Realm) {
	// The Realm controller watches provider updates, which can trigger a
	// second reconcile before the cache sees the Realm's new finalizer.
	Eventually(func(g Gomega) {
		provider := &identityv1.IdentityProvider{}
		g.Expect(k8sClient.Get(ctx, realm.Spec.IdentityProvider.K8s(), provider)).To(Succeed())
		g.Expect(condition.IsReady(provider)).To(BeTrue(), "waiting for provider %s", realm.Spec.IdentityProvider)
	}, timeout, interval).Should(Succeed())

	realmResource := &identityv1.Realm{}
	err := k8sClient.Get(ctx, namespacedName, realmResource)
	if err != nil && errors.IsNotFound(err) {
		Expect(k8sClient.Create(ctx, realm)).To(Succeed())
	}
}

func DeleteRealm(ctx context.Context, namespacedName client.ObjectKey) {
	realmResource := &identityv1.Realm{}
	err := k8sClient.Get(ctx, namespacedName, realmResource)
	Expect(err).NotTo(HaveOccurred())

	Expect(k8sClient.Delete(ctx, realmResource)).To(Succeed())
}

var _ = Describe("Realm without environment label", func() {
	It("can be deleted after it was reconciled", func() {
		realm := realmModel.NewRealm("no-environment", testNamespace, testEnvironment, "some-idp")
		realm.Labels = nil
		Expect(k8sClient.Create(ctx, realm)).To(Succeed())

		Eventually(func(g Gomega) {
			current := &identityv1.Realm{}
			g.Expect(k8sClient.Get(ctx, client.ObjectKeyFromObject(realm), current)).To(Succeed())
			g.Expect(meta.IsStatusConditionFalse(current.Status.Conditions, condition.ConditionTypeProcessing)).To(BeTrue())
			g.Expect(current.Finalizers).To(BeEmpty())
		}, timeout, interval).Should(Succeed())

		Expect(k8sClient.Delete(ctx, realm)).To(Succeed())
		Eventually(func() bool {
			return errors.IsNotFound(k8sClient.Get(ctx, client.ObjectKeyFromObject(realm), &identityv1.Realm{}))
		}, timeout, interval).Should(BeTrue())
	})
})

var _ = Describe("Realm attribute validation", func() {
	newRealmWithAttributes := func(name string, attributes map[string]string) *identityv1.Realm {
		realm := realmModel.NewRealm(name, testNamespace, testEnvironment, "some-idp")
		realm.Spec.Attributes = attributes
		return realm
	}

	DescribeTable("should reject invalid attributes",
		func(attributes map[string]string, expectedMessage string) {
			err := k8sClient.Create(ctx, newRealmWithAttributes("invalid-attributes", attributes), client.DryRunAll)
			Expect(err).To(HaveOccurred())
			Expect(errors.IsInvalid(err)).To(BeTrue(), "expected an invalid error, got %v", err)
			Expect(err.Error()).To(ContainSubstring(expectedMessage))
		},
		Entry("empty key", map[string]string{"": "value"}, "attribute keys must not be empty"),
	)

	DescribeTable("should accept attributes, including a malformed frontendUrl",
		func(attributes map[string]string) {
			realm := newRealmWithAttributes("valid-attributes", attributes)
			// Validate admission without racing controller finalizer setup and cleanup.
			Expect(k8sClient.Create(ctx, realm, client.DryRunAll)).To(Succeed())
		},
		Entry("generic attribute", map[string]string{"displayName": "My Realm"}),
		Entry("empty frontendUrl", map[string]string{"frontendUrl": ""}),
		Entry("frontendUrl with context path", map[string]string{"frontendUrl": "https://iam.example.com/auth"}),
		Entry("frontendUrl with trailing slash and port", map[string]string{"frontendUrl": "http://iam.example.com:8080/auth/"}),
		Entry("frontendUrl containing realms in path", map[string]string{"frontendUrl": "https://iam.example.com/realms-proxy"}),
		Entry("malformed frontendUrl with fragment", map[string]string{"frontendUrl": "https://iam.example.com/auth#x"}),
		Entry("malformed frontendUrl with query", map[string]string{"frontendUrl": "https://iam.example.com/auth?x=1"}),
		Entry("malformed frontendUrl with credentials", map[string]string{"frontendUrl": "https://user:pw@iam.example.com"}),
		Entry("malformed frontendUrl with unsupported scheme", map[string]string{"frontendUrl": "ftp://iam.example.com"}),
		Entry("malformed frontendUrl without scheme", map[string]string{"frontendUrl": "iam.example.com/auth"}),
	)
})
