// Copyright 2026 Deutsche Telekom IT GmbH
//
// SPDX-License-Identifier: Apache-2.0

package subscriber

import (
	"context"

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
	_ changeset.Entity[service.SubscriptionResource, service.SubscriptionResource] = &subscriptionEntity{}
	_ changeset.Comparer[service.SubscriptionResource]                             = &subscriptionEntity{}
	_ changeset.Namer[service.SubscriptionResource]                                = &subscriptionEntity{}
)

// subscriptionEntity is a subscription in the configuration backend. It carries no secrets,
// so it needs no changeset.SecretMasker.
type subscriptionEntity struct {
	svc service.ConfigService
	id  string
	// createdAt is the creation time the backend holds, read by Get and kept by Write.
	createdAt string
}

func (e *subscriptionEntity) Kind() string { return KindSubscription }

func (e *subscriptionEntity) NameOf(service.SubscriptionResource) string { return e.id }

func (e *subscriptionEntity) Get(ctx context.Context) (*service.SubscriptionResource, bool, error) {
	current, err := e.svc.GetSubscription(ctx, e.id)
	if errors.Is(err, service.ErrSubscriptionNotFound) {
		e.createdAt = ""
		return nil, false, nil
	}
	if err != nil {
		return nil, false, errors.Wrap(err, "failed to read subscription from configuration backend")
	}
	e.createdAt = current.Spec.Subscription.CreatedAt
	return current, true, nil
}

func (e *subscriptionEntity) Project(current *service.SubscriptionResource) (service.SubscriptionResource, error) {
	return *current, nil
}

// Write keeps the creation time the backend holds: a PUT replaces the whole subscription.
func (e *subscriptionEntity) Write(ctx context.Context, desired *service.SubscriptionResource) (*service.SubscriptionResource, error) {
	if desired.Spec.Subscription.CreatedAt == "" {
		desired.Spec.Subscription.CreatedAt = e.createdAt
	}
	if err := e.svc.PutSubscription(ctx, e.id, *desired); err != nil {
		return nil, errors.Wrap(err, "failed to register subscription in configuration backend")
	}
	return desired, nil
}

// Comparable drops createdAt, which the backend sets and the operator does not manage. Bodies
// without a diff in the pipeline's comparison, which treats empty values such as an empty
// trigger like missing ones, are returned as equal, so that no change without a diff is planned.
func (e *subscriptionEntity) Comparable(desired, current service.SubscriptionResource) (service.SubscriptionResource, service.SubscriptionResource) { //nolint:gocritic // hugeParam: signature of changeset.Comparer
	current.Spec.Subscription.CreatedAt = desired.Spec.Subscription.CreatedAt
	// A comparison error is reported by the gate, which compares the bodies again.
	if diffs, err := changeset.Compare(desired, current); err == nil && len(diffs) == 0 {
		return desired, desired
	}
	return desired, current
}
