// SPDX-FileCopyrightText: 2026 Deutsche Telekom AG
// SPDX-License-Identifier: Apache-2.0

package controller

import (
	"context"

	"github.com/go-logr/logr"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/tools/record"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/builder"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/controller"
	"sigs.k8s.io/controller-runtime/pkg/controller/controllerutil"
	"sigs.k8s.io/controller-runtime/pkg/event"
	"sigs.k8s.io/controller-runtime/pkg/handler"
	"sigs.k8s.io/controller-runtime/pkg/predicate"

	"github.com/telekom/controlplane/common/pkg/condition"
	"github.com/telekom/controlplane/common/pkg/config"
	cc "github.com/telekom/controlplane/common/pkg/controller"
	"github.com/telekom/controlplane/common/pkg/errors/ctrlerrors"
	identityv1 "github.com/telekom/controlplane/identity/api/v1"
	"github.com/telekom/controlplane/identity/internal/handler/externalidentityprovider"
	"github.com/telekom/controlplane/identity/internal/issuer"
)

// ExternalIdentityProviderReconciler reconciles external provider registrations.
type ExternalIdentityProviderReconciler struct {
	client   client.Client
	cache    client.Reader
	recorder record.EventRecorder
	cc.Controller[*identityv1.ExternalIdentityProvider]
}

// +kubebuilder:rbac:groups=identity.cp.ei.telekom.de,resources=externalidentityproviders,verbs=get;list;watch;update
// +kubebuilder:rbac:groups=identity.cp.ei.telekom.de,resources=externalidentityproviders/status,verbs=get;update;patch
// +kubebuilder:rbac:groups=identity.cp.ei.telekom.de,resources=externalidentityproviders/finalizers,verbs=update

func (r *ExternalIdentityProviderReconciler) Reconcile(ctx context.Context, req ctrl.Request) (ctrl.Result, error) {
	// The namespace owns the registration even if it predates label validation.
	provider := &identityv1.ExternalIdentityProvider{}
	if err := r.client.Get(ctx, req.NamespacedName, provider); err != nil {
		if apierrors.IsNotFound(err) {
			return ctrl.Result{}, nil
		}
		return ctrl.Result{}, ctrlerrors.RetryableErrorf("reading external identity provider: %v", err)
	}

	if env, ok := cc.GetEnvironment(provider); !ok || env != provider.Namespace {
		return ctrl.Result{}, r.reconcileInvalidEnvironment(ctx, provider)
	}
	if cc.IsBeingDeleted(provider) && !controllerutil.ContainsFinalizer(provider, config.FinalizerName) {
		return ctrl.Result{}, nil
	}
	return r.Controller.Reconcile(ctx, req, &identityv1.ExternalIdentityProvider{})
}

func (r *ExternalIdentityProviderReconciler) reconcileInvalidEnvironment(ctx context.Context, provider *identityv1.ExternalIdentityProvider) error {
	log := logr.FromContextOrDiscard(ctx)
	if cc.IsBeingDeleted(provider) {
		// Repair only a terminating registration so the normal finalizer
		// update passes admission on the next reconciliation.
		metav1.SetMetaDataLabel(&provider.ObjectMeta, config.EnvironmentLabelKey, provider.Namespace)
		if err := r.client.Update(ctx, provider); err != nil {
			return ctrlerrors.RetryableErrorf("restoring environment for deletion: %v", err)
		}
		const message = "Restored the environment label from the namespace to finish deletion"
		log.V(0).Info(message)
		r.recorder.Event(provider, corev1.EventTypeNormal, "EnvironmentLabelRestored", message)
		return nil
	}
	// FirstSetup would try to add a finalizer before checking the environment.
	const reason = "the environment label must match the provider's namespace"
	if provider.SetCondition(condition.NewBlockedCondition(reason)) {
		if err := r.client.Status().Update(ctx, provider); err != nil {
			return ctrlerrors.RetryableErrorf("blocking misplaced registration: %v", err)
		}
		log.V(0).Info("Blocked external identity provider registration", "reason", reason)
		r.recorder.Event(provider, corev1.EventTypeWarning, "InvalidEnvironmentLabel", reason)
	}
	return nil
}

func (r *ExternalIdentityProviderReconciler) SetupWithManager(mgr ctrl.Manager) error {
	r.client = mgr.GetClient()
	r.cache = mgr.GetCache()
	r.recorder = mgr.GetEventRecorderFor("externalidentityprovider-controller")
	// Both the handler and the peer watch need to see mislabeled registrations.
	// issuer.Peers and issuer.Conflict isolate their reads with client.InNamespace(provider.Namespace).
	r.Controller = cc.NewController(&externalidentityprovider.HandlerExternalIdentityProvider{
		Reader: mgr.GetAPIReader(),
		Cache:  r.cache,
	}, r.client, r.recorder)

	// Issuers are immutable until deletion completes. A relist can report a
	// delete and recreate under the same name as a single update.
	peerChanges := predicate.Funcs{UpdateFunc: func(e event.UpdateEvent) bool {
		return e.ObjectOld.GetUID() != e.ObjectNew.GetUID()
	}}
	return ctrl.NewControllerManagedBy(mgr).
		For(&identityv1.ExternalIdentityProvider{}, builder.WithPredicates(cc.Count("externalidentityprovider", cc.RoleFor))).
		Watches(&identityv1.ExternalIdentityProvider{}, handler.EnqueueRequestsFromMapFunc(r.mapIssuerPeers),
			builder.WithPredicates(cc.Count("externalidentityprovider", cc.RoleWatches,
				peerChanges, cc.SkipInitialListPredicate{}))).
		WithOptions(controller.Options{
			MaxConcurrentReconciles: config.MaxConcurrentReconciles,
			RateLimiter:             cc.NewRateLimiter(),
		}).
		Complete(r)
}

func (r *ExternalIdentityProviderReconciler) mapIssuerPeers(ctx context.Context, obj client.Object) []ctrl.Request {
	provider, ok := obj.(*identityv1.ExternalIdentityProvider)
	if !ok {
		return nil
	}
	peers, err := issuer.Peers(ctx, r.cache, provider)
	if err != nil {
		logr.FromContextOrDiscard(ctx).Error(err, "Failed to find registrations sharing an issuer",
			"provider", client.ObjectKeyFromObject(provider))
		return nil
	}
	requests := make([]ctrl.Request, 0, len(peers))
	for key := range peers {
		requests = append(requests, ctrl.Request{NamespacedName: key})
	}
	return requests
}
