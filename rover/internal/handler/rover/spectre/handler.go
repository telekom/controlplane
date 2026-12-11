// Copyright 2026 Deutsche Telekom IT GmbH
//
// SPDX-License-Identifier: Apache-2.0

package spectre

import (
	"context"
	stderrors "errors"
	"fmt"

	"github.com/pkg/errors"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	crclient "sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/controller/controllerutil"
	"sigs.k8s.io/controller-runtime/pkg/log"

	"github.com/telekom/controlplane/common/pkg/client"
	"github.com/telekom/controlplane/common/pkg/config"
	"github.com/telekom/controlplane/common/pkg/errors/ctrlerrors"
	"github.com/telekom/controlplane/common/pkg/types"
	"github.com/telekom/controlplane/common/pkg/util/labelutil"
	roverv1 "github.com/telekom/controlplane/rover/api/v1"
	spectrev1 "github.com/telekom/controlplane/spectre/api/v1"
)

// HandleListeners creates or updates SpectreApplication and Listener CRs
// for each entry in the Rover's spec.listeners list.
func HandleListeners(ctx context.Context, c client.JanitorClient, rover *roverv1.Rover) error {
	rover.Status.SpectreApplications = make([]types.ObjectRef, 0)
	rover.Status.SpectreListeners = make([]types.ObjectRef, 0)

	if len(rover.Spec.Listeners) == 0 {
		return nil
	}

	// Not Blocked: a Blocked error lets the caller clean up stale children, and
	// without the Application no Listener is recorded as desired yet.
	if rover.Status.Application == nil {
		return errors.New("rover status.application is not yet set")
	}

	app, err := ensureSpectreApplication(ctx, c, rover)
	if err != nil {
		return err
	}
	rover.Status.SpectreApplications = []types.ObjectRef{
		{Name: app.Name, Namespace: app.Namespace},
	}

	rover.Status.SpectreListeners = make([]types.ObjectRef, 0, len(rover.Spec.Listeners))
	// A blocked entry must not stop the others, so the first Blocked error is
	// returned only after every entry was processed.
	var blockedErr error
	// The Listener name is derived from consumer + provider + apiBasePath/eventType
	// as written and normalised, so two entries yielding the same name would
	// silently overwrite each other via CreateOrUpdate. Block instead of losing a
	// declared listener.
	seenNames := make(map[string]roverv1.RoverListener, len(rover.Spec.Listeners))
	// Entries that write the same consumer or provider in two ways (bare name and
	// full ID) get different Listener names but would capture the same traffic,
	// so their Listeners would fight over the same RouteListener in Spectre.
	seenResolved := make(map[resolvedListener]roverv1.RoverListener, len(rover.Spec.Listeners))
	for _, rl := range rover.Spec.Listeners {
		name := makeListenerName(rover.Name, rl)
		if first, exists := seenNames[name]; exists {
			if blockedErr == nil {
				blockedErr = ctrlerrors.BlockedErrorf("listener entries %s and %s map to the same Listener name %q: each listener may be declared only once",
					describeListener(&first), describeListener(&rl), name)
			}
			continue
		}
		seenNames[name] = rl

		var listener *spectrev1.Listener
		consumerRef, providerRef, err := resolveListenerApplications(ctx, c, rover, &rl)
		if err == nil {
			key := resolvedListener{consumer: consumerRef.K8s(), provider: providerRef.K8s(), target: listenerTarget(&rl)}
			if first, exists := seenResolved[key]; exists {
				err = ctrlerrors.BlockedErrorf("listener entries %s and %s resolve to the same consumer and provider applications on %q: each listener may be declared only once",
					describeListener(&first), describeListener(&rl), key.target)
			} else {
				seenResolved[key] = rl
				listener, err = ensureListener(ctx, c, rover, app, name, rl, consumerRef, providerRef)
			}
		}
		if err != nil {
			if be, ok := stderrors.AsType[ctrlerrors.BlockedError](err); !ok || !be.IsBlocked() {
				return err
			}
			if blockedErr == nil {
				blockedErr = err
			}
			if listener, err = keepExistingListener(ctx, c, rover.Namespace, name); err != nil {
				return err
			}
			if listener == nil {
				continue
			}
		}
		rover.Status.SpectreListeners = append(rover.Status.SpectreListeners, types.ObjectRef{
			Name:      listener.Name,
			Namespace: listener.Namespace,
		})
	}

	return blockedErr
}

