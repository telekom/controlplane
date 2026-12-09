// Copyright 2026 Deutsche Telekom IT GmbH
//
// SPDX-License-Identifier: Apache-2.0

package kongutil

import (
	"context"

	"github.com/telekom/controlplane/common/pkg/condition"
	"github.com/telekom/controlplane/common/pkg/types"
	"github.com/telekom/controlplane/common/pkg/util/contextutil"
)

// SetMigrationBlocked reports a gated change without claiming it was applied.
func SetMigrationBlocked(ctx context.Context, obj types.Object, err error) {
	obj.SetCondition(condition.NewBlockedCondition(err.Error()))
	obj.SetCondition(condition.NewReadyCondition(condition.ReasonMigrationBlocked, err.Error()))
	if recorder, ok := contextutil.RecoderFromContext(ctx); ok {
		recorder.Event(obj, "Warning", "Blocked", err.Error())
	}
}
