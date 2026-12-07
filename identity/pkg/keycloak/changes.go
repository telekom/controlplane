// Copyright 2026 Deutsche Telekom IT GmbH
//
// SPDX-License-Identifier: Apache-2.0

package keycloak

import (
	"context"
	"fmt"

	"github.com/telekom/controlplane/common/pkg/changeset"
)

// Keycloak entity kinds of the change pipeline.
const (
	kindRealm                = "realm"
	kindClient               = "client"
	kindClientScope          = "client_scope"
	kindProtocolMapper       = "protocol_mapper"
	kindClientPolicy         = "client_policy"
	kindClientProfile        = "client_profile"
	kindClientSecretRotation = "client_secret_rotation"
)

// EntityKinds are the Keycloak entity kinds of the change pipeline. The migration ignore
// list may only name these.
var EntityKinds = []string{
	kindRealm, kindClient, kindClientScope, kindProtocolMapper,
	kindClientPolicy, kindClientProfile, kindClientSecretRotation,
}

// write executes do for the entity ref as far as the gate allows (see
// changeset.Gate.CheckWrite). An existing entity whose current state already equals
// desired is not a change. A create that a plan records registers a placeholder ID
// (see changeset.PlannedID), so that its sub-resources count as absent.
func (k *keycloakService) write(ctx context.Context, ref changeset.Ref, desired, current any, exists bool,
	do func(context.Context) error, maskers ...changeset.Masker,
) error {
	if exists {
		diffs, err := changeset.Compare(desired, current, maskers...)
		if err != nil {
			return fmt.Errorf("comparing %s %q: %w", ref.Kind, ref.Name, err)
		}
		if len(diffs) == 0 {
			return nil
		}
	}
	write, err := k.gate.CheckWrite(ctx, ref, desired, current, exists, maskers...)
	if err != nil || !write {
		if err == nil && !exists {
			changeset.PlannedID(ctx, ref.Kind, ref.Name)
		}
		return err
	}
	return do(ctx)
}

// realmPlanned reports whether the realm exists only in the plan of ctx. Its
// sub-resources cannot be read from Keycloak yet and count as absent.
func realmPlanned(ctx context.Context, realmName string) bool {
	_, planned := changeset.LookupPlanned(ctx, kindRealm, realmName)
	return planned
}

// realmParents returns the parents of an entity inside the realm.
func realmParents(realmName string) map[string]string {
	return map[string]string{kindRealm: realmName}
}

// stringConfig returns config with every value formatted as Keycloak returns it: Keycloak
// stores configuration values as strings, while the operator may send numbers or bools.
//
//nolint:gocritic // The generated API represents optional configuration as a pointer to a map.
func stringConfig(config *map[string]interface{}) map[string]string {
	if config == nil {
		return nil
	}
	out := make(map[string]string, len(*config))
	for k, v := range *config {
		out[k] = fmt.Sprintf("%v", v)
	}
	return out
}
