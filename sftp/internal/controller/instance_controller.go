// Copyright 2026 Deutsche Telekom IT GmbH
//
// SPDX-License-Identifier: Apache-2.0

//nolint:dupl // kubebuilder controller scaffolding is structurally identical across CRD types
package controller

import (
	"context"
	"fmt"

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
	commontypes "github.com/telekom/controlplane/common/pkg/types"
	sftpv1 "github.com/telekom/controlplane/sftp/api/v1"
	instance_handler "github.com/telekom/controlplane/sftp/internal/handler/instance"
	"github.com/telekom/controlplane/sftp/internal/service"
)

// InstanceReconciler reconciles an Instance object.
type InstanceReconciler struct {
	client.Client
	Scheme         *runtime.Scheme
	Recorder       record.EventRecorder
	ServiceFactory service.Factory
	MigrationGate  *changeset.Gate

	cc.Controller[*sftpv1.Instance]
}

// +kubebuilder:rbac:groups=core,resources=events,verbs=create;patch

// +kubebuilder:rbac:groups=sftp.cp.ei.telekom.de,resources=instances,verbs=get;list;watch;create;update;patch;delete
// +kubebuilder:rbac:groups=sftp.cp.ei.telekom.de,resources=instances/status,verbs=get;update;patch
// +kubebuilder:rbac:groups=sftp.cp.ei.telekom.de,resources=instances/finalizers,verbs=update
// +kubebuilder:rbac:groups=sftp.cp.ei.telekom.de,resources=sftpserviceconfigs,verbs=get;list;watch

func (r *InstanceReconciler) Reconcile(ctx context.Context, req ctrl.Request) (ctrl.Result, error) {
	return r.Controller.Reconcile(ctx, req, &sftpv1.Instance{})
}

// SetupWithManager sets up the controller with the Manager.
func (r *InstanceReconciler) SetupWithManager(mgr ctrl.Manager) error {
	instanceHandler, err := instance_handler.New(r.ServiceFactory)
	if err != nil {
		return fmt.Errorf("creating instance handler: %w", err)
	}
	instanceHandler.Gate = r.MigrationGate
	r.Recorder = mgr.GetEventRecorderFor("instance-controller")

	r.Controller = cc.NewController(instanceHandler, r.Client, r.Recorder)

	return ctrl.NewControllerManagedBy(mgr).
		For(&sftpv1.Instance{}).
		Watches(&sftpv1.SFTPServiceConfig{},
			handler.EnqueueRequestsFromMapFunc(r.MapSFTPServiceConfigToInstance),
			builder.WithPredicates(cc.Count("instance", cc.RoleWatches, predicate.ResourceVersionChangedPredicate{}, cc.SkipInitialListPredicate{})),
		).
		WithOptions(controller.Options{
			MaxConcurrentReconciles: cconfig.MaxConcurrentReconciles,
			RateLimiter:             cc.NewRateLimiter(),
		}).
		Complete(r)
}

func (r *InstanceReconciler) MapSFTPServiceConfigToInstance(ctx context.Context, obj client.Object) []reconcile.Request {
	sftpServiceConfig, ok := obj.(*sftpv1.SFTPServiceConfig)
	if !ok {
		return nil
	}

	environment := sftpServiceConfig.Labels[cconfig.EnvironmentLabelKey]
	if environment == "" {
		log.FromContext(ctx).V(1).Info("SFTPServiceConfig has no environment label", "sftpServiceConfig", client.ObjectKeyFromObject(sftpServiceConfig))
		return nil
	}

	list := &sftpv1.InstanceList{}
	err := r.List(ctx, list, client.MatchingLabels{cconfig.EnvironmentLabelKey: environment}, client.MatchingFields{
		sftpv1.IndexFieldSpecSFTPServiceConfigRef: commontypes.ObjectRefFromObject(sftpServiceConfig).String(),
	})
	if err != nil {
		log.FromContext(ctx).Error(err, "Failed to list Instances for SFTPServiceConfig", "sftpServiceConfig", client.ObjectKeyFromObject(sftpServiceConfig))
		return nil
	}

	reqs := make([]reconcile.Request, 0, len(list.Items))
	for i := range list.Items {
		reqs = append(reqs, reconcile.Request{NamespacedName: client.ObjectKeyFromObject(&list.Items[i])})
	}
	return reqs
}
