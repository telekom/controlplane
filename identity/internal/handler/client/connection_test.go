// Copyright 2026 Deutsche Telekom IT GmbH
//
// SPDX-License-Identifier: Apache-2.0

package client

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"time"

	"github.com/stretchr/testify/mock"
	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/utils/ptr"

	"github.com/telekom/controlplane/common/pkg/changeset"
	"github.com/telekom/controlplane/common/pkg/client"
	"github.com/telekom/controlplane/common/pkg/client/fake"
	"github.com/telekom/controlplane/common/pkg/condition"
	"github.com/telekom/controlplane/common/pkg/controller"
	common "github.com/telekom/controlplane/common/pkg/types"
	identityv1 "github.com/telekom/controlplane/identity/api/v1"
	"github.com/telekom/controlplane/identity/pkg/api"
	"github.com/telekom/controlplane/identity/pkg/keycloak"
	"github.com/telekom/controlplane/identity/pkg/keycloak/util"
	"github.com/telekom/controlplane/identity/test/mocks/keycloakclient"
	"github.com/telekom/controlplane/identity/test/mocks/keycloakservice"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
)

// recordingFactory records ServiceFor calls and counts releases.
type recordingFactory struct {
	svc      keycloak.KeycloakService
	realm    *identityv1.Realm
	status   identityv1.RealmStatus
	releases int
}

//nolint:gocritic // ServiceFactory keeps a value-based status for callers.
func (f *recordingFactory) ServiceFor(_ context.Context, realm *identityv1.Realm, status identityv1.RealmStatus) (keycloak.KeycloakService, func(), error) {
	f.realm = realm
	f.status = status
	return f.svc, func() { f.releases++ }, nil
}

