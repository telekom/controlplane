// Copyright 2025 Deutsche Telekom IT GmbH
//
// SPDX-License-Identifier: Apache-2.0

package subscriber

import (
	"bytes"
	"context"

	"github.com/pkg/errors"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"sigs.k8s.io/controller-runtime/pkg/log"

	"github.com/telekom/controlplane/common/pkg/changeset"
	cclient "github.com/telekom/controlplane/common/pkg/client"
	"github.com/telekom/controlplane/common/pkg/condition"
	cconfig "github.com/telekom/controlplane/common/pkg/config"
	"github.com/telekom/controlplane/common/pkg/errors/ctrlerrors"
	"github.com/telekom/controlplane/common/pkg/handler"
	"github.com/telekom/controlplane/common/pkg/util/contextutil"
	file_api "github.com/telekom/controlplane/file-manager/api"
	pubsubv1 "github.com/telekom/controlplane/pubsub/api/v1"
	"github.com/telekom/controlplane/pubsub/internal/handler/util"
	"github.com/telekom/controlplane/pubsub/internal/service"
)

var _ handler.Handler[*pubsubv1.Subscriber] = &SubscriberHandler{}

type SubscriberHandler struct {
	// Gate is the gate of the change pipeline (see changeset.Run). A nil Gate writes every
	// change directly.
	Gate *changeset.Gate
}

func (h *SubscriberHandler) CreateOrUpdate(ctx context.Context, obj *pubsubv1.Subscriber) error {
	logger := log.FromContext(ctx)

	publisher, err := util.GetPublisher(ctx, obj.Spec.Publisher)
	if err != nil {
		return errors.Wrapf(err, "failed to resolve Publisher %q", obj.Spec.Publisher.String())
	}

	eventStore, err := util.GetEventStore(ctx, publisher.Spec.EventStore)
	if err != nil {
		return errors.Wrapf(err, "failed to resolve EventStore %q from Publisher %q", publisher.Spec.EventStore.String(), obj.Spec.Publisher.String())
	}
	environment := effectiveEnvironmentName(ctx, eventStore)

	if cconfig.FeatureFileManager.IsEnabled() && publisher.Spec.JsonSchema != "" {
		buf := bytes.NewBuffer(nil)
		res, dlErr := getFileManager().DownloadFile(ctx, publisher.Spec.JsonSchema, buf)
		if dlErr != nil {
			return errors.Wrapf(dlErr, "failed to download JSON schema from Publisher %q", obj.Spec.Publisher.String())
		}
		if res.ContentType != "application/json" {
			return ctrlerrors.BlockedErrorf("Expected content type application/json for JSON schema, got %q", res.ContentType)
		}
		// Set the downloaded JSON schema in the payload so it's included in the subscription resource sent to the configuration backend.
		publisher.Spec.JsonSchema = buf.String()
	}

	subscriptionID := getOrGenerateSubscriptionID(obj, environment, publisher.Spec.EventType)
	resource, err := normalize(BuildSubscriptionResource(obj, publisher, subscriptionID, environment))
	if err != nil {
		return err
	}
	entity := subscriptionEntity{svc: getConfigService(eventStore), id: subscriptionID}

	// The backend change is planned, decided on by the gate and only then written.
	err = changeset.Run(ctx, h.Gate, obj, "Subscriber", func(ctx context.Context, _ *pubsubv1.Subscriber) error {
		_, outcome, reconcileErr := changeset.Reconcile(ctx, h.Gate, entity, resource)
		if reconcileErr != nil {
			return reconcileErr
		}
		if outcome == changeset.OutcomeWritten {
			logger.Info("Subscription registered in configuration backend",
				"subscriptionId", subscriptionID,
				"publisher", publisher.Name,
				"eventStore", eventStore.Name,
				"subscriberId", obj.Spec.SubscriberId)
		}
		return nil
	})
	if err != nil {
		return err
	}

	obj.Status.SubscriptionId = subscriptionID
	obj.SetCondition(condition.NewReadyCondition("SubscriberReady",
		"Subscription registered in configuration backend"))
	obj.SetCondition(condition.NewDoneProcessingCondition("Subscriber is ready"))

	return nil
}

