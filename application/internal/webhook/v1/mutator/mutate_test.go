// Copyright 2025 Deutsche Telekom IT GmbH
//
// SPDX-License-Identifier: Apache-2.0

package mutator

import (
	"context"
	"errors"
	"fmt"
	"testing"

	"github.com/stretchr/testify/mock"
	admissionv1 "k8s.io/api/admission/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	fakeclient "sigs.k8s.io/controller-runtime/pkg/client/fake"
	"sigs.k8s.io/controller-runtime/pkg/webhook/admission"

	adminv1 "github.com/telekom/controlplane/admin/api/v1"
	applicationv1 "github.com/telekom/controlplane/application/api/v1"
	"github.com/telekom/controlplane/application/internal/secret"
	cperrors "github.com/telekom/controlplane/common/pkg/errors"
	commontypes "github.com/telekom/controlplane/common/pkg/types"
	"github.com/telekom/controlplane/secret-manager/api"
	"github.com/telekom/controlplane/secret-manager/api/fake"

	. "github.com/onsi/gomega"
)

func TestMutateSecretDryRun(t *testing.T) {
	g := NewWithT(t)
	dryRun := true
	ctx := admission.NewContextWithRequest(context.Background(), admission.Request{AdmissionRequest: admissionv1.AdmissionRequest{Operation: admissionv1.Update, DryRun: &dryRun}})
	app := &applicationv1.Application{Spec: applicationv1.ApplicationSpec{Secret: "rotate", NeedsClient: true}}

	g.Expect(MutateSecret(ctx, "env", app, nil)).To(Succeed())
	g.Expect(app.Spec.Secret).To(Equal("rotate"))
	g.Expect(app.Spec.RotatedSecret).To(BeEmpty())

	app.Spec.NeedsClient = false
	g.Expect(apierrors.IsForbidden(MutateSecret(ctx, "env", app, nil))).To(BeTrue())
}

