// Copyright 2025 Deutsche Telekom IT GmbH
//
// SPDX-License-Identifier: Apache-2.0

package v1

import (
	"context"
	"fmt"
	"strings"

	"github.com/go-logr/logr"
	"github.com/pkg/errors"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"sigs.k8s.io/controller-runtime/pkg/webhook/admission"

	"github.com/telekom/controlplane/common/pkg/config"
	"github.com/telekom/controlplane/common/pkg/controller"
	"github.com/telekom/controlplane/common/pkg/util/labelutil"
	roverv1 "github.com/telekom/controlplane/rover/api/v1"
	secretsapi "github.com/telekom/controlplane/secret-manager/api"
)

// TODO: this list of secrets is not complete, it should be extended with all secrets that are used in the rover spec
// Secrets:
// spec.clientSecret: ClientSecret for the application (secretManager-name="clientSecret")
//
// spec.subscriptions.#.api.security.m2m.client.clientSecret: Consumer clientSecret for externalIDP
// spec.subscriptions.#.api.security.m2m.client.clientKey: Consumer clientKey for externalIDP
// spec.subscriptions.#.api.security.m2m.basic.password: Consumer password for externalIDP or basicAuth
//
// spec.exposures.#.api.security.m2m.externalIDP.client.clientSecret: Default clientSecret for externalIDP
// spec.exposures.#.api.security.m2m.externalIDP.client.clientKey: Default clientKey for externalIDP
// spec.exposures.#.api.security.m2m.externalIDP.basic.password: Default password for externalIDP
// spec.exposures.#.api.security.m2m.basic.password: Default password for basicAuth
//
// spec.subscriptions.#.agentic.security.m2m.client.clientSecret: Agentic consumer clientSecret for externalIDP
// spec.subscriptions.#.agentic.security.m2m.client.clientKey: Agentic consumer clientKey for externalIDP
// spec.subscriptions.#.agentic.security.m2m.basic.password: Agentic consumer password for externalIDP or basicAuth
//
// spec.exposures.#.agentic.security.m2m.externalIDP.client.clientSecret: Agentic default clientSecret for externalIDP
// spec.exposures.#.agentic.security.m2m.externalIDP.client.clientKey: Agentic default clientKey for externalIDP
// spec.exposures.#.agentic.security.m2m.externalIDP.basic.password: Agentic default password for externalIDP
// spec.exposures.#.agentic.security.m2m.basic.password: Agentic default password for basicAuth

func makeKey(basePath, secretName string) string {
	return fmt.Sprintf("%s/%s/%s", "externalSecrets", labelutil.NormalizeValue(basePath), secretName)
}

// TODO: refactor this to make it more generic and reusable
func GetExternalSecrets(ctx context.Context, rover *roverv1.Rover) map[string]string {
	secretMap := make(map[string]string)

	for _, subscription := range rover.Spec.Subscriptions {
		addSubscriptionExternalSecrets(secretMap, subscription)
		addAgenticSubscriptionExternalSecrets(secretMap, subscription)
	}

	for _, exposure := range rover.Spec.Exposures {
		addExposureExternalSecrets(secretMap, exposure)
		addAgenticExposureExternalSecrets(secretMap, exposure)
	}

	return secretMap
}

// TODO: refactor this to make it more generic and reusable
func SetExternalSecrets(ctx context.Context, rover *roverv1.Rover, availableSecrets map[string]string) error {
	log := logr.FromContextOrDiscard(ctx)
	log.V(1).Info("Setting external secrets for rover", "availableSecrets", availableSecrets)

	for i := range rover.Spec.Subscriptions {
		setSubscriptionExternalSecrets(log, &rover.Spec.Subscriptions[i], availableSecrets)
		setAgenticSubscriptionExternalSecrets(log, &rover.Spec.Subscriptions[i], availableSecrets)
	}

	for i := range rover.Spec.Exposures {
		setExposureExternalSecrets(log, &rover.Spec.Exposures[i], availableSecrets)
		setAgenticExposureExternalSecrets(log, &rover.Spec.Exposures[i], availableSecrets)
	}

	return nil
}

