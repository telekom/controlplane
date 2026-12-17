// Copyright 2025 Deutsche Telekom IT GmbH
//
// SPDX-License-Identifier: Apache-2.0

package out

import (
	"encoding/json"
	"fmt"
	"strings"

	"github.com/pkg/errors"
	roverv1 "github.com/telekom/controlplane/rover/api/v1"

	"github.com/telekom/controlplane/rover-server/internal/api"
)

// oauth2TokenRequestCRDToAPI maps CRD tokenRequest values to API Oauth2TokenRequest values.
var oauth2TokenRequestCRDToAPI = map[roverv1.TokenRequestMethod]api.Oauth2TokenRequest{
	roverv1.TokenRequestClientSecretBasic: api.Oauth2TokenRequestHeader,
	roverv1.TokenRequestClientSecretPost:  api.Oauth2TokenRequestBody,
}

func tokenRequestCRDToAPI(value roverv1.TokenRequestMethod) api.Oauth2TokenRequest {
	if mapped, ok := oauth2TokenRequestCRDToAPI[value]; ok {
		return mapped
	}
	return api.Oauth2TokenRequest(value)
}

func mapExposure(in *roverv1.Exposure, out *api.Exposure) error {
	if in.Api != nil {
		apiExposure, err := mapApiExposure(in.Api)
		if err != nil {
			return errors.Wrap(err, "failed to map api exposure")
		}
		if err := out.FromApiExposure(apiExposure); err != nil {
			return errors.Wrap(err, "failed to map api exposure")
		}

	} else if in.Event != nil {
		if err := out.FromEventExposure(mapEventExposure(in.Event)); err != nil {
			return errors.Wrap(err, "failed to map event exposure")
		}

	} else if in.Agentic != nil {
		aiExposure, err := mapAiExposure(in.Agentic)
		if err != nil {
			return errors.Wrap(err, "failed to map ai exposure")
		}
		if err := out.FromAiExposure(aiExposure); err != nil {
			return errors.Wrap(err, "failed to map ai exposure")
		}

	} else if in.File != nil {
		if err := out.FromFileExposure(mapFileExposure(in.File)); err != nil {
			return errors.Wrap(err, "failed to map file exposure")
		}

	} else {
		return errors.Errorf("unknown exposure type: %s", in.Type())
	}
	return nil
}

func mapFileExposure(in *roverv1.FileExposure) api.FileExposure {
	out := api.FileExposure{
		FileType:   in.FileType,
		Visibility: toApiVisibility(in.Visibility),
		PublicKeys: mapPublicKeys(in.SFTP),
		Approval:   toApiApprovalStrategy(in.Approval.Strategy),
	}

	mapTrustedTeams(in.Approval.TrustedTeams, &out.TrustedTeams)

	return out
}

func mapPublicKeys(in *roverv1.FileSFTP) []api.PublicKey {
	if in == nil || len(in.PublicKeys) == 0 {
		return nil
	}
	out := make([]api.PublicKey, len(in.PublicKeys))
	for i, key := range in.PublicKeys {
		out[i] = api.PublicKey{
			Label: key.Label,
			Key:   key.Key,
		}
	}
	return out
}

func mapApiExposure(in *roverv1.ApiExposure) (api.ApiExposure, error) {
	apiExposure := api.ApiExposure{
		BasePath:   in.BasePath,
		Visibility: toApiVisibility(in.Visibility),
		Approval:   toApiApprovalStrategy(in.Approval.Strategy),
		// Initialize with empty RateLimitContainer to avoid nil pointer issues
		RateLimit: api.RateLimitContainer{},
	}

	mapTrustedTeams(in.Approval.TrustedTeams, &apiExposure.TrustedTeams)

	if len(in.Upstreams) == 1 {
		apiExposure.Upstream = in.Upstreams[0].URL
	} else {
		apiExposure.LoadBalancing = api.LoadBalancing{
			Servers: []api.Server{},
		}
		for _, upstream := range in.Upstreams {
			apiExposure.LoadBalancing.Servers = append(apiExposure.LoadBalancing.Servers, api.Server{
				Upstream: upstream.URL,
				Weight:   upstream.Weight,
			})
		}
	}

	if err := mapExposureSecurity(in, &apiExposure); err != nil {
		return apiExposure, fmt.Errorf("mapping exposure security: %w", err)
	}
	mapExposureTransformation(in, &apiExposure)
	mapExposureTraffic(in, &apiExposure)

	return apiExposure, nil
}

