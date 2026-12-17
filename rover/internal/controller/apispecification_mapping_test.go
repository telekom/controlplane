// Copyright 2026 Deutsche Telekom IT GmbH
//
// SPDX-License-Identifier: Apache-2.0

package controller

import (
	"context"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/reconcile"

	"github.com/telekom/controlplane/common/pkg/types"
	roverv1 "github.com/telekom/controlplane/rover/api/v1"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
)

var _ = Describe("MapDocumentToApiSpecification", func() {
	ref := func(kind, name string) types.TypedObjectRef {
		return types.TypedObjectRef{TypeMeta: metav1.TypeMeta{Kind: kind}, ObjectRef: types.ObjectRef{Name: name}}
	}
	expected := []reconcile.Request{{NamespacedName: client.ObjectKey{Name: "eni-test-v1", Namespace: "env--team"}}}

	It("maps an ApiChangelog to the ApiSpecification it describes", func() {
		changelog := &roverv1.ApiChangelog{
			ObjectMeta: metav1.ObjectMeta{Name: "eni-test", Namespace: "env--team"},
			Spec:       roverv1.ApiChangelogSpec{SpecificationRef: ref("ApiSpecification", "eni-test-v1")},
		}
		Expect(MapDocumentToApiSpecification(context.Background(), changelog)).To(Equal(expected))
	})

	It("maps a Roadmap of an ApiSpecification", func() {
		roadmap := &roverv1.Roadmap{
			ObjectMeta: metav1.ObjectMeta{Name: "eni-test", Namespace: "env--team"},
			Spec:       roverv1.RoadmapSpec{SpecificationRef: ref("ApiSpecification", "eni-test-v1")},
		}
		Expect(MapDocumentToApiSpecification(context.Background(), roadmap)).To(Equal(expected))
	})

	It("ignores a document that references a specification in another namespace", func() {
		foreign := ref("ApiSpecification", "eni-test-v1")
		foreign.Namespace = "env--other"
		changelog := &roverv1.ApiChangelog{
			ObjectMeta: metav1.ObjectMeta{Name: "eni-test", Namespace: "env--team"},
			Spec:       roverv1.ApiChangelogSpec{SpecificationRef: foreign},
		}
		Expect(MapDocumentToApiSpecification(context.Background(), changelog)).To(BeEmpty())
	})

	It("ignores a Roadmap of another specification kind", func() {
		roadmap := &roverv1.Roadmap{
			ObjectMeta: metav1.ObjectMeta{Name: "events", Namespace: "env--team"},
			Spec:       roverv1.RoadmapSpec{SpecificationRef: ref("EventSpecification", "events-v1")},
		}
		Expect(MapDocumentToApiSpecification(context.Background(), roadmap)).To(BeEmpty())
	})
})
