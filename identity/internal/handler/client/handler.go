// Copyright 2025 Deutsche Telekom IT GmbH
//
// SPDX-License-Identifier: Apache-2.0

package client

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/go-logr/logr"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"sigs.k8s.io/controller-runtime/pkg/log"

	"github.com/telekom/controlplane/common/pkg/changeset"
	"github.com/telekom/controlplane/common/pkg/condition"
	"github.com/telekom/controlplane/common/pkg/errors/ctrlerrors"
	"github.com/telekom/controlplane/common/pkg/handler"
	identityv1 "github.com/telekom/controlplane/identity/api/v1"
	realmHandler "github.com/telekom/controlplane/identity/internal/handler/realm"
	"github.com/telekom/controlplane/identity/pkg/keycloak"
	secrets "github.com/telekom/controlplane/secret-manager/api"
)

var _ handler.Handler[*identityv1.Client] = &HandlerClient{}

type HandlerClient struct {
	ServiceFactory keycloak.ServiceFactory
	Gate           *changeset.Gate
}

// NewHandlerClient creates a HandlerClient with the given ClientFactory.
func NewHandlerClient(factory keycloak.ServiceFactory, gate *changeset.Gate) *HandlerClient {
	return &HandlerClient{ServiceFactory: factory, Gate: gate}
}

func (h *HandlerClient) CreateOrUpdate(ctx context.Context, client *identityv1.Client) (err error) {
	if client == nil {
		return fmt.Errorf("client is nil")
	}

	logger := logr.FromContextOrDiscard(ctx)

	client.Status.Migration = nil
	if h.Gate.Mode() != changeset.ModeOff {
		// The controller stamps all conditions even on blocked reconciles. Do not
		// let an old generation's rotation suppress the newly planned rotation.
		if c := meta.FindStatusCondition(client.Status.Conditions, identityv1.SecretRotationConditionType); c != nil && c.ObservedGeneration != client.Generation {
			meta.RemoveStatusCondition(&client.Status.Conditions, identityv1.SecretRotationConditionType)
		}
	}
	// audit:ignore 13-environment-isolation/unscoped-get secret-manager API, not a raw Kubernetes or object-store client
	resolvedSecret, err := secrets.Get(ctx, client.Spec.ClientSecret)
	if err != nil {
		return fmt.Errorf("failed to get client secret from secret-manager: %w", err)
	}

	ready, realm, err := h.resolveRealm(ctx, client)
	if err != nil {
		return err
	}
	mapToClientStatus(&realm.Status, realm.Spec.AllowedOrigins, &client.Status)

	realmClient, release, err := h.ServiceFactory.ServiceFor(ctx, realm, realm.Status)
	if err != nil {
		return fmt.Errorf("failed to get keycloak client: %w", err)
	}
	defer release()

	supportsRotation := realm.SupportsGracefulSecretRotation() && client.SupportsSecretRotation()

	// Determine whether forceSecretRotation was already triggered for this
	// generation. If the SecretRotation condition is Accepted with an
	// ObservedGeneration matching the current generation, a previous
	// reconciliation rotated the secret but did not finish the update.
	// We skip forceSecretRotation to prevent evicting the original secret
	// from Keycloak's rotated slot.
	skipForceRotation := supportsRotation && shouldSkipForceRotation(client)

	ctx = keycloak.WithClientCache(ctx)

	// The Keycloak changes of the Client are planned, decided on as one bundle and only then
	// written. In a plan, target is a copy that is discarded unless the plan is applied.
	build := func(ctx context.Context, target *identityv1.Client) error {
		// Use a copy of the client with the resolved secret so the original
		// client.Spec.ClientSecret (which may be a secret-manager reference)
		// is never overwritten with plaintext.
		withSecret := target.DeepCopy()
		withSecret.Spec.ClientSecret = resolvedSecret
		if writeErr := realmClient.CreateOrReplaceClient(ctx, realm.Name, withSecret, keycloak.ClientUpdateOptions{
			SupportsGracefulRotation: supportsRotation,
			SkipForceRotation:        skipForceRotation,
			// Mark the rotation as accepted once it is written. If the client
			// update fails afterwards, the controller persists this condition
			// so that the next reconciliation skips the destructive rotation.
			BeforeForceRotation: func() {
				logger.Info("Marking secret rotation as accepted", "client", target.Name)
				accepted := identityv1.NewSecretRotationAcceptedCondition()
				setSecretRotationCondition(target, &accepted)
			},
		}); writeErr != nil {
			return fmt.Errorf("failed to create or update client: %w", writeErr)
		}
		target.Status.ClientUid = withSecret.Status.ClientUid
		return nil
	}
	if !ready || (h.Gate.Mode() != changeset.ModeOff && realm.Status.Migration != nil) {
		return h.planOnly(ctx, client, ready, build)
	}
	if runErr := changeset.Run(ctx, h.Gate, client, "Client", build); runErr != nil {
		return runErr
	}

	clientCopy := client.DeepCopy()
	clientCopy.Spec.ClientSecret = resolvedSecret

	if err := syncRotationStatus(ctx, client, realmClient, realm.Name, clientCopy, supportsRotation); err != nil {
		return err
	}

	client.SetCondition(condition.NewDoneProcessingCondition("Created Client"))
	client.SetCondition(condition.NewReadyCondition(condition.ReasonProvisioned, "Client is ready"))

	return nil
}