var _ = Describe("HandlerClient connection", func() {
	var (
		mockK8s *fake.MockJanitorClient
		ctx     context.Context
		realm   *identityv1.Realm
	)

	BeforeEach(func() {
		mockK8s = fake.NewMockJanitorClient(GinkgoT())
		ctx = client.WithClient(context.Background(), mockK8s)
		realm = newValidRealm()
		realm.UID = "realm-uid"
		realm.Status.Connection = &identityv1.RealmConnection{
			IdentityProvider: common.ObjectRef{Name: "idp", Namespace: "idp-ns", UID: "idp-uid"},
			TLS: &identityv1.RealmConnectionTLS{
				Namespace:    "idp-ns",
				ConfigMapRef: common.ConfigMapKeyRef{Name: "zone-ca-bundle", Key: "ca-bundle.pem"},
			},
		}
		overrideSecretsGet(func(_ context.Context, _ string) (string, error) {
			return "resolved", nil
		})
	})

	It("requests the service with the Realm and its connection and releases it", func() {
		mockRealmGet(mockK8s, realm)
		svc := keycloakservice.NewMockKeycloakService(GinkgoT())
		svc.EXPECT().CreateOrReplaceClient(mock.Anything, realm.Name, mock.Anything, mock.Anything).Return(fmt.Errorf("boom"))
		factory := &recordingFactory{svc: svc}

		Expect(NewHandlerClient(factory, testGate()).CreateOrUpdate(ctx, newValidClient())).NotTo(Succeed())

		Expect(factory.realm.UID).To(BeEquivalentTo("realm-uid"))
		Expect(factory.status.Connection).To(Equal(realm.Status.Connection))
		Expect(factory.releases).To(Equal(1))
	})

	It("compares against an unready Realm but waits for readiness even after approval", func() {
		realm.Status.Conditions = nil
		realm.Status.IssuerUrl = ""
		mockRealmGet(mockK8s, realm)
		kc := keycloakclient.NewMockKeycloakClient(GinkgoT())
		kc.EXPECT().GetRealmClientsWithResponse(mock.Anything, realm.Name, mock.Anything).
			Return(&api.GetRealmClientsResponse{HTTPResponse: &http.Response{StatusCode: http.StatusOK}, JSON2XX: &[]api.ClientRepresentation{}}, nil).Twice()
		gate, err := changeset.Load(changeset.Options{Mode: changeset.ModeOn}, "")
		Expect(err).NotTo(HaveOccurred())
		h := &HandlerClient{ServiceFactory: &recordingFactory{svc: keycloak.NewKeycloakService(kc, keycloak.WithGate(gate))}, Gate: gate}
		cl := newValidClient()
		Expect(h.CreateOrUpdate(ctx, cl)).To(MatchError(ContainSubstring("not ready")))
		Expect(cl.Status.Migration).NotTo(BeNil())
		hash := cl.Status.Migration.Hash
		cl.Annotations = map[string]string{changeset.ApprovalAnnotation: hash}
		Expect(h.CreateOrUpdate(ctx, cl)).To(MatchError(ContainSubstring("not ready")))
		Expect(cl.Status.Migration.Hash).To(Equal(hash))

		tokenURL := realm.Status.AdminTokenUrl
		realm.Status.AdminTokenUrl = "https://admin:private@example.com/token"
		err = h.CreateOrUpdate(ctx, cl)
		Expect(err).To(MatchError(ContainSubstring("invalid token URL")))
		Expect(err.Error()).NotTo(ContainSubstring("private"))
		realm.Status.AdminTokenUrl = tokenURL
		realm.Status.AdminPassword = ""
		Expect(h.CreateOrUpdate(ctx, cl)).To(MatchError(ContainSubstring("AdminPassword is empty")))
		Expect(cl.Status.Migration).To(BeNil())
	})

	It("plans against a Realm with blocked changes, stays ready and never writes", func() {
		realm.Status.Migration = &common.MigrationStatus{Hash: "realm-hash", Mode: string(changeset.ModeOn)}
		mockRealmGet(mockK8s, realm)
		kc := keycloakclient.NewMockKeycloakClient(GinkgoT())
		kc.EXPECT().GetRealmClientsWithResponse(mock.Anything, realm.Name, mock.Anything).
			Return(&api.GetRealmClientsResponse{HTTPResponse: &http.Response{StatusCode: http.StatusOK}, JSON2XX: &[]api.ClientRepresentation{}}, nil).Twice()
		gate, err := changeset.Load(changeset.Options{Mode: changeset.ModeOn}, "")
		Expect(err).NotTo(HaveOccurred())
		h := &HandlerClient{ServiceFactory: &recordingFactory{svc: keycloak.NewKeycloakService(kc, keycloak.WithGate(gate))}, Gate: gate}
		cl := newValidClient()

		err = h.CreateOrUpdate(ctx, cl)
		Expect(errors.As(err, new(changeset.MigrationBlockedError))).To(BeTrue())
		Expect(err).To(MatchError(ContainSubstring("blocked changes")))
		Expect(cl.Status.Migration).NotTo(BeNil())
		controller.EnsureNotReadyOnError(ctx, nil, cl, err)
		ready := meta.FindStatusCondition(cl.GetConditions(), condition.ConditionTypeReady)
		Expect(ready.Status).To(Equal(metav1.ConditionTrue))
		Expect(ready.Reason).To(Equal(condition.ReasonMigrationBlocked))

		cl.Annotations = map[string]string{changeset.ApprovalAnnotation: cl.Status.Migration.Hash}
		Expect(errors.As(h.CreateOrUpdate(ctx, cl), new(changeset.MigrationBlockedError))).To(BeTrue())
	})

	It("keeps graceful secret rotation in the plan across a blocked reconcile and applies it once approved", func() {
		realm.Spec.SecretRotation = &identityv1.SecretRotationConfig{
			ExpirationPeriod:        metav1.Duration{Duration: 29 * 24 * time.Hour},
			GracePeriod:             metav1.Duration{Duration: time.Hour},
			RemainingRotationPeriod: metav1.Duration{Duration: 10 * 24 * time.Hour},
		}
		mockRealmGet(mockK8s, realm)

		cl := newValidClient()
		cl.Generation = 1
		existing := util.MapToClientRepresentation(cl)
		existing.Id = ptr.To("client-uid")
		existing.Secret = ptr.To("legacy-secret")

		kc := keycloakclient.NewMockKeycloakClient(GinkgoT())
		// Only 2 search GETs: 1 for the blocked plan pass, 1 for the approved plan pass
		// (the apply pass reuses the planned lookup without calling getClient again).
		kc.EXPECT().GetRealmClientsWithResponse(mock.Anything, realm.Name, mock.Anything).
			Return(&api.GetRealmClientsResponse{HTTPResponse: &http.Response{StatusCode: http.StatusOK}, JSON2XX: &[]api.ClientRepresentation{existing}}, nil).Twice()
		gate, err := changeset.Load(changeset.Options{Mode: changeset.ModeStrict, Kinds: keycloak.EntityKinds}, "")
		Expect(err).NotTo(HaveOccurred())
		h := NewHandlerClient(&recordingFactory{svc: keycloak.NewKeycloakService(kc, keycloak.WithGate(gate))}, gate)

		Expect(h.CreateOrUpdate(ctx, cl)).To(MatchError(ContainSubstring("migration mode:")))
		Expect(meta.FindStatusCondition(cl.GetConditions(), identityv1.SecretRotationConditionType)).To(BeNil())
		Expect(cl.Status.Migration).NotTo(BeNil())
		Expect(cl.Status.Migration.Changes).To(HaveExactElements(
			HaveField("Kind", "client_secret_rotation"), HaveField("Kind", "client")))

		hash := cl.Status.Migration.Hash
		cl.Annotations = map[string]string{changeset.ApprovalAnnotation: hash}
		kc.EXPECT().DeleteRealmClientsIdClientSecretRotatedWithResponse(mock.Anything, realm.Name, "client-uid").
			Return(&api.DeleteRealmClientsIdClientSecretRotatedResponse{HTTPResponse: &http.Response{StatusCode: http.StatusNoContent}}, nil).Once()
		kc.EXPECT().PostRealmClientsIdClientSecretWithResponse(mock.Anything, realm.Name, "client-uid").
			Return(&api.PostRealmClientsIdClientSecretResponse{HTTPResponse: &http.Response{StatusCode: http.StatusOK}}, nil).Once()
		// 1 GET for post-rotation re-fetch + 1 GET for post-write syncRotationStatus (cache invalidated by write).
		kc.EXPECT().GetRealmClientsIdWithResponse(mock.Anything, realm.Name, "client-uid").
			Return(&api.GetRealmClientsIdResponse{HTTPResponse: &http.Response{StatusCode: http.StatusOK}, JSON2XX: &existing}, nil).Twice()
		kc.EXPECT().PutRealmClientsIdWithResponse(mock.Anything, realm.Name, "client-uid", mock.Anything).
			Return(&api.PutRealmClientsIdResponse{HTTPResponse: &http.Response{StatusCode: http.StatusNoContent}}, nil).Once()
		kc.EXPECT().GetRealmClientsIdClientSecretRotatedWithResponse(mock.Anything, realm.Name, "client-uid").
			Return(&api.GetRealmClientsIdClientSecretRotatedResponse{HTTPResponse: &http.Response{StatusCode: http.StatusNotFound}}, nil).Once()

		Expect(h.CreateOrUpdate(ctx, cl)).To(Succeed())
		Expect(cl.Status.Migration).To(BeNil())
		Expect(cl.Status.LastAppliedChanges.ApprovedHash).To(Equal(hash))

		// Steady-state (DecisionUnchanged): 1 client GET shared by plan and syncRotationStatus + 1 rotated-secret GET.
		converged := cl.DeepCopy()
		converged.Spec.ClientSecret = "resolved"
		synced := util.MapToClientRepresentation(converged)
		synced.Id = ptr.To("client-uid")
		(*synced.Attributes)[util.SecretExpirationTimeAttribute] = "1750078800"
		kc.EXPECT().GetRealmClientsIdWithResponse(mock.Anything, realm.Name, "client-uid").
			Return(&api.GetRealmClientsIdResponse{HTTPResponse: &http.Response{StatusCode: http.StatusOK}, JSON2XX: &synced}, nil).Once()
		kc.EXPECT().GetRealmClientsIdClientSecretRotatedWithResponse(mock.Anything, realm.Name, "client-uid").
			Return(&api.GetRealmClientsIdClientSecretRotatedResponse{HTTPResponse: &http.Response{StatusCode: http.StatusNotFound}}, nil).Once()

		Expect(h.CreateOrUpdate(ctx, cl)).To(Succeed())
		Expect(cl.Status.SecretExpiresAt).NotTo(BeNil())
	})

	It("needs a second approval for the client update after an approved rotation whose client PUT failed", func() {
		realm.Spec.SecretRotation = &identityv1.SecretRotationConfig{
			ExpirationPeriod:        metav1.Duration{Duration: 29 * 24 * time.Hour},
			GracePeriod:             metav1.Duration{Duration: time.Hour},
			RemainingRotationPeriod: metav1.Duration{Duration: 10 * 24 * time.Hour},
		}
		mockRealmGet(mockK8s, realm)

		cl := newValidClient()
		cl.Generation = 1
		// held returns a fresh copy of the client Keycloak holds on each read, because the
		// service merges the desired fields into the client it read.
		held := func(secret string, attributes map[string]interface{}) *api.ClientRepresentation {
			rep := util.MapToClientRepresentation(cl)
			rep.Id = ptr.To("client-uid")
			rep.Secret = ptr.To(secret)
			for k, v := range attributes {
				(*rep.Attributes)[k] = v
			}
			return &rep
		}
		search := func(secret string) func(context.Context, string, *api.GetRealmClientsParams, ...api.RequestEditorFn) (*api.GetRealmClientsResponse, error) {
			return func(context.Context, string, *api.GetRealmClientsParams, ...api.RequestEditorFn) (*api.GetRealmClientsResponse, error) {
				return &api.GetRealmClientsResponse{HTTPResponse: &http.Response{StatusCode: http.StatusOK}, JSON2XX: &[]api.ClientRepresentation{*held(secret, nil)}}, nil
			}
		}
		byID := func(secret string, attributes map[string]interface{}) func(context.Context, string, string, ...api.RequestEditorFn) (*api.GetRealmClientsIdResponse, error) {
			return func(context.Context, string, string, ...api.RequestEditorFn) (*api.GetRealmClientsIdResponse, error) {
				return &api.GetRealmClientsIdResponse{HTTPResponse: &http.Response{StatusCode: http.StatusOK}, JSON2XX: held(secret, attributes)}, nil
			}
		}

		kc := keycloakclient.NewMockKeycloakClient(GinkgoT())
		kc.EXPECT().GetRealmClientsWithResponse(mock.Anything, realm.Name, mock.Anything).RunAndReturn(search("legacy-secret")).Twice()
		gate, err := changeset.Load(changeset.Options{Mode: changeset.ModeStrict, Kinds: keycloak.EntityKinds}, "")
		Expect(err).NotTo(HaveOccurred())
		h := NewHandlerClient(&recordingFactory{svc: keycloak.NewKeycloakService(kc, keycloak.WithGate(gate))}, gate)

		By("holding the rotation and the client update")
		Expect(h.CreateOrUpdate(ctx, cl)).To(MatchError(ContainSubstring("migration mode:")))
		firstHash := cl.Status.Migration.Hash

		By("rotating once approved, then failing the client PUT")
		cl.Annotations = map[string]string{changeset.ApprovalAnnotation: firstHash}
		kc.EXPECT().DeleteRealmClientsIdClientSecretRotatedWithResponse(mock.Anything, realm.Name, "client-uid").
			Return(&api.DeleteRealmClientsIdClientSecretRotatedResponse{HTTPResponse: &http.Response{StatusCode: http.StatusNoContent}}, nil).Once()
		kc.EXPECT().PostRealmClientsIdClientSecretWithResponse(mock.Anything, realm.Name, "client-uid").
			Return(&api.PostRealmClientsIdClientSecretResponse{HTTPResponse: &http.Response{StatusCode: http.StatusOK}}, nil).Once()
		// After the forced rotation, Keycloak holds a random secret of its own.
		kc.EXPECT().GetRealmClientsIdWithResponse(mock.Anything, realm.Name, "client-uid").RunAndReturn(byID("keycloak-random", nil)).Once()
		kc.EXPECT().PutRealmClientsIdWithResponse(mock.Anything, realm.Name, "client-uid", mock.Anything).
			Return(&api.PutRealmClientsIdResponse{HTTPResponse: &http.Response{StatusCode: http.StatusInternalServerError}}, nil).Once()

		Expect(h.CreateOrUpdate(ctx, cl)).To(MatchError(ContainSubstring("updating client")))
		accepted := meta.FindStatusCondition(cl.GetConditions(), identityv1.SecretRotationConditionType)
		Expect(accepted).NotTo(BeNil())
		Expect(accepted.Reason).To(Equal(identityv1.SecretRotationReasonAccepted))
		Expect(accepted.ObservedGeneration).To(Equal(cl.Generation))

		By("blocking the client-only follow-up plan, whose hash differs from the approved one")
		// The failed write did not record the client UID, so the client is searched by clientId again.
		kc.EXPECT().GetRealmClientsWithResponse(mock.Anything, realm.Name, mock.Anything).RunAndReturn(search("keycloak-random")).Twice()

		err = h.CreateOrUpdate(ctx, cl)
		Expect(errors.As(err, new(changeset.MigrationBlockedError))).To(BeTrue())
		Expect(cl.Status.Migration.Changes).To(HaveExactElements(And(
			HaveField("Kind", "client"),
			HaveField("Diffs", ContainElement(HaveField("Path", "$.secret"))))))
		secondHash := cl.Status.Migration.Hash
		Expect(secondHash).NotTo(Equal(firstHash))

		By("writing the client without a second rotation once the new hash is approved")
		cl.Annotations[changeset.ApprovalAnnotation] = secondHash
		kc.EXPECT().PutRealmClientsIdWithResponse(mock.Anything, realm.Name, "client-uid", mock.Anything).
			Return(&api.PutRealmClientsIdResponse{HTTPResponse: &http.Response{StatusCode: http.StatusNoContent}}, nil).Once()
		kc.EXPECT().GetRealmClientsIdWithResponse(mock.Anything, realm.Name, "client-uid").
			RunAndReturn(byID("resolved", map[string]interface{}{util.RotatedSecretCreationTimeAttribute: "1750075200"})).Once()
		kc.EXPECT().GetRealmClientsIdClientSecretRotatedWithResponse(mock.Anything, realm.Name, "client-uid").
			Return(&api.GetRealmClientsIdClientSecretRotatedResponse{
				HTTPResponse: &http.Response{StatusCode: http.StatusOK},
				JSON2XX:      &api.CredentialRepresentation{Value: ptr.To("legacy-secret")},
			}, nil).Once()

		Expect(h.CreateOrUpdate(ctx, cl)).To(Succeed())
		Expect(cl.Status.Migration).To(BeNil())
		Expect(cl.Status.LastAppliedChanges.ApprovedHash).To(Equal(secondHash))
		// The legacy secret is still in Keycloak's rotated slot: the grace period was kept.
		rotation := meta.FindStatusCondition(cl.GetConditions(), identityv1.SecretRotationConditionType)
		Expect(rotation.Reason).To(Equal(identityv1.SecretRotationReasonRotated))
	})

	It("releases the service after deletion", func() {
		mockRealmGet(mockK8s, realm)
		svc := keycloakservice.NewMockKeycloakService(GinkgoT())
		svc.EXPECT().DeleteClient(mock.Anything, realm.Name, mock.Anything).Return(nil)
		factory := &recordingFactory{svc: svc}

		Expect(NewHandlerClient(factory, testGate()).Delete(ctx, newValidClient())).To(Succeed())

		Expect(factory.status.Connection).To(Equal(realm.Status.Connection))
		Expect(factory.releases).To(Equal(1))
	})
})
