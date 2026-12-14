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
	"github.com/telekom/controlplane/rover/internal/index"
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

// DescribesApiSpecification reports whether ref points to the ApiSpecification with the given
// name in the given namespace. A reference without namespace points into the namespace of the
// document that holds it, which must be the same one.
func DescribesApiSpecification(ref types.TypedObjectRef, namespace, name string) bool {
	if ref.Kind != "" && ref.Kind != index.SpecificationKind {
		return false
	}
	if ref.Namespace == "" {
		ref.Namespace = namespace
	}
	return ref.ObjectRef.Equals(&types.ObjectRef{Name: name, Namespace: namespace})
}

// RequireApiSpecification blocks a changelog or roadmap whose ApiSpecification does not exist,
// because such a document is not linked to any Api. It also blocks a document whose base path differs from the one
// of its ApiSpecification: names are normalized, so base paths that differ only in case point to the same
// specification, and the document most likely was written for another path. An empty basePath is not checked.
// References to other specification kinds are not checked.
func RequireApiSpecification(ctx context.Context, ref types.TypedObjectRef, namespace, basePath string) error {
	if ref.Kind != "" && ref.Kind != index.SpecificationKind {
		return nil
	}
	if !DescribesApiSpecification(ref, namespace, ref.Name) {
		return ctrlerrors.BlockedErrorf("specificationRef must point to an ApiSpecification in namespace %q", namespace)
	}

	c := client.ClientFromContextOrDie(ctx)
	apiSpec := &roverv1.ApiSpecification{}
	err := c.Get(ctx, crclient.ObjectKey{Namespace: namespace, Name: ref.Name}, apiSpec)
	if apierrors.IsNotFound(err) {
		return ctrlerrors.BlockedErrorf("ApiSpecification %q does not exist, so this document is not linked to an API", ref.Name)
	}
	if err != nil {
		return errors.Wrap(err, "failed to get ApiSpecification")
	}
	if basePath != "" && basePath != apiSpec.Spec.BasePath {
		return ctrlerrors.BlockedErrorf("basePath %q does not match basePath %q of ApiSpecification %q", basePath, apiSpec.Spec.BasePath, ref.Name)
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
func findDocuments(ctx context.Context, apiSpec *roverv1.ApiSpecification) (documents, error) {
	c := client.ClientFromContextOrDie(ctx)
	// Namespace isolation is intended: every environment owns its own namespace.
	opts := []crclient.ListOption{
		crclient.InNamespace(apiSpec.Namespace),
		crclient.MatchingFields{index.FieldSpecificationRef: index.SpecificationKey(apiSpec.Namespace, apiSpec.Name)},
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
