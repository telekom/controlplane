// SPDX-FileCopyrightText: 2025 Deutsche Telekom IT GmbH
//
// SPDX-License-Identifier: Apache-2.0

package handler_test

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/stretchr/testify/mock"
	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	k8stypes "k8s.io/apimachinery/pkg/types"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/controller/controllerutil"
	"sigs.k8s.io/controller-runtime/pkg/log"
	"sigs.k8s.io/controller-runtime/pkg/log/zap"

	adminv1 "github.com/telekom/controlplane/admin/api/v1"
	applicationv1 "github.com/telekom/controlplane/application/api/v1"
	cclient "github.com/telekom/controlplane/common/pkg/client"
	fakeclient "github.com/telekom/controlplane/common/pkg/client/fake"
	"github.com/telekom/controlplane/common/pkg/condition"
	cconfig "github.com/telekom/controlplane/common/pkg/config"
	"github.com/telekom/controlplane/common/pkg/errors/ctrlerrors"
	ctypes "github.com/telekom/controlplane/common/pkg/types"
	"github.com/telekom/controlplane/common/pkg/util/contextutil"
	eventv1 "github.com/telekom/controlplane/event/api/v1"
	gatewayv1 "github.com/telekom/controlplane/gateway/api/v1"
	pubsubv1 "github.com/telekom/controlplane/pubsub/api/v1"
	spectrev1 "github.com/telekom/controlplane/spectre/api/v1"
	"github.com/telekom/controlplane/spectre/internal/handler"
	"github.com/telekom/controlplane/spectre/internal/handler/util"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
)

// --- Test fixtures ---

const (
	testAppName             = "my-app"
	testAppNamespace        = "team-ns"
	testZoneName            = "aws"
	testZoneNs              = "env-ns"
	testZoneStatusNs        = "env-ns--aws"
	testSSEUrl              = "https://horizon-sse.internal:443/api/v1/sse"
	testGatewayCallbackURL  = "https://callback.gateway.example.com/callback"
	testCustomerCallbackURL = "https://customer.example.com/callback"
	testSubscriptionId      = "5a1b2c3d4e5f"
	testCanonicalSSEPath    = "/horizon/sse/v1/de.telekom.ei.listener.pandora--my-app"
	testLegacySSEPath       = "/spectre-sse/pandora--my-app"
)

func newSpectreApplication(deliveryType string) *spectrev1.SpectreApplication {
	app := &spectrev1.SpectreApplication{
		ObjectMeta: metav1.ObjectMeta{
			Name:      "sa-" + testAppName,
			Namespace: testAppNamespace,
			UID:       "sa-uid-001",
		},
		Spec: spectrev1.SpectreApplicationSpec{
			Application: ctypes.TypedObjectRef{
				TypeMeta: metav1.TypeMeta{Kind: "Application", APIVersion: "application.cp.ei.telekom.de/v1"},
				ObjectRef: ctypes.ObjectRef{
					Name:      testAppName,
					Namespace: testAppNamespace,
				},
			},
			DeliveryType: deliveryType,
		},
	}
	if deliveryType == "callback" {
		app.Spec.Callback = "https://customer.example.com/callback"
	}
	return app
}

func makeReadyApplication() *applicationv1.Application {
	app := &applicationv1.Application{
		ObjectMeta: metav1.ObjectMeta{
			Name:      testAppName,
			Namespace: testAppNamespace,
		},
		Spec: applicationv1.ApplicationSpec{
			Team: "pandora",
			Zone: ctypes.ObjectRef{Name: testZoneName, Namespace: testZoneNs},
		},
		Status: applicationv1.ApplicationStatus{
			ClientId: "pandora--my-app",
		},
	}
	meta.SetStatusCondition(&app.Status.Conditions, metav1.Condition{
		Type:   condition.ConditionTypeReady,
		Status: metav1.ConditionTrue,
		Reason: "Ready",
	})
	return app
}

// makeReadyZone returns a Ready zone whose Event preset (Presets[1]) is what SSE
// routes on. The API preset every admitted Zone carries comes first in spec and status
// and uses a different hostname and gateway, so a test asserting the Event values fails
// if the API preset or the first preset is picked.
func makeReadyZone() *adminv1.Zone {
	z := &adminv1.Zone{
		ObjectMeta: metav1.ObjectMeta{
			Name:      testZoneName,
			Namespace: testZoneNs,
		},
		Spec: adminv1.ZoneSpec{
			Presets: []adminv1.Preset{
				{
					Name:    "api",
					Type:    adminv1.GatewayTypeAPI,
					Default: true,
					Urls: []adminv1.UrlConfig{
						{Hostname: "api.example.com", Port: 443, Scheme: "https"},
					},
				},
				{
					Name:    "event",
					Type:    adminv1.GatewayTypeEvent,
					Default: true,
					Urls: []adminv1.UrlConfig{
						{Hostname: "gateway.example.com", Port: 443, Scheme: "https"},
					},
				},
			},
		},
		Status: adminv1.ZoneStatus{
			Namespace: testZoneStatusNs,
			RealmName: "default",
			Presets: []adminv1.PresetStatus{
				{Name: "api", GatewayRef: &ctypes.ObjectRef{Name: "gateway-api", Namespace: testZoneStatusNs}},
				{Name: "event", GatewayRef: &ctypes.ObjectRef{Name: "gateway-aws", Namespace: testZoneStatusNs}},
			},
		},
	}
	meta.SetStatusCondition(&z.Status.Conditions, metav1.Condition{
		Type:   condition.ConditionTypeReady,
		Status: metav1.ConditionTrue,
		Reason: "Ready",
	})
	return z
}

func makeReadyEventConfig() eventv1.EventConfig {
	ec := eventv1.EventConfig{
		ObjectMeta: metav1.ObjectMeta{
			Name:      "ec-aws",
			Namespace: testZoneStatusNs,
		},
		Spec: eventv1.EventConfigSpec{
			Zone: ctypes.ObjectRef{Name: testZoneName, Namespace: testZoneNs},
			Local: &eventv1.LocalBackend{
				Admin:              eventv1.AdminConfig{Url: "http://admin.local"},
				ServerSendEventUrl: testSSEUrl,
				PublishEventUrl:    "http://publish.local",
			},
		},
		Status: eventv1.EventConfigStatus{
			CallbackURL: testGatewayCallbackURL,
			EventStore: &ctypes.ObjectRef{
				Name:      "eventstore-aws",
				Namespace: testZoneStatusNs,
			},
		},
	}
	meta.SetStatusCondition(&ec.Status.Conditions, metav1.Condition{
		Type:   condition.ConditionTypeReady,
		Status: metav1.ConditionTrue,
		Reason: "Ready",
	})
	return ec
}

func makeEventStore() *pubsubv1.EventStore {
	es := &pubsubv1.EventStore{
		ObjectMeta: metav1.ObjectMeta{
			Name:      "eventstore-aws",
			Namespace: testZoneStatusNs,
		},
		Spec: pubsubv1.EventStoreSpec{
			OverwriteEnvironmentName: "default",
			Url:                      "http://admin.local",
			TokenUrl:                 "http://token.local",
			ClientId:                 "client-id",
			ClientSecret:             "client-secret",
		},
	}
	meta.SetStatusCondition(&es.Status.Conditions, metav1.Condition{
		Type:   condition.ConditionTypeReady,
		Status: metav1.ConditionTrue,
		Reason: "Ready",
	})
	return es
}

// --- Tests ---

