// Copyright 2026 Deutsche Telekom IT GmbH
//
// SPDX-License-Identifier: Apache-2.0

package apispecification

import (
	"cmp"
	"context"
	"slices"

	"github.com/pkg/errors"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	crclient "sigs.k8s.io/controller-runtime/pkg/client"

	"github.com/telekom/controlplane/common/pkg/client"
	"github.com/telekom/controlplane/common/pkg/errors/ctrlerrors"
	"github.com/telekom/controlplane/common/pkg/types"
	apiapi "github.com/telekom/controlplane/api/api/v1"
	roverv1 "github.com/telekom/controlplane/rover/api/v1"
)

// documentRef describes the document of a changelog or roadmap object for the Api it belongs to.
func documentRef(kind, namespace, name, fileID string, generation int64) *apiapi.DocumentRef {
	return &apiapi.DocumentRef{
		Ref: &types.TypedObjectRef{
			TypeMeta:  metav1.TypeMeta{Kind: kind, APIVersion: roverv1.GroupVersion.String()},
			ObjectRef: types.ObjectRef{Name: name, Namespace: namespace},
		},
		LastKnownGeneration: generation,
		FileRef:             fileID,
	}
}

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

// SpecificationNameField is the field index of ApiChangelogs and Roadmaps by the name of the
// specification they reference.
const SpecificationNameField = "spec.specificationRef.name"

// SpecificationNameIndexer extracts the value of SpecificationNameField from an ApiChangelog or Roadmap.
func SpecificationNameIndexer(obj crclient.Object) []string {
	var name string
	switch doc := obj.(type) {
	case *roverv1.ApiChangelog:
		name = doc.Spec.SpecificationRef.Name
	case *roverv1.Roadmap:
		name = doc.Spec.SpecificationRef.Name
	}
	if name == "" {
		return nil
	}
	return []string{name}
}

// RequireApiSpecification blocks a changelog or roadmap whose ApiSpecification does not exist,
// because such a document is not linked to any Api. References to other specification kinds are not checked.
func RequireApiSpecification(ctx context.Context, ref types.TypedObjectRef, namespace string) error {
	if ref.Kind != "" && ref.Kind != SpecificationKind {
		return nil
	}
	if !DescribesApiSpecification(ref, namespace, ref.Name) {
		return ctrlerrors.BlockedErrorf("specificationRef must point to an ApiSpecification in namespace %q", namespace)
	}

	c := client.ClientFromContextOrDie(ctx)
	err := c.Get(ctx, crclient.ObjectKey{Namespace: namespace, Name: ref.Name}, &roverv1.ApiSpecification{})
	if apierrors.IsNotFound(err) {
		return ctrlerrors.BlockedErrorf("ApiSpecification %q does not exist, so this document is not linked to an API", ref.Name)
	}
	if err != nil {
		return errors.Wrap(err, "failed to get ApiSpecification")
	}
	return nil
}

// documents holds what describes an ApiSpecification. Ignored names the further objects that
// describe the same specification but lost against the one that was chosen.
type documents struct {
	Changelog *apiapi.DocumentRef
	Roadmap   *apiapi.DocumentRef
	Ignored   []string
}

// findDocuments returns the changelog and the roadmap that describe the given ApiSpecification,
// or nil if there is none. Objects that are being deleted are ignored, so removing
// a changelog or roadmap clears the link on the Api.
func findDocuments(ctx context.Context, c client.JanitorClient, apiSpec *roverv1.ApiSpecification) (documents, error) {
	// Namespace isolation is intended: every environment owns its own namespace.
	opts := []crclient.ListOption{
		crclient.InNamespace(apiSpec.Namespace),
		crclient.MatchingFields{SpecificationNameField: apiSpec.Name},
	}
	changelogs := &roverv1.ApiChangelogList{}
	if err := c.List(ctx, changelogs, opts...); err != nil {
		return documents{}, errors.Wrap(err, "failed to list ApiChangelogs")
	}
	roadmaps := &roverv1.RoadmapList{}
	if err := c.List(ctx, roadmaps, opts...); err != nil {
		return documents{}, errors.Wrap(err, "failed to list Roadmaps")
	}

	// Sorted so the choice is stable if several objects refer to the same specification.
	slices.SortFunc(changelogs.Items, func(a, b roverv1.ApiChangelog) int { return cmp.Compare(a.Name, b.Name) })
	slices.SortFunc(roadmaps.Items, func(a, b roverv1.Roadmap) int { return cmp.Compare(a.Name, b.Name) })

	var result documents
	chosenChangelog, chosenRoadmap := false, false
	for i := range changelogs.Items {
		item := &changelogs.Items[i]
		if !item.DeletionTimestamp.IsZero() || !DescribesApiSpecification(item.Spec.SpecificationRef, apiSpec.Namespace, apiSpec.Name) {
			continue
		}
		if chosenChangelog {
			result.Ignored = append(result.Ignored, "ApiChangelog "+item.Name)
			continue
		}
		result.Changelog = documentRef("ApiChangelog", item.Namespace, item.Name, item.Spec.Contents, item.Generation)
		chosenChangelog = true
	}
	for i := range roadmaps.Items {
		item := &roadmaps.Items[i]
		if !item.DeletionTimestamp.IsZero() || !DescribesApiSpecification(item.Spec.SpecificationRef, apiSpec.Namespace, apiSpec.Name) {
			continue
		}
		if chosenRoadmap {
			result.Ignored = append(result.Ignored, "Roadmap "+item.Name)
			continue
		}
		result.Roadmap = documentRef("Roadmap", item.Namespace, item.Name, item.Spec.Contents, item.Generation)
		chosenRoadmap = true
	}
	return result, nil
}
