// SPDX-FileCopyrightText: 2026 Deutsche Telekom AG
// SPDX-License-Identifier: Apache-2.0

package v1

import (
	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	"github.com/telekom/controlplane/common/pkg/condition"
	"github.com/telekom/controlplane/common/pkg/types"
)

// ExternalIdentityProviderSpec describes how to identify clients of an external provider.
type ExternalIdentityProviderSpec struct {
	// Type identifies the direction of the calls authenticated by the provider. It is immutable.
	// +kubebuilder:validation:Required
	// +kubebuilder:validation:Enum=inbound
	// +kubebuilder:validation:XValidation:rule="self == oldSelf",message="type is immutable"
	Type string `json:"type"`

	// DisplayName identifies the provider to users in the catalog and other interfaces.
	// +kubebuilder:validation:Required
	// +kubebuilder:validation:MinLength=1
	// +kubebuilder:validation:MaxLength=128
	DisplayName string `json:"displayName"`

	// Issuers lists the exact HTTPS issuer URLs for tokens from this provider.
	// Each issuer must be unique within the environment.
	// The set is immutable. A client ID must identify the same client at every issuer.
	// +kubebuilder:validation:Required
	// +kubebuilder:validation:MinItems=1
	// +kubebuilder:validation:MaxItems=8
	// +kubebuilder:validation:items:MaxLength=2048
	// +kubebuilder:validation:items:Format=uri
	// +kubebuilder:validation:items:Pattern=`^https://([A-Za-z0-9.-]+|\[[0-9A-Fa-f:.]+\])(:[0-9]+)?(/[^?#\s]*)?$`
	// +listType=set
	// +kubebuilder:validation:XValidation:rule="self == oldSelf",message="the set of issuers is immutable"
	Issuers []string `json:"issuers"`

	// ClientIdClaim names the token claim that identifies the calling client. It is immutable.
	// +kubebuilder:validation:Required
	// +kubebuilder:validation:Enum=azp;client_id
	// +kubebuilder:validation:XValidation:rule="self == oldSelf",message="clientIdClaim is immutable"
	ClientIdClaim string `json:"clientIdClaim"`
}

// ExternalIdentityProviderStatus reports registration in the environment.
type ExternalIdentityProviderStatus struct {
	// +listType=map
	// +listMapKey=type
	// +patchStrategy=merge
	// +patchMergeKey=type
	// +optional
	Conditions []metav1.Condition `json:"conditions,omitempty" patchStrategy:"merge" patchMergeKey:"type"`
}

// +kubebuilder:object:root=true
// +kubebuilder:subresource:status
// +kubebuilder:printcolumn:name="Ready",type="string",JSONPath=".status.conditions[?(@.type==\"Ready\")].status"
// +kubebuilder:printcolumn:name="Age",type="date",JSONPath=".metadata.creationTimestamp"
// +kubebuilder:validation:XValidation:rule="size(self.metadata.name) <= 63",message="provider name must fit the 63-character subscription reference"

// ExternalIdentityProvider registers an externally managed provider by name in the environment namespace.
type ExternalIdentityProvider struct {
	metav1.TypeMeta   `json:",inline"`
	metav1.ObjectMeta `json:"metadata,omitempty"`

	// +kubebuilder:validation:Required
	Spec   ExternalIdentityProviderSpec   `json:"spec"`
	Status ExternalIdentityProviderStatus `json:"status,omitempty"`
}

var _ types.Object = &ExternalIdentityProvider{}

func (p *ExternalIdentityProvider) GetConditions() []metav1.Condition {
	return p.Status.Conditions
}

func (p *ExternalIdentityProvider) SetCondition(c metav1.Condition) bool {
	c.ObservedGeneration = p.Generation
	changed := meta.SetStatusCondition(&p.Status.Conditions, c)
	// The shared controller blocks processing before calling the handler when
	// the environment label is missing. A blocked registration cannot be ready.
	if c.Type == condition.ConditionTypeProcessing && c.Status == metav1.ConditionFalse && c.Reason == condition.ReasonBlocked {
		ready := condition.NewNotReadyCondition(condition.ReasonBlocked, c.Message)
		ready.ObservedGeneration = p.Generation
		return meta.SetStatusCondition(&p.Status.Conditions, ready) || changed
	}
	return changed
}

// +kubebuilder:object:root=true

// ExternalIdentityProviderList contains a list of external identity providers.
type ExternalIdentityProviderList struct {
	metav1.TypeMeta `json:",inline"`
	metav1.ListMeta `json:"metadata,omitempty"`
	Items           []ExternalIdentityProvider `json:"items"`
}

var _ types.ObjectList = &ExternalIdentityProviderList{}

func (l *ExternalIdentityProviderList) GetItems() []types.Object {
	items := make([]types.Object, len(l.Items))
	for i := range l.Items {
		items[i] = &l.Items[i]
	}
	return items
}

func init() {
	SchemeBuilder.Register(&ExternalIdentityProvider{}, &ExternalIdentityProviderList{})
}
