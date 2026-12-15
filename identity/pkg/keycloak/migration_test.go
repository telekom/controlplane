// Copyright 2026 Deutsche Telekom IT GmbH
//
// SPDX-License-Identifier: Apache-2.0

package keycloak_test

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/stretchr/testify/mock"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/utils/ptr"

	"github.com/telekom/controlplane/common/pkg/changeset"
	identityv1 "github.com/telekom/controlplane/identity/api/v1"
	"github.com/telekom/controlplane/identity/pkg/api"
	"github.com/telekom/controlplane/identity/pkg/keycloak"
	"github.com/telekom/controlplane/identity/pkg/keycloak/protocolmappers"
	"github.com/telekom/controlplane/identity/test/mocks/keycloakclient"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
)

var _ = Describe("Keycloak changes in Migration Mode", func() {
	var (
		mockClient *keycloakclient.MockKeycloakClient
		svc        keycloak.KeycloakService
		gate       *changeset.Gate
		ctx        context.Context
	)

	BeforeEach(func() {
		mockClient = newMockClient()
		var err error
		gate, err = changeset.Load(changeset.Options{Mode: changeset.ModeStrict, Kinds: keycloak.EntityKinds}, "")
		Expect(err).NotTo(HaveOccurred())
		svc = keycloak.NewKeycloakService(mockClient, keycloak.WithGate(gate))
		ctx = context.Background()
	})

	It("plans a new realm bundle without reading its sub-resources and writes it once approved", func() {
		realm := &identityv1.Realm{
			ObjectMeta: metav1.ObjectMeta{Name: testRealm, Namespace: "default"},
			Spec:       identityv1.RealmSpec{Claims: []identityv1.ClaimConfig{{Name: "env", Value: "prod"}}},
		}
		mockClient.EXPECT().GetRealmWithResponse(mock.Anything, testRealm).
			Return(&api.GetRealmResponse{HTTPResponse: httpResp(404)}, nil)
		run := func() error {
			return changeset.Run(ctx, gate, realm, "Realm", func(ctx context.Context, target *identityv1.Realm) error {
				if _, err := svc.CreateOrReplaceRealm(ctx, target); err != nil {
					return err
				}
				if err := svc.DeleteSecretRotationPolicy(ctx, target.Name); err != nil {
					return err
				}
				return svc.ConfigureClientScopes(ctx, target.Name, target.Spec.Claims)
			})
		}

		Expect(run()).To(HaveOccurred())
		Expect(realm.Status.Migration.Changes).To(HaveExactElements(
			SatisfyAll(HaveField("Kind", "realm"), HaveField("Operation", changeset.OperationCreate)),
			SatisfyAll(HaveField("Kind", "client_scope"), HaveField("Operation", changeset.OperationCreate)),
		))
		hash := realm.Status.Migration.Hash
		Expect(run()).To(HaveOccurred())
		Expect(realm.Status.Migration.Hash).To(Equal(hash))

		// Sub-resources are read only in the apply pass, once the realm exists.
		mockClient.EXPECT().PostWithResponse(mock.Anything, mock.Anything).
			Return(&api.PostResponse{HTTPResponse: httpResp(201)}, nil).Once()
		mockClient.EXPECT().GetRealmClientPoliciesProfilesWithResponse(mock.Anything, testRealm, mock.Anything).
			Return(&api.GetRealmClientPoliciesProfilesResponse{HTTPResponse: httpResp(200), JSON2XX: &api.ClientProfilesRepresentation{}}, nil).Once()
		mockClient.EXPECT().GetRealmClientPoliciesPoliciesWithResponse(mock.Anything, testRealm, mock.Anything).
			Return(&api.GetRealmClientPoliciesPoliciesResponse{HTTPResponse: httpResp(200), JSON2XX: &api.ClientPoliciesRepresentation{}}, nil).Once()
		mockClient.EXPECT().GetRealmClientScopesWithResponse(mock.Anything, testRealm).Return(emptyScopeResp(), nil).Once()
		mockClient.EXPECT().PostRealmClientScopesWithResponse(mock.Anything, testRealm, mock.Anything).
			Return(&api.PostRealmClientScopesResponse{HTTPResponse: httpRespWithLocation(201, "/realms/test-realm/client-scopes/new-id")}, nil).Once()
		mockClient.EXPECT().GetRealmDefaultDefaultClientScopesWithResponse(mock.Anything, testRealm).Return(emptyDefaultScopesResp(), nil).Once()
		mockClient.EXPECT().PutRealmDefaultDefaultClientScopesClientScopeIdWithResponse(mock.Anything, testRealm, "new-id").
			Return(&api.PutRealmDefaultDefaultClientScopesClientScopeIdResponse{HTTPResponse: httpResp(204)}, nil).Once()

		realm.Annotations = map[string]string{changeset.ApprovalAnnotation: hash}
		Expect(run()).To(Succeed())
		Expect(realm.Status.LastAppliedChanges.ApprovedHash).To(Equal(hash))
	})

	It("plans protocol mapper changes in the same order in every reconcile", func() {
		existing := make([]api.ProtocolMapperRepresentation, 0, 6)
		var desired []identityv1.ClaimConfig
		for i := range 6 {
			name := fmt.Sprintf("claim-%d", i)
			m := protocolmappers.NewHardcodedClaimMapper(name, "old")
			m.Id = ptr.To("mapper-" + name)
			existing = append(existing, m)
			if i%2 == 0 {
				desired = append(desired, identityv1.ClaimConfig{Name: name, Value: "new"})
			}
		}
		scope := managedScope("scope-1", existing)
		mockClient.EXPECT().GetRealmClientScopesWithResponse(mock.Anything, testRealm).
			Return(scopeResp([]api.ClientScopeRepresentation{scope}), nil)
		mockClient.EXPECT().GetRealmDefaultDefaultClientScopesWithResponse(mock.Anything, testRealm).
			Return(defaultScopesResp([]api.ClientScopeRepresentation{scope}), nil)
		realm := &identityv1.Realm{ObjectMeta: metav1.ObjectMeta{Name: testRealm}}
		plan := func() *changeset.Plan {
			p := changeset.NewPlan()
			Expect(svc.ConfigureClientScopes(changeset.WithPlan(ctx, p), realm.Name, desired)).To(Succeed())
			return p
		}

		first := plan()
		names := make([]string, 0, len(first.Changes()))
		for _, c := range first.Changes() {
			names = append(names, c.Operation+" "+strings.TrimPrefix(c.Name, "controlplane-claim-"))
		}
		Expect(names).To(Equal([]string{
			"delete claim-1", "delete claim-3", "delete claim-5",
			"update claim-0", "update claim-2", "update claim-4",
		}))
		for range 5 {
			Expect(plan().Hash()).To(Equal(first.Hash()))
		}
	})

	It("treats JSON-decoded multi-week secret rotation periods as unchanged on re-reconcile", func() {
		policy := &identityv1.SecretRotationConfig{
			ExpirationPeriod:        metav1.Duration{Duration: 29 * 24 * time.Hour},
			GracePeriod:             metav1.Duration{Duration: time.Hour},
			RemainingRotationPeriod: metav1.Duration{Duration: 29 * 24 * time.Hour},
		}
		var storedProfiles api.ClientProfilesRepresentation
		var storedPolicies api.ClientPoliciesRepresentation

		mockClient.EXPECT().GetRealmClientPoliciesProfilesWithResponse(mock.Anything, testRealm, mock.Anything).
			Return(&api.GetRealmClientPoliciesProfilesResponse{HTTPResponse: httpResp(200), JSON2XX: &api.ClientProfilesRepresentation{}}, nil).Once()
		mockClient.EXPECT().PutRealmClientPoliciesProfilesWithResponse(mock.Anything, testRealm, mock.Anything).
			RunAndReturn(func(_ context.Context, _ string, body api.ClientProfilesRepresentation, _ ...api.RequestEditorFn) (*api.PutRealmClientPoliciesProfilesResponse, error) {
				raw, err := json.Marshal(body)
				Expect(err).NotTo(HaveOccurred())
				Expect(json.Unmarshal(raw, &storedProfiles)).To(Succeed())
				return &api.PutRealmClientPoliciesProfilesResponse{HTTPResponse: httpResp(204)}, nil
			}).Once()
		mockClient.EXPECT().GetRealmClientPoliciesPoliciesWithResponse(mock.Anything, testRealm, mock.Anything).
			Return(&api.GetRealmClientPoliciesPoliciesResponse{HTTPResponse: httpResp(200), JSON2XX: &api.ClientPoliciesRepresentation{}}, nil).Once()
		mockClient.EXPECT().PutRealmClientPoliciesPoliciesWithResponse(mock.Anything, testRealm, mock.Anything).
			RunAndReturn(func(_ context.Context, _ string, body api.ClientPoliciesRepresentation, _ ...api.RequestEditorFn) (*api.PutRealmClientPoliciesPoliciesResponse, error) {
				raw, err := json.Marshal(body)
				Expect(err).NotTo(HaveOccurred())
				Expect(json.Unmarshal(raw, &storedPolicies)).To(Succeed())
				return &api.PutRealmClientPoliciesPoliciesResponse{HTTPResponse: httpResp(204)}, nil
			}).Once()

		Expect(svc.ConfigureSecretRotationPolicy(changeset.WithApply(ctx), testRealm, policy)).To(Succeed())

		mockClient.EXPECT().GetRealmClientPoliciesProfilesWithResponse(mock.Anything, testRealm, mock.Anything).
			Return(&api.GetRealmClientPoliciesProfilesResponse{HTTPResponse: httpResp(200), JSON2XX: &storedProfiles}, nil).Once()
		mockClient.EXPECT().GetRealmClientPoliciesPoliciesWithResponse(mock.Anything, testRealm, mock.Anything).
			Return(&api.GetRealmClientPoliciesPoliciesResponse{HTTPResponse: httpResp(200), JSON2XX: &storedPolicies}, nil).Once()

		p := changeset.NewPlan()
		Expect(svc.ConfigureSecretRotationPolicy(changeset.WithPlan(ctx, p), testRealm, policy)).To(Succeed())
		Expect(p.Changes()).To(BeEmpty())
	})
})