func addSubscriptionExternalSecrets(secretMap map[string]string, subscription roverv1.Subscription) {
	if subscription.Api == nil || !subscription.Api.HasM2M() {
		return
	}
	if subscription.Api.Security.M2M.Client != nil && subscription.Api.Security.M2M.Client.ClientSecret != "" {
		secretMap[makeKey(subscription.Api.BasePath, "clientSecret")] = subscription.Api.Security.M2M.Client.ClientSecret
	}
	if subscription.Api.Security.M2M.Client != nil && subscription.Api.Security.M2M.Client.ClientKey != "" {
		secretMap[makeKey(subscription.Api.BasePath, "clientKey")] = subscription.Api.Security.M2M.Client.ClientKey
	}
	if subscription.Api.Security.M2M.Client != nil && subscription.Api.Security.M2M.Client.RefreshToken != "" {
		secretMap[makeKey(subscription.Api.BasePath, "refreshToken")] = subscription.Api.Security.M2M.Client.RefreshToken
	}
	if subscription.Api.Security.M2M.Basic != nil && subscription.Api.Security.M2M.Basic.Password != "" {
		secretMap[makeKey(subscription.Api.BasePath, "password")] = subscription.Api.Security.M2M.Basic.Password
	}
}

//nolint:dupl // API and agentic variants are intentionally parallel; covered by the generic-refactor TODO on GetExternalSecrets/SetExternalSecrets.
func addExposureExternalSecrets(secretMap map[string]string, exposure roverv1.Exposure) {
	if exposure.Api == nil || !exposure.Api.HasM2M() {
		return
	}
	if exposure.Api.Security.M2M.ExternalIDP != nil {
		if exposure.Api.Security.M2M.ExternalIDP.Client != nil && exposure.Api.Security.M2M.ExternalIDP.Client.ClientSecret != "" {
			secretMap[makeKey(exposure.Api.BasePath, "externalIDP/clientSecret")] = exposure.Api.Security.M2M.ExternalIDP.Client.ClientSecret
		}
		if exposure.Api.Security.M2M.ExternalIDP.Client != nil && exposure.Api.Security.M2M.ExternalIDP.Client.ClientKey != "" {
			secretMap[makeKey(exposure.Api.BasePath, "externalIDP/clientKey")] = exposure.Api.Security.M2M.ExternalIDP.Client.ClientKey
		}
		if exposure.Api.Security.M2M.ExternalIDP.Client != nil && exposure.Api.Security.M2M.ExternalIDP.Client.RefreshToken != "" {
			secretMap[makeKey(exposure.Api.BasePath, "externalIDP/refreshToken")] = exposure.Api.Security.M2M.ExternalIDP.Client.RefreshToken
		}
		if exposure.Api.Security.M2M.ExternalIDP.Basic != nil && exposure.Api.Security.M2M.ExternalIDP.Basic.Password != "" {
			secretMap[makeKey(exposure.Api.BasePath, "externalIDP/password")] = exposure.Api.Security.M2M.ExternalIDP.Basic.Password
		}
	}
	if exposure.Api.Security.M2M.Basic != nil && exposure.Api.Security.M2M.Basic.Password != "" {
		secretMap[makeKey(exposure.Api.BasePath, "basicAuth/password")] = exposure.Api.Security.M2M.Basic.Password
	}
}

