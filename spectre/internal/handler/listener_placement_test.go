// SPDX-FileCopyrightText: 2025 Deutsche Telekom IT GmbH
//
// SPDX-License-Identifier: Apache-2.0

package handler_test

import (
	"context"
	stderrors "errors"
	"fmt"
	"net/url"
	"reflect"
	"slices"
	"strings"
	"time"

	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	k8stypes "k8s.io/apimachinery/pkg/types"
	"k8s.io/client-go/tools/record"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"
	"sigs.k8s.io/controller-runtime/pkg/client/interceptor"
	"sigs.k8s.io/controller-runtime/pkg/controller/controllerutil"
	"sigs.k8s.io/controller-runtime/pkg/reconcile"

	adminv1 "github.com/telekom/controlplane/admin/api/v1"
	apiv1 "github.com/telekom/controlplane/api/api/v1"
	applicationv1 "github.com/telekom/controlplane/application/api/v1"
	approvalv1 "github.com/telekom/controlplane/approval/api/v1"
	"github.com/telekom/controlplane/approval/api/v1/builder"
	"github.com/telekom/controlplane/common/pkg/condition"
	cconfig "github.com/telekom/controlplane/common/pkg/config"
	cc "github.com/telekom/controlplane/common/pkg/controller"
	"github.com/telekom/controlplane/common/pkg/controller/index"
	"github.com/telekom/controlplane/common/pkg/errors/ctrlerrors"
	ctypes "github.com/telekom/controlplane/common/pkg/types"
	eventv1 "github.com/telekom/controlplane/event/api/v1"
	gatewayv1 "github.com/telekom/controlplane/gateway/api/v1"
	identityv1 "github.com/telekom/controlplane/identity/api/v1"
	pubsubv1 "github.com/telekom/controlplane/pubsub/api/v1"
	spectrev1 "github.com/telekom/controlplane/spectre/api/v1"
	"github.com/telekom/controlplane/spectre/internal/handler"
	"github.com/telekom/controlplane/spectre/internal/handler/util"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
)

// Placement specs drive the production Listener controller over a fake API
// server with a C (consumer), P (provider), A (observer) topology spread over
// the zones c, p, a3 and t (proxy target).

const (
	plEnv         = "pl-env"
	plTeamNs      = "pl-team"
	plPath        = "/api/v1/orders"
	plAppId       = "team-a--a-app"
	plExposureUID = "pl-exposure-uid"
	plListener    = "pl-listener"
)

var plZones = []string{"c", "p", "a3", "t"}

func plZoneNs(zone string) string { return plEnv + "--" + zone }

func plReady() []metav1.Condition {
	return []metav1.Condition{{Type: condition.ConditionTypeReady, Status: metav1.ConditionTrue, Reason: "Ready"}}
}

func plZoneRef(zone string) ctypes.ObjectRef { return ctypes.ObjectRef{Name: zone, Namespace: plEnv} }

func plApp(name, team, zone string) *applicationv1.Application {
	return &applicationv1.Application{
		ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: plTeamNs, UID: k8stypes.UID(name + "-uid")},
		Spec:       applicationv1.ApplicationSpec{Team: team, TeamEmail: team + "@test.com", Zone: plZoneRef(zone)},
		Status:     applicationv1.ApplicationStatus{ClientId: team + "--" + name, Conditions: plReady()},
	}
}

func plAppRef(name string) ctypes.TypedObjectRef {
	return ctypes.TypedObjectRef{
		TypeMeta:  metav1.TypeMeta{Kind: "Application", APIVersion: applicationv1.GroupVersion.String()},
		ObjectRef: ctypes.ObjectRef{Name: name, Namespace: plTeamNs},
	}
}

func plRoute(zone string) *gatewayv1.Route {
	return &gatewayv1.Route{
		ObjectMeta: metav1.ObjectMeta{
			Name:      util.MakeRouteName(plPath),
			Namespace: plZoneNs(zone),
			Labels:    map[string]string{cconfig.OwnerUidLabelKey: plExposureUID},
		},
		Spec: gatewayv1.RouteSpec{Paths: []string{plPath}},
	}
}

func plRouteRef(zone string) ctypes.ObjectRef {
	return ctypes.ObjectRef{Name: util.MakeRouteName(plPath), Namespace: plZoneNs(zone)}
}

// plFixtures is the topology a spec starts from. Specs mutate it before the
// harness is built; a nil map entry is not created.
type plFixtures struct {
	zones    map[string]*adminv1.Zone
	realms   map[string]*identityv1.Realm
	ecs      map[string]*eventv1.EventConfig
	stores   map[string]*pubsubv1.EventStore
	routes   map[string]*gatewayv1.Route
	apps     []*applicationv1.Application
	provider *applicationv1.Application
	exposure *apiv1.ApiExposure
	// subscription is C's ApiSubscription for plPath. Every fixture carries
	// it, so the provisioning specs cover the subscription-present case.
	subscription *apiv1.ApiSubscription
	sa           *spectrev1.SpectreApplication
	listener     *spectrev1.Listener
}

// newPlFixtures places C in c, P in p (exposure zone, primary route) with a
// proxy route for c, and A in observerZone.
func newPlFixtures(observerZone string) *plFixtures {
	f := &plFixtures{
		zones:  map[string]*adminv1.Zone{},
		realms: map[string]*identityv1.Realm{},
		ecs:    map[string]*eventv1.EventConfig{},
		stores: map[string]*pubsubv1.EventStore{},
		routes: map[string]*gatewayv1.Route{"p": plRoute("p"), "c": plRoute("c")},
	}
	for _, z := range plZones {
		f.zones[z] = &adminv1.Zone{
			ObjectMeta: metav1.ObjectMeta{Name: z, Namespace: plEnv},
			Status: adminv1.ZoneStatus{
				Namespace:     plZoneNs(z),
				IdentityRealm: &ctypes.ObjectRef{Name: "realm-" + z, Namespace: plEnv},
				RealmName:     "default",
				Conditions:    plReady(),
			},
		}
		f.realms[z] = &identityv1.Realm{
			ObjectMeta: metav1.ObjectMeta{Name: "realm-" + z, Namespace: plEnv},
			Status:     identityv1.RealmStatus{IssuerUrl: "https://iris." + z + ".example/auth/realms/default"},
		}
		f.stores[z] = &pubsubv1.EventStore{
			ObjectMeta: metav1.ObjectMeta{Name: "es-" + z, Namespace: plZoneNs(z)},
			Spec: pubsubv1.EventStoreSpec{
				OverwriteEnvironmentName: "default",
				Url:                      "http://" + z + ".admin", TokenUrl: "http://" + z + ".token", ClientId: "id", ClientSecret: "secret",
			},
			Status: pubsubv1.EventStoreStatus{Conditions: plReady()},
		}
		proxies := map[string]string{}
		for _, other := range plZones {
			if other != z {
				proxies[other] = "https://" + z + ".gw.example/proxy/" + other
			}
		}
		f.ecs[z] = &eventv1.EventConfig{
			ObjectMeta: metav1.ObjectMeta{Name: "ec-" + z, Namespace: plZoneNs(z)},
			Spec: eventv1.EventConfigSpec{
				Zone:                     plZoneRef(z),
				OverwriteEnvironmentName: "default",
				Local: &eventv1.LocalBackend{
					Admin:              eventv1.AdminConfig{Url: "http://" + z + ".admin"},
					ServerSendEventUrl: "https://" + z + ".sse.internal/sse",
					PublishEventUrl:    "http://" + z + ".publish",
				},
			},
			Status: eventv1.EventConfigStatus{
				CallbackURL:       "https://" + z + ".gw.example/callback",
				ProxyCallbackURLs: proxies,
				EventStore:        &ctypes.ObjectRef{Name: "es-" + z, Namespace: plZoneNs(z)},
				Conditions:        plReady(),
			},
		}
	}

	consumer := plApp("c-app", "team-c", "c")
	f.provider = plApp("p-app", "team-p", "p")
	observer := plApp("a-app", "team-a", observerZone)
	f.apps = []*applicationv1.Application{consumer, f.provider, observer}

	f.exposure = &apiv1.ApiExposure{
		ObjectMeta: metav1.ObjectMeta{
			Name:      "p-app--api-v1-orders",
			Namespace: plTeamNs,
			UID:       plExposureUID,
			Labels:    map[string]string{cconfig.BuildLabelKey("application"): "p-app"},
		},
		Spec: apiv1.ApiExposureSpec{ApiBasePath: plPath, Zone: plZoneRef("p")},
		Status: apiv1.ApiExposureStatus{
			Active:      true,
			Route:       new(plRouteRef("p")),
			ProxyRoutes: []ctypes.ObjectRef{plRouteRef("c")},
		},
	}
	f.subscription = &apiv1.ApiSubscription{
		ObjectMeta: metav1.ObjectMeta{Name: "c-app--api-v1-orders", Namespace: plTeamNs},
		Spec: apiv1.ApiSubscriptionSpec{
			ApiBasePath: plPath,
			Requestor:   apiv1.Requestor{Application: ctypes.ObjectRef{Name: "c-app", Namespace: plTeamNs}},
			Zone:        plZoneRef("c"),
		},
	}
	f.sa = &spectrev1.SpectreApplication{
		ObjectMeta: metav1.ObjectMeta{Name: "pl-sa", Namespace: plTeamNs, UID: "pl-sa-uid"},
		Spec:       spectrev1.SpectreApplicationSpec{Application: plAppRef("a-app")},
		Status:     spectrev1.SpectreApplicationStatus{Id: plAppId},
	}
	f.listener = &spectrev1.Listener{
		ObjectMeta: metav1.ObjectMeta{Name: plListener, Namespace: plTeamNs, UID: "pl-listener-uid"},
		Spec: spectrev1.ListenerSpec{
			Consumer:    plAppRef("c-app"),
			Provider:    plAppRef("p-app"),
			Application: ctypes.ObjectRef{Name: "pl-sa", Namespace: plTeamNs},
			ApiListener: &spectrev1.ApiListener{ApiBasePath: plPath},
		},
	}
	return f
}

// proxy turns zone's EventConfig into a proxy zone forwarding to target. The
// zone keeps its own EventStore CR, as the event domain creates it.
func (f *plFixtures) proxy(zone, target string) {
	ec := f.ecs[zone]
	ec.Spec.Local = nil
	ec.Spec.Proxy = &eventv1.ProxyBackend{TargetZone: plZoneRef(target)}
}

func (f *plFixtures) objects() []client.Object {
	var objs []client.Object
	add := func(o client.Object) {
		if reflect.ValueOf(o).IsNil() {
			return
		}
		labels := o.GetLabels()
		if labels == nil {
			labels = map[string]string{}
		}
		labels[cconfig.EnvironmentLabelKey] = plEnv
		o.SetLabels(labels)
		objs = append(objs, o)
	}
	for _, z := range plZones {
		add(f.zones[z])
		add(f.realms[z])
		add(f.ecs[z])
		add(f.stores[z])
		add(f.routes[z])
	}
	for _, a := range f.apps {
		add(a)
	}
	add(f.exposure)
	add(f.subscription)
	add(f.sa)
	add(f.listener)
	return objs
}

// plCall is one recorded client call; precond marks a Delete carrying both UID
// and resourceVersion preconditions.
type plCall struct {
	verb, kind, ns, name, field string
	precond                     bool
}

// plHarness runs the Listener controller over a fake client and records every
// client call a reconcile makes.
type plHarness struct {
	raw       client.Client
	ctrl      cc.Controller[*spectrev1.Listener]
	calls     []plCall
	recording bool
	uids      int
	// result is the controller result of the last reconcile.
	result reconcile.Result
	// getErr, when set, fails a Get before it reaches the fake client.
	getErr func(key client.ObjectKey, obj client.Object) error
	// listErr, when set, fails a List before it reaches the fake client.
	listErr func(list client.ObjectList) error
	// createErr, when set, fails a Create before it reaches the fake client.
	createErr func(obj client.Object) error
}

func plKind(o any) string { return reflect.TypeOf(o).Elem().Name() }

func newPlHarness(f *plFixtures) *plHarness {
	h := &plHarness{}
	sch := runtime.NewScheme()
	for _, add := range []func(*runtime.Scheme) error{
		spectrev1.AddToScheme, applicationv1.AddToScheme, adminv1.AddToScheme, approvalv1.AddToScheme,
		apiv1.AddToScheme, eventv1.AddToScheme, gatewayv1.AddToScheme, pubsubv1.AddToScheme, identityv1.AddToScheme,
	} {
		Expect(add(sch)).To(Succeed())
	}
	rec := func(c plCall) {
		if h.recording {
			h.calls = append(h.calls, c)
		}
	}
	h.raw = fake.NewClientBuilder().
		WithScheme(sch).
		WithObjects(f.objects()...).
		WithStatusSubresource(&spectrev1.Listener{}).
		WithIndex(&eventv1.EventConfig{}, util.EventConfigZoneIndex, func(o client.Object) []string {
			return []string{o.(*eventv1.EventConfig).Spec.Zone.Name}
		}).
		WithIndex(&approvalv1.ApprovalRequest{}, index.ControllerIndexKey, func(o client.Object) []string {
			if owner := metav1.GetControllerOf(o); owner != nil {
				return []string{string(owner.UID)}
			}
			return nil
		}).
		WithInterceptorFuncs(interceptor.Funcs{
			Get: func(ctx context.Context, c client.WithWatch, key client.ObjectKey, obj client.Object, opts ...client.GetOption) error {
				rec(plCall{verb: "Get", kind: plKind(obj), ns: key.Namespace, name: key.Name})
				if h.getErr != nil {
					if err := h.getErr(key, obj); err != nil {
						return err
					}
				}
				return c.Get(ctx, key, obj, opts...)
			},
			List: func(ctx context.Context, c client.WithWatch, list client.ObjectList, opts ...client.ListOption) error {
				lo := (&client.ListOptions{}).ApplyOptions(opts)
				field := ""
				if lo.FieldSelector != nil {
					field = lo.FieldSelector.String()
				}
				rec(plCall{verb: "List", kind: plKind(list), ns: lo.Namespace, field: field})
				if h.listErr != nil {
					if err := h.listErr(list); err != nil {
						return err
					}
				}
				return c.List(ctx, list, opts...)
			},
			Create: func(ctx context.Context, c client.WithWatch, obj client.Object, opts ...client.CreateOption) error {
				if obj.GetUID() == "" {
					h.uids++
					obj.SetUID(k8stypes.UID(fmt.Sprintf("pl-uid-%d", h.uids)))
				}
				rec(plCall{verb: "Create", kind: plKind(obj), ns: obj.GetNamespace(), name: obj.GetName()})
				if h.createErr != nil {
					if err := h.createErr(obj); err != nil {
						return err
					}
				}
				return c.Create(ctx, obj, opts...)
			},
			Update: func(ctx context.Context, c client.WithWatch, obj client.Object, opts ...client.UpdateOption) error {
				rec(plCall{verb: "Update", kind: plKind(obj), ns: obj.GetNamespace(), name: obj.GetName()})
				return c.Update(ctx, obj, opts...)
			},
			Delete: func(ctx context.Context, c client.WithWatch, obj client.Object, opts ...client.DeleteOption) error {
				p := (&client.DeleteOptions{}).ApplyOptions(opts).Preconditions
				precond := p != nil && p.UID != nil && p.ResourceVersion != nil
				rec(plCall{verb: "Delete", kind: plKind(obj), ns: obj.GetNamespace(), name: obj.GetName(), precond: precond})
				return c.Delete(ctx, obj, opts...)
			},
		}).
		Build()
	h.ctrl = cc.NewController(&handler.ListenerHandler{}, h.raw, &record.FakeRecorder{})
	return h
}

// reconcile runs one controller pass on the persisted Listener and returns the
// calls it made.
func (h *plHarness) reconcile() ([]plCall, error) { return h.reconcileNamed(plListener) }

// reconcileNamed runs one controller pass on the persisted Listener name.
func (h *plHarness) reconcileNamed(name string) ([]plCall, error) {
	h.calls = nil
	h.recording = true
	defer func() { h.recording = false }()
	nn := k8stypes.NamespacedName{Name: name, Namespace: plTeamNs}
	var err error
	h.result, err = h.ctrl.Reconcile(context.Background(), reconcile.Request{NamespacedName: nn}, &spectrev1.Listener{})
	return h.calls, err
}

func (h *plHarness) mustReconcile() []plCall {
	calls, err := h.reconcile()
	ExpectWithOffset(1, err).ToNot(HaveOccurred())
	return calls
}

// startup runs the finalizer pass and the first handler pass and returns all
// calls they made.
func (h *plHarness) startup() []plCall {
	first := h.mustReconcile()
	return append(first, h.mustReconcile()...)
}

func (h *plHarness) listener() *spectrev1.Listener { return h.listenerNamed(plListener) }

func (h *plHarness) listenerNamed(name string) *spectrev1.Listener {
	l := &spectrev1.Listener{}
	ExpectWithOffset(1, h.raw.Get(context.Background(), k8stypes.NamespacedName{Name: name, Namespace: plTeamNs}, l)).To(Succeed())
	return l
}

// grant simulates the approval controller: both current requests and both
// scoped Approvals are Granted, the Approvals controlled by the Listener and
// bound to the Listener's current requests.
func (h *plHarness) grant() { h.grantNamed(plListener) }

func (h *plHarness) grantNamed(name string) {
	ctx := context.Background()
	l := h.listenerNamed(name)
	for _, ref := range []*ctypes.ObjectRef{l.Status.ProviderApprovalRequest, l.Status.ConsumerApprovalRequest} {
		ExpectWithOffset(1, ref).ToNot(BeNil())
		ar := &approvalv1.ApprovalRequest{}
		ExpectWithOffset(1, h.raw.Get(ctx, ref.K8s(), ar)).To(Succeed())
		if ar.Spec.State != approvalv1.ApprovalStateGranted {
			ar.Spec.State = approvalv1.ApprovalStateGranted
			ExpectWithOffset(1, h.raw.Update(ctx, ar)).To(Succeed())
		}
		name, err := approvalv1.ScopedApprovalName(ar.Spec.Target, ar.Spec.ApprovalKey)
		ExpectWithOffset(1, err).ToNot(HaveOccurred())
		isController := true
		approval := &approvalv1.Approval{ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: ar.Namespace}}
		_, err = controllerutil.CreateOrUpdate(ctx, h.raw, approval, func() error {
			approval.Labels = map[string]string{cconfig.EnvironmentLabelKey: plEnv}
			approval.OwnerReferences = []metav1.OwnerReference{{
				APIVersion: ar.Spec.Target.APIVersion, Kind: ar.Spec.Target.Kind, Name: ar.Spec.Target.Name,
				UID: ar.Spec.Target.UID, Controller: &isController, BlockOwnerDeletion: &isController,
			}}
			approval.Spec = approvalv1.ApprovalSpec{
				Action:          ar.Spec.Action,
				Target:          ar.Spec.Target,
				Requester:       ar.Spec.Requester,
				Decider:         ar.Spec.Decider,
				Strategy:        ar.Spec.Strategy,
				ApprovalKey:     ar.Spec.ApprovalKey,
				State:           approvalv1.ApprovalStateGranted,
				Decisions:       []approvalv1.Decision{{Name: "System", ResultingState: approvalv1.ApprovalStateGranted}},
				ApprovedRequest: &ctypes.ObjectRef{Name: ar.Name, Namespace: ar.Namespace, UID: ar.UID},
			}
			return nil
		})
		ExpectWithOffset(1, err).ToNot(HaveOccurred())
	}
}

// provision runs the finalizer pass, the pending pass, grants both gates and
// runs the provisioning pass. It returns every call those passes made.
func (h *plHarness) provision() (*spectrev1.Listener, []plCall) {
	all := h.startup()
	l := h.listener()
	ExpectWithOffset(1, l.Status.AppliedPlacement).To(BeNil())
	ExpectWithOffset(1, l.Status.ProviderApprovalRequest).ToNot(BeNil())
	h.grant()
	all = append(all, h.mustReconcile()...)
	l = h.listener()
	ExpectWithOffset(1, l.Status.AppliedPlacement).ToNot(BeNil(), "not provisioned: %v", l.Status.Conditions)
	ExpectWithOffset(1, l.Status.RouteListener).ToNot(BeNil())
	ExpectWithOffset(1, l.Status.EventSubscriptions).To(HaveLen(2))
	return l, all
}