func mapEventExposure(in *roverv1.EventExposure) api.EventExposure {
	out := api.EventExposure{
		EventType:  in.EventType,
		Visibility: toApiVisibility(in.Visibility),
		Approval:   toApiApprovalStrategy(in.Approval.Strategy),
	}

	mapTrustedTeams(in.Approval.TrustedTeams, &out.TrustedTeams)

	// Map scopes
	if in.Scopes != nil {
		out.Scopes = make([]api.EventScope, len(in.Scopes))
		for i, scope := range in.Scopes {
			out.Scopes[i] = api.EventScope{
				Name: scope.Name,
			}
			if scope.Trigger.ResponseFilter != nil || scope.Trigger.SelectionFilter != nil {
				out.Scopes[i].Trigger = mapEventTriggerOut(&scope.Trigger)
			}
		}
	}

	// Map additional publisher IDs
	if in.AdditionalPublisherIds != nil {
		out.AdditionalPublisherIds = in.AdditionalPublisherIds
	}

	return out
}

func mapEventTriggerOut(in *roverv1.EventTrigger) api.EventTrigger {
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

func mapAiExposure(in *roverv1.AgenticExposure) (api.AiExposure, error) {
	aiExposure := api.AiExposure{
		BasePath:   in.BasePath,
		Variant:    api.AiExposureVariant(in.Variant),
		Visibility: toApiVisibility(in.Visibility),
		Approval:   toApiApprovalStrategy(in.Approval.Strategy),
		RateLimit:  api.RateLimitContainer{},
	}

	mapTrustedTeams(in.Approval.TrustedTeams, &aiExposure.TrustedTeams)

	if len(in.Upstreams) == 1 {
		aiExposure.Upstream = in.Upstreams[0].URL
	} else {
		aiExposure.LoadBalancing = api.LoadBalancing{
			Servers: []api.Server{},
		}
		for _, upstream := range in.Upstreams {
			aiExposure.LoadBalancing.Servers = append(aiExposure.LoadBalancing.Servers, api.Server{
				Upstream: upstream.URL,
				Weight:   upstream.Weight,
			})
		}
	}

	if in.Security != nil && in.Security.M2M != nil {
		m2m := in.Security.M2M
		if m2m.Basic != nil {
			basicAuth := api.BasicAuth{
				Username: m2m.Basic.Username,
				Password: m2m.Basic.Password,
			}
			aiExposure.Security = api.Security{}
			if err := aiExposure.Security.FromBasicAuth(basicAuth); err != nil {
				return aiExposure, fmt.Errorf("setting basic auth security: %w", err)
			}
		} else if m2m.ExternalIDP != nil {
			oauth2 := api.Oauth2{
				TokenEndpoint: m2m.ExternalIDP.TokenEndpoint,
				TokenRequest:  tokenRequestCRDToAPI(m2m.ExternalIDP.TokenRequest),
			}

			if grantType := api.GrantType(m2m.ExternalIDP.GrantType); grantType != "" {
				oauth2.GrantType = grantType
			}
			if m2m.ExternalIDP.Client != nil {
				oauth2.ClientId = m2m.ExternalIDP.Client.ClientId
				oauth2.ClientSecret = m2m.ExternalIDP.Client.ClientSecret
				oauth2.ClientKey = m2m.ExternalIDP.Client.ClientKey
			}
			if m2m.ExternalIDP.Basic != nil {
				oauth2.Username = m2m.ExternalIDP.Basic.Username
				oauth2.Password = m2m.ExternalIDP.Basic.Password
			}
			if len(m2m.Scopes) > 0 {
				oauth2.Scopes = m2m.Scopes
			}
			aiExposure.Security = api.Security{}
			if err := aiExposure.Security.FromOauth2(oauth2); err != nil {
				return aiExposure, fmt.Errorf("setting oauth2 security: %w", err)
			}
		} else if len(m2m.Scopes) > 0 {
			oauth2 := api.Oauth2{
				Scopes: m2m.Scopes,
			}
			aiExposure.Security = api.Security{}
			if err := aiExposure.Security.FromOauth2(oauth2); err != nil {
				return aiExposure, fmt.Errorf("setting oauth2 security: %w", err)
			}
		}
	}

	if in.Transformation != nil && len(in.Transformation.Request.Headers.Remove) > 0 {
		aiExposure.RemoveHeaders = in.Transformation.Request.Headers.Remove
	}

	if in.Traffic != nil {
		if in.Traffic.Failover != nil {
			aiExposure.Failover = api.Failover{
				Zones: in.Traffic.Failover.Zones,
			}
		}
		if in.Traffic.CircuitBreaker != nil {
			aiExposure.CircuitBreaker = api.CircuitBreaker{
				Enabled: in.Traffic.CircuitBreaker.Enabled,
			}
		}
	}

	return aiExposure, nil
}

func toApiVisibility(visibility roverv1.Visibility) api.Visibility {
	switch visibility {
	case roverv1.VisibilityWorld:
		return api.WORLD
	case roverv1.VisibilityZone:
		return api.ZONE
	case roverv1.VisibilityEnterprise:
		return api.ENTERPRISE
	default:
		return api.Visibility(strings.ToUpper(string(visibility)))
	}
}

func toApiApprovalStrategy(approval roverv1.ApprovalStrategy) api.ApprovalStrategy {
	switch approval {
	case roverv1.ApprovalStrategyAuto:
		return api.AUTO
	case roverv1.ApprovalStrategySimple:
		return api.SIMPLE
	case roverv1.ApprovalStrategyFourEyes:
		return api.FOUREYES
	default:
		return api.ApprovalStrategy(strings.ToUpper(string(approval)))
	}
}

func mapExposureSecurity(in *roverv1.ApiExposure, out *api.ApiExposure) error {
	if in.Security == nil {
		return nil
	}

	var (
		sec         api.ApiExposureSecurity
		hasSecurity bool
	)

	if in.Security.ExternalInboundIdentityProviders != nil {
		extInbound := &api.ExposureExternalInboundIdentityProviders{}
		if in.Security.ExternalInboundIdentityProviders.Allowed != nil {
			allowed := *in.Security.ExternalInboundIdentityProviders.Allowed
			extInbound.Allowed = &allowed
		}
		sec.ExternalInboundIdentityProviders = extInbound
		hasSecurity = true
	}

	if in.Security.M2M != nil {
		m2m := in.Security.M2M
		switch {
		case m2m.Basic != nil:
			basicAuth := api.BasicAuth{
				Type:     api.BasicAuthTypeBasicAuth,
				Username: m2m.Basic.Username,
				Password: m2m.Basic.Password,
			}
			if err := sec.FromBasicAuth(basicAuth); err != nil {
				return err
			}
			hasSecurity = true

		case m2m.ExternalIDP != nil:
			oauth2 := api.Oauth2{
				Type:          api.Oauth2TypeOauth2,
				TokenEndpoint: m2m.ExternalIDP.TokenEndpoint,
				TokenRequest:  tokenRequestCRDToAPI(m2m.ExternalIDP.TokenRequest),
			}

			if grantType := api.GrantType(m2m.ExternalIDP.GrantType); grantType != "" {
				oauth2.GrantType = grantType
			}

			if m2m.ExternalIDP.Client != nil {
				oauth2.ClientId = m2m.ExternalIDP.Client.ClientId
				oauth2.ClientSecret = m2m.ExternalIDP.Client.ClientSecret
				oauth2.ClientKey = m2m.ExternalIDP.Client.ClientKey
				oauth2.RefreshToken = m2m.ExternalIDP.Client.RefreshToken
			}

			if m2m.ExternalIDP.Basic != nil {
				oauth2.Username = m2m.ExternalIDP.Basic.Username
				oauth2.Password = m2m.ExternalIDP.Basic.Password
			}

			if len(m2m.Scopes) > 0 {
				oauth2.Scopes = m2m.Scopes
			}

			if err := sec.FromOauth2(oauth2); err != nil {
				return err
			}
			hasSecurity = true

		case len(m2m.Scopes) > 0 || m2m.Claims != nil:
			oauth2 := api.Oauth2{
				Type:   api.Oauth2TypeOauth2,
				Scopes: m2m.Scopes,
				Claims: mapExposureClaimsOut(m2m.Claims),
			}
			if err := sec.FromOauth2(oauth2); err != nil {
				return err
			}
			hasSecurity = true
		}
	}

	if hasSecurity {
		out.Security = sec
	}

	return nil
}

var claimValueFromCRDToAPI = map[roverv1.ClaimValueFrom]api.ClaimValueFrom{
	roverv1.ClaimValueFromProviderClientId: api.PROVIDERCLIENTID,
	roverv1.ClaimValueFromConsumerClientId: api.CONSUMERCLIENTID,
	roverv1.ClaimValueFromBasePath:         api.BASEPATH,
}

// mapExposureClaimsOut maps CRD claims into the rover-server Oauth2 shape.
func mapExposureClaimsOut(in *roverv1.Claims) api.Claims {
	if in == nil || in.Aud == nil {
		return api.Claims{}
	}
	return api.Claims{
		Aud: api.Claim{
			Value:     in.Aud.Value,
			ValueFrom: claimValueFromCRDToAPI[in.Aud.ValueFrom],
		},
	}
}

func mapExposureTransformation(in *roverv1.ApiExposure, out *api.ApiExposure) {
	if in.Transformation == nil || in.Transformation.Request.Headers.Remove == nil {
		return
	}

	if len(in.Transformation.Request.Headers.Remove) > 0 {
		out.RemoveHeaders = in.Transformation.Request.Headers.Remove
	}
}

func mapTrustedTeams(in []roverv1.TrustedTeam, out *[]api.TrustedTeam) {
	if in == nil {
		return
	}

	*out = make([]api.TrustedTeam, len(in))
	for i, team := range in {
		(*out)[i] = api.TrustedTeam{
			Team: team.Group + "--" + team.Team,
		}
	}
}