func setSubscriptionExternalSecrets(log logr.Logger, subscription *roverv1.Subscription, availableSecrets map[string]string) {
	if subscription.Api == nil || !subscription.Api.HasM2M() {
		return
	}
	if subscription.Api.Security.M2M.Client != nil && subscription.Api.Security.M2M.Client.ClientSecret != "" {
		updateSecretRef(log, availableSecrets, makeKey(subscription.Api.BasePath, "clientSecret"), "clientSecret not found in available secrets", func(secretRef string) {
			subscription.Api.Security.M2M.Client.ClientSecret = secretRef
		})
	}
	if subscription.Api.Security.M2M.Client != nil && subscription.Api.Security.M2M.Client.ClientKey != "" {
		updateSecretRef(log, availableSecrets, makeKey(subscription.Api.BasePath, "clientKey"), "clientKey not found in available secrets", func(secretRef string) {
			subscription.Api.Security.M2M.Client.ClientKey = secretRef
		})
	}
	if subscription.Api.Security.M2M.Client != nil && subscription.Api.Security.M2M.Client.RefreshToken != "" {
		updateSecretRef(log, availableSecrets, makeKey(subscription.Api.BasePath, "refreshToken"), "refreshToken not found in available secrets", func(secretRef string) {
			subscription.Api.Security.M2M.Client.RefreshToken = secretRef
		})
	}
	if subscription.Api.Security.M2M.Basic != nil && subscription.Api.Security.M2M.Basic.Password != "" {
		updateSecretRef(log, availableSecrets, makeKey(subscription.Api.BasePath, "password"), "password not found in available secrets", func(secretRef string) {
			subscription.Api.Security.M2M.Basic.Password = secretRef
		})
	}
}

//nolint:dupl // API and agentic variants are intentionally parallel; covered by the generic-refactor TODO on GetExternalSecrets/SetExternalSecrets.
func setExposureExternalSecrets(log logr.Logger, exposure *roverv1.Exposure, availableSecrets map[string]string) {
	if exposure.Api == nil || !exposure.Api.HasM2M() {
		return
	}
	if exposure.Api.Security.M2M.ExternalIDP != nil {
		if exposure.Api.Security.M2M.ExternalIDP.Client != nil && exposure.Api.Security.M2M.ExternalIDP.Client.ClientSecret != "" {
			updateSecretRef(log, availableSecrets, makeKey(exposure.Api.BasePath, "externalIDP/clientSecret"), "externalIDP clientSecret not found in available secrets", func(secretRef string) {
				exposure.Api.Security.M2M.ExternalIDP.Client.ClientSecret = secretRef
			})
		}
		if exposure.Api.Security.M2M.ExternalIDP.Client != nil && exposure.Api.Security.M2M.ExternalIDP.Client.ClientKey != "" {
			updateSecretRef(log, availableSecrets, makeKey(exposure.Api.BasePath, "externalIDP/clientKey"), "externalIDP clientKey not found in available secrets", func(secretRef string) {
				exposure.Api.Security.M2M.ExternalIDP.Client.ClientKey = secretRef
			})
		}
		if exposure.Api.Security.M2M.ExternalIDP.Client != nil && exposure.Api.Security.M2M.ExternalIDP.Client.RefreshToken != "" {
			updateSecretRef(log, availableSecrets, makeKey(exposure.Api.BasePath, "externalIDP/refreshToken"), "externalIDP refreshToken not found in available secrets", func(secretRef string) {
				exposure.Api.Security.M2M.ExternalIDP.Client.RefreshToken = secretRef
			})
		}
		if exposure.Api.Security.M2M.ExternalIDP.Basic != nil && exposure.Api.Security.M2M.ExternalIDP.Basic.Password != "" {
			updateSecretRef(log, availableSecrets, makeKey(exposure.Api.BasePath, "externalIDP/password"), "externalIDP password not found in available secrets", func(secretRef string) {
				exposure.Api.Security.M2M.ExternalIDP.Basic.Password = secretRef
			})
		}
	}
	if exposure.Api.Security.M2M.Basic != nil && exposure.Api.Security.M2M.Basic.Password != "" {
		updateSecretRef(log, availableSecrets, makeKey(exposure.Api.BasePath, "basicAuth/password"), "basicAuth password not found in available secrets", func(secretRef string) {
			exposure.Api.Security.M2M.Basic.Password = secretRef
		})
	}
}

