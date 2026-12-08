// Copyright 2026 Deutsche Telekom IT GmbH
//
// SPDX-License-Identifier: Apache-2.0

package subscriber

import (
	"context"
	"encoding/json"

	"github.com/pkg/errors"

	"github.com/telekom/controlplane/common/pkg/changeset"
	"github.com/telekom/controlplane/pubsub/internal/service"
)

// KindSubscription is the configuration backend entity kind in the change pipeline and its
// ignore list.
const KindSubscription = "subscription"

// EntityKinds are the configuration backend entity kinds of the pubsub operator.
var EntityKinds = []string{KindSubscription}

var (
	_ changeset.Entity[service.SubscriptionResource, service.SubscriptionResource] = subscriptionEntity{}
	_ changeset.Comparer[service.SubscriptionResource]                             = subscriptionEntity{}
	_ changeset.Namer[service.SubscriptionResource]                                = subscriptionEntity{}
)

// subscriptionEntity is a subscription in the configuration backend. It carries no secrets,
// so it needs no changeset.SecretMasker.
type subscriptionEntity struct {
	svc service.ConfigService
	id  string
}

func (e subscriptionEntity) Kind() string { return KindSubscription }

func (e subscriptionEntity) NameOf(service.SubscriptionResource) string { return e.id }

func (e subscriptionEntity) Get(ctx context.Context) (*service.SubscriptionResource, bool, error) {
	current, err := e.svc.GetSubscription(ctx, e.id)
	if errors.Is(err, service.ErrSubscriptionNotFound) {
		return nil, false, nil
	}
	if err != nil {
		return nil, false, errors.Wrap(err, "failed to read subscription from configuration backend")
	}
	return current, true, nil
}

// Project normalizes current like the desired body (see normalize).
func (e subscriptionEntity) Project(current *service.SubscriptionResource) (service.SubscriptionResource, error) {
	return normalize(*current)
}

func (e subscriptionEntity) Write(ctx context.Context, desired *service.SubscriptionResource) (*service.SubscriptionResource, error) {
	if err := e.svc.PutSubscription(ctx, e.id, *desired); err != nil {
		return nil, errors.Wrap(err, "failed to register subscription in configuration backend")
	}
	return desired, nil
}

// Comparable drops createdAt, which the backend sets and the operator does not manage.
func (e subscriptionEntity) Comparable(desired, current service.SubscriptionResource) (service.SubscriptionResource, service.SubscriptionResource) { //nolint:gocritic // hugeParam: signature of changeset.Comparer
	current.Spec.Subscription.CreatedAt = desired.Spec.Subscription.CreatedAt
	return desired, current
}

// normalize returns resource as the backend stores it: in its JSON form, where an empty and
// a missing list are the same. The desired and the current body are both normalized, so such
// a difference is never reported as a change.
func normalize(resource service.SubscriptionResource) (service.SubscriptionResource, error) { //nolint:gocritic // hugeParam: returns a modified copy
	raw, err := json.Marshal(resource)
	if err != nil {
		return service.SubscriptionResource{}, errors.Wrap(err, "failed to serialize subscription")
	}
	out := service.SubscriptionResource{}
	if err := json.Unmarshal(raw, &out); err != nil {
		return service.SubscriptionResource{}, errors.Wrap(err, "failed to deserialize subscription")
	}
	return out, nil
}
