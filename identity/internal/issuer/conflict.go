// SPDX-FileCopyrightText: 2026 Deutsche Telekom AG
// SPDX-License-Identifier: Apache-2.0

package issuer

import (
	"context"
	"fmt"
	"slices"

	"k8s.io/apimachinery/pkg/fields"
	"sigs.k8s.io/controller-runtime/pkg/client"

	identityv1 "github.com/telekom/controlplane/identity/api/v1"
)

// Conflict returns the first overlapping registration in the environment. Use
// the API reader: a just-created provider may not yet be in the manager cache.
func Conflict(ctx context.Context, reader client.Reader, provider *identityv1.ExternalIdentityProvider) (string, error) {
	var providers identityv1.ExternalIdentityProviderList
	// Scope by the environment namespace intentionally. Changing the mutable
	// environment label must not release an immutable issuer registration.
	if err := reader.List(ctx, &providers, client.InNamespace(provider.Namespace),
		client.MatchingFieldsSelector{Selector: fields.OneTermNotEqualSelector("metadata.name", provider.Name)}); err != nil {
		return "", fmt.Errorf("listing external identity providers: %w", err)
	}

	// A terminating provider still owns its issuers until deletion completes.
	for i := range providers.Items {
		other := &providers.Items[i]
		for _, url := range provider.Spec.Issuers {
			if slices.Contains(other.Spec.Issuers, url) {
				return fmt.Sprintf("issuer %q is already registered by ExternalIdentityProvider %q", url, other.Name), nil
			}
		}
	}
	return "", nil
}