func addAgenticSubscriptionExternalSecrets(secretMap map[string]string, subscription roverv1.Subscription) {
	if subscription.Agentic == nil || subscription.Agentic.Security == nil || subscription.Agentic.Security.M2M == nil {
		return
	}
	if subscription.Agentic.Security.M2M.Client != nil && subscription.Agentic.Security.M2M.Client.ClientSecret != "" {
		secretMap[makeKey(subscription.Agentic.BasePath, "clientSecret")] = subscription.Agentic.Security.M2M.Client.ClientSecret
	}
	if subscription.Agentic.Security.M2M.Client != nil && subscription.Agentic.Security.M2M.Client.ClientKey != "" {
		secretMap[makeKey(subscription.Agentic.BasePath, "clientKey")] = subscription.Agentic.Security.M2M.Client.ClientKey
	}
	if subscription.Agentic.Security.M2M.Client != nil && subscription.Agentic.Security.M2M.Client.RefreshToken != "" {
		secretMap[makeKey(subscription.Agentic.BasePath, "refreshToken")] = subscription.Agentic.Security.M2M.Client.RefreshToken
	}
	if subscription.Agentic.Security.M2M.Basic != nil && subscription.Agentic.Security.M2M.Basic.Password != "" {
		secretMap[makeKey(subscription.Agentic.BasePath, "password")] = subscription.Agentic.Security.M2M.Basic.Password
	}
}

//nolint:dupl // API and agentic variants are intentionally parallel; covered by the generic-refactor TODO on GetExternalSecrets/SetExternalSecrets.
func addAgenticExposureExternalSecrets(secretMap map[string]string, exposure roverv1.Exposure) {
	if exposure.Agentic == nil || exposure.Agentic.Security == nil || exposure.Agentic.Security.M2M == nil {
		return
	}
	if exposure.Agentic.Security.M2M.ExternalIDP != nil {
		if exposure.Agentic.Security.M2M.ExternalIDP.Client != nil && exposure.Agentic.Security.M2M.ExternalIDP.Client.ClientSecret != "" {
			secretMap[makeKey(exposure.Agentic.BasePath, "externalIDP/clientSecret")] = exposure.Agentic.Security.M2M.ExternalIDP.Client.ClientSecret
		}
		if exposure.Agentic.Security.M2M.ExternalIDP.Client != nil && exposure.Agentic.Security.M2M.ExternalIDP.Client.ClientKey != "" {
			secretMap[makeKey(exposure.Agentic.BasePath, "externalIDP/clientKey")] = exposure.Agentic.Security.M2M.ExternalIDP.Client.ClientKey
		}
		if exposure.Agentic.Security.M2M.ExternalIDP.Client != nil && exposure.Agentic.Security.M2M.ExternalIDP.Client.RefreshToken != "" {
			secretMap[makeKey(exposure.Agentic.BasePath, "externalIDP/refreshToken")] = exposure.Agentic.Security.M2M.ExternalIDP.Client.RefreshToken
		}
		if exposure.Agentic.Security.M2M.ExternalIDP.Basic != nil && exposure.Agentic.Security.M2M.ExternalIDP.Basic.Password != "" {
			secretMap[makeKey(exposure.Agentic.BasePath, "externalIDP/password")] = exposure.Agentic.Security.M2M.ExternalIDP.Basic.Password
		}
	}
	if exposure.Agentic.Security.M2M.Basic != nil && exposure.Agentic.Security.M2M.Basic.Password != "" {
		secretMap[makeKey(exposure.Agentic.BasePath, "basicAuth/password")] = exposure.Agentic.Security.M2M.Basic.Password
	}
}

