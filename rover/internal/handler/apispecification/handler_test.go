// Copyright 2025 Deutsche Telekom IT GmbH
//
// SPDX-License-Identifier: Apache-2.0

package apispecification_test

import (
	"context"

	"github.com/stretchr/testify/mock"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/client-go/tools/record"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/controller/controllerutil"

	apiapi "github.com/telekom/controlplane/api/api/v1"
	cclient "github.com/telekom/controlplane/common/pkg/client"
	fakeclient "github.com/telekom/controlplane/common/pkg/client/fake"
	"github.com/telekom/controlplane/common/pkg/condition"
	"github.com/telekom/controlplane/common/pkg/types"
	"github.com/telekom/controlplane/common/pkg/util/contextutil"
	roverv1 "github.com/telekom/controlplane/rover/api/v1"
	handler "github.com/telekom/controlplane/rover/internal/handler/apispecification"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
)

func newApiSpec(category string) *roverv1.ApiSpecification {
	return &roverv1.ApiSpecification{
		ObjectMeta: metav1.ObjectMeta{
			Name:      "test-spec",
			Namespace: "test-env--test-team",
			UID:       "test-uid-1234",
			Labels: map[string]string{
				"controlplane.2/environment": "test-env",
			},
		},
		Spec: roverv1.ApiSpecificationSpec{
			Specification: "file-id-123",
			Category:      category,
			BasePath:      "/eni/test/v1",
			Hash:          "hash1",
			Version:       "1.0.0",
		},
	}
}

func hasCondition(apiSpec *roverv1.ApiSpecification, condType string) bool {
	for _, c := range apiSpec.GetConditions() {
		if c.Type == condType {
			return true
		}
	}
	return false
}

func conditionMessage(apiSpec *roverv1.ApiSpecification, condType string) string {
	for _, c := range apiSpec.GetConditions() {
		if c.Type == condType {
			return c.Message
		}
	}
	return ""
}

// setupMockClient creates a mock JanitorClient injected into context.
// The mock expects CreateOrUpdate and returns success.
func setupMockClient(ctx context.Context) context.Context {
	return setupMockClientWith(ctx, nil, nil, nil)
}

// setupMockClientWith additionally serves the given changelogs and roadmaps from List
// and captures the Api passed to CreateOrUpdate.
func setupMockClientWith(ctx context.Context, changelogs []roverv1.ApiChangelog, roadmaps []roverv1.Roadmap, captured **apiapi.Api) context.Context {
	fakeClient := fakeclient.NewMockJanitorClient(GinkgoT())
	testScheme := runtime.NewScheme()
	_ = roverv1.AddToScheme(testScheme)
	_ = apiapi.AddToScheme(testScheme)

	fakeClient.EXPECT().Scheme().Return(testScheme).Maybe()
	fakeClient.EXPECT().
		CreateOrUpdate(mock.Anything, mock.Anything, mock.Anything).
		RunAndReturn(func(_ context.Context, obj client.Object, fn controllerutil.MutateFn) (controllerutil.OperationResult, error) {
			_ = fn()
			if captured != nil {
				*captured = obj.(*apiapi.Api)
			}
			return controllerutil.OperationResultCreated, nil
		}).Maybe()
	fakeClient.EXPECT().
		List(mock.Anything, mock.Anything, mock.Anything, mock.Anything).
		RunAndReturn(func(_ context.Context, list client.ObjectList, _ ...client.ListOption) error {
			switch l := list.(type) {
			case *roverv1.ApiChangelogList:
				l.Items = changelogs
			case *roverv1.RoadmapList:
				l.Items = roadmaps
			}
			return nil
		}).Maybe()
	fakeClient.EXPECT().AnyChanged().Return(true).Maybe()

	return cclient.WithClient(ctx, fakeClient)
}

