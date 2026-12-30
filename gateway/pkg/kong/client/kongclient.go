// Copyright 2025 Deutsche Telekom IT GmbH
//
// SPDX-License-Identifier: Apache-2.0

// Package client turns the controller's desired Kong state into Admin API
// calls, writing only when the desired state differs from what Kong holds.
//
// One file per Kong entity holds its public operations next to the private
// entity type that drives them; reconcile.go, response.go and normalize.go hold
// the machinery those entities share.
package client

import (
	"context"
	"fmt"
	"strings"

	"github.com/telekom/controlplane/common/pkg/changeset"
	kong "github.com/telekom/controlplane/gateway/pkg/kong/api"
	"github.com/telekom/controlplane/gateway/pkg/kong/legacy"
	"github.com/telekom/controlplane/gateway/pkg/kong/naming"
)

type KongClient interface {
	CreateOrReplaceRoute(ctx context.Context, route CustomRoute, upstream Upstream) error
	DeleteRoute(ctx context.Context, route CustomRoute) error

	CreateOrReplaceConsumer(ctx context.Context, consumer CustomConsumer) (kongConsumer *kong.Consumer, err error)
	DeleteConsumer(ctx context.Context, consumer CustomConsumer) error

	CreateOrReplacePlugin(ctx context.Context, plugin CustomPlugin) (kongPlugin *kong.Plugin, err error)
	DeletePlugin(ctx context.Context, plugin CustomPlugin) error

	CleanupPlugins(ctx context.Context, route CustomRoute, consumer CustomConsumer, plugins []CustomPlugin) error

	CreateOrReplaceUpstream(ctx context.Context, route CustomRoute, upstream *kong.CreateUpstreamJSONRequestBody, target *kong.CreateTargetForUpstreamJSONRequestBody) error
	DeleteUpstream(ctx context.Context, route CustomRoute) error
}

