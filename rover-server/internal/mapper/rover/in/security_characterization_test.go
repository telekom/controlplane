// Copyright 2026 Deutsche Telekom IT GmbH
//
// SPDX-License-Identifier: Apache-2.0

package in

import (
	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	roverv1 "github.com/telekom/controlplane/rover/api/v1"
	"k8s.io/utils/ptr"

	"github.com/telekom/controlplane/rover-server/internal/api"
)

func oauth2Security(oauth2 api.Oauth2) api.Security {
	security := api.Security{}
	Expect(security.FromOauth2(oauth2)).To(Succeed())
	return security
}

func basicAuthSecurity(basic api.BasicAuth) api.Security {
	security := api.Security{}
	Expect(security.FromBasicAuth(basic)).To(Succeed())
	return security
}

func apiExposureOauth2Security(oauth2 api.Oauth2) api.ApiExposureSecurity {
	oauth2.Type = api.Oauth2TypeOauth2
	security := api.ApiExposureSecurity{}
	Expect(security.FromOauth2(oauth2)).To(Succeed())
	return security
}

func apiSubscriptionOauth2Security(oauth2 api.Oauth2) api.ApiSubscriptionSecurity {
	oauth2.Type = api.Oauth2TypeOauth2
	security := api.ApiSubscriptionSecurity{}
	Expect(security.FromOauth2(oauth2)).To(Succeed())
	return security
}