// keepExistingListener keeps the Listener of a blocked entry unchanged, so that
// the janitor does not delete it and its capture keeps running until the entry
// resolves again. It returns nil if the Listener does not exist and never creates one.
//
// The Listener is found by the name derived from the entry's consumer, provider
// and apiBasePath/eventType. When the consumer or provider value changes to one
// that does not resolve (e.g. a typo, or a bare name to a mistyped full ID), the
// new name is not found, so nothing is kept and the janitor deletes the old
// Listener; its approval is lost.
func keepExistingListener(ctx context.Context, c client.JanitorClient, namespace, name string) (*spectrev1.Listener, error) {
	listener := &spectrev1.Listener{}
	if err := c.Get(ctx, crclient.ObjectKey{Name: name, Namespace: namespace}, listener); err != nil {
		if apierrors.IsNotFound(err) {
			return nil, nil
		}
		return nil, errors.Wrap(err, "failed to get Listener")
	}

	// A no-op CreateOrUpdate records the Listener as desired for the janitor.
	if _, err := c.CreateOrUpdate(ctx, listener, client.DoNothing()); err != nil {
		return nil, errors.Wrap(err, "failed to keep Listener")
	}
	return listener, nil
}

// ensureSpectreApplication creates or updates a single SpectreApplication CR owned by the Rover.
func ensureSpectreApplication(ctx context.Context, c client.JanitorClient, rover *roverv1.Rover) (*spectrev1.SpectreApplication, error) {
	logger := log.FromContext(ctx)
	logger.V(1).Info("Ensuring SpectreApplication", "rover", rover.Name)

	app := &spectrev1.SpectreApplication{
		ObjectMeta: metav1.ObjectMeta{
			Name:      makeSpectreAppName(rover.Name),
			Namespace: rover.Namespace,
		},
	}

	mutator := func() error {
		if err := controllerutil.SetControllerReference(rover, app, c.Scheme()); err != nil {
			return errors.Wrap(err, "failed to set controller reference on SpectreApplication")
		}

		app.Labels = map[string]string{
			config.BuildLabelKey("application"): labelutil.NormalizeLabelValue(rover.Name),
			config.BuildLabelKey("zone"):        labelutil.NormalizeLabelValue(rover.Spec.Zone),
		}

		deliveryType := spectrev1.DeliveryTypeServerSentEvent
		var callback string
		if rover.Spec.ListenerSubscription != nil {
			if rover.Spec.ListenerSubscription.DeliveryType != "" {
				deliveryType = spectrev1.DeliveryType(rover.Spec.ListenerSubscription.DeliveryType)
			}
			if rover.Spec.ListenerSubscription.DeliveryType == string(spectrev1.DeliveryTypeCallback) {
				callback = rover.Spec.ListenerSubscription.Callback
			}
		}

		app.Spec = spectrev1.SpectreApplicationSpec{
			Application: types.TypedObjectRef{
				TypeMeta: metav1.TypeMeta{
					Kind:       "Application",
					APIVersion: "application.cp.ei.telekom.de/v1",
				},
				ObjectRef: *rover.Status.Application,
			},
			DeliveryType: deliveryType,
			Callback:     callback,
		}

		return nil
	}

	_, err := c.CreateOrUpdate(ctx, app, mutator)
	if err != nil {
		return nil, errors.Wrap(err, "failed to create or update SpectreApplication")
	}

	return app, nil
}

// resolvedListener identifies what an entry captures once its consumer and
// provider are resolved to Applications.
type resolvedListener struct {
	consumer, provider crclient.ObjectKey
	target             string
}