// resolveRealm fetches the referenced Realm through the environment-scoped client in ctx
// and validates its status once ready.
func (h *HandlerClient) resolveRealm(ctx context.Context, client *identityv1.Client) (bool, *identityv1.Realm, error) {
	ready, realm, err := realmHandler.GetRealmByName(ctx, client.Spec.Realm, h.Gate.Mode() == changeset.ModeOff)
	if err != nil {
		if apierrors.IsNotFound(err) {
			return false, nil, ctrlerrors.BlockedErrorf("Realm %q not found", client.Spec.Realm.String())
		}
		return false, nil, err
	}
	if ready {
		if err = realmHandler.ValidateRealmStatus(&realm.Status); err != nil {
			return false, nil, ctrlerrors.BlockedErrorf("Realm %q is not valid: %s", client.Spec.Realm.String(), err)
		}
	}
	return ready, realm, nil
}

// planOnly records the pending Keycloak changes of client in status.migration while its
// Realm is usable but not ready, or ready with changes that Migration Mode blocked (see
// ADR-0013). Nothing is written, even if the plan is approved.
func (h *HandlerClient) planOnly(ctx context.Context, client *identityv1.Client, realmReady bool, build func(context.Context, *identityv1.Client) error) error {
	plan := changeset.NewPlan()
	if err := build(changeset.WithPlan(ctx, plan), client.DeepCopy()); err != nil {
		return fmt.Errorf("planning Client: %w", err)
	}
	if len(plan.Changes()) > 0 {
		client.SetMigrationStatus(plan.Status(plan.Hash(), h.Gate.Mode()))
	}
	if !realmReady {
		return ctrlerrors.BlockedErrorf("Realm %q is not ready", client.Spec.Realm.String())
	}
	// A Client waiting only for its Realm's blocked changes stays Ready, like the Realm (see ADR-0009).
	return changeset.MigrationBlockedError{
		CtrlError: ctrlerrors.BlockedErrorf("migration mode: Realm %q has blocked changes", client.Spec.Realm.String()),
	}
}

// shouldSkipForceRotation reports whether the force-rotation step should be
// skipped for this reconcile cycle. It returns true only while the
// SecretRotation condition is Accepted for the current generation: the secret
// was rotated, but the client update did not finish. Rotated or Completed do
// not skip, so a new secret of the same generation is rotated gracefully.
func shouldSkipForceRotation(client *identityv1.Client) bool {
	cond := meta.FindStatusCondition(client.GetConditions(), identityv1.SecretRotationConditionType)
	return cond != nil && cond.Reason == identityv1.SecretRotationReasonAccepted && cond.ObservedGeneration == client.Generation
}

// syncRotationStatus updates client.Status rotation fields after a successful
// CreateOrReplaceClient call. When supportsRotation is false it clears any
// stale fields and the SecretRotation condition left from a previous opt-in.
func syncRotationStatus(ctx context.Context, client *identityv1.Client, realmClient keycloak.KeycloakService, realmName string, clientCopy *identityv1.Client, supportsRotation bool) error {
	if !supportsRotation {
		client.Status.RotatedClientSecret = ""
		client.Status.RotatedSecretExpiresAt = nil
		client.Status.SecretExpiresAt = nil
		meta.RemoveStatusCondition(&client.Status.Conditions, identityv1.SecretRotationConditionType)
		return nil
	}

	logger := logr.FromContextOrDiscard(ctx)

	rotationInfo, err := realmClient.GetClientSecretRotationInfo(ctx, realmName, clientCopy)
	if err != nil {
		return fmt.Errorf("failed to check client secret rotation info: %w", err)
	}

	if rotationInfo.RotatedSecret != "" {
		updateActiveRotationStatus(client, rotationInfo)
	} else {
		clearRotationStatus(logger, client)
	}

	// --- Current secret expiry: read directly from Keycloak's attribute ---
	if rotationInfo.SecretExpiresAt != nil {
		expiresAt := time.Unix(*rotationInfo.SecretExpiresAt, 0)
		client.Status.SecretExpiresAt = &metav1.Time{Time: expiresAt.UTC()}
	} else {
		client.Status.SecretExpiresAt = nil
	}

	return nil
}

