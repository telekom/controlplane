// Copyright 2026 Deutsche Telekom IT GmbH
//
// SPDX-License-Identifier: Apache-2.0

package listenerdelivery

import (
	"context"

	"github.com/telekom/controlplane/projector/internal/runtime"
	spectrev1 "github.com/telekom/controlplane/spectre/api/v1"
	"k8s.io/apimachinery/pkg/types"
)

// deliveryProcessor removes projections that can no longer be represented.
type deliveryProcessor struct {
	processor  *runtime.Processor[*spectrev1.SpectreApplication, *Data, Key]
	translator *Translator
	repo       runtime.Repository[Key, *Data]
}

func (p *deliveryProcessor) Upsert(ctx context.Context, obj *spectrev1.SpectreApplication) error {
	if skip, _ := p.translator.ShouldSkip(obj); skip {
		// Removes only this object's projected PostgreSQL row; no Kubernetes object is deleted.
		if err := p.repo.Delete(ctx, p.translator.KeyFromObject(obj)); err != nil {
			return err
		}
	}
	return p.processor.Upsert(ctx, obj)
}

func (p *deliveryProcessor) Delete(ctx context.Context, req types.NamespacedName, lastKnown *spectrev1.SpectreApplication) error {
	return p.processor.Delete(ctx, req, lastKnown)
}
