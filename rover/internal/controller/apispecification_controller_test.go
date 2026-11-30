// Copyright 2025 Deutsche Telekom IT GmbH
//
// SPDX-License-Identifier: Apache-2.0

package controller

import (
	"context"
	"time"

	"k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"sigs.k8s.io/controller-runtime/pkg/client"

	apiapi "github.com/telekom/controlplane/api/api/v1"
	"github.com/telekom/controlplane/common/pkg/config"
	"github.com/telekom/controlplane/common/pkg/types"
	roverv1 "github.com/telekom/controlplane/rover/api/v1"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
)

var _ = Describe("ApiSpecification Controller", func() {
	Context("When reconciling a resource", func() {
		const resourceName = "test-api"

		ctx := context.Background()

		typeNamespacedName := client.ObjectKey{
			Name:      resourceName,
			Namespace: testNamespace,
		}
		obj := &roverv1.ApiSpecification{}

		BeforeEach(func() {
			By("creating the custom resource for the Kind ApiSpecification")
			err := k8sClient.Get(ctx, typeNamespacedName, obj)
			if err != nil && errors.IsNotFound(err) {
				obj = &roverv1.ApiSpecification{
					ObjectMeta: metav1.ObjectMeta{
						Name:      resourceName,
						Namespace: testNamespace,
						Labels: map[string]string{
							config.EnvironmentLabelKey: testEnvironment,
						},
					},
					Spec: roverv1.ApiSpecificationSpec{
						Specification: "some-random-id",
						Category:      "other",
						BasePath:      "/eni/api/v1",
						Hash:          "someHash",
						Oauth2Scopes:  []string{"read", "write"},
						XVendor:       true,
						Version:       "1.0.0",
					},
				}
				Expect(k8sClient.Create(ctx, obj)).To(Succeed())
			}
		})

		AfterEach(func() {
			resource := &roverv1.ApiSpecification{}
			err := k8sClient.Get(ctx, typeNamespacedName, resource)
			Expect(err).NotTo(HaveOccurred())

			By("Cleanup the specific resource instance ApiSpecification")
			Expect(k8sClient.Delete(ctx, resource)).To(Succeed())
		})

		It("should successfully reconcile the resource", func() {
			Eventually(func(g Gomega) {
				err := k8sClient.Get(ctx, client.ObjectKey{
					Name:      resourceName,
					Namespace: testNamespace,
				}, obj)

				g.Expect(err).NotTo(HaveOccurred())

				api := &apiapi.Api{}
				err = k8sClient.Get(ctx, client.ObjectKey{
					Name:      "eni-api-v1",
					Namespace: testNamespace,
				}, api)

				g.Expect(err).NotTo(HaveOccurred())
				g.Expect(api.Spec.Version).To(Equal("1.0.0"))
				g.Expect(api.Spec.XVendor).To(BeTrue())
				g.Expect(api.Spec.Category).To(Equal("other"))
				g.Expect(api.Spec.Oauth2Scopes).To(ConsistOf("read", "write"))
			}, timeout, interval).Should(Succeed())
		})
	})
})

