// Copyright 2026 Deutsche Telekom IT GmbH
//
// SPDX-License-Identifier: Apache-2.0

package listenerdelivery

import (
	"context"
	"strings"

	"github.com/telekom/controlplane/projector/internal/domain/shared"
	"github.com/telekom/controlplane/projector/internal/runtime"
	spectrev1 "github.com/telekom/controlplane/spectre/api/v1"
	"k8s.io/apimachinery/pkg/types"
)

const (
	deliveryCallback        = "callback"
	deliveryServerSentEvent = "server_sent_event"
)

type Translator struct{}

var _ runtime.Translator[*spectrev1.SpectreApplication, *Data, Key] = (*Translator)(nil)

func (t *Translator) ShouldSkip(obj *spectrev1.SpectreApplication) (bool, string) {
	ref := obj.Spec.Application.ObjectRef
	if ref.Name == "" || ref.Namespace == "" {
		return true, "application reference is incomplete"
	}
	if ref.Namespace != obj.Namespace {
		env := shared.EnvironmentFromLabels(obj.Labels)
		if env == "" || !strings.HasPrefix(ref.Namespace, env+"--") {
			return true, "application reference is outside the spectre application's environment"
		}
	}
	switch obj.Spec.DeliveryType {
	case "", deliveryCallback, deliveryServerSentEvent:
		return false, ""
	default:
		return true, "unknown delivery type"
	}
}

func (t *Translator) Translate(_ context.Context, obj *spectrev1.SpectreApplication) (*Data, error) {
	ref := obj.Spec.Application.ObjectRef
	data := &Data{
		Meta:                 shared.NewMetadata(obj.Namespace, obj.Name, obj.Labels),
		ApplicationNamespace: ref.Namespace,
		ApplicationName:      ref.Name,
	}
	// The CRD defaults deliveryType to server_sent_event.
	if obj.Spec.DeliveryType == deliveryCallback {
		data.DeliveryType = "CALLBACK"
		data.CallbackURL = obj.Spec.Callback
		return data, nil
	}
	data.DeliveryType = "SERVER_SENT_EVENT"
	data.SseURL = obj.Status.SseUrl
	return data, nil
}

func (t *Translator) KeyFromObject(obj *spectrev1.SpectreApplication) Key {
	return Key{Namespace: obj.Namespace, Name: obj.Name}
}

func (t *Translator) KeyFromDelete(req types.NamespacedName, _ *spectrev1.SpectreApplication) (Key, error) {
	return Key{Namespace: req.Namespace, Name: req.Name}, nil
}