// resolveListenerApplications resolves the consumer and provider Applications of an entry.
func resolveListenerApplications(ctx context.Context, c client.JanitorClient, rover *roverv1.Rover, rl *roverv1.RoverListener) (*types.TypedObjectRef, *types.TypedObjectRef, error) {
	// Resolve the consumer Application. If the consumer is the Rover's own
	// Application (by name or full ID), use the already-resolved status ref to
	// avoid a redundant lookup.
	ownKey := crclient.ObjectKey{Name: rover.Name, Namespace: rover.Namespace}
	consumerKey, isID := applicationKeyFromID(ctx, rl.Consumer)
	var consumerRef *types.TypedObjectRef
	if rl.Consumer == rover.Name || (isID && consumerKey == ownKey) {
		consumerRef = &types.TypedObjectRef{
			TypeMeta: metav1.TypeMeta{Kind: "Application", APIVersion: "application.cp.ei.telekom.de/v1"},
			ObjectRef: types.ObjectRef{
				Name:      rover.Status.Application.Name,
				Namespace: rover.Status.Application.Namespace,
				UID:       rover.Status.Application.UID,
			},
		}
	} else {
		consumerApp, err := resolveApplication(ctx, c, rl.Consumer)
		if err != nil {
			return nil, nil, errors.Wrapf(err, "resolving consumer application %q", rl.Consumer)
		}
		consumerRef = types.TypedObjectRefFromObject(consumerApp, c.Scheme())
	}

	// Provider always needs resolution — it belongs to another team.
	providerApp, err := resolveApplication(ctx, c, rl.Provider)
	if err != nil {
		return nil, nil, errors.Wrapf(err, "resolving provider application %q", rl.Provider)
	}
	return consumerRef, types.TypedObjectRefFromObject(providerApp, c.Scheme()), nil
}

// ensureListener creates or updates a single Listener CR owned by the Rover.
func ensureListener(ctx context.Context, c client.JanitorClient, rover *roverv1.Rover, app *spectrev1.SpectreApplication, name string, rl roverv1.RoverListener, consumerRef, providerRef *types.TypedObjectRef) (*spectrev1.Listener, error) {
	logger := log.FromContext(ctx)
	logger.V(1).Info("Ensuring Listener", "rover", rover.Name, "listener", name)

	listener := &spectrev1.Listener{
		ObjectMeta: metav1.ObjectMeta{
			Name:      name,
			Namespace: rover.Namespace,
		},
	}

	mutator := func() error {
		if err := controllerutil.SetControllerReference(rover, listener, c.Scheme()); err != nil {
			return errors.Wrap(err, "failed to set controller reference on Listener")
		}

		listener.Spec = spectrev1.ListenerSpec{
			Consumer: *consumerRef,
			Provider: *providerRef,
			Application: types.ObjectRef{
				Name:      app.Name,
				Namespace: app.Namespace,
			},
		}

		// Set ApiListener when ApiBasePath is provided
		if rl.ApiBasePath != "" {
			listener.Spec.ApiListener = &spectrev1.ApiListener{
				ApiBasePath:    rl.ApiBasePath,
				RequestFilter:  mapListenerFilter(rl.RequestFilter),
				ResponseFilter: mapListenerFilter(rl.ResponseFilter),
			}
		}

		// Set EventListener when EventType is provided
		if rl.EventType != "" {
			listener.Spec.EventListener = &spectrev1.EventListener{
				EventType: rl.EventType,
				Filter:    mapListenerFilter(rl.EventFilter),
			}
		}

		return nil
	}

	if _, err := c.CreateOrUpdate(ctx, listener, mutator); err != nil {
		return nil, errors.Wrap(err, "failed to create or update Listener")
	}

	return listener, nil
}

// mapListenerFilter converts a rover ListenerFilter to a spectre ListenerFilter.
func mapListenerFilter(f *roverv1.ListenerFilter) *spectrev1.ListenerFilter {
	if f == nil {
		return nil
	}
	return &spectrev1.ListenerFilter{
		Trigger: f.Trigger,
		Payload: f.Payload,
	}
}

// makeSpectreAppName generates a deterministic name for the SpectreApplication.
func makeSpectreAppName(roverName string) string {
	return labelutil.NormalizeNameValue(roverName + "--spectre-app")
}

// makeListenerName generates a deterministic name for a Listener based on content identity.
func makeListenerName(roverName string, rl roverv1.RoverListener) string {
	return labelutil.NormalizeNameValue(roverName + "--" + rl.Consumer + "--" + rl.Provider + "--" + listenerTarget(&rl))
}

// listenerTarget returns what the entry listens on: its apiBasePath, or its eventType if none is set.
func listenerTarget(rl *roverv1.RoverListener) string {
	if rl.ApiBasePath != "" {
		return rl.ApiBasePath
	}
	return rl.EventType
}

// describeListener names an entry by its values as written, for error messages.
func describeListener(rl *roverv1.RoverListener) string {
	return fmt.Sprintf("(consumer %q, provider %q, %q)", rl.Consumer, rl.Provider, listenerTarget(rl))
}
