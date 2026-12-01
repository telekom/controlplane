// SPDX-FileCopyrightText: 2026 Deutsche Telekom IT GmbH
//
// SPDX-License-Identifier: Apache-2.0

package controller

import (
	"context"
	"errors"
	"sync"
	"time"

	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	toolscache "k8s.io/client-go/tools/cache"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	metricsserver "sigs.k8s.io/controller-runtime/pkg/metrics/server"

	applicationv1 "github.com/telekom/controlplane/application/api/v1"
	approvalv1 "github.com/telekom/controlplane/approval/api/v1"
	cconfig "github.com/telekom/controlplane/common/pkg/config"
	ctypes "github.com/telekom/controlplane/common/pkg/types"
	gatewayv1 "github.com/telekom/controlplane/gateway/api/v1"
	pubsubv1 "github.com/telekom/controlplane/pubsub/api/v1"
	spectrev1 "github.com/telekom/controlplane/spectre/api/v1"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
)

const cacheNs = "cache-filter-ns"

var isController = true

func cacheSubscriber(name string, lbls map[string]string, owners ...metav1.OwnerReference) *pubsubv1.Subscriber {
	return &pubsubv1.Subscriber{
		ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: cacheNs, Labels: lbls, OwnerReferences: owners},
		Spec: pubsubv1.SubscriberSpec{
			Publisher:    ctypes.ObjectRef{Name: "pub", Namespace: cacheNs},
			SubscriberId: name,
			Delivery:     pubsubv1.SubscriptionDelivery{Type: "ServerSentEvent", Payload: "Data"},
		},
	}
}

func cachePublisher(name string) *pubsubv1.Publisher {
	return &pubsubv1.Publisher{
		ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: cacheNs},
		Spec: pubsubv1.PublisherSpec{
			EventStore:  ctypes.ObjectRef{Name: "store", Namespace: cacheNs},
			EventType:   "de.telekom.cache.v1",
			PublisherId: name,
		},
	}
}

func cacheRoute(name string) *gatewayv1.Route {
	return &gatewayv1.Route{
		ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: cacheNs},
		Spec: gatewayv1.RouteSpec{
			GatewayRef: ctypes.ObjectRef{Name: "gw", Namespace: cacheNs},
			Type:       gatewayv1.RouteTypePrimary,
			Paths:      []string{"/cache/" + name},
			Backend: gatewayv1.Backend{Upstreams: []gatewayv1.Upstream{
				{Scheme: "https", Hostname: "example.com", Port: 443, Path: "/x"},
			}},
		},
	}
}

func cacheApplication(name string) *applicationv1.Application {
	return &applicationv1.Application{
		ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: cacheNs},
		Spec: applicationv1.ApplicationSpec{
			Team:      "team",
			TeamEmail: "team@test.com",
			Secret:    "secret",
			Zone:      ctypes.ObjectRef{Name: "zone", Namespace: cacheNs},
		},
	}
}

// eventRecorder collects the names of objects a watch was triggered for.
type eventRecorder struct {
	mu    sync.Mutex
	names map[string]struct{}
}

