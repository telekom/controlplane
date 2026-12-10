// Copyright 2025 Deutsche Telekom IT GmbH
//
// SPDX-License-Identifier: Apache-2.0

package route_test

import (
	"context"
	"errors"
	"fmt"

	"github.com/stretchr/testify/mock"
	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	pkgtypes "k8s.io/apimachinery/pkg/types"
	"k8s.io/client-go/tools/record"
	pkgclient "sigs.k8s.io/controller-runtime/pkg/client"

	"github.com/telekom/controlplane/common/pkg/changeset"
	cc "github.com/telekom/controlplane/common/pkg/client"
	fakeclient "github.com/telekom/controlplane/common/pkg/client/fake"
	"github.com/telekom/controlplane/common/pkg/condition"
	"github.com/telekom/controlplane/common/pkg/controller"
	"github.com/telekom/controlplane/common/pkg/errors/ctrlerrors"
	"github.com/telekom/controlplane/common/pkg/types"
	gatewayv1 "github.com/telekom/controlplane/gateway/api/v1"
	"github.com/telekom/controlplane/gateway/internal/features"
	featmock "github.com/telekom/controlplane/gateway/internal/features/mock"
	routehandler "github.com/telekom/controlplane/gateway/internal/handler/route"
	kongclient "github.com/telekom/controlplane/gateway/pkg/kong/client"
	clientmock "github.com/telekom/controlplane/gateway/pkg/kong/client/mock"
	"github.com/telekom/controlplane/gateway/pkg/kongutil"
	secrets "github.com/telekom/controlplane/secret-manager/api"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
)

