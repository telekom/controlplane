// Copyright 2025 Deutsche Telekom IT GmbH
//
// SPDX-License-Identifier: Apache-2.0

package v1

import (
	ctypes "github.com/telekom/controlplane/common/pkg/types"
	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

// ApiSubscriptionSpec defines the desired state of ApiSubscription
// +kubebuilder:validation:XValidation:rule="!(has(self.security) && has(self.security.externalInboundIdentityProviders) && size(self.security.externalInboundIdentityProviders) > 0) || !has(self.traffic) || !has(self.traffic.failover) || !has(self.traffic.failover.enabled) || !self.traffic.failover.enabled",fieldPath=".traffic.failover.enabled",messageExpression="'subscription \"' + (size(self.apiBasePath) > 256 ? self.apiBasePath.substring(0, 256) + '...' : self.apiBasePath) + '\" uses external inbound identity provider' + (size(self.security.externalInboundIdentityProviders) > 1 ? 's \"' + self.security.externalInboundIdentityProviders[0].name + '\", \"' + self.security.externalInboundIdentityProviders[1].name + (size(self.security.externalInboundIdentityProviders) > 2 ? '\" (and others)' : '\"') : ' \"' + self.security.externalInboundIdentityProviders[0].name + '\"') + '. Failover is not supported for subscriptions with an external inbound identity provider'"
type ApiSubscriptionSpec struct {
	// ApiBasePath identifies the target ApiExposure's base path (for example "/orders/v1")
	// that this subscription requests gateway access to.
	ApiBasePath  string              `json:"apiBasePath"`
	Security     *SubscriberSecurity `json:"security,omitempty"`
	Organization string              `json:"organization,omitempty"`
	Requestor    Requestor           `json:"requestor"`
	Zone         ctypes.ObjectRef    `json:"zone"`

	Traffic SubscriberTraffic `json:"traffic"`
}

func (api *ApiSubscription) HasM2M() bool {
	if api.Spec.Security == nil {
		return false
	}

	return api.Spec.Security.M2M != nil
}

func (api *ApiSubscription) HasM2MClient() bool {
	if !api.HasM2M() {
		return false
	}

	return api.Spec.Security.M2M.Client != nil
}

func (a *ApiSubscription) HasFailover() bool {
	return a.Spec.Traffic.Failover != nil && a.Spec.Traffic.Failover.Enabled
}

type Requestor struct {
	Application ctypes.ObjectRef `json:"application"`
}

// ApiSubscriptionStatus defines the observed state of ApiSubscription
type ApiSubscriptionStatus struct {
	// ActiveScopes is the last approved scope set successfully handed off to downstream subscription resources.
	// It is preserved while a scope change is pending or rejected and does not imply gateway readiness.
	// +optional
	ActiveScopes []string `json:"activeScopes,omitempty"`

	// +listType=map
	// +listMapKey=type
	// +patchStrategy=merge
	// +patchMergeKey=type
	// +optional
	Conditions []metav1.Condition `json:"conditions,omitempty" patchStrategy:"merge" patchMergeKey:"type" protobuf:"bytes,1,rep,name=conditions"`

	Route        *ctypes.ObjectRef `json:"route,omitempty"`
	ConsumeRoute *ctypes.ObjectRef `json:"consumeRoute,omitempty"`

	FailoverConsumeRoutes []ctypes.ObjectRef `json:"failoverConsumeRoutes,omitempty"`
	FailoverRoutes        []ctypes.ObjectRef `json:"failoverRoutes,omitempty"`

	Approval              *ctypes.ObjectRef `json:"approval,omitempty"`
	ApprovalRequest       *ctypes.ObjectRef `json:"approvalRequest,omitempty"`
	RemoteApiSubscription *ctypes.ObjectRef `json:"remoteApiSubscription,omitempty"`

	// TODO: evaluate if we really want this here, or if we just calculate it just in time when needed
	// IdpIssuer is the issuer of the identity provider used for authentication
	// This is used by the Consumer to fetch a token from the identity provider
	// and is checked by the Gateway on the subscriber zone
	IdpIssuer string `json:"idpIssuer,omitempty"`
	// GatewayUrl is the url of the gateway used for the subscription
	// This is used by the Consumer to send requests to the subscriber zone
	GatewayUrl string `json:"gatewayUrl,omitempty"`
}

// +kubebuilder:object:root=true
// +kubebuilder:subresource:status

// ApiSubscription is the Schema for the apisubscriptions API
// +kubebuilder:printcolumn:name="Zone",type="string",JSONPath=".spec.zone.name",description="Zone the API is subscribed from"
// +kubebuilder:printcolumn:name="Ready",type="string",JSONPath=".status.conditions[?(@.type==\"Ready\")].status"
// +kubebuilder:printcolumn:name="Age",type="date",JSONPath=".metadata.creationTimestamp"
type ApiSubscription struct {
	metav1.TypeMeta   `json:",inline"`
	metav1.ObjectMeta `json:"metadata,omitempty"`

	Spec   ApiSubscriptionSpec   `json:"spec,omitempty"`
	Status ApiSubscriptionStatus `json:"status,omitempty"`
}

var _ ctypes.Object = &ApiSubscription{}

func (as *ApiSubscription) GetConditions() []metav1.Condition {
	return as.Status.Conditions
}

func (as *ApiSubscription) SetCondition(condition metav1.Condition) bool {
	return meta.SetStatusCondition(&as.Status.Conditions, condition)
}

// +kubebuilder:object:root=true

// ApiSubscriptionList contains a list of ApiSubscription
type ApiSubscriptionList struct {
	metav1.TypeMeta `json:",inline"`
	metav1.ListMeta `json:"metadata,omitempty"`
	Items           []ApiSubscription `json:"items"`
}

var _ ctypes.ObjectList = &ApiSubscriptionList{}

func (l *ApiSubscriptionList) GetItems() []ctypes.Object {
	items := make([]ctypes.Object, len(l.Items))
	for i := range l.Items {
		items[i] = &l.Items[i]
	}
	return items
}

func init() {
	SchemeBuilder.Register(&ApiSubscription{}, &ApiSubscriptionList{})
}