// updateActiveRotationStatus sets the rotation status fields when a rotated
// (old) secret is present in Keycloak. If the original secret was a
// secret-manager reference the rotated value is not exposed in the status.
func updateActiveRotationStatus(client *identityv1.Client, rotationInfo *keycloak.ClientSecretRotationInfo) {
	// Do not expose the plaintext rotated secret when the original was a reference.
	if !secrets.IsRef(client.Spec.ClientSecret) {
		client.Status.RotatedClientSecret = rotationInfo.RotatedSecret
	} else {
		client.Status.RotatedClientSecret = ""
	}

	// Use the expiration timestamp directly from Keycloak's client
	// attributes (epoch seconds). This is the final expiry — no grace
	// period arithmetic is needed on our side.
	if rotationInfo.RotatedExpiresAt != nil {
		expiresAt := time.Unix(*rotationInfo.RotatedExpiresAt, 0)
		client.Status.RotatedSecretExpiresAt = &metav1.Time{Time: expiresAt.UTC()}
	} else {
		client.Status.RotatedSecretExpiresAt = nil
	}

	if rotationInfo.RotatedCreatedAt != nil {
		// Only transition to Rotated if the condition is not already
		// in the Rotated state. This avoids resetting LastTransitionTime
		// on every reconciliation which would cause a status update loop.
		existing := meta.FindStatusCondition(client.Status.Conditions, identityv1.SecretRotationConditionType)
		if existing == nil || existing.Reason != identityv1.SecretRotationReasonRotated {
			createdAt := time.Unix(*rotationInfo.RotatedCreatedAt, 0)
			rotated := identityv1.NewSecretRotatedCondition(createdAt)
			setSecretRotationCondition(client, &rotated)
		}
	}
}

func setSecretRotationCondition(client *identityv1.Client, rotationCondition *metav1.Condition) {
	rotationCondition.ObservedGeneration = client.Generation
	client.SetCondition(*rotationCondition)
}

// clearRotationStatus removes the rotated-secret status fields and, when a
// rotation was previously active (Accepted or Rotated), transitions the
// condition to Completed.
func clearRotationStatus(logger logr.Logger, client *identityv1.Client) {
	logger.Info("No rotated secret in Keycloak, clearing rotation status", "client", client.Name)

	// No rotation in progress — clear the status fields.
	client.Status.RotatedClientSecret = ""
	client.Status.RotatedSecretExpiresAt = nil

	// Only mark as Completed if a rotation was previously active
	// (Accepted or Rotated). Avoid setting a misleading condition
	// on clients that were never rotated.
	existing := meta.FindStatusCondition(client.Status.Conditions, identityv1.SecretRotationConditionType)
	if existing == nil {
		return
	}
	if existing.Reason == identityv1.SecretRotationReasonAccepted || existing.Reason == identityv1.SecretRotationReasonRotated {
		completed := identityv1.NewSecretRotationCompletedCondition()
		setSecretRotationCondition(client, &completed)
	}
}

func (h *HandlerClient) Delete(ctx context.Context, obj *identityv1.Client) error {
	logger := log.FromContext(ctx)
	logger.Info("ClientHandler Delete", "client", obj)

	ready, realm, err := realmHandler.GetRealmByName(ctx, obj.Spec.Realm, true)
	if err != nil {
		if apierrors.IsNotFound(err) {
			logger.Info("Realm not found, skipping Keycloak client deletion", "realm", obj.Spec.Realm.String())
			return nil
		}
		// If the realm exists but is not ready (BlockedError), skip deletion
		// rather than blocking the finalizer — the Keycloak client will be
		// orphaned but the CR can be cleaned up.
		var be ctrlerrors.BlockedError
		if errors.As(err, &be) && be.IsBlocked() {
			logger.Info("Realm not ready, skipping Keycloak client deletion", "realm", obj.Spec.Realm.String())
			return nil
		}
		return err
	}

	if realm == nil || !ready {
		logger.Info("Realm not ready, skipping Keycloak client deletion", "realm", obj.Spec.Realm.String())
		return nil
	}

	svc, release, err := h.ServiceFactory.ServiceFor(ctx, realm, realm.Status)
	if err != nil {
		return fmt.Errorf("failed to get keycloak client: %w", err)
	}
	defer release()

	err = changeset.Run(keycloak.WithClientCache(ctx), h.Gate, obj, "Client", func(ctx context.Context, target *identityv1.Client) error {
		return svc.DeleteClient(ctx, realm.Name, target)
	})
	if err != nil {
		return fmt.Errorf("failed to delete client: %w", err)
	}

	return nil
}

func mapToClientStatus(realmStatus *identityv1.RealmStatus, allowedOrigins []string, clientStatus *identityv1.ClientStatus) {
	if clientStatus == nil {
		clientStatus = &identityv1.ClientStatus{}
	}

	clientStatus.IssuerUrl = realmStatus.IssuerUrl
	clientStatus.AllowedOrigins = slices.Clone(allowedOrigins)
}
