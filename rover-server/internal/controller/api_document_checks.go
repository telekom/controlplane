// Copyright 2026 Deutsche Telekom IT GmbH
//
// SPDX-License-Identifier: Apache-2.0

package controller

import (
	"context"
	"fmt"

	"github.com/telekom/controlplane/common-server/pkg/problems"
	cconfig "github.com/telekom/controlplane/common/pkg/config"
	"github.com/telekom/controlplane/common/pkg/util/labelutil"
	"github.com/telekom/controlplane/rover-server/internal/mapper"
	s "github.com/telekom/controlplane/rover-server/pkg/store"
)

// requireFileManager fails early when the file manager is disabled, before any store is consulted.
func requireFileManager(resource string) error {
	if !cconfig.FeatureFileManager.IsEnabled() {
		return problems.BadRequest(fmt.Sprintf("%s requires the file manager, which is disabled in this environment", resource))
	}
	return nil
}

// ensureBasePathMatchesSpecification rejects a changelog or roadmap whose base path differs from the one of its
// ApiSpecification. The resource names are normalized, so base paths that differ only in case share a name and would
// silently link to the same specification, and the CR carries no base path a webhook could compare. A missing
// specification is not an error here: the store may lag behind a just-created specification, so the handler blocks
// the document until the specification exists and its base path matches.
func ensureBasePathMatchesSpecification(ctx context.Context, stores *s.Stores, id mapper.ResourceIdInfo, basePath string) error {
	// id comes from mapper.ParseResourceId, which sets Environment from the authenticated business context.
	ns := id.Environment + "--" + id.Namespace
	apiSpec, err := stores.APISpecificationStore.Get(ctx, ns, labelutil.NormalizeNameValue(basePath))
	if err != nil {
		if problems.IsNotFound(err) {
			return nil
		}
		return err
	}
	if apiSpec.Spec.BasePath != basePath {
		return problems.BadRequest(fmt.Sprintf("basePath %q does not match basePath %q of the ApiSpecification", basePath, apiSpec.Spec.BasePath))
	}
	return nil
}