func (e *eventRecorder) record(o interface{}) {
	obj, ok := o.(client.Object)
	if !ok {
		return
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	e.names[obj.GetName()] = struct{}{}
}

func (e *eventRecorder) seen(name string) bool {
	e.mu.Lock()
	defer e.mu.Unlock()
	_, ok := e.names[name]
	return ok
}

// failingWriter makes every patch fail.
type failingWriter struct{ client.Client }

func (f failingWriter) Patch(context.Context, client.Object, client.Patch, ...client.PatchOption) error {
	return errors.New("injected patch failure")
}

var _ = Describe("Filtered cache and relabel", Ordered, func() {
	var (
		filteredMgr ctrl.Manager
		mgrCancel   context.CancelFunc
		recorder    *eventRecorder
	)

	BeforeAll(func() {
		ns := &corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: cacheNs}}
		Expect(client.IgnoreAlreadyExists(directClient.Create(ctx, ns))).To(Succeed())
	})

	AfterAll(func() {
		if mgrCancel != nil {
			mgrCancel()
		}
	})

	It("filters exactly ApprovalRequest, Approval, RouteListener and Subscriber", func() {
		opts, err := CacheOptions()
		Expect(err).NotTo(HaveOccurred())
		var kinds []string
		for obj, by := range opts.ByObject {
			Expect(by.Label.String()).To(Equal(cconfig.DomainLabelKey + "=spectre"))
			switch obj.(type) {
			case *approvalv1.ApprovalRequest:
				kinds = append(kinds, "ApprovalRequest")
			case *approvalv1.Approval:
				kinds = append(kinds, "Approval")
			case *gatewayv1.RouteListener:
				kinds = append(kinds, "RouteListener")
			case *pubsubv1.Subscriber:
				kinds = append(kinds, "Subscriber")
			default:
				Fail("unexpected filtered type")
			}
		}
		Expect(kinds).To(ConsistOf("ApprovalRequest", "Approval", "RouteListener", "Subscriber"))
	})

	Context("relabel before the cache is used", func() {
		var (
			ownedByRef   *pubsubv1.Subscriber
			ownedByLabel *pubsubv1.Subscriber
			foreign      *pubsubv1.Subscriber
			sa           *spectrev1.SpectreApplication
		)

		BeforeAll(func() {
			sa = &spectrev1.SpectreApplication{
				ObjectMeta: metav1.ObjectMeta{Name: "cache-sa", Namespace: cacheNs},
				Spec: spectrev1.SpectreApplicationSpec{
					Application: ctypes.TypedObjectRef{
						TypeMeta:  metav1.TypeMeta{Kind: "Application", APIVersion: "application.cp.ei.telekom.de/v1"},
						ObjectRef: ctypes.ObjectRef{Name: "cache-app", Namespace: cacheNs},
					},
					DeliveryType: "server_sent_event",
				},
			}
			Expect(directClient.Create(ctx, sa)).To(Succeed())

			ownedByRef = cacheSubscriber("owned-by-ref", nil, metav1.OwnerReference{
				APIVersion: spectrev1.GroupVersion.String(), Kind: "Listener",
				Name: "some-listener", UID: types.UID("11111111-1111-1111-1111-111111111111"),
				Controller: &isController,
			})
			ownedByLabel = cacheSubscriber("owned-by-label",
				map[string]string{cconfig.OwnerUidLabelKey: string(sa.UID)})
			foreign = cacheSubscriber("foreign",
				map[string]string{cconfig.OwnerUidLabelKey: "22222222-2222-2222-2222-222222222222"})
			for _, s := range []*pubsubv1.Subscriber{ownedByRef, ownedByLabel, foreign} {
				Expect(directClient.Create(ctx, s)).To(Succeed())
			}
		})

		It("blocks startup when relabelling fails", func() {
			err := RelabelSpectreChildren(ctx, directClient, failingWriter{directClient})
			Expect(err).To(MatchError(ContainSubstring("injected patch failure")))
		})

		It("relabels Spectre-owned children and leaves foreign objects untouched", func() {
			foreignBefore := &pubsubv1.Subscriber{}
			Expect(directClient.Get(ctx, client.ObjectKeyFromObject(foreign), foreignBefore)).To(Succeed())

			Expect(RelabelSpectreChildren(ctx, directClient, directClient)).To(Succeed())
			// Idempotent.
			Expect(RelabelSpectreChildren(ctx, directClient, directClient)).To(Succeed())

			for _, s := range []*pubsubv1.Subscriber{ownedByRef, ownedByLabel} {
				got := &pubsubv1.Subscriber{}
				Expect(directClient.Get(ctx, client.ObjectKeyFromObject(s), got)).To(Succeed())
				Expect(got.Labels).To(HaveKeyWithValue(cconfig.DomainLabelKey, "spectre"))
			}
			foreignAfter := &pubsubv1.Subscriber{}
			Expect(directClient.Get(ctx, client.ObjectKeyFromObject(foreign), foreignAfter)).To(Succeed())
			Expect(foreignAfter.Labels).NotTo(HaveKey(cconfig.DomainLabelKey))
			Expect(foreignAfter.ResourceVersion).To(Equal(foreignBefore.ResourceVersion))
		})
	})

	Context("manager with the production cache options", func() {
		BeforeAll(func() {
			opts, err := CacheOptions()
			Expect(err).NotTo(HaveOccurred())
			filteredMgr, err = ctrl.NewManager(cfg, ctrl.Options{
				Scheme:  testScheme,
				Cache:   opts,
				Metrics: metricsserver.Options{BindAddress: "0"},
			})
			Expect(err).NotTo(HaveOccurred())

			recorder = &eventRecorder{names: map[string]struct{}{}}
			for _, obj := range []client.Object{
				&gatewayv1.Route{}, &pubsubv1.Publisher{}, &applicationv1.Application{}, &pubsubv1.Subscriber{},
			} {
				inf, err := filteredMgr.GetCache().GetInformer(ctx, obj)
				Expect(err).NotTo(HaveOccurred())
				_, err = inf.AddEventHandler(toolscache.ResourceEventHandlerFuncs{
					AddFunc: func(o interface{}) { recorder.record(o) },
					UpdateFunc: func(_, n interface{}) {
						recorder.record(n)
					},
				})
				Expect(err).NotTo(HaveOccurred())
			}

			var mctx context.Context
			mctx, mgrCancel = context.WithCancel(ctx)
			go func() {
				defer GinkgoRecover()
				Expect(filteredMgr.Start(mctx)).To(Succeed())
			}()
			Expect(filteredMgr.GetCache().WaitForCacheSync(mctx)).To(BeTrue())
		})

		It("still sees unlabelled Routes, Publishers and Applications", func() {
			Expect(directClient.Create(ctx, cacheRoute("unlabelled-route"))).To(Succeed())
			Expect(directClient.Create(ctx, cachePublisher("unlabelled-pub"))).To(Succeed())
			Expect(directClient.Create(ctx, cacheApplication("unlabelled-app"))).To(Succeed())

			Eventually(func(g Gomega) {
				g.Expect(recorder.seen("unlabelled-route")).To(BeTrue())
				g.Expect(recorder.seen("unlabelled-pub")).To(BeTrue())
				g.Expect(recorder.seen("unlabelled-app")).To(BeTrue())
			}, 10*time.Second, 200*time.Millisecond).Should(Succeed())

			c := filteredMgr.GetClient()
			Expect(c.Get(ctx, types.NamespacedName{Name: "unlabelled-route", Namespace: cacheNs}, &gatewayv1.Route{})).To(Succeed())
			Expect(c.Get(ctx, types.NamespacedName{Name: "unlabelled-pub", Namespace: cacheNs}, &pubsubv1.Publisher{})).To(Succeed())
			Expect(c.Get(ctx, types.NamespacedName{Name: "unlabelled-app", Namespace: cacheNs}, &applicationv1.Application{})).To(Succeed())
		})

		It("only caches labelled Subscribers", func() {
			Eventually(func(g Gomega) {
				g.Expect(recorder.seen("owned-by-ref")).To(BeTrue())
			}, 10*time.Second, 200*time.Millisecond).Should(Succeed())
			Consistently(func() bool { return recorder.seen("foreign") }, 2*time.Second, 200*time.Millisecond).
				Should(BeFalse())

			list := &pubsubv1.SubscriberList{}
			Expect(filteredMgr.GetClient().List(ctx, list, client.InNamespace(cacheNs))).To(Succeed())
			var names []string
			for i := range list.Items {
				names = append(names, list.Items[i].Name)
			}
			Expect(names).To(ContainElements("owned-by-ref", "owned-by-label"))
			Expect(names).NotTo(ContainElement("foreign"))
		})
	})
})
