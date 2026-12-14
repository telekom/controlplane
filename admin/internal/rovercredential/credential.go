// Copyright 2025 Deutsche Telekom IT GmbH
//
// SPDX-License-Identifier: Apache-2.0

package rovercredential

import (
	"context"
	"errors"
	"fmt"
	"strings"

	ctrlerrors "github.com/telekom/controlplane/common/pkg/errors/ctrlerrors"
	secretsapi "github.com/telekom/controlplane/secret-manager/api"
)

// Path returns the environment secret path for a zone's rover client.
func Path(zone string) string {
	return fmt.Sprintf("zones/%s/admin/rover/clientSecret", zone)
}

// Resolve validates and resolves a configured rover client secret reference.
func Resolve(ctx context.Context, manager secretsapi.SecretManager, enabled bool, environment, zone, ref string) (string, error) {
	if !enabled || manager == nil {
		return "", ctrlerrors.BlockedErrorf("rover client secret reference requires secret-manager")
	}
	id, ok := secretsapi.FromRef(ref)
	parts := strings.Split(id, ":")
	if !ok || len(parts) != 5 || environment == "" || !isAllowedEnvironment(parts[0], environment) ||
		parts[1] != "" || parts[2] != "" || parts[3] != Path(zone) ||
		strings.ContainsAny(parts[4], "<>") {
		return "", ctrlerrors.BlockedErrorf("rover client secret reference must point to the zone's environment-scoped rover secret")
	}
	return resolve(ctx, manager, ref)
}

// Compare checks an existing inline or referenced credential against the configured value.
func Compare(ctx context.Context, manager secretsapi.SecretManager, environment, existing, desired string) error {
	if existing == "" {
		return ctrlerrors.BlockedErrorf("existing rover admin client has no client secret")
	}
	value := existing
	if secretsapi.IsRef(existing) {
		id, _ := secretsapi.FromRef(existing)
		parts := strings.Split(id, ":")
		if len(parts) != 5 || !isAllowedEnvironment(parts[0], environment) {
			return ctrlerrors.BlockedErrorf("existing rover client secret reference does not belong to the zone environment")
		}
		var err error
		value, err = resolve(ctx, manager, existing)
		if err != nil {
			return err
		}
	}
	if value != desired {
		return ctrlerrors.BlockedErrorf("configured rover client secret conflicts with existing client")
	}
	return nil
}

func resolve(ctx context.Context, manager secretsapi.SecretManager, ref string) (string, error) {
	value, err := manager.Get(ctx, ref)
	if err != nil {
		var blocked ctrlerrors.BlockedError
		if errors.As(err, &blocked) && blocked.IsBlocked() {
			return "", ctrlerrors.BlockedErrorf("rover client secret reference cannot be resolved")
		}
		return "", ctrlerrors.RetryableErrorf("failed to resolve rover client secret reference")
	}
	if value == "" {
		return "", ctrlerrors.BlockedErrorf("rover client secret reference resolves to an empty value")
	}
	return value, nil
}

func isAllowedEnvironment(referenceEnvironment, environment string) bool {
	return referenceEnvironment == environment || referenceEnvironment == "shared"
}