func (h *plHarness) update(obj client.Object) {
	ExpectWithOffset(1, h.raw.Update(context.Background(), obj)).To(Succeed())
}

func (h *plHarness) exists(ref *ctypes.ObjectRef, obj client.Object) bool {
	err := h.raw.Get(context.Background(), ref.K8s(), obj)
	if apierrors.IsNotFound(err) {
		return false
	}
	ExpectWithOffset(1, err).ToNot(HaveOccurred())
	return true
}

// plPublisherKey is the generic Publisher in zone's namespace.
func plPublisherKey(zone string) k8stypes.NamespacedName {
	return k8stypes.NamespacedName{Name: util.MakePublisherName(util.GenericEventType), Namespace: plZoneNs(zone)}
}

func (h *plHarness) publisherExists(zone string) bool {
	err := h.raw.Get(context.Background(), plPublisherKey(zone), &pubsubv1.Publisher{})
	if apierrors.IsNotFound(err) {
		return false
	}
	ExpectWithOffset(1, err).ToNot(HaveOccurred())
	return true
}

// seedPublisher creates the generic Publisher in zone without any Subscriber,
// as another Listener leaves it while its own capture is still being created.
func (h *plHarness) seedPublisher(zone string) {
	key := plPublisherKey(zone)
	pub := &pubsubv1.Publisher{
		ObjectMeta: metav1.ObjectMeta{Name: key.Name, Namespace: key.Namespace, Labels: map[string]string{cconfig.EnvironmentLabelKey: plEnv}},
		Spec: pubsubv1.PublisherSpec{
			EventStore:  ctypes.ObjectRef{Name: "es-" + zone, Namespace: plZoneNs(zone)},
			EventType:   util.GenericEventType,
			PublisherId: util.PublisherID,
		},
	}
	ExpectWithOffset(1, h.raw.Create(context.Background(), pub)).To(Succeed())
}

// rejectRequest simulates the decider rejecting the gate's current request.
func (h *plHarness) rejectRequest(gate string) {
	l := h.listener()
	ref := l.Status.ProviderApprovalRequest
	if gate == "consumer" {
		ref = l.Status.ConsumerApprovalRequest
	}
	ExpectWithOffset(1, ref).ToNot(BeNil())
	ar := &approvalv1.ApprovalRequest{}
	ExpectWithOffset(1, h.raw.Get(context.Background(), ref.K8s(), ar)).To(Succeed())
	ar.Spec.State = approvalv1.ApprovalStateRejected
	h.update(ar)
}

// suspendApproval simulates the decider suspending the provider Approval.
func (h *plHarness) suspendApproval() {
	ref := h.listener().Status.ProviderApproval
	ExpectWithOffset(1, ref).ToNot(BeNil())
	approval := &approvalv1.Approval{}
	ExpectWithOffset(1, h.raw.Get(context.Background(), ref.K8s(), approval)).To(Succeed())
	approval.Spec.State = approvalv1.ApprovalStateSuspended
	h.update(approval)
}

// ownedSubscribers lists the Subscribers carrying l's owner label.
func (h *plHarness) ownedSubscribers(l *spectrev1.Listener) []pubsubv1.Subscriber {
	subs := &pubsubv1.SubscriberList{}
	ExpectWithOffset(1, h.raw.List(context.Background(), subs, client.MatchingLabels{cconfig.OwnerUidLabelKey: string(l.UID)})).To(Succeed())
	return subs.Items
}

// partialProvision grants the Listener and fails the rp bridge Subscriber
// Create. The failed reconcile persists what it did: the RouteListener ref is
// recorded, nothing is applied, and the RouteListener and rq Subscriber live.
func (h *plHarness) partialProvision() (rl, rq *ctypes.ObjectRef) {
	h.startup()
	h.grant()
	h.createErr = func(obj client.Object) error {
		if sub, ok := obj.(*pubsubv1.Subscriber); ok && strings.HasSuffix(sub.Spec.SubscriberId, "--rp") {
			return apierrors.NewServiceUnavailable("rp create failed")
		}
		return nil
	}
	_, err := h.reconcile()
	h.createErr = nil
	ExpectWithOffset(1, err).To(MatchError(ContainSubstring("rp create failed")))

	l := h.listener()
	ExpectWithOffset(1, l.Status.RouteListener).ToNot(BeNil())
	ExpectWithOffset(1, l.Status.EventSubscriptions).To(BeEmpty())
	ExpectWithOffset(1, l.Status.AppliedPlacement).To(BeNil())
	ExpectWithOffset(1, h.exists(l.Status.RouteListener, &gatewayv1.RouteListener{})).To(BeTrue())
	subs := h.ownedSubscribers(l)
	ExpectWithOffset(1, subs).To(HaveLen(1))
	ExpectWithOffset(1, subs[0].Spec.SubscriberId).To(HaveSuffix("--rq"))
	return l.Status.RouteListener.DeepCopy(), ctypes.ObjectRefFromObject(&subs[0])
}

// drain runs reconciles until the persisted drain completes and returns their
// calls. Every child Delete carries UID+RV preconditions, no Subscriber is
// deleted before the RouteListener rl is gone, and nothing is created.
func (h *plHarness) drain(rl *ctypes.ObjectRef) []plCall {
	var all []plCall
	rlGone := false
	for pass := 0; h.listener().Status.Draining != nil; pass++ {
		ExpectWithOffset(1, pass).To(BeNumerically("<", 10), "drain did not complete")
		calls := h.mustReconcile()
		for _, c := range calls {
			if c.verb != "Delete" || (c.kind != "RouteListener" && c.kind != "Subscriber") {
				continue
			}
			ExpectWithOffset(1, c.precond).To(BeTrue(), "Delete %s %s/%s without UID+RV preconditions", c.kind, c.ns, c.name)
			if c.kind == "Subscriber" {
				ExpectWithOffset(1, rlGone).To(BeTrue(), "Subscriber %s deleted before the RouteListener was gone", c.name)
			}
		}
		ExpectWithOffset(1, plCountVerb(calls, "Create")).To(BeZero(), "unexpected create in %+v", calls)
		rlGone = !h.exists(rl, &gatewayv1.RouteListener{})
		all = append(all, calls...)
	}
	return all
}

// expectSteadyStop runs two more reconciles and asserts that neither creates
// or deletes anything or touches a Publisher.
func (h *plHarness) expectSteadyStop() {
	for range 2 {
		calls := h.mustReconcile()
		ExpectWithOffset(1, h.listener().Status.Draining).To(BeNil())
		ExpectWithOffset(1, plCountVerb(calls, "Create")).To(BeZero(), "unexpected create in %+v", calls)
		ExpectWithOffset(1, plCountVerb(calls, "Delete")).To(BeZero(), "unexpected delete in %+v", calls)
		ExpectWithOffset(1, plCount(calls, "Get", "Publisher", "")).To(BeZero())
	}
}

// plCount returns the calls with verb and kind, in ns when ns is non-empty.
func plCount(calls []plCall, verb, kind, ns string) int {
	n := 0
	for _, c := range calls {
		if c.verb == verb && c.kind == kind && (ns == "" || c.ns == ns) {
			n++
		}
	}
	return n
}

// plCountVerb returns the number of calls with verb.
func plCountVerb(calls []plCall, verb string) int {
	n := 0
	for _, c := range calls {
		if c.verb == verb {
			n++
		}
	}
	return n
}

// plECListed reports whether an EventConfig lookup for zone was made.
func plECListed(calls []plCall, zone string) bool {
	for _, c := range calls {
		if c.verb == "List" && c.kind == "EventConfigList" && c.field == util.EventConfigZoneIndex+"="+zone {
			return true
		}
	}
	return false
}

// plExpectNoCaptureWrites asserts that no capture child was created, updated
// or deleted.
func plExpectNoCaptureWrites(calls []plCall) {
	for _, kind := range []string{"RouteListener", "Subscriber", "Publisher"} {
		for _, verb := range []string{"Create", "Update", "Delete"} {
			ExpectWithOffset(1, plCount(calls, verb, kind, "")).To(BeZero(), "%s %s", verb, kind)
		}
	}
}

func plBlocked(l *spectrev1.Listener) string {
	c := meta.FindStatusCondition(l.Status.Conditions, condition.ConditionTypeProcessing)
	ExpectWithOffset(1, c).ToNot(BeNil())
	ExpectWithOffset(1, c.Reason).To(Equal(condition.ReasonBlocked))
	return c.Message
}

func plExpectPlacement(l *spectrev1.Listener, capture, delivery, origin, base string) {
	ap := l.Status.AppliedPlacement
	ExpectWithOffset(1, ap).ToNot(BeNil())
	ExpectWithOffset(1, ap.CaptureZone.Name).To(Equal(capture))
	ExpectWithOffset(1, ap.DeliveryZone.Name).To(Equal(delivery))
	ExpectWithOffset(1, ap.CallbackOriginZone.Name).To(Equal(origin))
	ExpectWithOffset(1, ap.CallbackBaseURL).To(Equal(base))
	ExpectWithOffset(1, ap.CaptureRoute.Namespace).To(Equal(plZoneNs(capture)))
	ExpectWithOffset(1, l.Status.RouteListener.Namespace).To(Equal(plZoneNs(capture)))
}