func TestMutateSecret(t *testing.T) {
	RegisterTestingT(t)

	scheme := runtime.NewScheme()
	_ = adminv1.AddToScheme(scheme)

	zoneRef := commontypes.ObjectRef{Name: "test-zone", Namespace: "test-ns"}

	// Zone with SecretRotation feature enabled
	zoneWithRotation := &adminv1.Zone{
		ObjectMeta: metav1.ObjectMeta{Name: "test-zone", Namespace: "test-ns"},
		Status:     adminv1.ZoneStatus{Features: []adminv1.Feature{{Name: adminv1.FeatureSecretRotation, Enabled: true}}},
	}

	// Zone without SecretRotation feature
	zoneWithoutRotation := &adminv1.Zone{
		ObjectMeta: metav1.ObjectMeta{Name: "test-zone", Namespace: "test-ns"},
	}

	newReader := func(objs ...client.Object) client.Reader {
		return fakeclient.NewClientBuilder().WithScheme(scheme).WithObjects(objs...).Build()
	}

	tests := []struct {
		name                  string
		app                   *applicationv1.Application
		env                   string
		reader                client.Reader
		operation             admissionv1.Operation
		mock                  func(t *testing.T) api.SecretManager
		mockFindSecretId      func(map[string]string, string) (string, bool)
		expectedError         bool
		expectedForbidden     bool
		expectedMessage       string
		expectedPublic        string
		expectedNewSecret     bool
		expectedRotatedSecret string
	}{
		{
			name: "Empty secret generates new UUID",
			app: &applicationv1.Application{
				Spec: applicationv1.ApplicationSpec{
					Team:   "my-team",
					Secret: "",
				},
			},
			env:       "dev",
			reader:    newReader(),
			operation: admissionv1.Create,
			mock: func(t *testing.T) api.SecretManager {
				m := fake.NewMockSecretManager(t)
				m.EXPECT().
					UpsertApplication(mock.Anything, "dev", "my-team", mock.Anything, mock.Anything).
					Return(map[string]string{"clientSecret": "$<new-ref>"}, nil)
				return m
			},
			expectedError:     false,
			expectedNewSecret: true,
		},
		{
			name: "Rotate keyword with graceful rotation stores rotated secret",
			app: &applicationv1.Application{
				ObjectMeta: metav1.ObjectMeta{Generation: 2},
				Spec: applicationv1.ApplicationSpec{
					Team:        "my-team",
					Secret:      "rotate",
					Zone:        zoneRef,
					NeedsClient: true,
				},
				Status: applicationv1.ApplicationStatus{
					ClientSecret: "$<old-ref>",
				},
			},
			env:       "dev",
			reader:    newReader(zoneWithRotation.DeepCopy()),
			operation: admissionv1.Update,
			mock: func(t *testing.T) api.SecretManager {
				m := fake.NewMockSecretManager(t)
				m.EXPECT().
					Get(mock.Anything, "$<old-ref>").
					Return("old-secret-value", nil)
				m.EXPECT().
					UpsertApplication(mock.Anything, "dev", "my-team", mock.Anything, mock.Anything, mock.Anything).
					Return(map[string]string{
						"clientSecret":        "$<new-ref>",
						"rotatedClientSecret": "$<rotated-ref>",
					}, nil)
				return m
			},
			expectedError:         false,
			expectedNewSecret:     true,
			expectedRotatedSecret: "$<rotated-ref>",
		},
		{
			name: "Rotate keyword without graceful rotation does not store rotated secret",
			app: &applicationv1.Application{
				Spec: applicationv1.ApplicationSpec{
					Team:        "my-team",
					Secret:      "rotate",
					Zone:        zoneRef,
					NeedsClient: true,
				},
				Status: applicationv1.ApplicationStatus{
					ClientSecret: "$<old-ref>",
				},
			},
			env:       "dev",
			reader:    newReader(zoneWithoutRotation.DeepCopy()),
			operation: admissionv1.Update,
			mock: func(t *testing.T) api.SecretManager {
				m := fake.NewMockSecretManager(t)
				m.EXPECT().
					UpsertApplication(mock.Anything, "dev", "my-team", mock.Anything, mock.Anything).
					Return(map[string]string{
						"clientSecret": "$<new-ref>",
					}, nil)
				return m
			},
			expectedError:         false,
			expectedNewSecret:     true,
			expectedRotatedSecret: "",
		},
		{
			name: "Rotate without existing status.clientSecret only sets new secret",
			app: &applicationv1.Application{
				ObjectMeta: metav1.ObjectMeta{Generation: 2},
				Spec: applicationv1.ApplicationSpec{
					Team:        "my-team",
					Secret:      "rotate",
					Zone:        zoneRef,
					NeedsClient: true,
				},
				Status: applicationv1.ApplicationStatus{
					ClientSecret: "",
				},
			},
			env:       "dev",
			reader:    newReader(zoneWithRotation.DeepCopy()),
			operation: admissionv1.Update,
			mock: func(t *testing.T) api.SecretManager {
				m := fake.NewMockSecretManager(t)
				m.EXPECT().
					UpsertApplication(mock.Anything, "dev", "my-team", mock.Anything, mock.Anything).
					Return(map[string]string{
						"clientSecret": "$<new-ref>",
					}, nil)
				return m
			},
			mockFindSecretId: func(secrets map[string]string, name string) (string, bool) {
				v, ok := secrets[name]
				return v, ok
			},
			expectedError: true,
		},
		{
			name: "Rotate denied when rotation already in progress (heavy-clicker guard)",
			app: &applicationv1.Application{
				ObjectMeta: metav1.ObjectMeta{Generation: 2},
				Spec: applicationv1.ApplicationSpec{
					Team:          "my-team",
					Secret:        "rotate",
					RotatedSecret: "$<existing-rotated-ref>",
					Zone:          zoneRef,
					NeedsClient:   true,
				},
				Status: applicationv1.ApplicationStatus{
					Conditions: []metav1.Condition{
						{
							Type:   secret.SecretRotationConditionType,
							Status: metav1.ConditionFalse,
							Reason: secret.SecretRotationReasonInProgress,
						},
					},
				},
			},
			env:       "dev",
			reader:    newReader(zoneWithRotation.DeepCopy()),
			operation: admissionv1.Update,
			mock: func(t *testing.T) api.SecretManager {
				return nil
			},
			expectedError:     true,
			expectedForbidden: true,
		},
		{
			name: "Rotate denied when application does not need a client",
			app: &applicationv1.Application{
				ObjectMeta: metav1.ObjectMeta{Generation: 2},
				Spec: applicationv1.ApplicationSpec{
					Team:        "my-team",
					Secret:      "rotate",
					Zone:        zoneRef,
					NeedsClient: false,
				},
				Status: applicationv1.ApplicationStatus{
					ClientSecret: "$<old-ref>",
				},
			},
			env:       "dev",
			reader:    newReader(zoneWithRotation.DeepCopy()),
			operation: admissionv1.Update,
			mock: func(t *testing.T) api.SecretManager {
				// strict mock without expectations: any secret-manager call fails the test
				return fake.NewMockSecretManager(t)
			},
			expectedError:     true,
			expectedForbidden: true,
			expectedMessage:   "spec.needsClient is false",
			expectedPublic:    "secret rotation is not supported because the application has no client (spec.needsClient is false)",
		},
		{
			name: "Custom secret value is passed through",
			app: &applicationv1.Application{
				Spec: applicationv1.ApplicationSpec{
					Team:   "my-team",
					Secret: "my-custom-secret",
				},
			},
			env:       "dev",
			reader:    newReader(),
			operation: admissionv1.Create,
			mock: func(t *testing.T) api.SecretManager {
				m := fake.NewMockSecretManager(t)
				m.EXPECT().
					UpsertApplication(mock.Anything, "dev", "my-team", mock.Anything, mock.Anything).
					Return(map[string]string{"clientSecret": "$<custom-ref>"}, nil)
				return m
			},
			expectedError:     false,
			expectedNewSecret: true,
		},
		{
			name: "Dry-run preview generates a new secret on update",
			app: &applicationv1.Application{
				Spec: applicationv1.ApplicationSpec{
					Team:   "my-team",
					Secret: "$<dry-run>",
				},
			},
			env:       "dev",
			reader:    newReader(),
			operation: admissionv1.Update,
			mock: func(t *testing.T) api.SecretManager {
				m := fake.NewMockSecretManager(t)
				m.EXPECT().
					UpsertApplication(mock.Anything, "dev", "my-team", mock.Anything, mock.Anything).
					Run(func(_ context.Context, _, _, _ string, opts ...api.OnboardingOption) {
						options := &api.OnboardingOptions{}
						for _, opt := range opts {
							opt(options)
						}
						Expect(options.SecretValues).To(HaveKeyWithValue("clientSecret", And(Not(BeEmpty()), Not(Equal("$<dry-run>")))))
					}).
					Return(map[string]string{"clientSecret": "new-ref"}, nil)
				return m
			},
			expectedNewSecret: true,
		},
		{
			name: "Already a reference is a no-op",
			app: &applicationv1.Application{
				Spec: applicationv1.ApplicationSpec{
					Team:   "my-team",
					Secret: "$<existing-ref>",
				},
			},
			env:       "dev",
			reader:    newReader(),
			operation: admissionv1.Update,
			mock: func(t *testing.T) api.SecretManager {
				return nil
			},
			expectedError:     false,
			expectedNewSecret: false,
		},
		{
			name: "Secret-manager error is propagated",
			app: &applicationv1.Application{
				ObjectMeta: metav1.ObjectMeta{Generation: 2},
				Spec: applicationv1.ApplicationSpec{
					Team:        "my-team",
					Secret:      "rotate",
					Zone:        zoneRef,
					NeedsClient: true,
				},
				Status: applicationv1.ApplicationStatus{
					ClientSecret: "$<old-ref>",
				},
			},
			env:       "dev",
			reader:    newReader(zoneWithRotation.DeepCopy()),
			operation: admissionv1.Update,
			mock: func(t *testing.T) api.SecretManager {
				m := fake.NewMockSecretManager(t)
				m.EXPECT().
					Get(mock.Anything, "$<old-ref>").
					Return("old-secret-value", nil)
				m.EXPECT().
					UpsertApplication(mock.Anything, mock.Anything, mock.Anything, mock.Anything, mock.Anything, mock.Anything).
					Return(nil, fmt.Errorf("connection refused"))
				return m
			},
			expectedError:     true,
			expectedNewSecret: false,
		},
		{
			name: "Secret-manager Get error during rotation is propagated",
			app: &applicationv1.Application{
				ObjectMeta: metav1.ObjectMeta{Generation: 2},
				Spec: applicationv1.ApplicationSpec{
					Team:        "my-team",
					Secret:      "rotate",
					Zone:        zoneRef,
					NeedsClient: true,
				},
				Status: applicationv1.ApplicationStatus{
					ClientSecret: "$<old-ref>",
				},
			},
			env:       "dev",
			reader:    newReader(zoneWithRotation.DeepCopy()),
			operation: admissionv1.Update,
			mock: func(t *testing.T) api.SecretManager {
				m := fake.NewMockSecretManager(t)
				m.EXPECT().
					Get(mock.Anything, "$<old-ref>").
					Return("", fmt.Errorf("not found"))
				return m
			},
			expectedError:     true,
			expectedNewSecret: false,
		},
		{
			name: "Missing client secret in response is an error",
			app: &applicationv1.Application{
				ObjectMeta: metav1.ObjectMeta{Generation: 2},
				Spec: applicationv1.ApplicationSpec{
					Team:        "my-team",
					Secret:      "rotate",
					Zone:        zoneRef,
					NeedsClient: true,
				},
				Status: applicationv1.ApplicationStatus{
					ClientSecret: "$<old-ref>",
				},
			},
			env:       "dev",
			reader:    newReader(zoneWithRotation.DeepCopy()),
			operation: admissionv1.Update,
			mock: func(t *testing.T) api.SecretManager {
				m := fake.NewMockSecretManager(t)
				m.EXPECT().
					Get(mock.Anything, "$<old-ref>").
					Return("old-secret-value", nil)
				m.EXPECT().
					UpsertApplication(mock.Anything, mock.Anything, mock.Anything, mock.Anything, mock.Anything, mock.Anything).
					Return(map[string]string{}, nil)
				return m
			},
			mockFindSecretId:  emptyAvailableSecrets,
			expectedError:     true,
			expectedNewSecret: false,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			RegisterTestingT(t)
			t.Cleanup(func() {
				secret.FindSecretId = api.FindSecretId
			})

			previousSecret := tt.app.Spec.Secret
			previousRotatedSecret := tt.app.Spec.RotatedSecret
			sm := tt.mock(t)
			secret.GetSecretManager = func() api.SecretManager { return sm }
			if tt.mockFindSecretId != nil {
				secret.FindSecretId = tt.mockFindSecretId
			}
			err := MutateSecret(admission.NewContextWithRequest(context.Background(), admission.Request{
				AdmissionRequest: admissionv1.AdmissionRequest{Operation: tt.operation},
			}), tt.env, tt.app, tt.reader)
			if tt.expectedError {
				Expect(err).To(HaveOccurred())
				if tt.expectedForbidden {
					Expect(err.Error()).To(ContainSubstring("forbidden"))
					Expect(apierrors.IsForbidden(err)).To(BeTrue())
				}
				if tt.expectedMessage != "" {
					Expect(err.Error()).To(ContainSubstring(tt.expectedMessage))
				}
			} else {
				Expect(err).NotTo(HaveOccurred())
			}
			if tt.expectedForbidden {
				Expect(apierrors.HasStatusCause(err, cperrors.CauseTypePublicMessage)).To(Equal(tt.expectedPublic != ""))
			}
			if tt.expectedPublic != "" {
				var statusErr *apierrors.StatusError
				Expect(errors.As(err, &statusErr)).To(BeTrue())
				msg, ok := cperrors.PublicMessage(statusErr)
				Expect(ok).To(BeTrue())
				Expect(msg).To(Equal(tt.expectedPublic))
			}
			if tt.expectedNewSecret {
				Expect(tt.app.Spec.Secret).NotTo(Equal(previousSecret))
			} else if !tt.expectedError {
				Expect(tt.app.Spec.Secret).To(Equal(previousSecret))
			}
			if tt.expectedForbidden {
				Expect(tt.app.Spec.Secret).To(Equal(previousSecret))
				Expect(tt.app.Spec.RotatedSecret).To(Equal(previousRotatedSecret))
			}
			if tt.expectedRotatedSecret != "" {
				Expect(tt.app.Spec.RotatedSecret).To(Equal(tt.expectedRotatedSecret))
			}
		})
	}
}

func emptyAvailableSecrets(_ map[string]string, _ string) (string, bool) {
	return "", false
}