type KongAdminApi interface {
	GetPluginWithResponse(ctx context.Context, pluginId string, reqEditors ...kong.RequestEditorFn) (*kong.GetPluginResponse, error)
	DeletePluginWithResponse(ctx context.Context, pluginId string, reqEditors ...kong.RequestEditorFn) (*kong.DeletePluginResponse, error)
	ListPluginWithResponse(ctx context.Context, params *kong.ListPluginParams, reqEditors ...kong.RequestEditorFn) (*kong.ListPluginResponse, error)
	UpsertPluginWithResponse(ctx context.Context, pluginId string, body kong.UpsertPluginJSONRequestBody, reqEditors ...kong.RequestEditorFn) (*kong.UpsertPluginResponse, error)
	UpsertPluginForRouteWithResponse(ctx context.Context, routeIdOrName, pluginId string, body kong.UpsertPluginForRouteJSONRequestBody, reqEditors ...kong.RequestEditorFn) (*kong.UpsertPluginForRouteResponse, error)
	UpsertPluginForConsumerWithResponse(ctx context.Context, consumerUsernameOrId, pluginId string, body kong.UpsertPluginForConsumerJSONRequestBody, reqEditors ...kong.RequestEditorFn) (*kong.UpsertPluginForConsumerResponse, error)

	UpsertUpstreamWithResponse(ctx context.Context, upstreamIdOrName string, body kong.UpsertUpstreamJSONRequestBody, reqEditors ...kong.RequestEditorFn) (*kong.UpsertUpstreamResponse, error)
	GetUpstreamWithResponse(ctx context.Context, upstreamIdOrName string, reqEditors ...kong.RequestEditorFn) (*kong.GetUpstreamResponse, error)
	ListUpstreamWithResponse(ctx context.Context, params *kong.ListUpstreamParams, reqEditors ...kong.RequestEditorFn) (*kong.ListUpstreamResponse, error)
	ListTargetsForUpstreamWithResponse(ctx context.Context, upstreamIdOrName string, params *kong.ListTargetsForUpstreamParams, reqEditors ...kong.RequestEditorFn) (*kong.ListTargetsForUpstreamResponse, error)
	CreateTargetForUpstreamWithResponse(ctx context.Context, upstreamIdOrName string, body kong.CreateTargetForUpstreamJSONRequestBody, reqEditors ...kong.RequestEditorFn) (*kong.CreateTargetForUpstreamResponse, error)
	DeleteUpstreamWithResponse(ctx context.Context, upstreamIdOrName string, reqEditors ...kong.RequestEditorFn) (*kong.DeleteUpstreamResponse, error)

	UpsertServiceWithResponse(ctx context.Context, serviceIdOrName string, body kong.UpsertServiceJSONRequestBody, reqEditors ...kong.RequestEditorFn) (*kong.UpsertServiceResponse, error)
	GetServiceWithResponse(ctx context.Context, serviceIdOrName string, reqEditors ...kong.RequestEditorFn) (*kong.GetServiceResponse, error)
	ListServiceWithResponse(ctx context.Context, params *kong.ListServiceParams, reqEditors ...kong.RequestEditorFn) (*kong.ListServiceResponse, error)
	ListRoutesForServiceWithResponse(ctx context.Context, serviceIdOrName string, params *kong.ListRoutesForServiceParams, reqEditors ...kong.RequestEditorFn) (*kong.ListRoutesForServiceResponse, error)

	UpsertRouteWithResponse(ctx context.Context, routeIdOrName string, body kong.UpsertRouteJSONRequestBody, reqEditors ...kong.RequestEditorFn) (*kong.UpsertRouteResponse, error)
	GetRouteWithResponse(ctx context.Context, routeIdOrName string, reqEditors ...kong.RequestEditorFn) (*kong.GetRouteResponse, error)
	ListRouteWithResponse(ctx context.Context, params *kong.ListRouteParams, reqEditors ...kong.RequestEditorFn) (*kong.ListRouteResponse, error)
	ListPluginsForRouteWithResponse(ctx context.Context, routeIdOrName string, params *kong.ListPluginsForRouteParams, reqEditors ...kong.RequestEditorFn) (*kong.ListPluginsForRouteResponse, error)
	DeleteRouteWithResponse(ctx context.Context, routeIdOrName string, reqEditors ...kong.RequestEditorFn) (*kong.DeleteRouteResponse, error)
	DeleteServiceWithResponse(ctx context.Context, serviceIdOrName string, reqEditors ...kong.RequestEditorFn) (*kong.DeleteServiceResponse, error)

	UpsertConsumerWithResponse(ctx context.Context, consumerUsernameOrId string, body kong.UpsertConsumerJSONRequestBody, reqEditors ...kong.RequestEditorFn) (*kong.UpsertConsumerResponse, error)
	GetConsumerWithResponse(ctx context.Context, consumerUsernameOrId string, reqEditors ...kong.RequestEditorFn) (*kong.GetConsumerResponse, error)

	DeleteConsumerWithResponse(ctx context.Context, consumerUsernameOrId string, reqEditors ...kong.RequestEditorFn) (*kong.DeleteConsumerResponse, error)
	AddConsumerToGroupWithResponse(ctx context.Context, consumerNameOrId string, body kong.AddConsumerToGroupJSONRequestBody, reqEditors ...kong.RequestEditorFn) (*kong.AddConsumerToGroupResponse, error)
	ViewGroupConsumerWithResponse(ctx context.Context, consumerNameOrId string, reqEditors ...kong.RequestEditorFn) (*kong.ViewGroupConsumerResponse, error)
}

var _ KongClient = &kongClient{}

type kongClient struct {
	client KongAdminApi
	names  naming.NameScheme
	// gate plans every write and delete and decides on them (see changeset.Run). Without a
	// gate, writes go to Kong directly.
	gate *changeset.Gate
	// server identifies the Kong instance in the consumer locks.
	server string
}

// Option configures a KongClient.
type Option func(*kongClient)

// WithMigrator sets the Migrator that yields the legacy names of realm routes.
func WithMigrator(migrator legacy.Migrator) Option {
	return func(c *kongClient) {
		c.names = naming.NewNameScheme(migrator)
	}
}

// WithGate sets the gate of the change pipeline: every write and delete is checked by it.
func WithGate(gate *changeset.Gate) Option {
	return func(c *kongClient) {
		c.gate = gate
	}
}

// WithServer sets the admin API URL of the Kong instance. Writes to a consumer are serialized
// per URL, so all Gateways on one Kong must use the same one.
func WithServer(url string) Option {
	return func(c *kongClient) {
		c.server = strings.TrimRight(url, "/")
	}
}

var NewKongClient = func(client KongAdminApi, opts ...Option) KongClient {
	c := &kongClient{client: client, names: naming.NewNameScheme(nil)}
	for _, opt := range opts {
		opt(c)
	}
	return c
}

func BuildTag(key, value string) string {
	return fmt.Sprintf("%s--%s", key, value)
}

func encodeTags(tags []string) *string {
	if len(tags) == 0 {
		return nil
	}
	strTags := strings.Join(tags, ",")
	return &strTags
}

func toPtrOrNil[T any](v []T) *[]T {
	if len(v) == 0 {
		return nil
	}
	return &v
}

func ptrOf[T any](v T) *T {
	return &v
}
