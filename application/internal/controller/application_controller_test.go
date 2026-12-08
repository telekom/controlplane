// Copyright 2025 Deutsche Telekom IT GmbH
//
// SPDX-License-Identifier: Apache-2.0

package controller

import (
	"context"

	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"sigs.k8s.io/controller-runtime/pkg/client"

	adminv1 "github.com/telekom/controlplane/admin/api/v1"
	applicationv1 "github.com/telekom/controlplane/application/api/v1"
	"github.com/telekom/controlplane/common/pkg/condition"
	"github.com/telekom/controlplane/common/pkg/config"
	ctypes "github.com/telekom/controlplane/common/pkg/types"
	gatewayv1 "github.com/telekom/controlplane/gateway/api/v1"
	identityv1 "github.com/telekom/controlplane/identity/api/v1"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
)

var _ = Describe("Application Controller", func() {
	Context("When reconciling a resource", func() {
		ctx := context.Background()

		var application *applicationv1.Application
		var zoneA *adminv1.Zone
		var zoneB *adminv1.Zone

		BeforeEach(func() {
			By("Checking if the Namespace is created")
			zoneNamespace := corev1.Namespace{}
			err := k8sClient.Get(ctx, client.ObjectKey{Name: "default"}, &zoneNamespace)
			Expect(err).NotTo(HaveOccurred())

			By("creating the Zone A")
			zoneA = &adminv1.Zone{
				ObjectMeta: metav1.ObjectMeta{
					Name:      "zone-a",
					Namespace: testNamespace,
					Labels: map[string]string{
						config.EnvironmentLabelKey: testEnvironment,
					},
				},
				Spec: adminv1.ZoneSpec{
					Visibility: adminv1.ZoneVisibilityWorld,
					Gateways: []adminv1.GatewayConfig{{
						Name: "default",
						Admin: adminv1.GatewayAdminConfig{
							Url: "http://gateway-admin.test.local:8001",
						},
					}, {
						Name:  "ai",
						Admin: adminv1.GatewayAdminConfig{Url: "http://ai-gateway-admin.test.local:8001"},
					}, {
						Name:  "event",
						Admin: adminv1.GatewayAdminConfig{Url: "http://event-gateway-admin.test.local:8001"},
					}}, Presets: []adminv1.Preset{
						{
							Name:       "default",
							Type:       adminv1.GatewayTypeAPI,
							Default:    true,
							GatewayRef: "default", IdentityProviderRef: "default",
							Urls: []adminv1.UrlConfig{
								{
									Hostname: "gateway.test.local",
									BasePath: "/",
								},
							},
						},
						{
							Name: "ai-default", Type: adminv1.GatewayTypeAI, Default: true,
							GatewayRef: "ai", IdentityProviderRef: "default",
							Urls: []adminv1.UrlConfig{{Hostname: "ai-gateway.test.local", BasePath: "/"}},
						},
						{
							Name: "event-default", Type: adminv1.GatewayTypeEvent, Default: true,
							GatewayRef: "event", IdentityProviderRef: "default",
							Urls: []adminv1.UrlConfig{{Hostname: "event-gateway.test.local", BasePath: "/"}},
						},
						{
							Name: "consumer-failover", Type: adminv1.GatewayTypeAPI,
							GatewayRef: "default", IdentityProviderRef: "default",
							Urls:     []adminv1.UrlConfig{{Hostname: "gateway.test.local", BasePath: "/"}},
							Features: []adminv1.Feature{{Name: adminv1.FeatureConsumerFailover, Enabled: true}},
						},
						{
							Name: "ai-consumer-failover", Type: adminv1.GatewayTypeAI,
							GatewayRef: "ai", IdentityProviderRef: "default",
							Urls:     []adminv1.UrlConfig{{Hostname: "ai-gateway.test.local", BasePath: "/"}},
							Features: []adminv1.Feature{{Name: adminv1.FeatureConsumerFailover, Enabled: true}},
						},
					},
					IdentityProviders: []adminv1.IdentityProviderConfig{{
						Name:     "default",
						TokenUrl: "http://idp.test.local:8080",
						Admin: adminv1.IdentityProviderAdminConfig{
							Url: "http://idp-admin.test.local:8080",
						},
					}},
					Redis: &adminv1.RedisConfig{
						Host: "redis://redis.test.local:6379",
					},
				},
			}
			Expect(k8sClient.Create(ctx, zoneA)).To(Succeed())

			By("simulating Zone A status (normally set by admin controller)")
			zoneA.Status = adminv1.ZoneStatus{
				Namespace: testNamespace,
				Gateways: []adminv1.GatewayStatus{{
					Name:    "default",
					Gateway: &ctypes.ObjectRef{Name: "test-gateway-a", Namespace: testNamespace},
				}, {
					Name: "ai", Gateway: &ctypes.ObjectRef{Name: "test-ai-gateway-a", Namespace: testNamespace},
				}, {
					Name: "event", Gateway: &ctypes.ObjectRef{Name: "test-event-gateway-a", Namespace: testNamespace},
				}},
				Presets: []adminv1.PresetStatus{{Name: "default", GatewayRef: &ctypes.ObjectRef{
					Name:      "test-gateway-a",
					Namespace: testNamespace,
				}, Links: adminv1.Links{
					Url: "https://gateway.test.local", Issuer: "https://idp.test.local/realms/test-env", LmsIssuer: "https://idp.test.local/realms/test-env-lms", TokenUrl: "https://identity.example.com/token",
				}}, {Name: "consumer-failover", GatewayRef: &ctypes.ObjectRef{
					Name:      "test-gateway-a",
					Namespace: testNamespace,
				}, Links: adminv1.Links{
					Url: "https://gateway.test.local", Issuer: "https://idp.test.local/realms/test-env", LmsIssuer: "https://idp.test.local/realms/test-env-lms", TokenUrl: "https://failover-identity.example.com/token",
				}}, {Name: "ai-consumer-failover", GatewayRef: &ctypes.ObjectRef{
					Name:      "test-ai-gateway-a",
					Namespace: testNamespace,
				}, Links: adminv1.Links{
					Url: "https://ai-gateway.test.local", Issuer: "https://idp.test.local/realms/test-env", LmsIssuer: "https://idp.test.local/realms/test-env-lms", TokenUrl: "https://failover-identity.example.com/token",
				}}},
				IdentityRealm: &ctypes.ObjectRef{Name: testEnvironment, Namespace: testNamespace},
			}
			zoneA.SetCondition(condition.NewReadyCondition("Ready", "testing"))
			Expect(k8sClient.Status().Update(ctx, zoneA)).To(Succeed())

			By("creating the Zone B")
			zoneB = &adminv1.Zone{
				ObjectMeta: metav1.ObjectMeta{
					Name:      "zone-b",
					Namespace: testNamespace,
					Labels: map[string]string{
						config.EnvironmentLabelKey: testEnvironment,
					},
				},
				Spec: adminv1.ZoneSpec{
					Visibility: adminv1.ZoneVisibilityWorld,
					Gateways: []adminv1.GatewayConfig{{
						Name: "default",
						Admin: adminv1.GatewayAdminConfig{
							Url: "http://gateway-admin.test.local:8001",
						},
					}}, Presets: []adminv1.Preset{
						{
							Name:       "default",
							Type:       adminv1.GatewayTypeAPI,
							Default:    true,
							GatewayRef: "default", IdentityProviderRef: "default",
							Urls: []adminv1.UrlConfig{
								{
									Hostname: "gateway-b.test.local",
									BasePath: "/",
								},
							},
						},
						{
							Name: "ai-default", Type: adminv1.GatewayTypeAI, Default: true,
							GatewayRef: "default", IdentityProviderRef: "default",
							Urls: []adminv1.UrlConfig{{Hostname: "gateway-b.test.local", BasePath: "/"}},
						},
						{
							Name: "consumer-failover", Type: adminv1.GatewayTypeAPI,
							GatewayRef: "default", IdentityProviderRef: "default",
							Urls:     []adminv1.UrlConfig{{Hostname: "gateway-b.test.local", BasePath: "/"}},
							Features: []adminv1.Feature{{Name: adminv1.FeatureConsumerFailover, Enabled: true}},
						},
						{
							Name: "ai-consumer-failover", Type: adminv1.GatewayTypeAI,
							GatewayRef: "default", IdentityProviderRef: "default",
							Urls:     []adminv1.UrlConfig{{Hostname: "gateway-b.test.local", BasePath: "/"}},
							Features: []adminv1.Feature{{Name: adminv1.FeatureConsumerFailover, Enabled: true}},
						},
					},
					IdentityProviders: []adminv1.IdentityProviderConfig{{
						Name:     "default",
						TokenUrl: "http://idp.test.local:8080",
						Admin: adminv1.IdentityProviderAdminConfig{
							Url: "http://idp-admin.test.local:8080",
						},
					}},
					Redis: &adminv1.RedisConfig{
						Host: "redis://redis.test.local:6379",
					},
				},
			}
			Expect(k8sClient.Create(ctx, zoneB)).To(Succeed())

			By("simulating Zone B status (normally set by admin controller)")
			zoneB.Status = adminv1.ZoneStatus{
				Namespace: testNamespace,
				Gateways: []adminv1.GatewayStatus{{
					Name:    "default",
					Gateway: &ctypes.ObjectRef{Name: "test-gateway-b", Namespace: testNamespace},
				}},
				Presets: []adminv1.PresetStatus{{Name: "default", GatewayRef: &ctypes.ObjectRef{
					Name:      "test-gateway-b",
					Namespace: testNamespace,
				}, Links: adminv1.Links{
					Url: "https://gateway-b.test.local", Issuer: "https://idp.test.local/realms/test-env", LmsIssuer: "https://idp.test.local/realms/test-env-lms", TokenUrl: "https://zone-b-identity.example.com/token",
				}}},
				IdentityRealm: &ctypes.ObjectRef{Name: testEnvironment, Namespace: testNamespace},
			}
			zoneB.SetCondition(condition.NewReadyCondition("Ready", "testing"))
			Expect(k8sClient.Status().Update(ctx, zoneB)).To(Succeed())
		})

		AfterEach(func() {
			By("Cleanup Zone A")
			Expect(k8sClient.Delete(ctx, zoneA)).To(Succeed())

			By("Cleanup Zone B")
			Expect(k8sClient.Delete(ctx, zoneB)).To(Succeed())
		})

		It("should successfully create an application", func() {
			By("Creating the Application resource")
			application = &applicationv1.Application{
				ObjectMeta: metav1.ObjectMeta{
					Name:      "test-application-1",
					Namespace: testNamespace,
					Labels: map[string]string{
						config.EnvironmentLabelKey: testEnvironment,
					},
				},
				Spec: applicationv1.ApplicationSpec{
					Team:          "test-my-team",
					TeamEmail:     "test-DTIT_ENI_Hub_Team_Hyperion@telekom.de",
					Secret:        "c6283fd0-77f2-452c-8437-4882cffde8e1",
					NeedsClient:   true,
					NeedsConsumer: true,
					Zone:          *ctypes.ObjectRefFromObject(zoneA),
				},
			}

			Expect(k8sClient.Create(ctx, application)).To(Succeed())

			// Simulate identity controller marking the primary client as Ready.
			markIdentityClientReady(ctx, "test-my-team--test-application-1--zone-a", testNamespace)

			Eventually(func(g Gomega) {
				By("Checking if the Application is created and all conditions are set")
				err := k8sClient.Get(ctx, client.ObjectKey{
					Name:      "test-application-1",
					Namespace: testNamespace,
				}, application)

				expectedClientId := "test-my-team--test-application-1"

				g.Expect(err).NotTo(HaveOccurred())
				g.Expect(application.Status.ClientId).To(Equal(expectedClientId))
				g.Expect(application.Status.ClientSecret).To(Equal("c6283fd0-77f2-452c-8437-4882cffde8e1"))
				g.Expect(application.Status.TokenUrl).To(Equal("https://identity.example.com/token"))

				g.Expect(application.Status.Clients).To(HaveLen(1))
				g.Expect(application.Status.Consumers).To(HaveLen(3))

				expectedResourceName := expectedClientId + "--zone-a"

				By("Checking if the Identity-Client is created")
				CheckStatusOfClient(ctx, g, expectedClientId, expectedResourceName, testNamespace)

				By("Checking if the Gateway-Consumer is created")
				CheckStatusOfConsumer(ctx, g, expectedClientId, expectedResourceName+"--default", testNamespace)
				CheckStatusOfConsumer(ctx, g, expectedClientId, expectedResourceName+"--ai", testNamespace)
				CheckStatusOfConsumer(ctx, g, expectedClientId, expectedResourceName+"--event", testNamespace)
			}, timeout, interval).Should(Succeed())
		})

		It("should successfully create an application with failover configured", func() {
			By("Creating the Application resource")
			application = &applicationv1.Application{
				ObjectMeta: metav1.ObjectMeta{
					Name:      "test-application-2",
					Namespace: testNamespace,
					Labels: map[string]string{
						config.EnvironmentLabelKey: testEnvironment,
					},
				},
				Spec: applicationv1.ApplicationSpec{
					Team:          "test-my-team",
					TeamEmail:     "test-DTIT_ENI_Hub_Team_Hyperion@telekom.de",
					Secret:        "c6283fd0-77f2-452c-8437-4882cffde8e1",
					NeedsClient:   true,
					NeedsConsumer: true,
					Zone:          *ctypes.ObjectRefFromObject(zoneA),
					Failover: applicationv1.Failover{
						Enabled: true,
					},
				},
			}

			Expect(k8sClient.Create(ctx, application)).To(Succeed())

			// Simulate identity controller marking the primary client as Ready.
			markIdentityClientReady(ctx, "test-my-team--test-application-2--zone-a", testNamespace)

			Eventually(func(g Gomega) {
				By("Checking if the Application is created and all conditions are set")
				err := k8sClient.Get(ctx, client.ObjectKey{
					Name:      "test-application-2",
					Namespace: testNamespace,
				}, application)

				g.Expect(err).NotTo(HaveOccurred())

				expectedClientId := "test-my-team--test-application-2"

				g.Expect(application.Status.ClientId).To(Equal(expectedClientId))
				g.Expect(application.Status.ClientSecret).To(Equal("c6283fd0-77f2-452c-8437-4882cffde8e1"))
				g.Expect(application.Status.TokenUrl).To(Equal("https://failover-identity.example.com/token"))

				g.Expect(application.Status.Clients).To(HaveLen(2))
				g.Expect(application.Status.Consumers).To(WithTransform(func(refs []ctypes.ObjectRef) []string {
					ordered := make([]string, len(refs))
					for i := range refs {
						ordered[i] = refs[i].Namespace + "/" + refs[i].Name
					}
					return ordered
				}, Equal([]string{
					testNamespace + "/" + expectedClientId + "--zone-a--ai",
					testNamespace + "/" + expectedClientId + "--zone-a--default",
					testNamespace + "/" + expectedClientId + "--zone-a--event",
					testNamespace + "/" + expectedClientId + "--zone-b--default",
				})))

				expectedResourceName := expectedClientId + "--zone-a"

				By("Checking if the Identity-Client is created")
				CheckStatusOfClient(ctx, g, expectedClientId, expectedResourceName, testNamespace)

				By("Checking if the Gateway-Consumer is created")
				CheckStatusOfConsumer(ctx, g, expectedClientId, expectedResourceName+"--default", testNamespace)
				CheckStatusOfConsumer(ctx, g, expectedClientId, expectedResourceName+"--ai", testNamespace)
				CheckStatusOfConsumer(ctx, g, expectedClientId, expectedResourceName+"--event", testNamespace)

				expectedResourceName = expectedClientId + "--zone-b"

				By("Checking if the failover Identity-Client is created")
				CheckStatusOfClient(ctx, g, expectedClientId, expectedResourceName, testNamespace)

				By("Checking if the failover Gateway-Consumer is created")
				CheckStatusOfConsumer(ctx, g, expectedClientId, expectedResourceName+"--default", testNamespace)
			}, timeout, interval).Should(Succeed())
		})

		It("provisions the Identity Client for migration while the Zone token URL is pending", func() {
			zoneA.Status.Presets[0].Links.TokenUrl = ""
			Expect(k8sClient.Status().Update(ctx, zoneA)).To(Succeed())

			application = &applicationv1.Application{
				ObjectMeta: metav1.ObjectMeta{
					Name:      "test-application-empty-token-url",
					Namespace: testNamespace,
					Labels: map[string]string{
						config.EnvironmentLabelKey:   testEnvironment,
						config.BuildLabelKey("zone"): zoneA.Name,
					},
				},
				Spec: applicationv1.ApplicationSpec{
					Team:          "test-my-team",
					TeamEmail:     "team@example.com",
					Secret:        "test-secret",
					Zone:          *ctypes.ObjectRefFromObject(zoneA),
					NeedsClient:   true,
					NeedsConsumer: true,
				},
			}
			Expect(k8sClient.Create(ctx, application)).To(Succeed())

			Eventually(func(g Gomega) {
				g.Expect(k8sClient.Get(ctx, client.ObjectKeyFromObject(application), application)).To(Succeed())
				processing := meta.FindStatusCondition(application.Status.Conditions, condition.ConditionTypeProcessing)
				g.Expect(processing).NotTo(BeNil())
				g.Expect(processing.Status).To(Equal(metav1.ConditionFalse))
				g.Expect(processing.Reason).To(Equal(condition.ReasonBlocked))
				g.Expect(condition.IsReady(application)).To(BeFalse())
				g.Expect(application.Status.TokenUrl).To(BeEmpty())
				g.Expect(application.Status.Clients).To(HaveLen(1))
				cl := &identityv1.Client{}
				g.Expect(k8sClient.Get(ctx, application.Status.Clients[0].K8s(), cl)).To(Succeed())
				g.Expect(cl.Spec.Realm.K8s()).To(Equal(zoneA.Status.IdentityRealm.K8s()))
				g.Expect(application.Status.Consumers).To(BeEmpty())
			}, timeout, interval).Should(Succeed())

			zoneA.Status.Presets[0].Links.TokenUrl = "https://identity.example.com/token"
			Expect(k8sClient.Status().Update(ctx, zoneA)).To(Succeed())
			markIdentityClientReady(ctx, application.Status.Clients[0].Name, testNamespace)
			Eventually(func(g Gomega) {
				g.Expect(k8sClient.Get(ctx, client.ObjectKeyFromObject(application), application)).To(Succeed())
				g.Expect(application.Status.TokenUrl).To(Equal(zoneA.Status.Presets[0].Links.TokenUrl))
				g.Expect(condition.IsReady(application)).To(BeTrue())
			}, timeout, interval).Should(Succeed())
		})
	})
})