var _ = Describe("Listener capture placement (controller)", func() {
	It("H1: A at C's zone captures locally", func() {
		f := newPlFixtures("c")
		h := newPlHarness(f)
		l, calls := h.provision()

		plExpectPlacement(l, "c", "c", "c", f.ecs["c"].Status.CallbackURL)
		Expect(plCount(calls, "Get", "Route", plZoneNs("p"))).To(BeZero())
		rl := &gatewayv1.RouteListener{}
		Expect(h.exists(l.Status.RouteListener, rl)).To(BeTrue())
		Expect(rl.Spec.Route).To(Equal(plRouteRef("c")))
		Expect(rl.Spec.Zone).To(Equal(plZoneRef("c")))
	})

	It("H2: A at P's zone with C elsewhere captures in C's zone and delivers at A through C's proxy callback for A", func() {
		f := newPlFixtures("p")
		h := newPlHarness(f)
		l, calls := h.provision()

		plExpectPlacement(l, "c", "p", "c", f.ecs["c"].Status.ProxyCallbackURLs["p"])
		Expect(plCount(calls, "Get", "Route", plZoneNs("p"))).To(BeZero())
		rl := &gatewayv1.RouteListener{}
		Expect(h.exists(l.Status.RouteListener, rl)).To(BeTrue())
		Expect(rl.Spec.Route).To(Equal(plRouteRef("c")))
		Expect(l.Status.AppliedPlacement.DeliveryEventStore.Name).To(Equal("es-p"))
		Expect(l.Status.AppliedPlacement.CaptureEventStore.Name).To(Equal("es-c"))
	})

	It("H2b: coexisting Listeners with the same C, P and path, A in C's zone and in P's zone, both capture in C's zone", func() {
		f := newPlFixtures("c")
		h := newPlHarness(f)
		l1, _ := h.provision()

		// A second observer in P's zone with its own SpectreApplication and a
		// Listener for the same consumer, provider and path.
		const second = "pl-listener-a-in-p"
		env := func() map[string]string { return map[string]string{cconfig.EnvironmentLabelKey: plEnv} }
		a2 := plApp("a2-app", "team-a2", "p")
		a2.Labels = env()
		sa2 := f.sa.DeepCopy()
		sa2.ObjectMeta = metav1.ObjectMeta{Name: "pl-sa2", Namespace: plTeamNs, UID: "pl-sa2-uid", Labels: env()}
		sa2.Spec.Application = plAppRef("a2-app")
		sa2.Status.Id = "team-a2--a2-app"
		l2 := f.listener.DeepCopy()
		l2.ObjectMeta = metav1.ObjectMeta{Name: second, Namespace: plTeamNs, UID: "pl-listener-a-in-p-uid", Labels: env()}
		l2.Spec.Application = ctypes.ObjectRef{Name: "pl-sa2", Namespace: plTeamNs}
		for _, o := range []client.Object{a2, sa2, l2} {
			Expect(h.raw.Create(context.Background(), o)).To(Succeed())
		}
		for range 2 {
			_, err := h.reconcileNamed(second)
			Expect(err).ToNot(HaveOccurred())
		}
		h.grantNamed(second)
		_, err := h.reconcileNamed(second)
		Expect(err).ToNot(HaveOccurred())
		l2 = h.listenerNamed(second)
		Expect(l2.Status.AppliedPlacement).ToNot(BeNil(), "not provisioned: %v", l2.Status.Conditions)
		plExpectPlacement(l2, "c", "p", "c", f.ecs["c"].Status.ProxyCallbackURLs["p"])

		for _, l := range []*spectrev1.Listener{l1, l2} {
			Expect(l.Status.RouteListener.Namespace).To(Equal(plZoneNs("c")))
			subs := h.ownedSubscribers(l)
			Expect(subs).To(HaveLen(2))
			for i := range subs {
				Expect(subs[i].Namespace).To(Equal(plZoneNs("c")))
			}
		}
		rls := &gatewayv1.RouteListenerList{}
		Expect(h.raw.List(context.Background(), rls, client.InNamespace(plZoneNs("p")))).To(Succeed())
		Expect(rls.Items).To(BeEmpty())
		subsInP := &pubsubv1.SubscriberList{}
		Expect(h.raw.List(context.Background(), subsInP, client.InNamespace(plZoneNs("p")))).To(Succeed())
		Expect(subsInP.Items).To(BeEmpty())

		// Draining the second Listener leaves the first one's Publisher and
		// capture in C's zone alone.
		ec := &eventv1.EventConfig{}
		Expect(h.raw.Get(context.Background(), client.ObjectKeyFromObject(f.ecs["c"]), ec)).To(Succeed())
		delete(ec.Status.ProxyCallbackURLs, "p")
		h.update(ec)
		_, err = h.reconcileNamed(second)
		Expect(err).ToNot(HaveOccurred())
		Expect(h.listenerNamed(second).Status.Draining).ToNot(BeNil())
		for pass := 0; h.listenerNamed(second).Status.Draining != nil; pass++ {
			Expect(pass).To(BeNumerically("<", 10), "drain did not complete")
			calls, err := h.reconcileNamed(second)
			Expect(err).ToNot(HaveOccurred())
			Expect(plCount(calls, "Delete", "Publisher", "")).To(BeZero())
		}
		Expect(h.ownedSubscribers(l2)).To(BeEmpty())
		Expect(h.publisherExists("c")).To(BeTrue())
		Expect(h.exists(l1.Status.RouteListener, &gatewayv1.RouteListener{})).To(BeTrue())
		Expect(h.ownedSubscribers(l1)).To(HaveLen(2))
	})

	It("H3: A in a third zone captures in C's zone and delivers at A through C's proxy callback for A", func() {
		f := newPlFixtures("a3")
		f.routes["a3"] = plRoute("a3") // proxy route serving another subscriber in a3
		f.exposure.Status.ProxyRoutes = append(f.exposure.Status.ProxyRoutes, plRouteRef("a3"))
		h := newPlHarness(f)
		l, calls := h.provision()

		base := f.ecs["c"].Status.ProxyCallbackURLs["a3"]
		Expect(base).To(Equal("https://c.gw.example/proxy/a3"))
		plExpectPlacement(l, "c", "a3", "c", base)
		Expect(plCount(calls, "Get", "Route", plZoneNs("a3"))).To(BeZero())
		ap := l.Status.AppliedPlacement
		Expect(ap.DeliveryEventStore.Name).To(Equal("es-a3"))
		Expect(ap.CaptureEventStore.Name).To(Equal("es-c"))
		Expect(ap.Publisher.Namespace).To(Equal(plZoneNs("c")))
		for i := range l.Status.EventSubscriptions {
			ref := &l.Status.EventSubscriptions[i]
			Expect(ref.Namespace).To(Equal(plZoneNs("c")))
			sub := &pubsubv1.Subscriber{}
			Expect(h.exists(ref, sub)).To(BeTrue())
			u, err := url.Parse(sub.Spec.Delivery.Callback)
			Expect(err).ToNot(HaveOccurred())
			Expect(u.Scheme + "://" + u.Host + u.Path).To(Equal(base))
			Expect(u.Query().Get(util.CallbackQueryParam)).To(Equal("http://localhost:8080/autoevent?listener=" + plAppId))
		}
	})

	It("H4: skips a candidate whose Route is not referenced by the exposure", func() {
		f := newPlFixtures("c")
		f.exposure.Status.ProxyRoutes = []ctypes.ObjectRef{{Name: "other-name", Namespace: plZoneNs("c")}}
		h := newPlHarness(f)
		l, _ := h.provision()

		plExpectPlacement(l, "p", "c", "p", f.ecs["p"].Status.ProxyCallbackURLs["c"])
		processing := meta.FindStatusCondition(l.Status.Conditions, condition.ConditionTypeProcessing)
		Expect(processing).ToNot(BeNil())
		Expect(processing.Reason).ToNot(Equal(condition.ReasonBlocked))
	})

	It("H5: skips a pass-through candidate for the next one", func() {
		f := newPlFixtures("c")
		f.routes["c"].Spec.PassThrough = true
		h := newPlHarness(f)
		l, _ := h.provision()

		plExpectPlacement(l, "p", "c", "p", f.ecs["p"].Status.ProxyCallbackURLs["c"])
	})

	It("H5b: relocation drains the old capture before provisioning the replacement", func() {
		f := newPlFixtures("c")
		h := newPlHarness(f)
		l, _ := h.provision()
		oldRL := l.Status.RouteListener.DeepCopy()
		oldSubs := append([]ctypes.ObjectRef(nil), l.Status.EventSubscriptions...)
		oldFP := l.Status.AppliedPlacement.Fingerprint
		oldProviderReq := l.Status.ProviderApprovalRequest.Name

		route := &gatewayv1.Route{}
		Expect(h.exists(new(plRouteRef("c")), route)).To(BeTrue())
		route.Spec.PassThrough = true
		h.update(route)

		calls := h.mustReconcile()
		l = h.listener()
		Expect(l.Status.Draining).ToNot(BeNil())
		Expect(l.Status.Draining.Phase).To(Equal(handler.ExportDrainPhaseStopping))
		Expect(l.Status.Draining.Reason).To(Equal("fingerprint changed"))
		Expect(l.Status.Draining.OldFingerprint).To(Equal(oldFP))
		plExpectNoCaptureWrites(calls)

		for pass := 0; l.Status.Draining != nil; pass++ {
			Expect(pass).To(BeNumerically("<", 10), "drain did not complete")
			calls = h.mustReconcile()
			for _, kind := range []string{"RouteListener", "Subscriber", "Publisher"} {
				Expect(plCount(calls, "Create", kind, plZoneNs("p"))).To(BeZero())
			}
			l = h.listener()
		}
		Expect(h.exists(oldRL, &gatewayv1.RouteListener{})).To(BeFalse())
		for i := range oldSubs {
			Expect(h.exists(&oldSubs[i], &pubsubv1.Subscriber{})).To(BeFalse())
		}
		// The replacement intent needs new approvals: nothing is provisioned yet.
		Expect(l.Status.ProviderApprovalRequest.Name).ToNot(Equal(oldProviderReq))
		Expect(l.Status.RouteListener).To(BeNil())
		Expect(l.Status.EventSubscriptions).To(BeEmpty())
		Expect(plCount(calls, "Create", "RouteListener", "")).To(BeZero())

		h.grant()
		h.mustReconcile()
		l = h.listener()
		plExpectPlacement(l, "p", "c", "p", f.ecs["p"].Status.ProxyCallbackURLs["c"])
		Expect(l.Status.AppliedPlacement.Fingerprint).ToNot(Equal(oldFP))
		err := h.raw.Get(context.Background(), oldRL.K8s(), &gatewayv1.RouteListener{})
		Expect(apierrors.IsNotFound(err)).To(BeTrue())
	})

	It("H6: a transient capture EventConfig error does not relocate or stop capture", func() {
		f := newPlFixtures("a3")
		h := newPlHarness(f)
		l, _ := h.provision()
		plExpectPlacement(l, "c", "a3", "c", f.ecs["c"].Status.ProxyCallbackURLs["a3"])
		applied := l.Status.AppliedPlacement.DeepCopy()
		rlRef := l.Status.RouteListener.DeepCopy()

		ec := &eventv1.EventConfig{}
		Expect(h.raw.Get(context.Background(), client.ObjectKeyFromObject(f.ecs["c"]), ec)).To(Succeed())
		ec.Status.Conditions = []metav1.Condition{{Type: condition.ConditionTypeReady, Status: metav1.ConditionFalse, Reason: "Degraded"}}
		h.update(ec)

		calls := h.mustReconcile()
		l = h.listener()
		Expect(plBlocked(l)).To(ContainSubstring("not ready"))
		Expect(plCount(calls, "Get", "Route", plZoneNs("p"))).To(BeZero())
		Expect(plECListed(calls, "p")).To(BeFalse())
		plExpectNoCaptureWrites(calls)
		Expect(l.Status.Draining).To(BeNil())
		Expect(l.Status.AppliedPlacement).To(Equal(applied))

		fresh := &eventv1.EventConfig{}
		Expect(h.raw.Get(context.Background(), client.ObjectKeyFromObject(ec), fresh)).To(Succeed())
		fresh.Status.Conditions = plReady()
		h.update(fresh)

		calls = h.mustReconcile()
		l = h.listener()
		Expect(l.Status.Draining).To(BeNil())
		Expect(l.Status.AppliedPlacement.Fingerprint).To(Equal(applied.Fingerprint))
		Expect(plCount(calls, "Delete", "RouteListener", "")).To(BeZero())
		Expect(plCount(calls, "Delete", "Subscriber", "")).To(BeZero())
		Expect(h.exists(rlRef, &gatewayv1.RouteListener{})).To(BeTrue())
	})

	It("H7: blocks with every candidate's reason when all are unsuitable", func() {
		f := newPlFixtures("a3")
		f.routes["c"] = nil
		f.routes["p"].Spec.PassThrough = true
		h := newPlHarness(f)
		// Another Listener's fresh generic Publisher in C's zone, no Subscriber yet.
		h.seedPublisher("c")

		all := h.startup()
		msg := plBlocked(h.listener())
		for _, s := range []string{`zone "c"`, "no Route", `zone "p"`, "pass-through"} {
			Expect(msg).To(ContainSubstring(s))
		}
		for _, kind := range []string{"ApprovalRequest", "RouteListener", "Subscriber", "Publisher"} {
			Expect(plCount(all, "Create", kind, "")).To(BeZero(), "Create %s", kind)
		}
		for _, kind := range []string{"RouteListener", "Subscriber", "Publisher"} {
			Expect(plCount(all, "Delete", kind, "")).To(BeZero(), "Delete %s", kind)
		}
		Expect(plCount(all, "Get", "Publisher", "")).To(BeZero())
		h.expectSteadyStop()
		Expect(h.publisherExists("c")).To(BeTrue())
	})

	It("H8: drains applied capture whose Route became unsupported when no other candidate works", func() {
		f := newPlFixtures("c")
		f.apps[1].Spec.Zone = plZoneRef("c") // P in c as well: a single-zone topology
		f.exposure.Spec.Zone = plZoneRef("c")
		f.exposure.Status.Route = new(plRouteRef("c"))
		f.exposure.Status.ProxyRoutes = nil
		f.routes["p"] = nil
		h := newPlHarness(f)
		l, _ := h.provision()
		plExpectPlacement(l, "c", "c", "c", f.ecs["c"].Status.CallbackURL)
		rlRef := l.Status.RouteListener.DeepCopy()
		subRefs := append([]ctypes.ObjectRef(nil), l.Status.EventSubscriptions...)

		route := &gatewayv1.Route{}
		Expect(h.exists(new(plRouteRef("c")), route)).To(BeTrue())
		route.Spec.PassThrough = true
		h.update(route)

		// Checkpoint only.
		calls := h.mustReconcile()
		l = h.listener()
		Expect(l.Status.Draining).ToNot(BeNil())
		Expect(l.Status.Draining.Phase).To(Equal(handler.ExportDrainPhaseStopping))
		Expect(l.Status.Draining.Reason).To(Equal("no supported capture placement"))
		Expect(plCountVerb(calls, "Delete")).To(BeZero())
		Expect(plBlocked(l)).To(ContainSubstring("pass-through"))

		// Stopping deletes the RouteListener before any Subscriber.
		calls = h.mustReconcile()
		Expect(plCount(calls, "Delete", "RouteListener", "")).To(Equal(1))
		Expect(plCount(calls, "Delete", "Subscriber", "")).To(BeZero())
		err := h.raw.Get(context.Background(), rlRef.K8s(), &gatewayv1.RouteListener{})
		Expect(apierrors.IsNotFound(err)).To(BeTrue())
		for i := range subRefs {
			Expect(h.exists(&subRefs[i], &pubsubv1.Subscriber{})).To(BeTrue())
		}

		calls = h.mustReconcile()
		Expect(plCountVerb(calls, "Delete")).To(BeZero())
		Expect(h.listener().Status.Draining.Phase).To(Equal(handler.ExportDrainPhaseDrainingSubscribers))

		calls = h.mustReconcile()
		Expect(plCount(calls, "Delete", "Subscriber", "")).To(Equal(2))
		for i := range subRefs {
			err := h.raw.Get(context.Background(), subRefs[i].K8s(), &pubsubv1.Subscriber{})
			Expect(apierrors.IsNotFound(err)).To(BeTrue())
		}

		// The Subscribers are gone: the drain completes and keeps the generic Publisher.
		calls = h.mustReconcile()
		Expect(plCountVerb(calls, "Delete")).To(BeZero())
		Expect(h.publisherExists("c")).To(BeTrue())
		l = h.listener()
		Expect(l.Status.Draining).To(BeNil())
		Expect(l.Status.AppliedPlacement).To(BeNil())
		Expect(plBlocked(l)).To(ContainSubstring("pass-through"))

		for range 2 {
			calls = h.mustReconcile()
			l = h.listener()
			Expect(l.Status.Draining).To(BeNil())
			Expect(l.Status.AppliedPlacement).To(BeNil())
			Expect(plCount(calls, "Delete", "RouteListener", "")).To(BeZero())
			Expect(plCount(calls, "Delete", "Subscriber", "")).To(BeZero())
			Expect(plCount(calls, "Delete", "Publisher", "")).To(BeZero())
			Expect(plCountVerb(calls, "Create")).To(BeZero(), "unexpected create in %+v", calls)
		}
	})

	It("H9: proxy-backed capture keys the callback by the proxy zone and uses its own EventStore", func() {
		f := newPlFixtures("a3")
		f.proxy("c", "t")
		h := newPlHarness(f)
		l, _ := h.provision()

		plExpectPlacement(l, "c", "a3", "c", f.ecs["c"].Status.ProxyCallbackURLs["a3"])
		ap := l.Status.AppliedPlacement
		Expect(ap.CaptureEventStore.Name).To(Equal("es-c"))
		Expect(ap.CaptureEventStore.Namespace).To(Equal(plZoneNs("c")))
		Expect(ap.Publisher.Namespace).To(Equal(plZoneNs("c")))
		for _, ref := range l.Status.EventSubscriptions {
			Expect(ref.Namespace).To(Equal(plZoneNs("c")))
		}
	})

	It("H9b: a proxy chain at a capture candidate blocks without relocating", func() {
		f := newPlFixtures("a3")
		f.proxy("c", "t")
		f.proxy("t", "p")
		h := newPlHarness(f)

		all := h.startup()
		Expect(plBlocked(h.listener())).To(ContainSubstring("must be a local (non-proxy) zone"))
		Expect(plCount(all, "Get", "Route", plZoneNs("p"))).To(BeZero())
		Expect(plECListed(all, "p")).To(BeFalse())
		Expect(plCount(all, "Create", "ApprovalRequest", "")).To(BeZero())
	})

	It("H10: proxy-backed A delivers through A's own EventStore and proxy callback", func() {
		f := newPlFixtures("a3")
		f.proxy("a3", "t")
		h := newPlHarness(f)
		l, _ := h.provision()

		plExpectPlacement(l, "c", "a3", "c", f.ecs["c"].Status.ProxyCallbackURLs["a3"])
		Expect(l.Status.AppliedPlacement.DeliveryEventStore.Name).To(Equal("es-a3"))
		Expect(l.Status.AppliedPlacement.DeliveryEventStore.Namespace).To(Equal(plZoneNs("a3")))
	})

	It("H11: a capture EventConfig without an entry for A blocks without relocating capture to P's zone", func() {
		f := newPlFixtures("a3")
		f.ecs["c"].Status.ProxyCallbackURLs = map[string]string{"p": "https://c.gw.example/proxy/p"}
		h := newPlHarness(f)

		all := h.startup()
		msg := plBlocked(h.listener())
		Expect(msg).To(ContainSubstring(`capture zone "c" for path "` + plPath + `" cannot deliver to observer zone "a3": ` +
			`capture EventConfig "ec-c" has no ProxyCallbackURLs entry for delivery zone "a3"`))
		Expect(msg).To(ContainSubstring("capture is not moved to another zone"))
		Expect(msg).ToNot(ContainSubstring(`zone "p"`))
		Expect(plCount(all, "Get", "Route", plZoneNs("p"))).To(BeZero())
		Expect(plCount(all, "Create", "ApprovalRequest", "")).To(BeZero())
	})

	It("H11b: a capture mesh excluding A's zone blocks without relocating capture to P's zone", func() {
		f := newPlFixtures("p")
		f.ecs["c"].Spec.Mesh = &eventv1.MeshConfig{FullMesh: false, ZoneNames: []string{"a3"}}
		h := newPlHarness(f)

		all := h.startup()
		msg := plBlocked(h.listener())
		Expect(msg).To(ContainSubstring(`capture zone "c" for path "` + plPath + `" cannot deliver to observer zone "p": ` +
			`EventConfig "ec-c" of zone "c" does not mesh with delivery zone "p"`))
		Expect(msg).ToNot(ContainSubstring("skipped"))
		Expect(plCount(all, "Get", "Route", plZoneNs("p"))).To(BeZero())
		Expect(plCount(all, "Create", "ApprovalRequest", "")).To(BeZero())
	})

	It("H11c: applied capture that can no longer reach A drains in place and resumes unchanged once it can", func() {
		f := newPlFixtures("a3")
		h := newPlHarness(f)
		l, _ := h.provision()
		plExpectPlacement(l, "c", "a3", "c", f.ecs["c"].Status.ProxyCallbackURLs["a3"])
		oldFP := l.Status.AppliedPlacement.Fingerprint
		rlRef := l.Status.RouteListener.DeepCopy()
		subRefs := append([]ctypes.ObjectRef(nil), l.Status.EventSubscriptions...)

		ec := &eventv1.EventConfig{}
		Expect(h.raw.Get(context.Background(), client.ObjectKeyFromObject(f.ecs["c"]), ec)).To(Succeed())
		entry := ec.Status.ProxyCallbackURLs["a3"]
		delete(ec.Status.ProxyCallbackURLs, "a3")
		h.update(ec)

		// Checkpoint only.
		calls := h.mustReconcile()
		l = h.listener()
		Expect(l.Status.Draining).ToNot(BeNil())
		Expect(l.Status.Draining.Reason).To(Equal("capture zone cannot deliver to observer"))
		Expect(plCountVerb(calls, "Delete")).To(BeZero())
		Expect(plBlocked(l)).To(ContainSubstring(`capture zone "c" for path "` + plPath + `" cannot deliver to observer zone "a3"`))

		// RouteListener before Subscribers, nothing created (drain asserts both).
		calls = append(calls, h.drain(rlRef)...)
		Expect(h.exists(rlRef, &gatewayv1.RouteListener{})).To(BeFalse())
		for i := range subRefs {
			Expect(h.exists(&subRefs[i], &pubsubv1.Subscriber{})).To(BeFalse())
		}
		for _, c := range calls {
			if c.ns == plZoneNs("p") {
				Expect(c.verb).ToNot(BeElementOf("Create", "Get"), "%s %s %s/%s", c.verb, c.kind, c.ns, c.name)
			}
		}
		Expect(h.listener().Status.AppliedPlacement).To(BeNil())

		fresh := &eventv1.EventConfig{}
		Expect(h.raw.Get(context.Background(), client.ObjectKeyFromObject(ec), fresh)).To(Succeed())
		fresh.Status.ProxyCallbackURLs["a3"] = entry
		h.update(fresh)

		calls = h.mustReconcile()
		l = h.listener()
		plExpectPlacement(l, "c", "a3", "c", entry)
		Expect(l.Status.AppliedPlacement.Fingerprint).To(Equal(oldFP))
		Expect(plCount(calls, "Create", "ApprovalRequest", "")).To(BeZero())
		Expect(h.exists(l.Status.RouteListener, &gatewayv1.RouteListener{})).To(BeTrue())
	})

	It("H12: an unverifiable provider binding blocks without trying later candidates", func() {
		f := newPlFixtures("a3")
		f.routes["c"].Labels[cconfig.OwnerUidLabelKey] = "foreign-uid"
		h := newPlHarness(f)
		all := h.startup()
		Expect(plBlocked(h.listener())).To(ContainSubstring(`no ApiExposure with UID "foreign-uid"`))
		Expect(plCount(all, "Get", "Route", plZoneNs("p"))).To(BeZero())
		Expect(plECListed(all, "p")).To(BeFalse())
	})

	It("H12b: an ApiExposure read error with applied capture errors without draining or deleting", func() {
		f := newPlFixtures("c")
		h := newPlHarness(f)
		l, _ := h.provision()
		plExpectPlacement(l, "c", "c", "c", f.ecs["c"].Status.CallbackURL)
		applied := l.Status.AppliedPlacement.DeepCopy()
		rlRef := l.Status.RouteListener.DeepCopy()
		subRefs := append([]ctypes.ObjectRef(nil), l.Status.EventSubscriptions...)

		h.listErr = func(list client.ObjectList) error {
			if _, ok := list.(*apiv1.ApiExposureList); ok {
				return apierrors.NewServiceUnavailable("etcd leader changed")
			}
			return nil
		}
		for range 3 {
			calls, err := h.reconcile()
			Expect(err).To(MatchError(ContainSubstring("etcd leader changed")))
			l = h.listener()
			Expect(l.Status.Draining).To(BeNil())
			Expect(l.Status.AppliedPlacement).To(Equal(applied))
			Expect(plCountVerb(calls, "Delete")).To(BeZero(), "unexpected delete in %+v", calls)
			plExpectNoCaptureWrites(calls)
			Expect(plCount(calls, "Get", "Route", plZoneNs("p"))).To(BeZero())
			ready := meta.FindStatusCondition(l.Status.Conditions, condition.ConditionTypeReady)
			Expect(ready).ToNot(BeNil())
			Expect(ready.Status).To(Equal(metav1.ConditionFalse))
		}

		h.listErr = nil
		calls := h.mustReconcile()
		l = h.listener()
		Expect(l.Status.Draining).To(BeNil())
		Expect(l.Status.AppliedPlacement.Fingerprint).To(Equal(applied.Fingerprint))
		Expect(plCountVerb(calls, "Delete")).To(BeZero())
		Expect(h.exists(rlRef, &gatewayv1.RouteListener{})).To(BeTrue())
		for i := range subRefs {
			Expect(h.exists(&subRefs[i], &pubsubv1.Subscriber{})).To(BeTrue())
		}
	})

	It("H12c: an exposure that became inactive checkpoints first, then drains applied capture", func() {
		f := newPlFixtures("c")
		h := newPlHarness(f)
		l, _ := h.provision()
		oldFP := l.Status.AppliedPlacement.Fingerprint
		rlRef := l.Status.RouteListener.DeepCopy()
		subRefs := append([]ctypes.ObjectRef(nil), l.Status.EventSubscriptions...)

		exposure := &apiv1.ApiExposure{}
		Expect(h.raw.Get(context.Background(), client.ObjectKeyFromObject(f.exposure), exposure)).To(Succeed())
		exposure.Status.Active = false
		h.update(exposure)

		// Checkpoint only: the drain is persisted before anything is deleted.
		calls := h.mustReconcile()
		l = h.listener()
		Expect(l.Status.Draining).ToNot(BeNil())
		Expect(l.Status.Draining.Phase).To(Equal(handler.ExportDrainPhaseStopping))
		Expect(l.Status.Draining.Reason).To(Equal("provider binding invalidated"))
		Expect(l.Status.Draining.OldFingerprint).To(Equal(oldFP))
		Expect(plCountVerb(calls, "Delete")).To(BeZero())
		Expect(plCount(calls, "Get", "Route", plZoneNs("p"))).To(BeZero())
		Expect(plBlocked(l)).To(ContainSubstring("is not active"))
		ready := meta.FindStatusCondition(l.Status.Conditions, condition.ConditionTypeReady)
		Expect(ready).ToNot(BeNil())
		Expect(ready.Status).To(Equal(metav1.ConditionFalse))
		Expect(ready.Message).To(ContainSubstring("is not active"))

		// Stopping deletes the RouteListener before any Subscriber.
		calls = h.mustReconcile()
		Expect(plCount(calls, "Delete", "RouteListener", "")).To(Equal(1))
		Expect(plCount(calls, "Delete", "Subscriber", "")).To(BeZero())
		err := h.raw.Get(context.Background(), rlRef.K8s(), &gatewayv1.RouteListener{})
		Expect(apierrors.IsNotFound(err)).To(BeTrue())
		for i := range subRefs {
			Expect(h.exists(&subRefs[i], &pubsubv1.Subscriber{})).To(BeTrue())
		}

		for pass := 0; h.listener().Status.Draining != nil; pass++ {
			Expect(pass).To(BeNumerically("<", 10), "drain did not complete")
			calls = h.mustReconcile()
			Expect(plCountVerb(calls, "Create")).To(BeZero(), "unexpected create in %+v", calls)
		}
		for i := range subRefs {
			err := h.raw.Get(context.Background(), subRefs[i].K8s(), &pubsubv1.Subscriber{})
			Expect(apierrors.IsNotFound(err)).To(BeTrue())
		}
		l = h.listener()
		Expect(l.Status.AppliedPlacement).To(BeNil())
		Expect(plBlocked(l)).To(ContainSubstring("is not active"))

		calls = h.mustReconcile()
		Expect(h.listener().Status.Draining).To(BeNil())
		Expect(plCountVerb(calls, "Create")).To(BeZero())
		Expect(plCountVerb(calls, "Delete")).To(BeZero())
	})

	It("H13: delivery never falls back when A's zone has no EventConfig", func() {
		f := newPlFixtures("a3")
		f.ecs["a3"] = nil
		h := newPlHarness(f)
		all := h.startup()
		l := h.listener()
		Expect(plBlocked(l)).To(Equal(`no EventConfig found for zone "a3"`))
		ready := meta.FindStatusCondition(l.Status.Conditions, condition.ConditionTypeReady)
		Expect(ready).ToNot(BeNil())
		Expect(ready.Status).To(Equal(metav1.ConditionFalse))
		Expect(ready.Message).To(ContainSubstring("failed to resolve delivery for observer zone"))
		Expect(plCount(all, "Get", "Route", "")).To(BeZero())
		Expect(plCount(all, "Create", "ApprovalRequest", "")).To(BeZero())
	})
})

// plPathMismatch is the Blocked message for a Listener apiBasePath that is not
// spelled like the exposure's basePath plPath.
func plPathMismatch(path string) string {
	return fmt.Sprintf("Listener apiBasePath %q does not match the exposed basePath %q. Use the exact basePath of the API", path, plPath)
}

// plRouteListeners lists the RouteListeners in every namespace.
func (h *plHarness) plRouteListeners() []gatewayv1.RouteListener {
	rls := &gatewayv1.RouteListenerList{}
	ExpectWithOffset(1, h.raw.List(context.Background(), rls)).To(Succeed())
	return rls.Items
}