var _ = Describe("ApiSpecification Controller document links", func() {
	const documentTimeout = 10 * time.Second

	ctx := context.Background()

	newSpec := func(name, basePath string) *roverv1.ApiSpecification {
		return &roverv1.ApiSpecification{
			ObjectMeta: metav1.ObjectMeta{
				Name:      name,
				Namespace: testNamespace,
				Labels:    map[string]string{config.EnvironmentLabelKey: testEnvironment},
			},
			Spec: roverv1.ApiSpecificationSpec{
				Specification: "some-random-id",
				Category:      "other",
				BasePath:      basePath,
				Hash:          "someHash",
				Version:       "1.0.0",
			},
		}
	}
	specRef := func(name string) types.TypedObjectRef {
		return types.TypedObjectRef{
			TypeMeta:  metav1.TypeMeta{Kind: "ApiSpecification", APIVersion: "rover.cp.ei.telekom.de/v1"},
			ObjectRef: types.ObjectRef{Name: name},
		}
	}
	newChangelog := func(name, specName, contents string) *roverv1.ApiChangelog {
		return &roverv1.ApiChangelog{
			ObjectMeta: metav1.ObjectMeta{
				Name:      name,
				Namespace: testNamespace,
				Labels:    map[string]string{config.EnvironmentLabelKey: testEnvironment},
			},
			Spec: roverv1.ApiChangelogSpec{SpecificationRef: specRef(specName), Contents: contents, Hash: "hash-1"},
		}
	}
	newRoadmap := func(name, specName, contents string) *roverv1.Roadmap {
		return &roverv1.Roadmap{
			ObjectMeta: metav1.ObjectMeta{
				Name:      name,
				Namespace: testNamespace,
				Labels:    map[string]string{config.EnvironmentLabelKey: testEnvironment},
			},
			Spec: roverv1.RoadmapSpec{SpecificationRef: specRef(specName), Contents: contents, Hash: "hash-1"},
		}
	}
	getApi := func(g Gomega, name string) *apiapi.Api {
		api := &apiapi.Api{}
		g.Expect(k8sClient.Get(ctx, client.ObjectKey{Name: name, Namespace: testNamespace}, api)).To(Succeed())
		return api
	}

	It("links, updates, retargets and unlinks a changelog and a roadmap", func() {
		specA := newSpec("doc-spec-a", "/doctest/a/v1")
		specB := newSpec("doc-spec-b", "/doctest/b/v1")
		Expect(k8sClient.Create(ctx, specA)).To(Succeed())
		Expect(k8sClient.Create(ctx, specB)).To(Succeed())
		DeferCleanup(func() {
			Expect(client.IgnoreNotFound(k8sClient.Delete(ctx, specA))).To(Succeed())
			Expect(client.IgnoreNotFound(k8sClient.Delete(ctx, specB))).To(Succeed())
		})

		Eventually(func(g Gomega) {
			g.Expect(getApi(g, "doctest-a-v1").Spec.Changelog).To(BeEmpty())
			g.Expect(getApi(g, "doctest-b-v1").Spec.Changelog).To(BeEmpty())
		}, documentTimeout, interval).Should(Succeed())

		By("creating a changelog and a roadmap for spec A")
		changelog := newChangelog("doc-changelog", "doc-spec-a", "doc-changelog-file")
		roadmap := newRoadmap("doc-roadmap", "doc-spec-a", "doc-roadmap-file")
		Expect(k8sClient.Create(ctx, changelog)).To(Succeed())
		Expect(k8sClient.Create(ctx, roadmap)).To(Succeed())
		var changelogGeneration, roadmapGeneration int64
		Eventually(func(g Gomega) {
			api := getApi(g, "doctest-a-v1")
			g.Expect(api.Spec.Changelog).To(Equal("doc-changelog-file"))
			g.Expect(api.Spec.Roadmap).To(Equal("doc-roadmap-file"))
			g.Expect(api.Spec.ChangelogGeneration).To(Equal(changelog.Generation))
			g.Expect(api.Spec.RoadmapGeneration).To(Equal(roadmap.Generation))
			changelogGeneration, roadmapGeneration = api.Spec.ChangelogGeneration, api.Spec.RoadmapGeneration
		}, documentTimeout, interval).Should(Succeed())

		By("editing the changelog under the same file ID")
		Eventually(func(g Gomega) {
			g.Expect(k8sClient.Get(ctx, client.ObjectKeyFromObject(changelog), changelog)).To(Succeed())
			changelog.Spec.Hash = "hash-2"
			g.Expect(k8sClient.Update(ctx, changelog)).To(Succeed())
		}, documentTimeout, interval).Should(Succeed())
		Eventually(func(g Gomega) {
			api := getApi(g, "doctest-a-v1")
			g.Expect(api.Spec.Changelog).To(Equal("doc-changelog-file"))
			g.Expect(api.Spec.ChangelogGeneration).To(BeNumerically(">", changelogGeneration))
			g.Expect(api.Spec.RoadmapGeneration).To(Equal(roadmapGeneration))
		}, documentTimeout, interval).Should(Succeed())

		By("retargeting the changelog to spec B")
		Eventually(func(g Gomega) {
			g.Expect(k8sClient.Get(ctx, client.ObjectKeyFromObject(changelog), changelog)).To(Succeed())
			changelog.Spec.SpecificationRef = specRef("doc-spec-b")
			g.Expect(k8sClient.Update(ctx, changelog)).To(Succeed())
		}, documentTimeout, interval).Should(Succeed())
		Eventually(func(g Gomega) {
			a := getApi(g, "doctest-a-v1")
			g.Expect(a.Spec.Changelog).To(BeEmpty())
			g.Expect(a.Spec.ChangelogGeneration).To(BeZero())
			g.Expect(a.Spec.Roadmap).To(Equal("doc-roadmap-file"))
			g.Expect(getApi(g, "doctest-b-v1").Spec.Changelog).To(Equal("doc-changelog-file"))
		}, documentTimeout, interval).Should(Succeed())

		By("deleting the changelog and the roadmap")
		Expect(k8sClient.Delete(ctx, changelog)).To(Succeed())
		Expect(k8sClient.Delete(ctx, roadmap)).To(Succeed())
		Eventually(func(g Gomega) {
			a := getApi(g, "doctest-a-v1")
			g.Expect(a.Spec.Roadmap).To(BeEmpty())
			g.Expect(a.Spec.RoadmapGeneration).To(BeZero())
			b := getApi(g, "doctest-b-v1")
			g.Expect(b.Spec.Changelog).To(BeEmpty())
			g.Expect(b.Spec.ChangelogGeneration).To(BeZero())
		}, documentTimeout, interval).Should(Succeed())
	})

	It("does not link a document that references a specification in another namespace", func() {
		spec := newSpec("doc-spec-c", "/doctest/c/v1")
		Expect(k8sClient.Create(ctx, spec)).To(Succeed())
		DeferCleanup(func() { Expect(client.IgnoreNotFound(k8sClient.Delete(ctx, spec))).To(Succeed()) })

		foreign := newChangelog("doc-foreign", "doc-spec-c", "foreign-file")
		foreign.Spec.SpecificationRef.Namespace = "env--other"
		Expect(k8sClient.Create(ctx, foreign)).To(Succeed())
		DeferCleanup(func() { Expect(client.IgnoreNotFound(k8sClient.Delete(ctx, foreign))).To(Succeed()) })

		Eventually(func(g Gomega) {
			g.Expect(getApi(g, "doctest-c-v1").Spec.Version).To(Equal("1.0.0"))
		}, documentTimeout, interval).Should(Succeed())
		Consistently(func(g Gomega) {
			g.Expect(getApi(g, "doctest-c-v1").Spec.Changelog).To(BeEmpty())
		}, 2*time.Second, interval).Should(Succeed())
	})
})
