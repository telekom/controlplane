// Copyright 2026 Deutsche Telekom IT GmbH
//
// SPDX-License-Identifier: Apache-2.0

package api_test

import (
	"context"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	apiv1 "github.com/telekom/controlplane/api/api/v1"
	"github.com/telekom/controlplane/common/pkg/types"
	"github.com/telekom/controlplane/projector/internal/domain/api"
)

var _ = Describe("Api Translator documents", func() {
	translator := &api.Translator{}

	newApi := func(spec apiv1.ApiSpec) *apiv1.Api {
		return &apiv1.Api{
			ObjectMeta: metav1.ObjectMeta{Name: "api-weather-v1", Namespace: "prod--platform--narvi"},
			Spec:       spec,
		}
	}

	It("takes the changelog and roadmap file IDs", func() {
		data, err := translator.Translate(context.Background(), newApi(apiv1.ApiSpec{
			Changelog: &apiv1.DocumentRef{
				Ref: &types.TypedObjectRef{
					TypeMeta:  metav1.TypeMeta{Kind: "ApiChangelog"},
					ObjectRef: types.ObjectRef{Name: "weather", Namespace: "prod--platform--narvi"},
				},
				LastKnownGeneration: 3,
				FileRef:             "changelog-file",
			},
			Roadmap: &apiv1.DocumentRef{FileRef: "roadmap-file", LastKnownGeneration: 5},
		}))
		Expect(err).NotTo(HaveOccurred())
		Expect(data.Changelog).To(Equal("changelog-file"))
		Expect(data.Roadmap).To(Equal("roadmap-file"))
	})

	It("yields empty documents when the Api has none", func() {
		data, err := translator.Translate(context.Background(), newApi(apiv1.ApiSpec{}))
		Expect(err).NotTo(HaveOccurred())
		Expect(data.Changelog).To(BeEmpty())
		Expect(data.Roadmap).To(BeEmpty())
	})
})
