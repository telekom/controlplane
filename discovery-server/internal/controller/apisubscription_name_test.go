// Copyright 2026 Deutsche Telekom IT GmbH
//
// SPDX-License-Identifier: Apache-2.0

package controller

import (
	"context"
	"strings"

	"github.com/stretchr/testify/mock"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	apiv1 "github.com/telekom/controlplane/api/api/v1"
	"github.com/telekom/controlplane/common-server/pkg/problems"
	"github.com/telekom/controlplane/common-server/pkg/server/middleware/security"
	csstore "github.com/telekom/controlplane/common-server/pkg/store"
	csmocks "github.com/telekom/controlplane/common-server/test/mocks"
	"github.com/telekom/controlplane/common/pkg/util/labelutil"
	"github.com/telekom/controlplane/discovery-server/internal/api"
	exposuremapper "github.com/telekom/controlplane/discovery-server/internal/mapper/apiexposure"
	"github.com/telekom/controlplane/discovery-server/internal/server"
	sstore "github.com/telekom/controlplane/discovery-server/pkg/store"
	"github.com/telekom/controlplane/discovery-server/test/mocks"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
)

var _ = Describe("API resource names", func() {
	bCtxCtx := security.ToContext(context.Background(), &security.BusinessContext{Environment: "poc"})

	// controllerFor serves a single ApiSubscription from stores that match names and labels.
	controllerFor := func(objName, appName, basePath string) server.ApiSubscriptionController {
		sub := &apiv1.ApiSubscription{ObjectMeta: metav1.ObjectMeta{
			Name:      objName,
			Namespace: "poc--eni--hyperion",
			Labels:    map[string]string{"cp.ei.telekom.de/application": labelutil.NormalizeLabelValue(appName)},
		}}
		sub.Spec.ApiBasePath = basePath

		subs := csmocks.NewMockObjectStore[*apiv1.ApiSubscription](GinkgoT())
		subs.EXPECT().Get(mock.Anything, mock.Anything, mock.Anything).RunAndReturn(
			func(_ context.Context, namespace, name string) (*apiv1.ApiSubscription, error) {
				if namespace == sub.Namespace && name == sub.Name {
					return sub, nil
				}
				return nil, problems.NotFound(name)
			},
		).Maybe()
		subs.EXPECT().List(mock.Anything, mock.Anything).RunAndReturn(
			func(_ context.Context, opts csstore.ListOpts) (*csstore.ListResponse[*apiv1.ApiSubscription], error) {
				res := &csstore.ListResponse[*apiv1.ApiSubscription]{}
				if opts.Prefix == sub.Namespace+"/" && opts.Filters[0].Value == sub.Labels["cp.ei.telekom.de/application"] {
					res.Items = []*apiv1.ApiSubscription{sub}
				}
				return res, nil
			},
		).Maybe()

		return NewApiSubscriptionController(&sstore.Stores{
			APISubscriptionStore:       subs,
			APISubscriptionSecretStore: subs,
			ZoneStore:                  mocks.NewZoneStoreMock(GinkgoT()),
			ApplicationStore:           mocks.NewApplicationStoreMock(GinkgoT()),
			ApprovalStore:              mocks.NewApprovalStoreMock(GinkgoT()),
		})
	}

	DescribeTable("finds an API subscription by its listed name",
		func(objName, appName, basePath, expected string) {
			ctrl := controllerFor(objName, appName, basePath)
			appID := "eni--hyperion--" + appName

			list, err := ctrl.GetAll(bCtxCtx, appID, api.GetAllApiSubscriptionsParams{Limit: 10})
			Expect(err).NotTo(HaveOccurred())
			Expect(list.Items).To(HaveLen(1))
			Expect(list.Items[0].Name).To(Equal(expected))

			res, err := ctrl.Get(bCtxCtx, appID, expected)
			Expect(err).NotTo(HaveOccurred())
			Expect(res.BasePath).To(Equal(basePath))

			_, err = ctrl.GetStatus(bCtxCtx, appID, expected)
			Expect(err).NotTo(HaveOccurred())
		},
		Entry("with an organization", "remote--my-app--eni-distr-v1", "my-app", "/eni/distr/v1", "eni-distr-v1"),
		Entry("with -- in the base path", "my-app--eni-foo--bar-v1", "my-app", "/eni/foo--bar/v1", "eni-foo--bar-v1"),
		Entry("with -- in every part", "remote--my--app--eni-foo--bar-v1", "my--app", "/eni/foo--bar/v1", "eni-foo--bar-v1"),
	)

	It("finds a subscription with an organization of an application with a shortened label", func() {
		appName := strings.Repeat("a", 70)
		ctrl := controllerFor("remote--"+appName+"--eni-distr-v1", appName, "/eni/distr/v1")

		_, err := ctrl.Get(bCtxCtx, "eni--hyperion--"+appName, "eni-distr-v1")
		Expect(err).NotTo(HaveOccurred())
	})

	It("returns not found for an unknown name", func() {
		ctrl := controllerFor("remote--my-app--eni-distr-v1", "my-app", "/eni/distr/v1")

		_, err := ctrl.Get(bCtxCtx, "eni--hyperion--my-app", "eni-other-v1")
		Expect(problems.IsNotFound(err)).To(BeTrue())
	})

	It("keeps -- in the name of an API exposure", func() {
		exposure := &apiv1.ApiExposure{}
		exposure.Name = "my-app--eni-foo--bar-v1"
		exposure.Spec.ApiBasePath = "/eni/foo--bar/v1"

		Expect(exposuremapper.MapResponse(exposure).Name).To(Equal("eni-foo--bar-v1"))
	})
})
