// Copyright 2025 Deutsche Telekom IT GmbH
//
// SPDX-License-Identifier: Apache-2.0

package controller

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	admissionv1 "k8s.io/api/admissionregistration/v1"
	"k8s.io/apimachinery/pkg/util/yaml"
	"k8s.io/client-go/kubernetes/scheme"
	"k8s.io/client-go/rest"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/envtest"
	logf "sigs.k8s.io/controller-runtime/pkg/log"
	"sigs.k8s.io/controller-runtime/pkg/log/zap"
	"sigs.k8s.io/controller-runtime/pkg/metrics/server"
	"sigs.k8s.io/controller-runtime/pkg/webhook"

	identityv1 "github.com/telekom/controlplane/identity/api/v1"
	webhookv1 "github.com/telekom/controlplane/identity/internal/webhook/v1"
	"github.com/telekom/controlplane/identity/pkg/keycloak"
	"github.com/telekom/controlplane/identity/test/utils"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	// +kubebuilder:scaffold:imports
)

// These tests use Ginkgo (BDD-style Go testing framework). Refer to
// http://onsi.github.io/ginkgo/ to learn more about Ginkgo.

const (
	timeout           = 2 * time.Second
	interval          = 200 * time.Millisecond
	testNamespace     = "default"
	testEnvironment   = "test"
	mockKeycloak      = true
	preAdmissionLabel = "test.example.org/pre-admission"
)

var (
	cfg       *rest.Config
	k8sClient client.Client
	testEnv   *envtest.Environment
	ctx       context.Context
	cancel    context.CancelFunc

	// discoveryServer serves OIDC discovery documents that advertise
	// publicIssuerBase, which differs from the server's own address.
	discoveryServer *httptest.Server
)

const publicIssuerBase = "https://iris-distcp1-dataplane1.dev.dhei.telekom.de/auth/realms/"

func newDiscoveryServer() *httptest.Server {
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		realmName, ok := strings.CutPrefix(r.URL.Path, "/auth/realms/")
		realmName, found := strings.CutSuffix(realmName, "/.well-known/openid-configuration")
		if !ok || !found || r.Header.Get("Authorization") != "" {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		if _, err := fmt.Fprintf(w, `{"issuer":%q}`, publicIssuerBase+realmName); err != nil {
			GinkgoWriter.Printf("writing discovery response: %v\n", err)
		}
	}))
}

func TestControllers(t *testing.T) {
	RegisterFailHandler(Fail)

	RunSpecs(t, "Controller Suite")
}

