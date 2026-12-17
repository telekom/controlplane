// SPDX-FileCopyrightText: 2026 Deutsche Telekom AG
// SPDX-License-Identifier: Apache-2.0

package controller

import (
	"context"

	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/builder"
	"sigs.k8s.io/controller-runtime/pkg/controller"

	"github.com/telekom/controlplane/common/pkg/config"
	cc "github.com/telekom/controlplane/common/pkg/controller"
	identityv1 "github.com/telekom/controlplane/identity/api/v1"
	"github.com/telekom/controlplane/identity/internal/handler/externalidentityprovider"
)

// ExternalIdentityProviderReconciler reconciles external provider registrations.
type ExternalIdentityProviderReconciler struct {
	cc.Controller[*identityv1.ExternalIdentityProvider]
}

// +kubebuilder:rbac:groups=identity.cp.ei.telekom.de,resources=externalidentityproviders,verbs=get;list;watch;update
// +kubebuilder:rbac:groups=identity.cp.ei.telekom.de,resources=externalidentityproviders/status,verbs=get;update;patch
// +kubebuilder:rbac:groups=identity.cp.ei.telekom.de,resources=externalidentityproviders/finalizers,verbs=update

func (r *ExternalIdentityProviderReconciler) Reconcile(ctx context.Context, req ctrl.Request) (ctrl.Result, error) {
	return r.Controller.Reconcile(ctx, req, &identityv1.ExternalIdentityProvider{})
}

func (r *ExternalIdentityProviderReconciler) SetupWithManager(mgr ctrl.Manager) error {
	r.Controller = cc.NewController(&externalidentityprovider.HandlerExternalIdentityProvider{Reader: mgr.GetAPIReader()},
		mgr.GetClient(), mgr.GetEventRecorderFor("externalidentityprovider-controller"))

	return ctrl.NewControllerManagedBy(mgr).
		For(&identityv1.ExternalIdentityProvider{}, builder.WithPredicates(cc.Count("externalidentityprovider", cc.RoleFor))).
		WithOptions(controller.Options{
			MaxConcurrentReconciles: config.MaxConcurrentReconciles,
			RateLimiter:             cc.NewRateLimiter(),
		}).
		Complete(r)
}
