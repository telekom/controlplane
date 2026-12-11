// Copyright 2026 Deutsche Telekom IT GmbH
//
// SPDX-License-Identifier: Apache-2.0

package keycloak

import (
	"context"
	"fmt"
	"net/http"
	"net/url"
	"strings"

	"github.com/go-logr/logr"

	"github.com/telekom/controlplane/common/pkg/changeset"
	identityv1 "github.com/telekom/controlplane/identity/api/v1"
	"github.com/telekom/controlplane/identity/pkg/api"
	"github.com/telekom/controlplane/identity/pkg/keycloak/util"
)

type KeycloakClient interface {
	// Realm operations
	GetRealmWithResponse(ctx context.Context, realm string,
		reqEditors ...api.RequestEditorFn) (*api.GetRealmResponse, error)
	PostWithResponse(ctx context.Context, body api.PostJSONRequestBody,
		reqEditors ...api.RequestEditorFn) (*api.PostResponse, error)
	PutRealmWithResponse(ctx context.Context, realm string, body api.PutRealmJSONRequestBody,
		reqEditors ...api.RequestEditorFn) (*api.PutRealmResponse, error)
	DeleteRealmWithResponse(ctx context.Context, realm string,
		reqEditors ...api.RequestEditorFn) (*api.DeleteRealmResponse, error)

	// Client CRUD operations
	GetRealmClientsWithResponse(ctx context.Context, realm string, params *api.GetRealmClientsParams,
		reqEditors ...api.RequestEditorFn) (*api.GetRealmClientsResponse, error)
	GetRealmClientsIdWithResponse(ctx context.Context, realm, id string,
		reqEditors ...api.RequestEditorFn) (*api.GetRealmClientsIdResponse, error)
	PostRealmClientsWithResponse(ctx context.Context, realm string, body api.PostRealmClientsJSONRequestBody,
		reqEditors ...api.RequestEditorFn) (*api.PostRealmClientsResponse, error)
	PutRealmClientsIdWithResponse(ctx context.Context, realm, id string, body api.PutRealmClientsIdJSONRequestBody,
		reqEditors ...api.RequestEditorFn) (*api.PutRealmClientsIdResponse, error)
	DeleteRealmClientsIdWithResponse(ctx context.Context, realm, id string,
		reqEditors ...api.RequestEditorFn) (*api.DeleteRealmClientsIdResponse, error)

	// Secret rotation operations
	// PostRealmClientsIdClientSecretWithResponse regenerates the client secret.
	// When the secret-rotation executor is active, this moves the current
	// secret into the "rotated" slot with the configured grace period.
	PostRealmClientsIdClientSecretWithResponse(ctx context.Context, realm, id string,
		reqEditors ...api.RequestEditorFn) (*api.PostRealmClientsIdClientSecretResponse, error)

	DeleteRealmClientsIdClientSecretRotatedWithResponse(ctx context.Context, realm, id string,
		reqEditors ...api.RequestEditorFn) (*api.DeleteRealmClientsIdClientSecretRotatedResponse, error)

	// GetRealmClientsIdClientSecretRotatedWithResponse retrieves the rotated
	// (old) client secret during a graceful rotation grace period.
	GetRealmClientsIdClientSecretRotatedWithResponse(ctx context.Context, realm, id string,
		reqEditors ...api.RequestEditorFn) (*api.GetRealmClientsIdClientSecretRotatedResponse, error)

	// Client policies operations (secret rotation policy configuration)
	GetRealmClientPoliciesPoliciesWithResponse(ctx context.Context, realm string, params *api.GetRealmClientPoliciesPoliciesParams,
		reqEditors ...api.RequestEditorFn) (*api.GetRealmClientPoliciesPoliciesResponse, error)
	PutRealmClientPoliciesPoliciesWithResponse(ctx context.Context, realm string, body api.PutRealmClientPoliciesPoliciesJSONRequestBody,
		reqEditors ...api.RequestEditorFn) (*api.PutRealmClientPoliciesPoliciesResponse, error)
	GetRealmClientPoliciesProfilesWithResponse(ctx context.Context, realm string, params *api.GetRealmClientPoliciesProfilesParams,
		reqEditors ...api.RequestEditorFn) (*api.GetRealmClientPoliciesProfilesResponse, error)
	PutRealmClientPoliciesProfilesWithResponse(ctx context.Context, realm string, body api.PutRealmClientPoliciesProfilesJSONRequestBody,
		reqEditors ...api.RequestEditorFn) (*api.PutRealmClientPoliciesProfilesResponse, error)

	// Client scope operations (managed claims)
	GetRealmClientScopesWithResponse(ctx context.Context, realm string,
		reqEditors ...api.RequestEditorFn) (*api.GetRealmClientScopesResponse, error)
	PostRealmClientScopesWithResponse(ctx context.Context, realm string, body api.PostRealmClientScopesJSONRequestBody,
		reqEditors ...api.RequestEditorFn) (*api.PostRealmClientScopesResponse, error)
	DeleteRealmClientScopesIdWithResponse(ctx context.Context, realm, id string,
		reqEditors ...api.RequestEditorFn) (*api.DeleteRealmClientScopesIdResponse, error)

	// Protocol mapper operations on client scopes
	PostRealmClientScopesIdProtocolMappersModelsWithResponse(ctx context.Context, realm, id string, body api.PostRealmClientScopesIdProtocolMappersModelsJSONRequestBody,
		reqEditors ...api.RequestEditorFn) (*api.PostRealmClientScopesIdProtocolMappersModelsResponse, error)
	PutRealmClientScopesId1ProtocolMappersModelsId2WithResponse(ctx context.Context, realm, id1, id2 string, body api.PutRealmClientScopesId1ProtocolMappersModelsId2JSONRequestBody,
		reqEditors ...api.RequestEditorFn) (*api.PutRealmClientScopesId1ProtocolMappersModelsId2Response, error)
	DeleteRealmClientScopesId1ProtocolMappersModelsId2WithResponse(ctx context.Context, realm, id1, id2 string,
		reqEditors ...api.RequestEditorFn) (*api.DeleteRealmClientScopesId1ProtocolMappersModelsId2Response, error)

	// Realm default client scope assignment
	GetRealmDefaultDefaultClientScopesWithResponse(ctx context.Context, realm string,
		reqEditors ...api.RequestEditorFn) (*api.GetRealmDefaultDefaultClientScopesResponse, error)
	PutRealmDefaultDefaultClientScopesClientScopeIdWithResponse(ctx context.Context, realm, clientScopeId string,
		reqEditors ...api.RequestEditorFn) (*api.PutRealmDefaultDefaultClientScopesClientScopeIdResponse, error)
	DeleteRealmDefaultDefaultClientScopesClientScopeIdWithResponse(ctx context.Context, realm, clientScopeId string,
		reqEditors ...api.RequestEditorFn) (*api.DeleteRealmDefaultDefaultClientScopesClientScopeIdResponse, error)
}

