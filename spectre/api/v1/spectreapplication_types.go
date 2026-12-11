// SPDX-FileCopyrightText: 2025 Deutsche Telekom IT GmbH
//
// SPDX-License-Identifier: Apache-2.0

package v1

import (
	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	ctypes "github.com/telekom/controlplane/common/pkg/types"
)

// DeliveryType defines how listener events are delivered to the observer application.
// +kubebuilder:validation:Enum=callback;server_sent_event
type DeliveryType string

const (
	DeliveryTypeCallback        DeliveryType = "callback"
	DeliveryTypeServerSentEvent DeliveryType = "server_sent_event"
)

// SpectreApplicationSpec defines the desired state of SpectreApplication.
// +kubebuilder:validation:XValidation:rule="self.deliveryType == 'callback' ? has(self.callback) : !has(self.callback)",message="callback is required when deliveryType is 'callback' and must not be set otherwise"
type SpectreApplicationSpec struct {
	// Application is the observer Application that receives the listener events.
	Application ctypes.TypedObjectRef `json:"application"`
	// DeliveryType selects how listener events reach the observer application.
	// +kubebuilder:default=server_sent_event
	// +optional
	DeliveryType DeliveryType `json:"deliveryType,omitempty"`
	// +optional
	Callback string `json:"callback,omitempty"`
}

// SpectreApplicationStatus defines the observed state of SpectreApplication.
type SpectreApplicationStatus struct {
	// +listType=map
	// +listMapKey=type
	// +patchStrategy=merge
	// +patchMergeKey=type
	// +optional
	Conditions []metav1.Condition `json:"conditions,omitempty" patchStrategy:"merge" patchMergeKey:"type"`
	// +optional
	Id string `json:"id,omitempty"`
	// +optional
	Publisher *ctypes.ObjectRef `json:"publisher,omitempty"`
	// +optional
	Subscriber *ctypes.ObjectRef `json:"subscriber,omitempty"`
	// +optional
	ListenerRoute *ctypes.ObjectRef `json:"listenerRoute,omitempty"`
	// +optional
	ProxyRoute *ctypes.ObjectRef `json:"proxyRoute,omitempty"`
	// SseUrl is the canonical SSE endpoint for this listener application, including the subscription ID.
	// +optional
	SseUrl string `json:"sseUrl,omitempty"`
}

// +kubebuilder:object:root=true
// +kubebuilder:subresource:status
// +kubebuilder:printcolumn:name="Ready",type="string",JSONPath=".status.conditions[?(@.type==\"Ready\")].status"
// +kubebuilder:printcolumn:name="DeliveryType",type="string",JSONPath=".spec.deliveryType"
// +kubebuilder:printcolumn:name="SseUrl",type="string",JSONPath=".status.sseUrl",priority=1
// +kubebuilder:printcolumn:name="Age",type="date",JSONPath=".metadata.creationTimestamp"

// SpectreApplication is the Schema for the spectreapplications API.
type SpectreApplication struct {
	metav1.TypeMeta   `json:",inline"`
	metav1.ObjectMeta `json:"metadata,omitempty"`
	Spec              SpectreApplicationSpec `json:"spec"`
	// +optional
	Status SpectreApplicationStatus `json:"status,omitempty"`
}

var _ ctypes.Object = &SpectreApplication{}

func (a *SpectreApplication) GetConditions() []metav1.Condition {
	return a.Status.Conditions
}

//nolint:gocritic // hugeParam: kept as value to satisfy ctypes.Object interface
func (a *SpectreApplication) SetCondition(condition metav1.Condition) bool {
	return meta.SetStatusCondition(&a.Status.Conditions, condition)
}

// +kubebuilder:object:root=true

// SpectreApplicationList contains a list of SpectreApplication.
type SpectreApplicationList struct {
	metav1.TypeMeta `json:",inline"`
	metav1.ListMeta `json:"metadata,omitempty"`
	Items           []SpectreApplication `json:"items"`
}

var _ ctypes.ObjectList = &SpectreApplicationList{}

// GetItems implements types.ObjectList. The janitor client requires this to
// clean up owned SpectreApplications; without it CleanupAll aborts for every type.
func (l *SpectreApplicationList) GetItems() []ctypes.Object {
	items := make([]ctypes.Object, len(l.Items))
	for i := range l.Items {
		items[i] = &l.Items[i]
	}
	return items
}

func init() {
	SchemeBuilder.Register(&SpectreApplication{}, &SpectreApplicationList{})
}