var _ = Describe("Listener apiBasePath spelling (controller)", func() {
	DescribeTable("P1: a Listener apiBasePath spelled differently from the exposure blocks without requesting approval or capturing",
		func(path string) {
			f := newPlFixtures("c")
			f.listener.Spec.ApiListener.ApiBasePath = path
			h := newPlHarness(f)
			all := h.startup()
			all = append(all, h.mustReconcile()...)

			l := h.listener()
			Expect(plBlocked(l)).To(ContainSubstring(plPathMismatch(path)))
			ready := meta.FindStatusCondition(l.Status.Conditions, condition.ConditionTypeReady)
			Expect(ready).ToNot(BeNil())
			Expect(ready.Status).To(Equal(metav1.ConditionFalse))
			Expect(l.Status.ProviderApprovalRequest).To(BeNil())
			Expect(l.Status.RouteListener).To(BeNil())
			Expect(plCount(all, "Create", "ApprovalRequest", "")).To(BeZero())
			Expect(plCount(all, "Get", "Route", plZoneNs("p"))).To(BeZero())
			plExpectNoCaptureWrites(all)
			Expect(h.plRouteListeners()).To(BeEmpty())
		},
		Entry("trailing slash", plPath+"/"),
		Entry("different case", "/API/v1/orders"),
	)

	It("P2: of two Listeners on the same consumer and Route, the exact path captures and the trailing-slash one blocks", func() {
		f := newPlFixtures("c")
		h := newPlHarness(f)
		l1, _ := h.provision()
		rl1 := &gatewayv1.RouteListener{}
		Expect(h.exists(l1.Status.RouteListener, rl1)).To(BeTrue())
		rl1.Status.Conditions = plReady()
		h.update(rl1)
		for _, sub := range h.ownedSubscribers(l1) {
			sub.Status.Conditions = plReady()
			h.update(&sub)
		}
		h.mustReconcile()
		expectReady := func() {
			ready := meta.FindStatusCondition(h.listener().Status.Conditions, condition.ConditionTypeReady)
			ExpectWithOffset(1, ready).ToNot(BeNil())
			ExpectWithOffset(1, ready.Status).To(Equal(metav1.ConditionTrue), ready.Message)
		}
		expectReady()

		// A second observer with its own SpectreApplication listens on the same
		// consumer and provider with a trailing slash.
		const second = "pl-listener-trailing-slash"
		env := func() map[string]string { return map[string]string{cconfig.EnvironmentLabelKey: plEnv} }
		a2 := plApp("a2-app", "team-a2", "c")
		a2.Labels = env()
		sa2 := f.sa.DeepCopy()
		sa2.ObjectMeta = metav1.ObjectMeta{Name: "pl-sa2", Namespace: plTeamNs, UID: "pl-sa2-uid", Labels: env()}
		sa2.Spec.Application = plAppRef("a2-app")
		sa2.Status.Id = "team-a2--a2-app"
		l2 := f.listener.DeepCopy()
		l2.ObjectMeta = metav1.ObjectMeta{Name: second, Namespace: plTeamNs, UID: "pl-listener-trailing-slash-uid", Labels: env()}
		l2.Spec.Application = ctypes.ObjectRef{Name: "pl-sa2", Namespace: plTeamNs}
		l2.Spec.ApiListener = &spectrev1.ApiListener{ApiBasePath: plPath + "/"}
		for _, o := range []client.Object{a2, sa2, l2} {
			Expect(h.raw.Create(context.Background(), o)).To(Succeed())
		}
		for range 3 {
			calls, err := h.reconcileNamed(second)
			Expect(err).ToNot(HaveOccurred())
			plExpectNoCaptureWrites(calls)
			Expect(plCount(calls, "Create", "ApprovalRequest", "")).To(BeZero())
		}
		l2 = h.listenerNamed(second)
		Expect(plBlocked(l2)).To(ContainSubstring(plPathMismatch(plPath + "/")))
		Expect(l2.Status.AppliedPlacement).To(BeNil())
		Expect(l2.Status.RouteListener).To(BeNil())

		// The Route keeps a single RouteListener, carrying the exposure's path,
		// so the gateway sees no conflicting listener entries for the consumer.
		h.mustReconcile()
		rls := h.plRouteListeners()
		Expect(rls).To(HaveLen(1))
		Expect(rls[0].Name).To(Equal(l1.Status.RouteListener.Name))
		Expect(rls[0].Spec.Route).To(Equal(plRouteRef("c")))
		Expect(rls[0].Spec.Issue).To(Equal(plPath))
		Expect(h.listener().Status.AppliedPlacement).ToNot(BeNil())
		expectReady()
	})

	It("P3: an applied Listener whose apiBasePath is edited to another spelling checkpoints, drains, and resumes unchanged once it is exact again", func() {
		f := newPlFixtures("c")
		h := newPlHarness(f)
		l, _ := h.provision()
		oldFP := l.Status.AppliedPlacement.Fingerprint
		rl := l.Status.RouteListener.DeepCopy()
		subRefs := append([]ctypes.ObjectRef(nil), l.Status.EventSubscriptions...)

		const path = "/API/v1/orders"
		l.Spec.ApiListener.ApiBasePath = path
		h.update(l)

		// Checkpoint only; no later candidate is evaluated.
		calls := h.mustReconcile()
		l = h.listener()
		Expect(l.Status.Draining).ToNot(BeNil())
		// Applied capture is drained from the persisted state before placement
		// runs, and the consumer has no ApiSubscription for the edited spelling.
		Expect(l.Status.Draining.Reason).To(Equal("consumer subscription missing"))
		Expect(l.Status.Draining.OldFingerprint).To(Equal(oldFP))
		Expect(plCountVerb(calls, "Delete")).To(BeZero())
		Expect(plCountVerb(calls, "Create")).To(BeZero())
		Expect(plCount(calls, "Get", "Route", plZoneNs("p"))).To(BeZero())
		Expect(plBlocked(l)).To(ContainSubstring(fmt.Sprintf(
			"consumer application %q has no ApiSubscription for apiBasePath %q", plTeamNs+"/c-app", path)))

		h.drain(rl)
		Expect(apierrors.IsNotFound(h.raw.Get(context.Background(), rl.K8s(), &gatewayv1.RouteListener{}))).To(BeTrue())
		for i := range subRefs {
			Expect(apierrors.IsNotFound(h.raw.Get(context.Background(), subRefs[i].K8s(), &pubsubv1.Subscriber{}))).To(BeTrue())
		}
		Expect(h.listener().Status.AppliedPlacement).To(BeNil())
		Expect(plBlocked(h.listener())).To(ContainSubstring(plPathMismatch(path)))
		h.expectSteadyStop()

		l = h.listener()
		l.Spec.ApiListener.ApiBasePath = plPath
		h.update(l)
		calls = h.mustReconcile()
		l = h.listener()
		plExpectPlacement(l, "c", "c", "c", f.ecs["c"].Status.CallbackURL)
		Expect(l.Status.AppliedPlacement.Fingerprint).To(Equal(oldFP))
		Expect(plCount(calls, "Create", "ApprovalRequest", "")).To(BeZero())
		rls := h.plRouteListeners()
		Expect(rls).To(HaveLen(1))
		Expect(rls[0].Spec.Issue).To(Equal(plPath))
	})

	It("P4: a drained Listener edited to another mismatching spelling reports the new path in Ready", func() {
		f := newPlFixtures("c")
		h := newPlHarness(f)
		l, _ := h.provision()
		rl := l.Status.RouteListener.DeepCopy()

		trailing := plPath + "/"
		l.Spec.ApiListener.ApiBasePath = trailing
		h.update(l)
		h.mustReconcile()
		h.drain(rl)
		Expect(h.listener().Status.AppliedPlacement).To(BeNil())

		const upper = "/API/v1/orders"
		l = h.listener()
		l.Spec.ApiListener.ApiBasePath = upper
		h.update(l)
		calls := h.mustReconcile()
		plExpectNoCaptureWrites(calls)

		l = h.listener()
		Expect(plBlocked(l)).To(ContainSubstring(plPathMismatch(upper)))
		ready := meta.FindStatusCondition(l.Status.Conditions, condition.ConditionTypeReady)
		Expect(ready).ToNot(BeNil())
		Expect(ready.Status).To(Equal(metav1.ConditionFalse))
		Expect(ready.ObservedGeneration).To(Equal(l.Generation))
		Expect(ready.Message).To(ContainSubstring(plPathMismatch(upper)))
		Expect(ready.Message).ToNot(ContainSubstring(fmt.Sprintf("%q", trailing)))
	})
})

// plNoSubscription is the Blocked message for the consumer c-app without an
// ApiSubscription for plPath.
var plNoSubscription = fmt.Sprintf("consumer application %q has no ApiSubscription for apiBasePath %q", plTeamNs+"/c-app", plPath)

var _ = Describe("Listener consumer subscription (controller)", func() {
	// expectBlockedWithoutApproval runs the startup passes and one more and
	// asserts that the Listener blocks on the missing subscription without
	// requesting approval or capturing.
	expectBlockedWithoutApproval := func(h *plHarness) {
		all := h.startup()
		all = append(all, h.mustReconcile()...)

		l := h.listener()
		ExpectWithOffset(1, plBlocked(l)).To(ContainSubstring(plNoSubscription))
		ready := meta.FindStatusCondition(l.Status.Conditions, condition.ConditionTypeReady)
		ExpectWithOffset(1, ready).ToNot(BeNil())
		ExpectWithOffset(1, ready.Status).To(Equal(metav1.ConditionFalse))
		ExpectWithOffset(1, ready.Message).To(ContainSubstring(plNoSubscription))
		ExpectWithOffset(1, l.Status.ProviderApprovalRequest).To(BeNil())
		ExpectWithOffset(1, l.Status.ConsumerApprovalRequest).To(BeNil())
		ExpectWithOffset(1, l.Status.Draining).To(BeNil())
		ExpectWithOffset(1, l.Status.RouteListener).To(BeNil())
		ExpectWithOffset(1, plCount(all, "Create", "ApprovalRequest", "")).To(BeZero())
		ExpectWithOffset(1, plCount(all, "Create", "Approval", "")).To(BeZero())
		plExpectNoCaptureWrites(all)
		ExpectWithOffset(1, h.plRouteListeners()).To(BeEmpty())
	}

	It("C1: a consumer without an ApiSubscription blocks without requesting approval or capturing", func() {
		f := newPlFixtures("c")
		f.subscription = nil
		expectBlockedWithoutApproval(newPlHarness(f))
	})

	DescribeTable("C2: an ApiSubscription that does not subscribe the consumer to the path blocks without requesting approval or capturing",
		func(mutate func(s *apiv1.ApiSubscription)) {
			f := newPlFixtures("c")
			mutate(f.subscription)
			expectBlockedWithoutApproval(newPlHarness(f))
		},
		Entry("another apiBasePath", func(s *apiv1.ApiSubscription) { s.Spec.ApiBasePath = "/api/v1/other" }),
		Entry("the path spelled with a trailing slash", func(s *apiv1.ApiSubscription) { s.Spec.ApiBasePath = plPath + "/" }),
		Entry("another requestor Application", func(s *apiv1.ApiSubscription) { s.Spec.Requestor.Application.Name = "a-app" }),
		Entry("a requestor Application in another namespace", func(s *apiv1.ApiSubscription) {
			s.Spec.Requestor.Application.Namespace = "other-team"
		}),
		Entry("a requestor without namespace", func(s *apiv1.ApiSubscription) { s.Spec.Requestor.Application.Namespace = "" }),
		Entry("only a subscription to another organization's API", func(s *apiv1.ApiSubscription) {
			s.Spec.Organization = "remote-org"
		}),
		Entry("an ApiSubscription being deleted", func(s *apiv1.ApiSubscription) {
			s.DeletionTimestamp = new(metav1.Now())
			s.Finalizers = []string{"test.example/keep"}
		}),
	)

	// moveConsumer places C and its ApiSubscription in ns; the Listener and the
	// SpectreApplication stay in plTeamNs.
	moveConsumer := func(f *plFixtures, ns string) {
		f.apps[0].Namespace = ns
		f.listener.Spec.Consumer.Namespace = ns
		f.subscription.Namespace = ns
		f.subscription.Spec.Requestor.Application.Namespace = ns
	}

	It("C3c: a consumer and its ApiSubscription in another namespace than the Listener let the Listener request approval and capture", func() {
		f := newPlFixtures("c")
		moveConsumer(f, "pl-consumer-team")
		h := newPlHarness(f)
		l, _ := h.provision()
		plExpectPlacement(l, "c", "c", "c", f.ecs["c"].Status.CallbackURL)
	})

	It("C3d: an ApiSubscription outside the consumer's namespace blocks, even when its requestor names the consumer", func() {
		f := newPlFixtures("c")
		moveConsumer(f, "pl-consumer-team")
		f.subscription.Namespace = "pl-third-team"
		h := newPlHarness(f)
		h.startup()
		l := h.listener()
		Expect(plBlocked(l)).To(ContainSubstring(fmt.Sprintf(
			"consumer application %q has no ApiSubscription for apiBasePath %q", "pl-consumer-team/c-app", plPath)))
		Expect(l.Status.ProviderApprovalRequest).To(BeNil())
		Expect(l.Status.ConsumerApprovalRequest).To(BeNil())
	})

	It("C3b: a local subscription next to a subscription to another organization's API lets the Listener request approval and capture", func() {
		f := newPlFixtures("c")
		remote := f.subscription.DeepCopy()
		remote.Name = "c-app--api-v1-orders--remote-org"
		remote.Spec.Organization = "remote-org"
		remote.Labels = map[string]string{cconfig.EnvironmentLabelKey: plEnv}
		h := newPlHarness(f)
		Expect(h.raw.Create(context.Background(), remote)).To(Succeed())
		l, _ := h.provision()
		plExpectPlacement(l, "c", "c", "c", f.ecs["c"].Status.CallbackURL)
	})

	It("C4: applied capture whose consumer ApiSubscription is deleted checkpoints, drains, and resumes unchanged once it is recreated", func() {
		f := newPlFixtures("c")
		h := newPlHarness(f)
		l, _ := h.provision()
		oldFP := l.Status.AppliedPlacement.Fingerprint
		rl := l.Status.RouteListener.DeepCopy()
		subRefs := append([]ctypes.ObjectRef(nil), l.Status.EventSubscriptions...)

		Expect(h.raw.Delete(context.Background(), f.subscription.DeepCopy())).To(Succeed())

		// Checkpoint only: the drain is persisted before anything is deleted.
		calls := h.mustReconcile()
		l = h.listener()
		Expect(l.Status.Draining).ToNot(BeNil())
		Expect(l.Status.Draining.Phase).To(Equal(handler.ExportDrainPhaseStopping))
		Expect(l.Status.Draining.Reason).To(Equal("consumer subscription missing"))
		Expect(l.Status.Draining.OldFingerprint).To(Equal(oldFP))
		Expect(plCountVerb(calls, "Delete")).To(BeZero())
		Expect(plCountVerb(calls, "Create")).To(BeZero())
		Expect(plBlocked(l)).To(ContainSubstring(plNoSubscription))

		h.drain(rl)
		Expect(apierrors.IsNotFound(h.raw.Get(context.Background(), rl.K8s(), &gatewayv1.RouteListener{}))).To(BeTrue())
		for i := range subRefs {
			Expect(apierrors.IsNotFound(h.raw.Get(context.Background(), subRefs[i].K8s(), &pubsubv1.Subscriber{}))).To(BeTrue())
		}
		Expect(h.listener().Status.AppliedPlacement).To(BeNil())
		Expect(plBlocked(h.listener())).To(ContainSubstring(plNoSubscription))
		h.expectSteadyStop()

		sub := f.subscription.DeepCopy()
		sub.ResourceVersion = ""
		Expect(h.raw.Create(context.Background(), sub)).To(Succeed())
		calls = h.mustReconcile()
		l = h.listener()
		plExpectPlacement(l, "c", "c", "c", f.ecs["c"].Status.CallbackURL)
		Expect(l.Status.AppliedPlacement.Fingerprint).To(Equal(oldFP))
		Expect(plCount(calls, "Create", "ApprovalRequest", "")).To(BeZero())
	})

	It("C5: an ApiSubscription read error with applied capture errors without draining or deleting", func() {
		f := newPlFixtures("c")
		h := newPlHarness(f)
		l, _ := h.provision()
		applied := l.Status.AppliedPlacement.DeepCopy()

		h.listErr = func(list client.ObjectList) error {
			if _, ok := list.(*apiv1.ApiSubscriptionList); ok {
				return apierrors.NewServiceUnavailable("etcd leader changed")
			}
			return nil
		}
		for range 3 {
			calls, err := h.reconcile()
			Expect(err).To(MatchError(ContainSubstring("etcd leader changed")))
			Expect(err.Error()).NotTo(ContainSubstring("failed to resolve placement"))
			l = h.listener()
			Expect(l.Status.Draining).To(BeNil())
			Expect(l.Status.AppliedPlacement).To(Equal(applied))
			Expect(plCountVerb(calls, "Delete")).To(BeZero(), "unexpected delete in %+v", calls)
			plExpectNoCaptureWrites(calls)
		}

		h.listErr = nil
		calls := h.mustReconcile()
		l = h.listener()
		Expect(l.Status.Draining).To(BeNil())
		Expect(l.Status.AppliedPlacement.Fingerprint).To(Equal(applied.Fingerprint))
		Expect(plCountVerb(calls, "Delete")).To(BeZero())
	})

	It("C6: a Listener whose pending requests lose the consumer ApiSubscription blocks, withdraws them, and requests approval again once it is recreated", func() {
		f := newPlFixtures("c")
		h := newPlHarness(f)
		h.startup()
		l := h.listener()
		Expect(l.Status.ProviderApprovalRequest).ToNot(BeNil())
		Expect(l.Status.ConsumerApprovalRequest).ToNot(BeNil())
		Expect(h.plApprovalRequests()).To(HaveLen(2))

		Expect(h.raw.Delete(context.Background(), f.subscription.DeepCopy())).To(Succeed())
		calls := h.mustReconcile()
		l = h.listener()
		Expect(plBlocked(l)).To(ContainSubstring(plNoSubscription))
		Expect(l.Status.ProviderApprovalRequest).To(BeNil())
		Expect(l.Status.ConsumerApprovalRequest).To(BeNil())
		Expect(l.Status.Draining).To(BeNil())
		Expect(h.plApprovalRequests()).To(BeEmpty())
		Expect(plCount(calls, "Delete", "ApprovalRequest", "")).To(Equal(2))
		plExpectNoCaptureWrites(calls)
		h.expectSteadyStop()

		sub := f.subscription.DeepCopy()
		sub.ResourceVersion = ""
		Expect(h.raw.Create(context.Background(), sub)).To(Succeed())
		calls = h.mustReconcile()
		l = h.listener()
		Expect(plCount(calls, "Create", "ApprovalRequest", "")).To(Equal(2))
		Expect(l.Status.ProviderApprovalRequest).ToNot(BeNil())
		Expect(l.Status.ConsumerApprovalRequest).ToNot(BeNil())
		Expect(h.plApprovalRequests()).To(HaveLen(2))
	})

	It("C6b: a withdrawn request kept Terminating by a finalizer is not deleted again", func() {
		f := newPlFixtures("c")
		h := newPlHarness(f)
		h.startup()
		ctx := context.Background()
		list := &approvalv1.ApprovalRequestList{}
		Expect(h.raw.List(ctx, list, client.InNamespace(plTeamNs))).To(Succeed())
		Expect(list.Items).To(HaveLen(2))
		for i := range list.Items {
			ar := &list.Items[i]
			ar.Finalizers = []string{"test.example/keep"}
			h.update(ar)
		}

		Expect(h.raw.Delete(ctx, f.subscription.DeepCopy())).To(Succeed())
		calls := h.mustReconcile()
		Expect(plCount(calls, "Delete", "ApprovalRequest", "")).To(Equal(2))
		l := h.listener()
		Expect(l.Status.ProviderApprovalRequest).To(BeNil())
		Expect(l.Status.ConsumerApprovalRequest).To(BeNil())
		Expect(h.raw.List(ctx, list, client.InNamespace(plTeamNs))).To(Succeed())
		Expect(list.Items).To(HaveLen(2))
		for i := range list.Items {
			Expect(list.Items[i].DeletionTimestamp).ToNot(BeNil())
		}

		for range 2 {
			calls = h.mustReconcile()
			Expect(plCount(calls, "Delete", "ApprovalRequest", "")).To(BeZero())
			Expect(plBlocked(h.listener())).To(ContainSubstring(plNoSubscription))
		}
	})

	It("C7: granted requests survive a lost consumer ApiSubscription, and recreating it provisions without a new request", func() {
		f := newPlFixtures("c")
		h := newPlHarness(f)
		h.startup()
		h.grant()
		granted := h.plApprovalRequests()
		Expect(granted).To(HaveLen(2))

		Expect(h.raw.Delete(context.Background(), f.subscription.DeepCopy())).To(Succeed())
		calls := h.mustReconcile()
		l := h.listener()
		Expect(plBlocked(l)).To(ContainSubstring(plNoSubscription))
		Expect(plCount(calls, "Delete", "ApprovalRequest", "")).To(BeZero())
		Expect(plCount(calls, "Delete", "Approval", "")).To(BeZero())
		Expect(h.plApprovalRequests()).To(ConsistOf(granted))
		Expect(l.Status.ProviderApprovalRequest).ToNot(BeNil())
		Expect(l.Status.ConsumerApprovalRequest).ToNot(BeNil())
		Expect(l.Status.AppliedPlacement).To(BeNil())
		plExpectNoCaptureWrites(calls)

		sub := f.subscription.DeepCopy()
		sub.ResourceVersion = ""
		Expect(h.raw.Create(context.Background(), sub)).To(Succeed())
		calls = h.mustReconcile()
		l = h.listener()
		plExpectPlacement(l, "c", "c", "c", f.ecs["c"].Status.CallbackURL)
		Expect(plCount(calls, "Create", "ApprovalRequest", "")).To(BeZero())
		Expect(plCount(calls, "Create", "Approval", "")).To(BeZero())
	})
})

