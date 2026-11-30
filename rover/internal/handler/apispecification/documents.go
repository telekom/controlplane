// Copyright 2026 Deutsche Telekom IT GmbH
//
// SPDX-License-Identifier: Apache-2.0

package apispecification

import (
	"cmp"
	"context"
	"slices"

	"github.com/pkg/errors"
	crclient "sigs.k8s.io/controller-runtime/pkg/client"

	"github.com/telekom/controlplane/common/pkg/client"
	"github.com/telekom/controlplane/common/pkg/types"
	roverv1 "github.com/telekom/controlplane/rover/api/v1"
)

// SpecificationKind is the kind of the specification a changelog or roadmap must refer to
// in order to be linked to an Api.
const SpecificationKind = "ApiSpecification"

// DescribesApiSpecification reports whether ref points to the ApiSpecification with the given
// name in the given namespace. A reference without namespace points into the namespace of the
// document that holds it, which must be the same one.
func DescribesApiSpecification(ref types.TypedObjectRef, namespace, name string) bool {
	if ref.Namespace != "" && ref.Namespace != namespace {
		return false
	}
	return (ref.Kind == "" || ref.Kind == SpecificationKind) && ref.Name == name
}

// document identifies the file of a changelog or roadmap and the generation of the object it came from.
type document struct {
	FileID     string
	Generation int64
}

// findDocuments returns the changelog and the roadmap that describe the given ApiSpecification,
// or an empty document if there is none. Objects that are being deleted are ignored, so removing
// a changelog or roadmap clears the link on the Api.
func findDocuments(ctx context.Context, c client.JanitorClient, apiSpec *roverv1.ApiSpecification) (changelog, roadmap document, err error) {
	// Namespace isolation is intended: every environment owns its own namespace.
	changelogs := &roverv1.ApiChangelogList{}
	if err = c.List(ctx, changelogs, crclient.InNamespace(apiSpec.Namespace)); err != nil {
		return document{}, document{}, errors.Wrap(err, "failed to list ApiChangelogs")
	}
	roadmaps := &roverv1.RoadmapList{}
	if err = c.List(ctx, roadmaps, crclient.InNamespace(apiSpec.Namespace)); err != nil {
		return document{}, document{}, errors.Wrap(err, "failed to list Roadmaps")
	}

	// Sorted so the choice is stable if several objects ever refer to the same specification.
	slices.SortFunc(changelogs.Items, func(a, b roverv1.ApiChangelog) int { return cmp.Compare(a.Name, b.Name) })
	slices.SortFunc(roadmaps.Items, func(a, b roverv1.Roadmap) int { return cmp.Compare(a.Name, b.Name) })

	for i := range changelogs.Items {
		item := &changelogs.Items[i]
		if item.DeletionTimestamp.IsZero() && DescribesApiSpecification(item.Spec.SpecificationRef, apiSpec.Namespace, apiSpec.Name) {
			changelog = document{FileID: item.Spec.Contents, Generation: item.Generation}
			break
		}
	}
	for i := range roadmaps.Items {
		item := &roadmaps.Items[i]
		if item.DeletionTimestamp.IsZero() && DescribesApiSpecification(item.Spec.SpecificationRef, apiSpec.Namespace, apiSpec.Name) {
			roadmap = document{FileID: item.Spec.Contents, Generation: item.Generation}
			break
		}
	}
	return changelog, roadmap, nil
}
