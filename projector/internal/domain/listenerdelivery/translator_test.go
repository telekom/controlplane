// Copyright 2026 Deutsche Telekom IT GmbH
//
// SPDX-License-Identifier: Apache-2.0

package listenerdelivery

import (
	"context"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	"github.com/telekom/controlplane/common/pkg/condition"
	ctypes "github.com/telekom/controlplane/common/pkg/types"
	spectrev1 "github.com/telekom/controlplane/spectre/api/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

var _ = Describe("ListenerDelivery translator", func() {
	t := &Translator{}
	newApp := func(deliveryType spectrev1.DeliveryType, callback, sseURL string) *spectrev1.SpectreApplication {
		return &spectrev1.SpectreApplication{
			ObjectMeta: metav1.ObjectMeta{Namespace: "prod--team", Name: "observer", Labels: map[string]string{"cp.ei.telekom.de/environment": "prod"}},
			Spec: spectrev1.SpectreApplicationSpec{
				Application:  ctypes.TypedObjectRef{ObjectRef: ctypes.ObjectRef{Namespace: "prod--team", Name: "observer"}},
				DeliveryType: deliveryType,
				Callback:     callback,
			},
			Status: spectrev1.SpectreApplicationStatus{SseUrl: sseURL, Conditions: []metav1.Condition{
				{Type: "Ready", Status: metav1.ConditionTrue},
			}},
		}
	}
	notReady := func(obj *spectrev1.SpectreApplication) *spectrev1.SpectreApplication {
		obj.Status.Conditions[0].Status = metav1.ConditionFalse
		return obj
	}
	staleReady := func(obj *spectrev1.SpectreApplication) *spectrev1.SpectreApplication {
		obj.Generation = 2
		obj.Status.Conditions[0].ObservedGeneration = 1
		return obj
	}

	DescribeTable("maps delivery settings",
		func(obj *spectrev1.SpectreApplication, deliveryType, callback, sse string) {
			skip, _ := t.ShouldSkip(obj)
			Expect(skip).To(BeFalse())
			data, err := t.Translate(context.Background(), obj)
			Expect(err).NotTo(HaveOccurred())
			Expect(data.ApplicationNamespace).To(Equal("prod--team"))
			Expect(data.ApplicationName).To(Equal("observer"))
			Expect(data.DeliveryType).To(Equal(deliveryType))
			Expect(data.CallbackURL).To(Equal(callback))
			Expect(data.SseURL).To(Equal(sse))
			Expect(data.KeepSseURL).To(Equal(deliveryType == "SERVER_SENT_EVENT" && !condition.IsReady(obj)))
		},
		Entry("callback ignores a stale SSE URL", newApp("callback", "https://cb.example.com", "https://sse.example.com/old"), "CALLBACK", "https://cb.example.com", ""),
		Entry("SSE not yet provisioned", newApp("server_sent_event", "", ""), "SERVER_SENT_EVENT", "", ""),
		Entry("SSE provisioned", newApp("server_sent_event", "", "https://sse.example.com/sub"), "SERVER_SENT_EVENT", "", "https://sse.example.com/sub"),
		Entry("SSE URL hidden until ready", notReady(newApp("server_sent_event", "", "https://sse.example.com/sub")), "SERVER_SENT_EVENT", "", ""),
		Entry("SSE URL hidden while ready is stale", staleReady(newApp("server_sent_event", "", "https://sse.example.com/sub")), "SERVER_SENT_EVENT", "", ""),
		Entry("empty delivery type defaults to SSE", newApp("", "", "https://sse.example.com/sub"), "SERVER_SENT_EVENT", "", "https://sse.example.com/sub"),
	)

	DescribeTable("skips objects it cannot represent",
		func(mutate func(*spectrev1.SpectreApplication)) {
			obj := newApp("callback", "https://cb.example.com", "")
			mutate(obj)
			skip, reason := t.ShouldSkip(obj)
			Expect(skip).To(BeTrue())
			Expect(reason).NotTo(BeEmpty())
		},
		Entry("missing application name", func(o *spectrev1.SpectreApplication) { o.Spec.Application.Name = "" }),
		Entry("application in another environment", func(o *spectrev1.SpectreApplication) { o.Spec.Application.Namespace = "qa--team" }),
		Entry("unknown delivery type", func(o *spectrev1.SpectreApplication) { o.Spec.DeliveryType = "webhook" }),
	)
})
