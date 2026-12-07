// Copyright 2026 Deutsche Telekom IT GmbH
//
// SPDX-License-Identifier: Apache-2.0

package client

import (
	"context"
	"fmt"
	"net/http"

	"github.com/stretchr/testify/mock"

	"github.com/telekom/controlplane/common/pkg/changeset"
	"github.com/telekom/controlplane/common/pkg/client"
	"github.com/telekom/controlplane/common/pkg/client/fake"
	common "github.com/telekom/controlplane/common/pkg/types"
	identityv1 "github.com/telekom/controlplane/identity/api/v1"
	"github.com/telekom/controlplane/identity/pkg/api"
	"github.com/telekom/controlplane/identity/pkg/keycloak"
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
