// Copyright 2025 Deutsche Telekom IT GmbH
//
// SPDX-License-Identifier: Apache-2.0

package util

import (
	"slices"

	"github.com/pkg/errors"
	"k8s.io/utils/ptr"

	identityv1 "github.com/telekom/controlplane/identity/api/v1"
	"github.com/telekom/controlplane/identity/pkg/api"
	"github.com/telekom/controlplane/identity/pkg/keycloak/protocolmappers"
)

func GetClient(getRealmClients api.GetRealmClientsResponse) (*api.ClientRepresentation, error) {
	foundClients := getRealmClients.JSON2XX
	switch len(*foundClients) {
	case 0:
		return nil, nil
	case 1:
		existingClient := (*foundClients)[0]
		return &existingClient, nil
	default:
		return nil, errors.Errorf("unexpected number of clients: %d", len(*foundClients))
	}
}

// SecretRotationClientAttribute is the Keycloak client attribute key used by
// the client-attributes policy condition to identify clients that opted into
// graceful secret rotation.
const (
	SecretRotationClientAttribute = "controlplane.secret-rotation"
	stringTrue                    = "true"
)

// Client attributes written by Keycloak's secret-rotation executor.
const (
	SecretCreationTimeAttribute          = "client.secret.creation.time"
	SecretExpirationTimeAttribute        = "client.secret.expiration.time"
	SecretRemainingExpirationAttribute   = "client.secret.remaining.expiration.time"
	RotatedSecretAttribute               = "client.secret.rotated"
	RotatedSecretCreationTimeAttribute   = "client.secret.rotated.creation.time"
	RotatedSecretExpirationTimeAttribute = "client.secret.rotated.expiration.time"
)

// secretRotationStateAttributes must be removed when a client opts out of
// rotation. Keycloak enforces them on every client authentication even when no
// rotation policy applies anymore: the current secret is rejected once
// client.secret.expiration.time has passed, and the rotated secret stays valid.
var secretRotationStateAttributes = []string{
	SecretExpirationTimeAttribute,
	SecretRemainingExpirationAttribute,
	RotatedSecretAttribute,
	RotatedSecretCreationTimeAttribute,
	RotatedSecretExpirationTimeAttribute,
}

func MapToClientRepresentation(client *identityv1.Client) api.ClientRepresentation {
	webOrigins := slices.Clone(client.Status.AllowedOrigins)
	rep := api.ClientRepresentation{
		ClientId:               ptr.To(client.Spec.ClientId),
		Name:                   ptr.To(client.Spec.ClientId),
		Enabled:                ptr.To(true),
		FullScopeAllowed:       ptr.To(false),
		ServiceAccountsEnabled: ptr.To(true),
		StandardFlowEnabled:    ptr.To(false),
		Secret:                 ptr.To(client.Spec.ClientSecret),
		WebOrigins:             mapWebOrigins(webOrigins),
		ProtocolMappers:        &[]api.ProtocolMapperRepresentation{protocolmappers.NewClientIdProtocolMapper()},
	}

	if client.SupportsSecretRotation() {
		rep.Attributes = &map[string]interface{}{
			SecretRotationClientAttribute: stringTrue,
		}
	}

	return rep
}

func mapWebOrigins(origins []string) *[]string {
	if len(origins) == 0 {
		// we have to return pointer to an empty slice
		// nil won't delete already configured web origins in Keycloak.
		return &[]string{}
	}
	return &origins
}

// HasSecretChanged returns true when the new client representation carries a
// different secret than the existing one. Both pointers must be non-nil.
func HasSecretChanged(existingClient, newClient *api.ClientRepresentation) bool {
	if existingClient.Secret == nil || newClient.Secret == nil {
		return existingClient.Secret != newClient.Secret
	}
	return *existingClient.Secret != *newClient.Secret
}

// ptrEqual returns true if both pointers are nil, or both are non-nil and
// point to equal values.
func ptrEqual[T comparable](a, b *T) bool {
	if a == nil || b == nil {
		return a == b
	}
	return *a == *b
}

// isAttributeSet mirrors Keycloak, which treats empty values as absent.
func isAttributeSet(attrs map[string]interface{}, key string) bool {
	v, ok := attrs[key]
	if !ok || v == nil {
		return false
	}
	s, isString := v.(string)
	return !isString || s != ""
}

