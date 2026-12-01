// SPDX-FileCopyrightText: 2026 Deutsche Telekom IT GmbH
//
// SPDX-License-Identifier: Apache-2.0

package controller

import (
	"context"
	"fmt"

	"k8s.io/apimachinery/pkg/api/meta"
	"k8s.io/apimachinery/pkg/labels"
	"k8s.io/apimachinery/pkg/selection"
	"k8s.io/apimachinery/pkg/types"
	"sigs.k8s.io/controller-runtime/pkg/cache"
	"sigs.k8s.io/controller-runtime/pkg/client"
	ctrllog "sigs.k8s.io/controller-runtime/pkg/log"

	approvalv1 "github.com/telekom/controlplane/approval/api/v1"
	cconfig "github.com/telekom/controlplane/common/pkg/config"
	gatewayv1 "github.com/telekom/controlplane/gateway/api/v1"
	pubsubv1 "github.com/telekom/controlplane/pubsub/api/v1"
	spectrev1 "github.com/telekom/controlplane/spectre/api/v1"
)

// DomainLabelValue is the value of cconfig.DomainLabelKey on every object Spectre creates.
const DomainLabelValue = "spectre"

// filteredListTypes returns fresh list objects for every type the cache filters by
// the Spectre domain label. Only types of which Spectre needs exclusively the
// objects it created itself are filtered. Route and Publisher are deliberately
// NOT filtered: Spectre watches target Routes and the shared generic Publisher,
// which it did not create.
func filteredListTypes() []client.ObjectList {
	return []client.ObjectList{
		&approvalv1.ApprovalRequestList{},
		&approvalv1.ApprovalList{},
		&gatewayv1.RouteListenerList{},
		&pubsubv1.SubscriberList{},
	}
}

// DomainSelector returns the label selector domain=spectre.
func DomainSelector() (labels.Selector, error) {
	req, err := labels.NewRequirement(cconfig.DomainLabelKey, selection.Equals, []string{DomainLabelValue})
	if err != nil {
		return nil, fmt.Errorf("building domain label requirement: %w", err)
	}
	return labels.NewSelector().Add(*req), nil
}

// CacheOptions returns the production cache options of the Spectre manager.
// Exactly ApprovalRequest, Approval, RouteListener and Subscriber are filtered.
func CacheOptions() (cache.Options, error) {
	sel, err := DomainSelector()
	if err != nil {
		return cache.Options{}, err
	}
	return cache.Options{
		ByObject: map[client.Object]cache.ByObject{
			&approvalv1.ApprovalRequest{}: {Label: sel},
			&approvalv1.Approval{}:        {Label: sel},
			&gatewayv1.RouteListener{}:    {Label: sel},
			&pubsubv1.Subscriber{}:        {Label: sel},
		},
	}, nil
}

// RelabelSpectreChildren adds the domain label to existing objects of the
// filtered types that lack it and are owned by a Spectre Listener or
// SpectreApplication (controller ownerReference or owner-uid label pointing to
// an existing Spectre parent). Nothing else is touched. It must run before the
// filtered cache serves reads; any error must block startup. It is idempotent.
//
// reader must be uncached (mgr.GetAPIReader()); writer is used for patches only.
func RelabelSpectreChildren(ctx context.Context, reader client.Reader, writer client.Writer) error {
	log := ctrllog.FromContext(ctx)

	parents, err := spectreParentUIDs(ctx, reader)
	if err != nil {
		return err
	}

	relabelled := 0
	for _, list := range filteredListTypes() {
		if err := reader.List(ctx, list); err != nil {
			return fmt.Errorf("listing %T for relabel: %w", list, err)
		}
		items, err := meta.ExtractList(list)
		if err != nil {
			return fmt.Errorf("extracting %T for relabel: %w", list, err)
		}
		for _, item := range items {
			obj, ok := item.(client.Object)
			if !ok {
				return fmt.Errorf("unexpected list item type %T", item)
			}
			if _, has := obj.GetLabels()[cconfig.DomainLabelKey]; has {
				continue
			}
			if !ownedBySpectre(obj, parents) {
				continue
			}
			base := obj.DeepCopyObject().(client.Object)
			lbls := obj.GetLabels()
			if lbls == nil {
				lbls = map[string]string{}
			}
			lbls[cconfig.DomainLabelKey] = DomainLabelValue
			obj.SetLabels(lbls)
			if err := writer.Patch(ctx, obj, client.MergeFrom(base)); err != nil {
				return fmt.Errorf("relabelling %T %s/%s: %w", obj, obj.GetNamespace(), obj.GetName(), err)
			}
			log.V(1).Info("Relabelled Spectre-owned child", "kind", fmt.Sprintf("%T", obj),
				"namespace", obj.GetNamespace(), "name", obj.GetName())
			relabelled++
		}
	}
	log.Info("Relabelled Spectre-owned children for the filtered cache", "count", relabelled)
	return nil
}

func spectreParentUIDs(ctx context.Context, reader client.Reader) (map[types.UID]struct{}, error) {
	uids := map[types.UID]struct{}{}
	listeners := &spectrev1.ListenerList{}
	if err := reader.List(ctx, listeners); err != nil {
		return nil, fmt.Errorf("listing Listeners for relabel: %w", err)
	}
	for i := range listeners.Items {
		uids[listeners.Items[i].UID] = struct{}{}
	}
	apps := &spectrev1.SpectreApplicationList{}
	if err := reader.List(ctx, apps); err != nil {
		return nil, fmt.Errorf("listing SpectreApplications for relabel: %w", err)
	}
	for i := range apps.Items {
		uids[apps.Items[i].UID] = struct{}{}
	}
	return uids, nil
}

func ownedBySpectre(obj client.Object, parents map[types.UID]struct{}) bool {
	if uid, ok := obj.GetLabels()[cconfig.OwnerUidLabelKey]; ok && uid != "" {
		if _, found := parents[types.UID(uid)]; found {
			return true
		}
	}
	for _, ref := range obj.GetOwnerReferences() {
		if ref.Controller == nil || !*ref.Controller {
			continue
		}
		if ref.APIVersion != spectrev1.GroupVersion.String() {
			continue
		}
		if ref.Kind == "Listener" || ref.Kind == "SpectreApplication" {
			return true
		}
	}
	return false
}
