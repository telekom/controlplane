// Copyright 2025 Deutsche Telekom IT GmbH
//
// SPDX-License-Identifier: Apache-2.0

package client

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"slices"
	"sync"

	"github.com/go-logr/logr"

	"github.com/telekom/controlplane/common/pkg/changeset"
	"github.com/telekom/controlplane/common/pkg/util/contextutil"
	kong "github.com/telekom/controlplane/gateway/pkg/kong/api"
)

// consumerLocks holds one mutex per Kong and consumer name. It serializes the read-modify-write
// cycles on a consumer: the environments on a shared Kong use the same consumer, and Kong has no
// conditional write, so two of them could otherwise overwrite each other's env tag. A client
// lives for one reconcile only, hence the package scope. Entries are never removed; there are
// only as many as consumers. Writers outside this process are not covered.
var consumerLocks sync.Map

// lockConsumer locks the consumer on the Kong of this client and returns the unlock function.
func (c *kongClient) lockConsumer(name string) func() {
	value, _ := consumerLocks.LoadOrStore([2]string{c.server, name}, &sync.Mutex{})
	mutex := value.(*sync.Mutex) //nolint:forcetypeassert,errcheck // only mutexes are stored
	mutex.Lock()
	return mutex.Unlock
}

// CreateOrReplaceConsumer writes the consumer and its group. The environments on a shared Kong
// share one consumer per client ID: each adds its own env tag and keeps all other tags.
func (c *kongClient) CreateOrReplaceConsumer(ctx context.Context, consumer CustomConsumer) (*kong.Consumer, error) {
	consumerName := consumer.GetConsumerName()
	defer c.lockConsumer(consumerName)()

	tags := []string{
		BuildTag("env", contextutil.EnvFromContextOrDie(ctx)),
		BuildTag("consumer", consumerName),
	}

	body := kong.CreateConsumerJSONRequestBody{
		CustomId: consumerName,
		Username: consumerName,
		Tags:     normalizeSet(&tags),
	}

	kongConsumer, _, err := reconcile(ctx, c.gate, &consumerEntity{client: c.client, name: consumerName}, body)
	if err != nil {
		return nil, err
	}
	if kongConsumer.Id == nil {
		return nil, fmt.Errorf("consumer response ID is missing")
	}

	// A planned consumer does not exist in Kong yet, so it is in no group.
	isInGroup := false
	if !changeset.IsPlanned(*kongConsumer.Id) {
		isInGroup, err = c.isConsumerInGroup(ctx, consumerName)
		if err != nil {
			return nil, err
		}
	}
	if !isInGroup {
		if err := c.addConsumerToGroup(ctx, consumerName); err != nil {
			return nil, fmt.Errorf("failed to add consumer to group: %w", err)
		}
	}

	consumer.SetId(*kongConsumer.Id)
	return kongConsumer, nil
}

// DeleteConsumer removes the environment from the consumer. While another environment is
// tagged on it, only the own tag and the own plugins are removed; otherwise the consumer is
// deleted.
func (c *kongClient) DeleteConsumer(ctx context.Context, consumer CustomConsumer) error {
	defer c.lockConsumer(consumer.GetConsumerName())()

	e := &consumerEntity{client: c.client, name: consumer.GetConsumerName()}
	current, found, err := e.Get(ctx)
	if err != nil {
		return err
	}
	// A consumer that is gone already, or whose creation was never applied, needs no
	// deletion, and so no approval.
	if !found {
		return nil
	}
	id := valueOrZero(current.Id)
	if id == "" {
		return fmt.Errorf("consumer response ID is missing")
	}
	body, err := e.Project(current)
	if err != nil {
		return err
	}
	ref := changeset.Ref{Kind: kindConsumer, Name: e.name, ID: id}

	ownTag := BuildTag("env", contextutil.EnvFromContextOrDie(ctx))
	if usedByOtherEnv(valueOrZero(current.Tags), ownTag) {
		return c.releaseConsumer(ctx, consumer, e, ref, body, ownTag)
	}

	write, err := c.gate.CheckDelete(ctx, ref, body)
	if err != nil || !write {
		return err
	}
	// Deleting by ID removes exactly the consumer that was checked, even if the username
	// was taken over in between.
	response, err := c.client.DeleteConsumerWithResponse(ctx, id)
	if err != nil {
		return fmt.Errorf("failed to delete consumer: %w", HandleClientError(err))
	}
	if err := CheckStatusCode(response, http.StatusOK, http.StatusNoContent, http.StatusNotFound); err != nil {
		return fmt.Errorf("failed to delete consumer (%d): %s: %w", response.StatusCode(), summarizeBody(response.Body), err)
	}
	return nil
}

// releaseConsumer removes the plugins and the tag of this environment from a consumer that
// other environments still use. The tag goes last, so a failed release is retried in full.
func (c *kongClient) releaseConsumer(ctx context.Context, consumer CustomConsumer, e *consumerEntity, ref changeset.Ref, current kong.CreateConsumerJSONRequestBody, ownTag string) error {
	logr.FromContextOrDiscard(ctx).V(1).Info("keeping consumer used by other environments", "id", ref.ID, "tags", valueOrZero(current.Tags))

	// Plugins that are also bound to a route belong to the Route and are removed with it.
	if err := c.CleanupPlugins(ctx, nil, consumer, nil); err != nil {
		return fmt.Errorf("failed to clean up plugins of shared consumer: %w", err)
	}

	desired := current
	tags := slices.DeleteFunc(slices.Clone(valueOrZero(current.Tags)), func(tag string) bool { return tag == ownTag })
	desired.Tags = normalizeSet(&tags)
	return changeset.Write(ctx, c.gate, ref, desired, current, true, func(ctx context.Context) error {
		_, err := e.put(ctx, &desired)
		return err
	})
}

