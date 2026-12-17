// Copyright 2026 Deutsche Telekom IT GmbH
//
// SPDX-License-Identifier: Apache-2.0

package legacy_test

import (
	"strings"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/types"

	approvalv1 "github.com/telekom/controlplane/approval/api/v1"
	"github.com/telekom/controlplane/approval/internal/migration/legacy"
	"github.com/telekom/controlplane/common/pkg/config"
	ctypes "github.com/telekom/controlplane/common/pkg/types"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
)

var _ = Describe("Legacy API subscription lookup candidates", func() {
	var source *unstructured.Unstructured
	var mapping legacy.EnvironmentMapping
	BeforeEach(func() {
		source = &unstructured.Unstructured{Object: map[string]any{
			"apiVersion": "acp.ei.telekom.de/v1",
			"kind":       "Approval",
			"metadata": map[string]any{
				"name": "apisubscription--orders-v1--client", "namespace": "old--org--team",
				"uid": "legacy-uid", "resourceVersion": "42",
			},
			"spec": map[string]any{
				"environment": "old", "resourceKind": "API", "resourceAction": "subscription",
				"resourceLabel": "/orders/v1",
				"resource": map[string]any{
					"apiVersion": "acp.ei.telekom.de/v1", "kind": "ApiSubscription",
					"name": "orders-v1--client", "namespace": "old--org--team",
				},
				"requester": map[string]any{
					"resourceKind": "Application", "resourceId": "client", "hub": "org", "team": "team",
				},
				"decider": map[string]any{
					"resourceKind": "Application", "resourceId": "provider", "hub": "org", "team": "provider-team",
				},
			},
		}}
		mapping = legacy.EnvironmentMapping{
			SourceEnvironment: "old", SourceNamespace: "old--org--team",
			TargetEnvironment: "new", TargetNamespace: "new--org--team",
		}
	})

	It("uses an explicit mapping and preserves identity evidence for a later live match", func() {
		candidate, err := legacy.FindAPISubscriptionCandidate(source, mapping)
		Expect(err).NotTo(HaveOccurred())
		Expect(candidate.Target).To(Equal(types.NamespacedName{Namespace: mapping.TargetNamespace, Name: "client--orders-v1"}))
		Expect(candidate.Approval).To(Equal(types.NamespacedName{Namespace: mapping.TargetNamespace, Name: "apisubscription--client--orders-v1"}))
		Expect(candidate.SourceUID).To(Equal(types.UID("legacy-uid")))
		Expect(candidate.SourceResourceVersion).To(Equal("42"))
		Expect(candidate.TargetEnvironment).To(Equal("new"))
		Expect(candidate.BasePath).To(Equal("/orders/v1"))
		Expect(candidate.RequesterApplication).To(Equal("client"))
		Expect(candidate.RequesterTeam).To(Equal("org--team"))
		Expect(candidate.DeciderApplication).To(Equal("provider"))
		Expect(candidate.DeciderTeam).To(Equal("org--provider-team"))
	})

	It("verifies the live owner and parties before treating a lookup as a match", func() {
		candidate, err := legacy.FindAPISubscriptionCandidate(source, mapping)
		Expect(err).NotTo(HaveOccurred())
		application := func(name, namespace, uid string) *ctypes.TypedObjectRef {
			return &ctypes.TypedObjectRef{
				TypeMeta:  metav1.TypeMeta{APIVersion: "application.cp.ei.telekom.de/v1", Kind: "Application"},
				ObjectRef: ctypes.ObjectRef{Name: name, Namespace: namespace, UID: types.UID(uid)},
			}
		}
		controller := true
		approval := &approvalv1.Approval{
			ObjectMeta: metav1.ObjectMeta{
				Name: candidate.Approval.Name, Namespace: candidate.Approval.Namespace, UID: "approval-uid",
				ResourceVersion: "11", Labels: map[string]string{config.EnvironmentLabelKey: "new"},
				OwnerReferences: []metav1.OwnerReference{{
					APIVersion: "api.cp.ei.telekom.de/v1", Kind: "ApiSubscription",
					Name: candidate.Target.Name, UID: "target-uid", Controller: &controller,
				}},
			},
			Spec: approvalv1.ApprovalSpec{
				Action: "subscribe",
				Target: ctypes.TypedObjectRef{
					TypeMeta:  metav1.TypeMeta{APIVersion: "api.cp.ei.telekom.de/v1", Kind: "ApiSubscription"},
					ObjectRef: ctypes.ObjectRef{Name: candidate.Target.Name, Namespace: candidate.Target.Namespace, UID: "target-uid"},
				},
				Requester: approvalv1.Requester{TeamName: candidate.RequesterTeam, ApplicationRef: application("client", mapping.TargetNamespace, "client-uid")},
				Decider:   approvalv1.Decider{TeamName: candidate.DeciderTeam, ApplicationRef: application("provider", "new--org--provider-team", "provider-uid")},
			},
		}
		Expect(approval.Spec.Requester.SetProperties(map[string]any{"basePath": "/orders/v1"})).To(Succeed())
		target := &unstructured.Unstructured{Object: map[string]any{
			"apiVersion": "api.cp.ei.telekom.de/v1", "kind": "ApiSubscription",
			"metadata": map[string]any{
				"name": candidate.Target.Name, "namespace": candidate.Target.Namespace, "uid": "target-uid",
				"resourceVersion": "9", "labels": map[string]any{config.EnvironmentLabelKey: "new"},
			},
			"spec": map[string]any{
				"apiBasePath": "/orders/v1",
				"requestor": map[string]any{"application": map[string]any{
					"name": "client", "namespace": mapping.TargetNamespace, "uid": "client-uid",
				}},
			},
		}}
		Expect(legacy.VerifyAPISubscriptionCandidate(&candidate, approval, target)).To(Succeed())
		for _, change := range []func(*approvalv1.Approval, *unstructured.Unstructured){
			func(a *approvalv1.Approval, _ *unstructured.Unstructured) { a.Spec.Target.UID = "stale" },
			func(a *approvalv1.Approval, _ *unstructured.Unstructured) { a.OwnerReferences[0].UID = "stale" },
			func(a *approvalv1.Approval, _ *unstructured.Unstructured) { a.OwnerReferences = nil },
			func(a *approvalv1.Approval, _ *unstructured.Unstructured) { a.Spec.ApprovalKey = "consumer" },
			func(a *approvalv1.Approval, _ *unstructured.Unstructured) { a.Spec.Requester.TeamName = "other" },
			func(a *approvalv1.Approval, _ *unstructured.Unstructured) { a.Spec.Requester.ApplicationRef = nil },
			func(a *approvalv1.Approval, _ *unstructured.Unstructured) { a.DeletionTimestamp = &metav1.Time{} },
			func(a *approvalv1.Approval, _ *unstructured.Unstructured) {
				a.Spec.Decider.ApplicationRef.Name = "other"
			},
			func(a *approvalv1.Approval, _ *unstructured.Unstructured) {
				Expect(a.Spec.Requester.SetProperties(map[string]any{"basePath": "/other"})).To(Succeed())
			},
			func(_ *approvalv1.Approval, t *unstructured.Unstructured) { t.SetLabels(nil) },
			func(_ *approvalv1.Approval, t *unstructured.Unstructured) { t.SetUID("recreated-target") },
			func(_ *approvalv1.Approval, t *unstructured.Unstructured) {
				Expect(unstructured.SetNestedField(t.Object, "stale", "spec", "requestor", "application", "uid")).To(Succeed())
			},
		} {
			invalidApproval, invalidTarget := approval.DeepCopy(), target.DeepCopy()
			change(invalidApproval, invalidTarget)
			Expect(legacy.VerifyAPISubscriptionCandidate(&candidate, invalidApproval, invalidTarget)).NotTo(Succeed())
		}
		Expect(legacy.VerifyAPISubscriptionCandidate(nil, approval, target)).NotTo(Succeed())
		Expect(legacy.VerifyAPISubscriptionCandidate(&candidate, nil, target)).NotTo(Succeed())
		Expect(legacy.VerifyAPISubscriptionCandidate(&candidate, approval, nil)).NotTo(Succeed())
	})

	It("uses the semantic fields rather than splitting ambiguous name delimiters", func() {
		Expect(unstructured.SetNestedField(source.Object, "/orders--special/v1", "spec", "resourceLabel")).To(Succeed())
		Expect(unstructured.SetNestedField(source.Object, "orders--special-v1--client", "spec", "resource", "name")).To(Succeed())
		candidate, err := legacy.FindAPISubscriptionCandidate(source, mapping)
		Expect(err).NotTo(HaveOccurred())
		Expect(candidate.Target.Name).To(Equal("client--orders--special-v1"))
	})

	It("rejects missing mappings, source identity, or mismatched environments", func() {
		mapping.TargetEnvironment = ""
		_, err := legacy.FindAPISubscriptionCandidate(source, mapping)
		Expect(err).To(HaveOccurred())
		mapping.TargetEnvironment = "new"
		mapping.SourceEnvironment = "other"
		_, err = legacy.FindAPISubscriptionCandidate(source, mapping)
		Expect(err).To(HaveOccurred())
		mapping.SourceEnvironment = "old"
		source.SetUID("")
		_, err = legacy.FindAPISubscriptionCandidate(source, mapping)
		Expect(err).To(HaveOccurred())
		source.SetUID(types.UID("legacy-uid"))
		source.SetResourceVersion("")
		_, err = legacy.FindAPISubscriptionCandidate(source, mapping)
		Expect(err).To(HaveOccurred())
	})

	It("rejects missing or inconsistent source resource details", func() {
		for _, change := range []func(*unstructured.Unstructured){
			func(s *unstructured.Unstructured) {
				s.SetGroupVersionKind(metav1.SchemeGroupVersion.WithKind("Approval"))
			},
			func(s *unstructured.Unstructured) {
				Expect(unstructured.SetNestedField(s.Object, "other--org--team", "spec", "resource", "namespace")).To(Succeed())
			},
			func(s *unstructured.Unstructured) {
				Expect(unstructured.SetNestedField(s.Object, "unexpected", "spec", "resource", "name")).To(Succeed())
			},
			func(s *unstructured.Unstructured) {
				unstructured.RemoveNestedField(s.Object, "spec", "requester", "resourceId")
			},
			func(s *unstructured.Unstructured) {
				Expect(unstructured.SetNestedField(s.Object, int64(1), "spec", "resourceLabel")).To(Succeed())
			},
		} {
			invalid := source.DeepCopy()
			change(invalid)
			_, err := legacy.FindAPISubscriptionCandidate(invalid, mapping)
			Expect(err).To(HaveOccurred())
		}
	})

	It("rejects shortened names instead of guessing their original components", func() {
		Expect(unstructured.SetNestedField(source.Object, "/"+strings.Repeat("x", 250), "spec", "resourceLabel")).To(Succeed())
		_, err := legacy.FindAPISubscriptionCandidate(source, mapping)
		Expect(err).To(MatchError(ContainSubstring("shortened")))
	})
})
