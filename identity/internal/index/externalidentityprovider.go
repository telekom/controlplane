// SPDX-FileCopyrightText: 2026 Deutsche Telekom AG
// SPDX-License-Identifier: Apache-2.0

package index

import (
	"context"
	"os"

	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"

	identityv1 "github.com/telekom/controlplane/identity/api/v1"
)

const FieldSpecIssuers = "spec.issuers"

func RegisterIssuerIndexOrDie(ctx context.Context, mgr ctrl.Manager) {
	issuers := func(obj client.Object) []string {
		provider, ok := obj.(*identityv1.ExternalIdentityProvider)
		if !ok {
			return nil
		}
		return provider.Spec.Issuers
	}
	err := mgr.GetFieldIndexer().IndexField(ctx, &identityv1.ExternalIdentityProvider{}, FieldSpecIssuers, issuers)
	if err != nil {
		ctrl.Log.Error(err, "Unable to index external identity providers by issuer")
		os.Exit(1)
	}
}
