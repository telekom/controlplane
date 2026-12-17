// Copyright 2025 Deutsche Telekom IT GmbH
//
// SPDX-License-Identifier: Apache-2.0

package controller

import (
	"context"
	"fmt"
	"os"

	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"

	agenticv1 "github.com/telekom/controlplane/agentic/api/v1"
	apiapi "github.com/telekom/controlplane/api/api/v1"
	applicationv1 "github.com/telekom/controlplane/application/api/v1"
	cconfig "github.com/telekom/controlplane/common/pkg/config"
	"github.com/telekom/controlplane/common/pkg/controller/index"
	eventv1 "github.com/telekom/controlplane/event/api/v1"
	filev1 "github.com/telekom/controlplane/file/api/v1"
	permissionv1 "github.com/telekom/controlplane/permission/api/v1"
	roverv1 "github.com/telekom/controlplane/rover/api/v1"
	roverindex "github.com/telekom/controlplane/rover/internal/index"
	application_handler "github.com/telekom/controlplane/rover/internal/handler/rover/application"
	spectre_handler "github.com/telekom/controlplane/rover/internal/handler/rover/spectre"
	spectrev1 "github.com/telekom/controlplane/spectre/api/v1"
)

// ListenerApplicationIndexKey indexes Rovers by the names of the Applications
// their listeners reference as consumer or provider.
const ListenerApplicationIndexKey = "spec.listeners.application"

func indexListenerApplications(obj client.Object) []string {
	rover, ok := obj.(*roverv1.Rover)
	if !ok {
		return nil
	}
	names := make([]string, 0, 2*len(rover.Spec.Listeners))
	for _, rl := range rover.Spec.Listeners {
		names = append(names, spectre_handler.ApplicationName(rl.Consumer), spectre_handler.ApplicationName(rl.Provider))
	}
	return names
}

func RegisterIndicesOrDie(ctx context.Context, mgr ctrl.Manager) {
	err := index.SetOwnerIndex(ctx, mgr.GetFieldIndexer(), &apiapi.Api{})
	if err != nil {
		ctrl.Log.Error(err, "unable to create ownerIndex Api")
		os.Exit(1)
	}

	err = index.SetOwnerIndex(ctx, mgr.GetFieldIndexer(), &apiapi.ApiSubscription{})
	if err != nil {
		ctrl.Log.Error(err, "unable to create ownerIndex for ApiSubscription")
		os.Exit(1)
	}
	err = index.SetOwnerIndex(ctx, mgr.GetFieldIndexer(), &apiapi.ApiExposure{})
	if err != nil {
		ctrl.Log.Error(err, "unable to create ownerIndex for ApiExposure")
		os.Exit(1)
	}
	err = index.SetOwnerIndex(ctx, mgr.GetFieldIndexer(), &applicationv1.Application{})
	if err != nil {
		ctrl.Log.Error(err, "unable to create ownerIndex for Application")
		os.Exit(1)
	}

	for _, doc := range []client.Object{&roverv1.ApiChangelog{}, &roverv1.Roadmap{}} {
		err = mgr.GetFieldIndexer().IndexField(ctx, doc, roverindex.FieldSpecificationRef, roverindex.IndexSpecificationRef)
		if err != nil {
			ctrl.Log.Error(err, "unable to create specification index", "kind", fmt.Sprintf("%T", doc))
			os.Exit(1)
		}
	}

	if cconfig.FeaturePubSub.IsEnabled() {
		err = index.SetOwnerIndex(ctx, mgr.GetFieldIndexer(), &eventv1.EventExposure{})
		if err != nil {
			ctrl.Log.Error(err, "unable to create ownerIndex for EventExposure")
			os.Exit(1)
		}
		err = index.SetOwnerIndex(ctx, mgr.GetFieldIndexer(), &eventv1.EventSubscription{})
		if err != nil {
			ctrl.Log.Error(err, "unable to create ownerIndex for EventSubscription")
			os.Exit(1)
		}
		err = mgr.GetFieldIndexer().IndexField(ctx, &roverv1.Rover{}, application_handler.AdditionalPublisherIndexKey, application_handler.IndexAdditionalPublisherIds)
		if err != nil {
			ctrl.Log.Error(err, "unable to create additional publisher index for Rover")
			os.Exit(1)
		}
		err = index.SetOwnerIndex(ctx, mgr.GetFieldIndexer(), &eventv1.EventType{})
		if err != nil {
			ctrl.Log.Error(err, "unable to create ownerIndex for EventType")
			os.Exit(1)
		}
	}

	if cconfig.FeaturePermission.IsEnabled() {
		err = index.SetOwnerIndex(ctx, mgr.GetFieldIndexer(), &permissionv1.PermissionSet{})
		if err != nil {
			ctrl.Log.Error(err, "unable to create ownerIndex for PermissionSet")
			os.Exit(1)
		}
	}

	if cconfig.FeatureAiGateway.IsEnabled() {
		err = index.SetOwnerIndex(ctx, mgr.GetFieldIndexer(), &agenticv1.AgenticExposure{})
		if err != nil {
			ctrl.Log.Error(err, "unable to create ownerIndex for AgenticExposure")
			os.Exit(1)
		}
		err = index.SetOwnerIndex(ctx, mgr.GetFieldIndexer(), &agenticv1.AgenticSubscription{})
		if err != nil {
			ctrl.Log.Error(err, "unable to create ownerIndex for AgenticSubscription")
			os.Exit(1)
		}
	}

	if cconfig.FeatureFile.IsEnabled() {
		err = index.SetOwnerIndex(ctx, mgr.GetFieldIndexer(), &filev1.FileExposure{})
		if err != nil {
			ctrl.Log.Error(err, "unable to create ownerIndex for FileExposure")
			os.Exit(1)
		}
		err = index.SetOwnerIndex(ctx, mgr.GetFieldIndexer(), &filev1.FileSubscription{})
		if err != nil {
			ctrl.Log.Error(err, "unable to create ownerIndex for FileSubscription")
			os.Exit(1)
		}
	}

	if cconfig.FeatureSpectre.IsEnabled() {
		err = index.SetOwnerIndex(ctx, mgr.GetFieldIndexer(), &spectrev1.SpectreApplication{})
		if err != nil {
			ctrl.Log.Error(err, "unable to create ownerIndex for SpectreApplication")
			os.Exit(1)
		}
		err = index.SetOwnerIndex(ctx, mgr.GetFieldIndexer(), &spectrev1.Listener{})
		if err != nil {
			ctrl.Log.Error(err, "unable to create ownerIndex for Listener")
			os.Exit(1)
		}
		err = mgr.GetFieldIndexer().IndexField(ctx, &roverv1.Rover{}, ListenerApplicationIndexKey, indexListenerApplications)
		if err != nil {
			ctrl.Log.Error(err, "unable to create listener application index for Rover")
			os.Exit(1)
		}
	}
}
