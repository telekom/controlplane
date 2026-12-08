// Copyright 2025 Deutsche Telekom IT GmbH
//
// SPDX-License-Identifier: Apache-2.0

package in

import (
	"encoding/json"
	"strings"

	"github.com/pkg/errors"
	roverv1 "github.com/telekom/controlplane/rover/api/v1"
	apiextensionsv1 "k8s.io/apiextensions-apiserver/pkg/apis/apiextensions/v1"

	"github.com/telekom/controlplane/common-server/pkg/problems"
	"github.com/telekom/controlplane/rover-server/internal/api"
)

// validateSubscription rejects subscription input that carries provider-only
// fields. Claims are honored only on API exposure security; a subscription that
// sends them is a client error (they would otherwise be silently dropped during
// mapping).
func validateSubscription(in *api.Subscription) error {
	subType, err := in.Discriminator()
	if err != nil {
		return errors.Wrap(err, "failed to get subscription type")
	}

	var (
		secType string
		oauth2  api.Oauth2
	)
	switch subType {
	case "api":
		apiSub, err := in.AsApiSubscription()
		if err != nil {
			return errors.Wrap(err, "failed to convert to ApiSubscription")
		}
		secType, err = apiSub.Security.Discriminator()
		if err != nil {
			return nil
		}
		if secType == "oauth2" {
			oauth2, err = apiSub.Security.AsOauth2()
			if err != nil {
				return nil
			}
		}
	case "ai":
		aiSub, err := in.AsAiSubscription()
		if err != nil {
			return errors.Wrap(err, "failed to convert to AiSubscription")
		}
		secType, err = aiSub.Security.Discriminator()
		if err != nil {
			return nil
		}
		if secType == "oauth2" {
			oauth2, err = aiSub.Security.AsOauth2()
			if err != nil {
				return nil
			}
		}
	default:
		return nil
	}

	if secType == "oauth2" && oauth2.Claims != (api.Claims{}) {
		return problems.ValidationError("security.claims",
			"claims are only supported on API exposure security, not on subscription security")
	}

	return nil
}

func mapSubscription(in *api.Subscription, out *roverv1.Subscription) error {
	subType, err := in.Discriminator()
	if err != nil {
		return errors.Wrap(err, "failed to get subscription type")
	}
	switch subType {
	case "api":
		apiSub, err := in.AsApiSubscription()
		if err != nil {
			return errors.Wrap(err, "failed to convert to ApiSubscription")
		}
		out.Api = mapApiSubscription(apiSub)

	case "event":
		eventSub, err := in.AsEventSubscription()
		if err != nil {
			return errors.Wrap(err, "failed to convert to EventSubscription")
		}

		out.Event = mapEventSubscription(eventSub)

	case "ai":
		aiSub, err := in.AsAiSubscription()
		if err != nil {
			return errors.Wrap(err, "failed to convert to AiSubscription")
		}

		out.Agentic = mapAiSubscription(aiSub)

	case "file":
		fileSub, err := in.AsFileSubscription()
		if err != nil {
			return errors.Wrap(err, "failed to convert to FileSubscription")
		}

		out.File = mapFileSubscription(fileSub)

	default:
		return errors.Errorf("unknown subscription type: %s", subType)

	}

	return nil
}

func mapFileSubscription(in api.FileSubscription) *roverv1.FileSubscription {
	return &roverv1.FileSubscription{
		FileType: in.FileType,
		SFTP: &roverv1.FileSFTP{
			PublicKeys: mapPublicKeys(in.PublicKeys),
		},
	}
}

func mapApiSubscription(in api.ApiSubscription) *roverv1.ApiSubscription {
	out := &roverv1.ApiSubscription{}
	out.BasePath = in.BasePath
	out.Organization = ""

	mapSubscriptionSecurity(in, out)
	mapSubscriptionTransformation(in, out)

	return out
}

func mapSubscriptionSecurity(in api.ApiSubscription, out *roverv1.ApiSubscription) {
	m2mSecurity := &roverv1.SubscriberMachine2MachineAuthentication{}

	if secType, err := in.Security.Discriminator(); err == nil {
		switch secType {
		case "basicAuth":
			if basicAuth, err := in.Security.AsBasicAuth(); err == nil {
				m2mSecurity.Basic = &roverv1.BasicAuthCredentials{
					Username: basicAuth.Username,
					Password: basicAuth.Password,
				}
			}
		case "oauth2":
			if oauth2, err := in.Security.AsOauth2(); err == nil {
				if oauth2.ClientId != "" {
					m2mSecurity.Client = &roverv1.OAuth2ClientCredentials{
						ClientId:     oauth2.ClientId,
						ClientSecret: oauth2.ClientSecret,
						ClientKey:    oauth2.ClientKey,
						RefreshToken: oauth2.RefreshToken,
					}
				}
				if oauth2.Username != "" {
					m2mSecurity.Basic = &roverv1.BasicAuthCredentials{
						Username: oauth2.Username,
						Password: oauth2.Password,
					}
				}

				m2mSecurity.Scopes = oauth2.Scopes
				// for subscriber it is optional, and no default value should be set
				m2mSecurity.GrantType = roverv1.GrantType(strings.ToLower(string(oauth2.GrantType)))
				m2mSecurity.TokenRequest = subscriberTokenRequestAPIToCRD(oauth2.TokenRequest)
			}
		}
	}

	var extInbound []roverv1.ExternalInboundIdentityProvider
	if len(in.Security.ExternalInboundIdentityProviders) > 0 {
		extInbound = make([]roverv1.ExternalInboundIdentityProvider, len(in.Security.ExternalInboundIdentityProviders))
		for i, idp := range in.Security.ExternalInboundIdentityProviders {
			extInbound[i] = roverv1.ExternalInboundIdentityProvider{
				Name:     idp.Name,
				ClientId: idp.ClientId,
			}
		}
	}

	hasM2M := m2mSecurity.Basic != nil || m2mSecurity.Client != nil || m2mSecurity.Scopes != nil
	if hasM2M || len(extInbound) > 0 {
		out.Security = &roverv1.SubscriberSecurity{
			ExternalInboundIdentityProviders: extInbound,
		}
		if hasM2M {
			out.Security.M2M = m2mSecurity
		}
	}
}