var _ = Describe("ApiSpecification Handler", func() {
	var ctx context.Context

	BeforeEach(func() {
		ctx = context.Background()
	})

	Context("CreateOrUpdate", func() {
		It("should create Api resource successfully", func() {
			mockCtx := setupMockClient(ctx)
			h := &handler.ApiSpecificationHandler{}
			apiSpec := newApiSpec("other")

			err := h.CreateOrUpdate(mockCtx, apiSpec)
			Expect(err).ToNot(HaveOccurred())
			Expect(hasCondition(apiSpec, condition.ConditionTypeProcessing)).To(BeTrue())
			Expect(conditionMessage(apiSpec, condition.ConditionTypeProcessing)).To(ContainSubstring("API updated"))
		})

		It("should create Api resource regardless of failing lint result", func() {
			mockCtx := setupMockClient(ctx)
			h := &handler.ApiSpecificationHandler{}
			apiSpec := newApiSpec("warn-cat")
			apiSpec.Spec.Lint = &roverv1.LintResult{Passed: false, Message: "found 2 warnings"}

			err := h.CreateOrUpdate(mockCtx, apiSpec)
			Expect(err).ToNot(HaveOccurred())
			Expect(hasCondition(apiSpec, condition.ConditionTypeProcessing)).To(BeTrue())
			Expect(conditionMessage(apiSpec, condition.ConditionTypeProcessing)).To(ContainSubstring("API updated"))
		})

		It("should create Api resource when linting passed", func() {
			mockCtx := setupMockClient(ctx)
			h := &handler.ApiSpecificationHandler{}
			apiSpec := newApiSpec("other")
			apiSpec.Spec.Lint = &roverv1.LintResult{Passed: true, Message: "no errors"}

			err := h.CreateOrUpdate(mockCtx, apiSpec)
			Expect(err).ToNot(HaveOccurred())
			Expect(hasCondition(apiSpec, condition.ConditionTypeProcessing)).To(BeTrue())
			Expect(conditionMessage(apiSpec, condition.ConditionTypeProcessing)).To(ContainSubstring("API updated"))
		})
	})

	Context("changelog and roadmap file IDs", func() {
		newChangelog := func(name, specName, contents string) roverv1.ApiChangelog {
			return roverv1.ApiChangelog{
				ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: "test-env--test-team", Generation: 3},
				Spec: roverv1.ApiChangelogSpec{
					SpecificationRef: types.TypedObjectRef{TypeMeta: metav1.TypeMeta{Kind: "ApiSpecification"}, ObjectRef: types.ObjectRef{Name: specName}},
					Contents:         contents,
				},
			}
		}
		newRoadmap := func(name, kind, specName, contents string) roverv1.Roadmap {
			return roverv1.Roadmap{
				ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: "test-env--test-team", Generation: 5},
				Spec: roverv1.RoadmapSpec{
					SpecificationRef: types.TypedObjectRef{TypeMeta: metav1.TypeMeta{Kind: kind}, ObjectRef: types.ObjectRef{Name: specName}},
					Contents:         contents,
				},
			}
		}

		It("should carry the file IDs and generations of the documents that describe the specification", func() {
			var api *apiapi.Api
			mockCtx := setupMockClientWith(ctx,
				[]roverv1.ApiChangelog{newChangelog("eni-test", "test-spec", "changelog-file")},
				[]roverv1.Roadmap{newRoadmap("eni-test", "ApiSpecification", "test-spec", "roadmap-file")}, &api)

			Expect((&handler.ApiSpecificationHandler{}).CreateOrUpdate(mockCtx, newApiSpec("other"))).To(Succeed())
			Expect(api.Spec.Changelog.Ref.Kind).To(Equal("ApiChangelog"))
			Expect(api.Spec.Changelog.Ref.Name).To(Equal("eni-test"))
			Expect(api.Spec.Roadmap.Ref.Kind).To(Equal("Roadmap"))
			Expect(api.Spec.Changelog).To(HaveField("FileRef", "changelog-file"))
			Expect(api.Spec.Roadmap).To(HaveField("FileRef", "roadmap-file"))
			Expect(api.Spec.Changelog.LastKnownGeneration).To(Equal(int64(3)))
			Expect(api.Spec.Roadmap.LastKnownGeneration).To(Equal(int64(5)))
		})

		It("should change the Api when a document is updated under the same file ID", func() {
			var before, after *apiapi.Api
			changelog := newChangelog("eni-test", "test-spec", "changelog-file")
			Expect((&handler.ApiSpecificationHandler{}).CreateOrUpdate(
				setupMockClientWith(ctx, []roverv1.ApiChangelog{changelog}, nil, &before), newApiSpec("other"))).To(Succeed())

			changelog.Generation++
			Expect((&handler.ApiSpecificationHandler{}).CreateOrUpdate(
				setupMockClientWith(ctx, []roverv1.ApiChangelog{changelog}, nil, &after), newApiSpec("other"))).To(Succeed())

			Expect(after.Spec.Changelog.FileRef).To(Equal(before.Spec.Changelog.FileRef))
			Expect(after.Spec).NotTo(Equal(before.Spec))
		})

		It("should keep the first document by name and warn about the others", func() {
			recorder := record.NewFakeRecorder(10)
			var api *apiapi.Api
			mockCtx := contextutil.WithRecorder(setupMockClientWith(ctx,
				[]roverv1.ApiChangelog{newChangelog("b-changelog", "test-spec", "b-file"), newChangelog("a-changelog", "test-spec", "a-file")},
				[]roverv1.Roadmap{newRoadmap("b-roadmap", "ApiSpecification", "test-spec", "rb"), newRoadmap("a-roadmap", "ApiSpecification", "test-spec", "ra")}, &api), recorder)

			Expect((&handler.ApiSpecificationHandler{}).CreateOrUpdate(mockCtx, newApiSpec("other"))).To(Succeed())
			Expect(api.Spec.Changelog).To(HaveField("FileRef", "a-file"))
			Expect(api.Spec.Roadmap).To(HaveField("FileRef", "ra"))
			Expect(recorder.Events).To(Receive(And(
				ContainSubstring("DuplicateDocuments"),
				ContainSubstring("ApiChangelog b-changelog"),
				ContainSubstring("Roadmap b-roadmap"),
			)))
		})

		It("should not warn when a single document describes the specification", func() {
			recorder := record.NewFakeRecorder(10)
			var api *apiapi.Api
			mockCtx := contextutil.WithRecorder(setupMockClientWith(ctx,
				[]roverv1.ApiChangelog{newChangelog("eni-test", "test-spec", "file")}, nil, &api), recorder)

			Expect((&handler.ApiSpecificationHandler{}).CreateOrUpdate(mockCtx, newApiSpec("other"))).To(Succeed())
			Expect(recorder.Events).To(BeEmpty())
		})

		It("should ignore documents that reference a specification in another namespace", func() {
			foreign := newChangelog("eni-test", "test-spec", "foreign-file")
			foreign.Spec.SpecificationRef.Namespace = "other-env--other-team"
			own := newChangelog("eni-own", "test-spec", "own-file")
			own.Spec.SpecificationRef.Namespace = "test-env--test-team"
			var api *apiapi.Api
			mockCtx := setupMockClientWith(ctx, []roverv1.ApiChangelog{foreign, own}, nil, &api)

			Expect((&handler.ApiSpecificationHandler{}).CreateOrUpdate(mockCtx, newApiSpec("other"))).To(Succeed())
			Expect(api.Spec.Changelog).To(HaveField("FileRef", "own-file"))
		})

		It("should ignore documents of other specifications, other kinds and deleting documents", func() {
			deleting := newChangelog("deleting", "test-spec", "deleting-file")
			now := metav1.Now()
			deleting.DeletionTimestamp = &now
			var api *apiapi.Api
			mockCtx := setupMockClientWith(ctx,
				[]roverv1.ApiChangelog{newChangelog("other", "other-spec", "other-file"), deleting},
				[]roverv1.Roadmap{newRoadmap("events", "EventSpecification", "test-spec", "event-file")}, &api)

			Expect((&handler.ApiSpecificationHandler{}).CreateOrUpdate(mockCtx, newApiSpec("other"))).To(Succeed())
			Expect(api.Spec.Changelog).To(BeNil())
			Expect(api.Spec.Roadmap).To(BeNil())
			})
	})

	Context("Delete", func() {
		It("should return nil", func() {
			h := &handler.ApiSpecificationHandler{}
			err := h.Delete(ctx, newApiSpec("other"))
			Expect(err).ToNot(HaveOccurred())
		})
	})
})
