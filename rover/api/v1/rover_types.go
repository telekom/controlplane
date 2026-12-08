// Copyright 2025 Deutsche Telekom IT GmbH
//
// SPDX-License-Identifier: Apache-2.0

package v1

import (
	"slices"

	"github.com/telekom/controlplane/common/pkg/types"
	"golang.org/x/crypto/ssh"
	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

// RoverStatus defines the observed state of Rover
type RoverStatus struct {
	// Conditions represent the latest available observations of the Rover's state
	// +listType=map
	// +listMapKey=type
	// +patchStrategy=merge
	// +patchMergeKey=type
	// +optional
	Conditions []metav1.Condition `json:"conditions,omitempty" patchStrategy:"merge" patchMergeKey:"type" protobuf:"bytes,1,rep,name=conditions"`

	// Application is a reference to the Application resource associated with this Rover
	Application *types.ObjectRef `json:"application,omitempty"`
	// ApiSubscriptions are references to ApiSubscription resources created by this Rover
	ApiSubscriptions []types.ObjectRef `json:"apiSubscriptions,omitempty"`
	// ApiExposures are references to ApiExposure resources created by this Rover
	ApiExposures []types.ObjectRef `json:"apiExposures,omitempty"`
	// EventExposures are references to EventExposure resources created by this Rover
	EventExposures []types.ObjectRef `json:"eventExposures,omitempty"`
	// EventSubscriptions are references to EventSubscription resources created by this Rover
	EventSubscriptions []types.ObjectRef `json:"eventSubscriptions,omitempty"`
	// FileExposures are references to FileExposure resources created by this Rover in the file domain.
	FileExposures []types.ObjectRef `json:"fileExposures,omitempty"`
	// FileSubscriptions are references to FileSubscription resources created by this Rover in the file domain.
	FileSubscriptions []types.ObjectRef `json:"fileSubscriptions,omitempty"`
	// PermissionSets are references to PermissionSet resources created by this Rover
	PermissionSets []types.ObjectRef `json:"permissionSets,omitempty"`
	// AgenticExposures are references to AgenticExposure resources created by this Rover
	AgenticExposures []types.ObjectRef `json:"aiExposures,omitempty"`
	// AgenticSubscriptions are references to AgenticSubscription resources created by this Rover
	AgenticSubscriptions []types.ObjectRef `json:"aiSubscriptions,omitempty"`
	// SpectreApplications are references to SpectreApplication CRs created by this Rover
	SpectreApplications []types.ObjectRef `json:"spectreApplications,omitempty"`
	// SpectreListeners are references to Listener CRs created by this Rover
	SpectreListeners []types.ObjectRef `json:"spectreListeners,omitempty"`
}

//+kubebuilder:object:root=true
//+kubebuilder:subresource:status

// Rover is the Schema for the rovers API
// Rover resources define API exposures and subscriptions for applications
// +kubebuilder:printcolumn:name="Zone",type="string",JSONPath=".spec.zone",description="Zone the Rover belongs to"
// +kubebuilder:printcolumn:name="Ready",type="string",JSONPath=".status.conditions[?(@.type==\"Ready\")].status"
// +kubebuilder:printcolumn:name="Age",type="date",JSONPath=".metadata.creationTimestamp"
type Rover struct {
	// Standard Kubernetes type metadata
	metav1.TypeMeta `json:",inline"`
	// Standard Kubernetes object metadata
	metav1.ObjectMeta `json:"metadata,omitempty"`

	// Spec defines the desired state of the Rover resource
	// +kubebuilder:validation:Required
	Spec RoverSpec `json:"spec,omitempty"`
	// Status contains the observed state of the Rover resource
	Status RoverStatus `json:"status,omitempty"`
}

var _ types.Object = &Rover{}

func (r *Rover) GetConditions() []metav1.Condition {
	return r.Status.Conditions
}

func (r *Rover) SetCondition(condition metav1.Condition) bool {
	return meta.SetStatusCondition(&r.Status.Conditions, condition)
}

// HasFailoverEnabledOnAnySubscription checks if any of the Rover's subscriptions have failover enabled
func (r *Rover) HasFailoverEnabledOnAnySubscription() bool {
	return slices.ContainsFunc(r.Spec.Subscriptions, func(sub Subscription) bool {
		switch sub.Type() {
		case TypeApi:
			return sub.Api != nil && sub.Api.Traffic.Failover != nil && sub.Api.Traffic.Failover.Enabled
		default:
			return false
		}
	})
}

// EnableFailoverOnAllSubscriptions enables failover on all API subscriptions of the Rover
func (r *Rover) EnableFailoverOnAllSubscriptions() {
	for i := range r.Spec.Subscriptions {
		sub := &r.Spec.Subscriptions[i]
		switch sub.Type() {
		case TypeApi:
			if sub.Api != nil {
				if sub.Api.Traffic.Failover == nil {
					sub.Api.Traffic.Failover = &SubscriberFailover{}
				}
				sub.Api.Traffic.Failover.Enabled = true
			}
		}
	}
}

//+kubebuilder:object:root=true

// RoverList contains a list of Rover resources
type RoverList struct {
	// Standard Kubernetes type metadata
	metav1.TypeMeta `json:",inline"`
	// Standard Kubernetes list metadata
	metav1.ListMeta `json:"metadata,omitempty"`
	// Items is the list of Rover resources
	Items []Rover `json:"items"`
}

var _ types.ObjectList = &RoverList{}

func (r *RoverList) GetItems() []types.Object {
	items := make([]types.Object, len(r.Items))
	for i := range r.Items {
		items = append(items, &r.Items[i])
	}
	return items
}

func init() {
	SchemeBuilder.Register(&Rover{}, &RoverList{})
}

// RoverSpec defines the desired state of Rover
// +kubebuilder:validation:XValidation:rule="!has(self.listenerSubscription) || (has(self.listeners) && size(self.listeners) > 0)",message="listenerSubscription requires at least one entry in listeners"
type RoverSpec struct {
	// Zone identifies the deployment zone for this Rover resource
	// +kubebuilder:validation:Required
	// +kubebuilder:validation:MinLength=1
	Zone string `json:"zone"`

	// IpRestrictions defines IP-based access restrictions for the entire Application
	// +kubebuilder:validation:Optional
	IpRestrictions *IpRestrictions `json:"ipRestrictions,omitempty"`

	// Authentication defines the authentication configuration for this application
	// +kubebuilder:validation:Optional
	Authentication *RoverAuthentication `json:"authentication,omitempty"`

	// ClientSecret is the secret used for client authentication
	// If not specified, a randomly generated secret will be used
	// +kubebuilder:validation:Optional
	ClientSecret string `json:"clientSecret"`

	// Exposures is a list of APIs and Events that this Rover exposes to consumers
	// +kubebuilder:validation:Optional
	// +kubebuilder:validation:MaxItems=150
	Exposures []Exposure `json:"exposures,omitempty"`
	// Subscriptions is a list of APIs and Events that this Rover consumes from providers
	// +kubebuilder:validation:Optional
	// +kubebuilder:validation:MaxItems=150
	Subscriptions []Subscription `json:"subscriptions,omitempty"`

	// Listeners is a list of API traffic listeners
	// +kubebuilder:validation:Optional
	Listeners []RoverListener `json:"listeners,omitempty"`

	// ListenerSubscription configures how listener events are delivered
	// +kubebuilder:validation:Optional
	ListenerSubscription *ListenerSubscription `json:"listenerSubscription,omitempty"`

	// Permissions defines role-based access control permissions for this application
	// +kubebuilder:validation:Optional
	// +kubebuilder:validation:MaxItems=150
	Permissions []Permission `json:"permissions,omitempty"`

	// ExternalIds carries business identifiers (e.g. PSI, ICTO) attached to this
	// Rover. Each entry is tagged with a scheme. Format and presence are validated
	// per-zone via the zone's ExternalIdPolicies.
	// +kubebuilder:validation:Optional
	// +listType=map
	// +listMapKey=scheme
	// +kubebuilder:validation:MaxItems=16
	ExternalIds []ExternalId `json:"externalIds,omitempty"`
}

// ExternalId is a scheme-tagged business identifier.
type ExternalId struct {
	// Scheme names the identifier system (e.g. "psi", "icto").
	// +kubebuilder:validation:Required
	// +kubebuilder:validation:MinLength=1
	// +kubebuilder:validation:MaxLength=32
	// +kubebuilder:validation:Pattern=`^[a-z][a-z0-9]*$`
	Scheme string `json:"scheme"`

	// Id is the raw identifier value. Per-scheme format rules are applied by the
	// zone's ExternalIdPolicies at admission time.
	// +kubebuilder:validation:Required
	// +kubebuilder:validation:MinLength=1
	// +kubebuilder:validation:MaxLength=128
	Id string `json:"id"`
}

// Visibility defines the access scope for an API
type Visibility string

const (
	// VisibilityWorld makes the API accessible to the entire world (public)
	VisibilityWorld Visibility = "World"
	// VisibilityZone makes the API accessible only within the same zone
	VisibilityZone Visibility = "Zone"
	// VisibilityEnterprise makes the API accessible only within the enterprise
	VisibilityEnterprise Visibility = "Enterprise"
)

func (v Visibility) String() string {
	return string(v)
}

// Type defines whether a resource is an API or Event
type Type string

func (t Type) String() string {
	return string(t)
}

const (
	// TypeApi represents an API type resource
	TypeApi Type = "api"
	// TypeEvent represents an Event type resource
	TypeEvent Type = "event"
	// TypeAgentic represents an Agentic type resource (MCP, A2A)
	TypeAgentic Type = "agentic"
	// TypeFile represents a File type resource (SFTP integration)
	TypeFile Type = "file"
)

// ApprovalStrategy defines the approval workflow for API exposure
type ApprovalStrategy string

const (
	// ApprovalStrategyAuto provides automatic approval without human intervention
	ApprovalStrategyAuto ApprovalStrategy = "Auto"
	// ApprovalStrategySimple requires approval from one person
	ApprovalStrategySimple ApprovalStrategy = "Simple"
	// ApprovalStrategyFourEyes requires approval from two different people
	ApprovalStrategyFourEyes ApprovalStrategy = "FourEyes"
)

type IpRestrictions struct {
	// Allow is a list of IP addresses or CIDR ranges that are allowed access
	// +kubebuilder:validation:Optional
	// +kubebuilder:validation:MinItems=0
	// +kubebuilder:validation:MaxItems=20
	// +kubebuilder:validation:Type=array
	// +kubebuilder:validation:items:MaxLength=43
	// +kubebuilder:validation:XValidation:rule="self.all(x, isCIDR(x) || isIP(x))", message="All items must be valid IP addresses or CIDR notations"
	Allow []string `json:"allow,omitempty"`
	// Deny is a list of IP addresses or CIDR ranges that are denied access
	// +kubebuilder:validation:Optional
	// +kubebuilder:validation:MinItems=0
	// +kubebuilder:validation:MaxItems=10
	// +kubebuilder:validation:Type=array
	// +kubebuilder:validation:items:MaxLength=43
	// +kubebuilder:validation:XValidation:rule="self.all(x, isCIDR(x) || isIP(x))", message="All items must be valid IP addresses or CIDR notations"
	Deny []string `json:"deny,omitempty"`
}

// RoverAuthentication defines the top-level authentication configuration for a Rover application
type RoverAuthentication struct {
	// M2M defines machine-to-machine authentication settings for the application
	// +kubebuilder:validation:Optional
	M2M *RoverM2MAuthentication `json:"m2m,omitempty"`
}

// RoverM2MAuthentication defines the M2M authentication settings
type RoverM2MAuthentication struct {
	// TokenRequest configures the token endpoint authentication method (RFC 7591)
	// This feature is currently only documented but not parsed towards the application and identity domain as it is still in discussion whether
	// this should will be enforced for IDPs.
	// +kubebuilder:validation:Optional
	// +kubebuilder:default=client_secret_basic
	TokenRequest TokenRequestMethod `json:"tokenRequest,omitempty"`
}

// Exposure defines a service that is exposed by this Rover
// +kubebuilder:validation:MaxProperties=1
// +kubebuilder:validation:MinProperties=1
type Exposure struct {
	// Api defines an API-based service exposure configuration
	// +kubebuilder:validation:Optional
	Api *ApiExposure `json:"api,omitempty"`
	// Event defines an Event-based service exposure configuration
	// +kubebuilder:validation:Optional
	Event *EventExposure `json:"event,omitempty"`
	// Agentic defines an Agentic(MCP or agent) server exposure configuration
	// +kubebuilder:validation:Optional
	Agentic *AgenticExposure `json:"agentic,omitempty"`
	// File defines a File-based (SFTP) service exposure configuration
	// +kubebuilder:validation:Optional
	File *FileExposure `json:"file,omitempty"`
}

func (e *Exposure) Type() Type {
	if e.Api != nil {
		return TypeApi
	}
	if e.Event != nil {
		return TypeEvent
	}
	if e.Agentic != nil {
		return TypeAgentic
	}
	if e.File != nil {
		return TypeFile
	}
	return ""
}

// Subscription defines a service that this Rover consumes
// +kubebuilder:validation:MaxProperties=1
// +kubebuilder:validation:MinProperties=1
type Subscription struct {
	// Api defines an API-based service subscription configuration
	// +kubebuilder:validation:Optional
	Api *ApiSubscription `json:"api,omitempty"`
	// Event defines an Event-based service subscription configuration
	// +kubebuilder:validation:Optional
	Event *EventSubscription `json:"event,omitempty"`
	// Agentic defines an Agentic(MCP or agent) server subscription configuration
	// +kubebuilder:validation:Optional
	Agentic *AgenticSubscription `json:"agentic,omitempty"`
	// File defines a File-based (SFTP) service subscription configuration
	// +kubebuilder:validation:Optional
	File *FileSubscription `json:"file,omitempty"`
}

func (s *Subscription) Type() Type {
	if s.Api != nil {
		return TypeApi
	}
	if s.Event != nil {
		return TypeEvent
	}
	if s.Agentic != nil {
		return TypeAgentic
	}
	if s.File != nil {
		return TypeFile
	}
	return ""
}

// ApiExposure defines an API that is exposed by this Rover
// +kubebuilder:validation:XValidation:rule="!(has(self.security) && has(self.security.externalInboundIdentityProviders) && has(self.security.externalInboundIdentityProviders.allowed) && self.security.externalInboundIdentityProviders.allowed) || self.visibility == 'Zone'",fieldPath=".visibility",message="an API that accepts external inbound identity providers must have visibility \"Zone\""
// +kubebuilder:validation:XValidation:rule="!(has(self.security) && has(self.security.externalInboundIdentityProviders) && has(self.security.externalInboundIdentityProviders.allowed) && self.security.externalInboundIdentityProviders.allowed) || !has(self.traffic) || !has(self.traffic.failover) || !has(self.traffic.failover.zones) || size(self.traffic.failover.zones) == 0",fieldPath=".traffic.failover",message="an API that accepts external inbound identity providers must not use provider failover"
type ApiExposure struct {
	// BasePath is the base path of the API (must start with /)
	// +kubebuilder:validation:Required
	// +kubebuilder:validation:Pattern=`^/.*$`
	BasePath string `json:"basePath"`
	// Upstreams defines the backend service endpoints for this API
	// +kubebuilder:validation:Required
	// +kubebuilder:validation:MinItems=1
	// +kubebuilder:validation:MaxItems=12
	Upstreams []Upstream `json:"upstreams"`
	// Visibility defines the access scope for this API
	// +kubebuilder:validation:Enum=World;Zone;Enterprise
	// +kubebuilder:default=Enterprise
	Visibility Visibility `json:"visibility"`

	// Approval defines the approval workflow required for this API exposure
	// +kubebuilder:validation:Required
	Approval Approval `json:"approval"`

	// Transformation defines optional request/response transformations for this API
	// +kubebuilder:validation:Optional
	Transformation *Transformation `json:"transformation,omitempty"`
	// Traffic defines optional traffic management configuration for this API
	// +kubebuilder:validation:Optional
	Traffic *Traffic `json:"traffic,omitempty"`
	// Security defines optional security configuration for this API
	// +kubebuilder:validation:Optional
	Security *Security `json:"security,omitempty"`
}

func (apiExp *ApiExposure) HasM2M() bool {
	if apiExp.Security == nil {
		return false
	}

	return apiExp.Security.M2M != nil
}

// EventExposure defines an event that is published by this Rover
type EventExposure struct {
	// EventType identifies the type of event that is published (e.g. "de.telekom.eni.quickstart.v1")
	// +kubebuilder:validation:Required
	// +kubebuilder:validation:MinLength=1
	// +kubebuilder:validation:Pattern=`^[a-z0-9]+([.-][a-z0-9]+)*$`
	EventType string `json:"eventType"`

	// Visibility defines who can see and subscribe to this event
	// +kubebuilder:validation:Enum=World;Zone;Enterprise
	// +kubebuilder:default=Enterprise
	Visibility Visibility `json:"visibility"`

	// Approval defines the approval workflow required for subscriptions to this event
	// +kubebuilder:validation:Required
	Approval Approval `json:"approval"`

	// Scopes defines named scopes with optional publisher-side trigger filtering
	// +kubebuilder:validation:Optional
	Scopes []EventScope `json:"scopes,omitempty"`

	// AdditionalPublisherIds allows multiple application IDs to publish to the same event type
	// +kubebuilder:validation:Optional
	AdditionalPublisherIds []string `json:"additionalPublisherIds,omitempty"`
}

// ApiSubscription defines an API that this Rover consumes
// +kubebuilder:validation:XValidation:rule="!(has(self.security) && has(self.security.externalInboundIdentityProviders) && size(self.security.externalInboundIdentityProviders) > 0) || !has(self.traffic) || !has(self.traffic.failover) || !has(self.traffic.failover.enabled) || !self.traffic.failover.enabled",fieldPath=".traffic.failover.enabled",messageExpression="'subscription \"' + (size(self.basePath) > 256 ? self.basePath.substring(0, 256) + '...' : self.basePath) + '\" uses external inbound identity provider' + (size(self.security.externalInboundIdentityProviders) > 1 ? 's \"' + self.security.externalInboundIdentityProviders[0].name + '\", \"' + self.security.externalInboundIdentityProviders[1].name + (size(self.security.externalInboundIdentityProviders) > 2 ? '\" (and others)' : '\"') : ' \"' + self.security.externalInboundIdentityProviders[0].name + '\"') + '. Failover is not supported for subscriptions with an external inbound identity provider. failoverEnabled enables failover on every API subscription, so it cannot be set while \"' + (size(self.basePath) > 256 ? self.basePath.substring(0, 256) + '...' : self.basePath) + '\" uses an external inbound identity provider'"
type ApiSubscription struct {
	// BasePath is the base path of the API to consume (must start with /)
	// +kubebuilder:validation:Required
	// +kubebuilder:validation:Pattern=^/.*$
	BasePath string `json:"basePath"`
	// Organization is the organization that owns the API
	// Defaults to local organization if not specified
	// +kubebuilder:validation:Optional
	Organization string `json:"organization,omitempty"`

	// Transformation defines optional request/response transformations for this API
	// +kubebuilder:validation:Optional
	Transformation *Transformation `json:"transformation,omitempty"`
	// Traffic defines optional traffic management configuration for this API
	// +kubebuilder:validation:Optional
	Traffic SubscriberTraffic `json:"traffic"`
	// Security defines optional security configuration for this API
	// +kubebuilder:validation:Optional
	Security *SubscriberSecurity `json:"security,omitempty"`
}

func (apiSub *ApiSubscription) HasM2M() bool {
	if apiSub.Security == nil {
		return false
	}

	return apiSub.Security.M2M != nil
}

func (apiSub *ApiSubscription) HasM2MClient() bool {
	if !apiSub.HasM2M() {
		return false
	}

	return apiSub.Security.M2M.Client != nil
}

// EventSubscription defines an event that this Rover subscribes to
type EventSubscription struct {
	// EventType identifies the type of event to subscribe to (e.g. "de.telekom.eni.quickstart.v1")
	// +kubebuilder:validation:Required
	// +kubebuilder:validation:MinLength=1
	// +kubebuilder:validation:Pattern=`^[a-z0-9]+([.-][a-z0-9]+)*$`
	EventType string `json:"eventType"`

	// Delivery configures how events are delivered to the subscriber
	// +kubebuilder:validation:Required
	Delivery EventDelivery `json:"delivery"`

	// Trigger defines subscriber-side filtering criteria for event delivery
	// +kubebuilder:validation:Optional
	Trigger *EventTrigger `json:"trigger,omitempty"`

	// Scopes selects which publisher-defined scopes to subscribe to
	// Must match scope names defined on the corresponding EventExposure
	// +kubebuilder:validation:Optional
	Scopes []string `json:"scopes,omitempty"`
}

// AgenticVariant defines the agentic exposure variant.
// +kubebuilder:validation:Enum=MCP;TELECONTEXTMCP;AGENT
type AgenticVariant string

const (
	// AgenticVariantMCP exposes a standard MCP server via AI Gateway
	AgenticVariantMCP AgenticVariant = "MCP"
	// AgenticVariantTelecontextMCP exposes an MCP server with auto-created Telecontext access
	AgenticVariantTelecontextMCP AgenticVariant = "TELECONTEXTMCP"
	// AgenticVariantAgent exposes an A2A agent via AI Gateway
	AgenticVariantAgent AgenticVariant = "AGENT"
)

// AgenticExposure defines an AI/MCP server that is exposed by this Rover
// +kubebuilder:validation:XValidation:rule="!has(self.security) || !has(self.security.externalInboundIdentityProviders)",fieldPath=".security.externalInboundIdentityProviders",message="externalInboundIdentityProviders is only supported for API exposures"
type AgenticExposure struct {
	// BasePath is the base path of the MCP server endpoint (must start with /)
	// +kubebuilder:validation:Required
	// +kubebuilder:validation:Pattern=`^/[a-z0-9-/]+$`
	BasePath string `json:"basePath"`

	// Upstreams defines the backend MCP server endpoints
	// +kubebuilder:validation:Required
	// +kubebuilder:validation:MinItems=1
	// +kubebuilder:validation:MaxItems=12
	Upstreams []Upstream `json:"upstreams"`

	// Variant defines the MCP exposure variant
	// +kubebuilder:validation:Required
	// +kubebuilder:default=MCP
	Variant AgenticVariant `json:"variant"`

	// Visibility defines who can see and subscribe to this MCP server
	// +kubebuilder:validation:Enum=World;Zone;Enterprise
	// +kubebuilder:default=Enterprise
	Visibility Visibility `json:"visibility"`

	// Approval defines the approval workflow for subscriptions to this MCP server
	// +kubebuilder:validation:Required
	Approval Approval `json:"approval"`

	// Transformation defines optional request/response transformations
	// +kubebuilder:validation:Optional
	Transformation *Transformation `json:"transformation,omitempty"`
	// Traffic defines optional traffic management configuration
	// +kubebuilder:validation:Optional
	Traffic *Traffic `json:"traffic,omitempty"`
	// Security defines optional security configuration
	// +kubebuilder:validation:Optional
	Security *Security `json:"security,omitempty"`
}

// AgenticSubscription defines an AI/MCP server that this Rover subscribes to
// +kubebuilder:validation:XValidation:rule="!has(self.security) || !has(self.security.externalInboundIdentityProviders)",fieldPath=".security.externalInboundIdentityProviders",message="externalInboundIdentityProviders is only supported for API subscriptions"
type AgenticSubscription struct {
	// BasePath is the base path of the MCP server to subscribe to (must start with /)
	// +kubebuilder:validation:Required
	// +kubebuilder:validation:Pattern=`^/[a-z0-9-/]+$`
	BasePath string `json:"basePath"`

	// Transformation defines optional request/response transformations
	// +kubebuilder:validation:Optional
	Transformation *Transformation `json:"transformation,omitempty"`
	// Traffic defines optional traffic management configuration
	// +kubebuilder:validation:Optional
	Traffic SubscriberTraffic `json:"traffic"`
	// Security defines optional security configuration
	// +kubebuilder:validation:Optional
	Security *SubscriberSecurity `json:"security,omitempty"`
}

// FileVariant defines the file exposure variant.
// +kubebuilder:validation:Enum=SFTP
type FileVariant string

const (
	// FileVariantSFTP exposes a file via SFTP
	FileVariantSFTP FileVariant = "SFTP"
)

// FileExposure defines a file type that is exposed by this Rover via SFTP.
// Applying it registers the provider's SSH public keys on the corresponding
// SFTP user (shared space) created from the matching FileSpecification.
type FileExposure struct {
	// FileType identifies the file type that is exposed. It must match the
	// name (and spec.type) of an applied FileSpecification.
	// +kubebuilder:validation:Required
	// +kubebuilder:validation:MinLength=1
	FileType string `json:"fileType"`

	// Visibility defines who can see and subscribe to this file type
	// +kubebuilder:validation:Enum=World;Zone;Enterprise
	// +kubebuilder:default=Enterprise
	Visibility Visibility `json:"visibility"`

	// Approval defines the approval workflow required for subscriptions to this file type
	// +kubebuilder:validation:Required
	Approval Approval `json:"approval"`

	// Variant specifies the variant of the file exposure, e.g., "sftp".
	// +kubebuilder:validation:Required
	// +kubebuilder:default=SFTP
	Variant FileVariant `json:"variant"`

	// SFTP configures provider-side SFTP access for this file exposure.
	// +kubebuilder:validation:Optional
	SFTP *FileSFTP `json:"sftp,omitempty"`
}

// FileSFTP configures SFTP-specific settings for file exposures and subscriptions.
type FileSFTP struct {
	// PublicKeys contains SSH public keys for the SFTP user of the FileType.
	// +listType=map
	// +listMapKey=key
	// +kubebuilder:validation:Required
	// +kubebuilder:validation:MinItems=1
	// +kubebuilder:validation:uniqueItems=truel
	PublicKeys []SSHPublicKeySpec `json:"publicKeys,omitempty"`
}

// SSHPublicKeySpec carries an SSH public key.
type SSHPublicKeySpec struct {
	// Key is the SSH public key value.
	// +kubebuilder:validation:Required
	// +kubebuilder:validation:MinLength=1
	Key string `json:"key"`

	// Label is a human-readable identifier for the key.
	// It isn't used in logic and it is here for backward compatibility.
	// +kubebuilder:validation:Optional
	// +kubebuilder:validation:MinLength=1
	Label string `json:"label,omitempty"`
}

// FileSubscription defines a file type that this Rover consumes via SFTP.
// Applying it registers the consumer's SSH public keys on the corresponding
// SFTP user (shared space) created from the matching FileSpecification.
type FileSubscription struct {
	// FileType identifies the file type to consume. It must match the
	// name of an applied FileSpecification.
	// +kubebuilder:validation:Required
	// +kubebuilder:validation:MinLength=1
	FileType string `json:"fileType"`

	// SFTP configures provider-side SFTP access for this file exposure.
	// +kubebuilder:validation:Optional
	SFTP *FileSFTP `json:"sftp,omitempty"`
}

// SSHKeyType identifies the algorithm prefix of an SSH public key registered on
// a SFTP user. Only these algorithms are accepted for file exposures and subscriptions.
type SSHKeyType string

var AllSSHKeyTypes = []SSHKeyType{
	SSHKeyType(ssh.KeyAlgoED25519),
	SSHKeyType(ssh.KeyAlgoRSA),
	SSHKeyType(ssh.KeyAlgoECDSA521),
}

func (t SSHKeyType) String() string {
	return string(t)
}

func (t SSHKeyType) IsValid() bool {
	switch t {
	case SSHKeyType(ssh.KeyAlgoRSA), SSHKeyType(ssh.KeyAlgoECDSA521), SSHKeyType(ssh.KeyAlgoED25519):
		return true
	}
	return false
}

// Approval defines the approval workflow for API exposure
type Approval struct {
	// Strategy defines the approval process required for this API
	// +kubebuilder:validation:Enum=Auto;Simple;FourEyes
	// +kubebuilder:default=Simple
	Strategy ApprovalStrategy `json:"strategy"`
	// TrustedTeams identifies teams that are trusted for approving this API
	// Per default your own team is trusted
	// +kubebuilder:validation:Optional
	// +kubebuilder:validation:MinItems=0
	// +kubebuilder:validation:MaxItems=10
	TrustedTeams []TrustedTeam `json:"trustedTeams,omitempty"`
}

// TrustedTeam identifies a team that is trusted for approvals
type TrustedTeam struct {
	// Group identifies the organizational group for this trusted team
	// +kubebuilder:validation:Required
	// +kubebuilder:validation:MinLength=1
	Group string `json:"group"`
	// Team identifies the specific team within the group
	// +kubebuilder:validation:Required
	// +kubebuilder:validation:MinLength=1
	Team string `json:"team"`
}

// Upstream defines a backend service endpoint for an API
type Upstream struct {
	// URL is the endpoint URL for the backend service
	// +kubebuilder:validation:Required
	// +kubebuilder:validation:Format=uri
	URL string `json:"url"`
	// Weight defines the load balancing weight for this upstream (when multiple upstreams)
	// +kubebuilder:validation:Optional
	// +kubebuilder:default=1
	// +kubebuilder:validation:Maximum=100
	// +kubebuilder:validation:Minimum=1
	Weight int `json:"weight,omitempty"`
}
