// Copyright 2025 Deutsche Telekom IT GmbH
//
// SPDX-License-Identifier: Apache-2.0

package api

import "strings"

const (
	// SharedScope is the reserved scope for secrets that are shared across Environments.
	// It occupies the environment slot of a secret ID, so it must not be used as the name
	// of an Environment.
	SharedScope = "shared"

	idSeparator = ":"
	idParts     = 5
)

// EnvironmentSecretRef returns the reference of the environment-level secret stored at path.
// The reference has no checksum and therefore always resolves to the current value.
// It performs no lookup.
func EnvironmentSecretRef(env, path string) string {
	return ToRef(strings.Join([]string{env, "", "", path, ""}, idSeparator))
}

// SharedSecretRef returns the reference of the secret stored at path in the SharedScope.
func SharedSecretRef(path string) string {
	return EnvironmentSecretRef(SharedScope, path)
}

// IsEnvironmentSecretRef reports whether ref points to the environment-level secret stored at
// path in env, regardless of its checksum.
func IsEnvironmentSecretRef(ref, env, path string) bool {
	id, ok := FromRef(ref)
	if !ok {
		return false
	}
	parts := strings.Split(id, idSeparator)
	return len(parts) == idParts &&
		parts[0] == env && parts[1] == "" && parts[2] == "" && parts[3] == path
}
