// Copyright 2025 Deutsche Telekom IT GmbH
//
// SPDX-License-Identifier: Apache-2.0

package controller

import (
	"context"

	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/client-go/tools/record"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/builder"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/controller"
	"sigs.k8s.io/controller-runtime/pkg/handler"
	"sigs.k8s.io/controller-runtime/pkg/predicate"
	"sigs.k8s.io/controller-runtime/pkg/reconcile"

	apiapi "github.com/telekom/controlplane/api/api/v1"
	cconfig "github.com/telekom/controlplane/common/pkg/config"
	cc "github.com/telekom/controlplane/common/pkg/controller"
	"github.com/telekom/controlplane/common/pkg/types"
	rover "github.com/telekom/controlplane/rover/api/v1"
	apispec_handler "github.com/telekom/controlplane/rover/internal/handler/apispecification"
)

// ApiSpecificationReconciler reconciles a ApiSpecification object
type ApiSpecificationReconciler struct {
	client.Client
	Scheme   *runtime.Scheme
	Recorder record.EventRecorder

	cc.Controller[*rover.ApiSpecification]
}

// +kubebuilder:rbac:groups=core,resources=events,verbs=create;patch

// +kubebuilder:rbac:groups=rover.cp.ei.telekom.de,resources=apispecifications,verbs=get;list;watch;create;update;patch;delete
// +kubebuilder:rbac:groups=rover.cp.ei.telekom.de,resources=apispecifications/status,verbs=get;update;patch
// +kubebuilder:rbac:groups=rover.cp.ei.telekom.de,resources=apispecifications/finalizers,verbs=update
// +kubebuilder:rbac:groups=rover.cp.ei.telekom.de,resources=apichangelogs;roadmaps,verbs=get;list;watch
// +kubebuilder:rbac:groups=api.cp.ei.telekom.de,resources=apis,verbs=get;list;watch;create;update;patch;delete
// +kubebuilder:rbac:groups=admin.cp.ei.telekom.de,resources=zones,verbs=get;list;watch

func (r *ApiSpecificationReconciler) Reconcile(ctx context.Context, req ctrl.Request) (ctrl.Result, error) {
	return r.Controller.Reconcile(ctx, req, &rover.ApiSpecification{})
}

// MapDocumentToApiSpecification enqueues the ApiSpecification that an ApiChangelog or Roadmap describes.
// For updates the old and the new object are both mapped, so retargeting a document also
// reconciles the specification it no longer describes.
func MapDocumentToApiSpecification(_ context.Context, obj client.Object) []reconcile.Request {
	var ref types.TypedObjectRef
	switch doc := obj.(type) {
	case *rover.ApiChangelog:
		ref = doc.Spec.SpecificationRef
	case *rover.Roadmap:
		ref = doc.Spec.SpecificationRef
	default:
		return nil
	}
	if ref.Name == "" || !apispec_handler.DescribesApiSpecification(ref, obj.GetNamespace(), ref.Name) {
		return nil
	}
	return []reconcile.Request{{NamespacedName: client.ObjectKey{Name: ref.Name, Namespace: obj.GetNamespace()}}}
}

// SetupWithManager sets up the controller with the Manager.
func (r *ApiSpecificationReconciler) SetupWithManager(mgr ctrl.Manager) error {
	r.Recorder = mgr.GetEventRecorderFor("apispecification-controller")

	h := &apispec_handler.ApiSpecificationHandler{}

	for _, doc := range []client.Object{&rover.ApiChangelog{}, &rover.Roadmap{}} {
		if err := mgr.GetFieldIndexer().IndexField(context.Background(), doc, apispec_handler.SpecificationNameField, apispec_handler.SpecificationNameIndexer); err != nil {
			return err
		}
	}

	r.Controller = cc.NewController(h, r.Client, r.Recorder)

	return ctrl.NewControllerManagedBy(mgr).
		For(&rover.ApiSpecification{}, builder.WithPredicates(cc.Count("apispecification", cc.RoleFor))).
		Owns(&apiapi.Api{}, builder.WithPredicates(cc.Count("apispecification", cc.RoleOwns))).
		Watches(&rover.ApiChangelog{},
			handler.EnqueueRequestsFromMapFunc(MapDocumentToApiSpecification),
			builder.WithPredicates(cc.Count("apispecification", cc.RoleWatches, predicate.ResourceVersionChangedPredicate{}, cc.SkipInitialListPredicate{})),
		).
		Watches(&rover.Roadmap{},
			handler.EnqueueRequestsFromMapFunc(MapDocumentToApiSpecification),
			builder.WithPredicates(cc.Count("apispecification", cc.RoleWatches, predicate.ResourceVersionChangedPredicate{}, cc.SkipInitialListPredicate{})),
		).
		WithOptions(controller.Options{
			MaxConcurrentReconciles: cconfig.MaxConcurrentReconciles,
			RateLimiter:             cc.NewRateLimiter(),
		}).
		Complete(r)
}