var _ = Describe("Listener consumer subscription while the topology is not ready (controller)", func() {
	notReady := func(h *plHarness, name string) {
		app := &applicationv1.Application{}
		ExpectWithOffset(1, h.raw.Get(context.Background(), k8stypes.NamespacedName{Name: name, Namespace: plTeamNs}, app)).To(Succeed())
		app.Status.Conditions = []metav1.Condition{{Type: condition.ConditionTypeReady, Status: metav1.ConditionFalse, Reason: "NotReady"}}
		h.update(app)
	}

	DescribeTable("D1: applied capture whose consumer ApiSubscription is deleted drains and withdraws pending requests while the topology is not ready",
		func(breakTopology func(h *plHarness, f *plFixtures)) {
			f := newPlFixtures("c")
			h := newPlHarness(f)
			l, _ := h.provision()
			oldFP := l.Status.AppliedPlacement.Fingerprint
			rl := l.Status.RouteListener.DeepCopy()

			// A request that still waits for a decision next to running capture.
			pending := &approvalv1.ApprovalRequest{}
			Expect(h.raw.Get(context.Background(), l.Status.ConsumerApprovalRequest.K8s(), pending)).To(Succeed())
			pending.Spec.State = approvalv1.ApprovalStatePending
			h.update(pending)

			breakTopology(h, f)
			Expect(h.raw.Delete(context.Background(), f.subscription.DeepCopy())).To(Succeed())

			// Checkpoint only: the drain is persisted before anything is deleted.
			calls := h.mustReconcile()
			l = h.listener()
			Expect(l.Status.Draining).ToNot(BeNil())
			Expect(l.Status.Draining.Phase).To(Equal(handler.ExportDrainPhaseStopping))
			Expect(l.Status.Draining.Reason).To(Equal("consumer subscription missing"))
			Expect(l.Status.Draining.OldFingerprint).To(Equal(oldFP))
			Expect(plBlocked(l)).To(ContainSubstring(plNoSubscription))
			ready := meta.FindStatusCondition(l.Status.Conditions, condition.ConditionTypeReady)
			Expect(ready).ToNot(BeNil())
			Expect(ready.Status).To(Equal(metav1.ConditionFalse))
			Expect(ready.Message).To(ContainSubstring(plNoSubscription))
			Expect(l.Status.ConsumerApprovalRequest).To(BeNil())
			Expect(l.Status.ProviderApprovalRequest).ToNot(BeNil())
			Expect(plCount(calls, "Delete", "ApprovalRequest", "")).To(Equal(1))
			plExpectNoCaptureWrites(calls)
			Expect(h.exists(rl, &gatewayv1.RouteListener{})).To(BeTrue())

			h.drain(rl)
			Expect(h.exists(rl, &gatewayv1.RouteListener{})).To(BeFalse())
			Expect(h.listener().Status.AppliedPlacement).To(HaveField("Fingerprint", BeEmpty()))
		},
		Entry("the provider Application is not ready", func(h *plHarness, _ *plFixtures) { notReady(h, "p-app") }),
		Entry("the consumer Application is not ready", func(h *plHarness, _ *plFixtures) { notReady(h, "c-app") }),
		Entry("the observer Application is not ready", func(h *plHarness, _ *plFixtures) { notReady(h, "a-app") }),
		Entry("the SpectreApplication has no application id", func(h *plHarness, f *plFixtures) {
			sa := f.sa.DeepCopy()
			Expect(h.raw.Get(context.Background(), client.ObjectKeyFromObject(sa), sa)).To(Succeed())
			sa.Status.Id = ""
			h.update(sa)
		}),
	)

	It("D2: an ApiSubscription read error while the topology is not ready leaves applied capture untouched", func() {
		f := newPlFixtures("c")
		h := newPlHarness(f)
		l, _ := h.provision()
		applied := l.Status.AppliedPlacement.DeepCopy()
		notReady(h, "p-app")
		Expect(h.raw.Delete(context.Background(), f.subscription.DeepCopy())).To(Succeed())

		h.listErr = func(list client.ObjectList) error {
			if _, ok := list.(*apiv1.ApiSubscriptionList); ok {
				return apierrors.NewServiceUnavailable("etcd leader changed")
			}
			return nil
		}
		for range 3 {
			calls, err := h.reconcile()
			Expect(err).To(MatchError(ContainSubstring("etcd leader changed")))
			l = h.listener()
			Expect(l.Status.Draining).To(BeNil())
			Expect(l.Status.AppliedPlacement).To(Equal(applied))
			Expect(plCountVerb(calls, "Delete")).To(BeZero(), "unexpected delete in %+v", calls)
			plExpectNoCaptureWrites(calls)
		}

		h.listErr = nil
		h.mustReconcile()
		Expect(h.listener().Status.Draining).ToNot(BeNil())
		Expect(h.listener().Status.Draining.Reason).To(Equal("consumer subscription missing"))
	})

	It("D3: with nothing applied a missing subscription while the topology is not ready reports the topology and withdraws nothing", func() {
		f := newPlFixtures("c")
		h := newPlHarness(f)
		h.startup()
		Expect(h.plApprovalRequests()).To(HaveLen(2))
		notReady(h, "p-app")
		Expect(h.raw.Delete(context.Background(), f.subscription.DeepCopy())).To(Succeed())

		calls := h.mustReconcile()
		l := h.listener()
		Expect(plBlocked(l)).To(ContainSubstring("is not ready"))
		Expect(plBlocked(l)).ToNot(ContainSubstring(plNoSubscription))
		Expect(l.Status.Draining).To(BeNil())
		Expect(l.Status.ProviderApprovalRequest).ToNot(BeNil())
		Expect(l.Status.ConsumerApprovalRequest).ToNot(BeNil())
		Expect(h.plApprovalRequests()).To(HaveLen(2))
		Expect(plCountVerb(calls, "Delete")).To(BeZero())
	})

	// moveConsumerToEnvironment gives the Listener a consumer without namespace
	// and puts the consumer and its ApiSubscription in the environment namespace,
	// which an empty namespace names.
	moveConsumerToEnvironment := func(f *plFixtures) {
		f.apps[0].Namespace = plEnv
		f.listener.Spec.Consumer.Namespace = ""
		f.subscription.Namespace = plEnv
		f.subscription.Spec.Requestor.Application.Namespace = plEnv
	}
	plEnvNoSubscription := fmt.Sprintf("consumer application %q has no ApiSubscription for apiBasePath %q", plEnv+"/c-app", plPath)

	It("D4: a consumer without namespace is read in the environment namespace while the topology is not ready", func() {
		f := newPlFixtures("c")
		moveConsumerToEnvironment(f)
		h := newPlHarness(f)
		l, _ := h.provision()
		rl := l.Status.RouteListener.DeepCopy()
		notReady(h, "p-app")
		Expect(h.raw.Delete(context.Background(), f.subscription.DeepCopy())).To(Succeed())

		h.mustReconcile()
		l = h.listener()
		Expect(l.Status.Draining).ToNot(BeNil())
		Expect(l.Status.Draining.Reason).To(Equal("consumer subscription missing"))
		Expect(plBlocked(l)).To(ContainSubstring(plEnvNoSubscription))
		h.drain(rl)
		Expect(h.exists(rl, &gatewayv1.RouteListener{})).To(BeFalse())
	})

	It("D5: with a consumer without namespace, a requestor without namespace does not satisfy the check", func() {
		f := newPlFixtures("c")
		moveConsumerToEnvironment(f)
		f.subscription.Spec.Requestor.Application.Namespace = ""
		h := newPlHarness(f)
		h.startup()
		l := h.listener()
		Expect(plBlocked(l)).To(ContainSubstring(plEnvNoSubscription))
		Expect(l.Status.ProviderApprovalRequest).To(BeNil())
		Expect(l.Status.ConsumerApprovalRequest).To(BeNil())
	})
})

// plApprovalRequests returns the names of the ApprovalRequests in plTeamNs.
func (h *plHarness) plApprovalRequests() []string {
	list := &approvalv1.ApprovalRequestList{}
	ExpectWithOffset(1, h.raw.List(context.Background(), list, client.InNamespace(plTeamNs))).To(Succeed())
	names := make([]string, 0, len(list.Items))
	for i := range list.Items {
		names = append(names, list.Items[i].Name)
	}
	return names
}

var _ = Describe("Listener event environment (controller)", func() {
	It("E1: a capture EventStore subscribing with another environment than the capture realm blocks without relocating capture to P's zone", func() {
		f := newPlFixtures("a3")
		f.ecs["c"].Spec.OverwriteEnvironmentName = "custom-env"
		f.stores["c"].Spec.OverwriteEnvironmentName = "custom-env"
		h := newPlHarness(f)

		all := h.startup()
		want := `capture zone "c" publishes events with environment "default" (identity realm of the zone: Environment spec.realmName, else the Environment name) ` +
			`but its EventStore "pl-env--c/es-c" subscribes with environment "custom-env" (EventConfig spec.overwriteEnvironmentName); Galaxy would drop every event; ` +
			`set EventConfig "pl-env--c/ec-c" spec.overwriteEnvironmentName or Environment "pl-env/pl-env" spec.realmName to match`
		l := h.listener()
		Expect(plBlocked(l)).To(Equal(want))
		Expect(meta.FindStatusCondition(l.Status.Conditions, condition.ConditionTypeReady).Message).To(Equal(want))
		Expect(plCount(all, "Get", "Route", plZoneNs("p"))).To(BeZero())
		Expect(plCount(all, "Create", "ApprovalRequest", "")).To(BeZero())
		plExpectNoCaptureWrites(all)
	})

	It("E2: an observer EventStore subscribing with another environment than the observer realm blocks", func() {
		f := newPlFixtures("a3")
		f.ecs["a3"].Spec.OverwriteEnvironmentName = ""
		f.stores["a3"].Spec.OverwriteEnvironmentName = plEnv
		h := newPlHarness(f)

		all := h.startup()
		want := `observer zone "a3" publishes events with environment "default" (identity realm of the zone: Environment spec.realmName, else the Environment name) ` +
			`but its EventStore "pl-env--a3/es-a3" subscribes with environment "pl-env" (Control Plane environment name, copied by the event operator); ` +
			`Galaxy would drop every event; ` +
			`set EventConfig "pl-env--a3/ec-a3" spec.overwriteEnvironmentName or Environment "pl-env/pl-env" spec.realmName to match`
		l := h.listener()
		Expect(plBlocked(l)).To(Equal(want))
		Expect(meta.FindStatusCondition(l.Status.Conditions, condition.ConditionTypeReady).Message).To(Equal(want))
		Expect(plCount(all, "Get", "Route", "")).To(BeZero())
		Expect(plCount(all, "Create", "ApprovalRequest", "")).To(BeZero())
		plExpectNoCaptureWrites(all)
	})

	DescribeTable("E3: an environment mismatch after provisioning drains in place and resumes unchanged once it is fixed",
		func(breakEnv, fixEnv func(h *plHarness, f *plFixtures), want string) {
			f := newPlFixtures("a3")
			h := newPlHarness(f)
			l, _ := h.provision()
			oldFP := l.Status.AppliedPlacement.Fingerprint
			rlRef := l.Status.RouteListener.DeepCopy()

			breakEnv(h, f)
			calls := h.mustReconcile()
			l = h.listener()
			Expect(l.Status.Draining).ToNot(BeNil())
			Expect(l.Status.Draining.Reason).To(Equal("event environment mismatch"))
			Expect(plCountVerb(calls, "Delete")).To(BeZero())
			Expect(plBlocked(l)).To(Equal(want))
			ready := meta.FindStatusCondition(l.Status.Conditions, condition.ConditionTypeReady)
			Expect(ready).ToNot(BeNil())
			Expect(ready.Status).To(Equal(metav1.ConditionFalse))
			Expect(ready.Message).To(Equal(want))

			h.drain(rlRef)
			Expect(h.exists(rlRef, &gatewayv1.RouteListener{})).To(BeFalse())
			Expect(h.listener().Status.AppliedPlacement).To(BeNil())

			fixEnv(h, f)
			calls = h.mustReconcile()
			l = h.listener()
			plExpectPlacement(l, "c", "a3", "c", f.ecs["c"].Status.ProxyCallbackURLs["a3"])
			Expect(l.Status.AppliedPlacement.Fingerprint).To(Equal(oldFP))
			Expect(plCount(calls, "Create", "ApprovalRequest", "")).To(BeZero())
		},
		Entry("capture EventStore",
			func(h *plHarness, f *plFixtures) { h.setOverwrite("c", "custom-env") },
			func(h *plHarness, f *plFixtures) { h.setOverwrite("c", "default") },
			`capture zone "c" publishes events with environment "default" (identity realm of the zone: Environment spec.realmName, else the Environment name) `+
				`but its EventStore "pl-env--c/es-c" subscribes with environment "custom-env" `+
				`(EventStore not yet updated by the event operator, EventConfig resolves to "default"); Galaxy would drop every event; `+
				`set EventConfig "pl-env--c/ec-c" spec.overwriteEnvironmentName or Environment "pl-env/pl-env" spec.realmName to match`),
		Entry("observer EventStore",
			func(h *plHarness, f *plFixtures) { h.setOverwrite("a3", "custom-env") },
			func(h *plHarness, f *plFixtures) { h.setOverwrite("a3", "default") },
			`observer zone "a3" publishes events with environment "default" (identity realm of the zone: Environment spec.realmName, else the Environment name) `+
				`but its EventStore "pl-env--a3/es-a3" subscribes with environment "custom-env" `+
				`(EventStore not yet updated by the event operator, EventConfig resolves to "default"); Galaxy would drop every event; `+
				`set EventConfig "pl-env--a3/ec-a3" spec.overwriteEnvironmentName or Environment "pl-env/pl-env" spec.realmName to match`),
	)

	It("E4: matching environments from the Control Plane environment fallback provision with the same fingerprint", func() {
		ref := newPlFixtures("a3")
		refL, _ := newPlHarness(ref).provision()

		f := newPlFixtures("a3")
		for _, z := range plZones {
			f.ecs[z].Spec.OverwriteEnvironmentName = ""
			f.stores[z].Spec.OverwriteEnvironmentName = ""
			f.zones[z].Status.RealmName = plEnv
			f.realms[z].Status.IssuerUrl = "https://iris." + z + ".example/auth/realms/" + plEnv
		}
		h := newPlHarness(f)
		l, _ := h.provision()
		plExpectPlacement(l, "c", "a3", "c", f.ecs["c"].Status.ProxyCallbackURLs["a3"])
		Expect(l.Status.AppliedPlacement.Fingerprint).To(Equal(refL.Status.AppliedPlacement.Fingerprint))

		calls := h.mustReconcile()
		Expect(h.listener().Status.Draining).To(BeNil())
		plExpectNoCaptureWrites(calls)
	})

	DescribeTable("E6: a realm other than \"default\" with an EventStore subscribing with \"default\" warns without blocking or draining",
		func(alias func(f *plFixtures), want string) {
			ref := newPlFixtures("a3")
			refL, _ := newPlHarness(ref).provision()

			f := newPlFixtures("a3")
			alias(f)
			h := newPlHarness(f)
			rec := record.NewFakeRecorder(1000)
			h.ctrl = cc.NewController(&handler.ListenerHandler{}, h.raw, rec)
			l, _ := h.provision()
			plExpectPlacement(l, "c", "a3", "c", f.ecs["c"].Status.ProxyCallbackURLs["a3"])
			Expect(l.Status.AppliedPlacement.Fingerprint).To(Equal(refL.Status.AppliedPlacement.Fingerprint))

			calls := h.mustReconcile()
			l = h.listener()
			Expect(l.Status.Draining).To(BeNil())
			plExpectNoCaptureWrites(calls)
			processing := meta.FindStatusCondition(l.Status.Conditions, condition.ConditionTypeProcessing)
			Expect(processing).ToNot(BeNil())
			Expect(processing.Reason).ToNot(Equal(condition.ReasonBlocked))

			var warnings []string
			for len(rec.Events) > 0 {
				if e := <-rec.Events; strings.HasPrefix(e, "Warning EnvironmentAliasAssumed ") {
					warnings = append(warnings, e)
				}
			}
			Expect(warnings).ToNot(BeEmpty())
			Expect(warnings).To(HaveEach("Warning EnvironmentAliasAssumed " + want))
		},
		Entry("capture zone realm",
			func(f *plFixtures) {
				f.realms["c"].Status.IssuerUrl = "https://iris.c.example/auth/realms/custom-env"
			},
			`capture zone "c" publishes events with environment "custom-env" (identity realm of the zone: Environment spec.realmName, else the Environment name) `+
				`but its EventStore "pl-env--c/es-c" subscribes with environment "default" (EventConfig spec.overwriteEnvironmentName); `+
				`events are delivered only if the Horizon `+
				`defaultEnvironment of Starlight and Galaxy is "custom-env"`),
		Entry("observer zone realm",
			func(f *plFixtures) { f.zones["a3"].Status.RealmName = "custom-env" },
			`observer zone "a3" publishes events with environment "custom-env" (identity realm of the zone: Environment spec.realmName, else the Environment name) `+
				`but its EventStore "pl-env--a3/es-a3" subscribes with environment "default" (EventConfig spec.overwriteEnvironmentName); `+
				`events are delivered only if the Horizon `+
				`defaultEnvironment of Starlight and Galaxy is "custom-env"`),
	)

	DescribeTable("E5: realm status that is missing after provisioning blocks without draining",
		func(unset func(h *plHarness), want string) {
			f := newPlFixtures("a3")
			h := newPlHarness(f)
			l, _ := h.provision()
			applied := l.Status.AppliedPlacement.DeepCopy()

			unset(h)
			calls := h.mustReconcile()
			l = h.listener()
			Expect(plBlocked(l)).To(ContainSubstring(want))
			Expect(l.Status.Draining).To(BeNil())
			Expect(l.Status.AppliedPlacement).To(Equal(applied))
			plExpectNoCaptureWrites(calls)
		},
		Entry("observer zone without RealmName", func(h *plHarness) { h.setRealmName("a3", "") }, `zone "a3" has no RealmName in status`),
		Entry("capture Realm without IssuerUrl", func(h *plHarness) {
			realm := &identityv1.Realm{}
			Expect(h.raw.Get(context.Background(), k8stypes.NamespacedName{Name: "realm-c", Namespace: plEnv}, realm)).To(Succeed())
			realm.Status.IssuerUrl = ""
			h.update(realm)
		}, `identity Realm "realm-c" has no IssuerUrl in status`),
	)
})

// setOverwrite sets the persisted overwriteEnvironmentName of zone's EventStore.
func (h *plHarness) setOverwrite(zone, env string) {
	es := &pubsubv1.EventStore{}
	ExpectWithOffset(1, h.raw.Get(context.Background(), k8stypes.NamespacedName{Name: "es-" + zone, Namespace: plZoneNs(zone)}, es)).To(Succeed())
	es.Spec.OverwriteEnvironmentName = env
	h.update(es)
}

// setRealmName sets the persisted Status.RealmName of zone.
func (h *plHarness) setRealmName(zone, realmName string) {
	z := &adminv1.Zone{}
	ExpectWithOffset(1, h.raw.Get(context.Background(), k8stypes.NamespacedName{Name: zone, Namespace: plEnv}, z)).To(Succeed())
	z.Status.RealmName = realmName
	h.update(z)
}