func setAgenticSubscriptionExternalSecrets(log logr.Logger, subscription *roverv1.Subscription, availableSecrets map[string]string) {
	if subscription.Agentic == nil || subscription.Agentic.Security == nil || subscription.Agentic.Security.M2M == nil {
		return
	}
	if subscription.Agentic.Security.M2M.Client != nil && subscription.Agentic.Security.M2M.Client.ClientSecret != "" {
		updateSecretRef(log, availableSecrets, makeKey(subscription.Agentic.BasePath, "clientSecret"), "agentic clientSecret not found in available secrets", func(secretRef string) {
			subscription.Agentic.Security.M2M.Client.ClientSecret = secretRef
		})
	}
	if subscription.Agentic.Security.M2M.Client != nil && subscription.Agentic.Security.M2M.Client.ClientKey != "" {
		updateSecretRef(log, availableSecrets, makeKey(subscription.Agentic.BasePath, "clientKey"), "agentic clientKey not found in available secrets", func(secretRef string) {
			subscription.Agentic.Security.M2M.Client.ClientKey = secretRef
		})
	}
	if subscription.Agentic.Security.M2M.Client != nil && subscription.Agentic.Security.M2M.Client.RefreshToken != "" {
		updateSecretRef(log, availableSecrets, makeKey(subscription.Agentic.BasePath, "refreshToken"), "agentic refreshToken not found in available secrets", func(secretRef string) {
			subscription.Agentic.Security.M2M.Client.RefreshToken = secretRef
		})
	}
	if subscription.Agentic.Security.M2M.Basic != nil && subscription.Agentic.Security.M2M.Basic.Password != "" {
		updateSecretRef(log, availableSecrets, makeKey(subscription.Agentic.BasePath, "password"), "agentic password not found in available secrets", func(secretRef string) {
			subscription.Agentic.Security.M2M.Basic.Password = secretRef
		})
	}
}

//nolint:dupl // API and agentic variants are intentionally parallel; covered by the generic-refactor TODO on GetExternalSecrets/SetExternalSecrets.
func setAgenticExposureExternalSecrets(log logr.Logger, exposure *roverv1.Exposure, availableSecrets map[string]string) {
	if exposure.Agentic == nil || exposure.Agentic.Security == nil || exposure.Agentic.Security.M2M == nil {
		return
	}
	if exposure.Agentic.Security.M2M.ExternalIDP != nil {
		if exposure.Agentic.Security.M2M.ExternalIDP.Client != nil && exposure.Agentic.Security.M2M.ExternalIDP.Client.ClientSecret != "" {
			updateSecretRef(log, availableSecrets, makeKey(exposure.Agentic.BasePath, "externalIDP/clientSecret"), "agentic externalIDP clientSecret not found in available secrets", func(secretRef string) {
				exposure.Agentic.Security.M2M.ExternalIDP.Client.ClientSecret = secretRef
			})
		}
		if exposure.Agentic.Security.M2M.ExternalIDP.Client != nil && exposure.Agentic.Security.M2M.ExternalIDP.Client.ClientKey != "" {
			updateSecretRef(log, availableSecrets, makeKey(exposure.Agentic.BasePath, "externalIDP/clientKey"), "agentic externalIDP clientKey not found in available secrets", func(secretRef string) {
				exposure.Agentic.Security.M2M.ExternalIDP.Client.ClientKey = secretRef
			})
		}
		if exposure.Agentic.Security.M2M.ExternalIDP.Client != nil && exposure.Agentic.Security.M2M.ExternalIDP.Client.RefreshToken != "" {
			updateSecretRef(log, availableSecrets, makeKey(exposure.Agentic.BasePath, "externalIDP/refreshToken"), "agentic externalIDP refreshToken not found in available secrets", func(secretRef string) {
				exposure.Agentic.Security.M2M.ExternalIDP.Client.RefreshToken = secretRef
			})
		}
		if exposure.Agentic.Security.M2M.ExternalIDP.Basic != nil && exposure.Agentic.Security.M2M.ExternalIDP.Basic.Password != "" {
			updateSecretRef(log, availableSecrets, makeKey(exposure.Agentic.BasePath, "externalIDP/password"), "agentic externalIDP password not found in available secrets", func(secretRef string) {
				exposure.Agentic.Security.M2M.ExternalIDP.Basic.Password = secretRef
			})
		}
	}
	if exposure.Agentic.Security.M2M.Basic != nil && exposure.Agentic.Security.M2M.Basic.Password != "" {
		updateSecretRef(log, availableSecrets, makeKey(exposure.Agentic.BasePath, "basicAuth/password"), "agentic basicAuth password not found in available secrets", func(secretRef string) {
			exposure.Agentic.Security.M2M.Basic.Password = secretRef
		})
	}
}

