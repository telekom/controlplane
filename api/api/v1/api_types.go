// Copyright 2025 Deutsche Telekom IT GmbH
//
// SPDX-License-Identifier: Apache-2.0

package v1

import (
	"github.com/telekom/controlplane/common/pkg/config"
	"github.com/telekom/controlplane/common/pkg/types"
	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

var BasePathLabelKey = config.BasePathLabelKey

// ApiSpec defines the desired state of Api
type ApiSpec struct {
	Version      string   `json:"version"`
	BasePath     string   `json:"basePath"`
	Category     string   `json:"category"`
	Oauth2Scopes []string `json:"oauth2Scopes,omitempty"`
	XVendor      bool     `json:"xVendor"`

	// Specification contains the file ID reference from the file manager for
	// the optional OpenAPI specification document that describes this API.
	// +optional
	Specification string `json:"specification,omitempty"`

	// Changelog points to the changelog document of this API, so that consumers can show what changed
	// between versions. It is set from the ApiChangelog that refers to the ApiSpecification and is
	// absent if there is none.
	// +optional
	Changelog *DocumentRef `json:"changelog,omitempty"`

	// Roadmap points to the roadmap document of this API, so that consumers can show planned changes.
	// It is set from the Roadmap that refers to the ApiSpecification and is absent if there is none.
	// +optional
	Roadmap *DocumentRef `json:"roadmap,omitempty"`
}

// DocumentRef links an Api to a document that describes it, such as a changelog or a roadmap.
type DocumentRef struct {
	// Ref points to the object the document was taken from.
	// +optional
	Ref *types.TypedObjectRef `json:"ref,omitempty"`

	// LastKnownGeneration is the metadata.generation of the object that Ref points to when the document was taken from it.
	// The file ID stays the same when the content is updated, so this makes the Api change with it.
	// +optional
	LastKnownGeneration int64 `json:"lastKnownGeneration,omitempty"`

	// FileRef is the file ID reference from the file manager for the document.
	// +optional
	FileRef string `json:"fileRef,omitempty"`
}

// ApiStatus defines the observed state of Api
type ApiStatus struct {
	// +listType=map
	// +listMapKey=type
	// +patchStrategy=merge
	// +patchMergeKey=type
	// +optional
	Conditions []metav1.Condition `json:"conditions,omitempty" patchStrategy:"merge" patchMergeKey:"type" protobuf:"bytes,1,rep,name=conditions"`
	Active     bool               `json:"active"`
}

// +kubebuilder:object:root=true
// +kubebuilder:subresource:status

// Api is the Schema for the apis API
// +kubebuilder:printcolumn:name="Version",type="string",JSONPath=".spec.version",description="The version of the API"
// +kubebuilder:printcolumn:name="Active",type="boolean",JSONPath=".status.active",description="Indicates if the API is active"
// +kubebuilder:printcolumn:name="Ready",type="string",JSONPath=".status.conditions[?(@.type==\"Ready\")].status"
// +kubebuilder:printcolumn:name="Age",type="date",JSONPath=".metadata.creationTimestamp"
type Api struct {
	metav1.TypeMeta   `json:",inline"`
	metav1.ObjectMeta `json:"metadata,omitempty"`

	Spec   ApiSpec   `json:"spec,omitempty"`
	Status ApiStatus `json:"status,omitempty"`
}

var _ types.Object = &Api{}

func (r *Api) GetConditions() []metav1.Condition {
	return r.Status.Conditions
}

func (r *Api) SetCondition(condition metav1.Condition) bool {
	return meta.SetStatusCondition(&r.Status.Conditions, condition)
}

// +kubebuilder:object:root=true

// ApiList contains a list of Api
type ApiList struct {
	metav1.TypeMeta `json:",inline"`
	metav1.ListMeta `json:"metadata,omitempty"`
	Items           []Api `json:"items"`
}

var _ types.ObjectList = &ApiList{}

func (r *ApiList) GetItems() []types.Object {
	items := make([]types.Object, len(r.Items))
	for i := range r.Items {
		items[i] = &r.Items[i]
	}
	return items
}

func init() {
	SchemeBuilder.Register(&Api{}, &ApiList{})
}
