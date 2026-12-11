// Copyright 2025 Deutsche Telekom IT GmbH
//
// SPDX-License-Identifier: Apache-2.0

package realm

import (
	"context"
	"errors"
	"fmt"

	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"sigs.k8s.io/controller-runtime/pkg/log"

	"github.com/telekom/controlplane/common/pkg/changeset"
	"github.com/telekom/controlplane/common/pkg/condition"
	"github.com/telekom/controlplane/common/pkg/errors/ctrlerrors"
	"github.com/telekom/controlplane/common/pkg/handler"
	"github.com/telekom/controlplane/common/pkg/types"
	identityv1 "github.com/telekom/controlplane/identity/api/v1"
	"github.com/telekom/controlplane/identity/internal/handler/identityprovider"
	"github.com/telekom/controlplane/identity/pkg/keycloak"
	secrets "github.com/telekom/controlplane/secret-manager/api"
)

var _ handler.Handler[*identityv1.Realm] = &HandlerRealm{}

type HandlerRealm struct {
	ServiceFactory keycloak.ServiceFactory
	// Gate decides on the Keycloak changes of a Realm as one bundle. nil writes directly.
	Gate *changeset.Gate
}

// NewHandlerRealm creates a HandlerRealm with the given ClientFactory.
func NewHandlerRealm(factory keycloak.ServiceFactory) *HandlerRealm {
	return &HandlerRealm{ServiceFactory: factory}
}

func (h *HandlerRealm) CreateOrUpdate(ctx context.Context, realm *identityv1.Realm) error {
	logger := log.FromContext(ctx)
	if realm == nil {
		return fmt.Errorf("realm is nil")
	}

	if err := keycloak.ValidateRealmAttributes(realm.Spec.Attributes); err != nil {
		return ctrlerrors.BlockedErrorf("invalid realm attributes: %s", err)
	}

	identityProvider, err := identityprovider.GetIdentityProviderByName(ctx, realm.Spec.IdentityProvider)
	if err != nil {
		if apierrors.IsNotFound(err) {
			return ctrlerrors.BlockedErrorf("IdentityProvider %q not found", realm.Spec.IdentityProvider.String())
		}
		return err
	}

	realm.Status.AdminClientId = identityProvider.Spec.AdminClientId
	realm.Status.AdminUserName = identityProvider.Spec.AdminUserName
	realm.Status.AdminPassword = identityProvider.Spec.AdminPassword
	realm.Status.AdminUrl = identityProvider.Status.AdminUrl
	realm.Status.AdminTokenUrl = identityProvider.Status.AdminTokenUrl
	realm.Status.Connection = connectionOf(identityProvider)

	err = ValidateRealmManagementStatus(&realm.Status)
	if err != nil {
		return ctrlerrors.BlockedErrorf("IdentityProvider %q is not valid: %s", realm.Spec.IdentityProvider.String(), err)
	}

	// Create a copy of the realmStatus so that we NEVER modify the original status
	// and accidentally write the secrets back to the cluster
	replacedRealmStatus := realm.Status.DeepCopy()
	replacedRealmStatus.AdminPassword, err = secrets.Get(ctx, realm.Status.AdminPassword)
	if err != nil {
		return fmt.Errorf("failed to retrieve password from secret manager: %w", err)
	}

	realmClient, release, err := h.ServiceFactory.ServiceFor(ctx, realm, *replacedRealmStatus)
	if err != nil {
		return fmt.Errorf("failed to get keycloak client: %w", err)
	}
	defer release()

	// The Keycloak changes of the Realm are planned, decided on as one bundle and only then
	// written. In a plan, target is a copy that is discarded unless the plan is applied.
	var resolvedIssuer string
	build := func(ctx context.Context, target *identityv1.Realm) error {
		syncResult, err := realmClient.CreateOrReplaceRealm(ctx, target)
		if err != nil {
			return fmt.Errorf("failed to create or update realm: %w", err)
		}
		// Record ownership right away: the status is also written when a later
		// step fails, so removed keys can still be cleaned up next time.
		target.Status.ManagedAttributes = syncResult.ManagedAttributes

		issuerUrl, err := realmClient.ResolveIssuerUrl(ctx, target.Name, syncResult.FrontendUrl)
		if err != nil {
			// Never keep an issuer that could not be confirmed. In a plan, target is a
			// copy that is discarded on error, so the Realm itself is cleared too.
			target.Status.IssuerUrl = ""
			realm.Status.IssuerUrl = ""
			return fmt.Errorf("failed to resolve issuer URL: %w", err)
		}
		if issuerUrl != target.Status.IssuerUrl {
			logger.Info("resolved realm issuer", "issuerUrl", issuerUrl)
		}
		target.Status.IssuerUrl = issuerUrl
		resolvedIssuer = issuerUrl

		// If secret rotation is configured, ensure the Keycloak realm has the
		// corresponding client-policy profile + policy. Otherwise, remove any
		// previously created profile + policy so they don't linger.
		if target.SupportsGracefulSecretRotation() {
			logger.Info("configuring secret rotation policy for realm", "realm", target.Name, "policy", target.Spec.SecretRotation)
			if err := realmClient.ConfigureSecretRotationPolicy(
				ctx, target.Name, target.Spec.SecretRotation,
			); err != nil {
				return fmt.Errorf("failed to configure secret rotation policy: %w", err)
			}
		} else {
			if err := realmClient.DeleteSecretRotationPolicy(ctx, target.Name); err != nil {
				return fmt.Errorf("failed to delete secret rotation policy: %w", err)
			}
		}

		// Configure the managed client scope for custom claims. This is
		// always called — an empty claims slice removes the scope if it exists.
		if err := realmClient.ConfigureClientScopes(ctx, target.Name, target.Spec.Claims); err != nil {
			return fmt.Errorf("failed to configure client scopes: %w", err)
		}
		return nil
	}
	if err := changeset.Run(ctx, h.Gate, realm, "Realm", build); err != nil {
		// TODO(migration-mode-cleanup): temporary, remove after the migration has been completed.
		// A new Realm CR has no issuer yet. While Migration Mode blocks its first plan it stays
		// Ready (see ADR-0009), so publish the issuer the plan resolved for its dependents, but
		// only if Keycloak already serves it. A confirmed issuer is kept.
		if errors.As(err, new(changeset.MigrationBlockedError)) && realm.Status.IssuerUrl == "" &&
			servesPlannedIssuer(realm.Status.Migration) {
			realm.Status.IssuerUrl = resolvedIssuer
		}
		return err
	}

	realm.SetCondition(condition.NewDoneProcessingCondition("Created Realm"))
	realm.SetCondition(condition.NewReadyCondition(condition.ReasonProvisioned, "Realm is ready"))

	return nil
}

