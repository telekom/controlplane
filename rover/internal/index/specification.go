// Copyright 2026 Deutsche Telekom IT GmbH
//
// SPDX-License-Identifier: Apache-2.0

package index

import (
	"sigs.k8s.io/controller-runtime/pkg/client"

	"github.com/telekom/controlplane/common/pkg/types"
	roverv1 "github.com/telekom/controlplane/rover/api/v1"
)

// FieldSpecificationRef indexes ApiChangelogs and Roadmaps by the ApiSpecification they
// describe. The value is built by SpecificationKey.
const FieldSpecificationRef = "spec.specificationRef"

// SpecificationKind is the kind of the specification a changelog or roadmap must refer to
// in order to be linked to an Api.
const SpecificationKind = "ApiSpecification"

// SpecificationKey is the index value of the ApiSpecification with the given namespace and name.
func SpecificationKey(namespace, name string) string {
	return types.ObjectRef{Name: name, Namespace: namespace}.String()
}

// IndexSpecificationRef extracts the value of FieldSpecificationRef from an ApiChangelog or Roadmap.
// A reference without namespace points into the namespace of the document that holds it.
func IndexSpecificationRef(obj client.Object) []string {
	var ref types.TypedObjectRef
	switch doc := obj.(type) {
	case *roverv1.ApiChangelog:
		ref = doc.Spec.SpecificationRef
	case *roverv1.Roadmap:
		ref = doc.Spec.SpecificationRef
	default:
		return nil
	}
	if ref.Name == "" || (ref.Kind != "" && ref.Kind != SpecificationKind) {
		return nil
	}
	namespace := ref.Namespace
	if namespace == "" {
		namespace = obj.GetNamespace()
	}
	return []string{SpecificationKey(namespace, ref.Name)}
}
