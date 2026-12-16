// Copyright 2026 Deutsche Telekom IT GmbH
//
// SPDX-License-Identifier: Apache-2.0

package listenerdelivery

import (
	"context"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	ctypes "github.com/telekom/controlplane/common/pkg/types"
	"github.com/telekom/controlplane/projector/internal/runtime"
	spectrev1 "github.com/telekom/controlplane/spectre/api/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	k8sruntime "k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/types"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"
)

type recordingRepo struct {
	upserts []*Data
	deletes []Key
}

func (r *recordingRepo) Upsert(_ context.Context, d *Data) error {
	r.upserts = append(r.upserts, d)
	return nil
}
func (r *recordingRepo) Delete(_ context.Context, k Key) error {
	r.deletes = append(r.deletes, k)
	return nil
}

var _ = Describe("ListenerDelivery processor", func() {
	newObj := func(deliveryType spectrev1.DeliveryType) *spectrev1.SpectreApplication {
		return &spectrev1.SpectreApplication{
			ObjectMeta: metav1.ObjectMeta{Namespace: "prod--team", Name: "observer"},
			Spec: spectrev1.SpectreApplicationSpec{
				Application:  ctypes.TypedObjectRef{ObjectRef: ctypes.ObjectRef{Namespace: "prod--team", Name: "observer"}},
				DeliveryType: deliveryType,
			},
		}
	}
	var (
		repo *recordingRepo
		proc *deliveryProcessor
	)
	BeforeEach(func() {
		repo = &recordingRepo{}
		t := &Translator{}
		proc = &deliveryProcessor{processor: runtime.NewProcessor[*spectrev1.SpectreApplication, *Data, Key](t, repo), translator: t, repo: repo}
	})

	It("deletes the existing row when the object can no longer be represented", func() {
		err := proc.Upsert(context.Background(), newObj("webhook"))
		Expect(runtime.IsSkipSync(err)).To(BeTrue())
		Expect(repo.deletes).To(ConsistOf(Key{Namespace: "prod--team", Name: "observer"}))
		Expect(repo.upserts).To(BeEmpty())
	})

	It("upserts without deleting a representable object", func() {
		Expect(proc.Upsert(context.Background(), newObj("callback"))).To(Succeed())
		Expect(repo.deletes).To(BeEmpty())
		Expect(repo.upserts).To(HaveLen(1))
	})
})

var _ = Describe("Application watch", func() {
	It("enqueues only SpectreApplications observing the changed application", func() {
		scheme := k8sruntime.NewScheme()
		Expect(spectrev1.AddToScheme(scheme)).To(Succeed())
		makeApp := func(namespace, name, appNamespace, app string) *spectrev1.SpectreApplication {
			return &spectrev1.SpectreApplication{ObjectMeta: metav1.ObjectMeta{Namespace: namespace, Name: name},
				Spec: spectrev1.SpectreApplicationSpec{Application: ctypes.TypedObjectRef{ObjectRef: ctypes.ObjectRef{Namespace: appNamespace, Name: app}}}}
		}
		reader := fake.NewClientBuilder().WithScheme(scheme).WithObjects(
			makeApp("prod--team", "matched", "prod--team", "observer"),
			makeApp("prod--team", "unrelated", "prod--team", "other"),
			makeApp("qa--team", "other-env", "qa--team", "observer"),
		).WithIndex(&spectrev1.SpectreApplication{}, observerIndex, indexObserver).Build()
		app := &metav1.PartialObjectMetadata{ObjectMeta: metav1.ObjectMeta{Namespace: "prod--team", Name: "observer"}}
		Expect(spectreApplicationsForApplication(context.Background(), reader, client.Object(app))).To(ConsistOf(
			HaveField("NamespacedName", types.NamespacedName{Namespace: "prod--team", Name: "matched"})))
	})
})