// ClientUpdateOptions controls the behavior of CreateOrReplaceClient.
type ClientUpdateOptions struct {
	// SupportsGracefulRotation enables graceful secret rotation. When true
	// and the secret changed, forceSecretRotation is called before the PUT
	// to move the current secret into the rotated slot.
	SupportsGracefulRotation bool

	// SkipForceRotation should be set on retries (detected via the
	// SecretRotation condition) to avoid calling forceSecretRotation again,
	// which would evict the original secret from the rotated slot.
	SkipForceRotation bool

	// BeforeForceRotation, if set, is called right before forceSecretRotation
	// is written, so the caller can record that the rotation started.
	BeforeForceRotation func()
}

type KeycloakService interface {
	// Realm operations
	// CreateOrReplaceRealm creates or updates the realm, including the
	// attributes in realm.Spec.Attributes. Keys in
	// realm.Status.ManagedAttributes that are no longer desired are removed.
	CreateOrReplaceRealm(ctx context.Context, realm *identityv1.Realm) (*RealmSyncResult, error)
	// ResolveIssuerUrl returns the issuer URL of the realm. If frontendUrl is
	// a valid base URL, the issuer is derived from it. Otherwise (unset or
	// invalid) it is read from the realm's OIDC discovery document.
	ResolveIssuerUrl(ctx context.Context, realmName, frontendUrl string) (string, error)
	DeleteRealm(ctx context.Context, realmName string) error
	ConfigureSecretRotationPolicy(ctx context.Context, realmName string, policy *identityv1.SecretRotationConfig) error
	DeleteSecretRotationPolicy(ctx context.Context, realmName string) error
	ConfigureClientScopes(ctx context.Context, realmName string, claims []identityv1.ClaimConfig) error

	// Client operations
	CreateOrReplaceClient(ctx context.Context, realmName string, client *identityv1.Client, opts ClientUpdateOptions) error
	DeleteClient(ctx context.Context, realmName string, client *identityv1.Client) error

	// Secret rotation
	// GetClientSecretRotationInfo returns the secret rotation state for a
	// Keycloak client. It always returns a non-nil *ClientSecretRotationInfo
	// when the client exists. The struct contains:
	//   - RotatedSecret / RotatedCreatedAt / RotatedExpiresAt when a rotation
	//     grace period is active (empty/nil otherwise).
	//   - SecretCreationTime: epoch-seconds of the current secret's creation
	//     (nil when the attribute is missing).
	// Returns (nil, err) on communication or unexpected errors.
	GetClientSecretRotationInfo(ctx context.Context, realmName string, client *identityv1.Client) (*ClientSecretRotationInfo, error)
}