func mapSubscriptionTransformation(in api.ApiSubscription, out *roverv1.ApiSubscription) {}

func mapEventSubscription(in api.EventSubscription) *roverv1.EventSubscription {
	out := &roverv1.EventSubscription{
		EventType: in.EventType,
	}

	// Map delivery configuration
	out.Delivery = roverv1.EventDelivery{
		Type:    FuzzyMatchEventDeliveryType(in.DeliveryType),
		Payload: FuzzyMatchEventPayloadType(in.PayloadType),
	}
	if in.Callback != "" {
		out.Delivery.Callback = in.Callback
	}
	if in.EventRetentionTime != "" {
		out.Delivery.EventRetentionTime = in.EventRetentionTime
	}
	if in.CircuitBreakerOptOut {
		out.Delivery.CircuitBreakerOptOut = in.CircuitBreakerOptOut
	}
	if in.RetryableStatusCodes != nil {
		out.Delivery.RetryableStatusCodes = in.RetryableStatusCodes
	}
	if in.RedeliveriesPerSecond != 0 {
		redeliveries := in.RedeliveriesPerSecond
		out.Delivery.RedeliveriesPerSecond = &redeliveries
	}
	if in.EnforceGetHttpRequestMethodForHealthCheck {
		out.Delivery.EnforceGetHttpRequestMethodForHealthCheck = in.EnforceGetHttpRequestMethodForHealthCheck
	}

	// Map trigger
	if in.Trigger.ResponseFilter != nil || in.Trigger.SelectionFilter != nil || in.Trigger.AdvancedSelectionFilter != nil {
		out.Trigger = mapEventTriggerForSubscription(in.Trigger)
	}

	// Map scopes
	if in.Scopes != nil {
		out.Scopes = in.Scopes
	}

	return out
}

func mapEventTriggerForSubscription(in api.EventTrigger) *roverv1.EventTrigger {
	out := &roverv1.EventTrigger{}

	if in.ResponseFilter != nil {
		out.ResponseFilter = &roverv1.EventResponseFilter{
			Paths: in.ResponseFilter,
			Mode:  FuzzyMatchEventResponseFilterMode(string(in.ResponseFilterMode)),
		}
	}

	if in.SelectionFilter != nil || in.AdvancedSelectionFilter != nil {
		out.SelectionFilter = &roverv1.EventSelectionFilter{}
		if in.SelectionFilter != nil {
			out.SelectionFilter.Attributes = in.SelectionFilter
		}
		if in.AdvancedSelectionFilter != nil {
			jsonBytes, err := json.Marshal(in.AdvancedSelectionFilter)
			if err == nil {
				out.SelectionFilter.Expression = &apiextensionsv1.JSON{Raw: jsonBytes}
			}
		}
	}

	return out
}

func mapAiSubscription(in api.AiSubscription) *roverv1.AgenticSubscription {
	out := &roverv1.AgenticSubscription{}
	out.BasePath = in.BasePath

	mapAiSubscriptionSecurity(in, out)

	if len(in.Failover.Zones) > 0 {
		out.Traffic.Failover = &roverv1.SubscriberFailover{
			Enabled: true,
		}
	}

	return out
}

func mapAiSubscriptionSecurity(in api.AiSubscription, out *roverv1.AgenticSubscription) {
	m2mSecurity := &roverv1.SubscriberMachine2MachineAuthentication{}

	secType, err := in.Security.Discriminator()
	if err != nil {
		return
	}

	switch secType {
	case "basicAuth":
		basicAuth, err := in.Security.AsBasicAuth()
		if err != nil {
			return
		}
		m2mSecurity.Basic = &roverv1.BasicAuthCredentials{
			Username: basicAuth.Username,
			Password: basicAuth.Password,
		}
	case "oauth2":
		oauth2, err := in.Security.AsOauth2()
		if err != nil {
			return
		}
		if oauth2.ClientId != "" {
			m2mSecurity.Client = &roverv1.OAuth2ClientCredentials{
				ClientId:     oauth2.ClientId,
				ClientSecret: oauth2.ClientSecret,
				ClientKey:    oauth2.ClientKey,
			}
		}
		if oauth2.Username != "" {
			m2mSecurity.Basic = &roverv1.BasicAuthCredentials{
				Username: oauth2.Username,
				Password: oauth2.Password,
			}
		}

		m2mSecurity.Scopes = oauth2.Scopes
		if oauth2.GrantType != "" {
			m2mSecurity.GrantType = roverv1.GrantType(strings.ToLower(string(oauth2.GrantType)))
		}
		m2mSecurity.TokenRequest = subscriberTokenRequestAPIToCRD(oauth2.TokenRequest)
	}

	if m2mSecurity.Basic != nil || m2mSecurity.Client != nil || m2mSecurity.Scopes != nil {
		out.Security = &roverv1.SubscriberSecurity{
			M2M: m2mSecurity,
		}
	}
}

// subscriberTokenRequestAPIToCRD maps the subscriber tokenRequest without a default,
// so that an omitted value keeps the token request method of the exposure.
func subscriberTokenRequestAPIToCRD(value api.Oauth2TokenRequest) roverv1.TokenRequestMethod {
	if value == "" {
		return ""
	}
	return tokenRequestAPIToCRD(string(value))
}