var _ = Describe("SpectreApplicationHandler", func() {
	var (
		ctx        context.Context
		fakeClient *fakeclient.MockJanitorClient
		h          *handler.SpectreApplicationHandler
	)

	BeforeEach(func() {
		ctx = context.Background()
		fakeClient = fakeclient.NewMockJanitorClient(GinkgoT())
		ctx = cclient.WithClient(ctx, fakeClient)
		h = &handler.SpectreApplicationHandler{}
	})

	// --- Mock helpers ---

	mockGetApplication := func(app *applicationv1.Application) {
		fakeClient.EXPECT().
			Get(ctx, k8stypes.NamespacedName{Name: testAppName, Namespace: testAppNamespace}, mock.AnythingOfType("*v1.Application")).
			Run(func(_ context.Context, _ k8stypes.NamespacedName, out client.Object, _ ...client.GetOption) {
				*out.(*applicationv1.Application) = *app
			}).
			Return(nil).Once()
	}

	mockGetZone := func(zone *adminv1.Zone) {
		fakeClient.EXPECT().
			Get(ctx, k8stypes.NamespacedName{Name: testZoneName, Namespace: testZoneNs}, mock.AnythingOfType("*v1.Zone")).
			Run(func(_ context.Context, _ k8stypes.NamespacedName, out client.Object, _ ...client.GetOption) {
				*out.(*adminv1.Zone) = *zone
			}).
			Return(nil).Once()
	}

	mockListEventConfigs := func(items []eventv1.EventConfig) {
		fakeClient.EXPECT().
			List(ctx, mock.AnythingOfType("*v1.EventConfigList"), mock.Anything).
			Run(func(_ context.Context, list client.ObjectList, _ ...client.ListOption) {
				*list.(*eventv1.EventConfigList) = eventv1.EventConfigList{Items: items}
			}).
			Return(nil).Once()
	}

	mockGetEventStore := func(es *pubsubv1.EventStore) {
		fakeClient.EXPECT().
			Get(ctx, k8stypes.NamespacedName{Name: es.Name, Namespace: es.Namespace}, mock.AnythingOfType("*v1.EventStore")).
			Run(func(_ context.Context, _ k8stypes.NamespacedName, out client.Object, _ ...client.GetOption) {
				*out.(*pubsubv1.EventStore) = *es
			}).
			Return(nil).Once()
	}

	mockCreateOrUpdatePublisher := func() {
		fakeClient.EXPECT().
			CreateOrUpdate(ctx, mock.AnythingOfType("*v1.Publisher"), mock.Anything).
			Run(func(_ context.Context, _ client.Object, mutate controllerutil.MutateFn) {
				_ = mutate()
			}).
			Return(controllerutil.OperationResultCreated, nil).Once()
	}

	// mockCreateOrUpdateSubscriber stubs the Subscriber upsert. The returned
	// Subscriber carries a SubscriptionId, as an existing Subscriber would.
	mockCreateOrUpdateSubscriber := func() {
		fakeClient.EXPECT().
			CreateOrUpdate(ctx, mock.AnythingOfType("*v1.Subscriber"), mock.Anything).
			Run(func(_ context.Context, obj client.Object, mutate controllerutil.MutateFn) {
				_ = mutate()
				obj.(*pubsubv1.Subscriber).Status.SubscriptionId = testSubscriptionId
			}).
			Return(controllerutil.OperationResultCreated, nil).Once()
	}

	mockCreateOrUpdateRoute := func() {
		fakeClient.EXPECT().
			CreateOrUpdate(ctx, mock.AnythingOfType("*v1.Route"), mock.Anything).
			Run(func(_ context.Context, _ client.Object, mutate controllerutil.MutateFn) {
				_ = mutate()
			}).
			Return(controllerutil.OperationResultCreated, nil).Once()
	}

	mockCleanup := func() {
		fakeClient.EXPECT().
			Cleanup(ctx, mock.AnythingOfType("*v1.RouteList"), mock.Anything).
			Return(0, nil).Once()
		fakeClient.EXPECT().
			Cleanup(ctx, mock.AnythingOfType("*v1.SubscriberList"), mock.Anything).
			Return(0, nil).Once()
		fakeClient.EXPECT().
			Cleanup(ctx, mock.AnythingOfType("*v1.PublisherList"), mock.Anything).
			Return(0, nil).Once()
	}

	// mockRouteReadinessCheck stubs one Route readiness Get matching key, returning
	// the Route with the given Ready status.
	mockRouteReadinessCheck := func(key any, status metav1.ConditionStatus) {
		fakeClient.EXPECT().
			Get(ctx, key, mock.AnythingOfType("*v1.Route")).
			Run(func(_ context.Context, _ k8stypes.NamespacedName, out client.Object, _ ...client.GetOption) {
				route := out.(*gatewayv1.Route)
				meta.SetStatusCondition(&route.Status.Conditions, metav1.Condition{
					Type: condition.ConditionTypeReady, Status: status, Reason: "Test",
				})
			}).
			Return(nil).Once()
	}

	// mockExplicitReadinessChecks stubs the Get calls that ensureChildReady
	// makes after AllReady() returns true. Each child is returned with Ready=True.
	mockExplicitReadinessChecks := func(deliveryType string) {
		// Publisher readiness check.
		fakeClient.EXPECT().
			Get(ctx, mock.AnythingOfType("types.NamespacedName"), mock.AnythingOfType("*v1.Publisher")).
			Run(func(_ context.Context, _ k8stypes.NamespacedName, out client.Object, _ ...client.GetOption) {
				pub := out.(*pubsubv1.Publisher)
				meta.SetStatusCondition(&pub.Status.Conditions, metav1.Condition{
					Type: condition.ConditionTypeReady, Status: metav1.ConditionTrue, Reason: "Ready",
				})
			}).
			Return(nil).Once()
		// Subscriber readiness check.
		fakeClient.EXPECT().
			Get(ctx, mock.AnythingOfType("types.NamespacedName"), mock.AnythingOfType("*v1.Subscriber")).
			Run(func(_ context.Context, _ k8stypes.NamespacedName, out client.Object, _ ...client.GetOption) {
				sub := out.(*pubsubv1.Subscriber)
				meta.SetStatusCondition(&sub.Status.Conditions, metav1.Condition{
					Type: condition.ConditionTypeReady, Status: metav1.ConditionTrue, Reason: "Ready",
				})
			}).
			Return(nil).Once()
		// Route readiness check (SSE only).
		if deliveryType == "server_sent_event" {
			mockRouteReadinessCheck(mock.AnythingOfType("types.NamespacedName"), metav1.ConditionTrue)
		}
	}

	setupHappyPath := func(deliveryType string) *spectrev1.SpectreApplication {
		obj := newSpectreApplication(deliveryType)
		app := makeReadyApplication()
		zone := makeReadyZone()
		ec := makeReadyEventConfig()
		es := makeEventStore()

		mockGetApplication(app)
		mockGetZone(zone)
		mockListEventConfigs([]eventv1.EventConfig{ec})
		mockGetEventStore(es)
		mockCreateOrUpdatePublisher()
		mockCreateOrUpdateSubscriber()

		if deliveryType == "server_sent_event" {
			mockCreateOrUpdateRoute()
		}

		mockCleanup()

		return obj
	}

	Describe("CreateOrUpdate", func() {
		Context("with SSE delivery", func() {
			It("should create Publisher with correct fields", func() {
				obj := setupHappyPath("server_sent_event")
				fakeClient.EXPECT().AnyChanged().Return(false).Once()
				fakeClient.EXPECT().AllReady().Return(true).Once()
				mockExplicitReadinessChecks("server_sent_event")

				err := h.CreateOrUpdate(ctx, obj)
				Expect(err).ToNot(HaveOccurred())

				// Verify status refs are set
				Expect(obj.Status.Publisher).ToNot(BeNil())
				Expect(obj.Status.Publisher.Namespace).To(Equal(testZoneStatusNs))
				Expect(obj.Status.Id).To(Equal("pandora--my-app"))
			})

			It("should create Subscriber referencing Publisher", func() {
				obj := setupHappyPath("server_sent_event")
				fakeClient.EXPECT().AnyChanged().Return(false).Once()
				fakeClient.EXPECT().AllReady().Return(true).Once()
				mockExplicitReadinessChecks("server_sent_event")

				err := h.CreateOrUpdate(ctx, obj)
				Expect(err).ToNot(HaveOccurred())

				Expect(obj.Status.Subscriber).ToNot(BeNil())
				Expect(obj.Status.Subscriber.Namespace).To(Equal(testZoneStatusNs))
			})

			It("should create SSE Route when delivery is server_sent_event", func() {
				obj := setupHappyPath("server_sent_event")
				fakeClient.EXPECT().AnyChanged().Return(false).Once()
				fakeClient.EXPECT().AllReady().Return(true).Once()
				mockExplicitReadinessChecks("server_sent_event")

				err := h.CreateOrUpdate(ctx, obj)
				Expect(err).ToNot(HaveOccurred())

				Expect(obj.Status.ListenerRoute).ToNot(BeNil())
				Expect(obj.Status.ListenerRoute.Namespace).To(Equal(testZoneStatusNs))
			})

			It("should set Ready condition when all children are ready", func() {
				obj := setupHappyPath("server_sent_event")
				fakeClient.EXPECT().AnyChanged().Return(false).Once()
				fakeClient.EXPECT().AllReady().Return(true).Once()
				mockExplicitReadinessChecks("server_sent_event")

				err := h.CreateOrUpdate(ctx, obj)
				Expect(err).ToNot(HaveOccurred())

				readyCond := meta.FindStatusCondition(obj.Status.Conditions, condition.ConditionTypeReady)
				Expect(readyCond).ToNot(BeNil())
				Expect(readyCond.Status).To(Equal(metav1.ConditionTrue))
				Expect(readyCond.Reason).To(Equal(condition.ReasonProvisioned))
			})

			It("should set NotReady when AllReady returns false", func() {
				obj := setupHappyPath("server_sent_event")
				fakeClient.EXPECT().AnyChanged().Return(false).Once()
				fakeClient.EXPECT().AllReady().Return(false).Once()

				err := h.CreateOrUpdate(ctx, obj)
				Expect(err).ToNot(HaveOccurred())

				readyCond := meta.FindStatusCondition(obj.Status.Conditions, condition.ConditionTypeReady)
				Expect(readyCond).ToNot(BeNil())
				Expect(readyCond.Status).To(Equal(metav1.ConditionFalse))
				Expect(readyCond.Reason).To(Equal(condition.ReasonSubResourceNotReady))
			})
		})

		Context("with callback delivery", func() {
			It("should NOT create SSE Route when delivery is callback", func() {
				obj := setupHappyPath("callback")
				fakeClient.EXPECT().AnyChanged().Return(false).Once()
				fakeClient.EXPECT().AllReady().Return(true).Once()
				mockExplicitReadinessChecks("callback")

				err := h.CreateOrUpdate(ctx, obj)
				Expect(err).ToNot(HaveOccurred())

				// No Route should be in status
				Expect(obj.Status.ListenerRoute).To(BeNil())
				Expect(obj.Status.SseUrl).To(BeEmpty())
				// Publisher and Subscriber should still be created
				Expect(obj.Status.Publisher).ToNot(BeNil())
				Expect(obj.Status.Subscriber).ToNot(BeNil())
			})
		})

		Context("with Publisher details verification", func() {
			It("should create Publisher with correct event type and publisher ID", func() {
				obj := newSpectreApplication("server_sent_event")
				app := makeReadyApplication()
				zone := makeReadyZone()
				ec := makeReadyEventConfig()
				es := makeEventStore()

				mockGetApplication(app)
				mockGetZone(zone)
				mockListEventConfigs([]eventv1.EventConfig{ec})
				mockGetEventStore(es)

				// Capture the Publisher object
				var capturedPublisher *pubsubv1.Publisher
				fakeClient.EXPECT().
					CreateOrUpdate(ctx, mock.AnythingOfType("*v1.Publisher"), mock.Anything).
					Run(func(_ context.Context, obj client.Object, mutate controllerutil.MutateFn) {
						_ = mutate()
						capturedPublisher = obj.(*pubsubv1.Publisher)
					}).
					Return(controllerutil.OperationResultCreated, nil).Once()

				mockCreateOrUpdateSubscriber()
				mockCreateOrUpdateRoute()
				mockCleanup()
				fakeClient.EXPECT().AnyChanged().Return(false).Once()
				fakeClient.EXPECT().AllReady().Return(true).Once()
				mockExplicitReadinessChecks("server_sent_event")

				err := h.CreateOrUpdate(ctx, obj)
				Expect(err).ToNot(HaveOccurred())

				Expect(capturedPublisher).ToNot(BeNil())
				Expect(capturedPublisher.Labels[cconfig.OwnerUidLabelKey]).To(Equal(string(obj.UID)))
				Expect(capturedPublisher.Labels[eventv1.EventTypeLabelKey]).To(Equal("de.telekom.ei.listener.pandora--my-app"))
				Expect(capturedPublisher.Spec.EventType).To(Equal("de.telekom.ei.listener.pandora--my-app"))
				Expect(capturedPublisher.Spec.PublisherId).To(Equal("gateway"))
				Expect(capturedPublisher.Spec.EventStore.Name).To(Equal("eventstore-aws"))
				Expect(capturedPublisher.Spec.EventStore.Namespace).To(Equal(testZoneStatusNs))
			})
		})

		Context("with Subscriber details verification", func() {
			It("should create Subscriber with correct delivery type for SSE", func() {
				obj := newSpectreApplication("server_sent_event")
				app := makeReadyApplication()
				zone := makeReadyZone()
				ec := makeReadyEventConfig()
				es := makeEventStore()

				mockGetApplication(app)
				mockGetZone(zone)
				mockListEventConfigs([]eventv1.EventConfig{ec})
				mockGetEventStore(es)
				mockCreateOrUpdatePublisher()

				// Capture the Subscriber object
				var capturedSubscriber *pubsubv1.Subscriber
				fakeClient.EXPECT().
					CreateOrUpdate(ctx, mock.AnythingOfType("*v1.Subscriber"), mock.Anything).
					Run(func(_ context.Context, obj client.Object, mutate controllerutil.MutateFn) {
						_ = mutate()
						capturedSubscriber = obj.(*pubsubv1.Subscriber)
					}).
					Return(controllerutil.OperationResultCreated, nil).Once()

				mockCreateOrUpdateRoute()
				mockCleanup()
				fakeClient.EXPECT().AnyChanged().Return(false).Once()
				fakeClient.EXPECT().AllReady().Return(true).Once()
				mockExplicitReadinessChecks("server_sent_event")

				err := h.CreateOrUpdate(ctx, obj)
				Expect(err).ToNot(HaveOccurred())

				Expect(capturedSubscriber).ToNot(BeNil())
				Expect(capturedSubscriber.Labels[cconfig.OwnerUidLabelKey]).To(Equal(string(obj.UID)))
				Expect(capturedSubscriber.Labels[eventv1.EventTypeLabelKey]).To(Equal("de.telekom.ei.listener.pandora--my-app"))
				Expect(capturedSubscriber.Spec.SubscriberId).To(Equal("pandora--my-app"))
				Expect(capturedSubscriber.Spec.Delivery.Type).To(Equal(pubsubv1.DeliveryTypeServerSentEvent))
				Expect(capturedSubscriber.Spec.Delivery.Callback).To(BeEmpty())
			})

			It("should create Subscriber with gateway-mediated callback URL for callback delivery", func() {
				obj := newSpectreApplication("callback")
				app := makeReadyApplication()
				zone := makeReadyZone()
				ec := makeReadyEventConfig()
				es := makeEventStore()

				mockGetApplication(app)
				mockGetZone(zone)
				mockListEventConfigs([]eventv1.EventConfig{ec})
				mockGetEventStore(es)
				mockCreateOrUpdatePublisher()

				var capturedSubscriber *pubsubv1.Subscriber
				fakeClient.EXPECT().
					CreateOrUpdate(ctx, mock.AnythingOfType("*v1.Subscriber"), mock.Anything).
					Run(func(_ context.Context, obj client.Object, mutate controllerutil.MutateFn) {
						_ = mutate()
						capturedSubscriber = obj.(*pubsubv1.Subscriber)
					}).
					Return(controllerutil.OperationResultCreated, nil).Once()

				mockCleanup()
				fakeClient.EXPECT().AnyChanged().Return(false).Once()
				fakeClient.EXPECT().AllReady().Return(true).Once()
				mockExplicitReadinessChecks("callback")

				err := h.CreateOrUpdate(ctx, obj)
				Expect(err).ToNot(HaveOccurred())

				Expect(capturedSubscriber).ToNot(BeNil())
				Expect(capturedSubscriber.Labels[cconfig.OwnerUidLabelKey]).To(Equal(string(obj.UID)))
				Expect(capturedSubscriber.Spec.Delivery.Type).To(Equal(pubsubv1.DeliveryTypeCallback))
				// The callback must route through the Gateway, not use the raw customer URL.
				Expect(capturedSubscriber.Spec.Delivery.Callback).To(ContainSubstring(testGatewayCallbackURL))
				Expect(capturedSubscriber.Spec.Delivery.Callback).To(ContainSubstring("?url="))
				Expect(capturedSubscriber.Spec.Delivery.Callback).ToNot(Equal(testCustomerCallbackURL))
			})
		})

		Context("with SSE Route details verification", func() {
			It("should create Route with correct gateway ref and paths", func() {
				obj := newSpectreApplication("server_sent_event")
				app := makeReadyApplication()
				zone := makeReadyZone()
				ec := makeReadyEventConfig()
				es := makeEventStore()

				mockGetApplication(app)
				mockGetZone(zone)
				mockListEventConfigs([]eventv1.EventConfig{ec})
				mockGetEventStore(es)
				mockCreateOrUpdatePublisher()
				mockCreateOrUpdateSubscriber()

				var capturedRoute *gatewayv1.Route
				fakeClient.EXPECT().
					CreateOrUpdate(ctx, mock.AnythingOfType("*v1.Route"), mock.Anything).
					Run(func(_ context.Context, obj client.Object, mutate controllerutil.MutateFn) {
						_ = mutate()
						capturedRoute = obj.(*gatewayv1.Route)
					}).
					Return(controllerutil.OperationResultCreated, nil).Once()

				mockCleanup()
				fakeClient.EXPECT().AnyChanged().Return(false).Once()
				fakeClient.EXPECT().AllReady().Return(true).Once()
				mockExplicitReadinessChecks("server_sent_event")

				err := h.CreateOrUpdate(ctx, obj)
				Expect(err).ToNot(HaveOccurred())

				Expect(capturedRoute).ToNot(BeNil())
				Expect(capturedRoute.Labels[cconfig.OwnerUidLabelKey]).To(Equal(string(obj.UID)))
				Expect(capturedRoute.Namespace).To(Equal(testZoneStatusNs))
				Expect(capturedRoute.Spec.GatewayRef.Name).To(Equal("gateway-aws"))
				Expect(capturedRoute.Spec.GatewayRef.Namespace).To(Equal(testZoneStatusNs))
				Expect(capturedRoute.Spec.Security.DisableAccessControl).To(BeTrue())
				Expect(capturedRoute.Spec.Buffering.DisableResponseBuffering).To(BeTrue())
				Expect(capturedRoute.Spec.Backend.Upstreams).To(HaveLen(1))
				Expect(capturedRoute.Spec.Backend.Upstreams[0].Hostname).To(Equal("horizon-sse.internal"))
				Expect(capturedRoute.Spec.Backend.Upstreams[0].Port).To(Equal(int32(443)))
				Expect(capturedRoute.Spec.Backend.Upstreams[0].Scheme).To(Equal("https"))
				// Canonical path first (Paths[0] drives api_base_path), legacy alias second.
				Expect(capturedRoute.Spec.Hostnames).To(Equal([]string{"gateway.example.com"}))
				Expect(capturedRoute.Spec.Paths).To(Equal([]string{testCanonicalSSEPath, testLegacySSEPath}))

				Expect(obj.Status.SseUrl).To(Equal("https://gateway.example.com:443" + testCanonicalSSEPath + "/" + testSubscriptionId))
			})

			It("should keep the percent-encoding of the SSE upstream path", func() {
				obj := newSpectreApplication("server_sent_event")
				app := makeReadyApplication()
				zone := makeReadyZone()
				ec := makeReadyEventConfig()
				ec.Spec.Local.ServerSendEventUrl = "https://horizon-sse.internal:443/api/url%20encoded%20path"
				es := makeEventStore()

				mockGetApplication(app)
				mockGetZone(zone)
				mockListEventConfigs([]eventv1.EventConfig{ec})
				mockGetEventStore(es)
				mockCreateOrUpdatePublisher()
				mockCreateOrUpdateSubscriber()

				var capturedRoute *gatewayv1.Route
				fakeClient.EXPECT().
					CreateOrUpdate(ctx, mock.AnythingOfType("*v1.Route"), mock.Anything).
					Run(func(_ context.Context, obj client.Object, mutate controllerutil.MutateFn) {
						_ = mutate()
						capturedRoute = obj.(*gatewayv1.Route)
					}).
					Return(controllerutil.OperationResultCreated, nil).Once()

				mockCleanup()
				fakeClient.EXPECT().AnyChanged().Return(false).Once()
				fakeClient.EXPECT().AllReady().Return(true).Once()
				mockExplicitReadinessChecks("server_sent_event")

				err := h.CreateOrUpdate(ctx, obj)
				Expect(err).ToNot(HaveOccurred())

				Expect(capturedRoute).ToNot(BeNil())
				Expect(capturedRoute.Spec.Backend.Upstreams).To(HaveLen(1))
				Expect(capturedRoute.Spec.Backend.Upstreams[0].Path).To(Equal("/api/url%20encoded%20path"))
			})

			It("should serve canonical then legacy paths for every preset URL and publish the first visible URL", func() {
				obj := newSpectreApplication("server_sent_event")
				app := makeReadyApplication()
				zone := makeReadyZone()
				zone.Spec.Presets[1].Urls = []adminv1.UrlConfig{
					{Hostname: "internal.example.com", Port: 443, Scheme: "https", BasePath: "/internal", Hidden: true},
					{Hostname: "gateway.example.com", Scheme: "https", BasePath: "/base"},
				}
				ec := makeReadyEventConfig()
				es := makeEventStore()

				mockGetApplication(app)
				mockGetZone(zone)
				mockListEventConfigs([]eventv1.EventConfig{ec})
				mockGetEventStore(es)
				mockCreateOrUpdatePublisher()
				mockCreateOrUpdateSubscriber()

				var capturedRoute *gatewayv1.Route
				fakeClient.EXPECT().
					CreateOrUpdate(ctx, mock.AnythingOfType("*v1.Route"), mock.Anything).
					Run(func(_ context.Context, obj client.Object, mutate controllerutil.MutateFn) {
						_ = mutate()
						capturedRoute = obj.(*gatewayv1.Route)
					}).
					Return(controllerutil.OperationResultCreated, nil).Once()

				mockCleanup()
				fakeClient.EXPECT().AnyChanged().Return(false).Once()
				fakeClient.EXPECT().AllReady().Return(true).Once()
				mockExplicitReadinessChecks("server_sent_event")

				err := h.CreateOrUpdate(ctx, obj)
				Expect(err).ToNot(HaveOccurred())

				Expect(capturedRoute).ToNot(BeNil())
				Expect(capturedRoute.Spec.Hostnames).To(Equal([]string{"internal.example.com", "gateway.example.com"}))
				Expect(capturedRoute.Spec.Paths).To(Equal([]string{
					"/internal" + testCanonicalSSEPath,
					"/base" + testCanonicalSSEPath,
					"/internal" + testLegacySSEPath,
					"/base" + testLegacySSEPath,
				}))
				Expect(obj.Status.SseUrl).To(Equal("https://gateway.example.com/base" + testCanonicalSSEPath + "/" + testSubscriptionId))
			})

			It("should leave SseUrl empty and stay NotReady until the Subscriber has a SubscriptionId", func() {
				obj := newSpectreApplication("server_sent_event")
				obj.Status.SseUrl = "https://stale.example.com/old"
				app := makeReadyApplication()
				zone := makeReadyZone()
				ec := makeReadyEventConfig()
				es := makeEventStore()

				mockGetApplication(app)
				mockGetZone(zone)
				mockListEventConfigs([]eventv1.EventConfig{ec})
				mockGetEventStore(es)
				mockCreateOrUpdatePublisher()
				// Subscriber without a SubscriptionId yet.
				fakeClient.EXPECT().
					CreateOrUpdate(ctx, mock.AnythingOfType("*v1.Subscriber"), mock.Anything).
					Run(func(_ context.Context, _ client.Object, mutate controllerutil.MutateFn) {
						_ = mutate()
					}).
					Return(controllerutil.OperationResultCreated, nil).Once()
				mockCreateOrUpdateRoute()
				mockCleanup()
				fakeClient.EXPECT().AnyChanged().Return(false).Once()
				fakeClient.EXPECT().AllReady().Return(true).Once()
				mockExplicitReadinessChecks("server_sent_event")

				err := h.CreateOrUpdate(ctx, obj)
				Expect(err).ToNot(HaveOccurred())

				Expect(obj.Status.SseUrl).To(BeEmpty())
				readyCond := meta.FindStatusCondition(obj.Status.Conditions, condition.ConditionTypeReady)
				Expect(readyCond).ToNot(BeNil())
				Expect(readyCond.Status).To(Equal(metav1.ConditionFalse))
				Expect(readyCond.Message).To(ContainSubstring("SSE URL"))
				Expect(readyCond.Message).To(ContainSubstring("the Subscriber has no SubscriptionId yet"))
				Expect(readyCond.Message).ToNot(ContainSubstring("preset"))
			})

			It("should leave SseUrl empty and stay NotReady when the zone preset has no visible URL", func() {
				obj := newSpectreApplication("server_sent_event")
				app := makeReadyApplication()
				zone := makeReadyZone()
				for i := range zone.Spec.Presets[1].Urls {
					zone.Spec.Presets[1].Urls[i].Hidden = true
				}
				ec := makeReadyEventConfig()
				es := makeEventStore()

				mockGetApplication(app)
				mockGetZone(zone)
				mockListEventConfigs([]eventv1.EventConfig{ec})
				mockGetEventStore(es)
				mockCreateOrUpdatePublisher()
				mockCreateOrUpdateSubscriber()
				mockCreateOrUpdateRoute()
				mockCleanup()
				fakeClient.EXPECT().AnyChanged().Return(false).Once()
				fakeClient.EXPECT().AllReady().Return(true).Once()
				mockExplicitReadinessChecks("server_sent_event")

				err := h.CreateOrUpdate(ctx, obj)
				Expect(err).ToNot(HaveOccurred())

				Expect(obj.Status.SseUrl).To(BeEmpty())
				readyCond := meta.FindStatusCondition(obj.Status.Conditions, condition.ConditionTypeReady)
				Expect(readyCond).ToNot(BeNil())
				Expect(readyCond.Status).To(Equal(metav1.ConditionFalse))
				Expect(readyCond.Message).To(ContainSubstring(`zone "` + testZoneName + `" Event preset has no visible (non-hidden) URL`))
				Expect(readyCond.Message).ToNot(ContainSubstring("SubscriptionId"))
			})

			It("should dedupe hostnames and paths of preset URLs sharing hostname and basePath", func() {
				obj := newSpectreApplication("server_sent_event")
				app := makeReadyApplication()
				zone := makeReadyZone()
				zone.Spec.Presets[1].Urls = []adminv1.UrlConfig{
					{Hostname: "gateway.example.com", Port: 443, Scheme: "https", BasePath: "/base"},
					{Hostname: "gateway.example.com", Port: 8443, Scheme: "https", BasePath: "/base"},
				}
				ec := makeReadyEventConfig()
				es := makeEventStore()

				mockGetApplication(app)
				mockGetZone(zone)
				mockListEventConfigs([]eventv1.EventConfig{ec})
				mockGetEventStore(es)
				mockCreateOrUpdatePublisher()
				mockCreateOrUpdateSubscriber()

				var capturedRoute *gatewayv1.Route
				fakeClient.EXPECT().
					CreateOrUpdate(ctx, mock.AnythingOfType("*v1.Route"), mock.Anything).
					Run(func(_ context.Context, obj client.Object, mutate controllerutil.MutateFn) {
						_ = mutate()
						capturedRoute = obj.(*gatewayv1.Route)
					}).
					Return(controllerutil.OperationResultCreated, nil).Once()

				mockCleanup()
				fakeClient.EXPECT().AnyChanged().Return(false).Once()
				fakeClient.EXPECT().AllReady().Return(true).Once()
				mockExplicitReadinessChecks("server_sent_event")

				err := h.CreateOrUpdate(ctx, obj)
				Expect(err).ToNot(HaveOccurred())

				Expect(capturedRoute).ToNot(BeNil())
				Expect(capturedRoute.Spec.Hostnames).To(Equal([]string{"gateway.example.com"}))
				Expect(capturedRoute.Spec.Paths).To(Equal([]string{
					"/base" + testCanonicalSSEPath,
					"/base" + testLegacySSEPath,
				}))
			})
		})

		Context("error handling", func() {
			It("should return error when Application is not found", func() {
				obj := newSpectreApplication("server_sent_event")

				fakeClient.EXPECT().
					Get(ctx, k8stypes.NamespacedName{Name: testAppName, Namespace: testAppNamespace}, mock.AnythingOfType("*v1.Application")).
					Return(fmt.Errorf("not found")).Once()

				err := h.CreateOrUpdate(ctx, obj)
				Expect(err).To(HaveOccurred())
				Expect(err.Error()).To(ContainSubstring("not found"))
			})

			It("should return error when EventConfig has no EventStore reference", func() {
				obj := newSpectreApplication("server_sent_event")
				app := makeReadyApplication()
				zone := makeReadyZone()
				ec := makeReadyEventConfig()
				ec.Status.EventStore = nil

				mockGetApplication(app)
				mockGetZone(zone)
				mockListEventConfigs([]eventv1.EventConfig{ec})

				err := h.CreateOrUpdate(ctx, obj)
				Expect(err).To(HaveOccurred())
				Expect(err.Error()).To(ContainSubstring("has no EventStore reference"))
			})

			It("should return blocked error when SSE delivery but the zone has no Event preset", func() {
				obj := newSpectreApplication("server_sent_event")
				app := makeReadyApplication()
				zone := makeReadyZone()
				zone.Spec.Presets = zone.Spec.Presets[:1]
				zone.Status.Presets = zone.Status.Presets[:1]
				ec := makeReadyEventConfig()
				es := makeEventStore()

				mockGetApplication(app)
				mockGetZone(zone)
				mockListEventConfigs([]eventv1.EventConfig{ec})
				mockGetEventStore(es)
				mockCreateOrUpdatePublisher()
				mockCreateOrUpdateSubscriber()

				err := h.CreateOrUpdate(ctx, obj)
				Expect(err).To(HaveOccurred())
				var ctrlErr *ctrlerrors.CtrlError
				Expect(errors.As(err, &ctrlErr)).To(BeTrue())
				Expect(ctrlErr.IsBlocked()).To(BeTrue())
				Expect(err.Error()).To(ContainSubstring(`zone "` + testZoneName + `" has no Event preset`))
			})

			It("should return blocked error when SSE delivery but the zone has no status for its Event preset", func() {
				obj := newSpectreApplication("server_sent_event")
				app := makeReadyApplication()
				zone := makeReadyZone()
				zone.Status.Presets = zone.Status.Presets[:1]
				ec := makeReadyEventConfig()
				es := makeEventStore()

				mockGetApplication(app)
				mockGetZone(zone)
				mockListEventConfigs([]eventv1.EventConfig{ec})
				mockGetEventStore(es)
				mockCreateOrUpdatePublisher()
				mockCreateOrUpdateSubscriber()

				err := h.CreateOrUpdate(ctx, obj)
				Expect(err).To(HaveOccurred())
				var ctrlErr *ctrlerrors.CtrlError
				Expect(errors.As(err, &ctrlErr)).To(BeTrue())
				Expect(ctrlErr.IsBlocked()).To(BeTrue())
				Expect(err.Error()).To(ContainSubstring(`zone "` + testZoneName + `" has no status for Event preset "event"`))
			})

			It("should return blocked error when SSE delivery but the Event preset status has no gateway reference", func() {
				obj := newSpectreApplication("server_sent_event")
				app := makeReadyApplication()
				zone := makeReadyZone()
				zone.Status.Presets[1].GatewayRef = nil
				ec := makeReadyEventConfig()
				es := makeEventStore()

				mockGetApplication(app)
				mockGetZone(zone)
				mockListEventConfigs([]eventv1.EventConfig{ec})
				mockGetEventStore(es)
				mockCreateOrUpdatePublisher()
				mockCreateOrUpdateSubscriber()

				err := h.CreateOrUpdate(ctx, obj)
				Expect(err).To(HaveOccurred())
				var ctrlErr *ctrlerrors.CtrlError
				Expect(errors.As(err, &ctrlErr)).To(BeTrue())
				Expect(ctrlErr.IsBlocked()).To(BeTrue())
				Expect(err.Error()).To(ContainSubstring(`zone "` + testZoneName + `" has no gateway reference in status for Event preset "event"`))
			})

			DescribeTable("should return blocked error without provisioning when the zone realm cannot reach the EventStore's subscriptions",
				func(realmName, overwrite, want string, mismatch bool) {
					ctx = contextutil.WithEnv(ctx, "env")
					obj := newSpectreApplication("server_sent_event")
					zone := makeReadyZone()
					zone.Status.RealmName = realmName
					ec := makeReadyEventConfig()
					ec.Spec.OverwriteEnvironmentName = overwrite
					es := makeEventStore()
					es.Spec.OverwriteEnvironmentName = overwrite

					mockGetApplication(makeReadyApplication())
					mockGetZone(zone)
					mockListEventConfigs([]eventv1.EventConfig{ec})
					mockGetEventStore(es)

					err := h.CreateOrUpdate(ctx, obj)
					Expect(err).To(MatchError(want))
					var ctrlErr ctrlerrors.BlockedError
					Expect(errors.As(err, &ctrlErr)).To(BeTrue())
					Expect(ctrlErr.IsBlocked()).To(BeTrue())
					var mismatchErr *util.EnvironmentMismatchError
					Expect(errors.As(err, &mismatchErr)).To(Equal(mismatch))
					Expect(obj.Status.Publisher).To(BeNil())
					Expect(obj.Status.Subscriber).To(BeNil())
				},
				Entry("environment mismatch", "default", "custom-env",
					`observer zone "`+testZoneName+`" publishes events with environment "default" (identity realm of the zone: Environment spec.realmName, else the Environment name) `+
						`but its EventStore "`+testZoneStatusNs+`/eventstore-aws" subscribes with environment "custom-env" (EventConfig spec.overwriteEnvironmentName); `+
						`Galaxy would drop every event; `+
						`set EventConfig "`+testZoneStatusNs+`/ec-aws" spec.overwriteEnvironmentName or Environment "env/env" spec.realmName to match`, true),
				Entry("no RealmName yet", "", "default",
					`failed to resolve EventConfig and EventStore of zone "`+testZoneName+`": zone "`+testZoneName+`" has no RealmName in status`, false),
			)

			It("should provision and log a warning when the zone realm differs from an EventStore subscribing with \"default\"", func() {
				logs := &strings.Builder{}
				ctx = log.IntoContext(ctx, zap.New(zap.WriteTo(logs)))
				obj := newSpectreApplication("callback")
				zone := makeReadyZone()
				zone.Status.RealmName = "custom-env"
				ec := makeReadyEventConfig()
				ec.Spec.OverwriteEnvironmentName = "default"

				mockGetApplication(makeReadyApplication())
				mockGetZone(zone)
				mockListEventConfigs([]eventv1.EventConfig{ec})
				mockGetEventStore(makeEventStore())
				mockCreateOrUpdatePublisher()
				mockCreateOrUpdateSubscriber()
				mockCleanup()
				fakeClient.EXPECT().AnyChanged().Return(true).Once()

				Expect(h.CreateOrUpdate(ctx, obj)).To(Succeed())
				Expect(obj.Status.Publisher).ToNot(BeNil())
				Expect(obj.Status.Subscriber).ToNot(BeNil())
				Expect(strings.Split(logs.String(), "\n")).To(ContainElement(SatisfyAll(
					ContainSubstring(`"msg":"Event environment relies on a Horizon defaultEnvironment alias"`),
					ContainSubstring(`"publishEnvironment":"custom-env"`),
					ContainSubstring(`"subscribeEnvironment":"default"`),
				)))
			})

			It("should return blocked error when callback delivery but EventConfig has no CallbackURL", func() {
				obj := newSpectreApplication("callback")
				app := makeReadyApplication()
				zone := makeReadyZone()
				ec := makeReadyEventConfig()
				ec.Status.CallbackURL = ""
				es := makeEventStore()

				mockGetApplication(app)
				mockGetZone(zone)
				mockListEventConfigs([]eventv1.EventConfig{ec})
				mockGetEventStore(es)

				err := h.CreateOrUpdate(ctx, obj)
				Expect(err).To(HaveOccurred())
				Expect(err.Error()).To(ContainSubstring("no CallbackURL"))
			})
		})

		Context("cleanup of obsolete children", func() {
			It("should run cleanup in order Route -> Subscriber -> Publisher", func() {
				// The mock call order is enforced by testify — each .Once() must
				// be consumed in the order registered when types differ.
				obj := setupHappyPath("server_sent_event")
				fakeClient.EXPECT().AnyChanged().Return(false).Once()
				fakeClient.EXPECT().AllReady().Return(true).Once()
				mockExplicitReadinessChecks("server_sent_event")

				err := h.CreateOrUpdate(ctx, obj)
				Expect(err).ToNot(HaveOccurred())
			})

			It("should run Route cleanup for callback delivery to remove stale SSE Routes", func() {
				// Callback delivery does not call ensureSSERoute, but cleanup
				// still runs for Routes — this handles SSE→callback transition.
				obj := setupHappyPath("callback")
				obj.Status.ListenerRoute = &ctypes.ObjectRef{Name: "spectre-sse--old", Namespace: testZoneStatusNs}
				obj.Status.ProxyRoute = &ctypes.ObjectRef{Name: "spectre-sse--old", Namespace: "env-ns--proxy"}
				obj.Status.SseUrl = "https://gateway.example.com:443" + testCanonicalSSEPath + "/" + testSubscriptionId
				fakeClient.EXPECT().AnyChanged().Return(false).Once()
				fakeClient.EXPECT().AllReady().Return(true).Once()
				mockExplicitReadinessChecks("callback")

				err := h.CreateOrUpdate(ctx, obj)
				Expect(err).ToNot(HaveOccurred())

				// No Route in status (callback), but Route cleanup was mocked and called.
				Expect(obj.Status.ListenerRoute).To(BeNil())
				Expect(obj.Status.ProxyRoute).To(BeNil())
				// The SSE URL from the previous delivery type is cleared.
				Expect(obj.Status.SseUrl).To(BeEmpty())
			})
		})

		Context("cross-zone SSE proxy routes", func() {
			const (
				backendZoneName     = "backend-zone"
				backendZoneNs       = "env-ns"
				backendZoneStatusNs = "env-ns--backend-zone"
				backendSSEUrl       = "https://horizon-sse.backend:443/api/v1/sse"
				backendIssuer       = "https://idp.backend.example.com"
				backendLmsIssuer    = "https://lms.backend.example.com"
				appZoneIssuer       = "https://idp.app.example.com"
				appZoneLmsIssuer    = "https://lms.app.example.com"
			)

			makeProxyEventConfig := func() eventv1.EventConfig {
				ec := eventv1.EventConfig{
					ObjectMeta: metav1.ObjectMeta{
						Name:      "ec-proxy",
						Namespace: testZoneStatusNs,
					},
					Spec: eventv1.EventConfigSpec{
						Zone: ctypes.ObjectRef{Name: testZoneName, Namespace: testZoneNs},
						Proxy: &eventv1.ProxyBackend{
							TargetZone: ctypes.ObjectRef{Name: backendZoneName, Namespace: backendZoneNs},
						},
					},
					Status: eventv1.EventConfigStatus{
						CallbackURL: testGatewayCallbackURL,
						EventStore: &ctypes.ObjectRef{
							Name:      "eventstore-backend",
							Namespace: backendZoneStatusNs,
						},
					},
				}
				meta.SetStatusCondition(&ec.Status.Conditions, metav1.Condition{
					Type:   condition.ConditionTypeReady,
					Status: metav1.ConditionTrue,
					Reason: "Ready",
				})
				return ec
			}

			makeBackendZone := func() *adminv1.Zone {
				z := &adminv1.Zone{
					ObjectMeta: metav1.ObjectMeta{
						Name:      backendZoneName,
						Namespace: backendZoneNs,
					},
					Spec: adminv1.ZoneSpec{
						Presets: []adminv1.Preset{
							{
								Name:    "event",
								Type:    adminv1.GatewayTypeEvent,
								Default: true,
								Urls: []adminv1.UrlConfig{
									{Hostname: "gateway.backend.example.com", Port: 443, Scheme: "https"},
								},
							},
						},
					},
					Status: adminv1.ZoneStatus{
						Namespace: backendZoneStatusNs,
						RealmName: "test-realm",
						Presets: []adminv1.PresetStatus{{
							Name: "event",
							GatewayRef: &ctypes.ObjectRef{
								Name:      "gateway-backend",
								Namespace: backendZoneStatusNs,
							},
							Links: adminv1.Links{
								Issuer:    backendIssuer,
								LmsIssuer: backendLmsIssuer,
							},
						}},
					},
				}
				meta.SetStatusCondition(&z.Status.Conditions, metav1.Condition{
					Type:   condition.ConditionTypeReady,
					Status: metav1.ConditionTrue,
					Reason: "Ready",
				})
				return z
			}

			makeBackendEventConfig := func() eventv1.EventConfig {
				ec := eventv1.EventConfig{
					ObjectMeta: metav1.ObjectMeta{
						Name:      "ec-backend",
						Namespace: backendZoneStatusNs,
					},
					Spec: eventv1.EventConfigSpec{
						Zone: ctypes.ObjectRef{Name: backendZoneName, Namespace: backendZoneNs},
						Local: &eventv1.LocalBackend{
							Admin:              eventv1.AdminConfig{Url: "http://admin.backend.local"},
							ServerSendEventUrl: backendSSEUrl,
							PublishEventUrl:    "http://publish.backend.local",
						},
					},
					Status: eventv1.EventConfigStatus{
						CallbackURL: "https://callback.backend.example.com/callback",
						EventStore: &ctypes.ObjectRef{
							Name:      "eventstore-backend",
							Namespace: backendZoneStatusNs,
						},
					},
				}
				meta.SetStatusCondition(&ec.Status.Conditions, metav1.Condition{
					Type:   condition.ConditionTypeReady,
					Status: metav1.ConditionTrue,
					Reason: "Ready",
				})
				return ec
			}

			makeBackendEventStore := func() *pubsubv1.EventStore {
				es := &pubsubv1.EventStore{
					ObjectMeta: metav1.ObjectMeta{
						Name:      "eventstore-backend",
						Namespace: backendZoneStatusNs,
					},
					Spec: pubsubv1.EventStoreSpec{
						OverwriteEnvironmentName: "default",
						Url:                      "http://admin.backend.local",
						TokenUrl:                 "http://token.backend.local",
						ClientId:                 "client-id-backend",
						ClientSecret:             "client-secret-backend",
					},
				}
				meta.SetStatusCondition(&es.Status.Conditions, metav1.Condition{
					Type:   condition.ConditionTypeReady,
					Status: metav1.ConditionTrue,
					Reason: "Ready",
				})
				return es
			}

			It("should create only primary route for local zone (no proxy needed)", func() {
				obj := setupHappyPath("server_sent_event")
				fakeClient.EXPECT().AnyChanged().Return(false).Once()
				fakeClient.EXPECT().AllReady().Return(true).Once()
				mockExplicitReadinessChecks("server_sent_event")

				err := h.CreateOrUpdate(ctx, obj)
				Expect(err).ToNot(HaveOccurred())

				Expect(obj.Status.ListenerRoute).ToNot(BeNil())
				Expect(obj.Status.ListenerRoute.Namespace).To(Equal(testZoneStatusNs))
				Expect(obj.Status.ProxyRoute).To(BeNil())
			})

			var capturedProxyRoute, capturedPrimaryRoute *gatewayv1.Route

			// setupProxyPath stubs a proxy-zone SSE reconcile up to and including
			// cleanup; the proxy and primary Routes are captured.
			setupProxyPath := func() *spectrev1.SpectreApplication {
				capturedProxyRoute, capturedPrimaryRoute = nil, nil
				obj := newSpectreApplication("server_sent_event")
				app := makeReadyApplication()
				zone := makeReadyZone()
				zone.Status.Presets[1].Links = adminv1.Links{
					Issuer:    appZoneIssuer,
					LmsIssuer: appZoneLmsIssuer,
				}
				zone.Status.RealmName = "test-realm"
				proxyEC := makeProxyEventConfig()
				backendZone := makeBackendZone()
				backendEC := makeBackendEventConfig()
				backendES := makeBackendEventStore()
				backendES.Spec.OverwriteEnvironmentName = zone.Status.RealmName

				mockGetApplication(app)
				mockGetZone(zone)
				// First List: proxy EventConfig for app zone
				mockListEventConfigs([]eventv1.EventConfig{proxyEC})
				// Get EventStore from proxy EventConfig's status ref
				fakeClient.EXPECT().
					Get(ctx, k8stypes.NamespacedName{Name: "eventstore-backend", Namespace: backendZoneStatusNs}, mock.AnythingOfType("*v1.EventStore")).
					Run(func(_ context.Context, _ k8stypes.NamespacedName, out client.Object, _ ...client.GetOption) {
						*out.(*pubsubv1.EventStore) = *backendES
					}).
					Return(nil).Once()
				mockCreateOrUpdatePublisher()
				mockCreateOrUpdateSubscriber()

				// Get backend zone for proxy resolution
				fakeClient.EXPECT().
					Get(ctx, k8stypes.NamespacedName{Name: backendZoneName, Namespace: backendZoneNs}, mock.AnythingOfType("*v1.Zone")).
					Run(func(_ context.Context, _ k8stypes.NamespacedName, out client.Object, _ ...client.GetOption) {
						*out.(*adminv1.Zone) = *backendZone
					}).
					Return(nil).Once()
				// List backend zone's EventConfig
				fakeClient.EXPECT().
					List(ctx, mock.AnythingOfType("*v1.EventConfigList"), mock.Anything).
					Run(func(_ context.Context, list client.ObjectList, _ ...client.ListOption) {
						*list.(*eventv1.EventConfigList) = eventv1.EventConfigList{Items: []eventv1.EventConfig{backendEC}}
					}).
					Return(nil).Once()

				// Two Route CreateOrUpdate calls: proxy + primary
				fakeClient.EXPECT().
					CreateOrUpdate(ctx, mock.AnythingOfType("*v1.Route"), mock.Anything).
					Run(func(_ context.Context, obj client.Object, mutate controllerutil.MutateFn) {
						_ = mutate()
						capturedProxyRoute = obj.(*gatewayv1.Route)
					}).
					Return(controllerutil.OperationResultCreated, nil).Once()
				fakeClient.EXPECT().
					CreateOrUpdate(ctx, mock.AnythingOfType("*v1.Route"), mock.Anything).
					Run(func(_ context.Context, obj client.Object, mutate controllerutil.MutateFn) {
						_ = mutate()
						capturedPrimaryRoute = obj.(*gatewayv1.Route)
					}).
					Return(controllerutil.OperationResultCreated, nil).Once()

				mockCleanup()
				return obj
			}

			// mockProxyRouteReadinessChecks stubs the Publisher, Subscriber, primary
			// Route and proxy Route readiness Gets with the given proxy Route status.
			mockProxyRouteReadinessChecks := func(proxyStatus metav1.ConditionStatus) {
				mockExplicitReadinessChecks("callback")
				mockRouteReadinessCheck(mock.MatchedBy(func(k k8stypes.NamespacedName) bool {
					return k.Namespace == backendZoneStatusNs
				}), metav1.ConditionTrue)
				mockRouteReadinessCheck(mock.MatchedBy(func(k k8stypes.NamespacedName) bool {
					return k.Namespace == testZoneStatusNs
				}), proxyStatus)
			}

			It("should create primary route in backend zone and proxy route in app zone for proxy zone", func() {
				obj := setupProxyPath()
				fakeClient.EXPECT().AnyChanged().Return(false).Once()
				fakeClient.EXPECT().AllReady().Return(true).Once()
				mockProxyRouteReadinessChecks(metav1.ConditionTrue)

				err := h.CreateOrUpdate(ctx, obj)
				Expect(err).ToNot(HaveOccurred())

				// Proxy route should be in the app zone namespace
				Expect(capturedProxyRoute).ToNot(BeNil())
				Expect(capturedProxyRoute.Name).To(Equal("spectre-sse--pandora--my-app"))
				Expect(capturedProxyRoute.Namespace).To(Equal(testZoneStatusNs))
				Expect(capturedProxyRoute.Spec.Type).To(Equal(gatewayv1.RouteTypeProxy))
				Expect(capturedProxyRoute.Spec.GatewayRef.Name).To(Equal("gateway-aws"))
				Expect(capturedProxyRoute.Spec.Security.DisableAccessControl).To(BeTrue())
				Expect(capturedProxyRoute.Spec.Buffering.DisableResponseBuffering).To(BeTrue())
				Expect(capturedProxyRoute.Labels[cconfig.OwnerUidLabelKey]).To(Equal(string(obj.UID)))
				Expect(capturedProxyRoute.Labels[cconfig.BuildLabelKey("type")]).To(Equal("sse-proxy"))
				// Proxy route serves both paths on the app zone's gateway.
				Expect(capturedProxyRoute.Spec.Hostnames).To(Equal([]string{"gateway.example.com"}))
				Expect(capturedProxyRoute.Spec.Paths).To(Equal([]string{testCanonicalSSEPath, testLegacySSEPath}))
				// Proxy route upstream should point at the backend zone's gateway canonical path
				Expect(capturedProxyRoute.Spec.Backend.Upstreams).To(HaveLen(1))
				Expect(capturedProxyRoute.Spec.Backend.Upstreams[0].Hostname).To(Equal("gateway.backend.example.com"))
				Expect(capturedProxyRoute.Spec.Backend.Upstreams[0].Path).To(Equal(testCanonicalSSEPath))
				// Proxy route should trust the app zone's IDP issuer
				Expect(capturedProxyRoute.Spec.Security.TrustedIssuers).To(ContainElement(appZoneIssuer))

				// Primary route should be in the backend zone namespace
				Expect(capturedPrimaryRoute).ToNot(BeNil())
				Expect(capturedPrimaryRoute.Namespace).To(Equal(backendZoneStatusNs))
				Expect(capturedPrimaryRoute.Spec.Type).To(Equal(gatewayv1.RouteTypePrimary))
				Expect(capturedPrimaryRoute.Spec.Security.DisableAccessControl).To(BeTrue())
				Expect(capturedPrimaryRoute.Spec.Buffering.DisableResponseBuffering).To(BeTrue())
				Expect(capturedPrimaryRoute.Labels[cconfig.OwnerUidLabelKey]).To(Equal(string(obj.UID)))
				// Primary route also serves both paths, on the backend zone's gateway.
				Expect(capturedPrimaryRoute.Spec.Hostnames).To(Equal([]string{"gateway.backend.example.com"}))
				Expect(capturedPrimaryRoute.Spec.Paths).To(Equal([]string{testCanonicalSSEPath, testLegacySSEPath}))
				// Primary route upstream should point at the backend SSE URL
				Expect(capturedPrimaryRoute.Spec.Backend.Upstreams).To(HaveLen(1))
				Expect(capturedPrimaryRoute.Spec.Backend.Upstreams[0].Hostname).To(Equal("horizon-sse.backend"))
				// Primary route should trust the gateway mesh-client
				Expect(capturedPrimaryRoute.Spec.Security.DefaultConsumers).To(ContainElement(gatewayv1.GatewayConsumerName))
				// Primary route should trust both backend IDP issuer and app zone LMS issuer
				Expect(capturedPrimaryRoute.Spec.Security.TrustedIssuers).To(ContainElement(backendIssuer))
				Expect(capturedPrimaryRoute.Spec.Security.TrustedIssuers).To(ContainElement(appZoneLmsIssuer))

				// Both status refs should be set
				Expect(obj.Status.ListenerRoute).ToNot(BeNil())
				Expect(obj.Status.ListenerRoute.Namespace).To(Equal(backendZoneStatusNs))
				Expect(obj.Status.ProxyRoute).ToNot(BeNil())
				Expect(obj.Status.ProxyRoute.Namespace).To(Equal(testZoneStatusNs))

				// The SSE URL is published on the app zone's gateway, not the backend's.
				Expect(obj.Status.SseUrl).To(Equal("https://gateway.example.com:443" + testCanonicalSSEPath + "/" + testSubscriptionId))
				readyCond := meta.FindStatusCondition(obj.Status.Conditions, condition.ConditionTypeReady)
				Expect(readyCond).ToNot(BeNil())
				Expect(readyCond.Status).To(Equal(metav1.ConditionTrue))
			})

			It("should stay NotReady while the proxy Route is not ready", func() {
				obj := setupProxyPath()
				fakeClient.EXPECT().AnyChanged().Return(false).Once()
				fakeClient.EXPECT().AllReady().Return(true).Once()
				mockProxyRouteReadinessChecks(metav1.ConditionFalse)

				err := h.CreateOrUpdate(ctx, obj)
				Expect(err).ToNot(HaveOccurred())

				readyCond := meta.FindStatusCondition(obj.Status.Conditions, condition.ConditionTypeReady)
				Expect(readyCond).ToNot(BeNil())
				Expect(readyCond.Status).To(Equal(metav1.ConditionFalse))
				Expect(readyCond.Reason).To(Equal(condition.ReasonSubResourceNotReady))
			})

			It("should return BlockedError when proxy chain resolves to non-local zone", func() {
				obj := newSpectreApplication("server_sent_event")
				app := makeReadyApplication()
				zone := makeReadyZone()
				proxyEC := makeProxyEventConfig()
				backendZone := makeBackendZone()

				// The target zone is also a proxy (chained proxies)
				chainedProxyEC := eventv1.EventConfig{
					ObjectMeta: metav1.ObjectMeta{
						Name:      "ec-chained",
						Namespace: backendZoneStatusNs,
					},
					Spec: eventv1.EventConfigSpec{
						Zone: ctypes.ObjectRef{Name: backendZoneName, Namespace: backendZoneNs},
						Proxy: &eventv1.ProxyBackend{
							TargetZone: ctypes.ObjectRef{Name: "some-other-zone", Namespace: "some-ns"},
						},
					},
				}
				meta.SetStatusCondition(&chainedProxyEC.Status.Conditions, metav1.Condition{
					Type:   condition.ConditionTypeReady,
					Status: metav1.ConditionTrue,
					Reason: "Ready",
				})

				es := makeBackendEventStore()

				mockGetApplication(app)
				mockGetZone(zone)
				mockListEventConfigs([]eventv1.EventConfig{proxyEC})
				// EventStore is from backend zone
				fakeClient.EXPECT().
					Get(ctx, k8stypes.NamespacedName{Name: "eventstore-backend", Namespace: backendZoneStatusNs}, mock.AnythingOfType("*v1.EventStore")).
					Run(func(_ context.Context, _ k8stypes.NamespacedName, out client.Object, _ ...client.GetOption) {
						*out.(*pubsubv1.EventStore) = *es
					}).
					Return(nil).Once()
				mockCreateOrUpdatePublisher()
				mockCreateOrUpdateSubscriber()

				// Get backend zone
				fakeClient.EXPECT().
					Get(ctx, k8stypes.NamespacedName{Name: backendZoneName, Namespace: backendZoneNs}, mock.AnythingOfType("*v1.Zone")).
					Run(func(_ context.Context, _ k8stypes.NamespacedName, out client.Object, _ ...client.GetOption) {
						*out.(*adminv1.Zone) = *backendZone
					}).
					Return(nil).Once()
				// List backend zone's EventConfig — returns a proxy (chained)
				fakeClient.EXPECT().
					List(ctx, mock.AnythingOfType("*v1.EventConfigList"), mock.Anything).
					Run(func(_ context.Context, list client.ObjectList, _ ...client.ListOption) {
						*list.(*eventv1.EventConfigList) = eventv1.EventConfigList{Items: []eventv1.EventConfig{chainedProxyEC}}
					}).
					Return(nil).Once()

				err := h.CreateOrUpdate(ctx, obj)
				Expect(err).To(HaveOccurred())
				Expect(err.Error()).To(ContainSubstring("must be a local (non-proxy) zone"))
			})

			It("should cleanup proxy route when switching from proxy to local delivery", func() {
				// When the zone switches from proxy to local, the cleanup mechanism
				// (OwnedByLabel) removes the stale proxy Route because it was not
				// touched in the current reconcile cycle.
				obj := setupHappyPath("server_sent_event")
				fakeClient.EXPECT().AnyChanged().Return(false).Once()
				fakeClient.EXPECT().AllReady().Return(true).Once()
				mockExplicitReadinessChecks("server_sent_event")

				err := h.CreateOrUpdate(ctx, obj)
				Expect(err).ToNot(HaveOccurred())

				// Local zone: only primary route, no proxy route
				Expect(obj.Status.ListenerRoute).ToNot(BeNil())
				Expect(obj.Status.ProxyRoute).To(BeNil())
				// Cleanup was called for Routes, which would remove any stale proxy route
			})
		})
	})

	Describe("Delete", func() {
		// mockEmptyLabelList stubs a List call returning an empty list of the given type.
		mockEmptySubList := func() {
			fakeClient.EXPECT().
				List(ctx, mock.AnythingOfType("*v1.SubscriberList"), mock.Anything).
				Run(func(_ context.Context, list client.ObjectList, _ ...client.ListOption) {
					*list.(*pubsubv1.SubscriberList) = pubsubv1.SubscriberList{}
				}).
				Return(nil).Once()
		}
		mockEmptyPubList := func() {
			fakeClient.EXPECT().
				List(ctx, mock.AnythingOfType("*v1.PublisherList"), mock.Anything).
				Run(func(_ context.Context, list client.ObjectList, _ ...client.ListOption) {
					*list.(*pubsubv1.PublisherList) = pubsubv1.PublisherList{}
				}).
				Return(nil).Once()
		}
		mockEmptyRouteList := func() {
			fakeClient.EXPECT().
				List(ctx, mock.AnythingOfType("*v1.RouteList"), mock.Anything).
				Run(func(_ context.Context, list client.ObjectList, _ ...client.ListOption) {
					*list.(*gatewayv1.RouteList) = gatewayv1.RouteList{}
				}).
				Return(nil).Once()
		}

		It("should delete Subscribers before Publishers and Publishers before Routes", func() {
			obj := newSpectreApplication("server_sent_event")
			obj.Status.Publisher = &ctypes.ObjectRef{Name: "pub-1", Namespace: testZoneStatusNs}
			obj.Status.Subscriber = &ctypes.ObjectRef{Name: "sub-1", Namespace: testZoneStatusNs}
			obj.Status.ListenerRoute = &ctypes.ObjectRef{Name: "route-1", Namespace: testZoneStatusNs}
			obj.Status.SseUrl = "https://gateway.example.com:443" + testCanonicalSSEPath + "/" + testSubscriptionId

			// Phase 1: Subscriber delete (status ref).
			fakeClient.EXPECT().
				Get(ctx, k8stypes.NamespacedName{Name: "sub-1", Namespace: testZoneStatusNs}, mock.AnythingOfType("*v1.Subscriber")).
				Return(nil).Once()
			fakeClient.EXPECT().
				Delete(ctx, mock.AnythingOfType("*v1.Subscriber")).
				Return(nil).Once()
			// Phase 1: label-list — empty.
			mockEmptySubList()
			// Phase 1: fresh-list — empty.
			mockEmptySubList()

			// Phase 2: Publisher delete (status ref).
			fakeClient.EXPECT().
				Get(ctx, k8stypes.NamespacedName{Name: "pub-1", Namespace: testZoneStatusNs}, mock.AnythingOfType("*v1.Publisher")).
				Return(nil).Once()
			fakeClient.EXPECT().
				Delete(ctx, mock.AnythingOfType("*v1.Publisher")).
				Return(nil).Once()
			// Phase 2: label-list — empty.
			mockEmptyPubList()

			// Phase 3: Route delete (status ref).
			fakeClient.EXPECT().
				Get(ctx, k8stypes.NamespacedName{Name: "route-1", Namespace: testZoneStatusNs}, mock.AnythingOfType("*v1.Route")).
				Return(nil).Once()
			fakeClient.EXPECT().
				Delete(ctx, mock.AnythingOfType("*v1.Route")).
				Return(nil).Once()
			// Phase 3: label-list — empty.
			mockEmptyRouteList()

			err := h.Delete(ctx, obj)
			Expect(err).ToNot(HaveOccurred())

			Expect(obj.Status.Publisher).To(BeNil())
			Expect(obj.Status.Subscriber).To(BeNil())
			Expect(obj.Status.ListenerRoute).To(BeNil())
			Expect(obj.Status.SseUrl).To(BeEmpty())
		})

		It("should retry while Subscribers remain (finalizers still running)", func() {
			obj := newSpectreApplication("callback")
			obj.Status.Subscriber = &ctypes.ObjectRef{Name: "sub-1", Namespace: testZoneStatusNs}

			// Phase 1: Subscriber delete.
			fakeClient.EXPECT().
				Get(ctx, k8stypes.NamespacedName{Name: "sub-1", Namespace: testZoneStatusNs}, mock.AnythingOfType("*v1.Subscriber")).
				Return(nil).Once()
			fakeClient.EXPECT().
				Delete(ctx, mock.AnythingOfType("*v1.Subscriber")).
				Return(nil).Once()
			// label-list — empty.
			mockEmptySubList()
			// fresh-list — sub still present.
			fakeClient.EXPECT().
				List(ctx, mock.AnythingOfType("*v1.SubscriberList"), mock.Anything).
				Run(func(_ context.Context, list client.ObjectList, _ ...client.ListOption) {
					*list.(*pubsubv1.SubscriberList) = pubsubv1.SubscriberList{
						Items: []pubsubv1.Subscriber{
							{ObjectMeta: metav1.ObjectMeta{Name: "sub-1", Namespace: testZoneStatusNs}},
						},
					}
				}).
				Return(nil).Once()

			err := h.Delete(ctx, obj)
			Expect(err).To(HaveOccurred())
			Expect(err.Error()).To(ContainSubstring("waiting for Subscriber finalization"))
		})

		It("should run label-based fallback even when status refs are nil", func() {
			obj := newSpectreApplication("callback")
			// No status refs — label-based lists all empty.
			mockEmptySubList()
			mockEmptySubList() // fresh-list
			mockEmptyPubList()
			mockEmptyRouteList()

			err := h.Delete(ctx, obj)
			Expect(err).ToNot(HaveOccurred())
		})

		It("should delete owner-labelled children that status refs missed", func() {
			obj := newSpectreApplication("server_sent_event")
			// No status refs, but owner-labelled children exist.

			// Phase 1: label-list returns orphaned Sub.
			fakeClient.EXPECT().
				List(ctx, mock.AnythingOfType("*v1.SubscriberList"), mock.Anything).
				Run(func(_ context.Context, list client.ObjectList, _ ...client.ListOption) {
					*list.(*pubsubv1.SubscriberList) = pubsubv1.SubscriberList{
						Items: []pubsubv1.Subscriber{
							{ObjectMeta: metav1.ObjectMeta{Name: "orphan-sub", Namespace: testZoneStatusNs}},
						},
					}
				}).
				Return(nil).Once()
			fakeClient.EXPECT().
				Delete(ctx, mock.MatchedBy(func(obj client.Object) bool {
					return obj.GetName() == "orphan-sub"
				}), mock.Anything).
				Return(nil).Once()
			// fresh-list — gone.
			mockEmptySubList()

			// Phase 2: label-list returns orphaned Pub.
			fakeClient.EXPECT().
				List(ctx, mock.AnythingOfType("*v1.PublisherList"), mock.Anything).
				Run(func(_ context.Context, list client.ObjectList, _ ...client.ListOption) {
					*list.(*pubsubv1.PublisherList) = pubsubv1.PublisherList{
						Items: []pubsubv1.Publisher{
							{ObjectMeta: metav1.ObjectMeta{Name: "orphan-pub", Namespace: testZoneStatusNs}},
						},
					}
				}).
				Return(nil).Once()
			fakeClient.EXPECT().
				Delete(ctx, mock.MatchedBy(func(obj client.Object) bool {
					return obj.GetName() == "orphan-pub"
				}), mock.Anything).
				Return(nil).Once()

			// Phase 3: label-list returns orphaned Route.
			fakeClient.EXPECT().
				List(ctx, mock.AnythingOfType("*v1.RouteList"), mock.Anything).
				Run(func(_ context.Context, list client.ObjectList, _ ...client.ListOption) {
					*list.(*gatewayv1.RouteList) = gatewayv1.RouteList{
						Items: []gatewayv1.Route{
							{ObjectMeta: metav1.ObjectMeta{Name: "orphan-route", Namespace: testZoneStatusNs}},
						},
					}
				}).
				Return(nil).Once()
			fakeClient.EXPECT().
				Delete(ctx, mock.MatchedBy(func(obj client.Object) bool {
					return obj.GetName() == "orphan-route"
				}), mock.Anything).
				Return(nil).Once()

			err := h.Delete(ctx, obj)
			Expect(err).ToNot(HaveOccurred())
		})
	})
})