var _ KeycloakService = (*keycloakService)(nil)

// RealmSyncResult describes the realm state after a successful sync.
type RealmSyncResult struct {
	// ManagedAttributes are the sorted attribute keys applied from the spec.
	ManagedAttributes []string
	// FrontendUrl is the effective frontendUrl attribute of the realm,
	// including a value configured outside the controller. Empty if unset.
	FrontendUrl string
}

type keycloakService struct {
	Client    KeycloakClient
	discovery *issuerDiscovery
	// gate plans every Client write and delete and decides on them (see changeset.Run).
	// Without a gate, writes go to Keycloak directly.
	gate *changeset.Gate
}

// ServiceOption configures a KeycloakService.
type ServiceOption func(*keycloakService)

// WithGate sets the gate of the change pipeline: every Client write and delete is checked by it.
func WithGate(gate *changeset.Gate) ServiceOption {
	return func(k *keycloakService) {
		k.gate = gate
	}
}

// WithIssuerDiscovery enables OIDC issuer discovery. The httpClient must not
// carry admin credentials. adminUrl is the management URL used to reach the
// discovery document.
func WithIssuerDiscovery(httpClient *http.Client, adminUrl string) ServiceOption {
	return func(k *keycloakService) {
		k.discovery = &issuerDiscovery{httpClient: httpClient, adminUrl: adminUrl}
	}
}

func (k *keycloakService) getClient(ctx context.Context, realmName string, client *identityv1.Client) (*api.ClientRepresentation, error) {
	clientId := client.Spec.ClientId
	clientUid := client.Status.ClientUid

	log := logr.FromContextOrDiscard(ctx)

	if clientUid != "" {
		clientRes, err := k.Client.GetRealmClientsIdWithResponse(ctx, realmName, clientUid)
		if err != nil {
			return nil, fmt.Errorf("unexpected error when fetching client by UID: %w", err)
		}
		if clientRes.StatusCode() == http.StatusOK && clientRes.JSON2XX != nil {
			log.V(1).Info("client found by uuid", "clientId", clientId, "status", clientRes.StatusCode())
			return clientRes.JSON2XX, nil
		}
		// UID lookup returned 404 or unexpected status — fall through to clientId search
	}

	noSearch := false
	onlyViewable := true
	params := api.GetRealmClientsParams{
		ClientId:     &clientId,
		Search:       &noSearch,
		ViewableOnly: &onlyViewable,
	}
	clientRes, err := k.Client.GetRealmClientsWithResponse(ctx, realmName, &params)
	if err != nil {
		return nil, fmt.Errorf("unexpected error when fetching client by ClientId: %w", err)
	}
	if clientRes.StatusCode() == http.StatusNotFound {
		return nil, nil
	}
	if responseErr := CheckHTTPStatus(clientRes.StatusCode(), 200); responseErr != nil {
		return nil, fmt.Errorf("fetching client by ClientId: %w", responseErr)
	}
	if clientRes.JSON2XX == nil {
		return nil, fmt.Errorf("unexpected empty response body when fetching client by ClientId")
	}

	switch len(*clientRes.JSON2XX) {
	case 0:
		return nil, nil
	case 1:
		log.V(1).Info("client found by clientId", "clientId", clientId, "status", clientRes.StatusCode())
		return &(*clientRes.JSON2XX)[0], nil
	default:
		return nil, fmt.Errorf("multiple clients found with ClientId %s", clientId)
	}
}

