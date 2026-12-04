// Copyright 2026 Deutsche Telekom IT GmbH
//
// SPDX-License-Identifier: Apache-2.0

package api

import (
	apiapi "github.com/telekom/controlplane/api/api/v1"
	rover "github.com/telekom/controlplane/rover/api/v1"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
)

var _ = Describe("mapSecurityToApiSecurity (exposure)", func() {
	It("returns nil without security", func() {
		Expect(mapSecurityToApiSecurity(nil)).To(BeNil())
	})

	It("keeps an empty security without M2M", func() {
		Expect(mapSecurityToApiSecurity(&rover.Security{})).To(Equal(&apiapi.Security{}))
	})

	It("maps platform-token scopes and claims without an external IdP", func() {
		mapped := mapSecurityToApiSecurity(&rover.Security{M2M: &rover.Machine2MachineAuthentication{
			Scopes: []string{"read", "write"},
			Claims: &rover.Claims{Aud: &rover.Claim{Value: "my-audience"}},
		}})

		Expect(mapped).To(Equal(&apiapi.Security{M2M: &apiapi.Machine2MachineAuthentication{
			Scopes: []string{"read", "write"},
			Claims: &apiapi.Claims{Aud: &apiapi.Claim{Value: "my-audience"}},
		}}))
	})

	It("maps outbound OAuth2 through an external IdP with client credentials", func() {
		mapped := mapSecurityToApiSecurity(&rover.Security{M2M: &rover.Machine2MachineAuthentication{
			ExternalIDP: &rover.ExternalIdentityProvider{
				TokenEndpoint: "https://idp.example.com/token",
				TokenRequest:  rover.TokenRequestClientSecretPost,
				GrantType:     rover.GrantTypeClientCredentials,
				Client: &rover.OAuth2ClientCredentials{
					ClientId:     "provider-id",
					ClientSecret: "provider-secret",
					ClientKey:    "provider-key",
					RefreshToken: "provider-refresh",
				},
			},
			Scopes: []string{"read"},
		}})

		Expect(mapped).To(Equal(&apiapi.Security{M2M: &apiapi.Machine2MachineAuthentication{
			ExternalIDP: &apiapi.ExternalIdentityProvider{
				TokenEndpoint: "https://idp.example.com/token",
				TokenRequest:  apiapi.TokenRequestClientSecretPost,
				GrantType:     apiapi.GrantTypeClientCredentials,
				Client: &apiapi.OAuth2ClientCredentials{
					ClientId:     "provider-id",
					ClientSecret: "provider-secret",
					ClientKey:    "provider-key",
					RefreshToken: "provider-refresh",
				},
			},
			Scopes: []string{"read"},
		}}))
	})

	It("maps outbound OAuth2 password grant credentials on the external IdP", func() {
		mapped := mapSecurityToApiSecurity(&rover.Security{M2M: &rover.Machine2MachineAuthentication{
			ExternalIDP: &rover.ExternalIdentityProvider{
				TokenEndpoint: "https://idp.example.com/token",
				TokenRequest:  rover.TokenRequestClientSecretBasic,
				GrantType:     rover.GrantTypePassword,
				Basic:         &rover.BasicAuthCredentials{Username: "idp-user", Password: "idp-pass"},
			},
		}})

		Expect(mapped).To(Equal(&apiapi.Security{M2M: &apiapi.Machine2MachineAuthentication{
			ExternalIDP: &apiapi.ExternalIdentityProvider{
				TokenEndpoint: "https://idp.example.com/token",
				TokenRequest:  apiapi.TokenRequestClientSecretBasic,
				GrantType:     apiapi.GrantTypePassword,
				Basic:         &apiapi.BasicAuthCredentials{Username: "idp-user", Password: "idp-pass"},
			},
		}}))
	})

	It("maps provider Basic Auth", func() {
		mapped := mapSecurityToApiSecurity(&rover.Security{M2M: &rover.Machine2MachineAuthentication{
			Basic: &rover.BasicAuthCredentials{Username: "backend-user", Password: "backend-pass"},
		}})

		Expect(mapped).To(Equal(&apiapi.Security{M2M: &apiapi.Machine2MachineAuthentication{
			Basic: &apiapi.BasicAuthCredentials{Username: "backend-user", Password: "backend-pass"},
		}}))
	})
})

var _ = Describe("mapSubscriberSecurityToApiSecurity (settings)", func() {
	It("returns nil without security", func() {
		Expect(mapSubscriberSecurityToApiSecurity(nil)).To(BeNil())
	})

	It("keeps an empty security without M2M", func() {
		Expect(mapSubscriberSecurityToApiSecurity(&rover.SubscriberSecurity{})).To(Equal(&apiapi.SubscriberSecurity{}))
	})

	It("maps platform-token scopes only", func() {
		mapped := mapSubscriberSecurityToApiSecurity(&rover.SubscriberSecurity{M2M: &rover.SubscriberMachine2MachineAuthentication{
			Scopes: []string{"read", "write"},
		}})

		Expect(mapped).To(Equal(&apiapi.SubscriberSecurity{M2M: &apiapi.SubscriberMachine2MachineAuthentication{
			Scopes: []string{"read", "write"},
		}}))
	})

	It("maps outbound OAuth2 client credentials, grant type and token request", func() {
		mapped := mapSubscriberSecurityToApiSecurity(&rover.SubscriberSecurity{M2M: &rover.SubscriberMachine2MachineAuthentication{
			Client: &rover.OAuth2ClientCredentials{
				ClientId:     "consumer-id",
				ClientSecret: "consumer-secret",
				ClientKey:    "consumer-key",
				RefreshToken: "consumer-refresh",
			},
			Basic:        &rover.BasicAuthCredentials{Username: "idp-user", Password: "idp-pass"},
			Scopes:       []string{"read"},
			GrantType:    rover.GrantTypePassword,
			TokenRequest: rover.TokenRequestClientSecretPost,
		}})

		Expect(mapped).To(Equal(&apiapi.SubscriberSecurity{M2M: &apiapi.SubscriberMachine2MachineAuthentication{
			Client: &apiapi.OAuth2ClientCredentials{
				ClientId:     "consumer-id",
				ClientSecret: "consumer-secret",
				ClientKey:    "consumer-key",
				RefreshToken: "consumer-refresh",
			},
			Basic:        &apiapi.BasicAuthCredentials{Username: "idp-user", Password: "idp-pass"},
			Scopes:       []string{"read"},
			GrantType:    apiapi.GrantTypePassword,
			TokenRequest: apiapi.TokenRequestClientSecretPost,
		}}))
	})

	It("maps subscriber Basic Auth", func() {
		mapped := mapSubscriberSecurityToApiSecurity(&rover.SubscriberSecurity{M2M: &rover.SubscriberMachine2MachineAuthentication{
			Basic: &rover.BasicAuthCredentials{Username: "backend-user", Password: "backend-pass"},
		}})

		Expect(mapped).To(Equal(&apiapi.SubscriberSecurity{M2M: &apiapi.SubscriberMachine2MachineAuthentication{
			Basic: &apiapi.BasicAuthCredentials{Username: "backend-user", Password: "backend-pass"},
		}}))
	})
})
