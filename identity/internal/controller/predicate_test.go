// Copyright 2026 Deutsche Telekom IT GmbH
//
// SPDX-License-Identifier: Apache-2.0

package controller

import (
	"time"

	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"sigs.k8s.io/controller-runtime/pkg/event"

	"github.com/telekom/controlplane/common/pkg/condition"
	cconfig "github.com/telekom/controlplane/common/pkg/config"
	"github.com/telekom/controlplane/common/pkg/types"
	identityv1 "github.com/telekom/controlplane/identity/api/v1"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
)

func baseRealmForPredicate() *identityv1.Realm {
	return &identityv1.Realm{
		ObjectMeta: metav1.ObjectMeta{
			Name:      "realm",
			Namespace: "default",
			Labels:    map[string]string{cconfig.EnvironmentLabelKey: "test"},
		},
		Spec: identityv1.RealmSpec{
			AllowedOrigins: []string{"https://app.example.com"},
		},
		Status: identityv1.RealmStatus{
			IssuerUrl:     "https://iam.example.com/auth/realms/realm",
			AdminClientId: "admin-cli",
			AdminUserName: "admin",
			AdminPassword: "secret",
			AdminUrl:      "https://iam.example.com/auth/admin/realms/",
			AdminTokenUrl: "https://iam.example.com/auth/realms/master/protocol/openid-connect/token",
			Conditions: []metav1.Condition{{
				Type:   condition.ConditionTypeReady,
				Status: metav1.ConditionTrue,
				Reason: "Ready",
			}},
		},
	}
}

var _ = Describe("RealmRelevantForClientPredicate", func() {
	p := RealmRelevantForClientPredicate{}

	DescribeTable("filters Realm updates to fields read by Client reconciliation",
		func(mutate func(r *identityv1.Realm), expected bool) {
			old := baseRealmForPredicate()
			updated := old.DeepCopy()
			mutate(updated)
			Expect(p.Update(event.UpdateEvent{ObjectOld: old, ObjectNew: updated})).To(Equal(expected))
		},
		Entry("Ready flips to false", func(r *identityv1.Realm) {
			r.Status.Conditions = []metav1.Condition{{Type: condition.ConditionTypeReady, Status: metav1.ConditionFalse}}
		}, true),
		Entry("environment label changes", func(r *identityv1.Realm) {
			r.Labels[cconfig.EnvironmentLabelKey] = "other"
		}, true),
		Entry("AllowedOrigins changes", func(r *identityv1.Realm) {
			r.Spec.AllowedOrigins = []string{"https://other.example.com"}
		}, true),
		Entry("SecretRotation enabled", func(r *identityv1.Realm) {
			r.Spec.SecretRotation = &identityv1.SecretRotationConfig{
				ExpirationPeriod:        metav1.Duration{Duration: 24 * time.Hour},
				GracePeriod:             metav1.Duration{Duration: time.Hour},
				RemainingRotationPeriod: metav1.Duration{Duration: 24 * time.Hour},
			}
		}, true),
		Entry("IssuerUrl changes", func(r *identityv1.Realm) {
			r.Status.IssuerUrl = "https://iam2.example.com/auth/realms/realm"
		}, true),
		Entry("AdminUrl changes", func(r *identityv1.Realm) {
			r.Status.AdminUrl = "https://iam2.example.com/auth/admin/realms/"
		}, true),
		Entry("Connection changes", func(r *identityv1.Realm) {
			r.Status.Connection = &identityv1.RealmConnection{
				IdentityProvider: types.ObjectRef{Name: "idp", Namespace: "ns", UID: "uid"},
			}
		}, true),
		Entry("Status.Migration is set", func(r *identityv1.Realm) {
			r.Status.Migration = &types.MigrationStatus{Hash: "abc123", Mode: "on"}
		}, true),
		Entry("Status.LastAppliedChanges changes", func(r *identityv1.Realm) {
			r.Status.LastAppliedChanges = &types.AppliedChanges{Hash: "abc123", AppliedAt: metav1.Now()}
		}, false),
		Entry("Status.ManagedAttributes changes", func(r *identityv1.Realm) {
			r.Status.ManagedAttributes = []string{"displayName"}
		}, false),
		Entry("Processing condition changes", func(r *identityv1.Realm) {
			r.Status.Conditions = append(r.Status.Conditions, metav1.Condition{
				Type:   condition.ConditionTypeProcessing,
				Status: metav1.ConditionTrue,
			})
		}, false),
	)

	It("ignores a changed hash of a Realm that stays blocked", func() {
		old := baseRealmForPredicate()
		old.Status.Migration = &types.MigrationStatus{Hash: "abc123", Mode: "on"}
		updated := old.DeepCopy()
		updated.Status.Migration.Hash = "def456"
		Expect(p.Update(event.UpdateEvent{ObjectOld: old, ObjectNew: updated})).To(BeFalse())
	})

	It("admits non-Realm objects and create/delete/generic events", func() {
		Expect(p.Update(event.UpdateEvent{ObjectOld: &corev1.ConfigMap{}, ObjectNew: &corev1.ConfigMap{}})).To(BeTrue())
		Expect(p.Create(event.CreateEvent{Object: baseRealmForPredicate()})).To(BeTrue())
		Expect(p.Delete(event.DeleteEvent{Object: baseRealmForPredicate()})).To(BeTrue())
		Expect(p.Generic(event.GenericEvent{Object: baseRealmForPredicate()})).To(BeTrue())
	})
})

var _ = Describe("disableSecretRotationChangedPredicate", func() {
	p := disableSecretRotationChangedPredicate()

	It("admits only updates that change the disable-secret-rotation annotation", func() {
		old := &identityv1.Client{}
		same := &identityv1.Client{ObjectMeta: metav1.ObjectMeta{Annotations: map[string]string{"other": "1"}}}
		disabled := &identityv1.Client{ObjectMeta: metav1.ObjectMeta{Annotations: map[string]string{
			identityv1.DisableSecretRotationAnnotation: "true",
		}}}

		Expect(p.Update(event.UpdateEvent{ObjectOld: old, ObjectNew: same})).To(BeFalse())
		Expect(p.Update(event.UpdateEvent{ObjectOld: old, ObjectNew: disabled})).To(BeTrue())
		Expect(p.Create(event.CreateEvent{Object: old})).To(BeFalse())
		Expect(p.Delete(event.DeleteEvent{Object: old})).To(BeFalse())
	})
})
