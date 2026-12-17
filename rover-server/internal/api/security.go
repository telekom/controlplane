// Copyright 2026 Deutsche Telekom IT GmbH
//
// SPDX-License-Identifier: Apache-2.0

package api

import "encoding/json"

// Discriminator returns the outbound security type ("oauth2" or "basicAuth"),
// or an empty string when no outbound security type is set (for example, standalone
// externalInboundIdentityProviders).
func (t ApiExposureSecurity) Discriminator() (string, error) {
	return securityDiscriminator(t.union)
}

// Discriminator returns the outbound security type ("oauth2" or "basicAuth"),
// or an empty string when no outbound security type is set (for example, standalone
// externalInboundIdentityProviders).
func (t ApiSubscriptionSecurity) Discriminator() (string, error) {
	return securityDiscriminator(t.union)
}

func securityDiscriminator(union json.RawMessage) (string, error) {
	if len(union) == 0 {
		return "", nil
	}
	var d struct {
		Type string `json:"type"`
	}
	if err := json.Unmarshal(union, &d); err != nil {
		return "", err
	}
	return d.Type, nil
}
