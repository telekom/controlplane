// Copyright 2026 Deutsche Telekom IT GmbH
//
// SPDX-License-Identifier: Apache-2.0

package apispecification_test

import (
	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	"github.com/telekom/controlplane/common/pkg/types"
	apispec "github.com/telekom/controlplane/rover/internal/handler/apispecification"
)

var _ = Describe("DescribesApiSpecification", func() {
	const namespace = "env--grp--team"

	ref := func(kind, ns, name string) types.TypedObjectRef {
		return types.TypedObjectRef{
			TypeMeta:  metav1.TypeMeta{Kind: kind},
			ObjectRef: types.ObjectRef{Name: name, Namespace: ns},
		}
	}

	DescribeTable("matches the specification of the document's namespace",
		func(r types.TypedObjectRef, expected bool) {
			Expect(apispec.DescribesApiSpecification(r, namespace, "spec")).To(Equal(expected))
		},
		Entry("name only", ref("", "", "spec"), true),
		Entry("kind and name", ref("ApiSpecification", "", "spec"), true),
		Entry("explicit own namespace", ref("ApiSpecification", namespace, "spec"), true),
		Entry("other namespace", ref("ApiSpecification", "env--grp--other", "spec"), false),
		Entry("other name", ref("ApiSpecification", "", "other"), false),
		Entry("other kind", ref("EventSpecification", "", "spec"), false),
	)
})