func CheckStatusOfClient(ctx context.Context, g Gomega, clientId, name, namespace string) {
	idpClient := &identityv1.Client{}
	err := k8sClient.Get(ctx, client.ObjectKey{
		Name:      name,
		Namespace: namespace,
	}, idpClient)
	g.Expect(err).NotTo(HaveOccurred())
	g.Expect(idpClient.Spec.ClientId).To(Equal(clientId))
}

func CheckStatusOfConsumer(ctx context.Context, g Gomega, clientId, name, namespace string) {
	consumer := &gatewayv1.Consumer{}
	err := k8sClient.Get(ctx, client.ObjectKey{
		Name:      name,
		Namespace: namespace,
	}, consumer)
	g.Expect(err).NotTo(HaveOccurred())
	g.Expect(consumer.Spec.Name).To(Equal(clientId))
}

// markIdentityClientReady simulates the identity controller marking a client as Ready.
// It waits for the identity client to exist, then patches its status with Ready=True.
func markIdentityClientReady(ctx context.Context, name, namespace string) {
	Eventually(func() error {
		idpClient := &identityv1.Client{}
		if err := k8sClient.Get(ctx, client.ObjectKey{Name: name, Namespace: namespace}, idpClient); err != nil {
			return err
		}
		idpClient.SetCondition(metav1.Condition{
			Type:               condition.ConditionTypeReady,
			Status:             metav1.ConditionTrue,
			Reason:             "Ready",
			ObservedGeneration: idpClient.GetGeneration(),
		})
		return k8sClient.Status().Update(ctx, idpClient)
	}, timeout, interval).Should(Succeed())
}
