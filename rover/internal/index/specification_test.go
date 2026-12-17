// Copyright 2026 Deutsche Telekom IT GmbH
//
// SPDX-License-Identifier: Apache-2.0

package index_test

import (
	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	"github.com/telekom/controlplane/common/pkg/types"
	roverv1 "github.com/telekom/controlplane/rover/api/v1"
	"github.com/telekom/controlplane/rover/internal/index"
)

var _ = Describe("IndexSpecificationRef", func() {
	changelog := func(namespace string, ref types.TypedObjectRef) *roverv1.ApiChangelog {
		return &roverv1.ApiChangelog{
			ObjectMeta: metav1.ObjectMeta{Name: "doc", Namespace: namespace},
			Spec:       roverv1.ApiChangelogSpec{SpecificationRef: ref},
		}
	}

	It("keys a reference without namespace by the namespace of the document", func() {
		obj := changelog("env--grp--team", types.TypedObjectRef{ObjectRef: types.ObjectRef{Name: "spec"}})
		Expect(index.IndexSpecificationRef(obj)).To(Equal([]string{index.SpecificationKey("env--grp--team", "spec")}))
	})

	It("keys a reference with namespace by that namespace", func() {
		obj := changelog("env--grp--team", types.TypedObjectRef{
			TypeMeta:  metav1.TypeMeta{Kind: "ApiSpecification"},
			ObjectRef: types.ObjectRef{Name: "spec", Namespace: "env--grp--other"},
		})
		Expect(index.IndexSpecificationRef(obj)).To(Equal([]string{index.SpecificationKey("env--grp--other", "spec")}))
		Expect(index.IndexSpecificationRef(obj)).NotTo(ContainElement(index.SpecificationKey("env--grp--team", "spec")))
	})

	It("does not index a roadmap that refers to another specification kind", func() {
		roadmap := &roverv1.Roadmap{
			ObjectMeta: metav1.ObjectMeta{Name: "doc", Namespace: "env--grp--team"},
			Spec: roverv1.RoadmapSpec{SpecificationRef: types.TypedObjectRef{
				TypeMeta:  metav1.TypeMeta{Kind: "EventSpecification"},
				ObjectRef: types.ObjectRef{Name: "spec"},
			}},
		}
		Expect(index.IndexSpecificationRef(roadmap)).To(BeEmpty())
	})

	It("does not index a reference without name", func() {
		Expect(index.IndexSpecificationRef(changelog("env--grp--team", types.TypedObjectRef{}))).To(BeEmpty())
	})
})
