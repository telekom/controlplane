// Copyright 2025 Deutsche Telekom IT GmbH
//
// SPDX-License-Identifier: Apache-2.0

package out

import (
	"encoding/json"
	"fmt"
	"reflect"

	"github.com/pkg/errors"
	roverv1 "github.com/telekom/controlplane/rover/api/v1"

	"github.com/telekom/controlplane/rover-server/internal/api"
)

func mapSubscription(in *roverv1.Subscription, out *api.Subscription) error {
	if in.Api != nil {
		apiSub, err := mapApiSubscription(in.Api)
		if err != nil {
			return errors.Wrap(err, "failed to map api subscription")
		}
		if err := out.FromApiSubscription(apiSub); err != nil {
			return errors.Wrap(err, "failed to map api subscription")
		}

	} else if in.Event != nil {
		if err := out.FromEventSubscription(mapEventSubscription(in.Event)); err != nil {
			return errors.Wrap(err, "failed to map event subscription")
		}
	} else if in.Agentic != nil {
		aiSub, err := mapAiSubscription(in.Agentic)
		if err != nil {
			return errors.Wrap(err, "failed to map ai subscription")
		}
		if err := out.FromAiSubscription(aiSub); err != nil {
			return errors.Wrap(err, "failed to map ai subscription")
		}
	} else if in.File != nil {
		fileSub, err := mapFileSubscription(in.File)
		if err != nil {
			return errors.Wrap(err, "failed to map file subscription")
		}
		if err := out.FromFileSubscription(fileSub); err != nil {
			return errors.Wrap(err, "failed to map file subscription")
		}
	} else {
		return errors.Errorf("unknown subscription type: %s", in.Type())
	}

	return nil
}

func mapEventSubscription(in *roverv1.EventSubscription) api.EventSubscription {
	out := api.EventSubscription{
		EventType:    in.EventType,
		DeliveryType: string(in.Delivery.Type),
		PayloadType:  string(in.Delivery.Payload),
	}

	// Map delivery fields
	if in.Delivery.Callback != "" {
		out.Callback = in.Delivery.Callback
	}
	if in.Delivery.EventRetentionTime != "" {
		out.EventRetentionTime = in.Delivery.EventRetentionTime
	}
	if in.Delivery.CircuitBreakerOptOut {
		out.CircuitBreakerOptOut = in.Delivery.CircuitBreakerOptOut
	}
	if in.Delivery.RetryableStatusCodes != nil {
		out.RetryableStatusCodes = in.Delivery.RetryableStatusCodes
	}
	if in.Delivery.RedeliveriesPerSecond != nil {
		out.RedeliveriesPerSecond = *in.Delivery.RedeliveriesPerSecond
	}
	if in.Delivery.EnforceGetHttpRequestMethodForHealthCheck {
		out.EnforceGetHttpRequestMethodForHealthCheck = in.Delivery.EnforceGetHttpRequestMethodForHealthCheck
	}

	// Map trigger
	if in.Trigger != nil {
		out.Trigger = mapEventTriggerOutForSubscription(in.Trigger)
	}

	// Map scopes
	if in.Scopes != nil {
		out.Scopes = in.Scopes
	}

	return out
}

func mapAiSubscription(in *roverv1.AgenticSubscription) (api.AiSubscription, error) {
	out := api.AiSubscription{
		BasePath: in.BasePath,
	}

	if in.Traffic.Failover != nil && in.Traffic.Failover.Enabled {
		out.Failover = api.Failover{
			Zones: []string{},
		}
	}

	if in.Security != nil && in.Security.M2M != nil {
		m2m := in.Security.M2M
		if usesBackendBasicAuth(m2m) {
			basicAuth := api.BasicAuth{
				Username: m2m.Basic.Username,
				Password: m2m.Basic.Password,
			}
			out.Security = api.Security{}
			if err := out.Security.FromBasicAuth(basicAuth); err != nil {
				return out, fmt.Errorf("setting basic auth security: %w", err)
			}
		} else {
			oauth2 := api.Oauth2{}

			if m2m.Client != nil {
				oauth2.ClientId = m2m.Client.ClientId
				oauth2.ClientSecret = m2m.Client.ClientSecret
				oauth2.ClientKey = m2m.Client.ClientKey
			}
			if m2m.Basic != nil {
				oauth2.Username = m2m.Basic.Username
				oauth2.Password = m2m.Basic.Password
			}
			if len(m2m.Scopes) > 0 {
				oauth2.Scopes = m2m.Scopes
			}
			if m2m.GrantType != "" {
				oauth2.GrantType = api.GrantType(m2m.GrantType)
			}
			if m2m.TokenRequest != "" {
				oauth2.TokenRequest = tokenRequestCRDToAPI(m2m.TokenRequest)
			}

			if !reflect.ValueOf(oauth2).IsZero() {
				out.Security = api.Security{}
				if err := out.Security.FromOauth2(oauth2); err != nil {
					return out, fmt.Errorf("setting oauth2 security: %w", err)
				}
			}
		}
	}

	return out, nil
}

