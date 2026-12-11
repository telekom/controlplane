// Copyright 2026 Deutsche Telekom IT GmbH
//
// SPDX-License-Identifier: Apache-2.0

package controller

import (
	"slices"

	"k8s.io/apimachinery/pkg/api/equality"
	"k8s.io/apimachinery/pkg/api/meta"
	"sigs.k8s.io/controller-runtime/pkg/event"
	"sigs.k8s.io/controller-runtime/pkg/predicate"

	"github.com/telekom/controlplane/common/pkg/condition"
	cconfig "github.com/telekom/controlplane/common/pkg/config"
	identityv1 "github.com/telekom/controlplane/identity/api/v1"
)

// RealmRelevantForClientPredicate admits a Realm event to the Client controller
// only when a field the Client handler reads has changed: the Ready condition,
// whether status.migration is set, environment label, AllowedOrigins,
// SecretRotation, IssuerUrl, admin credentials/URLs, or Connection.
//
// Other status-only Realm writes such as the content of status.migration,
// status.lastAppliedChanges, status.managedAttributes and the Processing
// condition do not fan out to every Client of the Realm.
type RealmRelevantForClientPredicate struct{ predicate.Funcs }

func (RealmRelevantForClientPredicate) Update(e event.UpdateEvent) bool {
	oldRealm, oldOk := e.ObjectOld.(*identityv1.Realm)
	newRealm, newOk := e.ObjectNew.(*identityv1.Realm)
	if !oldOk || !newOk {
		return true
	}

	if meta.IsStatusConditionTrue(oldRealm.GetConditions(), condition.ConditionTypeReady) !=
		meta.IsStatusConditionTrue(newRealm.GetConditions(), condition.ConditionTypeReady) {
		return true
	}

	// A Realm can stay ready while Migration Mode blocks its changes (see ADR-0009); its
	// Clients are only planned until the block ends.
	if (oldRealm.Status.Migration == nil) != (newRealm.Status.Migration == nil) {
		return true
	}

	if oldRealm.Labels[cconfig.EnvironmentLabelKey] != newRealm.Labels[cconfig.EnvironmentLabelKey] ||
		!slices.Equal(oldRealm.Spec.AllowedOrigins, newRealm.Spec.AllowedOrigins) ||
		(oldRealm.Spec.SecretRotation != nil) != (newRealm.Spec.SecretRotation != nil) {
		return true
	}

	return realmClientStatusChanged(&oldRealm.Status, &newRealm.Status)
}

func realmClientStatusChanged(oldStatus, newStatus *identityv1.RealmStatus) bool {
	return oldStatus.IssuerUrl != newStatus.IssuerUrl ||
		oldStatus.AdminClientId != newStatus.AdminClientId ||
		oldStatus.AdminUserName != newStatus.AdminUserName ||
		oldStatus.AdminPassword != newStatus.AdminPassword ||
		oldStatus.AdminUrl != newStatus.AdminUrl ||
		oldStatus.AdminTokenUrl != newStatus.AdminTokenUrl ||
		!equality.Semantic.DeepEqual(oldStatus.Connection, newStatus.Connection)
}

func disableSecretRotationChangedPredicate() predicate.Predicate {
	return predicate.Funcs{
		UpdateFunc: func(e event.UpdateEvent) bool {
			return e.ObjectOld.GetAnnotations()[identityv1.DisableSecretRotationAnnotation] !=
				e.ObjectNew.GetAnnotations()[identityv1.DisableSecretRotationAnnotation]
		},
		CreateFunc:  func(event.CreateEvent) bool { return false },
		DeleteFunc:  func(event.DeleteEvent) bool { return false },
		GenericFunc: func(event.GenericEvent) bool { return false },
	}
}
