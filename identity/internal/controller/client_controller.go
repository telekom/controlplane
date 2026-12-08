// Copyright 2025 Deutsche Telekom IT GmbH
//
// SPDX-License-Identifier: Apache-2.0

//nolint:dupl // Controllers intentionally mirror each other.
package controller

import (
	"context"
	"errors"

	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/client-go/tools/record"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/builder"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/controller"
	"sigs.k8s.io/controller-runtime/pkg/handler"
	"sigs.k8s.io/controller-runtime/pkg/log"
	"sigs.k8s.io/controller-runtime/pkg/predicate"
	"sigs.k8s.io/controller-runtime/pkg/reconcile"

	"github.com/telekom/controlplane/common/pkg/changeset"
	cconfig "github.com/telekom/controlplane/common/pkg/config"
	cc "github.com/telekom/controlplane/common/pkg/controller"
	"github.com/telekom/controlplane/common/pkg/types"
	identityv1 "github.com/telekom/controlplane/identity/api/v1"
	clientHandler "github.com/telekom/controlplane/identity/internal/handler/client"
	"github.com/telekom/controlplane/identity/pkg/keycloak"
)

// ClientReconciler reconciles a Client object
type ClientReconciler struct {
	client.Client
	Scheme        *runtime.Scheme
	Recorder      record.EventRecorder
	ClientFactory keycloak.ServiceFactory
	Gate          *changeset.Gate

	cc.Controller[*identityv1.Client]
}

// +kubebuilder:rbac:groups=core,resources=events,verbs=create;patch
// +kubebuilder:rbac:groups=core,resources=configmaps,verbs=get;list;watch
// +kubebuilder:rbac:groups=identity.cp.ei.telekom.de,resources=clients,verbs=get;list;watch;create;update;patch;delete
// +kubebuilder:rbac:groups=identity.cp.ei.telekom.de,resources=clients/status,verbs=get;update;patch
// +kubebuilder:rbac:groups=identity.cp.ei.telekom.de,resources=clients/finalizers,verbs=update
// +kubebuilder:rbac:groups=identity.cp.ei.telekom.de,resources=realms,verbs=get;list;watch;create;update;patch;delete

func (r *ClientReconciler) Reconcile(ctx context.Context, req ctrl.Request) (ctrl.Result, error) {
	return r.Controller.Reconcile(ctx, req, &identityv1.Client{})
}

// SetupWithManager sets up the controller with the Manager.
func (r *ClientReconciler) SetupWithManager(mgr ctrl.Manager) error {
	if r.ClientFactory == nil {
		return errors.New("keycloak service factory is required")
	}
	r.Recorder = mgr.GetEventRecorderFor("client-controller")
	r.Controller = cc.NewController(clientHandler.NewHandlerClient(r.ClientFactory, r.Gate), r.Client, r.Recorder)

	return ctrl.NewControllerManagedBy(mgr).
		For(&identityv1.Client{}, builder.WithPredicates(cc.Count("client", cc.RoleFor,
			predicate.Or(
				predicate.GenerationChangedPredicate{},
				predicate.LabelChangedPredicate{},
				changeset.ApprovalChangedPredicate(),
				disableSecretRotationChangedPredicate(),
			)))).
		Watches(&identityv1.Realm{},
			handler.EnqueueRequestsFromMapFunc(r.mapRealmObjToIdentityClient),
			builder.WithPredicates(cc.Count("client", cc.RoleWatches, RealmRelevantForClientPredicate{}, cc.SkipInitialListPredicate{}))).
		WithOptions(controller.Options{
			MaxConcurrentReconciles: cconfig.MaxConcurrentReconciles,
			RateLimiter:             cc.NewRateLimiter(),
		}).
		Complete(r)
}

// mapRealmObjToIdentityClient maps identity realm object to reconcile requests.
// Uses a field index on spec.realm for efficient lookup instead of listing
// all Clients in the environment and filtering in-memory.
func (r *ClientReconciler) mapRealmObjToIdentityClient(ctx context.Context, obj client.Object) []reconcile.Request {
	logger := log.FromContext(ctx)

	realm, ok := obj.(*identityv1.Realm)
	if !ok {
		logger.V(0).Info("object is not a Realm")
		return nil
	}
	if realm.Labels == nil {
		return nil
	}

	listOpts := []client.ListOption{
		client.MatchingFields{
			IndexFieldSpecRealm: types.ObjectRefFromObject(realm).String(),
		},
		client.MatchingLabels{
			cconfig.EnvironmentLabelKey: realm.Labels[cconfig.EnvironmentLabelKey],
		},
	}

	list := &identityv1.ClientList{}
	if err := r.List(ctx, list, listOpts...); err != nil {
		logger.Error(err, "failed to list Clients")
		return nil
	}

	requests := make([]reconcile.Request, 0, len(list.Items))
	for i := range list.Items {
		item := &list.Items[i]
		requests = append(requests, reconcile.Request{NamespacedName: client.ObjectKeyFromObject(item)})
	}

	return requests
}
