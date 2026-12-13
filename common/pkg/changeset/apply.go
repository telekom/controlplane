// Copyright 2026 Deutsche Telekom IT GmbH
//
// SPDX-License-Identifier: Apache-2.0

package changeset

import (
	"context"
	"maps"
	"reflect"
	"slices"
	"sync"

	"github.com/go-logr/logr"

	"github.com/telekom/controlplane/common/pkg/errors/ctrlerrors"
)

type approvedKey struct{}

// approved holds the planned changes of a reconcile that may still be written, and the
// changes written so far.
type approved struct {
	mu      sync.Mutex
	pending []Change
	written *Plan
}

// withApproved returns a ctx in which only the changes of plan are written, and the plan
// that records the changes as they are written.
func withApproved(ctx context.Context, plan *Plan) (context.Context, *Plan) {
	a := &approved{pending: plan.Changes(), written: NewPlan()}
	return context.WithValue(ctx, approvedKey{}, a), a.written
}

func approvedFrom(ctx context.Context) *approved {
	if a, ok := ctx.Value(approvedKey{}).(*approved); ok {
		return a
	}
	return nil
}

// admit lets change be written if it is one of the pending planned changes, and records it.
// Otherwise the backend changed since the plan, and a RetryableError makes the next
// reconcile plan again.
func (a *approved) admit(ctx context.Context, change *Change) (bool, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	for i := range a.pending {
		if matchesPlanned(&a.pending[i], change) {
			a.pending = slices.Delete(a.pending, i, i+1)
			a.written.add(change)
			return true, nil
		}
	}
	logr.FromContextOrDiscard(ctx).Info("Backend write differs from the planned changes", "change", render(change))
	return false, ctrlerrors.RetryableErrorf("%s of %s %q differs from the planned changes, the backend changed since planning",
		change.Operation, change.Kind, change.Name)
}

// discard removes the change of ref from the written changes, because its write failed.
func discard(ctx context.Context, ref Ref) {
	a := approvedFrom(ctx)
	if a == nil {
		return
	}
	w := a.written
	w.mu.Lock()
	defer w.mu.Unlock()
	for i := len(w.changes) - 1; i >= 0; i-- {
		c := &w.changes[i]
		if c.Kind == ref.Kind && c.Name == ref.Name && c.ID == ref.ID && maps.Equal(c.Parents, ref.Parents) {
			w.changes = slices.Delete(w.changes, i, i+1)
			return
		}
	}
}

// matchesPlanned reports whether written is covered by planned: the same entity and
// operation, and every written diff planned with the same desired value. Current values may
// differ, because an earlier change of the bundle, such as a forced secret rotation, can
// change them; a deletion must still find the planned entity. A placeholder ID of the plan
// matches the ID the entity got when it was created.
func matchesPlanned(planned, written *Change) bool {
	if planned.Kind != written.Kind || planned.Name != written.Name || planned.Operation != written.Operation ||
		!sameValue(planned.ID, written.ID) || len(planned.Parents) != len(written.Parents) {
		return false
	}
	for kind, parent := range planned.Parents {
		if !sameValue(parent, written.Parents[kind]) {
			return false
		}
	}
	for _, diff := range written.Diffs {
		if !slices.ContainsFunc(planned.Diffs, func(p Diff) bool {
			return p.Path == diff.Path && sameValue(p.Desired, diff.Desired) &&
				(written.Operation != OperationDelete || sameValue(p.Current, diff.Current))
		}) {
			return false
		}
	}
	return true
}

// sameValue compares canonical values, where a placeholder ID in planned matches any string.
func sameValue(planned, written any) bool {
	switch p := planned.(type) {
	case string:
		w, ok := written.(string)
		return ok && (p == w || IsPlanned(p))
	case map[string]any:
		w, ok := written.(map[string]any)
		if !ok || len(p) != len(w) {
			return false
		}
		for k, v := range p {
			if wv, found := w[k]; !found || !sameValue(v, wv) {
				return false
			}
		}
		return true
	case []any:
		w, ok := written.([]any)
		if !ok || len(p) != len(w) {
			return false
		}
		for i := range p {
			if !sameValue(p[i], w[i]) {
				return false
			}
		}
		return true
	default:
		return reflect.DeepEqual(planned, written)
	}
}
