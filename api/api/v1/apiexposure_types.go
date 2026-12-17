// Copyright 2025 Deutsche Telekom IT GmbH
//
// SPDX-License-Identifier: Apache-2.0

package v1

import (
	ctypes "github.com/telekom/controlplane/common/pkg/types"
	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

type ApprovalStrategy string

const (
	ApprovalStrategyAuto     ApprovalStrategy = "Auto"
	ApprovalStrategySimple   ApprovalStrategy = "Simple"
	ApprovalStrategyFourEyes ApprovalStrategy = "FourEyes"
)

// ApiExposureSpec defines the desired state of ApiExposure
// +kubebuilder:validation:XValidation:rule="!(has(self.security) && has(self.security.externalInboundIdentityProviders) && has(self.security.externalInboundIdentityProviders.allowed) && self.security.externalInboundIdentityProviders.allowed) || self.visibility == 'Zone'",fieldPath=".visibility",message="an API that accepts external inbound identity providers must have visibility \"Zone\""
// +kubebuilder:validation:XValidation:rule="!(has(self.security) && has(self.security.externalInboundIdentityProviders) && has(self.security.externalInboundIdentityProviders.allowed) && self.security.externalInboundIdentityProviders.allowed) || !has(self.traffic) || !has(self.traffic.failover) || !has(self.traffic.failover.zones) || size(self.traffic.failover.zones) == 0",fieldPath=".traffic.failover",message="an API that accepts external inbound identity providers must not use provider failover"
type ApiExposureSpec struct {
	ApiBasePath string     `json:"apiBasePath"`
	Upstreams   []Upstream `json:"upstreams"`
	// +kubebuilder:validation:Enum=World;Zone;Enterprise
	Visibility Visibility       `json:"visibility"`
	Approval   Approval         `json:"approval"`
	Zone       ctypes.ObjectRef `json:"zone"`

	Traffic Traffic `json:"traffic"`

	Transformation *Transformation `json:"transformation,omitempty"`

	Security *Security `json:"security,omitempty"`
}

type Approval struct {
	// +kubebuilder:validation:Enum=Auto;Simple;FourEyes
	// +kubebuilder:default=Simple
	Strategy ApprovalStrategy `json:"strategy"`
	// TrustedTeams identifies teams that are trusted for approving this API
	// Per default your own team is trusted
	// +kubebuilder:validation:Optional
	// +kubebuilder:validation:MinItems=0
	// +kubebuilder:validation:MaxItems=10
	TrustedTeams []string `json:"trustedTeams,omitempty"`
}

func (exposure *ApiExposure) HasExternalIdp() bool {

	if exposure.Spec.Security == nil {
		return false
	}
	if exposure.Spec.Security.M2M == nil {
		return false
	}
	if exposure.Spec.Security.M2M.ExternalIDP == nil {
		return false
	}

	return exposure.Spec.Security.M2M.ExternalIDP.TokenEndpoint != ""

}

func (a *ApiExposure) HasFailover() bool {
	return a.Spec.Traffic.Failover != nil
}

func (a *ApiExposure) HasRateLimit() bool {
	return a.Spec.Traffic.RateLimit != nil
}

func (a *ApiExposure) HasProviderRateLimit() bool {
	if !a.HasRateLimit() {
		return false
	}
	return a.Spec.Traffic.RateLimit.Provider != nil
}

func (a *ApiExposure) HasSubscriberRateLimit() bool {
	if !a.HasRateLimit() {
		return false
	}
	return a.Spec.Traffic.RateLimit.SubscriberRateLimit != nil
}

func (a *ApiExposure) HasDefaultSubscriberRateLimit() bool {
	if !a.HasSubscriberRateLimit() {
		return false
	}
	return a.Spec.Traffic.RateLimit.SubscriberRateLimit.Default != nil
}

func (a *ApiExposure) HasOverriddenSubscriberRateLimit() bool {
	if !a.HasSubscriberRateLimit() {
		return false
	}
	return len(a.Spec.Traffic.RateLimit.SubscriberRateLimit.Overrides) > 0
}

func (a *ApiExposure) HasCircuitBreaker() bool {
	return a.Spec.Traffic.CircuitBreaker != nil
}

func (a *ApiExposure) GetOverriddenSubscriberRateLimit(subscriber string) (Limits, bool) {
	if !a.HasOverriddenSubscriberRateLimit() {
		return Limits{}, false
	}
	for i := range a.Spec.Traffic.RateLimit.SubscriberRateLimit.Overrides {
		if a.Spec.Traffic.RateLimit.SubscriberRateLimit.Overrides[i].Subscriber == subscriber {
			return a.Spec.Traffic.RateLimit.SubscriberRateLimit.Overrides[i].Limits, true
		}
	}
	return Limits{}, false
}

func (a *ApiExposure) HasM2M() bool {
	if a.Spec.Security == nil {
		return false
	}

	return a.Spec.Security.M2M != nil
}

type Upstream struct {
	Url    string `json:"url"`
	Weight int    `json:"weight,omitempty"`
}

type Visibility string

const (
	VisibilityWorld      Visibility = "World"
	VisibilityZone       Visibility = "Zone"
	VisibilityEnterprise Visibility = "Enterprise"
)

// ApiExposureStatus defines the observed state of ApiExposure
type ApiExposureStatus struct {
	// +listType=map
	// +listMapKey=type
	// +patchStrategy=merge
	// +patchMergeKey=type
	// +optional
	Conditions []metav1.Condition `json:"conditions,omitempty" patchStrategy:"merge" patchMergeKey:"type" protobuf:"bytes,1,rep,name=conditions"`

	Active         bool               `json:"active"`
	Route          *ctypes.ObjectRef  `json:"route,omitempty"`
	FailoverRoutes []ctypes.ObjectRef `json:"failoverRoutes,omitempty"`
	ProxyRoutes    []ctypes.ObjectRef `json:"proxyRoutes,omitempty"`

	// LmsIssuer is the issuer of the Last-Mile-Security tokens that the exposure zone's
	// gateway sends to the upstream. Empty until the primary route is provisioned.
	// +optional
	LmsIssuer string `json:"lmsIssuer,omitempty"`

	// FailoverLmsIssuers are the LMS issuers of the provider failover zones' gateways.
	// The upstream must trust them to accept traffic after a failover.
	// +optional
	// +listType=map
	// +listMapKey=zone
	FailoverLmsIssuers []FailoverLmsIssuer `json:"failoverLmsIssuers,omitempty"`
}

// FailoverLmsIssuer is the LMS issuer of a provider failover zone's gateway.
type FailoverLmsIssuer struct {
	// Zone is the name of the failover zone.
	Zone string `json:"zone"`
	// Url is the issuer URL of the Last-Mile-Security tokens sent by the zone's gateway.
	Url string `json:"url"`
}

// +kubebuilder:object:root=true
// +kubebuilder:subresource:status

// ApiExposure is the Schema for the apiexposures API
// +kubebuilder:printcolumn:name="Visibility",type="string",JSONPath=".spec.visibility",description="Who can see and subscribe to this API"
// +kubebuilder:printcolumn:name="Zone",type="string",JSONPath=".spec.zone.name",description="Zone the API is exposed in"
// +kubebuilder:printcolumn:name="Active",type="boolean",JSONPath=".status.active",description="Indicates if the API is active"
// +kubebuilder:printcolumn:name="Ready",type="string",JSONPath=".status.conditions[?(@.type==\"Ready\")].status"
// +kubebuilder:printcolumn:name="Age",type="date",JSONPath=".metadata.creationTimestamp"
type ApiExposure struct {
	metav1.TypeMeta   `json:",inline"`
	metav1.ObjectMeta `json:"metadata,omitempty"`

	Spec   ApiExposureSpec   `json:"spec,omitempty"`
	Status ApiExposureStatus `json:"status,omitempty"`
}

var _ ctypes.Object = &ApiExposure{}

func (r *ApiExposure) GetConditions() []metav1.Condition {
	return r.Status.Conditions
}

func (r *ApiExposure) SetCondition(condition metav1.Condition) bool {
	return meta.SetStatusCondition(&r.Status.Conditions, condition)
}

// +kubebuilder:object:root=true

// ApiExposureList contains a list of ApiExposure
type ApiExposureList struct {
	metav1.TypeMeta `json:",inline"`
	metav1.ListMeta `json:"metadata,omitempty"`
	Items           []ApiExposure `json:"items"`
}

var _ ctypes.ObjectList = &ApiExposureList{}

func (r *ApiExposureList) GetItems() []ctypes.Object {
	items := make([]ctypes.Object, len(r.Items))
	for i := range r.Items {
		items[i] = &r.Items[i]
	}
	return items
}

func init() {
	SchemeBuilder.Register(&ApiExposure{}, &ApiExposureList{})
}
