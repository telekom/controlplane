// Copyright 2025 Deutsche Telekom IT GmbH
//
// SPDX-License-Identifier: Apache-2.0

package v1

import (
	"context"
	"fmt"
	"net"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/mock"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/envtest"
	metricsserver "sigs.k8s.io/controller-runtime/pkg/metrics/server"
	"sigs.k8s.io/controller-runtime/pkg/webhook"

	applicationv1 "github.com/telekom/controlplane/application/api/v1"
	"github.com/telekom/controlplane/application/internal/secret"
	"github.com/telekom/controlplane/common/pkg/config"
	secretsapi "github.com/telekom/controlplane/secret-manager/api"
	"github.com/telekom/controlplane/secret-manager/api/fake"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
)

func TestApplicationWebhook(t *testing.T) {
	RegisterFailHandler(Fail)
	RunSpecs(t, "Application Webhook Suite")
}

// Exercise admission and CRD validation together: dry runs must supply a valid
// secret without onboarding it or persisting the Application.
var _ = Describe("Application admission dry runs", Ordered, func() {
	var (
		ctx           context.Context
		cancel        context.CancelFunc
		testEnv       *envtest.Environment
		k8sClient     client.Client
		secretCalls   atomic.Int32
		originalGet   func() secretsapi.SecretManager
		secretManager atomic.Pointer[fake.MockSecretManager]
	)

	BeforeAll(func() {
		ctx, cancel = context.WithCancel(context.Background())
		testEnv = &envtest.Environment{
			CRDDirectoryPaths:     []string{filepath.Join("..", "..", "..", "config", "crd", "bases")},
			ErrorIfCRDPathMissing: true,
			WebhookInstallOptions: envtest.WebhookInstallOptions{
				Paths: []string{filepath.Join("..", "..", "..", "config", "webhook")},
			},
		}
		cfg, err := testEnv.Start()
		Expect(err).NotTo(HaveOccurred())

		scheme := runtime.NewScheme()
		Expect(corev1.AddToScheme(scheme)).To(Succeed())
		Expect(applicationv1.AddToScheme(scheme)).To(Succeed())
		options := testEnv.WebhookInstallOptions
		mgr, err := ctrl.NewManager(cfg, ctrl.Options{
			Scheme: scheme,
			WebhookServer: webhook.NewServer(webhook.Options{
				Host: options.LocalServingHost, Port: options.LocalServingPort, CertDir: options.LocalServingCertDir,
			}),
			Metrics: metricsserver.Options{BindAddress: "0"},
		})
		Expect(err).NotTo(HaveOccurred())
		Expect(SetupApplicationWebhookWithManager(mgr)).To(Succeed())
		k8sClient, err = client.New(cfg, client.Options{Scheme: scheme})
		Expect(err).NotTo(HaveOccurred())

		originalGet = secret.GetSecretManager
		secret.GetSecretManager = func() secretsapi.SecretManager {
			secretCalls.Add(1)
			return secretManager.Load()
		}
		go func() {
			defer GinkgoRecover()
			Expect(mgr.Start(ctx)).To(Succeed())
		}()
		address := net.JoinHostPort(options.LocalServingHost, fmt.Sprint(options.LocalServingPort))
		Eventually(func() error {
			conn, err := net.DialTimeout("tcp", address, time.Second)
			if err != nil {
				return err
			}
			return conn.Close()
		}, 10*time.Second, 100*time.Millisecond).Should(Succeed())
	})

	AfterAll(func() {
		secret.GetSecretManager = originalGet
		cancel()
		Expect(testEnv.Stop()).To(Succeed())
	})

	newApplication := func(name string) *unstructured.Unstructured {
		return &unstructured.Unstructured{Object: map[string]interface{}{
			"apiVersion": applicationv1.GroupVersion.String(),
			"kind":       "Application",
			"metadata": map[string]interface{}{
				"name": name, "namespace": "default",
				"labels": map[string]interface{}{config.EnvironmentLabelKey: "test"},
			},
			"spec": map[string]interface{}{
				"team": "test", "teamEmail": "team@example.com",
				"zone":     map[string]interface{}{"name": "test", "namespace": "default"},
				"failover": map[string]interface{}{"enabled": false},
			},
		}}
	}

	DescribeTable("defaults a missing secret without persisting or onboarding it", func(name string, includeEmpty bool) {
		app := newApplication(name)
		if includeEmpty {
			Expect(unstructured.SetNestedField(app.Object, "", "spec", "secret")).To(Succeed())
		}
		Expect(k8sClient.Create(ctx, app, client.DryRunAll)).To(Succeed())
		value, found, err := unstructured.NestedString(app.Object, "spec", "secret")
		Expect(err).NotTo(HaveOccurred())
		Expect(found).To(BeTrue())
		Expect(value).To(Equal(secretsapi.ToRef("dry-run")))
		Expect(apierrors.IsNotFound(k8sClient.Get(ctx, client.ObjectKeyFromObject(app), newApplication(name)))).To(BeTrue())
		Expect(secretCalls.Load()).To(BeZero())
	},
		Entry("empty secret", "empty-secret", true),
		Entry("omitted secret", "omitted-secret", false),
	)

	It("does not persist an empty-secret dry-run update", func() {
		app := newApplication("update-secret")
		Expect(unstructured.SetNestedField(app.Object, "$<existing>", "spec", "secret")).To(Succeed())
		Expect(k8sClient.Create(ctx, app)).To(Succeed())
		Expect(unstructured.SetNestedField(app.Object, "", "spec", "secret")).To(Succeed())
		Expect(k8sClient.Update(ctx, app, client.DryRunAll)).To(Succeed())
		value, found, err := unstructured.NestedString(app.Object, "spec", "secret")
		Expect(err).NotTo(HaveOccurred())
		Expect(found).To(BeTrue())
		Expect(value).To(Equal(secretsapi.ToRef("dry-run")))
		stored := newApplication("update-secret")
		Expect(k8sClient.Get(ctx, client.ObjectKeyFromObject(app), stored)).To(Succeed())
		value, found, err = unstructured.NestedString(stored.Object, "spec", "secret")
		Expect(err).NotTo(HaveOccurred())
		Expect(found).To(BeTrue())
		Expect(value).To(Equal("$<existing>"))
		Expect(secretCalls.Load()).To(BeZero())
	})

	It("onboards a generated secret when creating from dry-run output", func() {
		calls := make(chan map[string]any, 1)
		manager := fake.NewMockSecretManager(GinkgoT())
		manager.EXPECT().
			UpsertApplication(mock.Anything, "test", "test", "apply-preview", mock.Anything).
			Run(func(_ context.Context, _, _, _ string, opts ...secretsapi.OnboardingOption) {
				options := &secretsapi.OnboardingOptions{}
				for _, opt := range opts {
					opt(options)
				}
				calls <- options.SecretValues
			}).
			Return(map[string]string{"clientSecret": "onboarded"}, nil).
			Once()
		secretManager.Store(manager)

		app := newApplication("apply-preview")
		Expect(k8sClient.Create(ctx, app, client.DryRunAll)).To(Succeed())
		value, found, err := unstructured.NestedString(app.Object, "spec", "secret")
		Expect(err).NotTo(HaveOccurred())
		Expect(found).To(BeTrue())
		Expect(value).To(Equal("$<dry-run>"))
		Expect(secretCalls.Load()).To(BeZero())

		app.SetResourceVersion("")
		app.SetUID("")
		app.SetCreationTimestamp(metav1.Time{})
		app.SetManagedFields(nil)
		Expect(k8sClient.Create(ctx, app)).To(Succeed())
		Expect(secretCalls.Load()).To(Equal(int32(1)))
		var values map[string]any
		Eventually(calls, time.Second).Should(Receive(&values))
		Expect(values).To(HaveKeyWithValue("clientSecret", And(BeAssignableToTypeOf(""), Not(BeEmpty()), Not(Equal("$<dry-run>")))))
		stored := newApplication("apply-preview")
		Expect(k8sClient.Get(ctx, client.ObjectKeyFromObject(app), stored)).To(Succeed())
		value, found, err = unstructured.NestedString(stored.Object, "spec", "secret")
		Expect(err).NotTo(HaveOccurred())
		Expect(found).To(BeTrue())
		Expect(value).To(Equal("$<onboarded>"))
	})
})