func updateSecretRef(log logr.Logger, availableSecrets map[string]string, key, missingMessage string, setSecret func(string)) {
	secretRef, ok := secretsapi.FindSecretId(availableSecrets, key)
	if !ok {
		log.V(1).Info(missingMessage)
		return
	}

	setSecret(secretRef)
}

func OnboardApplication(ctx context.Context, rover *roverv1.Rover, secretManager secretsapi.SecretManager) error {
	log := logr.FromContextOrDiscard(ctx)

	if !config.FeatureSecretManager.IsEnabled() {
		log.Info("Secret Manager integration is disabled, skipping onboarding")
		return nil
	}

	if secretManager == nil {
		return nil
	}

	envName, ok := controller.GetEnvironment(rover)
	if !ok {
		return apierrors.NewBadRequest("environment label is required")
	}

	// TODO: Get team ID from rover or context
	parts := strings.SplitN(rover.GetNamespace(), "--", 2)
	if len(parts) != 2 {
		return apierrors.NewBadRequest("namespace must be in the format <envName>--<teamId>>")
	}
	if req, err := admission.RequestFromContext(ctx); err == nil && req.DryRun != nil && *req.DryRun {
		return nil
	}
	teamId := parts[1]
	appId := rover.GetName()

	options := []secretsapi.OnboardingOption{}
	if rover.Spec.ClientSecret != "" && !secretsapi.IsRef(rover.Spec.ClientSecret) {
		log.V(1).Info("Setting clientSecret for application")
		options = append(options, secretsapi.WithSecretValue("clientSecret", rover.Spec.ClientSecret))
	}
	externalSecrets := GetExternalSecrets(ctx, rover)
	if len(externalSecrets) > 0 {
		for key, value := range externalSecrets {
			if secretsapi.IsRef(value) {
				log.V(1).Info("Skipping external secret as it is a reference", "key", key)
				continue
			}
			log.V(1).Info("Setting external secret for application", "key", key)
			options = append(options, secretsapi.WithSecretValue(key, value))
		}
	}

	log.V(0).Info("Onboarding application", "envName", envName, "teamId", teamId, "appId", appId, "externalSecrets", len(externalSecrets))

	availableSecrets, err := secretManager.UpsertApplication(ctx, envName, teamId, appId, options...)
	if err != nil {
		log.Error(err, "Failed to onboard application", "envName", envName, "teamId", teamId, "appId", appId)
		return apierrors.NewInternalError(errors.New("failed to onboard application"))
	}

	rover.Spec.ClientSecret, ok = secretsapi.FindSecretId(availableSecrets, "clientSecret")
	if !ok {
		log.Info("clientSecret not found in available secrets", "availableSecrets", availableSecrets)
		return apierrors.NewInternalError(errors.New("clientSecret not found in available secrets"))
	}

	if err := SetExternalSecrets(ctx, rover, availableSecrets); err != nil {
		log.Error(err, "Failed to set external secrets for application", "availableSecrets", availableSecrets)
		return apierrors.NewInternalError(errors.New("failed to set external secrets for application"))
	}

	log.V(0).Info("Successfully onboarded application", "envName", envName, "teamId", teamId, "appId", appId)

	return nil
}
