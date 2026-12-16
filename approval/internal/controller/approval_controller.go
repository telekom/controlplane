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
	"sigs.k8s.io/controller-runtime/pkg/event"
	"sigs.k8s.io/controller-runtime/pkg/predicate"

	approvalv1 "github.com/telekom/controlplane/approval/api/v1"
	"github.com/telekom/controlplane/approval/internal/config"
	approval_handler "github.com/telekom/controlplane/approval/internal/handler/approval"
	cconfig "github.com/telekom/controlplane/common/pkg/config"
	cc "github.com/telekom/controlplane/common/pkg/controller"
)

// ApprovalReconciler reconciles a Approval object
type ApprovalReconciler struct {
	client.Client
	Scheme   *runtime.Scheme
	Recorder record.EventRecorder

	ExpirationConfig *config.ExpirationConfig

	cc.Controller[*approvalv1.Approval]
}

// +kubebuilder:rbac:groups=core,resources=events,verbs=create;patch
// +kubebuilder:rbac:groups=approval.cp.ei.telekom.de,resources=approvals,verbs=get;list;watch;create;update;patch;delete
// +kubebuilder:rbac:groups=approval.cp.ei.telekom.de,resources=approvals/status,verbs=get;update;patch
// +kubebuilder:rbac:groups=approval.cp.ei.telekom.de,resources=approvals/finalizers,verbs=update
// +kubebuilder:rbac:groups=notification.cp.ei.telekom.de,resources=notificationchannels,verbs=get;list;watch
// +kubebuilder:rbac:groups=notification.cp.ei.telekom.de,resources=notifications,verbs=get;list;watch;create;update;patch;delete

func (r *ApprovalReconciler) Reconcile(ctx context.Context, req ctrl.Request) (ctrl.Result, error) {
	return r.Controller.Reconcile(ctx, req, &approvalv1.Approval{})
}

// SetupWithManager sets up the controller with the Manager.
func (r *ApprovalReconciler) SetupWithManager(mgr ctrl.Manager) error {
	r.Recorder = mgr.GetEventRecorderFor("approval-controller")
	r.Controller = cc.NewController(approval_handler.NewHandler(r.ExpirationConfig), r.Client, r.Recorder)

	return ctrl.NewControllerManagedBy(mgr).
		For(&approvalv1.Approval{}, builder.WithPredicates(cc.Count("approval", cc.RoleFor))).
		Owns(&approvalv1.ApprovalExpiration{}, builder.WithPredicates(cc.Count("approval", cc.RoleOwns, expirationSpecChanged))).
		WithOptions(controller.Options{
			MaxConcurrentReconciles: cconfig.MaxConcurrentReconciles,
			RateLimiter:             cc.NewRateLimiter(),
		}).
		Complete(r)
}

// expirationSpecChanged ignores the creation of an ApprovalExpiration and updates that leave
// its spec unchanged. The Approval controller creates the expiration itself, and the expiration
// controller then adds its finalizer and status. Those events would requeue the Approval before
// the cache holds its own status update, so the requeued reconcile fails with a conflict.
// GenerationChangedPredicate alone passes every create, so creates are dropped explicitly.
var expirationSpecChanged = predicate.And(
	predicate.GenerationChangedPredicate{},
	predicate.Funcs{CreateFunc: func(event.CreateEvent) bool { return false }},
)
