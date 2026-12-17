// Copyright 2025 Deutsche Telekom IT GmbH
//
// SPDX-License-Identifier: Apache-2.0

package in

import (
	"encoding/json"

	"github.com/gkampitakis/go-snaps/snaps"
	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	roverv1 "github.com/telekom/controlplane/rover/api/v1"

	"github.com/telekom/controlplane/rover-server/internal/api"
)

var _ = Describe("Subscription Security Mapper", func() {
	Context("mapSubscriptionSecurity", func() {
		DescribeTable("normalizes the subscriber grant type",
			func(grant api.GrantType, expected roverv1.GrantType) {
				input := api.ApiSubscription{BasePath: "/test"}
				input.Security = api.ApiSubscriptionSecurity{}
				Expect(input.Security.FromOauth2(api.Oauth2{
					Type: api.Oauth2TypeOauth2, Username: "testuser", Password: "testpass", Scopes: []string{"read"}, GrantType: grant,
				})).To(Succeed())

				output := &roverv1.ApiSubscription{}
				mapSubscriptionSecurity(input, output)

				Expect(output.Security.M2M.GrantType).To(Equal(expected))
				snaps.MatchSnapshot(GinkgoT(), output.Security)
			},
			Entry("omitted", api.GrantType(""), roverv1.GrantType("")),
			Entry("uppercase", api.PASSWORD, roverv1.GrantTypePassword),
			Entry("lowercase", api.RefreshToken, roverv1.GrantTypeRefreshToken),
		)

		DescribeTable("maps the subscriber token request method without a default",
			func(tokenRequest api.Oauth2TokenRequest, expected roverv1.TokenRequestMethod) {
				oauth2 := api.Oauth2{
					Type: api.Oauth2TypeOauth2, ClientId: "client-id", ClientSecret: "client-secret", TokenRequest: tokenRequest,
				}
				input := api.ApiSubscription{BasePath: "/test"}
				input.Security = api.ApiSubscriptionSecurity{}
				Expect(input.Security.FromOauth2(oauth2)).To(Succeed())

				output := &roverv1.ApiSubscription{}
				mapSubscriptionSecurity(input, output)
				Expect(output.Security.M2M.TokenRequest).To(Equal(expected))

				aiSecurity := api.Security{}
				Expect(aiSecurity.FromOauth2(oauth2)).To(Succeed())
				aiInput := api.AiSubscription{BasePath: "/test", Security: aiSecurity}
				aiOutput := &roverv1.AgenticSubscription{}
				mapAiSubscriptionSecurity(aiInput, aiOutput)
				Expect(aiOutput.Security.M2M.TokenRequest).To(Equal(expected))
			},
			Entry("omitted", api.Oauth2TokenRequest(""), roverv1.TokenRequestMethod("")),
			Entry("uppercase BODY", api.Oauth2TokenRequestBODY, roverv1.TokenRequestClientSecretPost),
			Entry("lowercase body", api.Oauth2TokenRequestBody, roverv1.TokenRequestClientSecretPost),
			Entry("uppercase HEADER", api.Oauth2TokenRequestHEADER, roverv1.TokenRequestClientSecretBasic),
			Entry("lowercase header", api.Oauth2TokenRequestHeader, roverv1.TokenRequestClientSecretBasic),
		)

		It("must map BasicAuth security correctly", func() {
			// Given
			input := api.ApiSubscription{
				BasePath: "/test",
			}
			basicAuth := api.BasicAuth{
				Type:     api.BasicAuthTypeBasicAuth,
				Username: "testuser",
				Password: "testpass",
			}
			input.Security = api.ApiSubscriptionSecurity{}
			err := input.Security.FromBasicAuth(basicAuth)
			Expect(err).To(BeNil())

			output := &roverv1.ApiSubscription{}

			// When
			mapSubscriptionSecurity(input, output)

			// Then
			Expect(output.Security).ToNot(BeNil())
			Expect(output.Security.M2M).ToNot(BeNil())
			Expect(output.Security.M2M.Basic).ToNot(BeNil())
			Expect(output.Security.M2M.Basic.Username).To(Equal("testuser"))
			Expect(output.Security.M2M.Basic.Password).To(Equal("testpass"))
			snaps.MatchSnapshot(GinkgoT(), output.Security)
		})

		It("must map OAuth2 client credentials correctly", func() {
			// Given
			input := api.ApiSubscription{
				BasePath: "/test",
			}
			oauth2 := api.Oauth2{
				Type:         api.Oauth2TypeOauth2,
				ClientId:     "client-id",
				ClientSecret: "client-secret",
				ClientKey:    "client-key",
				RefreshToken: "refreshToken",
			}
			input.Security = api.ApiSubscriptionSecurity{}
			err := input.Security.FromOauth2(oauth2)
			Expect(err).To(BeNil())

			output := &roverv1.ApiSubscription{}

			// When
			mapSubscriptionSecurity(input, output)

			// Then
			Expect(output.Security).ToNot(BeNil())
			Expect(output.Security.M2M).ToNot(BeNil())
			Expect(output.Security.M2M.Client).ToNot(BeNil())
			Expect(output.Security.M2M.Client.ClientId).To(Equal("client-id"))
			Expect(output.Security.M2M.Client.ClientSecret).To(Equal("client-secret"))
			Expect(output.Security.M2M.Client.ClientKey).To(Equal("client-key"))
			Expect(output.Security.M2M.Client.RefreshToken).To(Equal("refreshToken"))
			snaps.MatchSnapshot(GinkgoT(), output.Security)
		})

		It("must map OAuth2 username/password correctly", func() {
			// Given
			input := api.ApiSubscription{
				BasePath: "/test",
			}
			oauth2 := api.Oauth2{
				Type:     api.Oauth2TypeOauth2,
				Username: "testuser",
				Password: "testpass",
			}
			input.Security = api.ApiSubscriptionSecurity{}
			err := input.Security.FromOauth2(oauth2)
			Expect(err).To(BeNil())

			output := &roverv1.ApiSubscription{}

			// When
			mapSubscriptionSecurity(input, output)

			// Then
			Expect(output.Security).ToNot(BeNil())
			Expect(output.Security.M2M).ToNot(BeNil())
			Expect(output.Security.M2M.Basic).ToNot(BeNil())
			Expect(output.Security.M2M.Basic.Username).To(Equal("testuser"))
			Expect(output.Security.M2M.Basic.Password).To(Equal("testpass"))
			snaps.MatchSnapshot(GinkgoT(), output.Security)
		})

		It("must map OAuth2 scopes correctly", func() {
			// Given
			input := api.ApiSubscription{
				BasePath: "/test",
			}
			oauth2 := api.Oauth2{
				Type:   api.Oauth2TypeOauth2,
				Scopes: []string{"read", "write"},
			}
			input.Security = api.ApiSubscriptionSecurity{}
			err := input.Security.FromOauth2(oauth2)
			Expect(err).To(BeNil())

			output := &roverv1.ApiSubscription{}

			// When
			mapSubscriptionSecurity(input, output)

			// Then
			Expect(output.Security).ToNot(BeNil())
			Expect(output.Security.M2M).ToNot(BeNil())
			Expect(output.Security.M2M.Scopes).To(ContainElements("read", "write"))
			snaps.MatchSnapshot(GinkgoT(), output.Security)
		})

		It("must handle invalid security discriminator", func() {
			// Given
			input := api.ApiSubscription{
				BasePath: "/test",
			}
			Expect(json.Unmarshal([]byte(`{"type":123}`), &input.Security)).To(Succeed())
			_, err := input.Security.Discriminator()
			Expect(err).To(HaveOccurred())

			output := &roverv1.ApiSubscription{}

			// When
			mapSubscriptionSecurity(input, output)

			// Then
			Expect(output.Security).To(BeNil()) // Should not set security when there's an error
		})

		It("must handle nil security", func() {
			// Given
			input := api.ApiSubscription{
				BasePath: "/test",
			}
			// Security is not set

			output := &roverv1.ApiSubscription{}

			// When
			mapSubscriptionSecurity(input, output)

			// Then
			Expect(output.Security).To(BeNil()) // Should not set security when it's nil
		})

		It("must map combined OAuth2 configuration correctly", func() {
			// Given
			input := api.ApiSubscription{
				BasePath: "/test",
			}
			oauth2 := api.Oauth2{
				Type:         api.Oauth2TypeOauth2,
				ClientId:     "client-id",
				ClientSecret: "client-secret",
				Scopes:       []string{"read", "write"},
			}
			input.Security = api.ApiSubscriptionSecurity{}
			err := input.Security.FromOauth2(oauth2)
			Expect(err).To(BeNil())

			output := &roverv1.ApiSubscription{}

			// When
			mapSubscriptionSecurity(input, output)

			// Then
			Expect(output.Security).ToNot(BeNil())
			Expect(output.Security.M2M).ToNot(BeNil())
			Expect(output.Security.M2M.Client).ToNot(BeNil())
			Expect(output.Security.M2M.Client.ClientId).To(Equal("client-id"))
			Expect(output.Security.M2M.Scopes).To(ContainElements("read", "write"))
			snaps.MatchSnapshot(GinkgoT(), output.Security)
		})

		It("must map password-grant credentials with client authentication and scopes", func() {
			input := api.ApiSubscription{
				BasePath: "/orders/v1",
			}
			oauth2 := api.Oauth2{
				Type:         api.Oauth2TypeOauth2,
				ClientId:     "test-client",
				ClientSecret: "test-client-secret",
				Username:     "test-user",
				Password:     "test-user-password",
				Scopes:       []string{"orders.read", "orders.write"},
			}
			input.Security = api.ApiSubscriptionSecurity{}
			Expect(input.Security.FromOauth2(oauth2)).To(Succeed())

			output := &roverv1.ApiSubscription{}
			mapSubscriptionSecurity(input, output)

			Expect(output.Security).NotTo(BeNil())
			Expect(output.Security.M2M).NotTo(BeNil())
			Expect(output.Security.M2M.Client).To(Equal(&roverv1.OAuth2ClientCredentials{
				ClientId:     "test-client",
				ClientSecret: "test-client-secret",
			}))
			Expect(output.Security.M2M.Basic).To(Equal(&roverv1.BasicAuthCredentials{
				Username: "test-user",
				Password: "test-user-password",
			}))
			Expect(output.Security.M2M.Scopes).To(Equal([]string{"orders.read", "orders.write"}))
		})
	})
})
