// Copyright 2026 Deutsche Telekom IT GmbH
//
// SPDX-License-Identifier: Apache-2.0

package listenerdelivery

import (
	"github.com/telekom/controlplane/projector/internal/module"
	"github.com/telekom/controlplane/projector/internal/runtime"
	spectrev1 "github.com/telekom/controlplane/spectre/api/v1"
)

// Module projects the delivery settings of a SpectreApplication onto its observer
// Application. A missing Application is reported as a missing dependency and retried.
var Module = &module.TypedModule[*spectrev1.SpectreApplication, *Data, Key]{
	ModuleName: "listenerdelivery",
	NewObj:     func() *spectrev1.SpectreApplication { return &spectrev1.SpectreApplication{} },
	Translator: &Translator{},
	RepoFactory: func(deps module.ModuleDeps) runtime.Repository[Key, *Data] {
		return NewRepository(deps.EntClient, deps.IDResolver)
	},
}