func mapEventTriggerOutForSubscription(in *roverv1.EventTrigger) api.EventTrigger {
	out := api.EventTrigger{}

	if in.ResponseFilter != nil {
		out.ResponseFilter = in.ResponseFilter.Paths
		out.ResponseFilterMode = api.EventTriggerResponseFilterMode(in.ResponseFilter.Mode)
	}

	if in.SelectionFilter != nil {
		if in.SelectionFilter.Attributes != nil {
			out.SelectionFilter = in.SelectionFilter.Attributes
		}
		if in.SelectionFilter.Expression != nil && in.SelectionFilter.Expression.Raw != nil {
			var advFilter map[string]any
			if err := json.Unmarshal(in.SelectionFilter.Expression.Raw, &advFilter); err == nil {
				out.AdvancedSelectionFilter = advFilter
			}
		}
	}

	return out
}

func mapApiSubscription(in *roverv1.ApiSubscription) (api.ApiSubscription, error) {
	apiSub := api.ApiSubscription{
		BasePath: in.BasePath,
	}

	if err := mapSubscriptionSecurity(in, &apiSub); err != nil {
		return apiSub, fmt.Errorf("mapping subscription security: %w", err)
	}
	mapSubscriptionTransformation(in, &apiSub)

	return apiSub, nil
}

func mapSubscriptionSecurity(in *roverv1.ApiSubscription, out *api.ApiSubscription) error {
	if in.Security == nil {
		return nil
	}

	var (
		sec         api.ApiSubscriptionSecurity
		hasSecurity bool
	)

	if len(in.Security.ExternalInboundIdentityProviders) > 0 {
		idps := make([]api.ExternalInboundIdentityProvider, len(in.Security.ExternalInboundIdentityProviders))
		for i, idp := range in.Security.ExternalInboundIdentityProviders {
			idps[i] = api.ExternalInboundIdentityProvider{
				Name:     idp.Name,
				ClientId: idp.ClientId,
			}
		}
		sec.ExternalInboundIdentityProviders = idps
		hasSecurity = true
	}

	if in.Security.M2M != nil {
		m2m := in.Security.M2M
		if usesBackendBasicAuth(m2m) {
			basicAuth := api.BasicAuth{
				Type:     api.BasicAuthTypeBasicAuth,
				Username: m2m.Basic.Username,
				Password: m2m.Basic.Password,
			}
			if err := sec.FromBasicAuth(basicAuth); err != nil {
				return err
			}
			hasSecurity = true
		} else {
			oauth2 := api.Oauth2{}

			if m2m.Client != nil {
				oauth2.ClientId = m2m.Client.ClientId
				oauth2.ClientSecret = m2m.Client.ClientSecret
				oauth2.ClientKey = m2m.Client.ClientKey
				oauth2.RefreshToken = m2m.Client.RefreshToken
			}

			if m2m.Basic != nil {
				oauth2.Username = m2m.Basic.Username
				oauth2.Password = m2m.Basic.Password
			}

			if len(m2m.Scopes) > 0 {
				oauth2.Scopes = m2m.Scopes
			}

			if m2m.GrantType != "" {
				oauth2.GrantType = api.GrantType(m2m.GrantType)
			}

			if m2m.TokenRequest != "" {
				oauth2.TokenRequest = tokenRequestCRDToAPI(m2m.TokenRequest)
			}

			if !reflect.ValueOf(oauth2).IsZero() {
				oauth2.Type = api.Oauth2TypeOauth2
				if err := sec.FromOauth2(oauth2); err != nil {
					return err
				}
				hasSecurity = true
			}
		}
	}

	if hasSecurity {
		out.Security = sec
	}

	return nil
}

// usesBackendBasicAuth mirrors the gateway rule: username/password are backend Basic auth only without
// client credentials, scopes or a grant type; otherwise they belong to the external IDP token request.
func usesBackendBasicAuth(m2m *roverv1.SubscriberMachine2MachineAuthentication) bool {
	return m2m.Basic != nil && m2m.Client == nil && len(m2m.Scopes) == 0 && m2m.GrantType == ""
}

func mapFileSubscription(in *roverv1.FileSubscription) (api.FileSubscription, error) {
	out := api.FileSubscription{
		FileType: in.FileType,
		Type:     string(api.FileExposureInfoTypeFile),
	}

	out.PublicKeys = mapPublicKeys(in.SFTP)
	return out, nil
}

func mapSubscriptionTransformation(in *roverv1.ApiSubscription, out *api.ApiSubscription) {
	// No implementation in the 'in' side either
}