func (k *keycloakService) getClientCached(ctx context.Context, realmName string, client *identityv1.Client) (*api.ClientRepresentation, error) {
	cache := clientCacheFrom(ctx)
	if cache != nil && cache.fetched && cache.realm == realmName && cache.clientID == client.Spec.ClientId {
		return cache.client, nil
	}
	existing, err := k.getClient(ctx, realmName, client)
	if err != nil {
		return nil, err
	}
	if cache != nil {
		cache.realm = realmName
		cache.clientID = client.Spec.ClientId
		cache.fetched = true
		cache.client = existing
	}
	return existing, nil
}

// CreateOrReplaceClient implements [KeycloakService]. A forced secret rotation is a
// change of its own, planned before the client update that sets the new secret.
func (k *keycloakService) CreateOrReplaceClient(ctx context.Context, realmName string, client *identityv1.Client, opts ClientUpdateOptions) error {
	existing, err := k.getClientCached(ctx, realmName, client)
	if err != nil {
		return fmt.Errorf("error checking for existing client: %w", err)
	}

	ref, err := clientRef(realmName, client, existing)
	if err != nil {
		return err
	}
	desired := util.MapToClientRepresentation(client)
	if existing != nil && opts.forceRotation(existing, &desired) {
		if existing, err = k.rotateSecret(ctx, realmName, ref, existing, opts.BeforeForceRotation); err != nil {
			return err
		}
	}

	entity := clientEntity{service: k, realm: realmName, target: client, current: existing, desired: &desired, ref: ref}
	result, _, err := changeset.Reconcile(ctx, k.gate, &entity, *util.ManagedClientFields(&desired, &desired))
	if err != nil {
		return err
	}
	client.Status.ClientUid = *result.Id
	return nil
}

// rotateSecret forces a secret rotation of the client ref as far as the gate allows and
// returns the client as Keycloak holds it afterwards.
func (k *keycloakService) rotateSecret(ctx context.Context, realmName string, ref changeset.Ref, existing *api.ClientRepresentation, before func()) (*api.ClientRepresentation, error) {
	rotation := changeset.Ref{Kind: kindClientSecretRotation, Name: ref.Name, ID: ref.ID, Parents: ref.Parents}
	refreshed := existing
	err := changeset.Write(ctx, k.gate, rotation, map[string]bool{"rotate": true}, map[string]bool{}, true, func(ctx context.Context) error {
		clearClientCache(ctx)
		logr.FromContextOrDiscard(ctx).V(1).Info("secret change detected, forcing rotation before update",
			"clientId", ref.Name, "keycloakId", ref.ID)
		if before != nil {
			before()
		}
		if err := k.forceSecretRotation(ctx, realmName, ref.ID); err != nil {
			return fmt.Errorf("failed to force secret rotation before updating client %s: %w", ref.Name, err)
		}
		res, err := k.Client.GetRealmClientsIdWithResponse(ctx, realmName, ref.ID)
		if err != nil {
			return fmt.Errorf("failed to re-fetch client after rotation: %w", err)
		}
		if res.JSON2XX == nil {
			return fmt.Errorf("re-fetching client after rotation: %w", CheckHTTPStatus(res.StatusCode(), 200))
		}
		refreshed = res.JSON2XX
		return nil
	})
	return refreshed, err
}

// clientEntity adapts a Keycloak client to changeset.Reconcile. current is the client as
// read in this pass of the pipeline.
type clientEntity struct {
	service          *keycloakService
	realm            string
	target           *identityv1.Client
	current, desired *api.ClientRepresentation
	ref              changeset.Ref
}

func (e *clientEntity) Kind() string                           { return e.ref.Kind }
func (e *clientEntity) NameOf(api.ClientRepresentation) string { return e.ref.Name }
func (e *clientEntity) Parents() map[string]string             { return e.ref.Parents }
func (e *clientEntity) Masker() changeset.Masker               { return clientMask }

func (e *clientEntity) Get(context.Context) (*api.ClientRepresentation, bool, error) {
	return e.current, e.current != nil, nil
}

// Project returns only the fields the operator manages, so a Keycloak default is
// never reported as a change.
func (e *clientEntity) Project(current *api.ClientRepresentation) (api.ClientRepresentation, error) {
	return *util.ManagedClientFields(current, e.desired), nil
}