// getSecretRotationAttr returns "true" when the secret-rotation attribute is
// present and set to "true", otherwise "".
func getSecretRotationAttr(c *api.ClientRepresentation) string {
	if c.Attributes == nil {
		return ""
	}
	v, ok := (*c.Attributes)[SecretRotationClientAttribute]
	if !ok {
		return ""
	}
	if s, ok := v.(string); ok && s == stringTrue {
		return stringTrue
	}
	return ""
}

func MergeClientRepresentation(existingClient, newClient *api.ClientRepresentation) *api.ClientRepresentation {
	existingClient.ClientId = newClient.ClientId
	existingClient.Name = newClient.Name
	existingClient.Enabled = newClient.Enabled
	existingClient.FullScopeAllowed = newClient.FullScopeAllowed
	existingClient.ServiceAccountsEnabled = newClient.ServiceAccountsEnabled
	existingClient.StandardFlowEnabled = newClient.StandardFlowEnabled
	existingClient.Secret = newClient.Secret
	existingClient.WebOrigins = newClient.WebOrigins
	existingClient.ProtocolMappers = MergeProtocolMappers(existingClient.ProtocolMappers, newClient.ProtocolMappers)

	// Merge the secret-rotation attribute into the existing attributes map,
	// preserving any Keycloak-managed attributes already present.
	if newClient.Attributes != nil {
		if existingClient.Attributes == nil {
			existingClient.Attributes = &map[string]interface{}{}
		}
		(*existingClient.Attributes)[SecretRotationClientAttribute] = (*newClient.Attributes)[SecretRotationClientAttribute]
		return existingClient
	}

	clearSecretRotationAttributes(existingClient)
	return existingClient
}

// clearSecretRotationAttributes removes the opt-in attribute and the rotation
// state from a client that opted out of rotation. A Keycloak client PUT only
// updates the attributes it contains, so omitting a key keeps it; an empty
// value is what makes Keycloak remove the attribute.
func clearSecretRotationAttributes(c *api.ClientRepresentation) {
	if c.Attributes == nil {
		return
	}
	attrs := *c.Attributes
	for _, key := range append([]string{SecretRotationClientAttribute}, secretRotationStateAttributes...) {
		if _, ok := attrs[key]; ok {
			attrs[key] = ""
		}
	}
}

// ManagedClientFields projects the fields the operator manages on a client
// representation, so equality checks and migration diffs ignore Keycloak defaults
// and unmanaged attributes or protocol mappers.
func ManagedClientFields(rep, desired *api.ClientRepresentation) *api.ClientRepresentation {
	body := &api.ClientRepresentation{
		ClientId: rep.ClientId, Name: rep.Name, Enabled: rep.Enabled, FullScopeAllowed: rep.FullScopeAllowed,
		ServiceAccountsEnabled: rep.ServiceAccountsEnabled, StandardFlowEnabled: rep.StandardFlowEnabled, Secret: rep.Secret,
	}
	if rep.WebOrigins != nil && len(*rep.WebOrigins) > 0 {
		origins := slices.Clone(*rep.WebOrigins)
		slices.Sort(origins)
		body.WebOrigins = &origins
	}
	if rep.ProtocolMappers != nil && desired.ProtocolMappers != nil {
		var managed []api.ProtocolMapperRepresentation
		for _, want := range *desired.ProtocolMappers {
			for _, m := range *rep.ProtocolMappers {
				if m.Name != nil && ptrEqual(m.Name, want.Name) {
					m.Id = nil
					managed = append(managed, m)
					break
				}
			}
		}
		if len(managed) > 0 {
			body.ProtocolMappers = &managed
		}
	}
	attrs := map[string]any{}
	if getSecretRotationAttr(rep) == stringTrue {
		attrs[SecretRotationClientAttribute] = stringTrue
	}
	if desired.Attributes == nil && rep.Attributes != nil {
		for _, key := range secretRotationStateAttributes {
			if isAttributeSet(*rep.Attributes, key) {
				attrs[key] = (*rep.Attributes)[key]
			}
		}
	}
	body.Attributes = &attrs
	return body
}
