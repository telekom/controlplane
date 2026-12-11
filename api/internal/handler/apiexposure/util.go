// Copyright 2025 Deutsche Telekom IT GmbH
//
// SPDX-License-Identifier: Apache-2.0

package apiexposure

import (
	"context"
	"fmt"

	"github.com/pkg/errors"
	"sigs.k8s.io/controller-runtime/pkg/log"

	apiv1 "github.com/telekom/controlplane/api/api/v1"
	"github.com/telekom/controlplane/api/internal/handler/util"
	"github.com/telekom/controlplane/common/pkg/condition"
	"github.com/telekom/controlplane/common/pkg/config"
	"github.com/telekom/controlplane/common/pkg/types"
	organizationapi "github.com/telekom/controlplane/organization/api/v1"
)

// setAlreadyExposedConditions identifies the active exposure's owner and explains automatic takeover.
func setAlreadyExposedConditions(existing, candidate *apiv1.ApiExposure) {
	applicationName := existing.GetLabels()[config.BuildLabelKey("application")]
	msg := condition.NewWaitingForTakeoverMessage("ApiExposure", condition.ConflictIdentifierBasePath,
		candidate.Spec.ApiBasePath, organizationapi.TeamNameFromNamespace(existing.Namespace), applicationName)

	candidate.SetCondition(condition.NewNotReadyCondition(condition.ReasonPreconditionNotMet, msg))
	candidate.SetCondition(condition.NewBlockedCondition(msg))
}

// ApiExposureMustNotAlreadyExist ensures that there is no other active ApiExposure with the same base path.
// If there is, it sets appropriate conditions on the new ApiExposure.
func ApiExposureMustNotAlreadyExist(ctx context.Context, candidate *apiv1.ApiExposure) error {
	found, existingApiExp, err := util.FindActiveAPIExposure(ctx, candidate.Spec.ApiBasePath)
	if err != nil {
		return fmt.Errorf("failed to find active ApiExposure for %q: %w", candidate.Spec.ApiBasePath, err)
	}

	if !found {
		// no other active apiExposure found with same basepath
		candidate.Status.Active = true
		return nil
	}

	if types.Equals(existingApiExp, candidate) {
		// the oldest apiExposure is the same as the one we are trying to handle
		candidate.Status.Active = true
	} else {
		// there is already a different apiExposure active with the same BasePathLabelKey
		// the new one will be blocked until the other is deleted
		candidate.Status.Active = false

		setAlreadyExposedConditions(existingApiExp, candidate)
		return nil
	}

	return nil
}

// ApiMustExist checks if there is an active Api corresponding to the given ApiExposure.
// If not, it sets appropriate conditions on the ApiExposure and cleans up owned Routes.
func ApiMustExist(ctx context.Context, apiExp *apiv1.ApiExposure) (*apiv1.Api, error) {
	found, api, err := util.FindActiveAPI(ctx, apiExp.Spec.ApiBasePath)
	if err != nil {
		return nil, err
	}

	if !found {
		// No active Api means no routes should exist for this basepath. Since nothing is
		// provisioned this reconciliation, the janitor treats every route for the basepath
		// as stale and removes all of them (proxy, real, and failover).
		deleted, err := util.CleanupStaleRoutes(ctx, apiExp.Spec.ApiBasePath)
		if err != nil {
			return nil, errors.Wrapf(err,
				"failed to cleanup routes for ApiExposure: %s in namespace: %s", apiExp.Name, apiExp.Namespace)
		}
		if deleted > 0 {
			log.FromContext(ctx).V(1).Info("Cleaned up routes for ApiExposure with missing Api", "deleted", deleted)
		}

		apiExp.SetCondition(condition.NewNotReadyCondition(condition.ReasonPreconditionNotMet,
			fmt.Sprintf("API %q is not registered. Cannot provision ApiExposure", apiExp.Spec.ApiBasePath)),
		)
		msg := fmt.Sprintf("API %q is not registered. ApiExposure will be automatically processed, when the API is registered", apiExp.Spec.ApiBasePath)
		apiExp.SetCondition(condition.NewBlockedCondition(msg))

		return nil, nil
	}

	if api.Spec.BasePath == apiExp.Spec.ApiBasePath {
		// early return, the api matches the apiExposure
		return api, nil
	}

	// The same API is registered but it has a different case (e.g. /MyApi vs /myapi)

	msg := fmt.Sprintf("API is registered but the case does not match (got=%q, found=%q). "+
		"Please resolve the conflict by changing the BasePath of either the Api or the ApiExposure.",
		apiExp.Spec.ApiBasePath, api.Spec.BasePath)
	apiExp.SetCondition(condition.NewNotReadyCondition(condition.ReasonPreconditionNotMet, msg))
	apiExp.SetCondition(condition.NewBlockedCondition(msg))

	return nil, nil
}

// externalInboundIdpExposureMustBeValid checks that an ApiExposure that accepts subscriptions with an
// external inbound identity provider can accept them. A violation blocks the exposure and keeps its
// existing routes. The zone settings can change after the apply, so this is not checked on admission.
func externalInboundIdpExposureMustBeValid(exposure util.ExternalInboundIdpExposure) error {
	if exposure.OptIn != nil && *exposure.OptIn && !exposure.ZoneFeatureEnabled {
		return fmt.Errorf("the API opts in to external inbound identity providers, but zone %q does not support them",
			exposure.Zone)
	}
	if !exposure.AcceptsExternalInboundIdps() {
		return nil
	}
	if exposure.Visibility != apiv1.VisibilityZone {
		return fmt.Errorf("the API accepts external inbound identity providers, but only APIs with visibility %q can accept them",
			apiv1.VisibilityZone)
	}
	if exposure.ProviderFailover {
		return errors.New("the API accepts external inbound identity providers, but it uses provider failover")
	}
	return nil
}