var _ = Describe("Listener capture stop (controller)", func() {
	It("S1: a rejected never-provisioned Listener leaves the generic Publisher in its consumer zone alone", func() {
		f := newPlFixtures("c")
		h := newPlHarness(f)
		h.seedPublisher("c")
		h.startup()
		h.rejectRequest("provider")

		for range 3 {
			calls := h.mustReconcile()
			l := h.listener()
			ready := meta.FindStatusCondition(l.Status.Conditions, condition.ConditionTypeReady)
			Expect(ready).ToNot(BeNil())
			Expect(ready.Reason).To(Equal(condition.ReasonAccessDenied))
			Expect(l.Status.Draining).To(BeNil())
			plExpectNoCaptureWrites(calls)
			Expect(plCount(calls, "Get", "Publisher", "")).To(BeZero())
			Expect(plCount(calls, "List", "SubscriberList", plZoneNs("c"))).To(BeZero())
			Expect(h.publisherExists("c")).To(BeTrue())
		}
	})

	DescribeTable("S2: a denial after partial provisioning checkpoints, then drains the RouteListener and the Subscriber and keeps the Publisher",
		func(stop func(h *plHarness), reason string) {
			f := newPlFixtures("c")
			h := newPlHarness(f)
			rl, rq := h.partialProvision()
			Expect(h.publisherExists("c")).To(BeTrue())
			stop(h)

			// Checkpoint only.
			calls := h.mustReconcile()
			l := h.listener()
			Expect(l.Status.Draining).ToNot(BeNil())
			Expect(l.Status.Draining.Phase).To(Equal(handler.ExportDrainPhaseStopping))
			Expect(l.Status.Draining.Reason).To(Equal(reason))
			Expect(l.Status.Draining.OldRouteListeners).To(ConsistOf(*rl))
			Expect(l.Status.Draining.OldSubscribers).To(ConsistOf(*rq))
			Expect(plCountVerb(calls, "Delete")).To(BeZero())
			Expect(plCountVerb(calls, "Create")).To(BeZero())

			// Stopping deletes the RouteListener only.
			calls = h.mustReconcile()
			Expect(plCount(calls, "Delete", "RouteListener", "")).To(Equal(1))
			Expect(plCount(calls, "Delete", "Subscriber", "")).To(BeZero())
			Expect(plCount(calls, "Delete", "Publisher", "")).To(BeZero())
			for _, c := range calls {
				if c.verb == "Delete" {
					Expect(c.precond).To(BeTrue(), "Delete %s without UID+RV preconditions", c.kind)
				}
			}

			calls = h.drain(rl)
			Expect(plCount(calls, "Delete", "Subscriber", "")).To(Equal(1))
			Expect(plCount(calls, "Delete", "Publisher", "")).To(BeZero())
			Expect(h.exists(rl, &gatewayv1.RouteListener{})).To(BeFalse())
			Expect(h.exists(rq, &pubsubv1.Subscriber{})).To(BeFalse())
			Expect(h.publisherExists("c")).To(BeTrue())

			h.expectSteadyStop()
		},
		Entry("rejected current ApprovalRequest (early restriction)", func(h *plHarness) { h.rejectRequest("provider") },
			"approval request rejected (provider gate, early restriction)"),
		Entry("suspended Approval (early restriction)", func(h *plHarness) { h.suspendApproval() },
			"early restriction (provider gate)"),
	)

	It("S3: no remaining candidate after partial provisioning drains P's zone and keeps the Publishers in both zones", func() {
		f := newPlFixtures("c")
		f.routes["c"].Spec.PassThrough = true // capture lands in P's zone
		h := newPlHarness(f)
		h.seedPublisher("c") // another Listener's fresh Publisher in C's zone
		rl, rq := h.partialProvision()
		Expect(rl.Namespace).To(Equal(plZoneNs("p")))
		Expect(rq.Namespace).To(Equal(plZoneNs("p")))
		Expect(h.publisherExists("p")).To(BeTrue())

		route := &gatewayv1.Route{}
		Expect(h.exists(new(plRouteRef("p")), route)).To(BeTrue())
		route.Spec.PassThrough = true
		h.update(route)

		// Checkpoint only.
		calls := h.mustReconcile()
		l := h.listener()
		Expect(l.Status.Draining).ToNot(BeNil())
		Expect(l.Status.Draining.Reason).To(Equal("no supported capture placement"))
		Expect(plCountVerb(calls, "Delete")).To(BeZero())
		Expect(plBlocked(l)).To(ContainSubstring("pass-through"))

		calls = h.drain(rl)
		Expect(plCount(calls, "Delete", "RouteListener", "")).To(Equal(1))
		Expect(plCount(calls, "Delete", "Subscriber", "")).To(Equal(1))
		Expect(plCount(calls, "Delete", "Publisher", "")).To(BeZero())
		Expect(h.exists(rq, &pubsubv1.Subscriber{})).To(BeFalse())
		Expect(h.publisherExists("p")).To(BeTrue())
		Expect(h.publisherExists("c")).To(BeTrue())
		Expect(plBlocked(h.listener())).To(ContainSubstring("pass-through"))

		h.expectSteadyStop()
		Expect(h.publisherExists("c")).To(BeTrue())
	})

	It("S4: a provider binding invalidated after a lost status write drains the untracked children", func() {
		f := newPlFixtures("c")
		h := newPlHarness(f)
		h.startup()
		h.grant()
		pre := h.listener().Status.DeepCopy()
		h.mustReconcile()
		l := h.listener()
		Expect(l.Status.AppliedPlacement).ToNot(BeNil())
		rl := l.Status.RouteListener.DeepCopy()
		subRefs := append([]ctypes.ObjectRef(nil), l.Status.EventSubscriptions...)

		// The provisioning status write was lost: children live, status has
		// neither refs nor an applied placement.
		l.Status = *pre
		Expect(h.raw.Status().Update(context.Background(), l)).To(Succeed())
		Expect(h.listener().Status.RouteListener).To(BeNil())

		exposure := &apiv1.ApiExposure{}
		Expect(h.raw.Get(context.Background(), client.ObjectKeyFromObject(f.exposure), exposure)).To(Succeed())
		exposure.Status.Active = false
		h.update(exposure)

		// Checkpoint only: the inventory recovers the owner-labelled children.
		calls := h.mustReconcile()
		l = h.listener()
		Expect(l.Status.Draining).ToNot(BeNil())
		Expect(l.Status.Draining.Reason).To(Equal("provider binding invalidated"))
		Expect(l.Status.Draining.OldRouteListeners).To(HaveLen(1))
		Expect(l.Status.Draining.OldSubscribers).To(HaveLen(2))
		Expect(plCountVerb(calls, "Delete")).To(BeZero())
		Expect(plCountVerb(calls, "Create")).To(BeZero())
		Expect(plBlocked(l)).To(ContainSubstring("is not active"))

		h.drain(rl)
		Expect(apierrors.IsNotFound(h.raw.Get(context.Background(), rl.K8s(), &gatewayv1.RouteListener{}))).To(BeTrue())
		for i := range subRefs {
			Expect(apierrors.IsNotFound(h.raw.Get(context.Background(), subRefs[i].K8s(), &pubsubv1.Subscriber{}))).To(BeTrue())
		}
		Expect(plBlocked(h.listener())).To(ContainSubstring("is not active"))
		h.expectSteadyStop()
	})

	DescribeTable("S5: a provider binding invalidated after partial provisioning checkpoints, then drains",
		func(invalidate func(f *plFixtures, h *plHarness), msg string) {
			f := newPlFixtures("c")
			h := newPlHarness(f)
			rl, rq := h.partialProvision()
			invalidate(f, h)

			// Checkpoint only; no later candidate is evaluated.
			calls := h.mustReconcile()
			l := h.listener()
			Expect(l.Status.Draining).ToNot(BeNil())
			Expect(l.Status.Draining.Reason).To(Equal("provider binding invalidated"))
			Expect(l.Status.Draining.OldRouteListeners).To(ConsistOf(*rl))
			Expect(l.Status.Draining.OldSubscribers).To(ConsistOf(*rq))
			Expect(plCountVerb(calls, "Delete")).To(BeZero())
			Expect(plCountVerb(calls, "Create")).To(BeZero())
			Expect(plCount(calls, "Get", "Route", plZoneNs("p"))).To(BeZero())
			Expect(plBlocked(l)).To(ContainSubstring(msg))

			calls = h.drain(rl)
			Expect(plCount(calls, "Delete", "RouteListener", "")).To(Equal(1))
			Expect(plCount(calls, "Delete", "Subscriber", "")).To(Equal(1))
			Expect(apierrors.IsNotFound(h.raw.Get(context.Background(), rl.K8s(), &gatewayv1.RouteListener{}))).To(BeTrue())
			Expect(apierrors.IsNotFound(h.raw.Get(context.Background(), rq.K8s(), &pubsubv1.Subscriber{}))).To(BeTrue())
			Expect(plBlocked(h.listener())).To(ContainSubstring(msg))
			h.expectSteadyStop()
		},
		Entry("exposure became inactive", func(f *plFixtures, h *plHarness) {
			exposure := &apiv1.ApiExposure{}
			Expect(h.raw.Get(context.Background(), client.ObjectKeyFromObject(f.exposure), exposure)).To(Succeed())
			exposure.Status.Active = false
			h.update(exposure)
		}, "is not active"),
		Entry("Route re-pointed to a foreign provider's exposure", func(f *plFixtures, h *plHarness) {
			foreign := &apiv1.ApiExposure{
				ObjectMeta: metav1.ObjectMeta{
					Name:      "other-app--api-v1-orders",
					Namespace: plTeamNs,
					UID:       "foreign-exposure-uid",
					Labels: map[string]string{
						cconfig.EnvironmentLabelKey:          plEnv,
						cconfig.BuildLabelKey("application"): "other-app",
					},
				},
				Spec: apiv1.ApiExposureSpec{ApiBasePath: plPath, Zone: plZoneRef("c")},
			}
			Expect(h.raw.Create(context.Background(), foreign)).To(Succeed())
			foreign.Status = apiv1.ApiExposureStatus{Active: true, Route: new(plRouteRef("c"))}
			Expect(h.raw.Update(context.Background(), foreign)).To(Succeed())
			route := &gatewayv1.Route{}
			Expect(h.exists(new(plRouteRef("c")), route)).To(BeTrue())
			route.Labels[cconfig.OwnerUidLabelKey] = "foreign-exposure-uid"
			h.update(route)
		}, "provider binding mismatch"),
	)

	It("S6: a Blocked Listener never deletes the Publisher a granted Listener just created in the same zone", func() {
		f := newPlFixtures("c")
		h := newPlHarness(f)
		h.createErr = func(obj client.Object) error { // L2 stops after creating the Publisher
			if _, ok := obj.(*gatewayv1.RouteListener); ok {
				return ctrlerrors.BlockedErrorf("RouteListener create blocked")
			}
			return nil
		}

		const blocked = "pl-listener-unrouted"
		l1 := f.listener.DeepCopy()
		l1.ObjectMeta = metav1.ObjectMeta{
			Name: blocked, Namespace: plTeamNs, UID: "pl-listener-unrouted-uid",
			Labels: map[string]string{cconfig.EnvironmentLabelKey: plEnv},
		}
		l1.Spec.ApiListener = &spectrev1.ApiListener{ApiBasePath: "/api/v1/unrouted"}
		Expect(h.raw.Create(context.Background(), l1)).To(Succeed())

		// L2 is granted and creates the generic Publisher, then blocks on the
		// RouteListener before any RouteListener or Subscriber exists.
		h.startup()
		h.grant()
		calls := h.mustReconcile()
		Expect(plCount(calls, "Create", "Publisher", plZoneNs("c"))).To(Equal(1))
		Expect(plBlocked(h.listener())).To(ContainSubstring("RouteListener create blocked"))
		Expect(h.publisherExists("c")).To(BeTrue())

		for i := range 4 {
			calls, err := h.reconcileNamed(blocked)
			Expect(err).ToNot(HaveOccurred())
			Expect(plCount(calls, "Delete", "Publisher", "")).To(BeZero())
			plExpectNoCaptureWrites(calls)
			Expect(h.publisherExists("c")).To(BeTrue())
			if i > 0 {
				Expect(plBlocked(h.listenerNamed(blocked))).To(ContainSubstring("no Route"))
			}

			calls = h.mustReconcile()
			Expect(plCount(calls, "Delete", "Publisher", "")).To(BeZero())
			Expect(plBlocked(h.listener())).To(ContainSubstring("RouteListener create blocked"))
			Expect(h.publisherExists("c")).To(BeTrue())
		}
	})
})

const plPubsubFinalizer = "pubsub.cp.ei.telekom.de/finalizer"

// simulateChildControllers runs one pass of the pubsub and gateway controllers
// over the fake API server: a terminating Publisher is released only once no
// Subscriber references it and is not ready meanwhile, a Subscriber is ready
// only while its Publisher is ready and not terminating, and every
// RouteListener is ready.
func (h *plHarness) simulateChildControllers() {
	ctx := context.Background()
	subs := &pubsubv1.SubscriberList{}
	ExpectWithOffset(1, h.raw.List(ctx, subs)).To(Succeed())
	pubs := &pubsubv1.PublisherList{}
	ExpectWithOffset(1, h.raw.List(ctx, pubs)).To(Succeed())
	for i := range pubs.Items {
		pub := &pubs.Items[i]
		referenced := slices.ContainsFunc(subs.Items, func(s pubsubv1.Subscriber) bool {
			return s.Spec.Publisher.Namespace == pub.Namespace && s.Spec.Publisher.Name == pub.Name
		})
		switch {
		case pub.DeletionTimestamp != nil && !referenced:
			pub.Finalizers = nil
		case pub.DeletionTimestamp != nil:
			pub.Status.Conditions = []metav1.Condition{{Type: condition.ConditionTypeReady, Status: metav1.ConditionFalse, Reason: "Deleting"}}
		default:
			pub.Status.Conditions = plReady()
		}
		h.update(pub)
	}
	for i := range subs.Items {
		sub := &subs.Items[i]
		pub := &pubsubv1.Publisher{}
		err := h.raw.Get(ctx, sub.Spec.Publisher.K8s(), pub)
		if err == nil && pub.DeletionTimestamp == nil && meta.IsStatusConditionTrue(pub.Status.Conditions, condition.ConditionTypeReady) {
			sub.Status.Conditions = plReady()
		} else {
			sub.Status.Conditions = []metav1.Condition{{Type: condition.ConditionTypeReady, Status: metav1.ConditionFalse, Reason: condition.ReasonBlocked}}
		}
		h.update(sub)
	}
	rls := h.plRouteListeners()
	for i := range rls {
		rls[i].Status.Conditions = plReady()
		h.update(&rls[i])
	}
}

// plSubscriberNames returns the names of the Subscribers owned by l.
func (h *plHarness) plSubscriberNames(l *spectrev1.Listener) []string {
	subs := h.ownedSubscribers(l)
	names := make([]string, 0, len(subs))
	for i := range subs {
		names = append(names, subs[i].Name)
	}
	return names
}

var _ = Describe("Listener rename (controller)", func() {
	It("R1: the last bridged Listener in a zone drains to completion before its renamed successor provisions the same bridge Subscribers; the Publisher is kept and the successor becomes Ready", func() {
		f := newPlFixtures("c")
		h := newPlHarness(f)
		old, _ := h.provision()
		// The pubsub controller holds the Publisher until no Subscriber references it.
		pub := &pubsubv1.Publisher{}
		Expect(h.raw.Get(context.Background(), plPublisherKey("c"), pub)).To(Succeed())
		pub.Finalizers = []string{plPubsubFinalizer}
		h.update(pub)
		oldSubNames := h.plSubscriberNames(old)

		// The rename deletes the old Listener and creates the new one, with the
		// same consumer, provider, observer and API, in the same pass.
		const renamed = "pl-listener-renamed"
		next := f.listener.DeepCopy()
		next.ObjectMeta = metav1.ObjectMeta{
			Name: renamed, Namespace: plTeamNs, UID: "pl-listener-renamed-uid",
			Labels: map[string]string{cconfig.EnvironmentLabelKey: plEnv},
		}
		Expect(h.raw.Create(context.Background(), next)).To(Succeed())
		Expect(h.raw.Delete(context.Background(), old)).To(Succeed())
		for range 2 {
			_, err := h.reconcileNamed(renamed)
			Expect(err).ToNot(HaveOccurred())
		}

		// The old Listener drains to completion. The pubsub controller has not
		// processed anything yet when the successor provisions.
		for pass := 0; ; pass++ {
			Expect(pass).To(BeNumerically("<", 10), "old Listener was not released")
			calls, err := h.reconcile()
			Expect(err).ToNot(HaveOccurred())
			Expect(plCount(calls, "Delete", "Publisher", "")).To(BeZero())
			err = h.raw.Get(context.Background(), client.ObjectKeyFromObject(old), &spectrev1.Listener{})
			if apierrors.IsNotFound(err) {
				break
			}
			Expect(err).ToNot(HaveOccurred())
		}

		h.grantNamed(renamed)
		_, err := h.reconcileNamed(renamed)
		Expect(err).ToNot(HaveOccurred())
		l := h.listenerNamed(renamed)
		Expect(l.Status.AppliedPlacement).ToNot(BeNil(), "not provisioned: %v", l.Status.Conditions)
		Expect(h.plSubscriberNames(l)).To(ConsistOf(oldSubNames))

		for range 2 {
			h.simulateChildControllers()
			_, err = h.reconcileNamed(renamed)
			Expect(err).ToNot(HaveOccurred())
		}
		ready := meta.FindStatusCondition(h.listenerNamed(renamed).Status.Conditions, condition.ConditionTypeReady)
		Expect(ready).ToNot(BeNil())
		Expect(ready.Status).To(Equal(metav1.ConditionTrue), ready.Message)
		Expect(h.raw.Get(context.Background(), plPublisherKey("c"), pub)).To(Succeed())
		Expect(pub.DeletionTimestamp).To(BeNil())
	})

	It("R2: a renamed successor that takes over the same-named children while the old Listener drains keeps them, and stays Ready", func() {
		ctx := context.Background()
		f := newPlFixtures("c")
		h := newPlHarness(f)
		old, _ := h.provision()

		const renamed = "pl-listener-renamed"
		next := f.listener.DeepCopy()
		next.ObjectMeta = metav1.ObjectMeta{
			Name: renamed, Namespace: plTeamNs, UID: "pl-listener-renamed-uid",
			Labels: map[string]string{cconfig.EnvironmentLabelKey: plEnv},
		}
		Expect(h.raw.Create(ctx, next)).To(Succeed())
		Expect(h.raw.Delete(ctx, old)).To(Succeed())
		for range 2 {
			_, err := h.reconcileNamed(renamed)
			Expect(err).ToNot(HaveOccurred())
		}

		// The old Listener records its drain before the successor is granted.
		_, err := h.reconcile()
		Expect(err).ToNot(HaveOccurred())
		d := h.listener().Status.Draining
		Expect(d).ToNot(BeNil())
		Expect(d.OldRouteListeners).To(ConsistOf(*old.Status.RouteListener))
		Expect(d.OldSubscribers).To(ConsistOf(old.Status.EventSubscriptions))

		// The successor provisions and takes the same-named children over in place.
		h.grantNamed(renamed)
		_, err = h.reconcileNamed(renamed)
		Expect(err).ToNot(HaveOccurred())
		l := h.listenerNamed(renamed)
		Expect(l.Status.AppliedPlacement).ToNot(BeNil(), "not provisioned: %v", l.Status.Conditions)
		Expect(l.Status.RouteListener.UID).To(Equal(old.Status.RouteListener.UID))
		Expect(h.ownedSubscribers(l)).To(HaveLen(2))

		// The old Listener finishes its drain without deleting what the successor owns.
		for pass := 0; ; pass++ {
			Expect(pass).To(BeNumerically("<", 10), "old Listener was not released")
			var calls []plCall
			calls, err = h.reconcile()
			Expect(err).ToNot(HaveOccurred())
			Expect(plCount(calls, "Delete", "RouteListener", "")).To(BeZero())
			Expect(plCount(calls, "Delete", "Subscriber", "")).To(BeZero())
			err = h.raw.Get(ctx, client.ObjectKeyFromObject(old), &spectrev1.Listener{})
			if apierrors.IsNotFound(err) {
				break
			}
			Expect(err).ToNot(HaveOccurred())
		}

		Expect(h.exists(l.Status.RouteListener, &gatewayv1.RouteListener{})).To(BeTrue())
		for i := range l.Status.EventSubscriptions {
			Expect(h.exists(&l.Status.EventSubscriptions[i], &pubsubv1.Subscriber{})).To(BeTrue())
		}
		for range 2 {
			h.simulateChildControllers()
			_, err = h.reconcileNamed(renamed)
			Expect(err).ToNot(HaveOccurred())
		}
		ready := meta.FindStatusCondition(h.listenerNamed(renamed).Status.Conditions, condition.ConditionTypeReady)
		Expect(ready).ToNot(BeNil())
		Expect(ready.Status).To(Equal(metav1.ConditionTrue), ready.Message)
	})
})

