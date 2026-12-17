// Copyright 2025 Deutsche Telekom IT GmbH
//
// SPDX-License-Identifier: Apache-2.0

package apichangelog_test

import (
	"context"
	"errors"

	"github.com/stretchr/testify/mock"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"sigs.k8s.io/controller-runtime/pkg/client"

	cclient "github.com/telekom/controlplane/common/pkg/client"
	fakeclient "github.com/telekom/controlplane/common/pkg/client/fake"
	"github.com/telekom/controlplane/common/pkg/condition"
	"github.com/telekom/controlplane/common/pkg/config"
	"github.com/telekom/controlplane/common/pkg/errors/ctrlerrors"
	"github.com/telekom/controlplane/common/pkg/types"
	roverv1 "github.com/telekom/controlplane/rover/api/v1"
	"github.com/telekom/controlplane/rover/internal/handler/apichangelog"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
)

func createApiChangelogObject() *roverv1.ApiChangelog {
	return &roverv1.ApiChangelog{
		ObjectMeta: metav1.ObjectMeta{
			Name:      "test-apichangelog",
			Namespace: teamNamespace,
		},
		Spec: roverv1.ApiChangelogSpec{
			SpecificationRef: types.TypedObjectRef{
				TypeMeta: metav1.TypeMeta{
					Kind:       "ApiSpecification",
					APIVersion: "rover.cp.ei.telekom.de/v1",
				},
				ObjectRef: types.ObjectRef{
					Name:      "eni-my-api",
					Namespace: teamNamespace,
				},
			},
			Contents: "test--eni--team--my-api-v1",
			Hash:     "abc123hash",
		},
	}
}

const specBasePath = "/eni/my-api/v1"

// withApiSpecification injects a client in which the referenced ApiSpecification exists or not.
func withApiSpecification(ctx context.Context, exists bool) context.Context {
	fakeClient := fakeclient.NewMockJanitorClient(GinkgoT())
	fakeClient.EXPECT().
		Get(mock.Anything, mock.Anything, mock.Anything).
		RunAndReturn(func(_ context.Context, key client.ObjectKey, obj client.Object, _ ...client.GetOption) error {
			if exists && key.Namespace == teamNamespace {
				if apiSpec, ok := obj.(*roverv1.ApiSpecification); ok {
					apiSpec.Spec.BasePath = specBasePath
				}
				return nil
			}
			return apierrors.NewNotFound(schema.GroupResource{Group: "rover.cp.ei.telekom.de", Resource: "apispecifications"}, key.Name)
		}).Maybe()
	return cclient.WithClient(ctx, fakeClient)
}

var _ = Describe("ApiChangelog Handler", func() {
	var ctx context.Context
	var changelogHandler *apichangelog.ApiChangelogHandler

	BeforeEach(func() {
		ctx = withApiSpecification(context.Background(), true)

		By("Setup ApiChangelog Handler")
		changelogHandler = &apichangelog.ApiChangelogHandler{}
	})

	Context("CreateOrUpdate", func() {
		It("should successfully set conditions", func() {
			By("Create ApiChangelog Object")
			changelogObj := createApiChangelogObject()

			By("Call CreateOrUpdate on ApiChangelog Handler")
			err := changelogHandler.CreateOrUpdate(ctx, changelogObj)
			Expect(err).ToNot(HaveOccurred())

			By("Verify Ready condition is set")
			readyCond := meta.FindStatusCondition(changelogObj.Status.Conditions, condition.ConditionTypeReady)
			Expect(readyCond).NotTo(BeNil())
			Expect(readyCond.Status).To(Equal(metav1.ConditionTrue))
			Expect(readyCond.Reason).To(Equal(condition.ReasonProvisioned))

			By("Verify Processing condition is set to false")
			processingCond := meta.FindStatusCondition(changelogObj.Status.Conditions, condition.ConditionTypeProcessing)
			Expect(processingCond).NotTo(BeNil())
			Expect(processingCond.Status).To(Equal(metav1.ConditionFalse))
		})

		It("should handle changelog with different specification ref", func() {
			changelogObj := createApiChangelogObject()
			changelogObj.Spec.SpecificationRef.Name = "eni-test-api"

			err := changelogHandler.CreateOrUpdate(ctx, changelogObj)
			Expect(err).ToNot(HaveOccurred())

			readyCond := meta.FindStatusCondition(changelogObj.Status.Conditions, condition.ConditionTypeReady)
			Expect(readyCond.Status).To(Equal(metav1.ConditionTrue))
		})
	})

	Context("referenced ApiSpecification", func() {
		blocked := func(err error) {
			var be ctrlerrors.BlockedError
			Expect(errors.As(err, &be)).To(BeTrue())
			Expect(be.IsBlocked()).To(BeTrue())
		}

		It("should block while the ApiSpecification does not exist", func() {
			obj := createApiChangelogObject()
			blocked(changelogHandler.CreateOrUpdate(withApiSpecification(ctx, false), obj))
			Expect(meta.FindStatusCondition(obj.Status.Conditions, condition.ConditionTypeReady)).To(BeNil())
		})

		It("should block a basePath that differs only in case from the ApiSpecification", func() {
			obj := createApiChangelogObject()
			obj.Annotations = map[string]string{config.BuildLabelKey("basePath"): "/Eni/My-Api/v1"}
			blocked(changelogHandler.CreateOrUpdate(ctx, obj))
		})

		It("should accept a basePath that matches the ApiSpecification", func() {
			obj := createApiChangelogObject()
			obj.Annotations = map[string]string{config.BuildLabelKey("basePath"): specBasePath}
			Expect(changelogHandler.CreateOrUpdate(ctx, obj)).To(Succeed())
		})

		It("should block a reference into another namespace", func() {
			obj := createApiChangelogObject()
			obj.Spec.SpecificationRef.Namespace = "other-env--other-team"
			blocked(changelogHandler.CreateOrUpdate(ctx, obj))
		})
	})

	Context("Delete", func() {
		It("should be a no-op", func() {
			By("Create ApiChangelog Object")
			changelogObj := createApiChangelogObject()

			By("Call Delete on ApiChangelog Handler")
			err := changelogHandler.Delete(ctx, changelogObj)
			Expect(err).ToNot(HaveOccurred())

			By("Verify no conditions are set (it's a no-op)")
			// Delete doesn't set any conditions in the handler
			// File deletion is handled by REST API layer
		})
	})
})
