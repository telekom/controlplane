// Copyright 2026 Deutsche Telekom IT GmbH
//
// SPDX-License-Identifier: Apache-2.0

package keycloak

import (
	"context"
	"fmt"
	"strconv"

	"github.com/telekom/controlplane/common/pkg/changeset"
	"github.com/telekom/controlplane/identity/pkg/api"
)

type clientCacheKey struct{}

type clientCache struct {
	realm    string
	clientID string
	fetched  bool
	client   *api.ClientRepresentation
}

// WithClientCache scopes a single-reconcile Keycloak client lookup cache to ctx so
// planning, applying, and unchanged rotation-status checks share one read. Any write
// or delete invalidates the cache.
func WithClientCache(ctx context.Context) context.Context {
	return context.WithValue(ctx, clientCacheKey{}, &clientCache{})
}

func clientCacheFrom(ctx context.Context) *clientCache {
	if cache, ok := ctx.Value(clientCacheKey{}).(*clientCache); ok {
		return cache
	}
	return nil
}

func clearClientCache(ctx context.Context) {
	if cache := clientCacheFrom(ctx); cache != nil {
		*cache = clientCache{}
	}
}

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
		if f, ok := v.(float64); ok {
			out[k] = strconv.FormatFloat(f, 'f', -1, 64)
		} else {
			out[k] = fmt.Sprint(v)
		}
	}
	return out
}
