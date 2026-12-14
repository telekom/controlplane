// Copyright 2025 Deutsche Telekom IT GmbH
//
// SPDX-License-Identifier: Apache-2.0

package consumer_test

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
	"github.com/telekom/controlplane/common/pkg/types"
	gatewayv1 "github.com/telekom/controlplane/gateway/api/v1"
	"github.com/telekom/controlplane/gateway/internal/features"
	featmock "github.com/telekom/controlplane/gateway/internal/features/mock"
	consumerhandler "github.com/telekom/controlplane/gateway/internal/handler/consumer"
	kongclient "github.com/telekom/controlplane/gateway/pkg/kong/client"
	clientmock "github.com/telekom/controlplane/gateway/pkg/kong/client/mock"
	"github.com/telekom/controlplane/gateway/pkg/kongutil"
	secrets "github.com/telekom/controlplane/secret-manager/api"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
)

var _ = Describe("ConsumerHandler", func() {
	var (
		ctx         context.Context
		handler     *consumerhandler.ConsumerHandler
		mockClient  *fakeclient.MockJanitorClient
		mockKC      *clientmock.MockKongClient
		mockBuilder *featmock.MockFeaturesBuilder
		consumer    *gatewayv1.Consumer
		releases    int
	)
	releaseLease := func() { releases++ }

	BeforeEach(func() {
		releases = 0
		handler = &consumerhandler.ConsumerHandler{}
		mockClient = fakeclient.NewMockJanitorClient(GinkgoT())
		mockKC = clientmock.NewMockKongClient(GinkgoT())
		mockBuilder = featmock.NewMockFeaturesBuilder(GinkgoT())

		ctx = cc.WithClient(context.Background(), mockClient)

		consumer = &gatewayv1.Consumer{
			ObjectMeta: metav1.ObjectMeta{
				Name:      "test-consumer",
				Namespace: "test-ns",
			},
			Spec: gatewayv1.ConsumerSpec{
				Gateway: types.ObjectRef{
					Name:      "test-gateway",
					Namespace: "test-ns",
				},
				Name: "my-consumer",
			},
		}

		// Override secrets.Get to be a no-op (return the value as-is)
		originalSecretsGet := secrets.Get
		DeferCleanup(func() { secrets.Get = originalSecretsGet })
		secrets.Get = func(_ context.Context, ref string) (string, error) {
			return ref, nil
		}
	})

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

	setupReadyGatewayGet := func() {
		mockClient.EXPECT().Get(mock.Anything, mock.Anything, mock.Anything).
			Run(func(_ context.Context, _ pkgtypes.NamespacedName, obj pkgclient.Object, _ ...pkgclient.GetOption) {
				gw := obj.(*gatewayv1.Gateway)
				gw.Name = "test-gateway"
				gw.Namespace = "test-ns"
				gw.Spec.Admin = gatewayv1.AdminConfig{
					Url:          "http://kong:8001",
					ClientId:     "client-id",
					ClientSecret: "client-secret",
					IssuerUrl:    "http://idp/realms/test",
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

	Describe("CreateOrUpdate()", func() {
		It("reports a blocked strict migration as ready until it is approved", func() {
			guard, err := changeset.New(changeset.Options{Operator: "gateway", Mode: changeset.ModeStrict, Kinds: kongclient.EntityKinds}, changeset.Config{})
			Expect(err).NotTo(HaveOccurred())
			kongutil.SetGate(guard)
			DeferCleanup(func() { kongutil.SetGate(nil) })
			setupReadyGatewayGet()
			setupFeatureBuilderOverrides()
			mockBuilder.EXPECT().EnableFeature(mock.Anything).Maybe()
			builds := 0
			mockBuilder.EXPECT().BuildForConsumer(mock.Anything).RunAndReturn(func(ctx context.Context) error {
				builds++
				_, writeErr := guard.CheckWrite(ctx, changeset.Ref{Kind: "consumer", Name: "my-consumer"},
					map[string]any{"username": "new"}, map[string]any{"username": "old"}, true)
				return writeErr
			})
			recorder := record.NewFakeRecorder(10)

			err = handler.CreateOrUpdate(ctx, consumer)
			Expect(errors.As(err, new(changeset.MigrationBlockedError))).To(BeTrue())
			Expect(builds).To(Equal(1))
			Expect(consumer.Status.Migration).NotTo(BeNil())

			// The controller handles the returned error as follows.
			controller.EnsureNotReadyOnError(ctx, nil, consumer, err)
			result, err := controller.HandleError(ctx, err, consumer, recorder)
			Expect(err).NotTo(HaveOccurred())
			Expect(result.RequeueAfter).To(BeNumerically(">", 0), "a blocked consumer is checked again")
			ready := meta.FindStatusCondition(consumer.GetConditions(), condition.ConditionTypeReady)
			Expect(ready.Status).To(Equal(metav1.ConditionTrue))
			Expect(ready.Reason).To(Equal(condition.ReasonMigrationBlocked))
			Expect(ready.Message).To(ContainSubstring(consumer.Status.Migration.Hash))
			Expect(meta.FindStatusCondition(consumer.GetConditions(), condition.ConditionTypeProcessing).Reason).To(Equal(condition.ReasonBlocked))
			Expect(recorder.Events).To(Receive(ContainSubstring("Warning Blocked")))

			consumer.Annotations = map[string]string{changeset.ApprovalAnnotation: consumer.Status.Migration.Hash}
			Expect(handler.CreateOrUpdate(ctx, consumer)).To(Succeed())
			Expect(builds).To(Equal(3))
			Expect(consumer.Status.Migration).To(BeNil())
			Expect(meta.FindStatusCondition(consumer.GetConditions(), condition.ConditionTypeReady).Reason).To(Equal("ConsumerReady"))
		})

		Context("happy path", func() {
			It("builds for consumer and sets Ready condition", func() {
				setupReadyGatewayGet()
				setupFeatureBuilderOverrides()

				mockBuilder.EXPECT().EnableFeature(mock.Anything).Maybe()
				mockBuilder.EXPECT().BuildForConsumer(mock.Anything).Run(func(_ context.Context) {
					Expect(releases).To(BeZero(), "lease must be held while building")
				}).Return(nil)

				err := handler.CreateOrUpdate(ctx, consumer)
				Expect(err).NotTo(HaveOccurred())
				Expect(releases).To(Equal(1), "lease must be released")

				Expect(meta.IsStatusConditionTrue(consumer.GetConditions(), condition.ConditionTypeReady)).To(BeTrue())
				Expect(meta.IsStatusConditionFalse(consumer.GetConditions(), condition.ConditionTypeProcessing)).To(BeTrue())
			})
		})

		Context("error handling", func() {
			It("returns error when feature builder creation fails (gateway not ready)", func() {
				setupNotReadyGatewayGet()

				// Don't override features.NewFeatureBuilder - let the real one see the not-ready gateway
				originalGetClientFor := kongutil.GetClientFor
				DeferCleanup(func() { kongutil.GetClientFor = originalGetClientFor })
				kongutil.GetClientFor = func(_ context.Context, _ *kongutil.ClientFactory, _ *gatewayv1.Gateway) (kongclient.KongClient, func(), error) {
					return mockKC, releaseLease, nil
				}

				err := handler.CreateOrUpdate(ctx, consumer)
				Expect(err).To(HaveOccurred())
				Expect(err.Error()).To(ContainSubstring("failed to create feature builder"))
			})

			It("returns error when BuildForConsumer fails", func() {
				setupReadyGatewayGet()
				setupFeatureBuilderOverrides()

				mockBuilder.EXPECT().EnableFeature(mock.Anything).Maybe()
				mockBuilder.EXPECT().BuildForConsumer(mock.Anything).Return(fmt.Errorf("build consumer failed"))

				err := handler.CreateOrUpdate(ctx, consumer)
				Expect(err).To(HaveOccurred())
				Expect(err.Error()).To(ContainSubstring("failed to build consumer"))
			})

			It("returns error when gateway Get fails", func() {
				mockClient.EXPECT().Get(mock.Anything, mock.Anything, mock.Anything).
					Return(fmt.Errorf("gateway not found"))

				err := handler.CreateOrUpdate(ctx, consumer)
				Expect(err).To(HaveOccurred())
				Expect(err.Error()).To(ContainSubstring("failed to create feature builder"))
			})
		})
	})

	Describe("Delete()", func() {
		Context("happy path", func() {
			It("deletes consumer via kong client", func() {
				setupReadyGatewayGet()

				originalGetClientFor := kongutil.GetClientFor
				DeferCleanup(func() { kongutil.GetClientFor = originalGetClientFor })
				kongutil.GetClientFor = func(_ context.Context, _ *kongutil.ClientFactory, _ *gatewayv1.Gateway) (kongclient.KongClient, func(), error) {
					return mockKC, releaseLease, nil
				}

				mockKC.EXPECT().DeleteConsumer(mock.Anything, consumer).Return(nil)

				err := handler.Delete(ctx, consumer)
				Expect(err).NotTo(HaveOccurred())
				Expect(releases).To(Equal(1), "lease must be released")
			})
		})

		Context("error handling", func() {
			It("returns error when gateway Get fails", func() {
				mockClient.EXPECT().Get(mock.Anything, mock.Anything, mock.Anything).
					Return(fmt.Errorf("gateway not found"))

				err := handler.Delete(ctx, consumer)
				Expect(err).To(HaveOccurred())
				Expect(err.Error()).To(ContainSubstring("failed to get gateway"))
			})

			It("returns error when DeleteConsumer fails", func() {
				setupReadyGatewayGet()

				originalGetClientFor := kongutil.GetClientFor
				DeferCleanup(func() { kongutil.GetClientFor = originalGetClientFor })
				kongutil.GetClientFor = func(_ context.Context, _ *kongutil.ClientFactory, _ *gatewayv1.Gateway) (kongclient.KongClient, func(), error) {
					return mockKC, releaseLease, nil
				}

				mockKC.EXPECT().DeleteConsumer(mock.Anything, consumer).Return(fmt.Errorf("kong delete error"))

				err := handler.Delete(ctx, consumer)
				Expect(err).To(MatchError(ContainSubstring("failed to delete consumer: kong delete error")))
			})

			It("returns error when GetClientFor fails", func() {
				setupReadyGatewayGet()

				originalGetClientFor := kongutil.GetClientFor
				DeferCleanup(func() { kongutil.GetClientFor = originalGetClientFor })
				kongutil.GetClientFor = func(_ context.Context, _ *kongutil.ClientFactory, _ *gatewayv1.Gateway) (kongclient.KongClient, func(), error) {
					return nil, nil, fmt.Errorf("failed to create kong client")
				}

				err := handler.Delete(ctx, consumer)
				Expect(err).To(HaveOccurred())
				Expect(err.Error()).To(ContainSubstring("failed to get kong client"))
			})
		})
	})
})