var _ = Describe("Security characterization (In)", func() {
	Context("API exposure", func() {
		It("maps platform-token scopes and claims together", func() {
			out := mapApiExposure(api.ApiExposure{Security: apiExposureOauth2Security(api.Oauth2{
				Scopes: []string{"read"},
				Claims: api.Claims{Aud: api.Claim{Value: "my-audience"}},
			})})

			Expect(out.Security).To(Equal(&roverv1.Security{M2M: &roverv1.Machine2MachineAuthentication{
				Scopes: []string{"read"},
				Claims: &roverv1.Claims{Aud: &roverv1.Claim{Value: "my-audience"}},
			}}))
		})

		It("maps outbound OAuth2 with client, password credentials, scopes and claims", func() {
			out := mapApiExposure(api.ApiExposure{Security: apiExposureOauth2Security(api.Oauth2{
				TokenEndpoint: "https://idp.example.com/token",
				TokenRequest:  "body",
				GrantType:     "password",
				ClientId:      "provider-id",
				ClientSecret:  "provider-secret",
				ClientKey:     "provider-key",
				RefreshToken:  "provider-refresh",
				Username:      "idp-user",
				Password:      "idp-pass",
				Scopes:        []string{"read"},
				Claims:        api.Claims{Aud: api.Claim{ValueFrom: api.BASEPATH}},
			})})

			Expect(out.Security).To(Equal(&roverv1.Security{M2M: &roverv1.Machine2MachineAuthentication{
				ExternalIDP: &roverv1.ExternalIdentityProvider{
					TokenEndpoint: "https://idp.example.com/token",
					TokenRequest:  roverv1.TokenRequestClientSecretPost,
					GrantType:     roverv1.GrantTypePassword,
					Client: &roverv1.OAuth2ClientCredentials{
						ClientId:     "provider-id",
						ClientSecret: "provider-secret",
						ClientKey:    "provider-key",
						RefreshToken: "provider-refresh",
					},
					Basic: &roverv1.BasicAuthCredentials{Username: "idp-user", Password: "idp-pass"},
				},
				Scopes: []string{"read"},
				Claims: &roverv1.Claims{Aud: &roverv1.Claim{ValueFrom: roverv1.ClaimValueFromBasePath}},
			}}))
		})

		It("ignores client credentials without a token endpoint", func() {
			out := mapApiExposure(api.ApiExposure{Security: apiExposureOauth2Security(api.Oauth2{
				ClientId:     "provider-id",
				ClientSecret: "provider-secret",
			})})

			Expect(out.Security).To(BeNil())
		})

		It("maps standalone externalInboundIdentityProviders without a security type", func() {
			out := mapApiExposure(api.ApiExposure{Security: api.ApiExposureSecurity{
				ExternalInboundIdentityProviders: &api.ExposureExternalInboundIdentityProviders{
					Allowed: ptr.To(true),
				},
			}})

			Expect(out.Security).To(Equal(&roverv1.Security{
				ExternalInboundIdentityProviders: &roverv1.ExposureExternalInboundIdentityProviders{
					Allowed: ptr.To(true),
				},
			}))
		})

		It("maps externalInboundIdentityProviders combined with outbound OAuth2", func() {
			sec := apiExposureOauth2Security(api.Oauth2{
				Scopes: []string{"read"},
			})
			sec.ExternalInboundIdentityProviders = &api.ExposureExternalInboundIdentityProviders{
				Allowed: ptr.To(false),
			}

			out := mapApiExposure(api.ApiExposure{Security: sec})

			Expect(out.Security).To(Equal(&roverv1.Security{
				M2M: &roverv1.Machine2MachineAuthentication{
					Scopes: []string{"read"},
				},
				ExternalInboundIdentityProviders: &roverv1.ExposureExternalInboundIdentityProviders{
					Allowed: ptr.To(false),
				},
			}))
		})
	})

	Context("AI exposure", func() {
		It("maps Basic Auth", func() {
			out := mapAiExposure(api.AiExposure{Security: basicAuthSecurity(api.BasicAuth{
				Username: "backend-user", Password: "backend-pass",
			})})

			Expect(out.Security).To(Equal(&roverv1.Security{M2M: &roverv1.Machine2MachineAuthentication{
				Basic: &roverv1.BasicAuthCredentials{Username: "backend-user", Password: "backend-pass"},
			}}))
		})

		It("maps outbound OAuth2 password credentials and scopes", func() {
			out := mapAiExposure(api.AiExposure{Security: oauth2Security(api.Oauth2{
				TokenEndpoint: "https://idp.example.com/token",
				GrantType:     "password",
				ClientId:      "provider-id",
				ClientSecret:  "provider-secret",
				ClientKey:     "provider-key",
				Username:      "idp-user",
				Password:      "idp-pass",
				Scopes:        []string{"read"},
			})})

			Expect(out.Security).To(Equal(&roverv1.Security{M2M: &roverv1.Machine2MachineAuthentication{
				ExternalIDP: &roverv1.ExternalIdentityProvider{
					TokenEndpoint: "https://idp.example.com/token",
					TokenRequest:  roverv1.TokenRequestClientSecretBasic,
					GrantType:     roverv1.GrantTypePassword,
					Client: &roverv1.OAuth2ClientCredentials{
						ClientId:     "provider-id",
						ClientSecret: "provider-secret",
						ClientKey:    "provider-key",
					},
					Basic: &roverv1.BasicAuthCredentials{Username: "idp-user", Password: "idp-pass"},
				},
				Scopes: []string{"read"},
			}}))
		})
	})

	Context("API subscription", func() {
		It("keeps empty OAuth2 security on the platform identity provider", func() {
			out := &roverv1.ApiSubscription{}
			mapSubscriptionSecurity(api.ApiSubscription{Security: apiSubscriptionOauth2Security(api.Oauth2{})}, out)

			Expect(out.Security).To(BeNil())
		})

		It("drops a grant type and token request without credentials or scopes", func() {
			out := &roverv1.ApiSubscription{}
			mapSubscriptionSecurity(api.ApiSubscription{Security: apiSubscriptionOauth2Security(api.Oauth2{
				GrantType: "client_credentials", TokenRequest: "body",
			})}, out)

			Expect(out.Security).To(BeNil())
		})

		It("maps outbound OAuth2 with every subscriber field", func() {
			out := &roverv1.ApiSubscription{}
			mapSubscriptionSecurity(api.ApiSubscription{Security: apiSubscriptionOauth2Security(api.Oauth2{
				ClientId:     "consumer-id",
				ClientSecret: "consumer-secret",
				ClientKey:    "consumer-key",
				RefreshToken: "consumer-refresh",
				Scopes:       []string{"read"},
				GrantType:    "CLIENT_CREDENTIALS",
				TokenRequest: "header",
			})}, out)

			Expect(out.Security).To(Equal(&roverv1.SubscriberSecurity{M2M: &roverv1.SubscriberMachine2MachineAuthentication{
				Client: &roverv1.OAuth2ClientCredentials{
					ClientId:     "consumer-id",
					ClientSecret: "consumer-secret",
					ClientKey:    "consumer-key",
					RefreshToken: "consumer-refresh",
				},
				Scopes:       []string{"read"},
				GrantType:    roverv1.GrantTypeClientCredentials,
				TokenRequest: roverv1.TokenRequestClientSecretBasic,
			}}))
		})

		It("maps standalone externalInboundIdentityProviders without a security type", func() {
			out := &roverv1.ApiSubscription{}
			mapSubscriptionSecurity(api.ApiSubscription{
				BasePath: "/api/v1",
				Security: api.ApiSubscriptionSecurity{
					ExternalInboundIdentityProviders: []api.ExternalInboundIdentityProvider{
						{Name: "partner-a", ClientId: "partner-client-1"},
						{Name: "partner-a-v2", ClientId: "partner-client-1"},
					},
				},
			}, out)

			Expect(out.Security).To(Equal(&roverv1.SubscriberSecurity{
				ExternalInboundIdentityProviders: []roverv1.ExternalInboundIdentityProvider{
					{Name: "partner-a", ClientId: "partner-client-1"},
					{Name: "partner-a-v2", ClientId: "partner-client-1"},
				},
			}))
		})

		It("maps externalInboundIdentityProviders combined with outbound OAuth2", func() {
			sec := apiSubscriptionOauth2Security(api.Oauth2{
				Scopes: []string{"read"},
			})
			sec.ExternalInboundIdentityProviders = []api.ExternalInboundIdentityProvider{
				{Name: "partner-a", ClientId: "partner-client-1"},
			}

			out := &roverv1.ApiSubscription{}
			mapSubscriptionSecurity(api.ApiSubscription{
				BasePath: "/api/v1",
				Security: sec,
			}, out)

			Expect(out.Security).To(Equal(&roverv1.SubscriberSecurity{
				M2M: &roverv1.SubscriberMachine2MachineAuthentication{
					Scopes: []string{"read"},
				},
				ExternalInboundIdentityProviders: []roverv1.ExternalInboundIdentityProvider{
					{Name: "partner-a", ClientId: "partner-client-1"},
				},
			}))
		})
	})

	Context("AI subscription", func() {
		It("maps Basic Auth", func() {
			out := &roverv1.AgenticSubscription{}
			mapAiSubscriptionSecurity(api.AiSubscription{Security: basicAuthSecurity(api.BasicAuth{
				Username: "backend-user", Password: "backend-pass",
			})}, out)

			Expect(out.Security).To(Equal(&roverv1.SubscriberSecurity{M2M: &roverv1.SubscriberMachine2MachineAuthentication{
				Basic: &roverv1.BasicAuthCredentials{Username: "backend-user", Password: "backend-pass"},
			}}))
		})

		It("maps platform-token scopes only", func() {
			out := &roverv1.AgenticSubscription{}
			mapAiSubscriptionSecurity(api.AiSubscription{Security: oauth2Security(api.Oauth2{
				Scopes: []string{"read", "write"},
			})}, out)

			Expect(out.Security).To(Equal(&roverv1.SubscriberSecurity{M2M: &roverv1.SubscriberMachine2MachineAuthentication{
				Scopes: []string{"read", "write"},
			}}))
		})

		It("maps outbound OAuth2 client and password credentials with a grant type", func() {
			out := &roverv1.AgenticSubscription{}
			mapAiSubscriptionSecurity(api.AiSubscription{Security: oauth2Security(api.Oauth2{
				ClientId:     "consumer-id",
				ClientSecret: "consumer-secret",
				ClientKey:    "consumer-key",
				Username:     "idp-user",
				Password:     "idp-pass",
				GrantType:    "PASSWORD",
			})}, out)

			Expect(out.Security).To(Equal(&roverv1.SubscriberSecurity{M2M: &roverv1.SubscriberMachine2MachineAuthentication{
				Client: &roverv1.OAuth2ClientCredentials{
					ClientId:     "consumer-id",
					ClientSecret: "consumer-secret",
					ClientKey:    "consumer-key",
				},
				Basic:     &roverv1.BasicAuthCredentials{Username: "idp-user", Password: "idp-pass"},
				GrantType: roverv1.GrantTypePassword,
			}}))
		})
	})
})