func (e *clientEntity) Write(ctx context.Context, _ *api.ClientRepresentation) (*api.ClientRepresentation, error) {
	clearClientCache(ctx)
	var err error
	if e.current == nil {
		err = e.service.createClient(ctx, e.realm, e.target)
	} else {
		err = e.service.updateClient(ctx, e.realm, e.current, e.target)
	}
	if err != nil {
		return nil, err
	}
	return &api.ClientRepresentation{Id: &e.target.Status.ClientUid}, nil
}

func (opts ClientUpdateOptions) forceRotation(existing, desired *api.ClientRepresentation) bool {
	return opts.SupportsGracefulRotation && !opts.SkipForceRotation && util.HasSecretChanged(existing, desired)
}

// clientMask masks the client secret and the client attributes, which hold the rotated secret.
var clientMask = changeset.MaskPathsOrDie("$.secret", "$.attributes.*")

func clientRef(realm string, client *identityv1.Client, existing *api.ClientRepresentation) (changeset.Ref, error) {
	ref := changeset.Ref{Kind: kindClient, Name: client.Spec.ClientId, Parents: realmParents(realm)}
	if existing != nil {
		if existing.Id == nil || *existing.Id == "" {
			return ref, fmt.Errorf("keycloak client %q has no ID", client.Spec.ClientId)
		}
		ref.ID = *existing.Id
	}
	return ref, nil
}

func (k *keycloakService) createClient(ctx context.Context, realmName string, client *identityv1.Client) error {
	logger := logr.FromContextOrDiscard(ctx)

	body := util.MapToClientRepresentation(client)
	res, err := k.Client.PostRealmClientsWithResponse(ctx, realmName, body)
	if err != nil {
		return fmt.Errorf("error creating client: %w", err)
	}
	if responseErr := CheckHTTPStatus(res.StatusCode(), 201); responseErr != nil {
		return fmt.Errorf("creating client: %w", responseErr)
	}

	clientUid, err := resourceIDFromResponse(res.HTTPResponse)
	if err != nil {
		return fmt.Errorf("client was created but failed to extract ID: %w", err)
	}

	client.Status.ClientUid = clientUid
	logger.V(1).Info("created client in keycloak", "clientId", client.Spec.ClientId, "uid", client.Status.ClientUid)
	return nil
}

// resourceIDFromResponse extracts the resource UUID from the Location header
// returned by Keycloak on resource creation (HTTP 201). The UUID is the last
// path segment of the Location URL.
func resourceIDFromResponse(resp *http.Response) (string, error) {
	location := resp.Header.Get("Location")
	if location == "" {
		return "", fmt.Errorf("response did not contain a Location header")
	}
	locURL, err := url.Parse(location)
	if err != nil {
		return "", fmt.Errorf("failed to parse Location header %q: %w", location, err)
	}
	segments := strings.Split(strings.TrimRight(locURL.Path, "/"), "/")
	id := segments[len(segments)-1]
	if id == "" {
		return "", fmt.Errorf("location header %q did not contain a resource ID", location)
	}
	return id, nil
}

// updateClient merges the desired fields into the existing Keycloak
// representation (preserving Keycloak-managed attributes such as Id,
// DefaultClientScopes, and unmanaged Attributes) and PUTs it back. Diff
// detection ran in changeset.Reconcile, and any forced secret rotation ran
// beforehand as a change of its own (see rotateSecret).
func (k *keycloakService) updateClient(ctx context.Context, realmName string, existing *api.ClientRepresentation, client *identityv1.Client) error {
	logger := logr.FromContextOrDiscard(ctx)
	clientUUID := *existing.Id
	client.Status.ClientUid = clientUUID

	desired := util.MapToClientRepresentation(client)
	merged := util.MergeClientRepresentation(existing, &desired)

	res, err := k.Client.PutRealmClientsIdWithResponse(ctx, realmName, clientUUID, *merged)
	if err != nil {
		return fmt.Errorf("error updating client: %w", err)
	}
	if responseErr := CheckHTTPStatus(res.StatusCode(), 200, 204); responseErr != nil {
		return fmt.Errorf("updating client: %w", responseErr)
	}

	logger.V(1).Info("updated existing client in keycloak",
		"clientId", client.Spec.ClientId, "keycloakId", clientUUID)
	return nil
}