var _ = Describe("RouteHandler", func() {
	var (
		ctx         context.Context
		handler     *routehandler.RouteHandler
		mockClient  *fakeclient.MockJanitorClient
		mockKC      *clientmock.MockKongClient
		mockBuilder *featmock.MockFeaturesBuilder
		route       *gatewayv1.Route
		releases    int
	)
	releaseLease := func() { releases++ }

	BeforeEach(func() {
		releases = 0
		handler = &routehandler.RouteHandler{}
		mockClient = fakeclient.NewMockJanitorClient(GinkgoT())
		mockKC = clientmock.NewMockKongClient(GinkgoT())
		mockBuilder = featmock.NewMockFeaturesBuilder(GinkgoT())

		ctx = cc.WithClient(context.Background(), mockClient)

		route = &gatewayv1.Route{
			ObjectMeta: metav1.ObjectMeta{
				Name:      "test-route",
				Namespace: "test-ns",
			},
			Spec: gatewayv1.RouteSpec{
				GatewayRef: types.ObjectRef{
					Name:      "test-gateway",
					Namespace: "test-ns",
				},
				Type:      gatewayv1.RouteTypePrimary,
				Hostnames: []string{"example.com"},
				Paths:     []string{"/api"},
			},
		}

		// Override secrets.Get to be a no-op (return the value as-is)
		originalSecretsGet := secrets.Get
		DeferCleanup(func() { secrets.Get = originalSecretsGet })
		secrets.Get = func(_ context.Context, ref string) (string, error) {
			return ref, nil
		}
	})

	// setupGatewayMocks configures the mock client Get to return a ready gateway
	// and overrides kongutil.GetClientFor and features.NewFeatureBuilder.
	setupFeatureBuilderOverrides := func() {
		originalGetClientFor := kongutil.GetClientFor
		DeferCleanup(func() { kongutil.GetClientFor = originalGetClientFor })
		kongutil.GetClientFor = func(_ context.Context, _ *kongutil.ClientFactory, _ *gatewayv1.Gateway) (kongclient.KongClient, func(), error) {
			return mockKC, releaseLease, nil
		}

		originalNewFeatureBuilder := features.NewFeatureBuilder
		DeferCleanup(func() { features.NewFeatureBuilder = originalNewFeatureBuilder })
		features.NewFeatureBuilder = func(_ kongclient.KongClient, _ *gatewayv1.Route, _ *gatewayv1.Consumer, _ *gatewayv1.Gateway) features.FeaturesBuilder {
			return mockBuilder
		}
	}

	gatewayPrefix := ""

	setupReadyGatewayGet := func() {
		mockClient.EXPECT().Get(mock.Anything, mock.Anything, mock.Anything).
			Run(func(_ context.Context, _ pkgtypes.NamespacedName, obj pkgclient.Object, _ ...pkgclient.GetOption) {
				gw := obj.(*gatewayv1.Gateway)
				gw.Spec.NamePrefix = gatewayPrefix
				gw.Name = "test-gateway"
				gw.Namespace = "test-ns"
				gw.Spec.Admin = gatewayv1.AdminConfig{
					Url:          "http://kong:8001",
					ClientId:     "client-id",
					ClientSecret: "client-secret",
					IssuerUrl:    "http://idp/realms/test",
				}
				gw.Spec.Redis = &gatewayv1.RedisConfig{
					Host:     "redis",
					Port:     6379,
					Password: "redis-pass",
				}
				meta.SetStatusCondition(&gw.Status.Conditions, metav1.Condition{
					Type:   condition.ConditionTypeReady,
					Status: metav1.ConditionTrue,
					Reason: "Ready",
				})
			}).Return(nil)
	}

	setupNotReadyGatewayGet := func() {
		mockClient.EXPECT().Get(mock.Anything, mock.Anything, mock.Anything).
			Run(func(_ context.Context, _ pkgtypes.NamespacedName, obj pkgclient.Object, _ ...pkgclient.GetOption) {
				gw := obj.(*gatewayv1.Gateway)
				gw.Name = "test-gateway"
				gw.Namespace = "test-ns"
			}).Return(nil)
	}

	Describe("name prefix from the Gateway", func() {
		BeforeEach(func() {
			DeferCleanup(func() { gatewayPrefix = "" })
		})

		DescribeTable("sets the prefix before the Kong client is called",
			func(prefix, kongName string) {
				gatewayPrefix = prefix
				setupReadyGatewayGet()
				setupFeatureBuilderOverrides()
				mockBuilder.EXPECT().EnableFeature(mock.Anything).Maybe()
				mockClient.EXPECT().List(mock.Anything, mock.Anything, mock.Anything).Return(nil)
				mockBuilder.EXPECT().GetAllowedConsumers().Return([]*gatewayv1.ConsumeRoute{})
				mockBuilder.EXPECT().Build(mock.Anything).Run(func(_ context.Context) {
					Expect(route.GetNamePrefix()).To(Equal(prefix))
					Expect(route.GetFullName()).To(Equal(kongName))
				}).Return(nil)

				Expect(handler.CreateOrUpdate(ctx, route)).To(Succeed())
				Expect(releases).To(Equal(1))
			},
			Entry("Gateway with prefix", "bond", "bond--test-route"),
			Entry("Gateway without prefix", "", "test-route"),
		)

		It("blocks a route built with a prefix on a gateway without one", func() {
			route.SetProperty("namePrefix", "bond")
			setupReadyGatewayGet()

			err := handler.CreateOrUpdate(ctx, route)
			var ctrlErr *ctrlerrors.CtrlError
			Expect(errors.As(err, &ctrlErr)).To(BeTrue())
			Expect(ctrlErr.IsBlocked()).To(BeTrue())
			Expect(err.Error()).To(ContainSubstring(`name prefix "bond"`))
		})

		DescribeTable("sets the prefix before a delete",
			func(prefix, recorded, kongName string) {
				gatewayPrefix = prefix
				if recorded != "" {
					route.SetProperty("namePrefix", recorded)
				}
				setupReadyGatewayGet()
				originalGetClientFor := kongutil.GetClientFor
				DeferCleanup(func() { kongutil.GetClientFor = originalGetClientFor })
				kongutil.GetClientFor = func(_ context.Context, _ *kongutil.ClientFactory, _ *gatewayv1.Gateway) (kongclient.KongClient, func(), error) {
					return mockKC, func() { releases++ }, nil
				}
				mockKC.EXPECT().DeleteRoute(mock.Anything, route).
					Run(func(_ context.Context, r kongclient.CustomRoute) {
						Expect(r.(kongclient.RealmRoute).GetFullName()).To(Equal(kongName))
					}).Return(nil)

				Expect(handler.Delete(ctx, route)).To(Succeed())
				Expect(releases).To(Equal(1))
			},
			Entry("Gateway with prefix", "bond", "", "bond--test-route"),
			Entry("Gateway without prefix", "", "", "test-route"),
			Entry("Gateway prefix wins over the recorded one", "cit2", "bond", "cit2--test-route"),
			Entry("recorded prefix on a Gateway without prefix", "", "bond", "bond--test-route"),
		)
	})

	Describe("Migration Mode", func() {
		var (
			guard    *changeset.Gate
			builds   int
			buildErr error
		)

		BeforeEach(func() {
			var err error
			guard, err = changeset.New(changeset.Options{Operator: "gateway", Mode: changeset.ModeOn, Kinds: kongclient.EntityKinds}, changeset.Config{})
			Expect(err).NotTo(HaveOccurred())
			kongutil.SetGate(guard)
			DeferCleanup(func() { kongutil.SetGate(nil) })
			builds = 0
			buildErr = nil
			setupReadyGatewayGet()
		})

		// changePaths writes the route paths through the guard, as the Kong client does.
		changePaths := func(ctx context.Context) error {
			_, err := guard.CheckWrite(ctx, changeset.Ref{Kind: "route", Name: "test-route"},
				map[string]any{"paths": []any{"/new"}}, map[string]any{"paths": []any{"/old"}}, true)
			return err
		}

		Describe("CreateOrUpdate", func() {
			BeforeEach(func() {
				setupFeatureBuilderOverrides()
				mockBuilder.EXPECT().EnableFeature(mock.Anything).Maybe()
				mockBuilder.EXPECT().AddAllowedConsumers(mock.Anything).Maybe()
				mockBuilder.EXPECT().AddRouteListeners(mock.Anything).Maybe()
				mockBuilder.EXPECT().GetAllowedConsumers().Return([]*gatewayv1.ConsumeRoute{}).Maybe()
				mockClient.EXPECT().List(mock.Anything, mock.Anything, mock.Anything).Return(nil)
				mockBuilder.EXPECT().Build(mock.Anything).RunAndReturn(func(ctx context.Context) error {
					builds++
					if buildErr != nil {
						return buildErr
					}
					return changePaths(ctx)
				})
			})

			It("plans the bundle, blocks it and shows it in the status", func() {
				err := handler.CreateOrUpdate(ctx, route)

				Expect(errors.As(err, new(changeset.MigrationBlockedError))).To(BeTrue())
				Expect(builds).To(Equal(1), "only the plan runs")
				Expect(route.Status.Migration).NotTo(BeNil())
				Expect(route.Status.Migration.Changes).To(ConsistOf(HaveField("Diffs", ConsistOf(
					types.Diff{Path: "$.paths[0]", Desired: `"/new"`, Current: `"/old"`},
				))))
				Expect(err.Error()).To(ContainSubstring(route.Status.Migration.Hash))

				// The controller handles the returned error as follows.
				recorder := record.NewFakeRecorder(10)
				controller.EnsureNotReadyOnError(ctx, nil, route, err)
				result, err := controller.HandleError(ctx, err, route, recorder)
				Expect(err).NotTo(HaveOccurred())
				Expect(result.RequeueAfter).To(BeNumerically(">", 0), "a blocked route is checked again")
				ready := meta.FindStatusCondition(route.GetConditions(), condition.ConditionTypeReady)
				Expect(ready.Status).To(Equal(metav1.ConditionTrue))
				Expect(ready.Reason).To(Equal(condition.ReasonMigrationBlocked))
				Expect(ready.Message).To(ContainSubstring(route.Status.Migration.Hash))
				processing := meta.FindStatusCondition(route.GetConditions(), condition.ConditionTypeProcessing)
				Expect(processing.Status).To(Equal(metav1.ConditionFalse))
				Expect(processing.Reason).To(Equal(condition.ReasonBlocked))
				Expect(recorder.Events).To(Receive(ContainSubstring("Warning Blocked")))
			})

			It("applies an approved bundle and removes the status", func() {
				Expect(handler.CreateOrUpdate(ctx, route)).To(HaveOccurred())
				route.Annotations = map[string]string{changeset.ApprovalAnnotation: route.Status.Migration.Hash}

				Expect(handler.CreateOrUpdate(ctx, route)).To(Succeed())
				Expect(builds).To(Equal(3), "plan, plan and apply")
				Expect(route.Status.Migration).To(BeNil())
				Expect(meta.FindStatusCondition(route.GetConditions(), condition.ConditionTypeReady).Reason).To(Equal("RouteProcessed"))
				Expect(route.Status.LastAppliedChanges).To(SatisfyAll(
					HaveField("Decision", "approved"),
					HaveField("Changes", ConsistOf(HaveField("Kind", "route"))),
				))
			})

			It("reports a planning error after an earlier migration block as not ready", func() {
				err := handler.CreateOrUpdate(ctx, route)
				controller.EnsureNotReadyOnError(ctx, nil, route, err)
				Expect(meta.FindStatusCondition(route.GetConditions(), condition.ConditionTypeReady).Reason).To(Equal(condition.ReasonMigrationBlocked))
				buildErr = fmt.Errorf("Kong unavailable")

				err = handler.CreateOrUpdate(ctx, route)
				Expect(err).To(MatchError(ContainSubstring("Kong unavailable")))
				Expect(errors.As(err, new(changeset.MigrationBlockedError))).To(BeFalse())
				Expect(route.Status.Migration).To(BeNil())
				controller.EnsureNotReadyOnError(ctx, nil, route, err)
				ready := meta.FindStatusCondition(route.GetConditions(), condition.ConditionTypeReady)
				Expect(ready.Status).To(Equal(metav1.ConditionFalse))
				Expect(ready.Reason).To(Equal(condition.ReasonError))
			})
		})

		Describe("Delete", func() {
			BeforeEach(func() {
				originalGetClientFor := kongutil.GetClientFor
				DeferCleanup(func() { kongutil.GetClientFor = originalGetClientFor })
				kongutil.GetClientFor = func(_ context.Context, _ *kongutil.ClientFactory, _ *gatewayv1.Gateway) (kongclient.KongClient, func(), error) {
					return mockKC, func() { releases++ }, nil
				}
				mockKC.EXPECT().DeleteRoute(mock.Anything, mock.Anything).RunAndReturn(func(ctx context.Context, _ kongclient.CustomRoute) error {
					builds++
					_, err := guard.CheckDelete(ctx, changeset.Ref{Kind: "route", Name: "test-route"}, nil)
					return err
				})
			})

			It("blocks an unapproved deletion and deletes once it is approved", func() {
				Expect(handler.Delete(ctx, route)).To(HaveOccurred())
				Expect(builds).To(Equal(1))
				Expect(route.Status.Migration.Changes).To(ConsistOf(HaveField("Operation", "delete")))

				route.Annotations = map[string]string{changeset.ApprovalAnnotation: route.Status.Migration.Hash}
				Expect(handler.Delete(ctx, route)).To(Succeed())
				Expect(builds).To(Equal(3))
				Expect(route.Status.Migration).To(BeNil())
			})
		})
	})

	Describe("CreateOrUpdate()", func() {
		Context("happy path", func() {
			It("builds route with features and sets Ready condition", func() {
				setupReadyGatewayGet()
				setupFeatureBuilderOverrides()

				// Mock builder expectations
				mockBuilder.EXPECT().EnableFeature(mock.Anything).Maybe()
				mockBuilder.EXPECT().AddAllowedConsumers(mock.Anything).Maybe()
				mockBuilder.EXPECT().AddRouteListeners(mock.Anything).Maybe()
				mockBuilder.EXPECT().Build(mock.Anything).Run(func(_ context.Context) {
					Expect(releases).To(BeZero(), "lease must be held while building")
				}).Return(nil)
				mockBuilder.EXPECT().GetAllowedConsumers().Return([]*gatewayv1.ConsumeRoute{})

				// Mock List to return empty consumers, then empty route listeners
				mockClient.EXPECT().List(mock.Anything, mock.Anything, mock.Anything).
					Run(func(_ context.Context, list pkgclient.ObjectList, _ ...pkgclient.ListOption) {
						switch l := list.(type) {
						case *gatewayv1.ConsumeRouteList:
							l.Items = []gatewayv1.ConsumeRoute{}
						case *gatewayv1.RouteListenerList:
							l.Items = []gatewayv1.RouteListener{}
						}
					}).Return(nil)

				err := handler.CreateOrUpdate(ctx, route)
				Expect(err).NotTo(HaveOccurred())
				Expect(releases).To(Equal(1), "lease must be released")

				Expect(meta.IsStatusConditionTrue(route.GetConditions(), condition.ConditionTypeReady)).To(BeTrue())
				Expect(meta.IsStatusConditionFalse(route.GetConditions(), condition.ConditionTypeProcessing)).To(BeTrue())
			})

			It("populates Status.Consumers with sorted direct consumer names", func() {
				setupReadyGatewayGet()
				setupFeatureBuilderOverrides()

				mockBuilder.EXPECT().EnableFeature(mock.Anything).Maybe()
				mockBuilder.EXPECT().AddRouteListeners(mock.Anything).Maybe()
				mockBuilder.EXPECT().Build(mock.Anything).Return(nil)

				// Return consumers from List
				consumer1 := gatewayv1.ConsumeRoute{
					ObjectMeta: metav1.ObjectMeta{Name: "cr-bravo", Namespace: "test-ns"},
					Spec: gatewayv1.ConsumeRouteSpec{
						Route:        types.ObjectRef{Name: "test-route", Namespace: "test-ns"},
						ConsumerName: "bravo-consumer",
					},
				}
				consumer2 := gatewayv1.ConsumeRoute{
					ObjectMeta: metav1.ObjectMeta{Name: "cr-alpha", Namespace: "test-ns"},
					Spec: gatewayv1.ConsumeRouteSpec{
						Route:        types.ObjectRef{Name: "test-route", Namespace: "test-ns"},
						ConsumerName: "alpha-consumer",
					},
				}

				mockClient.EXPECT().List(mock.Anything, mock.Anything, mock.Anything).
					Run(func(_ context.Context, list pkgclient.ObjectList, _ ...pkgclient.ListOption) {
						switch l := list.(type) {
						case *gatewayv1.ConsumeRouteList:
							l.Items = []gatewayv1.ConsumeRoute{consumer1, consumer2}
						case *gatewayv1.RouteListenerList:
							l.Items = []gatewayv1.RouteListener{}
						}
					}).Return(nil)

				mockBuilder.EXPECT().AddAllowedConsumers(mock.Anything).Maybe()

				// The builder returns the allowed consumers (sorted by name in handler)
				mockBuilder.EXPECT().GetAllowedConsumers().Return([]*gatewayv1.ConsumeRoute{
					&consumer2, // cr-alpha
					&consumer1, // cr-bravo
				})

				err := handler.CreateOrUpdate(ctx, route)
				Expect(err).NotTo(HaveOccurred())

				// Consumers should be sorted alphabetically by ConsumeRoute name
				Expect(route.Status.Consumers).To(Equal([]string{"alpha-consumer", "bravo-consumer"}))
			})
		})

		Context("passthrough route", func() {
			It("skips consumer listing and route listener listing and still calls builder.Build", func() {
				route.Spec.PassThrough = true

				setupReadyGatewayGet()
				setupFeatureBuilderOverrides()

				mockBuilder.EXPECT().EnableFeature(mock.Anything).Maybe()
				mockBuilder.EXPECT().Build(mock.Anything).Return(nil)
				mockBuilder.EXPECT().GetAllowedConsumers().Return([]*gatewayv1.ConsumeRoute{})

				// No List calls expected: both consumer listing and RouteListener listing
				// are inside the !PassThrough block.

				err := handler.CreateOrUpdate(ctx, route)
				Expect(err).NotTo(HaveOccurred())

				Expect(meta.IsStatusConditionTrue(route.GetConditions(), condition.ConditionTypeReady)).To(BeTrue())
			})
		})

		Context("failover route", func() {
			It("does not list RouteListeners for the feature builder", func() {
				route.Spec.Traffic.Failover = &gatewayv1.Failover{
					TargetZoneName: "other-zone",
					Targets: []gatewayv1.FailoverTarget{
						{ZoneName: "other-zone", Upstream: gatewayv1.Upstream{
							Scheme: "https", Hostname: "failover.example.com", Port: 443, Path: "/api",
						}},
					},
				}

				setupReadyGatewayGet()
				setupFeatureBuilderOverrides()

				mockBuilder.EXPECT().EnableFeature(mock.Anything).Maybe()
				mockBuilder.EXPECT().AddAllowedConsumers(mock.Anything).Maybe()
				mockBuilder.EXPECT().Build(mock.Anything).Return(nil)
				mockBuilder.EXPECT().GetAllowedConsumers().Return([]*gatewayv1.ConsumeRoute{})

				// Only ConsumeRouteList should be listed — no RouteListenerList.
				mockClient.EXPECT().List(mock.Anything, mock.Anything, mock.Anything).
					Run(func(_ context.Context, list pkgclient.ObjectList, _ ...pkgclient.ListOption) {
						switch l := list.(type) {
						case *gatewayv1.ConsumeRouteList:
							l.Items = []gatewayv1.ConsumeRoute{}
						default:
							Fail("unexpected List call for failover route — RouteListenerList should be skipped")
						}
					}).Return(nil)

				err := handler.CreateOrUpdate(ctx, route)
				Expect(err).NotTo(HaveOccurred())

				Expect(meta.IsStatusConditionTrue(route.GetConditions(), condition.ConditionTypeReady)).To(BeTrue())
			})
		})

		Context("error handling", func() {
			It("returns error when NewFeatureBuilder fails (gateway not ready)", func() {
				setupNotReadyGatewayGet()

				// Don't override features.NewFeatureBuilder - let the real one run with the not-ready gateway
				originalGetClientFor := kongutil.GetClientFor
				DeferCleanup(func() { kongutil.GetClientFor = originalGetClientFor })
				kongutil.GetClientFor = func(_ context.Context, _ *kongutil.ClientFactory, _ *gatewayv1.Gateway) (kongclient.KongClient, func(), error) {
					return mockKC, releaseLease, nil
				}

				err := handler.CreateOrUpdate(ctx, route)
				Expect(err).To(HaveOccurred())
				Expect(err.Error()).To(ContainSubstring("failed to create feature builder"))
			})

			It("returns error when List fails", func() {
				setupReadyGatewayGet()
				setupFeatureBuilderOverrides()

				mockBuilder.EXPECT().EnableFeature(mock.Anything).Maybe()

				mockClient.EXPECT().List(mock.Anything, mock.Anything, mock.Anything).
					Return(fmt.Errorf("list error"))

				err := handler.CreateOrUpdate(ctx, route)
				Expect(err).To(HaveOccurred())
				Expect(err.Error()).To(ContainSubstring("failed to list route consumers"))
			})

			It("returns error when builder.Build fails", func() {
				setupReadyGatewayGet()
				setupFeatureBuilderOverrides()

				mockBuilder.EXPECT().EnableFeature(mock.Anything).Maybe()
				mockBuilder.EXPECT().AddAllowedConsumers(mock.Anything).Maybe()
				mockBuilder.EXPECT().AddRouteListeners(mock.Anything).Maybe()
				mockBuilder.EXPECT().Build(mock.Anything).Return(fmt.Errorf("build failed"))
				mockBuilder.EXPECT().GetAllowedConsumers().Return([]*gatewayv1.ConsumeRoute{}).Maybe()

				mockClient.EXPECT().List(mock.Anything, mock.Anything, mock.Anything).
					Run(func(_ context.Context, list pkgclient.ObjectList, _ ...pkgclient.ListOption) {
						switch l := list.(type) {
						case *gatewayv1.ConsumeRouteList:
							l.Items = []gatewayv1.ConsumeRoute{}
						case *gatewayv1.RouteListenerList:
							l.Items = []gatewayv1.RouteListener{}
						}
					}).Return(nil)

				err := handler.CreateOrUpdate(ctx, route)
				Expect(err).To(HaveOccurred())
				Expect(err.Error()).To(ContainSubstring("failed to build route"))
			})
		})

		Context("proxy route", func() {
			It("uses spec.route field selector for consumer listing", func() {
				route.Spec.Type = gatewayv1.RouteTypeProxy

				setupReadyGatewayGet()
				setupFeatureBuilderOverrides()

				mockBuilder.EXPECT().EnableFeature(mock.Anything).Maybe()
				mockBuilder.EXPECT().AddRouteListeners(mock.Anything).Maybe()
				mockBuilder.EXPECT().Build(mock.Anything).Return(nil)
				mockBuilder.EXPECT().GetAllowedConsumers().Return([]*gatewayv1.ConsumeRoute{})

				// Capture the list options to verify the field selector
				mockClient.EXPECT().List(mock.Anything, mock.Anything, mock.Anything).
					Run(func(_ context.Context, list pkgclient.ObjectList, opts ...pkgclient.ListOption) {
						switch l := list.(type) {
						case *gatewayv1.ConsumeRouteList:
							l.Items = []gatewayv1.ConsumeRoute{}
							// Verify the correct field selector is used for proxy routes
							Expect(opts).To(HaveLen(1))
						case *gatewayv1.RouteListenerList:
							l.Items = []gatewayv1.RouteListener{}
						}
					}).Return(nil)

				err := handler.CreateOrUpdate(ctx, route)
				Expect(err).NotTo(HaveOccurred())
			})
		})
	})

	Describe("Delete()", func() {
		Context("happy path", func() {
			It("deletes route via kong client", func() {
				setupReadyGatewayGet()

				originalGetClientFor := kongutil.GetClientFor
				DeferCleanup(func() { kongutil.GetClientFor = originalGetClientFor })
				kongutil.GetClientFor = func(_ context.Context, _ *kongutil.ClientFactory, _ *gatewayv1.Gateway) (kongclient.KongClient, func(), error) {
					return mockKC, releaseLease, nil
				}

				mockKC.EXPECT().DeleteRoute(mock.Anything, route).Return(nil)

				err := handler.Delete(ctx, route)
				Expect(err).NotTo(HaveOccurred())
				Expect(releases).To(Equal(1), "lease must be released")
			})
		})

		Context("error handling", func() {
			It("returns error when gateway Get fails", func() {
				mockClient.EXPECT().Get(mock.Anything, mock.Anything, mock.Anything).
					Return(fmt.Errorf("gateway not found"))

				err := handler.Delete(ctx, route)
				Expect(err).To(HaveOccurred())
				Expect(err.Error()).To(ContainSubstring("failed to get gateway"))
			})

			It("blocks when the gateway is not ready", func() {
				setupNotReadyGatewayGet()

				err := handler.Delete(ctx, route)
				var ctrlErr *ctrlerrors.CtrlError
				Expect(errors.As(err, &ctrlErr)).To(BeTrue())
				Expect(ctrlErr.IsBlocked()).To(BeTrue())
				Expect(err.Error()).To(ContainSubstring("is not ready"))
			})

			It("returns error when kong client DeleteRoute fails", func() {
				setupReadyGatewayGet()

				originalGetClientFor := kongutil.GetClientFor
				DeferCleanup(func() { kongutil.GetClientFor = originalGetClientFor })
				kongutil.GetClientFor = func(_ context.Context, _ *kongutil.ClientFactory, _ *gatewayv1.Gateway) (kongclient.KongClient, func(), error) {
					return mockKC, releaseLease, nil
				}

				mockKC.EXPECT().DeleteRoute(mock.Anything, route).Return(fmt.Errorf("kong delete error"))

				err := handler.Delete(ctx, route)
				Expect(err).To(HaveOccurred())
				Expect(err.Error()).To(ContainSubstring("failed to delete route"))
				Expect(releases).To(Equal(1), "lease must be released on error")
			})

			It("returns error when GetClientFor fails", func() {
				setupReadyGatewayGet()

				originalGetClientFor := kongutil.GetClientFor
				DeferCleanup(func() { kongutil.GetClientFor = originalGetClientFor })
				kongutil.GetClientFor = func(_ context.Context, _ *kongutil.ClientFactory, _ *gatewayv1.Gateway) (kongclient.KongClient, func(), error) {
					return nil, nil, fmt.Errorf("failed to create kong client")
				}

				err := handler.Delete(ctx, route)
				Expect(err).To(HaveOccurred())
				Expect(err.Error()).To(ContainSubstring("failed to get kong client"))
			})
		})
	})
})
