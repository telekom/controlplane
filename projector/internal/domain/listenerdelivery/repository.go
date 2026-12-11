// Copyright 2026 Deutsche Telekom IT GmbH
//
// SPDX-License-Identifier: Apache-2.0

package listenerdelivery

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/telekom/controlplane/controlplane-api/ent"
	entdelivery "github.com/telekom/controlplane/controlplane-api/ent/listenerdelivery"
	"github.com/telekom/controlplane/projector/internal/infrastructure"
	"github.com/telekom/controlplane/projector/internal/metrics"
	"github.com/telekom/controlplane/projector/internal/runtime"
)

type Dependencies interface {
	FindApplicationByMeta(context.Context, string, string) (int, error)
	EvictApplicationByMeta(string, string)
}

type Repository struct {
	client *ent.Client
	deps   Dependencies
}

var _ runtime.Repository[Key, *Data] = (*Repository)(nil)

func NewRepository(client *ent.Client, deps Dependencies) *Repository {
	return &Repository{client: client, deps: deps}
}

func (r *Repository) Upsert(ctx context.Context, data *Data) error {
	start := time.Now()
	defer func() {
		metrics.DBOperationDuration.WithLabelValues("listenerdelivery", metrics.OperationUpsert).Observe(time.Since(start).Seconds())
	}()

	appRef := data.ApplicationNamespace + "/" + data.ApplicationName
	appID, err := r.deps.FindApplicationByMeta(ctx, data.ApplicationNamespace, data.ApplicationName)
	if err != nil {
		if errors.Is(err, infrastructure.ErrEntityNotFound) {
			return runtime.WrapDependencyMissing("application", appRef)
		}
		return fmt.Errorf("find application %s: %w", appRef, err)
	}

	create := r.client.ListenerDelivery.Create().
		SetNamespace(data.Meta.Namespace).
		SetName(data.Meta.Name).
		SetEnvironment(data.Meta.Environment).
		SetDeliveryType(entdelivery.DeliveryType(data.DeliveryType)).
		SetApplicationID(appID)
	if data.CallbackURL != "" {
		create.SetCallbackURL(data.CallbackURL)
	}
	if data.SseURL != "" && !data.KeepSseURL {
		create.SetSseURL(data.SseURL)
	}
	err = create.
		OnConflictColumns(entdelivery.FieldNamespace, entdelivery.FieldName).
		UpdateNewValues().
		Update(func(u *ent.ListenerDeliveryUpsert) {
			if data.CallbackURL == "" {
				u.ClearCallbackURL()
			}
			if data.SseURL == "" && !data.KeepSseURL {
				u.ClearSseURL()
			}
		}).
		Exec(ctx)
	if err != nil {
		if infrastructure.IsFKViolation(err, "") {
			r.deps.EvictApplicationByMeta(data.ApplicationNamespace, data.ApplicationName)
			return runtime.WrapDependencyMissing("application", appRef)
		}
		// ON CONFLICT covers namespace/name, so a unique violation means another
		// SpectreApplication already projects onto this Application.
		if infrastructure.IsUniqueViolation(err) {
			return fmt.Errorf("application %q already has delivery settings from another spectre application: %w", appRef, runtime.ErrSkipSync)
		}
		return fmt.Errorf("upsert listener_delivery %s/%s: %w", data.Meta.Namespace, data.Meta.Name, err)
	}
	return nil
}

func (r *Repository) Delete(ctx context.Context, key Key) error {
	start := time.Now()
	defer func() {
		metrics.DBOperationDuration.WithLabelValues("listenerdelivery", metrics.OperationDelete).Observe(time.Since(start).Seconds())
	}()
	// Namespace and name identify exactly one row; namespaces are environment-prefixed.
	_, err := r.client.ListenerDelivery.Delete().
		Where(entdelivery.NamespaceEQ(key.Namespace), entdelivery.NameEQ(key.Name)).
		Exec(ctx)
	if err != nil {
		return fmt.Errorf("delete listener_delivery %s/%s: %w", key.Namespace, key.Name, err)
	}
	return nil
}
