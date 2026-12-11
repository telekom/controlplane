// Copyright 2026 Deutsche Telekom IT GmbH
//
// SPDX-License-Identifier: Apache-2.0

package listenerdelivery

import (
	"context"
	"fmt"

	appv1 "github.com/telekom/controlplane/application/api/v1"
	cc "github.com/telekom/controlplane/common/pkg/controller"
	"github.com/telekom/controlplane/projector/internal/infrastructure"
	"github.com/telekom/controlplane/projector/internal/module"
	"github.com/telekom/controlplane/projector/internal/runtime"
	spectrev1 "github.com/telekom/controlplane/spectre/api/v1"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/builder"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/controller"
	"sigs.k8s.io/controller-runtime/pkg/handler"
	"sigs.k8s.io/controller-runtime/pkg/log"
	"sigs.k8s.io/controller-runtime/pkg/predicate"
	"sigs.k8s.io/controller-runtime/pkg/reconcile"
)

const moduleName = "listenerdelivery"

// observerIndex is distinct from the listener module's index on the same field,
// because a field index name can only be registered once per type.
const observerIndex = "listenerdelivery.spec.application.objectRef"

type deliveryModule struct{}

// Module projects the delivery settings of a SpectreApplication onto its observer
// Application. A missing Application is reported as a missing dependency and retried.
// Application events requeue the SpectreApplications that reference it, so a
// re-created Application gets its delivery row back without a resync.
var Module module.Module = deliveryModule{}

func (deliveryModule) Name() string { return moduleName }

func (deliveryModule) Register(mgr ctrl.Manager, deps module.ModuleDeps) error {
	if err := mgr.GetFieldIndexer().IndexField(context.Background(), &spectrev1.SpectreApplication{}, observerIndex, indexObserver); err != nil {
		return fmt.Errorf("index spectre application observer: %w", err)
	}
	repo := NewRepository(deps.EntClient, deps.IDResolver)
	translator := &Translator{}
	proc := &deliveryProcessor{
		processor:  runtime.NewProcessor[*spectrev1.SpectreApplication, *Data, Key](translator, repo),
		translator: translator,
		repo:       repo,
	}
	// The reconciler only Gets the object named by the reconcile request, an exact
	// key in that object's own environment.
	rec := runtime.NewReadOnlyReconciler(mgr.GetClient(), proc, deps.DeleteCache, moduleName,
		func() *spectrev1.SpectreApplication { return &spectrev1.SpectreApplication{} }, runtime.NewErrorPolicyFromConfig(deps.Config))

	return ctrl.NewControllerManagedBy(mgr).
		Named("projector-"+moduleName).
		Watches(&spectrev1.SpectreApplication{}, infrastructure.NewSyncEventHandler(deps.DeleteCache),
			builder.WithPredicates(cc.Count("projector-"+moduleName, cc.RoleWatches, predicate.ResourceVersionChangedPredicate{}))).
		Watches(&appv1.Application{}, handler.EnqueueRequestsFromMapFunc(func(ctx context.Context, obj client.Object) []reconcile.Request {
			return spectreApplicationsForApplication(ctx, mgr.GetClient(), obj)
		}),
			builder.WithPredicates(cc.Count("projector-"+moduleName, cc.RoleWatches, predicate.ResourceVersionChangedPredicate{}))).
		WithOptions(controller.Options{
			MaxConcurrentReconciles: deps.Config.ConcurrencyFor(moduleName),
			RateLimiter:             module.NewRateLimiter(deps.Config),
			ReconciliationTimeout:   deps.Config.ReconcileTimeout,
		}).Complete(rec)
}

func ownerKey(namespace, name string) string { return namespace + "/" + name }

func indexObserver(obj client.Object) []string {
	ref := obj.(*spectrev1.SpectreApplication).Spec.Application.ObjectRef
	if ref.Name == "" || ref.Namespace == "" {
		return nil
	}
	return []string{ownerKey(ref.Namespace, ref.Name)}
}

// The index key contains the Application's environment-prefixed namespace, so only
// SpectreApplications of the same environment match.
func spectreApplicationsForApplication(ctx context.Context, reader client.Reader, obj client.Object) []reconcile.Request {
	key := ownerKey(obj.GetNamespace(), obj.GetName())
	list := &spectrev1.SpectreApplicationList{}
	if err := reader.List(ctx, list, client.MatchingFields{observerIndex: key}); err != nil {
		log.FromContext(ctx).Error(err, "list spectre applications for observer", "application", key)
		return nil
	}
	requests := make([]reconcile.Request, 0, len(list.Items))
	for i := range list.Items {
		requests = append(requests, reconcile.Request{NamespacedName: client.ObjectKeyFromObject(&list.Items[i])})
	}
	return requests
}
