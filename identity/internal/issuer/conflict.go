// SPDX-FileCopyrightText: 2026 Deutsche Telekom AG
// SPDX-License-Identifier: Apache-2.0

package issuer

import (
	"context"
	"fmt"
	"slices"

	"k8s.io/apimachinery/pkg/fields"
	"k8s.io/apimachinery/pkg/util/sets"
	"sigs.k8s.io/controller-runtime/pkg/client"

	identityv1 "github.com/telekom/controlplane/identity/api/v1"
	"github.com/telekom/controlplane/identity/internal/index"
)

// Peers finds other registrations sharing any exact issuer in the manager cache.
func Peers(ctx context.Context, cache client.Reader, provider *identityv1.ExternalIdentityProvider) (
	sets.Set[client.ObjectKey], error,
) {
	peers := sets.New[client.ObjectKey]()
	for _, url := range provider.Spec.Issuers {
		var matches identityv1.ExternalIdentityProviderList
		// The namespace isolates the environment, even if a peer loses its label.
		if err := cache.List(ctx, &matches, client.InNamespace(provider.Namespace),
			client.MatchingFields{index.FieldSpecIssuers: url}); err != nil {
			return nil, fmt.Errorf("looking up providers by issuer: %w", err)
		}
		for i := range matches.Items {
			peer := &matches.Items[i]
			if peer.Name != provider.Name {
				peers.Insert(client.ObjectKeyFromObject(peer))
			}
		}
	}
	return peers, nil
}

// Conflict reports an overlapping registration in the environment. Use
// the API reader: a just-created provider may not yet be in the manager cache.
func Conflict(ctx context.Context, reader client.Reader, provider *identityv1.ExternalIdentityProvider) (string, error) {
	var providers identityv1.ExternalIdentityProviderList
	// Scope by the environment namespace intentionally. Changing the mutable
	// environment label must not release an immutable issuer registration.
	if err := reader.List(ctx, &providers, client.InNamespace(provider.Namespace),
		client.MatchingFieldsSelector{Selector: fields.OneTermNotEqualSelector("metadata.name", provider.Name)}); err != nil {
		return "", fmt.Errorf("listing external identity providers: %w", err)
	}

	// Report a stable name across list orders. Terminating providers still
	// reserve their issuers until deletion completes.
	var name, shared string
	for i := range providers.Items {
		other := &providers.Items[i]
		if name != "" && other.Name >= name {
			continue
		}
		for _, url := range provider.Spec.Issuers {
			if slices.Contains(other.Spec.Issuers, url) {
				name, shared = other.Name, url
				break
			}
		}
	}
	if name == "" {
		return "", nil
	}
	return fmt.Sprintf("issuer %q is already registered by ExternalIdentityProvider %q", shared, name), nil
}
