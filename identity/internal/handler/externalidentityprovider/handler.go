// SPDX-FileCopyrightText: 2026 Deutsche Telekom AG
// SPDX-License-Identifier: Apache-2.0

package externalidentityprovider

import (
	"context"

	"sigs.k8s.io/controller-runtime/pkg/client"

	"github.com/telekom/controlplane/common/pkg/condition"
	"github.com/telekom/controlplane/common/pkg/errors/ctrlerrors"
	"github.com/telekom/controlplane/common/pkg/handler"
	"github.com/telekom/controlplane/common/pkg/util/contextutil"
	identityv1 "github.com/telekom/controlplane/identity/api/v1"
	"github.com/telekom/controlplane/identity/internal/issuer"
)

type HandlerExternalIdentityProvider struct {
	Reader client.Reader
}

var _ handler.Handler[*identityv1.ExternalIdentityProvider] = &HandlerExternalIdentityProvider{}

func (h *HandlerExternalIdentityProvider) CreateOrUpdate(ctx context.Context, idp *identityv1.ExternalIdentityProvider) error {
	// With admission disabled the label can change between the reconciler's
	// initial check and the shared controller's read.
	if idp.Namespace != contextutil.EnvFromContextOrDie(ctx) {
		return ctrlerrors.BlockedErrorf("the environment label must match the provider's namespace")
	}

	// Concurrent admissions can both succeed before either write is visible.
	// After persistence, the later writer must see the earlier one. If both
	// see a conflict, neither becomes ready until the operator removes one.
	conflict, err := issuer.Conflict(ctx, h.Reader, idp)
	if err != nil {
		return ctrlerrors.RetryableErrorf("checking issuer uniqueness: %v", err)
	}
	if conflict != "" {
		return ctrlerrors.BlockedErrorf("%s", conflict)
	}

	idp.SetCondition(condition.NewDoneProcessingCondition("Registered external identity provider"))
	idp.SetCondition(condition.NewReadyCondition(condition.ReasonProvisioned, "External identity provider is registered"))
	return nil
}

func (h *HandlerExternalIdentityProvider) Delete(context.Context, *identityv1.ExternalIdentityProvider) error {
	// The operator owns only the registration, not the external provider.
	return nil
}