// graceHandler records the error the Listener handler returns to the common
// controller, so a spec can read the retry delay it asks for.
type graceHandler struct {
	*handler.ListenerHandler
	err error
}

func (g *graceHandler) CreateOrUpdate(ctx context.Context, l *spectrev1.Listener) error {
	g.err = g.ListenerHandler.CreateOrUpdate(ctx, l)
	return g.err
}

// graceT0 starts the fake clock on a whole second, which the RFC 3339 status
// round trip keeps exactly.
var graceT0 = time.Date(2026, time.September, 25, 10, 0, 0, 0, time.UTC)

const graceReason = "AuthorizationUnavailable"

// newGraceHarness is a placement harness whose handler reads the fake clock now.
func newGraceHarness(f *plFixtures, now *time.Time) (*plHarness, *graceHandler) {
	h := newPlHarness(f)
	gh := &graceHandler{ListenerHandler: &handler.ListenerHandler{Now: func() time.Time { return *now }}}
	h.ctrl = cc.NewController(gh, h.raw, &record.FakeRecorder{})
	return h, gh
}

// failApprovalRead makes every read of the named Approval fail as an
// unavailable API server does, so its gate gives no answer.
func (h *plHarness) failApprovalRead(name string) {
	h.getErr = func(key client.ObjectKey, obj client.Object) error {
		if _, ok := obj.(*approvalv1.Approval); ok && key.Name == name {
			return apierrors.NewServiceUnavailable("approval API unavailable")
		}
		return nil
	}
}

func graceReady(l *spectrev1.Listener) *metav1.Condition {
	ready := meta.FindStatusCondition(l.Status.Conditions, condition.ConditionTypeReady)
	ExpectWithOffset(1, ready).ToNot(BeNil())
	return ready
}

// expectGraceRetry asserts that the last pass kept capture and asked for a
// retry after exactly want, and that the controller scheduled it from that
// delay (plus its jitter) instead of the error backoff.
func expectGraceRetry(h *plHarness, gh *graceHandler, calls []plCall, err error, want time.Duration) {
	ExpectWithOffset(1, err).ToNot(HaveOccurred())
	ExpectWithOffset(1, plCountVerb(calls, "Delete")).To(BeZero(), "unexpected delete in %+v", calls)
	ExpectWithOffset(1, plCountVerb(calls, "Create")).To(BeZero(), "unexpected create in %+v", calls)
	plExpectNoCaptureWrites(calls)
	ExpectWithOffset(1, h.listener().Status.Draining).To(BeNil())

	var rde ctrlerrors.RetryableWithDelayError
	ExpectWithOffset(1, stderrors.As(gh.err, &rde)).To(BeTrue(), "handler returned %v", gh.err)
	ExpectWithOffset(1, rde.RetryDelay()).To(Equal(want))
	ExpectWithOffset(1, rde.Error()).To(ContainSubstring("approval API unavailable"))
	ExpectWithOffset(1, h.result.RequeueAfter).To(BeNumerically(">=", want))
	ExpectWithOffset(1, h.result.RequeueAfter).To(BeNumerically("<=", time.Duration(float64(want)*(1+cconfig.JitterFactor))))
}

var _ = Describe("Listener approval answer unavailable (controller)", func() {
	It("G1: keeps applied capture for 5 minutes and never asks for a retry after more than the time left", func() {
		now := graceT0
		h, gh := newGraceHarness(newPlFixtures("c"), &now)
		l, _ := h.provision()
		applied := l.Status.AppliedPlacement.DeepCopy()
		rlRef := l.Status.RouteListener.DeepCopy()
		subRefs := append([]ctypes.ObjectRef(nil), l.Status.EventSubscriptions...)
		Expect(l.Status.AuthorizationUnknownSince).To(BeNil())
		h.failApprovalRead(l.Status.ProviderApproval.Name)

		// t0: the first pass without an answer records when it began.
		calls, err := h.reconcile()
		expectGraceRetry(h, gh, calls, err, 30*time.Second)
		l = h.listener()
		Expect(l.Status.AuthorizationUnknownSince).ToNot(BeNil())
		Expect(l.Status.AuthorizationUnknownSince.Time).To(BeTemporally("==", graceT0))
		rv := l.ResourceVersion

		// Inside the grace period capture stays, the timestamp is kept, and the
		// handler never asks for more than the time left; the controller's
		// jitter may stretch that by up to JitterFactor (expectGraceRetry). No
		// status write happens, so no watch event wakes the Listener before it.
		for _, step := range []struct{ elapsed, delay time.Duration }{
			{time.Minute, 30 * time.Second},
			{4*time.Minute + 50*time.Second, 10 * time.Second},
			{4*time.Minute + 59*time.Second, time.Second},
		} {
			now = graceT0.Add(step.elapsed)
			calls, err = h.reconcile()
			expectGraceRetry(h, gh, calls, err, step.delay)
			l = h.listener()
			Expect(l.ResourceVersion).To(Equal(rv))
			Expect(l.Status.AuthorizationUnknownSince.Time).To(BeTemporally("==", graceT0))
			Expect(l.Status.AppliedPlacement).To(Equal(applied))
		}
		Expect(h.exists(rlRef, &gatewayv1.RouteListener{})).To(BeTrue())
		for i := range subRefs {
			Expect(h.exists(&subRefs[i], &pubsubv1.Subscriber{})).To(BeTrue())
		}
		Expect(graceReady(l).Reason).ToNot(Equal(graceReason))
	})

	DescribeTable("G2: an answer ends the grace period and a later failure starts a fresh one",
		func(provisioned bool) {
			now := graceT0
			h, gh := newGraceHarness(newPlFixtures("c"), &now)
			if provisioned {
				h.provision()
			} else {
				h.startup()
			}
			name := h.listener().Status.ProviderApproval.Name
			h.failApprovalRead(name)
			calls, err := h.reconcile()
			expectGraceRetry(h, gh, calls, err, 30*time.Second)

			// t0+4m: the gate answers again.
			now = graceT0.Add(4 * time.Minute)
			h.getErr = nil
			calls = h.mustReconcile()
			Expect(h.listener().Status.AuthorizationUnknownSince).To(BeNil())
			Expect(plCountVerb(calls, "Delete")).To(BeZero())

			// t0+6m: 6 minutes after the first failure, but only the start of
			// the new one.
			now = graceT0.Add(6 * time.Minute)
			h.failApprovalRead(name)
			calls, err = h.reconcile()
			expectGraceRetry(h, gh, calls, err, 30*time.Second)
			l := h.listener()
			Expect(l.Status.AuthorizationUnknownSince.Time).To(BeTemporally("==", now))
			Expect(l.Status.AppliedPlacement != nil).To(Equal(provisioned))
		},
		Entry("both gates grant", true),
		Entry("a gate is pending", false),
	)

	It("G3: stops applied capture through the checkpointed drain after 5 minutes and resumes once both gates grant", func() {
		now := graceT0
		h, _ := newGraceHarness(newPlFixtures("c"), &now)
		l, _ := h.provision()
		oldFP := l.Status.AppliedPlacement.Fingerprint
		rlRef := l.Status.RouteListener.DeepCopy()
		subRefs := append([]ctypes.ObjectRef(nil), l.Status.EventSubscriptions...)
		Expect(h.publisherExists("c")).To(BeTrue())
		h.failApprovalRead(l.Status.ProviderApproval.Name)
		_, err := h.reconcile()
		Expect(err).ToNot(HaveOccurred())

		// t0+5m: only the checkpoint is written.
		now = graceT0.Add(5 * time.Minute)
		calls, err := h.reconcile()
		Expect(err).To(MatchError(ContainSubstring("approval API unavailable")))
		Expect(plCountVerb(calls, "Delete")).To(BeZero())
		plExpectNoCaptureWrites(calls)
		l = h.listener()
		d := l.Status.Draining
		Expect(d).ToNot(BeNil())
		Expect(d.Phase).To(Equal(handler.ExportDrainPhaseStopping))
		Expect(d.Reason).To(Equal("approval answer unavailable (provider gate)"))
		Expect(d.OldFingerprint).To(Equal(oldFP))
		ready := graceReady(l)
		Expect(ready.Status).To(Equal(metav1.ConditionFalse))
		Expect(ready.Reason).To(Equal(graceReason))
		Expect(ready.Message).To(And(ContainSubstring("provider gate"), ContainSubstring("since 2026-09-25T10:00:00Z"),
			ContainSubstring("capture is stopped after 5m0s without an answer")))

		// Later passes delete the RouteListener, then the Subscribers, and keep
		// the Publisher; every child Delete carries UID+RV preconditions.
		rlGone, subsGone := false, false
		for pass := 0; h.listener().Status.Draining != nil; pass++ {
			Expect(pass).To(BeNumerically("<", 10), "drain did not complete")
			now = now.Add(10 * time.Second)
			// The pass completing the drain still has no answer and returns it.
			calls, _ = h.reconcile()
			for _, c := range calls {
				switch {
				case c.verb != "Delete":
				case c.kind == "Subscriber":
					Expect(rlGone).To(BeTrue(), "Subscriber %s deleted before the RouteListener was gone", c.name)
					Expect(c.precond).To(BeTrue())
				case c.kind == "Publisher":
					Fail("the generic Publisher was deleted")
				default:
					Expect(c.precond).To(BeTrue())
				}
			}
			Expect(plCountVerb(calls, "Create")).To(BeZero(), "unexpected create in %+v", calls)
			rlGone = !h.exists(rlRef, &gatewayv1.RouteListener{})
			subsGone = true
			for i := range subRefs {
				subsGone = subsGone && !h.exists(&subRefs[i], &pubsubv1.Subscriber{})
			}
		}
		Expect(rlGone).To(BeTrue())
		Expect(subsGone).To(BeTrue())
		Expect(h.publisherExists("c")).To(BeTrue())
		l = h.listener()
		Expect(l.Status.AppliedPlacement).To(BeNil())
		Expect(l.Status.AuthorizationUnknownSince.Time).To(BeTemporally("==", graceT0))
		// The pass completing the drain reports that no capture runs any more.
		Expect(graceReady(l).Reason).To(Equal(graceReason))
		Expect(graceReady(l).Message).To(ContainSubstring("no capture runs"))

		// Still no answer: blocked, nothing to drain, nothing created.
		calls, err = h.reconcile()
		Expect(err).To(MatchError(ContainSubstring("approval API unavailable")))
		Expect(h.listener().Status.Draining).To(BeNil())
		plExpectNoCaptureWrites(calls)

		// The answer is back and both grants are still valid.
		h.getErr = nil
		calls = h.mustReconcile()
		l = h.listener()
		Expect(l.Status.AuthorizationUnknownSince).To(BeNil())
		Expect(l.Status.AppliedPlacement).ToNot(BeNil())
		Expect(l.Status.AppliedPlacement.Fingerprint).To(Equal(oldFP))
		Expect(l.Status.RouteListener).ToNot(BeNil())
		Expect(l.Status.EventSubscriptions).To(HaveLen(2))
		Expect(plCount(calls, "Create", "RouteListener", "")).To(Equal(1))
		Expect(plCount(calls, "Create", "Subscriber", "")).To(Equal(2))
		Expect(h.publisherExists("c")).To(BeTrue())
		Expect(graceReady(l).Reason).ToNot(Equal(graceReason))
	})

	It("G4: without applied capture it starts no drain past 5 minutes and provisions nothing", func() {
		now := graceT0
		h, _ := newGraceHarness(newPlFixtures("c"), &now)
		h.startup()
		name := h.listener().Status.ProviderApproval.Name
		h.failApprovalRead(name)
		_, err := h.reconcile()
		Expect(err).ToNot(HaveOccurred())
		// The decisions arrive but the provider gate still cannot be read.
		h.getErr = nil
		h.grant()
		h.failApprovalRead(name)

		// The status settles after the first pass past the grace period.
		rv := ""
		for _, elapsed := range []time.Duration{5 * time.Minute, 6 * time.Minute} {
			now = graceT0.Add(elapsed)
			calls, err := h.reconcile()
			Expect(err).To(MatchError(ContainSubstring("approval API unavailable")))
			Expect(plCountVerb(calls, "Delete")).To(BeZero(), "unexpected delete in %+v", calls)
			plExpectNoCaptureWrites(calls)
			l := h.listener()
			if rv != "" {
				Expect(l.ResourceVersion).To(Equal(rv))
			}
			rv = l.ResourceVersion
			Expect(l.Status.Draining).To(BeNil())
			Expect(l.Status.AppliedPlacement).To(BeNil())
			Expect(l.Status.RouteListener).To(BeNil())
			Expect(l.Status.AuthorizationUnknownSince.Time).To(BeTemporally("==", graceT0))
			ready := graceReady(l)
			Expect(ready.Reason).To(Equal(graceReason))
			Expect(ready.Message).To(And(ContainSubstring("provider gate"),
				ContainSubstring("no capture runs and none is provisioned until both gates answer"),
				Not(ContainSubstring("capture is stopped"))))
		}
	})

	It("G5: a scoped identity failure still stops capture at once, also inside a grace period", func() {
		now := graceT0
		h, _ := newGraceHarness(newPlFixtures("c"), &now)
		l, _ := h.provision()
		h.failApprovalRead(l.Status.ConsumerApproval.Name)
		_, err := h.reconcile()
		Expect(err).ToNot(HaveOccurred())

		// t0+1m: the provider Approval loses its controller owner.
		now = graceT0.Add(time.Minute)
		approval := &approvalv1.Approval{}
		Expect(h.raw.Get(context.Background(), l.Status.ProviderApproval.K8s(), approval)).To(Succeed())
		approval.OwnerReferences = nil
		h.update(approval)
		calls, err := h.reconcile()
		Expect(err).To(MatchError(builder.ErrScopedIdentity))
		Expect(plCountVerb(calls, "Delete")).To(BeZero())
		l = h.listener()
		Expect(l.Status.Draining).ToNot(BeNil())
		Expect(l.Status.Draining.Reason).To(Equal("approval identity invalid (provider gate)"))
	})

	It("G6: a rejection inside the grace period stops capture at once and ends the grace period", func() {
		now := graceT0
		h, _ := newGraceHarness(newPlFixtures("c"), &now)
		l, _ := h.provision()
		rlRef := l.Status.RouteListener.DeepCopy()
		h.failApprovalRead(l.Status.ProviderApproval.Name)
		_, err := h.reconcile()
		Expect(err).ToNot(HaveOccurred())

		// t0+1m: the gate answers again, with a rejection.
		now = graceT0.Add(time.Minute)
		h.getErr = nil
		h.rejectRequest("provider")
		h.mustReconcile()
		Expect(h.listener().Status.Draining).ToNot(BeNil())
		h.drain(rlRef)
		l = h.listener()
		Expect(l.Status.AppliedPlacement).To(BeNil())
		Expect(l.Status.AuthorizationUnknownSince).To(BeNil())
		Expect(graceReady(l).Reason).To(Equal(condition.ReasonAccessDenied))
	})

	It("G7: grants after the stop replace the AuthorizationUnavailable Ready, also when provisioning then fails", func() {
		now := graceT0
		h, _ := newGraceHarness(newPlFixtures("c"), &now)
		l, _ := h.provision()
		h.failApprovalRead(l.Status.ProviderApproval.Name)
		_, err := h.reconcile()
		Expect(err).ToNot(HaveOccurred())
		now = graceT0.Add(5 * time.Minute)
		_, err = h.reconcile()
		Expect(err).To(MatchError(ContainSubstring("approval API unavailable")))
		for pass := 0; h.listener().Status.Draining != nil; pass++ {
			Expect(pass).To(BeNumerically("<", 10), "drain did not complete")
			_, _ = h.reconcile() // the pass completing the drain still has no answer
		}
		Expect(h.publisherExists("c")).To(BeTrue())
		Expect(graceReady(h.listener()).Reason).To(Equal(graceReason))

		// Both gates answer and grant again, but the RouteListener cannot be
		// created, so the controller keeps the handler's Ready as it is.
		h.getErr = nil
		h.createErr = func(obj client.Object) error {
			if _, ok := obj.(*gatewayv1.RouteListener); ok {
				return apierrors.NewServiceUnavailable("routelistener create failed")
			}
			return nil
		}
		calls, err := h.reconcile()
		Expect(err).To(MatchError(ContainSubstring("routelistener create failed")))
		Expect(plCount(calls, "Create", "RouteListener", "")).To(Equal(1))
		l = h.listener()
		Expect(l.Status.AuthorizationUnknownSince).To(BeNil())
		ready := graceReady(l)
		Expect(ready.Status).To(Equal(metav1.ConditionFalse))
		Expect(ready.Reason).To(Equal(condition.ReasonProcessing))
		Expect(ready.Message).To(Equal("Approval granted, provisioning in progress"))
		processing := meta.FindStatusCondition(l.Status.Conditions, condition.ConditionTypeProcessing)
		Expect(processing).ToNot(BeNil())
		Expect(processing.Reason).To(Equal(condition.ReasonProcessing))

		// Provisioning then succeeds.
		h.createErr = nil
		h.mustReconcile()
		Expect(h.publisherExists("c")).To(BeTrue())
		Expect(h.listener().Status.AppliedPlacement).ToNot(BeNil())
	})

	It("keeps Auto gates processing until their Approvals are issued, and the grant replaces that Ready also when provisioning then fails", func() {
		f := newPlFixtures("c")
		for _, app := range f.apps {
			app.Spec.Team = "team-a" // A==C==P: both gates are Auto
		}
		h := newPlHarness(f)
		h.startup()
		l := h.listener()
		ready := graceReady(l)
		Expect(ready.Status).To(Equal(metav1.ConditionFalse))
		Expect(ready.Reason).To(Equal(condition.ReasonProcessing))
		Expect(ready.Message).To(Equal("ApprovalRequest granted, waiting for the approval controller to issue the Approval (provider and consumer gate)"))
		processing := meta.FindStatusCondition(l.Status.Conditions, condition.ConditionTypeProcessing)
		Expect(processing).ToNot(BeNil())
		Expect(processing.Status).To(Equal(metav1.ConditionTrue))
		Expect(l.Status.AppliedPlacement).To(BeNil())

		h.grant()
		h.createErr = func(obj client.Object) error {
			if _, ok := obj.(*pubsubv1.Publisher); ok {
				return apierrors.NewServiceUnavailable("publisher create failed")
			}
			return nil
		}
		_, err := h.reconcile()
		Expect(err).To(MatchError(ContainSubstring("publisher create failed")))
		ready = graceReady(h.listener())
		Expect(ready.Reason).To(Equal(condition.ReasonProcessing))
		Expect(ready.Message).To(Equal("Approval granted, provisioning in progress"))

		h.createErr = nil
		h.mustReconcile()
		Expect(h.listener().Status.AppliedPlacement).ToNot(BeNil())
	})

	It("names a revoked or deleted Approval of an Auto gate instead of the approval controller", func() {
		now := graceT0
		f := newPlFixtures("c")
		for _, app := range f.apps {
			app.Spec.Team = "team-a" // A==C==P: both gates are Auto
		}
		h, _ := newGraceHarness(f, &now)
		h.startup()

		const revokedMessage = "Request has been approved automatically, but its approval was deleted after it was issued and is not recreated"
		l := h.listener()
		ar := &approvalv1.ApprovalRequest{}
		Expect(h.raw.Get(context.Background(), l.Status.ConsumerApprovalRequest.K8s(), ar)).To(Succeed())
		Expect(ar.Spec.Decisions).ToNot(BeEmpty())
		ar.Spec.Decisions[len(ar.Spec.Decisions)-1].Timestamp = &metav1.Time{Time: graceT0}
		ar.Status.Conditions = []metav1.Condition{{
			Type: condition.ConditionTypeReady, Status: metav1.ConditionFalse,
			Reason: builder.ReasonApprovalRevoked, Message: revokedMessage,
			ObservedGeneration: ar.Generation, LastTransitionTime: metav1.Now(),
		}}
		h.update(ar)

		now = graceT0.Add(5*time.Minute + time.Second)
		h.mustReconcile()
		ready := graceReady(h.listener())
		Expect(ready.Reason).To(Equal(condition.ReasonBlocked))
		Expect(ready.Message).To(ContainSubstring(fmt.Sprintf(
			"ApprovalRequest %s for the consumer gate was granted, but the approval controller does not issue its Approval: %s", ar.Name, revokedMessage)))
		Expect(ready.Message).ToNot(ContainSubstring("for the consumer gate was granted more than"))
	})

	It("blocks Auto gates whose Approvals are not issued within the grace period, and retries in time before it", func() {
		now := graceT0
		f := newPlFixtures("c")
		for _, app := range f.apps {
			app.Spec.Team = "team-a" // A==C==P: both gates are Auto
		}
		h, _ := newGraceHarness(f, &now)
		h.startup()

		// Both requests were granted at graceT0; the provider request reports why
		// the approval controller could not issue its Approval.
		l := h.listener()
		var providerReq string
		for _, ref := range []*ctypes.ObjectRef{l.Status.ProviderApprovalRequest, l.Status.ConsumerApprovalRequest} {
			ar := &approvalv1.ApprovalRequest{}
			Expect(h.raw.Get(context.Background(), ref.K8s(), ar)).To(Succeed())
			Expect(ar.Spec.Decisions).ToNot(BeEmpty())
			ar.Spec.Decisions[len(ar.Spec.Decisions)-1].Timestamp = &metav1.Time{Time: graceT0}
			if ref == l.Status.ProviderApprovalRequest {
				providerReq = ar.Name
				ar.Status.Conditions = []metav1.Condition{{Type: condition.ConditionTypeReady, Status: metav1.ConditionFalse,
					Reason: condition.ReasonError, Message: "approval store unavailable " + strings.Repeat("x", 300),
					ObservedGeneration: ar.Generation, LastTransitionTime: metav1.Now()}}
			} else {
				// A decider's earlier answer, kept and re-stamped with the current generation.
				ar.Status.Conditions = []metav1.Condition{{Type: condition.ConditionTypeReady, Status: metav1.ConditionFalse,
					Reason: "Pending", Message: "Request is pending", ObservedGeneration: ar.Generation, LastTransitionTime: metav1.Now()}}
			}
			h.update(ar)
		}

		h.mustReconcile()
		Expect(graceReady(h.listener()).Reason).To(Equal(condition.ReasonProcessing))
		Expect(h.result.RequeueAfter).To(Equal(30 * time.Second))

		now = graceT0.Add(4*time.Minute + 50*time.Second)
		h.mustReconcile()
		Expect(graceReady(h.listener()).Reason).To(Equal(condition.ReasonProcessing))
		Expect(h.result.RequeueAfter).To(Equal(10 * time.Second))

		now = graceT0.Add(5*time.Minute + time.Second)
		h.mustReconcile()
		l = h.listener()
		ready := graceReady(l)
		Expect(ready.Status).To(Equal(metav1.ConditionFalse))
		Expect(ready.Reason).To(Equal(condition.ReasonBlocked))
		providerError := "approval store unavailable " + strings.Repeat("x", 300)
		Expect(ready.Message).To(HavePrefix(fmt.Sprintf(
			"ApprovalRequest %s for the provider gate was granted more than 5m0s ago, but no Approval was issued; check the approval controller: %s…; ",
			providerReq, providerError[:255])))
		Expect(ready.Message).To(HaveSuffix("for the consumer gate was granted more than 5m0s ago, but no Approval was issued; check the approval controller"))
		Expect(ready.Message).ToNot(ContainSubstring("Request is pending"))
		processing := meta.FindStatusCondition(l.Status.Conditions, condition.ConditionTypeProcessing)
		Expect(processing).ToNot(BeNil())
		Expect(processing.Reason).To(Equal(condition.ReasonBlocked))
		Expect(l.Status.AppliedPlacement).To(BeNil())

		// Issuing the Approvals provisions the Listener.
		h.grant()
		h.mustReconcile()
		Expect(h.listener().Status.AppliedPlacement).ToNot(BeNil())
	})
})

