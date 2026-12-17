// Copyright 2025 Deutsche Telekom IT GmbH
//
// SPDX-License-Identifier: Apache-2.0

package apichangelog

import (
	"context"

	"github.com/telekom/controlplane/common/pkg/condition"
	"github.com/telekom/controlplane/common/pkg/config"
	"github.com/telekom/controlplane/common/pkg/handler"
	roverv1 "github.com/telekom/controlplane/rover/api/v1"
	apispec "github.com/telekom/controlplane/rover/internal/handler/apispecification"
)

var _ handler.Handler[*roverv1.ApiChangelog] = (*ApiChangelogHandler)(nil)

type ApiChangelogHandler struct{}

func (h *ApiChangelogHandler) CreateOrUpdate(ctx context.Context, changelog *roverv1.ApiChangelog) error {
	if err := apispec.RequireApiSpecification(ctx, changelog.Spec.SpecificationRef, changelog.Namespace, changelog.Annotations[config.BuildLabelKey("basePath")]); err != nil {
		return err
	}
	changelog.SetCondition(condition.NewDoneProcessingCondition("ApiChangelog created"))
	changelog.SetCondition(condition.NewReadyCondition(condition.ReasonProvisioned, "ApiChangelog is ready"))
	return nil
}

func (h *ApiChangelogHandler) Delete(ctx context.Context, changelog *roverv1.ApiChangelog) error {
	return nil
}
