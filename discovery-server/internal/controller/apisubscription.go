// Copyright 2025 Deutsche Telekom IT GmbH
//
// SPDX-License-Identifier: Apache-2.0

//nolint:dupl // parallel structure with eventsubscription.go; controllers use different API types and stores
package controller

import (
	"context"
	"fmt"

	apiv1 "github.com/telekom/controlplane/api/api/v1"
	"github.com/telekom/controlplane/common-server/pkg/problems"
	"github.com/telekom/controlplane/common-server/pkg/server/middleware/security"
	"github.com/telekom/controlplane/common-server/pkg/store"
	"github.com/telekom/controlplane/common/pkg/util/labelutil"
	"github.com/telekom/controlplane/discovery-server/internal/api"
	"github.com/telekom/controlplane/discovery-server/internal/mapper"
	subscriptionmapper "github.com/telekom/controlplane/discovery-server/internal/mapper/apisubscription"
	statusmapper "github.com/telekom/controlplane/discovery-server/internal/mapper/status"
	"github.com/telekom/controlplane/discovery-server/internal/pagination"
	"github.com/telekom/controlplane/discovery-server/internal/server"
	sstore "github.com/telekom/controlplane/discovery-server/pkg/store"
)

// Compile-time interface check.
var _ server.ApiSubscriptionController = (*apiSubscriptionController)(nil)

type apiSubscriptionController struct {
	stores *sstore.Stores
}

// NewApiSubscriptionController creates a new controller for ApiSubscription read operations.
func NewApiSubscriptionController(stores *sstore.Stores) server.ApiSubscriptionController {
	return &apiSubscriptionController{stores: stores}
}

func (c *apiSubscriptionController) Get(ctx context.Context, applicationId, apiSubscriptionName string) (api.ApiSubscriptionResponse, error) {
	appInfo, err := mapper.ParseApplicationId(ctx, applicationId)
	if err != nil {
		return api.ApiSubscriptionResponse{}, err
	}

	sub, err := findApiSubscription(ctx, c.stores.APISubscriptionSecretStore, appInfo.Namespace, appInfo.AppName, apiSubscriptionName)
	if err != nil {
		return api.ApiSubscriptionResponse{}, err
	}

	return subscriptionmapper.MapResponse(ctx, sub, c.stores), nil
}

func (c *apiSubscriptionController) GetAll(ctx context.Context, applicationId string, params api.GetAllApiSubscriptionsParams) (*api.ApiSubscriptionListResponse, error) {
	appInfo, err := mapper.ParseApplicationId(ctx, applicationId)
	if err != nil {
		return nil, err
	}

	listOpts := store.NewListOpts()
	store.EnforcePrefix(security.PrefixFromContext(ctx), &listOpts)
	listOpts.Prefix = appInfo.Namespace + "/"
	listOpts.Filters = append(listOpts.Filters, store.Filter{
		Path:  mapper.ApplicationLabelPath,
		Op:    store.OpEqual,
		Value: appInfo.AppName,
	})

	items, err := pagination.FetchAll(ctx, c.stores.APISubscriptionSecretStore, listOpts)
	if err != nil {
		return nil, err
	}

	mapped := make([]api.ApiSubscriptionResponse, len(items))
	for i, item := range items {
		mapped[i] = subscriptionmapper.MapResponse(ctx, item, c.stores)
	}

	basePath := fmt.Sprintf("/applications/%s/apisubscriptions", applicationId)
	result := pagination.Paginate(mapped, params.Offset, params.Limit, basePath)

	return &api.ApiSubscriptionListResponse{
		Items:           result.Items,
		Paging:          result.Paging,
		UnderscoreLinks: result.Links,
	}, nil
}

func (c *apiSubscriptionController) GetStatus(ctx context.Context, applicationId, apiSubscriptionName string) (api.ResourceStatusResponse, error) {
	appInfo, err := mapper.ParseApplicationId(ctx, applicationId)
	if err != nil {
		return api.ResourceStatusResponse{}, err
	}

	sub, err := findApiSubscription(ctx, c.stores.APISubscriptionStore, appInfo.Namespace, appInfo.AppName, apiSubscriptionName)
	if err != nil {
		return api.ResourceStatusResponse{}, err
	}

	return statusmapper.MapResponse(sub), nil
}

// findApiSubscription returns the application's ApiSubscription with the given name.
// Its Kubernetes name is usually <appName>--<name>. With an organization it is
// <organization>--<appName>--<name>, which is only found by listing.
func findApiSubscription(ctx context.Context, objStore store.ObjectStore[*apiv1.ApiSubscription],
	namespace, appName, name string,
) (*apiv1.ApiSubscription, error) {
	sub, err := objStore.Get(ctx, namespace, appName+"--"+name)
	if err == nil {
		err = mapper.VerifyApplicationLabel(sub, appName)
	}
	if err == nil {
		return sub, nil
	}
	if !problems.IsNotFound(err) {
		return nil, err
	}

	listOpts := store.NewListOpts()
	store.EnforcePrefix(security.PrefixFromContext(ctx), &listOpts)
	listOpts.Prefix = namespace + "/"
	listOpts.Filters = append(listOpts.Filters, store.Filter{
		Path:  mapper.ApplicationLabelPath,
		Op:    store.OpEqual,
		Value: labelutil.NormalizeLabelValue(appName),
	})

	items, listErr := pagination.FetchAll(ctx, objStore, listOpts)
	if listErr != nil {
		return nil, fmt.Errorf("listing api subscriptions: %w", listErr)
	}
	for _, item := range items {
		if mapper.MakeApiName(item, item.Spec.ApiBasePath) == name && mapper.VerifyApplicationLabel(item, appName) == nil {
			return item, nil
		}
	}
	return nil, err
}