// usedByOtherEnv reports whether the tags contain an env tag other than ownTag.
func usedByOtherEnv(tags []string, ownTag string) bool {
	return hasTagPrefix(BuildTag("env", ""))(slices.DeleteFunc(slices.Clone(tags), func(tag string) bool { return tag == ownTag }))
}

func (c *kongClient) addConsumerToGroup(ctx context.Context, consumerName string) error {
	groupName := consumerName
	if write, err := c.gate.CheckWrite(ctx, changeset.Ref{Kind: kindConsumerGroup, Name: consumerName}, map[string]string{"group": groupName}, nil, false); err != nil || !write {
		return err
	}
	response, err := c.client.AddConsumerToGroupWithResponse(ctx, consumerName, kong.AddConsumerToGroupJSONRequestBody{
		Group: &groupName,
	})
	if err != nil {
		return fmt.Errorf("failed to add consumer to group: %w", HandleClientError(err))
	}
	if err := CheckStatusCode(response, http.StatusOK, http.StatusCreated); err != nil {
		return fmt.Errorf("failed to add consumer to group (%d): %s: %w", response.StatusCode(), summarizeBody(response.Body), err)
	}

	return nil
}

func (c *kongClient) isConsumerInGroup(ctx context.Context, consumerName string) (bool, error) {
	response, err := c.client.ViewGroupConsumerWithResponse(ctx, consumerName)
	if err != nil {
		return false, fmt.Errorf("error occurred when getting consumer group: %w", HandleClientError(err))
	}

	if err := CheckStatusCode(response, http.StatusOK); err != nil {
		return false, fmt.Errorf("error occurred when getting consumer group: %w", err)
	}
	if response.JSON200 == nil {
		return false, fmt.Errorf("consumer group response body is missing")
	}
	if response.JSON200.Data == nil {
		return false, fmt.Errorf("consumer group response data is missing")
	}

	return len(*response.JSON200.Data) > 0, nil
}

type consumerEntity struct {
	client  KongAdminApi
	name    string
	current *kong.Consumer
}

var (
	_ entity[kong.CreateConsumerJSONRequestBody, kong.Consumer] = &consumerEntity{}
	_ comparer[kong.CreateConsumerJSONRequestBody]              = &consumerEntity{}
)

func (e *consumerEntity) Kind() string { return kindConsumer }

func (e *consumerEntity) Get(ctx context.Context) (*kong.Consumer, bool, error) {
	response, err := e.client.GetConsumerWithResponse(ctx, e.name)
	if err != nil {
		return nil, false, fmt.Errorf("failed to get consumer: %w", HandleClientError(err))
	}
	current, found, err := readOne("consumer", readResult[kong.Consumer]{response.StatusCode(), response.Body, response.JSON200})
	if err != nil {
		return nil, false, err
	}
	e.current = current
	return current, found, nil
}

// withCurrentTags adds the tags of the found consumer to the desired ones. Besides the env tags
// of other environments, this keeps the tags of the legacy operator, as on Routes.
func (e *consumerEntity) withCurrentTags(desired kong.CreateConsumerJSONRequestBody) kong.CreateConsumerJSONRequestBody {
	if e.current == nil {
		return desired
	}
	tags := slices.Concat(valueOrZero(e.current.Tags), valueOrZero(desired.Tags))
	desired.Tags = normalizeSet(&tags)
	return desired
}

// Comparable compares the consumer as it will be written, with the kept tags.
func (e *consumerEntity) Comparable(desired, current kong.CreateConsumerJSONRequestBody) (kong.CreateConsumerJSONRequestBody, kong.CreateConsumerJSONRequestBody) {
	return e.withCurrentTags(desired), current
}

func (e *consumerEntity) Project(current *kong.Consumer) (kong.CreateConsumerJSONRequestBody, error) {
	return kong.CreateConsumerJSONRequestBody{
		CustomId: valueOrZero(current.CustomId),
		Username: valueOrZero(current.Username),
		Tags:     normalizeSet(current.Tags),
	}, nil
}

func (e *consumerEntity) Write(ctx context.Context, desired *kong.CreateConsumerJSONRequestBody) (*kong.Consumer, error) {
	merged := e.withCurrentTags(*desired)
	return e.put(ctx, &merged)
}

// put writes the consumer exactly as given.
func (e *consumerEntity) put(ctx context.Context, desired *kong.CreateConsumerJSONRequestBody) (*kong.Consumer, error) {
	response, err := e.client.UpsertConsumerWithResponse(ctx, e.name, *desired)
	if err != nil {
		return nil, fmt.Errorf("failed to write consumer: %w", HandleClientError(err))
	}
	// The API spec declares a wrong type for this response body, so it is decoded here.
	var written *kong.Consumer
	if response.StatusCode() == http.StatusOK {
		if err := json.Unmarshal(response.Body, &written); err != nil {
			return nil, fmt.Errorf("failed to unmarshal consumer response: %w", err)
		}
	}
	return writeOne("consumer", readResult[kong.Consumer]{response.StatusCode(), response.Body, written}, http.StatusOK)
}

// --- upstream --------------------------------------------------------------
