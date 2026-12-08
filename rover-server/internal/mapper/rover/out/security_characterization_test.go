// Copyright 2026 Deutsche Telekom IT GmbH
//
// SPDX-License-Identifier: Apache-2.0

package out

import (
	"encoding/json"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	roverv1 "github.com/telekom/controlplane/rover/api/v1"
	"k8s.io/utils/ptr"

	"github.com/telekom/controlplane/rover-server/internal/api"
	"github.com/telekom/controlplane/rover-server/internal/mapper/rover/in"
)

var _ = Describe("Security characterization (Out)", func() {
	Context("API exposure", func() {
		It("maps outbound OAuth2 with a client_secret_post token request and no grant type", func() {
			output := &api.ApiExposure{}
			Expect(mapExposureSecurity(&roverv1.ApiExposure{Security: &roverv1.Security{
				M2M: &roverv1.Machine2MachineAuthentication{
					ExternalIDP: &roverv1.ExternalIdentityProvider{
						TokenEndpoint: "https://idp.example.com/token",
						TokenRequest:  roverv1.TokenRequestClientSecretPost,
						Client:        &roverv1.OAuth2ClientCredentials{ClientId: "provider-id", ClientSecret: "provider-secret"},
					},
				},
			}}, output)).To(Succeed())

			oauth2, err := output.Security.AsOauth2()
			Expect(err).NotTo(HaveOccurred())
			Expect(oauth2.TokenEndpoint).To(Equal("https://idp.example.com/token"))
			Expect(oauth2.TokenRequest).To(Equal(api.Oauth2TokenRequest("body")))
			Expect(oauth2.GrantType).To(BeEmpty())
			Expect(oauth2.ClientId).To(Equal("provider-id"))
			Expect(oauth2.ClientSecret).To(Equal("provider-secret"))
		})

		It("reads back Basic Auth when Basic is set alongside scopes", func() {
			output := &api.ApiExposure{}
			Expect(mapExposureSecurity(&roverv1.ApiExposure{Security: &roverv1.Security{
				M2M: &roverv1.Machine2MachineAuthentication{
					Basic:  &roverv1.BasicAuthCredentials{Username: "backend-user", Password: "backend-pass"},
					Scopes: []string{"read"},
				},
			}}, output)).To(Succeed())

			discriminator, err := output.Security.Discriminator()
			Expect(err).NotTo(HaveOccurred())
			Expect(discriminator).To(Equal("basicAuth"))
			basic, err := output.Security.AsBasicAuth()
			Expect(err).NotTo(HaveOccurred())
			Expect(basic.Username).To(Equal("backend-user"))
			Expect(basic.Password).To(Equal("backend-pass"))
		})

		It("leaves security unset for an empty M2M block", func() {
			output := &api.ApiExposure{}
			Expect(mapExposureSecurity(&roverv1.ApiExposure{Security: &roverv1.Security{
				M2M: &roverv1.Machine2MachineAuthentication{},
			}}, output)).To(Succeed())

			Expect(output.Security).To(BeZero())
		})
	})

	Context("AI exposure", func() {
		It("maps Basic Auth", func() {
			output, err := mapAiExposure(&roverv1.AgenticExposure{Security: &roverv1.Security{
				M2M: &roverv1.Machine2MachineAuthentication{
					Basic: &roverv1.BasicAuthCredentials{Username: "backend-user", Password: "backend-pass"},
				},
			}})
			Expect(err).NotTo(HaveOccurred())

			basic, err := output.Security.AsBasicAuth()
			Expect(err).NotTo(HaveOccurred())
			Expect(basic.Username).To(Equal("backend-user"))
			Expect(basic.Password).To(Equal("backend-pass"))
		})

		It("maps outbound OAuth2 through an external IdP", func() {
			output, err := mapAiExposure(&roverv1.AgenticExposure{Security: &roverv1.Security{
				M2M: &roverv1.Machine2MachineAuthentication{
					ExternalIDP: &roverv1.ExternalIdentityProvider{
						TokenEndpoint: "https://idp.example.com/token",
						TokenRequest:  roverv1.TokenRequestClientSecretBasic,
						GrantType:     roverv1.GrantTypePassword,
						Client: &roverv1.OAuth2ClientCredentials{
							ClientId: "provider-id", ClientSecret: "provider-secret", ClientKey: "provider-key",
						},
						Basic: &roverv1.BasicAuthCredentials{Username: "idp-user", Password: "idp-pass"},
					},
					Scopes: []string{"read"},
				},
			}})
			Expect(err).NotTo(HaveOccurred())

			oauth2, err := output.Security.AsOauth2()
			Expect(err).NotTo(HaveOccurred())
			Expect(oauth2.TokenEndpoint).To(Equal("https://idp.example.com/token"))
			Expect(oauth2.TokenRequest).To(Equal(api.Oauth2TokenRequest("header")))
			Expect(oauth2.GrantType).To(Equal(api.GrantType("password")))
			Expect(oauth2.ClientId).To(Equal("provider-id"))
			Expect(oauth2.ClientSecret).To(Equal("provider-secret"))
			Expect(oauth2.ClientKey).To(Equal("provider-key"))
			Expect(oauth2.Username).To(Equal("idp-user"))
			Expect(oauth2.Password).To(Equal("idp-pass"))
			Expect(oauth2.Scopes).To(Equal([]string{"read"}))
		})

		It("maps platform-token scopes only", func() {
			output, err := mapAiExposure(&roverv1.AgenticExposure{Security: &roverv1.Security{
				M2M: &roverv1.Machine2MachineAuthentication{Scopes: []string{"read", "write"}},
			}})
			Expect(err).NotTo(HaveOccurred())

			oauth2, err := output.Security.AsOauth2()
			Expect(err).NotTo(HaveOccurred())
			Expect(oauth2.Scopes).To(Equal([]string{"read", "write"}))
			Expect(oauth2.TokenEndpoint).To(BeEmpty())
		})
	})

	Context("API subscription", func() {
		It("leaves security unset for an empty M2M block", func() {
			output := &api.ApiSubscription{}
			Expect(mapSubscriptionSecurity(&roverv1.ApiSubscription{Security: &roverv1.SubscriberSecurity{
				M2M: &roverv1.SubscriberMachine2MachineAuthentication{},
			}}, output)).To(Succeed())

			Expect(output.Security).To(BeZero())
		})

		It("reads username/password with scopes as OAuth2", func() {
			output := &api.ApiSubscription{}
			Expect(mapSubscriptionSecurity(&roverv1.ApiSubscription{Security: &roverv1.SubscriberSecurity{
				M2M: &roverv1.SubscriberMachine2MachineAuthentication{
					Basic:  &roverv1.BasicAuthCredentials{Username: "idp-user", Password: "idp-pass"},
					Scopes: []string{"read"},
				},
			}}, output)).To(Succeed())

			discriminator, err := output.Security.Discriminator()
			Expect(err).NotTo(HaveOccurred())
			Expect(discriminator).To(Equal("oauth2"))
			oauth2, err := output.Security.AsOauth2()
			Expect(err).NotTo(HaveOccurred())
			Expect(oauth2.Username).To(Equal("idp-user"))
			Expect(oauth2.Password).To(Equal("idp-pass"))
			Expect(oauth2.Scopes).To(Equal([]string{"read"}))
		})
	})

	DescribeTable("round-trips API exposure security through the rover-server API",
		func(security *roverv1.Security) {
			original := &roverv1.Rover{Spec: roverv1.RoverSpec{Exposures: []roverv1.Exposure{
				{Api: &roverv1.ApiExposure{
					BasePath:  "/api",
					Upstreams: []roverv1.Upstream{{URL: "https://upstream.example.com"}},
					Security:  security.DeepCopy(),
				}},
			}}}

			response := &api.Rover{}
			Expect(MapRover(original, response)).To(Succeed())
			reapplied := &roverv1.Rover{}
			Expect(in.MapRover(response, reapplied)).To(Succeed())

			Expect(reapplied.Spec.Exposures).To(HaveLen(1))
			Expect(reapplied.Spec.Exposures[0].Api.Security).To(Equal(security))
		},
		Entry("platform-token scopes", &roverv1.Security{M2M: &roverv1.Machine2MachineAuthentication{
			Scopes: []string{"read", "write"},
		}}),
		Entry("platform-token claims", &roverv1.Security{M2M: &roverv1.Machine2MachineAuthentication{
			Claims: &roverv1.Claims{Aud: &roverv1.Claim{ValueFrom: roverv1.ClaimValueFromProviderClientId}},
		}}),
		Entry("platform-token scopes and literal claim", &roverv1.Security{M2M: &roverv1.Machine2MachineAuthentication{
			Scopes: []string{"read"},
			Claims: &roverv1.Claims{Aud: &roverv1.Claim{Value: "my-audience"}},
		}}),
		Entry("outbound OAuth2 client credentials", &roverv1.Security{M2M: &roverv1.Machine2MachineAuthentication{
			ExternalIDP: &roverv1.ExternalIdentityProvider{
				TokenEndpoint: "https://idp.example.com/token",
				TokenRequest:  roverv1.TokenRequestClientSecretPost,
				GrantType:     roverv1.GrantTypeClientCredentials,
				Client: &roverv1.OAuth2ClientCredentials{
					ClientId: "provider-id", ClientSecret: "provider-secret", ClientKey: "provider-key", RefreshToken: "provider-refresh",
				},
			},
			Scopes: []string{"read"},
		}}),
		Entry("outbound OAuth2 password grant", &roverv1.Security{M2M: &roverv1.Machine2MachineAuthentication{
			ExternalIDP: &roverv1.ExternalIdentityProvider{
				TokenEndpoint: "https://idp.example.com/token",
				TokenRequest:  roverv1.TokenRequestClientSecretBasic,
				GrantType:     roverv1.GrantTypePassword,
				Basic:         &roverv1.BasicAuthCredentials{Username: "idp-user", Password: "idp-pass"},
			},
		}}),
		Entry("Basic Auth", &roverv1.Security{M2M: &roverv1.Machine2MachineAuthentication{
			Basic: &roverv1.BasicAuthCredentials{Username: "backend-user", Password: "backend-pass"},
		}}),
		Entry("standalone externalInboundIdentityProviders allowed true", &roverv1.Security{
			ExternalInboundIdentityProviders: &roverv1.ExposureExternalInboundIdentityProviders{Allowed: ptr.To(true)},
		}),
		Entry("standalone externalInboundIdentityProviders allowed false", &roverv1.Security{
			ExternalInboundIdentityProviders: &roverv1.ExposureExternalInboundIdentityProviders{Allowed: ptr.To(false)},
		}),
		Entry("externalInboundIdentityProviders combined with OAuth2 scopes", &roverv1.Security{
			M2M: &roverv1.Machine2MachineAuthentication{
				Scopes: []string{"read"},
			},
			ExternalInboundIdentityProviders: &roverv1.ExposureExternalInboundIdentityProviders{Allowed: ptr.To(true)},
		}),
		Entry("externalInboundIdentityProviders combined with Basic Auth", &roverv1.Security{
			M2M: &roverv1.Machine2MachineAuthentication{
				Basic: &roverv1.BasicAuthCredentials{Username: "backend-user", Password: "backend-pass"},
			},
			ExternalInboundIdentityProviders: &roverv1.ExposureExternalInboundIdentityProviders{Allowed: ptr.To(true)},
		}),
	)

	DescribeTable("round-trips API subscription security through the rover-server API",
		func(security *roverv1.SubscriberSecurity, expectStandalone bool) {
			original := &roverv1.Rover{Spec: roverv1.RoverSpec{Subscriptions: []roverv1.Subscription{
				{Api: &roverv1.ApiSubscription{
					BasePath: "/api/v1",
					Security: security.DeepCopy(),
				}},
			}}}

			response := &api.Rover{}
			Expect(MapRover(original, response)).To(Succeed())

			raw, err := json.Marshal(response)
			Expect(err).NotTo(HaveOccurred())

			if expectStandalone {
				var parsed map[string]any
				Expect(json.Unmarshal(raw, &parsed)).To(Succeed())
				subs := parsed["subscriptions"].([]any)
				subMap := subs[0].(map[string]any)
				secMap := subMap["security"].(map[string]any)
				Expect(secMap).NotTo(HaveKey("type"))
				Expect(secMap).To(HaveKey("externalInboundIdentityProviders"))
			}

			decoded := &api.Rover{}
			Expect(json.Unmarshal(raw, decoded)).To(Succeed())

			reapplied := &roverv1.Rover{}
			Expect(in.MapRover(decoded, reapplied)).To(Succeed())

			Expect(reapplied.Spec.Subscriptions).To(HaveLen(1))
			Expect(reapplied.Spec.Subscriptions[0].Api.Security).To(Equal(security))
		},
		Entry("standalone externalInboundIdentityProviders",
			&roverv1.SubscriberSecurity{
				ExternalInboundIdentityProviders: []roverv1.ExternalInboundIdentityProvider{
					{Name: "partner-a", ClientId: "partner-client-1"},
					{Name: "partner-a-v2", ClientId: "partner-client-1"},
				},
			},
			true,
		),
		Entry("externalInboundIdentityProviders combined with OAuth2 scopes",
			&roverv1.SubscriberSecurity{
				M2M: &roverv1.SubscriberMachine2MachineAuthentication{
					Scopes: []string{"read"},
				},
				ExternalInboundIdentityProviders: []roverv1.ExternalInboundIdentityProvider{
					{Name: "partner-a", ClientId: "partner-client-1"},
				},
			},
			false,
		),
		Entry("externalInboundIdentityProviders combined with Basic Auth",
			&roverv1.SubscriberSecurity{
				M2M: &roverv1.SubscriberMachine2MachineAuthentication{
					Basic: &roverv1.BasicAuthCredentials{Username: "backend-user", Password: "backend-pass"},
				},
				ExternalInboundIdentityProviders: []roverv1.ExternalInboundIdentityProvider{
					{Name: "partner-a", ClientId: "partner-client-1"},
				},
			},
			false,
		),
	)
})
