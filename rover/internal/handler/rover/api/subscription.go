// Copyright 2025 Deutsche Telekom IT GmbH
//
// SPDX-License-Identifier: Apache-2.0

package api

import (
	"context"

	"github.com/pkg/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"sigs.k8s.io/controller-runtime/pkg/controller/controllerutil"
	"sigs.k8s.io/controller-runtime/pkg/log"

	apiapi "github.com/telekom/controlplane/api/api/v1"
	"github.com/telekom/controlplane/common/pkg/client"
	"github.com/telekom/controlplane/common/pkg/config"
	"github.com/telekom/controlplane/common/pkg/types"
	"github.com/telekom/controlplane/common/pkg/util/contextutil"
	"github.com/telekom/controlplane/common/pkg/util/labelutil"
	rover "github.com/telekom/controlplane/rover/api/v1"
)

func HandleSubscription(ctx context.Context, c client.JanitorClient, owner *rover.Rover, sub *rover.ApiSubscription) error {
	logger := log.FromContext(ctx)
	logger.V(1).Info("Handle APISubscription", "basePath", sub.BasePath)

	name := MakeName(owner.Name, sub.BasePath, sub.Organization)

	environment := contextutil.EnvFromContextOrDie(ctx)
	zoneRef := types.ObjectRef{
		Name:      owner.Spec.Zone,
		Namespace: environment,
	}

	apiSubscription := &apiapi.ApiSubscription{
		ObjectMeta: metav1.ObjectMeta{
			Name:      labelutil.NormalizeNameValue(name),
			Namespace: owner.Namespace,
		},
	}

	mutator := func() error {
		err := controllerutil.SetControllerReference(owner, apiSubscription, c.Scheme())
		if err != nil {
			return errors.Wrap(err, "failed to set controller reference")
		}
		apiSubscription.Spec = apiapi.ApiSubscriptionSpec{
			ApiBasePath:  sub.BasePath,
			Zone:         zoneRef,
			Security:     mapSubscriberSecurityToApiSecurity(sub.Security),
			Organization: sub.Organization,
			Requestor: apiapi.Requestor{
				Application: *owner.Status.Application,
			},
		}

		if sub.Traffic.Failover != nil {
			apiSubscription.Spec.Traffic = apiapi.SubscriberTraffic{
				Failover: &apiapi.SubscriberFailover{
					Enabled: sub.Traffic.Failover.Enabled,
				},
			}
		}

		apiSubscription.Labels = map[string]string{
			apiapi.BasePathLabelKey:             labelutil.NormalizeLabelValue(sub.BasePath),
			config.BuildLabelKey("zone"):        labelutil.NormalizeLabelValue(zoneRef.Name),
			config.BuildLabelKey("application"): labelutil.NormalizeLabelValue(owner.Name),
		}

		return nil
	}

	_, err := c.CreateOrUpdate(ctx, apiSubscription, mutator)
	if err != nil {
		return errors.Wrap(err, "failed to create or update ApiSubscription")
	}

	owner.Status.ApiSubscriptions = append(owner.Status.ApiSubscriptions, types.ObjectRef{
		Name:      apiSubscription.Name,
		Namespace: apiSubscription.Namespace,
	})

	logger.V(1).Info("Created ApiSubscription", "subscription", apiSubscription)

	return nil
}

func mapSubscriberSecurityToApiSecurity(roverSecurity *rover.SubscriberSecurity) *apiapi.SubscriberSecurity {
	if roverSecurity == nil {
		return nil
	}

	security := &apiapi.SubscriberSecurity{}

	if roverSecurity.M2M != nil {
		security.M2M = &apiapi.SubscriberMachine2MachineAuthentication{
			Client:       toApiClient(roverSecurity.M2M.Client),
			Basic:        toApiBasic(roverSecurity.M2M.Basic),
			Scopes:       roverSecurity.M2M.Scopes,
			GrantType:    apiapi.GrantType(roverSecurity.M2M.GrantType),
			TokenRequest: apiapi.TokenRequestMethod(roverSecurity.M2M.TokenRequest),
		}
	}

	if len(roverSecurity.ExternalInboundIdentityProviders) > 0 {
		idps := make([]apiapi.ExternalInboundIdentityProvider, len(roverSecurity.ExternalInboundIdentityProviders))
		for i, idp := range roverSecurity.ExternalInboundIdentityProviders {
			idps[i] = apiapi.ExternalInboundIdentityProvider{
				Name:     idp.Name,
				ClientId: idp.ClientId,
			}
		}
		security.ExternalInboundIdentityProviders = idps
	}

	return security
}