const appDeletedReason = "ApplicationDeleted"

// deleteApp deletes the named Application; with a finalizer it stays in
// deletion instead of being removed.
func (h *plHarness) deleteApp(name string, finalizer bool) {
	ctx := context.Background()
	app := &applicationv1.Application{}
	ExpectWithOffset(1, h.raw.Get(ctx, k8stypes.NamespacedName{Name: name, Namespace: plTeamNs}, app)).To(Succeed())
	if finalizer {
		app.Finalizers = []string{"test.cp.ei.telekom.de/finalizer"}
		h.update(app)
	}
	ExpectWithOffset(1, h.raw.Delete(ctx, app)).To(Succeed())
}

// missCachedApp makes every cached read of the named Application miss, as a
// lagging cache does. Reads through plLiveReader still find it.
func (h *plHarness) missCachedApp(name string) {
	h.getErr = func(key client.ObjectKey, obj client.Object) error {
		if _, ok := obj.(*applicationv1.Application); ok && key.Name == name {
			return apierrors.NewNotFound(applicationv1.GroupVersion.WithResource("applications").GroupResource(), name)
		}
		return nil
	}
}

// plLiveReader is the handler's uncached Reader. It reads the fake client past
// the harness getErr, so a spec can fail cached and live reads separately; err,
// when set, fails a live Get.
type plLiveReader struct {
	h   *plHarness
	err func(key client.ObjectKey, obj client.Object) error
}

func (r *plLiveReader) Get(ctx context.Context, key client.ObjectKey, obj client.Object, opts ...client.GetOption) error {
	if r.err != nil {
		if err := r.err(key, obj); err != nil {
			return err
		}
	}
	getErr := r.h.getErr
	r.h.getErr = nil
	defer func() { r.h.getErr = getErr }()
	return r.h.raw.Get(ctx, key, obj, opts...)
}

func (r *plLiveReader) List(ctx context.Context, list client.ObjectList, opts ...client.ListOption) error {
	return r.h.raw.List(ctx, list, opts...)
}

// expectAppMissingRetry asserts that the last pass kept capture and asked for
// a retry after exactly want.
func expectAppMissingRetry(h *plHarness, gh *graceHandler, calls []plCall, err error, role string, want time.Duration) {
	ExpectWithOffset(1, err).ToNot(HaveOccurred())
	ExpectWithOffset(1, plCountVerb(calls, "Delete")).To(BeZero(), "unexpected delete in %+v", calls)
	plExpectNoCaptureWrites(calls)
	ExpectWithOffset(1, h.listener().Status.Draining).To(BeNil())

	var rde ctrlerrors.RetryableWithDelayError
	ExpectWithOffset(1, stderrors.As(gh.err, &rde)).To(BeTrue(), "handler returned %v", gh.err)
	ExpectWithOffset(1, rde.RetryDelay()).To(Equal(want))
	ExpectWithOffset(1, rde.Error()).To(ContainSubstring(role + " application"))
}

var _ = Describe("Listener consumer or provider Application deleted (controller)", func() {
	DescribeTable("A1: keeps applied capture for 5 minutes, then stops it through the checkpointed drain",
		func(role, app string, finalizer bool) {
			now := graceT0
			h, gh := newGraceHarness(newPlFixtures("c"), &now)
			l, _ := h.provision()
			oldFP := l.Status.AppliedPlacement.Fingerprint
			rlRef := l.Status.RouteListener.DeepCopy()
			Expect(l.Status.ApplicationMissingSince).To(BeNil())
			h.deleteApp(app, finalizer)

			// Inside the grace period capture stays and the start time is kept.
			for _, step := range []struct{ elapsed, delay time.Duration }{
				{0, 30 * time.Second},
				{4*time.Minute + 50*time.Second, 10 * time.Second},
			} {
				now = graceT0.Add(step.elapsed)
				calls, err := h.reconcile()
				expectAppMissingRetry(h, gh, calls, err, role, step.delay)
				l = h.listener()
				Expect(l.Status.ApplicationMissingSince).ToNot(BeNil())
				Expect(l.Status.ApplicationMissingSince.Time).To(BeTemporally("==", graceT0))
				Expect(l.Status.AppliedPlacement.Fingerprint).To(Equal(oldFP))
			}
			Expect(h.exists(rlRef, &gatewayv1.RouteListener{})).To(BeTrue())

			// t0+5m: only the checkpoint is written.
			now = graceT0.Add(5 * time.Minute)
			calls, err := h.reconcile()
			Expect(err).ToNot(HaveOccurred())
			Expect(plCountVerb(calls, "Delete")).To(BeZero())
			plExpectNoCaptureWrites(calls)
			l = h.listener()
			Expect(l.Status.Draining).ToNot(BeNil())
			Expect(l.Status.Draining.Reason).To(Equal(role + " application deleted"))
			Expect(l.Status.Draining.OldFingerprint).To(Equal(oldFP))
			ready := graceReady(l)
			Expect(ready.Status).To(Equal(metav1.ConditionFalse))
			Expect(ready.Reason).To(Equal(appDeletedReason))
			Expect(ready.Message).To(And(ContainSubstring(role+" application"), ContainSubstring("since 2026-09-25T10:00:00Z"),
				ContainSubstring("capture is stopped after 5m0s")))
			Expect(plBlocked(l)).To(Equal(ready.Message))

			// Later passes stop capture; the pass completing the drain reports that
			// no capture runs any more.
			h.drain(rlRef)
			l = h.listener()
			Expect(l.Status.AppliedPlacement).To(BeNil())
			Expect(h.exists(rlRef, &gatewayv1.RouteListener{})).To(BeFalse())
			Expect(graceReady(l).Reason).To(Equal(appDeletedReason))
			Expect(graceReady(l).Message).To(ContainSubstring("no capture runs"))
		},
		Entry("consumer Application removed", "consumer", "c-app", false),
		Entry("provider Application being deleted", "provider", "p-app", true),
	)

	It("A2: a recreated Application has a new UID, so capture is re-approved through the fingerprint drain", func() {
		now := graceT0
		h, gh := newGraceHarness(newPlFixtures("c"), &now)
		l, _ := h.provision()
		oldFP := l.Status.AppliedPlacement.Fingerprint
		h.deleteApp("p-app", false)
		calls, err := h.reconcile()
		expectAppMissingRetry(h, gh, calls, err, "provider", 30*time.Second)

		// t0+4m: the provider Application is recreated, with a new UID.
		now = graceT0.Add(4 * time.Minute)
		app := plApp("p-app", "team-p", "p")
		app.UID = "p-app-recreated-uid"
		app.Labels = map[string]string{cconfig.EnvironmentLabelKey: plEnv}
		Expect(h.raw.Create(context.Background(), app)).To(Succeed())
		calls = h.mustReconcile()
		Expect(plCountVerb(calls, "Delete")).To(BeZero())
		plExpectNoCaptureWrites(calls)
		l = h.listener()
		Expect(l.Status.ApplicationMissingSince).To(BeNil())
		Expect(l.Status.Draining).ToNot(BeNil())
		Expect(l.Status.Draining.Reason).To(Equal("fingerprint changed"))
		Expect(l.Status.Draining.OldFingerprint).To(Equal(oldFP))
		Expect(graceReady(l).Reason).ToNot(Equal(appDeletedReason))
	})

	It("A2b: an Application that reappears with the same UID leaves capture untouched and clears the start time", func() {
		now := graceT0
		h, gh := newGraceHarness(newPlFixtures("c"), &now)
		l, _ := h.provision()
		applied := l.Status.AppliedPlacement.DeepCopy()
		// Without a Reader the live read goes through the same client, so both
		// reads miss the provider Application for a while.
		h.missCachedApp("p-app")
		calls, err := h.reconcile()
		expectAppMissingRetry(h, gh, calls, err, "provider", 30*time.Second)
		Expect(h.listener().Status.ApplicationMissingSince).ToNot(BeNil())

		// t0+4m: the same Application is found again.
		now = graceT0.Add(4 * time.Minute)
		h.getErr = nil
		calls = h.mustReconcile()
		Expect(plCountVerb(calls, "Delete")).To(BeZero())
		plExpectNoCaptureWrites(calls)
		l = h.listener()
		Expect(l.Status.ApplicationMissingSince).To(BeNil())
		Expect(l.Status.Draining).To(BeNil())
		Expect(l.Status.AppliedPlacement).To(Equal(applied))
		Expect(graceReady(l).Reason).ToNot(Equal(appDeletedReason))
	})

	It("A8: a deleted consumer Application keeps capture for the grace period although its ApiSubscription is gone with it", func() {
		now := graceT0
		f := newPlFixtures("c")
		h, gh := newGraceHarness(f, &now)
		h.provision()
		h.deleteApp("c-app", false)
		Expect(h.raw.Delete(context.Background(), f.subscription.DeepCopy())).To(Succeed())

		calls, err := h.reconcile()
		expectAppMissingRetry(h, gh, calls, err, "consumer", 30*time.Second)
		Expect(h.listener().Status.ApplicationMissingSince).ToNot(BeNil())
	})

	It("A9: a consumer Application whose live read fails is no evidence of deletion, so a missing ApiSubscription drains nothing", func() {
		now := graceT0
		f := newPlFixtures("c")
		h, gh := newGraceHarness(f, &now)
		l, _ := h.provision()
		applied := l.Status.AppliedPlacement.DeepCopy()
		h.missCachedApp("c-app")
		gh.Reader = &plLiveReader{h: h, err: func(key client.ObjectKey, obj client.Object) error {
			if _, ok := obj.(*applicationv1.Application); ok && key.Name == "c-app" {
				return apierrors.NewServiceUnavailable("application API unavailable")
			}
			return nil
		}}
		Expect(h.raw.Delete(context.Background(), f.subscription.DeepCopy())).To(Succeed())

		calls := h.mustReconcile()
		Expect(gh.err).To(MatchError(ContainSubstring("failed to resolve consumer Application")))
		Expect(plCountVerb(calls, "Delete")).To(BeZero())
		plExpectNoCaptureWrites(calls)
		l = h.listener()
		Expect(l.Status.Draining).To(BeNil())
		Expect(l.Status.AppliedPlacement).To(Equal(applied))
	})

	It("A4: an Application found again but not ready clears the start time, so a later deletion gets a new grace period", func() {
		now := graceT0
		h, gh := newGraceHarness(newPlFixtures("c"), &now)
		h.provision()
		h.deleteApp("p-app", false)
		calls, err := h.reconcile()
		expectAppMissingRetry(h, gh, calls, err, "provider", 30*time.Second)

		// t0+1m: the provider Application is recreated but not ready yet.
		now = graceT0.Add(time.Minute)
		app := plApp("p-app", "team-p", "p")
		app.Labels = map[string]string{cconfig.EnvironmentLabelKey: plEnv}
		app.Status.Conditions = []metav1.Condition{{Type: condition.ConditionTypeReady, Status: metav1.ConditionFalse, Reason: "NotReady"}}
		Expect(h.raw.Create(context.Background(), app)).To(Succeed())
		calls = h.mustReconcile()
		Expect(plCountVerb(calls, "Delete")).To(BeZero())
		l := h.listener()
		Expect(l.Status.ApplicationMissingSince).To(BeNil())
		Expect(plBlocked(l)).To(ContainSubstring("is not ready"))

		// t0+61m: it is deleted again; the grace period starts anew.
		now = graceT0.Add(61 * time.Minute)
		h.deleteApp("p-app", false)
		calls, err = h.reconcile()
		expectAppMissingRetry(h, gh, calls, err, "provider", 30*time.Second)
		l = h.listener()
		Expect(l.Status.ApplicationMissingSince).ToNot(BeNil())
		Expect(l.Status.ApplicationMissingSince.Time).To(BeTemporally("==", now))
	})

	It("A5: a not-ready consumer does not hide a deleted provider", func() {
		now := graceT0
		h, gh := newGraceHarness(newPlFixtures("c"), &now)
		h.provision()
		app := &applicationv1.Application{}
		Expect(h.raw.Get(context.Background(), k8stypes.NamespacedName{Name: "c-app", Namespace: plTeamNs}, app)).To(Succeed())
		app.Status.Conditions = []metav1.Condition{{Type: condition.ConditionTypeReady, Status: metav1.ConditionFalse, Reason: "NotReady"}}
		h.update(app)
		h.deleteApp("p-app", false)

		calls, err := h.reconcile()
		expectAppMissingRetry(h, gh, calls, err, "provider", 30*time.Second)
		l := h.listener()
		Expect(l.Status.ApplicationMissingSince).ToNot(BeNil())
		Expect(l.Status.ApplicationMissingSince.Time).To(BeTemporally("==", graceT0))
	})

	It("A6: a failed live read is no evidence, so no grace period starts", func() {
		now := graceT0
		h, gh := newGraceHarness(newPlFixtures("c"), &now)
		l, _ := h.provision()
		applied := l.Status.AppliedPlacement.DeepCopy()
		h.missCachedApp("p-app")
		gh.Reader = &plLiveReader{h: h, err: func(key client.ObjectKey, obj client.Object) error {
			if _, ok := obj.(*applicationv1.Application); ok && key.Name == "p-app" {
				return apierrors.NewServiceUnavailable("application API unavailable")
			}
			return nil
		}}

		for _, elapsed := range []time.Duration{0, 10 * time.Minute} {
			now = graceT0.Add(elapsed)
			calls := h.mustReconcile()
			Expect(gh.err).To(MatchError(ContainSubstring("failed to resolve provider Application")))
			Expect(plCountVerb(calls, "Delete")).To(BeZero())
			plExpectNoCaptureWrites(calls)
			l = h.listener()
			Expect(l.Status.ApplicationMissingSince).To(BeNil())
			Expect(l.Status.Draining).To(BeNil())
			Expect(l.Status.AppliedPlacement).To(Equal(applied))
		}
	})

	It("A7: a cached miss that the live read finds is cache lag, so no grace period starts", func() {
		now := graceT0
		h, gh := newGraceHarness(newPlFixtures("c"), &now)
		l, _ := h.provision()
		applied := l.Status.AppliedPlacement.DeepCopy()
		h.missCachedApp("p-app")
		gh.Reader = &plLiveReader{h: h}

		calls := h.mustReconcile()
		Expect(gh.err).To(MatchError(ContainSubstring("failed to resolve provider Application")))
		Expect(plCountVerb(calls, "Delete")).To(BeZero())
		plExpectNoCaptureWrites(calls)
		l = h.listener()
		Expect(l.Status.ApplicationMissingSince).To(BeNil())
		Expect(l.Status.Draining).To(BeNil())
		Expect(l.Status.AppliedPlacement).To(Equal(applied))
	})

	It("A3: an Application that exists but is not ready blocks without touching capture", func() {
		now := graceT0
		h, _ := newGraceHarness(newPlFixtures("c"), &now)
		l, _ := h.provision()
		applied := l.Status.AppliedPlacement.DeepCopy()
		app := &applicationv1.Application{}
		Expect(h.raw.Get(context.Background(), k8stypes.NamespacedName{Name: "c-app", Namespace: plTeamNs}, app)).To(Succeed())
		app.Status.Conditions = []metav1.Condition{{Type: condition.ConditionTypeReady, Status: metav1.ConditionFalse, Reason: "NotReady"}}
		h.update(app)

		for _, elapsed := range []time.Duration{0, 10 * time.Minute} {
			now = graceT0.Add(elapsed)
			calls := h.mustReconcile()
			Expect(plCountVerb(calls, "Delete")).To(BeZero())
			plExpectNoCaptureWrites(calls)
			l = h.listener()
			Expect(l.Status.ApplicationMissingSince).To(BeNil())
			Expect(l.Status.Draining).To(BeNil())
			Expect(l.Status.AppliedPlacement).To(Equal(applied))
			Expect(plBlocked(l)).To(ContainSubstring("is not ready"))
		}
	})
})
