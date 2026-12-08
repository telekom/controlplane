// Copyright 2025 Deutsche Telekom IT GmbH
//
// SPDX-License-Identifier: Apache-2.0

package controller

import (
	"context"

	"github.com/stretchr/testify/mock"
	"k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/utils/ptr"
	"sigs.k8s.io/controller-runtime/pkg/client"

	apiapi "github.com/telekom/controlplane/api/api/v1"
	applicationv1 "github.com/telekom/controlplane/application/api/v1"
	organizationv1 "github.com/telekom/controlplane/organization/api/v1"
	roverv1 "github.com/telekom/controlplane/rover/api/v1"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
)

var _ = Describe("Rover Controller", Ordered, func() {
	const (
		resourceName = "test-resource"
		BasePath     = "/eni/api/v1"
		upstream     = "https://api.example.com"
		organization = "esp"
	)

	ctx := context.Background()
	var team *organizationv1.Team

	typeNamespacedName := client.ObjectKey{
		Name:      resourceName,
		Namespace: teamNamespace,
	}

	BeforeAll(func() {
		By("Creating the environment Namespace")
		createNamespace(testEnvironment)

		By("Creating the Team")
		team = newTeam(teamName, group)
		err := k8sClient.Create(ctx, team)
		Expect(err).NotTo(HaveOccurred())

		// The organization controller is not running in this suite; set the status it would
		// populate, as MapTeamToRovers relies on it to enqueue Rovers on Team changes.
		By("Setting the Team status namespace")
		Eventually(func(g Gomega) {
			current := &organizationv1.Team{}
			g.Expect(k8sClient.Get(ctx, client.ObjectKeyFromObject(team), current)).To(Succeed())
			current.Status.Namespace = teamNamespace
			g.Expect(k8sClient.Status().Update(ctx, current)).To(Succeed())
		}, timeout, interval).Should(Succeed())

		By("Creating the team Namespace")
		createNamespace(teamNamespace)
	})

	AfterEach(func() {
		resource := &roverv1.Rover{}
		err := k8sClient.Get(ctx, typeNamespacedName, resource)
		Expect(err).NotTo(HaveOccurred())

		By("Cleanup the specific resource instance Rover")
		secretManagerMock.EXPECT().DeleteApplication(mock.Anything, testEnvironment, group+"--"+teamName, resourceName).Return(nil).Times(1)

		Expect(k8sClient.Delete(ctx, resource)).To(Succeed())
		Eventually(func(g Gomega) {
			err := k8sClient.Get(ctx, typeNamespacedName, resource)
			g.Expect(errors.IsNotFound(err)).To(BeTrue())
		}, timeout, interval).Should(Succeed())
	})

	AfterAll(func() {
		By("Cleanup the Team")
		Expect(k8sClient.Delete(ctx, team)).To(Succeed())
	})

	Context("Simple rover file with 1 exposure and 1 subscription", func() {
		It("should successfully reconcile the resource", func() {
			spec := roverv1.RoverSpec{
				Zone:         testEnvironment,
				ClientSecret: "topsecret",
				Exposures: []roverv1.Exposure{
					{
						Api: &roverv1.ApiExposure{
							BasePath: BasePath,
							Upstreams: []roverv1.Upstream{
								{
									URL:    upstream,
									Weight: 1,
								},
							},
							Visibility: roverv1.VisibilityWorld,
							Approval: roverv1.Approval{
								Strategy: roverv1.ApprovalStrategyFourEyes,
							},
							Transformation: &roverv1.Transformation{
								Request: roverv1.RequestResponseTransformation{
									Headers: roverv1.HeaderTransformation{
										Remove: []string{"X-Remove-Header"},
									},
								},
							},
						},
					},
				},
				Subscriptions: []roverv1.Subscription{
					{
						Api: &roverv1.ApiSubscription{
							BasePath: BasePath,
						},
					},
				},
			}

			rover := createRover(&spec)

			By("creating the custom resource for the Kind Rover")

			Expect(k8sClient.Create(ctx, rover)).To(Succeed())

			Eventually(func(g Gomega) {
				err := k8sClient.Get(ctx, client.ObjectKey{
					Name:      resourceName,
					Namespace: teamNamespace,
				}, rover)

				g.Expect(err).NotTo(HaveOccurred())
				g.Expect(rover.Status.ApiExposures).To(HaveLen(1))
				g.Expect(rover.Status.ApiSubscriptions).To(HaveLen(1))

				application := &applicationv1.Application{}
				err = k8sClient.Get(ctx, client.ObjectKey{
					Name:      "test-resource",
					Namespace: teamNamespace,
				}, application)
				g.Expect(err).NotTo(HaveOccurred())
				g.Expect(application.Spec.NeedsClient).To(BeTrue())
				g.Expect(application.Spec.NeedsConsumer).To(BeTrue())
				g.Expect(application.Spec.Secret).To(Not(BeEmpty()))
				g.Expect(application.Spec.Team).To(Equal(team.Name))
				g.Expect(application.Spec.TeamEmail).To(Equal(team.Spec.Email))
				g.Expect(application.Spec.Secret).To(Equal("topsecret"))

				apiExposure := &apiapi.ApiExposure{}
				err = k8sClient.Get(ctx, client.ObjectKey{
					Name:      "test-resource--eni-api-v1",
					Namespace: teamNamespace,
				}, apiExposure)

				g.Expect(err).NotTo(HaveOccurred())
				g.Expect(apiExposure.Spec.ApiBasePath).To(Equal("/eni/api/v1"))
				g.Expect(apiExposure.Spec.Transformation.Request.Headers.Remove).To(ContainElement("X-Remove-Header"))

				apiSubscription := &apiapi.ApiSubscription{}
				err = k8sClient.Get(ctx, client.ObjectKey{
					Name:      "test-resource--eni-api-v1",
					Namespace: teamNamespace,
				}, apiSubscription)

				g.Expect(err).NotTo(HaveOccurred())
				g.Expect(apiSubscription.Spec.ApiBasePath).To(Equal("/eni/api/v1"))
			}, timeout, interval).Should(Succeed())

			By("updating subcriptions")
			fetchedRover := &roverv1.Rover{}
			err := k8sClient.Get(ctx, typeNamespacedName, fetchedRover)
			Expect(err).NotTo(HaveOccurred())

			updateSubscriptions := []roverv1.Subscription{
				{
					Api: &roverv1.ApiSubscription{
						BasePath: BasePath,
					},
				},

				{
					Api: &roverv1.ApiSubscription{
						BasePath: "/eni/api/v2",
					},
				},
			}
			updateSpec := roverv1.RoverSpec{
				Zone:         testEnvironment,
				ClientSecret: "topsecret",
				Exposures: []roverv1.Exposure{
					{
						Api: &roverv1.ApiExposure{
							BasePath: BasePath,
							Upstreams: []roverv1.Upstream{
								{
									URL:    upstream,
									Weight: 1,
								},
							},
							Visibility: roverv1.VisibilityWorld,
							Approval: roverv1.Approval{
								Strategy: roverv1.ApprovalStrategyFourEyes,
							},
						},
					},
				},
				Subscriptions: updateSubscriptions,
			}

			// Update rover; retry on conflict, as the controller writes the status concurrently
			Eventually(func(g Gomega) {
				freshRover := &roverv1.Rover{}
				g.Expect(k8sClient.Get(ctx, typeNamespacedName, freshRover)).To(Succeed())
				freshRover.Spec = updateSpec
				g.Expect(k8sClient.Update(ctx, freshRover)).To(Succeed())
			}, timeout, interval).Should(Succeed())

			// fetch updated rover and validate subscriptions
			fetchedUpdatedRover := &roverv1.Rover{}
			Eventually(func(g Gomega) {
				err := k8sClient.Get(ctx, typeNamespacedName, fetchedUpdatedRover)
				g.Expect(err).NotTo(HaveOccurred())
				g.Expect(fetchedUpdatedRover.Spec.Subscriptions).To(Equal(updateSubscriptions))

				apiSubscription := &apiapi.ApiSubscription{}
				err = k8sClient.Get(ctx, client.ObjectKey{
					Name:      "test-resource--eni-api-v2",
					Namespace: teamNamespace,
				}, apiSubscription)

				g.Expect(err).NotTo(HaveOccurred())
				g.Expect(apiSubscription.Spec.ApiBasePath).To(Equal("/eni/api/v2"))
			}, timeout, interval).Should(Succeed())

			By("updating exposures")
			updateExposures := []roverv1.Exposure{
				{
					Api: &roverv1.ApiExposure{
						BasePath: BasePath,
						Upstreams: []roverv1.Upstream{
							{
								URL:    "https://my.new.upstream.de",
								Weight: 1,
							},
						},
						Visibility: roverv1.VisibilityEnterprise,
						Approval: roverv1.Approval{
							Strategy: roverv1.ApprovalStrategySimple,
						},
					},
				},
			}

			updateSpec = roverv1.RoverSpec{
				Zone:          fetchedRover.Spec.Zone,
				ClientSecret:  "topsecret",
				Exposures:     updateExposures,
				Subscriptions: updateSubscriptions,
			}

			// Update rover; retry on conflict, as the controller writes the status concurrently
			Eventually(func(g Gomega) {
				freshRover := &roverv1.Rover{}
				g.Expect(k8sClient.Get(ctx, typeNamespacedName, freshRover)).To(Succeed())
				freshRover.Spec = updateSpec
				g.Expect(k8sClient.Update(ctx, freshRover)).To(Succeed())
			}, timeout, interval).Should(Succeed())

			// fetch updated rover and validate exposures
			fetchedUpdatedRover = &roverv1.Rover{}
			Eventually(func(g Gomega) {
				err := k8sClient.Get(ctx, typeNamespacedName, fetchedUpdatedRover)
				g.Expect(err).NotTo(HaveOccurred())
				g.Expect(fetchedUpdatedRover.Spec.Exposures).To(Equal(updateExposures))

				apiExposure := &apiapi.ApiExposure{}
				err = k8sClient.Get(ctx, client.ObjectKey{
					Name:      "test-resource--eni-api-v1",
					Namespace: teamNamespace,
				}, apiExposure)

				g.Expect(err).NotTo(HaveOccurred())
				g.Expect(apiExposure.Spec.Visibility).To(Equal(apiapi.VisibilityEnterprise))
				g.Expect(apiExposure.Spec.Approval.Strategy).To(Equal(apiapi.ApprovalStrategySimple))
				g.Expect(apiExposure.Spec.Upstreams).To(HaveLen(1))
				g.Expect(apiExposure.Spec.Upstreams[0].Url).To(Equal("https://my.new.upstream.de"))
			}, timeout, interval).Should(Succeed())

			By("deleting exposures and subscriptions")
			Eventually(func(g Gomega) {
				freshRover := &roverv1.Rover{}
				g.Expect(k8sClient.Get(ctx, typeNamespacedName, freshRover)).To(Succeed())
				freshRover.Spec = roverv1.RoverSpec{
					Zone:          testEnvironment,
					ClientSecret:  "topsecret",
					Exposures:     []roverv1.Exposure{},
					Subscriptions: []roverv1.Subscription{},
				}
				g.Expect(k8sClient.Update(ctx, freshRover)).To(Succeed())
			}, timeout, interval).Should(Succeed())

			// fetch updated rover and validate exposures
			fetchedUpdatedRover = &roverv1.Rover{}
			Eventually(func(g Gomega) {
				err := k8sClient.Get(ctx, typeNamespacedName, fetchedUpdatedRover)
				g.Expect(err).NotTo(HaveOccurred())
				g.Expect(fetchedUpdatedRover.Spec.Exposures).To(BeEmpty())
				g.Expect(fetchedUpdatedRover.Spec.Subscriptions).To(BeEmpty())

				application := &applicationv1.Application{}
				err = k8sClient.Get(ctx, client.ObjectKey{
					Name:      "test-resource",
					Namespace: teamNamespace,
				}, application)
				g.Expect(err).NotTo(HaveOccurred())
				g.Expect(application.Spec.NeedsClient).To(BeFalse())
				g.Expect(application.Spec.NeedsConsumer).To(BeFalse())

				apiExposure := &apiapi.ApiExposure{}
				err = k8sClient.Get(ctx, client.ObjectKey{
					Name:      "test-resource--eni-api-v1",
					Namespace: teamNamespace,
				}, apiExposure)
				g.Expect(err).To(HaveOccurred())

				apiSubscription := &apiapi.ApiSubscription{}
				err = k8sClient.Get(ctx, client.ObjectKey{
					Name:      "test-resource--eni-api-v1",
					Namespace: teamNamespace,
				}, apiSubscription)
				g.Expect(err).To(HaveOccurred())
			}, timeout, interval).Should(Succeed())
		})
	})

	Context("Remote Organization subscription", func() {
		It("should successfully handle remote subscription and reconcile the resource", func() {
			spec := roverv1.RoverSpec{
				Zone:         testEnvironment,
				ClientSecret: "topsecret",
				Subscriptions: []roverv1.Subscription{
					{
						Api: &roverv1.ApiSubscription{
							BasePath:     BasePath,
							Organization: organization,
						},
					},
				},
			}

			rover := createRover(&spec)

			By("creating the custom resource for the Kind Rover")

			err := k8sClient.Get(ctx, typeNamespacedName, rover)

			if err != nil && errors.IsNotFound(err) {
				Expect(k8sClient.Create(ctx, rover)).To(Succeed())
			}

			Eventually(func(g Gomega) {
				err := k8sClient.Get(ctx, client.ObjectKey{
					Name:      resourceName,
					Namespace: teamNamespace,
				}, rover)

				g.Expect(err).NotTo(HaveOccurred())
				g.Expect(rover.Status.ApiExposures).To(BeEmpty())
				g.Expect(rover.Status.ApiSubscriptions).To(HaveLen(1))

				apiSubscription := &apiapi.ApiSubscription{}
				err = k8sClient.Get(ctx, client.ObjectKey{
					Name:      "esp--test-resource--eni-api-v1",
					Namespace: teamNamespace,
				}, apiSubscription)

				g.Expect(err).NotTo(HaveOccurred())
				g.Expect(apiSubscription.Spec.ApiBasePath).To(Equal("/eni/api/v1"))
				g.Expect(apiSubscription.Spec.Requestor.Application.Name).To(Equal("test-resource"))
				g.Expect(apiSubscription.Spec.Organization).To(Equal("esp"))
			}, timeout, interval).Should(Succeed())
		})
	})

	Context("Rover with OAuth2 scopes", func() {
		It("should successfully handle scopes and reconcile the resource", func() {
			spec := roverv1.RoverSpec{
				Zone:         testEnvironment,
				ClientSecret: "topsecret",
				Subscriptions: []roverv1.Subscription{
					{
						Api: &roverv1.ApiSubscription{
							BasePath: BasePath,
							Security: &roverv1.SubscriberSecurity{
								M2M: &roverv1.SubscriberMachine2MachineAuthentication{
									Scopes: []string{"tardis:team:read"},
								},
							},
						},
					},
				},
			}

			rover := createRover(&spec)

			By("creating the custom resource for the Kind Rover")

			Expect(k8sClient.Create(ctx, rover)).To(Succeed())

			Eventually(func(g Gomega) {
				err := k8sClient.Get(ctx, client.ObjectKey{
					Name:      resourceName,
					Namespace: teamNamespace,
				}, rover)

				g.Expect(err).NotTo(HaveOccurred())
				g.Expect(rover.Status.ApiSubscriptions).To(HaveLen(1))

				apiSubscription := &apiapi.ApiSubscription{}
				err = k8sClient.Get(ctx, client.ObjectKey{
					Name:      "test-resource--eni-api-v1",
					Namespace: teamNamespace,
				}, apiSubscription)

				g.Expect(err).NotTo(HaveOccurred())
				g.Expect(apiSubscription.Spec.Security.M2M.Scopes[0]).To(Equal("tardis:team:read"))
			}, timeout, interval).Should(Succeed())
		})
	})

	Context("Rover with ExternalIDPs", func() {
		It("should successfully handle scopes and reconcile the resource", func() {
			spec := roverv1.RoverSpec{
				Zone:         testEnvironment,
				ClientSecret: "topsecret",
				Subscriptions: []roverv1.Subscription{
					{
						Api: &roverv1.ApiSubscription{
							BasePath: BasePath,
							Security: &roverv1.SubscriberSecurity{
								M2M: &roverv1.SubscriberMachine2MachineAuthentication{
									Client: &roverv1.OAuth2ClientCredentials{
										ClientId:     "clientID",
										ClientSecret: "******",
										RefreshToken: "refreshToken",
									},
									Scopes:    []string{"eIDP:scope"},
									GrantType: roverv1.GrantTypeRefreshToken,
								},
							},
						},
					},
				},
				Exposures: []roverv1.Exposure{
					{
						Api: &roverv1.ApiExposure{
							BasePath: BasePath,
							Upstreams: []roverv1.Upstream{
								{
									URL:    upstream,
									Weight: 1,
								},
							},
							Visibility: roverv1.VisibilityWorld,
							Approval: roverv1.Approval{
								Strategy: roverv1.ApprovalStrategyFourEyes,
							},
							Security: &roverv1.Security{
								M2M: &roverv1.Machine2MachineAuthentication{
									ExternalIDP: &roverv1.ExternalIdentityProvider{
										TokenEndpoint: "https://idp.example.com/token",
										TokenRequest:  roverv1.TokenRequestClientSecretBasic,
										GrantType:     "client_credentials",
										Basic:         nil,
										Client: &roverv1.OAuth2ClientCredentials{
											ClientId:     "clientID",
											ClientSecret: "******",
											RefreshToken: "refreshToken",
										},
									},
									Scopes: []string{"eIDP:scope"},
								},
							},
						},
					},
				},
			}

			rover := createRover(&spec)

			By("creating the custom resource for the Kind Rover")

			Expect(k8sClient.Create(ctx, rover)).To(Succeed())

			Eventually(func(g Gomega) {
				err := k8sClient.Get(ctx, client.ObjectKey{
					Name:      resourceName,
					Namespace: teamNamespace,
				}, rover)

				g.Expect(err).NotTo(HaveOccurred())
				g.Expect(rover.Status.ApiSubscriptions).To(HaveLen(1))

				apiSubscription := &apiapi.ApiSubscription{}
				err = k8sClient.Get(ctx, client.ObjectKey{
					Name:      "test-resource--eni-api-v1",
					Namespace: teamNamespace,
				}, apiSubscription)

				g.Expect(err).NotTo(HaveOccurred())
				g.Expect(apiSubscription.Spec.Security.M2M.Client.ClientId).To(Equal("clientID"))
				g.Expect(apiSubscription.Spec.Security.M2M.Client.ClientSecret).To(Equal("******"))
				g.Expect(apiSubscription.Spec.Security.M2M.Client.RefreshToken).To(Equal("refreshToken"))
				g.Expect(apiSubscription.Spec.Security.M2M.Scopes[0]).To(Equal("eIDP:scope"))
				g.Expect(apiSubscription.Spec.Security.M2M.GrantType).To(Equal(apiapi.GrantTypeRefreshToken))

				apiExposure := &apiapi.ApiExposure{}
				err = k8sClient.Get(ctx, client.ObjectKey{
					Name:      "test-resource--eni-api-v1",
					Namespace: teamNamespace,
				}, apiExposure)

				g.Expect(err).NotTo(HaveOccurred())
				g.Expect(apiExposure.Spec.Security.M2M.ExternalIDP.Client.ClientId).To(Equal("clientID"))
				g.Expect(apiExposure.Spec.Security.M2M.ExternalIDP.Client.ClientSecret).To(Equal("******"))
				g.Expect(apiExposure.Spec.Security.M2M.ExternalIDP.Client.RefreshToken).To(Equal("refreshToken"))
				g.Expect(apiExposure.Spec.Security.M2M.Scopes[0]).To(Equal("eIDP:scope"))
				g.Expect(apiExposure.Spec.Security.M2M.ExternalIDP.TokenRequest).To(Equal(apiapi.TokenRequestClientSecretBasic))
				g.Expect(apiExposure.Spec.Security.M2M.ExternalIDP.TokenEndpoint).To(Equal("https://idp.example.com/token"))
				g.Expect(apiExposure.Spec.Security.M2M.ExternalIDP.GrantType).To(Equal(apiapi.GrantTypeClientCredentials))
			}, timeout, interval).Should(Succeed())
		})
	})

	Context("Rover with external inbound identity providers", func() {
		It("should map standalone externalInboundIdentityProviders to ApiExposure and ApiSubscription", func() {
			spec := roverv1.RoverSpec{
				Zone:         testEnvironment,
				ClientSecret: "topsecret",
				Subscriptions: []roverv1.Subscription{
					{
						Api: &roverv1.ApiSubscription{
							BasePath: BasePath,
							Security: &roverv1.SubscriberSecurity{
								ExternalInboundIdentityProviders: []roverv1.ExternalInboundIdentityProvider{
									{Name: "partner-a", ClientId: "partner-client-1"},
								},
							},
						},
					},
				},
				Exposures: []roverv1.Exposure{
					{
						Api: &roverv1.ApiExposure{
							BasePath: BasePath,
							Upstreams: []roverv1.Upstream{
								{
									URL:    upstream,
									Weight: 1,
								},
							},
							Visibility: roverv1.VisibilityZone,
							Approval: roverv1.Approval{
								Strategy: roverv1.ApprovalStrategyAuto,
							},
							Security: &roverv1.Security{
								ExternalInboundIdentityProviders: &roverv1.ExposureExternalInboundIdentityProviders{
									Allowed: ptr.To(true),
								},
							},
						},
					},
				},
			}

			rover := createRover(&spec)

			By("creating the custom resource for the Kind Rover")
			Expect(k8sClient.Create(ctx, rover)).To(Succeed())

			Eventually(func(g Gomega) {
				err := k8sClient.Get(ctx, client.ObjectKey{
					Name:      resourceName,
					Namespace: teamNamespace,
				}, rover)
				g.Expect(err).NotTo(HaveOccurred())
				g.Expect(rover.Status.ApiSubscriptions).To(HaveLen(1))
				g.Expect(rover.Status.ApiExposures).To(HaveLen(1))

				apiSubscription := &apiapi.ApiSubscription{}
				err = k8sClient.Get(ctx, client.ObjectKey{
					Name:      "test-resource--eni-api-v1",
					Namespace: teamNamespace,
				}, apiSubscription)
				g.Expect(err).NotTo(HaveOccurred())
				g.Expect(apiSubscription.Spec.Security).To(Equal(&apiapi.SubscriberSecurity{
					ExternalInboundIdentityProviders: []apiapi.ExternalInboundIdentityProvider{
						{Name: "partner-a", ClientId: "partner-client-1"},
					},
				}))

				apiExposure := &apiapi.ApiExposure{}
				err = k8sClient.Get(ctx, client.ObjectKey{
					Name:      "test-resource--eni-api-v1",
					Namespace: teamNamespace,
				}, apiExposure)
				g.Expect(err).NotTo(HaveOccurred())
				g.Expect(apiExposure.Spec.Security).To(Equal(&apiapi.Security{
					ExternalInboundIdentityProviders: &apiapi.ExposureExternalInboundIdentityProviders{
						Allowed: ptr.To(true),
					},
				}))
			}, timeout, interval).Should(Succeed())
		})
	})

	Context("Rover with rate limit configuration", func() {
		It("should successfully map rate limit configuration from rover to api exposure", func() {
			// Create a rover with rate limit configuration
			spec := roverv1.RoverSpec{
				Zone:         testEnvironment,
				ClientSecret: "topsecret",
				Exposures: []roverv1.Exposure{
					{
						Api: &roverv1.ApiExposure{
							BasePath: BasePath,
							Upstreams: []roverv1.Upstream{
								{
									URL:    upstream,
									Weight: 1,
								},
							},
							Visibility: roverv1.VisibilityWorld,
							Approval: roverv1.Approval{
								Strategy: roverv1.ApprovalStrategyAuto,
							},
							Traffic: &roverv1.Traffic{
								Failover: &roverv1.ProviderFailover{
									Zones: []string{testEnvironment},
								},
								RateLimit: &roverv1.RateLimit{
									Provider: &roverv1.RateLimitConfig{
										Limits: &roverv1.Limits{
											Second: 100,
											Minute: 1000,
										},
										Options: roverv1.RateLimitOptions{
											HideClientHeaders: true,
											FaultTolerant:     true,
										},
									},
									Consumers: &roverv1.ConsumerRateLimits{
										Default: &roverv1.ConsumerRateLimitDefaults{
											Limits: roverv1.Limits{
												Second: 10,
												Minute: 100,
												Hour:   1000,
											},
										},
										Overrides: []roverv1.ConsumerRateLimitOverrides{
											{
												Consumer: "premium-client",
												Limits: roverv1.Limits{
													Second: 50,
													Hour:   5000,
												},
											},
										},
									},
								},
							},
						},
					},
				},
			}

			rover := createRover(&spec)

			By("creating the custom resource with rate limit configuration")
			Expect(k8sClient.Create(ctx, rover)).To(Succeed())

			Eventually(func(g Gomega) {
				err := k8sClient.Get(ctx, client.ObjectKey{
					Name:      resourceName,
					Namespace: teamNamespace,
				}, rover)

				g.Expect(err).NotTo(HaveOccurred())
				g.Expect(rover.Status.ApiExposures).To(HaveLen(1))

				apiExposure := &apiapi.ApiExposure{}
				err = k8sClient.Get(ctx, client.ObjectKey{
					Name:      "test-resource--eni-api-v1",
					Namespace: teamNamespace,
				}, apiExposure)

				g.Expect(err).NotTo(HaveOccurred())

				// Verify failover configuration
				g.Expect(apiExposure.Spec.Traffic.Failover).NotTo(BeNil())
				g.Expect(apiExposure.Spec.Traffic.Failover.Zones).To(HaveLen(1))
				g.Expect(apiExposure.Spec.Traffic.Failover.Zones[0].Name).To(Equal(testEnvironment))

				// Verify provider rate limit configuration
				g.Expect(apiExposure.Spec.Traffic.RateLimit).NotTo(BeNil())
				g.Expect(apiExposure.Spec.Traffic.RateLimit.Provider.Limits.Second).To(Equal(100))
				g.Expect(apiExposure.Spec.Traffic.RateLimit.Provider.Limits.Minute).To(Equal(1000))
				g.Expect(apiExposure.Spec.Traffic.RateLimit.Provider.Options.HideClientHeaders).To(BeTrue())
				g.Expect(apiExposure.Spec.Traffic.RateLimit.Provider.Options.FaultTolerant).To(BeTrue())

				// Verify overrides
				overrides := apiExposure.Spec.Traffic.RateLimit.SubscriberRateLimit.Overrides
				g.Expect(overrides).NotTo(BeNil())
				g.Expect(overrides[0].Subscriber).To(Equal("premium-client"))
				g.Expect(overrides[0].Limits.Second).To(Equal(50))
				g.Expect(overrides[0].Limits.Hour).To(Equal(5000))

				// Verify helper methods
				g.Expect(apiExposure.HasFailover()).To(BeTrue())
				g.Expect(apiExposure.HasRateLimit()).To(BeTrue())
				g.Expect(apiExposure.Spec.Traffic.HasSubscriberRateLimit()).To(BeTrue())
			}, timeout, interval).Should(Succeed())
		})

		It("should handle null traffic configuration gracefully", func() {
			// Create a rover without traffic configuration
			spec := roverv1.RoverSpec{
				Zone:         testEnvironment,
				ClientSecret: "topsecret",
				Exposures: []roverv1.Exposure{
					{
						Api: &roverv1.ApiExposure{
							BasePath: BasePath,
							Upstreams: []roverv1.Upstream{
								{
									URL:    upstream,
									Weight: 1,
								},
							},
							Visibility: roverv1.VisibilityWorld,
							Approval: roverv1.Approval{
								Strategy: roverv1.ApprovalStrategyAuto,
							},
							// Traffic is nil
						},
					},
				},
			}

			rover := createRover(&spec)

			By("creating the custom resource without traffic configuration")
			Expect(k8sClient.Create(ctx, rover)).To(Succeed())

			Eventually(func(g Gomega) {
				err := k8sClient.Get(ctx, client.ObjectKey{
					Name:      resourceName,
					Namespace: teamNamespace,
				}, rover)

				g.Expect(err).NotTo(HaveOccurred())
				g.Expect(rover.Status.ApiExposures).To(HaveLen(1))

				apiExposure := &apiapi.ApiExposure{}
				err = k8sClient.Get(ctx, client.ObjectKey{
					Name:      "test-resource--eni-api-v1",
					Namespace: teamNamespace,
				}, apiExposure)

				g.Expect(err).NotTo(HaveOccurred())

				// Verify traffic configuration is empty but valid
				g.Expect(apiExposure.Spec.Traffic.Failover).To(BeNil())
				g.Expect(apiExposure.Spec.Traffic.RateLimit).To(BeNil())
				g.Expect(apiExposure.Spec.Traffic.HasSubscriberRateLimit()).To(BeFalse())

				// Verify helper methods
				g.Expect(apiExposure.HasFailover()).To(BeFalse())
				g.Expect(apiExposure.HasRateLimit()).To(BeFalse())
			}, timeout, interval).Should(Succeed())
		})
	})

	Context("Team email update propagation", func() {
		It("should update Application TeamEmail when Team.Spec.Email changes", func() {
			spec := roverv1.RoverSpec{
				Zone:         testEnvironment,
				ClientSecret: "topsecret",
			}

			rover := createRover(&spec)

			By("creating the Rover")
			Expect(k8sClient.Create(ctx, rover)).To(Succeed())

			By("verifying initial TeamEmail in Application")
			Eventually(func(g Gomega) {
				application := &applicationv1.Application{}
				err := k8sClient.Get(ctx, client.ObjectKey{
					Name:      resourceName,
					Namespace: teamNamespace,
				}, application)
				g.Expect(err).NotTo(HaveOccurred())
				g.Expect(application.Spec.TeamEmail).To(Equal(team.Spec.Email))
			}, timeout, interval).Should(Succeed())

			By("updating Team.Spec.Email")
			fetchedTeam := &organizationv1.Team{}
			Expect(k8sClient.Get(ctx, client.ObjectKey{
				Name:      team.Name,
				Namespace: team.Namespace,
			}, fetchedTeam)).To(Succeed())

			originalEmail := fetchedTeam.Spec.Email
			DeferCleanup(func() {
				restore := &organizationv1.Team{}
				err := k8sClient.Get(ctx, client.ObjectKey{Name: team.Name, Namespace: team.Namespace}, restore)
				if errors.IsNotFound(err) {
					// AfterAll already removed the Team (the Ordered container ends early on failure).
					return
				}
				Expect(err).NotTo(HaveOccurred())
				restore.Spec.Email = originalEmail
				Expect(k8sClient.Update(ctx, restore)).To(Succeed())
			})

			fetchedTeam.Spec.Email = "updated-team@mail.de"
			Expect(k8sClient.Update(ctx, fetchedTeam)).To(Succeed())

			By("verifying Application TeamEmail is updated")
			Eventually(func(g Gomega) {
				application := &applicationv1.Application{}
				err := k8sClient.Get(ctx, client.ObjectKey{
					Name:      resourceName,
					Namespace: teamNamespace,
				}, application)
				g.Expect(err).NotTo(HaveOccurred())
				g.Expect(application.Spec.TeamEmail).To(Equal("updated-team@mail.de"))
			}, timeout, interval).Should(Succeed())
		})
	})

	Context("Application secret across a needsClient flip", func() {
		It("preserves the existing Application secret when needsClient flips (AC-5)", func() {
			rover := createRover(&roverv1.RoverSpec{Zone: testEnvironment, ClientSecret: "topsecret"})
			Expect(k8sClient.Create(ctx, rover)).To(Succeed())

			appKey := client.ObjectKey{Name: resourceName, Namespace: teamNamespace}
			Eventually(func(g Gomega) {
				application := &applicationv1.Application{}
				g.Expect(k8sClient.Get(ctx, appKey, application)).To(Succeed())
				g.Expect(application.Spec.NeedsClient).To(BeFalse())
				g.Expect(application.Spec.Secret).To(Equal("topsecret"))
			}, timeout, interval).Should(Succeed())

			By("changing the Rover so that it needs a client and a different bootstrap secret")
			// Retry on conflict, as the controller writes the status concurrently
			Eventually(func(g Gomega) {
				fetched := &roverv1.Rover{}
				g.Expect(k8sClient.Get(ctx, typeNamespacedName, fetched)).To(Succeed())
				fetched.Spec.ClientSecret = "other"
				fetched.Spec.Subscriptions = []roverv1.Subscription{{Api: &roverv1.ApiSubscription{BasePath: BasePath}}}
				g.Expect(k8sClient.Update(ctx, fetched)).To(Succeed())
			}, timeout, interval).Should(Succeed())

			Eventually(func(g Gomega) {
				application := &applicationv1.Application{}
				g.Expect(k8sClient.Get(ctx, appKey, application)).To(Succeed())
				g.Expect(application.Spec.NeedsClient).To(BeTrue())
				g.Expect(application.Spec.Secret).To(Equal("topsecret"))
			}, timeout, interval).Should(Succeed())
		})
	})

	Context("Rover with ExternalIds", func() {
		It("propagates ExternalIds verbatim to the derived Application", func() {
			spec := roverv1.RoverSpec{
				Zone:         testEnvironment,
				ClientSecret: "topsecret",
				ExternalIds: []roverv1.ExternalId{
					{Scheme: "psi", Id: "PSI-103596"},
					{Scheme: "icto", Id: "icto-12345"},
				},
			}

			rover := createRover(&spec)
			Expect(k8sClient.Create(ctx, rover)).To(Succeed())

			Eventually(func(g Gomega) {
				application := &applicationv1.Application{}
				err := k8sClient.Get(ctx, client.ObjectKey{
					Name:      resourceName,
					Namespace: teamNamespace,
				}, application)
				g.Expect(err).NotTo(HaveOccurred())
				g.Expect(application.Spec.ExternalIds).To(ConsistOf(
					applicationv1.ExternalId{Scheme: "psi", Id: "PSI-103596"},
					applicationv1.ExternalId{Scheme: "icto", Id: "icto-12345"},
				))
			}, timeout, interval).Should(Succeed())

			By("updating the Rover's ExternalIds")
			// Retry on conflict, as the controller writes the status concurrently
			Eventually(func(g Gomega) {
				fetched := &roverv1.Rover{}
				g.Expect(k8sClient.Get(ctx, typeNamespacedName, fetched)).To(Succeed())
				fetched.Spec.ExternalIds = []roverv1.ExternalId{
					{Scheme: "psi", Id: "PSI-999999"},
				}
				g.Expect(k8sClient.Update(ctx, fetched)).To(Succeed())
			}, timeout, interval).Should(Succeed())

			Eventually(func(g Gomega) {
				application := &applicationv1.Application{}
				err := k8sClient.Get(ctx, client.ObjectKey{
					Name:      resourceName,
					Namespace: teamNamespace,
				}, application)
				g.Expect(err).NotTo(HaveOccurred())
				g.Expect(application.Spec.ExternalIds).To(ConsistOf(
					applicationv1.ExternalId{Scheme: "psi", Id: "PSI-999999"},
				))
			}, timeout, interval).Should(Succeed())
		})
	})
})
