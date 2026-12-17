// SPDX-FileCopyrightText: 2026 Deutsche Telekom AG
// SPDX-License-Identifier: Apache-2.0

package v1

import (
	"context"

	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/util/validation/field"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/webhook/admission"

	"github.com/telekom/controlplane/common/pkg/config"
	"github.com/telekom/controlplane/common/pkg/controller"
	identityv1 "github.com/telekom/controlplane/identity/api/v1"
	"github.com/telekom/controlplane/identity/internal/issuer"
)

func SetupExternalIdentityProviderWebhookWithManager(mgr ctrl.Manager) error {
	return ctrl.NewWebhookManagedBy(mgr, &identityv1.ExternalIdentityProvider{}).
		WithValidator(&ExternalIdentityProviderValidator{Reader: mgr.GetAPIReader()}).
		Complete()
}

// +kubebuilder:webhook:path=/validate-identity-cp-ei-telekom-de-v1-externalidentityprovider,mutating=false,failurePolicy=fail,sideEffects=None,groups=identity.cp.ei.telekom.de,resources=externalidentityproviders,verbs=create;update,versions=v1,name=vexternalidentityprovider-v1.kb.io,admissionReviewVersions=v1

type ExternalIdentityProviderValidator struct {
	Reader client.Reader
}

func (v *ExternalIdentityProviderValidator) ValidateCreate(
	ctx context.Context, provider *identityv1.ExternalIdentityProvider,
) (admission.Warnings, error) {
	if err := validateProviderEnvironment(provider); err != nil {
		return nil, err
	}
	conflict, err := issuer.Conflict(ctx, v.Reader, provider)
	if err != nil {
		return nil, apierrors.NewInternalError(err)
	}
	if conflict != "" {
		return nil, apierrors.NewInvalid(identityv1.GroupVersion.WithKind("ExternalIdentityProvider").GroupKind(),
			provider.Name, field.ErrorList{field.Invalid(field.NewPath("spec", "issuers"), provider.Spec.Issuers, conflict)})
	}
	return nil, nil
}

// Neither the issuer set nor the namespace can change after creation.
func (v *ExternalIdentityProviderValidator) ValidateUpdate(
	_ context.Context, _, provider *identityv1.ExternalIdentityProvider,
) (admission.Warnings, error) {
	return nil, validateProviderEnvironment(provider)
}

func validateProviderEnvironment(provider *identityv1.ExternalIdentityProvider) error {
	env, ok := controller.GetEnvironment(provider)
	if ok && env == provider.Namespace {
		return nil
	}
	path := field.NewPath("metadata", "labels").Key(config.EnvironmentLabelKey)
	return apierrors.NewInvalid(identityv1.GroupVersion.WithKind("ExternalIdentityProvider").GroupKind(),
		provider.Name, field.ErrorList{field.Invalid(path, env, "must match the provider's namespace")})
}

func (v *ExternalIdentityProviderValidator) ValidateDelete(
	context.Context, *identityv1.ExternalIdentityProvider,
) (admission.Warnings, error) {
	return nil, nil
}