func (h *SubscriberHandler) Delete(ctx context.Context, obj *pubsubv1.Subscriber) error {
	logger := log.FromContext(ctx)
	c := cclient.ClientFromContextOrDie(ctx)

	publisher := &pubsubv1.Publisher{}
	err := c.Get(ctx, obj.Spec.Publisher.K8s(), publisher)
	if err != nil {
		if apierrors.IsNotFound(err) {
			logger.Info("Publisher already deleted, skipping cleanup",
				"publisher", obj.Spec.Publisher.String(),
				"subscriberId", obj.Spec.SubscriberId)
			return nil
		}
		return errors.Wrapf(err, "failed to resolve Publisher %q during delete", obj.Spec.Publisher.String())
	}

	eventStore, err := util.GetEventStore(ctx, publisher.Spec.EventStore)
	if err != nil {
		return errors.Wrapf(err, "failed to resolve EventStore %q from Publisher %q", publisher.Spec.EventStore.String(), obj.Spec.Publisher.String())
	}
	environment := effectiveEnvironmentName(ctx, eventStore)

	subscriptionID := getOrGenerateSubscriptionID(obj, environment, publisher.Spec.EventType)
	resource := BuildSubscriptionResource(obj, publisher, subscriptionID, environment)

	configSvc := getConfigService(eventStore)
	entity := subscriptionEntity{svc: configSvc, id: subscriptionID}

	return changeset.Run(ctx, h.Gate, obj, "Subscriber", func(ctx context.Context, _ *pubsubv1.Subscriber) error {
		current, found, getErr := entity.Get(ctx)
		if getErr != nil {
			return getErr
		}
		if !found {
			logger.V(1).Info("Subscription not found in configuration backend, nothing to deregister",
				"subscriptionId", subscriptionID)
			return nil
		}
		ref := changeset.Ref{Kind: KindSubscription, Name: subscriptionID}
		return changeset.Delete(ctx, h.Gate, ref, current, func(ctx context.Context) error {
			if delErr := configSvc.DeleteSubscription(ctx, subscriptionID, resource); delErr != nil {
				return errors.Wrap(delErr, "failed to deregister subscription from configuration backend")
			}
			logger.Info("Subscription deregistered from configuration backend",
				"subscriptionId", subscriptionID,
				"subscriberId", obj.Spec.SubscriberId)
			return nil
		})
	})
}

var getFileManager = func() file_api.FileManager {
	return file_api.GetFileManager()
}

var getConfigService = func(eventStore *pubsubv1.EventStore) service.ConfigService {
	return service.NewConfigService(service.ConfigServiceConfig{
		BaseURL:      eventStore.Spec.Url,
		TokenURL:     eventStore.Spec.TokenUrl,
		ClientID:     eventStore.Spec.ClientId,
		ClientSecret: eventStore.Spec.ClientSecret,
	})
}

func effectiveEnvironmentName(ctx context.Context, eventStore *pubsubv1.EventStore) string {
	if eventStore.Spec.OverwriteEnvironmentName != "" {
		return eventStore.Spec.OverwriteEnvironmentName
	}
	return contextutil.EnvFromContextOrDie(ctx)
}

// getOrGenerateSubscriptionID returns the subscription ID from status if available,
// otherwise generates it deterministically from environment, eventType, and subscriberId.
func getOrGenerateSubscriptionID(obj *pubsubv1.Subscriber, environment, eventType string) string {
	if obj.Status.SubscriptionId != "" {
		return obj.Status.SubscriptionId
	}
	return GenerateSubscriptionID(environment, eventType, obj.Spec.SubscriberId)
}