// CreateOrReplaceRealm implements [KeycloakService].
//
// It checks whether the realm already exists in Keycloak. If it does, the
// desired state is compared with the existing representation using the mapper
// package; a PUT is issued only when differences are detected, and the merged
// representation preserves all Keycloak-managed fields and all attributes not
// managed by the controller. If the realm does not exist, it is created via
// POST.
//
// Keycloak replaces the complete attribute set when a PUT contains an
// attributes map, so the existing attributes are always sent along and
// previously managed keys are removed by omitting them.
func (k *keycloakService) CreateOrReplaceRealm(ctx context.Context, realm *identityv1.Realm) (*RealmSyncResult, error) {
	logger := logr.FromContextOrDiscard(ctx)

	getRealm, err := k.Client.GetRealmWithResponse(ctx, realm.Name)
	if err != nil {
		return nil, fmt.Errorf("error checking for existing realm: %w", err)
	}

	result := &RealmSyncResult{ManagedAttributes: util.ManagedAttributeKeys(realm.Spec.Attributes)}

	if getRealm.StatusCode() != http.StatusNotFound {
		if responseErr := CheckHTTPStatus(getRealm.StatusCode(), http.StatusOK); responseErr != nil {
			return nil, fmt.Errorf("checking for existing realm: %w", responseErr)
		}
		if getRealm.JSON2XX == nil {
			return nil, fmt.Errorf("unexpected empty response body when fetching realm %q", realm.Name)
		}
		// Realm exists — compare and merge before PUT.
		if updateErr := k.updateRealm(ctx, realm, getRealm.JSON2XX, result); updateErr != nil {
			return nil, updateErr
		}
		return result, nil
	}

	// Realm does not exist — create it.
	body := util.MapToRealmRepresentation(realm)
	result.FrontendUrl = util.RealmAttribute(util.Attributes(body.Attributes), FrontendUrlAttribute)
	err = changeset.Write(ctx, k.gate, changeset.Ref{Kind: kindRealm, Name: realm.Name}, body, nil, false, func(ctx context.Context) error {
		res, postErr := k.Client.PostWithResponse(ctx, body)
		if postErr != nil {
			return fmt.Errorf("error creating realm: %w", postErr)
		}
		if responseErr := CheckHTTPStatus(res.StatusCode(), 201); responseErr != nil {
			return fmt.Errorf("creating realm: %w", responseErr)
		}
		logger.V(1).Info("created realm in keycloak", "realm", realm.Name, "managedAttributes", result.ManagedAttributes)
		return nil
	}, realmMask)
	if err != nil {
		return nil, err
	}
	return result, nil
}

// updateRealm merges the desired realm into existing and PUTs it if they differ.
func (k *keycloakService) updateRealm(ctx context.Context, realm *identityv1.Realm, existing *api.RealmRepresentation, result *RealmSyncResult) error {
	logger := logr.FromContextOrDiscard(ctx)

	desired := util.MapToRealmRepresentation(realm)
	effective := util.Attributes(existing.Attributes)
	desired.Attributes = nil
	if attributes, managed := util.ReconcileRealmAttributes(effective, realm.Spec.Attributes, realm.Status.ManagedAttributes); managed {
		desired.Attributes = &attributes
		effective = attributes
	}
	result.FrontendUrl = util.RealmAttribute(effective, FrontendUrlAttribute)
	if util.CompareRealmRepresentation(existing, &desired) {
		logger.V(1).Info("no changes detected for realm, skipping update", "realm", realm.Name)
		return nil
	}
	ref := changeset.Ref{Kind: kindRealm, Name: realm.Name, ID: valueOrEmpty(existing.Id)}
	return changeset.Write(ctx, k.gate, ref, util.ManagedRealmFields(&desired, &desired), util.ManagedRealmFields(existing, &desired), true, func(ctx context.Context) error {
		merged := util.MergeRealmRepresentation(existing, &desired)
		res, putErr := k.Client.PutRealmWithResponse(ctx, realm.Name, *merged)
		if putErr != nil {
			return fmt.Errorf("error updating realm: %w", putErr)
		}
		if responseErr := CheckHTTPStatus(res.StatusCode(), 204); responseErr != nil {
			return fmt.Errorf("updating realm: %w", responseErr)
		}
		logger.V(1).Info("updated existing realm in keycloak", "realm", realm.Name, "managedAttributes", result.ManagedAttributes)
		return nil
	}, realmMask)
}

// realmMask masks the realm attribute values: an attribute such as frontendUrl may carry
// credentials. The diff still names the attribute that changed.
var realmMask = changeset.MaskPathsOrDie("$.attributes.*")