// TODO(migration-mode-cleanup): temporary, remove after the migration has been completed.
//
// servesPlannedIssuer reports whether Keycloak already serves the issuer a blocked plan
// resolved: the realm exists and its frontendUrl does not change. A truncated status
// cannot confirm it.
func servesPlannedIssuer(status *types.MigrationStatus) bool {
	if status == nil || status.Truncated {
		return false
	}
	for _, change := range status.Changes {
		if change.Kind != "realm" {
			continue
		}
		if change.Operation == changeset.OperationCreate {
			return false
		}
		for _, diff := range change.Diffs {
			if diff.Path == "$.attributes."+keycloak.FrontendUrlAttribute {
				return false
			}
		}
	}
	return true
}

func (h *HandlerRealm) Delete(ctx context.Context, realm *identityv1.Realm) error {
	logger := log.FromContext(ctx)
	logger.Info("RealmHandler Delete", "realm", realm.Name, "namespace", realm.Namespace)

	adminPassword, err := secrets.Get(ctx, realm.Status.AdminPassword)
	if err != nil {
		return fmt.Errorf("failed to retrieve password from secret manager: %w", err)
	}

	// Use a copy of the status with the resolved password so we never
	// overwrite the original realm.Status.AdminPassword (which may be
	// a secret-manager reference) with plaintext.
	resolvedStatus := *realm.Status.DeepCopy()
	resolvedStatus.AdminPassword = adminPassword

	realmClient, release, err := h.ServiceFactory.ServiceFor(ctx, realm, resolvedStatus)
	if err != nil {
		return fmt.Errorf("failed to get keycloak client: %w", err)
	}
	defer release()

	err = changeset.Run(ctx, h.Gate, realm, "Realm", func(ctx context.Context, target *identityv1.Realm) error {
		return realmClient.DeleteRealm(ctx, target.Name)
	})
	if err != nil {
		return fmt.Errorf("failed to delete realm: %w", err)
	}

	return nil
}

// connectionOf describes the admin connection derived from idp.
func connectionOf(idp *identityv1.IdentityProvider) *identityv1.RealmConnection {
	conn := &identityv1.RealmConnection{IdentityProvider: *types.ObjectRefFromObject(idp)}
	if idp.Spec.TLS != nil {
		conn.TLS = &identityv1.RealmConnectionTLS{
			Namespace:    idp.Namespace,
			ConfigMapRef: idp.Spec.TLS.ConfigMapRef,
		}
	}
	return conn
}
