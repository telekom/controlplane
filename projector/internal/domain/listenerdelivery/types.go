// Copyright 2026 Deutsche Telekom IT GmbH
//
// SPDX-License-Identifier: Apache-2.0

package listenerdelivery

import "github.com/telekom/controlplane/projector/internal/domain/shared"

type Key struct {
	Namespace string
	Name      string
}

// Data holds the delivery settings of an observer application.
type Data struct {
	Meta                 shared.Metadata
	ApplicationNamespace string
	ApplicationName      string
	DeliveryType         string
	CallbackURL          string
	SseURL               string
	// KeepSseURL leaves the stored SSE URL untouched; set while Spectre is not ready.
	KeepSseURL bool
}