func valueOrEmpty(s *string) string {
	if s == nil {
		return ""
	}
	return *s
}

// ResolveIssuerUrl implements [KeycloakService].
func (k *keycloakService) ResolveIssuerUrl(ctx context.Context, realmName, frontendUrl string) (string, error) {
	// Like Keycloak, a blank frontendUrl means it is not set. An invalid
	// frontendUrl is not trusted; the issuer Keycloak advertises is used instead.
	if strings.TrimSpace(frontendUrl) != "" {
		issuer, err := IssuerUrlFromFrontendUrl(frontendUrl, realmName)
		if err == nil {
			return issuer, nil
		}
		// The value itself is not logged as it may contain credentials.
		logr.FromContextOrDiscard(ctx).Info("Realm frontendUrl is not a valid base URL, discovering issuer", "realm", realmName, "reason", err.Error())
	}
	if realmPlanned(ctx, realmName) {
		// The realm exists only in the plan, so Keycloak cannot advertise its issuer yet.
		return "", nil
	}
	if k.discovery == nil {
		return "", blockedErrorf("cannot determine issuer of realm %q: no %s set and OIDC discovery is not configured", realmName, FrontendUrlAttribute)
	}
	issuer, err := k.discovery.discoverIssuer(ctx, realmName)
	if err != nil {
		return "", fmt.Errorf("discovering issuer of realm %q: %w", realmName, err)
	}
	logr.FromContextOrDiscard(ctx).V(1).Info("discovered realm issuer", "realm", realmName, "issuerUrl", issuer)
	return issuer, nil
}

// DeleteClient implements [KeycloakService].
func (k *keycloakService) DeleteClient(ctx context.Context, realmName string, client *identityv1.Client) error {
	keycloakClient, err := k.getClientCached(ctx, realmName, client)
	if err != nil {
		return fmt.Errorf("error checking for existing client: %w", err)
	}

	if keycloakClient == nil {
		// Client does not exist, nothing to do
		return nil
	}

	ref, err := clientRef(realmName, client, keycloakClient)
	if err != nil {
		return err
	}
	// The deletion shows the whole client masked: it may carry unmanaged credentials.
	return changeset.Delete(ctx, k.gate, ref, keycloakClient, func(ctx context.Context) error {
		clearClientCache(ctx)
		res, err := k.Client.DeleteRealmClientsIdWithResponse(ctx, realmName, ref.ID)
		if err != nil {
			return fmt.Errorf("error deleting client: %w", err)
		}
		if responseErr := CheckHTTPStatus(res.StatusCode(), 204); responseErr != nil {
			return fmt.Errorf("deleting client: %w", responseErr)
		}
		return nil
	}, changeset.MaskPathsOrDie("$"))
}

// DeleteRealm implements [KeycloakService]. A realm Keycloak does not hold is not a change.
func (k *keycloakService) DeleteRealm(ctx context.Context, realmName string) error {
	getRealm, err := k.Client.GetRealmWithResponse(ctx, realmName)
	if err != nil {
		return fmt.Errorf("error checking for existing realm: %w", err)
	}
	if getRealm.StatusCode() == http.StatusNotFound {
		return nil
	}
	if responseErr := CheckHTTPStatus(getRealm.StatusCode(), 200); responseErr != nil {
		return fmt.Errorf("checking for existing realm: %w", responseErr)
	}
	ref := changeset.Ref{Kind: kindRealm, Name: realmName}
	var current any
	if getRealm.JSON2XX != nil {
		ref.ID = valueOrEmpty(getRealm.JSON2XX.Id)
		current = getRealm.JSON2XX
	}
	// The deletion shows the whole realm masked: it holds credentials such as SMTP settings.
	return changeset.Delete(ctx, k.gate, ref, current, func(ctx context.Context) error {
		res, err := k.Client.DeleteRealmWithResponse(ctx, realmName)
		if err != nil {
			return fmt.Errorf("error deleting realm: %w", err)
		}
		if responseErr := CheckHTTPStatus(res.StatusCode(), 204, 404); responseErr != nil {
			return fmt.Errorf("deleting realm: %w", responseErr)
		}
		return nil
	}, changeset.MaskPathsOrDie("$"))
}

func NewKeycloakService(client KeycloakClient, opts ...ServiceOption) KeycloakService {
	svc := &keycloakService{
		Client: client,
	}
	for _, opt := range opts {
		opt(svc)
	}
	return svc
}