var _ = BeforeSuite(func() {
	logf.SetLogger(zap.New(zap.WriteTo(GinkgoWriter), zap.UseDevMode(true)))

	ctx, cancel = context.WithCancel(context.TODO())

	By("bootstrapping test environment")
	manifest, err := os.ReadFile(filepath.Join("..", "..", "config", "webhook", "manifests.yaml"))
	Expect(err).NotTo(HaveOccurred())
	validating := &admissionv1.ValidatingWebhookConfiguration{}
	Expect(yaml.Unmarshal(manifest, validating)).To(Succeed())
	// Seed registrations that predate admission, but always validate finalizer
	// updates on terminating objects with the installed webhook.
	Expect(validating.Webhooks).To(HaveLen(1))
	validating.Webhooks[0].MatchConditions = []admissionv1.MatchCondition{{
		Name:       "validate-current-registrations",
		Expression: fmt.Sprintf("has(object.metadata.deletionTimestamp) || !has(object.metadata.labels) || !('%s' in object.metadata.labels)", preAdmissionLabel),
	}}
	testEnv = &envtest.Environment{
		CRDDirectoryPaths:     []string{filepath.Join("..", "..", "config", "crd", "bases")},
		ErrorIfCRDPathMissing: true,
		WebhookInstallOptions: envtest.WebhookInstallOptions{
			ValidatingWebhooks: []*admissionv1.ValidatingWebhookConfiguration{validating},
		},

		// The BinaryAssetsDirectory is only required if you want to run the tests directly
		// without call the makefile target test. If not informed it will look for the
		// default path defined in controller-runtime which is /usr/local/kubebuilder/.
		// Note that you must have the required binaries setup under the bin directory to perform
		// the tests directly. When we run make test it will be setup and used automatically.
		BinaryAssetsDirectory: filepath.Join("..", "..", "bin", "k8s",
			fmt.Sprintf("%s-%s-%s", os.Getenv("ENVTEST_K8S_VERSION"), runtime.GOOS, runtime.GOARCH)),
	}

	// cfg is defined in this file globally.
	cfg, err = testEnv.Start()
	Expect(err).NotTo(HaveOccurred())
	Expect(cfg).NotTo(BeNil())

	err = identityv1.AddToScheme(scheme.Scheme)
	Expect(err).NotTo(HaveOccurred())

	// +kubebuilder:scaffold:scheme

	k8sClient, err = client.New(cfg, client.Options{Scheme: scheme.Scheme})
	Expect(err).NotTo(HaveOccurred())
	Expect(k8sClient).NotTo(BeNil())

	serving := &testEnv.WebhookInstallOptions
	k8sManager, err := ctrl.NewManager(cfg, ctrl.Options{
		Scheme: scheme.Scheme,
		WebhookServer: webhook.NewServer(webhook.Options{
			Host:    serving.LocalServingHost,
			Port:    serving.LocalServingPort,
			CertDir: serving.LocalServingCertDir,
		}),
		Metrics: server.Options{
			BindAddress: "0",
		},
	})
	Expect(err).ToNot(HaveOccurred())

	RegisterIndexesOrDie(ctx, k8sManager)
	Expect(webhookv1.SetupExternalIdentityProviderWebhookWithManager(k8sManager)).To(Succeed())

	By("Setting up the required mocks")
	discoveryServer = newDiscoveryServer()
	realFactory, err := keycloak.NewServiceFactory(ctx, k8sManager.GetClient())
	Expect(err).ToNot(HaveOccurred())
	Expect(k8sManager.Add(realFactory)).To(Succeed())
	mockFactory := suiteServiceFactory{real: realFactory}

	err = (&ClientReconciler{
		Client:        k8sManager.GetClient(),
		Scheme:        k8sManager.GetScheme(),
		ClientFactory: mockFactory,
	}).SetupWithManager(k8sManager)
	Expect(err).ToNot(HaveOccurred())

	err = (&IdentityProviderReconciler{
		Client: k8sManager.GetClient(),
		Scheme: k8sManager.GetScheme(),
	}).SetupWithManager(k8sManager)
	Expect(err).ToNot(HaveOccurred())

	err = (&ExternalIdentityProviderReconciler{}).SetupWithManager(k8sManager)
	Expect(err).ToNot(HaveOccurred())

	err = (&RealmReconciler{
		Client:        k8sManager.GetClient(),
		Scheme:        k8sManager.GetScheme(),
		ClientFactory: mockFactory,
	}).SetupWithManager(k8sManager)
	Expect(err).ToNot(HaveOccurred())

	go func() {
		defer GinkgoRecover()
		Expect(k8sManager.Start(ctx)).To(Succeed(), "failed to run manager")
	}()
	started := k8sManager.GetWebhookServer().StartedChecker()
	Eventually(func() error { return started(nil) }, 10*time.Second, interval).Should(Succeed())
})

var _ = AfterSuite(func() {
	By("tearing down the test environment")
	cancel()
	discoveryServer.Close()
	err := testEnv.Stop()
	Expect(err).NotTo(HaveOccurred())
})

// suiteServiceFactory returns mocked services unless mockKeycloak is disabled.
type suiteServiceFactory struct {
	real keycloak.ServiceFactory
}

//nolint:gocritic // ServiceFactory keeps a value-based status for callers.
func (f suiteServiceFactory) ServiceFor(ctx context.Context, realm *identityv1.Realm, status identityv1.RealmStatus) (keycloak.KeycloakService, func(), error) {
	if mockKeycloak {
		mockClient := utils.NewKeycloakClientMock(GinkgoT())
		utils.ConfigureKeycloakClientMock(mockClient)
		return keycloak.NewKeycloakService(mockClient,
			keycloak.WithIssuerDiscovery(discoveryServer.Client(), discoveryServer.URL+"/auth/admin/realms/")), func() {}, nil
	}
	return f.real.ServiceFor(ctx, realm, status)
}
