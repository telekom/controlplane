// Copyright 2026 Deutsche Telekom IT GmbH
//
// SPDX-License-Identifier: Apache-2.0

package listener

import (
	"context"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	ctypes "github.com/telekom/controlplane/common/pkg/types"
	"github.com/telekom/controlplane/projector/internal/domain/shared"
	projectorruntime "github.com/telekom/controlplane/projector/internal/runtime"
	spectrev1 "github.com/telekom/controlplane/spectre/api/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/types"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"
)

var _ = Describe("Listener translator", func() {
	const namespace = "prod--observer"
	var (
		obj        *spectrev1.Listener
		app        *spectrev1.SpectreApplication
		translator *Translator
	)
	BeforeEach(func() {
		envLabels := map[string]string{shared.EnvironmentLabelKey: "prod"}
		obj = &spectrev1.Listener{ObjectMeta: metav1.ObjectMeta{Name: "listener", Namespace: namespace, Labels: envLabels}, Spec: spectrev1.ListenerSpec{
			Application: ctypes.ObjectRef{Name: "spectre-app"},
			Consumer:    ctypes.TypedObjectRef{ObjectRef: ctypes.ObjectRef{Name: "consumer", Namespace: "prod--consumer"}},
			Provider:    ctypes.TypedObjectRef{ObjectRef: ctypes.ObjectRef{Name: "provider", Namespace: "prod--provider"}},
			ApiListener: &spectrev1.ApiListener{ApiBasePath: "/api", RequestFilter: &spectrev1.ListenerFilter{
				Trigger: map[string]string{"method": "GET"}, Payload: []string{"$.id"},
			}},
		}}
		app = &spectrev1.SpectreApplication{ObjectMeta: metav1.ObjectMeta{Name: "spectre-app", Namespace: namespace, Labels: envLabels},
			Spec: spectrev1.SpectreApplicationSpec{Application: ctypes.TypedObjectRef{
				ObjectRef: ctypes.ObjectRef{Name: "observer", Namespace: namespace},
			}}}
		scheme := runtime.NewScheme()
		Expect(spectrev1.AddToScheme(scheme)).To(Succeed())
		translator = &Translator{Reader: fake.NewClientBuilder().WithScheme(scheme).WithObjects(app).Build()}
	})

	It("maps the observer, status, and filters", func() {
		obj.Status.Conditions = []metav1.Condition{{Type: "Ready", Status: metav1.ConditionTrue, Reason: "Ready", Message: "capturing"}}
		data, err := translator.Translate(context.Background(), obj)
		Expect(err).NotTo(HaveOccurred())
		Expect(data.Observer).To(Equal(ApplicationRef{Namespace: namespace, Name: "observer"}))
		Expect(data.Consumer.Name).To(Equal("consumer"))
		Expect(data.Provider.Name).To(Equal("provider"))
		Expect(data.StatusPhase).To(Equal("READY"))
		Expect(data.StatusMessage).To(Equal("capturing"))
		Expect(data.RequestFilter.Trigger).To(HaveKeyWithValue("method", "GET"))
		Expect(data.RequestFilter.Payload).To(Equal([]string{"$.id"}))
		Expect(data.ResponseFilter).To(BeNil())
	})

	DescribeTable("maps Spectre's Ready and Processing conditions to the Listener phase",
		func(readyStatus metav1.ConditionStatus, readyReason, processingReason, expectedPhase string) {
			obj.Status.Conditions = []metav1.Condition{
				{Type: "Ready", Status: readyStatus, Reason: readyReason, Message: "msg"},
				{Type: "Processing", Status: metav1.ConditionFalse, Reason: processingReason, Message: "msg"},
			}
			data, err := translator.Translate(context.Background(), obj)
			Expect(err).NotTo(HaveOccurred())
			Expect(data.StatusPhase).To(Equal(expectedPhase))
			Expect(data.StatusMessage).To(Equal("msg"))
		},
		Entry("ready", metav1.ConditionTrue, "Ready", "Done", "READY"),
		Entry("missing subscription", metav1.ConditionFalse, "PreconditionNotMet", "Blocked", "BLOCKED"),
		Entry("deleted application", metav1.ConditionFalse, "ApplicationDeleted", "Blocked", "BLOCKED"),
		Entry("pending approval", metav1.ConditionFalse, "ApprovalPending", "Blocked", "BLOCKED"),
		Entry("generic blocked error", metav1.ConditionFalse, "Blocked", "Blocked", "BLOCKED"),
		Entry("rejected approval", metav1.ConditionFalse, "AccessDenied", "Done", "PENDING"),
		Entry("sub-resources not ready", metav1.ConditionFalse, "SubResourceNotReady", "SubResourceNotReady", "PENDING"),
		Entry("error", metav1.ConditionFalse, "Error", "Blocked", "ERROR"),
	)

	It("retries when SpectreApplication is absent", func() {
		obj.Spec.Application.Name = "missing"
		_, err := translator.Translate(context.Background(), obj)
		Expect(projectorruntime.IsDependencyMissing(err)).To(BeTrue())
	})

	It("treats a SpectreApplication from another environment as absent", func() {
		obj.Labels = map[string]string{shared.EnvironmentLabelKey: "qa"}
		_, err := translator.Translate(context.Background(), obj)
		Expect(projectorruntime.IsDependencyMissing(err)).To(BeTrue())
	})

	It("skips SpectreApplication, consumer, or provider references in another environment namespace", func() {
		skip, _ := translator.ShouldSkip(obj)
		Expect(skip).To(BeFalse())

		badApp := obj.DeepCopy()
		badApp.Spec.Application.Namespace = "qa--observer"
		skip, _ = translator.ShouldSkip(badApp)
		Expect(skip).To(BeTrue())

		badConsumer := obj.DeepCopy()
		badConsumer.Spec.Consumer.Namespace = "qa--consumer"
		skip, _ = translator.ShouldSkip(badConsumer)
		Expect(skip).To(BeTrue())

		badProvider := obj.DeepCopy()
		badProvider.Spec.Provider.Namespace = "qa--provider"
		skip, _ = translator.ShouldSkip(badProvider)
		Expect(skip).To(BeTrue())

		unlabeled := obj.DeepCopy()
		unlabeled.Labels = nil
		unlabeled.Spec.Application.Namespace = "prod--other"
		skip, _ = translator.ShouldSkip(unlabeled)
		Expect(skip).To(BeTrue())
	})

	It("retries when the SpectreApplication points to an observer in another environment", func() {
		scheme := runtime.NewScheme()
		Expect(spectrev1.AddToScheme(scheme)).To(Succeed())
		badObserverApp := app.DeepCopy()
		badObserverApp.Spec.Application.Namespace = "qa--observer"
		t := &Translator{Reader: fake.NewClientBuilder().WithScheme(scheme).WithObjects(badObserverApp).Build()}
		_, err := t.Translate(context.Background(), obj)
		Expect(projectorruntime.IsDependencyMissing(err)).To(BeTrue())
	})

	It("skips unsupported event-only listeners", func() {
		obj.Spec.ApiListener = nil
		obj.Spec.EventListener = &spectrev1.EventListener{EventType: "event"}
		skip, _ := translator.ShouldSkip(obj)
		Expect(skip).To(BeTrue())
	})

	It("skips listeners with both API and unsupported event capture", func() {
		obj.Spec.EventListener = &spectrev1.EventListener{EventType: "event"}
		skip, _ := translator.ShouldSkip(obj)
		Expect(skip).To(BeTrue())
	})

	It("skips incomplete cross-namespace references", func() {
		obj.Spec.Consumer.Namespace = ""
		skip, _ := translator.ShouldSkip(obj)
		Expect(skip).To(BeTrue())
	})

	It("derives deletion identity without the last object", func() {
		key, err := translator.KeyFromDelete(types.NamespacedName{Namespace: namespace, Name: "listener"}, nil)
		Expect(err).NotTo(HaveOccurred())
		Expect(key).To(Equal(Key{Namespace: namespace, Name: "listener"}))
	})
})
