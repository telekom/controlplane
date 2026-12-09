// Copyright 2025 Deutsche Telekom IT GmbH
//
// SPDX-License-Identifier: Apache-2.0

package controller

import (
	"context"
	"errors"
	"reflect"
	"strings"

	apiequality "k8s.io/apimachinery/pkg/api/equality"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/client-go/tools/record"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/controller/controllerutil"
	"sigs.k8s.io/controller-runtime/pkg/log"
	"sigs.k8s.io/controller-runtime/pkg/reconcile"

	cc "github.com/telekom/controlplane/common/pkg/client"
	"github.com/telekom/controlplane/common/pkg/condition"
	"github.com/telekom/controlplane/common/pkg/config"
	"github.com/telekom/controlplane/common/pkg/errors/ctrlerrors"
	"github.com/telekom/controlplane/common/pkg/handler"
	common_types "github.com/telekom/controlplane/common/pkg/types"
	"github.com/telekom/controlplane/common/pkg/util/contextutil"
)

type Controller[T common_types.Object] interface {
	Reconcile(context.Context, reconcile.Request, T) (reconcile.Result, error)
}

var _ Controller[common_types.Object] = &ControllerImpl[common_types.Object]{}

func NewController[T common_types.Object](h handler.Handler[T], c client.Client, recorder record.EventRecorder) Controller[T] {
	c = client.WithFieldOwner(c, fieldOwnerFor[T]())
	return &ControllerImpl[T]{
		Client: c,
		Scheme: c.Scheme(),

		Recorder: recorder,
		Handler:  h,
	}
}

func fieldOwnerFor[T common_types.Object]() string {
	t := reflect.TypeFor[T]()
	if t.Kind() == reflect.Pointer {
		t = t.Elem()
	}
	return strings.ToLower(t.Name()) + "-controller"
}

type ControllerImpl[T common_types.Object] struct {
	Client client.Client
	Scheme *runtime.Scheme

	Handler  handler.Handler[T]
	Recorder record.EventRecorder
}

func (c *ControllerImpl[T]) Reconcile(ctx context.Context, req reconcile.Request, object T) (reconcile.Result, error) {
	logger := log.FromContext(ctx)

	err := Fetch(ctx, c.Client, req.NamespacedName, object)
	if err != nil {
		if apierrors.IsNotFound(err) {
			logger.V(1).Info("Fetched object but it was not found")
			return reconcile.Result{}, nil
		}
		return HandleError(ctx, err, object, c.Recorder)
	}
	original := object.DeepCopyObject()

	if changed, setupErr := FirstSetup(ctx, c.Client, object); setupErr != nil {
		return HandleError(ctx, setupErr, object, c.Recorder)
	} else if changed {
		// FirstSetup may only change metadata/status (e.g., add a finalizer), which might not trigger a follow-up reconcile when using a GenerationChangedPredicate; explicitly requeue to continue reconciliation.
		return reconcile.Result{Requeue: true}, nil
	}

	logger.V(1).Info("Fetched object")

	env, ok := GetEnvironment(object)
	if !ok {
		// Deletion cleanup needs the environment, so a deleted object that still
		// has the finalizer stays Blocked until the label is re-added.
		message := "Environment label is missing"
		if IsBeingDeleted(object) {
			message = "Environment label is missing; re-add it to finish deletion"
		}
		logger.V(0).Info("Environment label is missing", "beingDeleted", IsBeingDeleted(object))
		c.Event(ctx, object, "Warning", "Processing", message)
		if object.SetCondition(condition.NewBlockedCondition(message)) {
			StampObservedGeneration(object)
			if updateErr := c.Client.Status().Update(ctx, object); updateErr != nil {
				return HandleError(ctx, updateErr, object, c.Recorder)
			}
		}
		return reconcile.Result{}, nil
	}

	ctx = contextutil.WithEnv(ctx, env)
	ctx = cc.WithClient(ctx, cc.NewJanitorClient(cc.NewScopedClient(c.Client, env)))
	ctx = contextutil.WithRecorder(ctx, c.Recorder)

	hint := &contextutil.ReconcileHint{}
	ctx = contextutil.WithReconcileHint(ctx, hint)

	// Handle the deletion
	if IsBeingDeleted(object) {
		return c.handleDeletion(ctx, object)
	}

	c.Event(ctx, object, "Normal", "Processing", "Processing resource")

	logger.V(1).Info("Creating or updating")
	err = c.Handler.CreateOrUpdate(ctx, object)
	if err != nil {
		EnsureNotReadyOnError(ctx, c.Client, object, err)
		result, retryErr := HandleError(ctx, err, object, c.Recorder)
		if statusErr := c.updateStatusIfChanged(ctx, original, object); statusErr != nil {
			result, statusErr = HandleError(ctx, statusErr, object, c.Recorder)
			retryErr = errors.Join(retryErr, statusErr)
		}
		return result, retryErr
	}

	// Success

	logger.V(1).Info("Created or updated", "resource", object)
	// Enforce that at least the ready condition is set in the handler. If not, log a warning.
	if meta.IsStatusConditionPresentAndEqual(object.GetConditions(), condition.ConditionTypeReady, metav1.ConditionUnknown) {
		c.Event(ctx, object, "Warning", "UnknownReady", "Resource has an unknown ready status")
	}

	if err = c.updateStatusIfChanged(ctx, original, object); err != nil {
		return HandleError(ctx, err, object, c.Recorder)
	}

	requeueAfter := config.RequeueWithJitter()
	if hint.RequeueAfter != nil && *hint.RequeueAfter < requeueAfter {
		requeueAfter = *hint.RequeueAfter
	}

	return reconcile.Result{
		RequeueAfter: requeueAfter,
	}, nil
}

// updateStatusIfChanged persists the status only when it differs from the state
// fetched at the start of the reconciliation; a converged resource would
// otherwise pay a status write on every requeue for a no-op update.
//
// ObservedGeneration is stamped before the comparison so a spec change is
// persisted even when the conditions are unchanged.
func (c *ControllerImpl[T]) updateStatusIfChanged(ctx context.Context, original runtime.Object, object T) error {
	StampObservedGeneration(object)

	before, ok := statusValue(original)
	after, hasStatus := statusValue(object)
	if ok && hasStatus && apiequality.Semantic.DeepEqual(before, after) {
		recordStatusUpdate(statusUpdateResultSkipped, object, c.Scheme)
		return nil
	}

	if err := c.Client.Status().Update(ctx, object); err != nil {
		recordStatusUpdate(statusUpdateResultError, object, c.Scheme)
		return err
	}

	recordStatusUpdate(statusUpdateResultUpdated, object, c.Scheme)
	return nil
}

// statusValue returns the object's Status field. Objects without a Status field
// report false, so the caller falls back to writing rather than comparing.
func statusValue(object any) (any, bool) {
	field := reflect.ValueOf(object).Elem().FieldByName("Status")
	if !field.IsValid() {
		return nil, false
	}
	return field.Interface(), true
}

func (c *ControllerImpl[T]) handleDeletion(ctx context.Context, object T) (reconcile.Result, error) {
	logger := log.FromContext(ctx)
	c.Event(ctx, object, "Normal", "Processing", "Processing resource deletion")

	if !controllerutil.ContainsFinalizer(object, config.FinalizerName) {
		return reconcile.Result{}, nil
	}

	logger.V(0).Info("Deleting")
	err := c.Handler.Delete(ctx, object)
	if err != nil {
		EnsureNotReadyOnError(ctx, c.Client, object, err)
		result, retryErr := HandleError(ctx, err, object, c.Recorder)
		StampObservedGeneration(object)
		if statusErr := c.Client.Status().Update(ctx, object); statusErr != nil {
			result, statusErr = HandleError(ctx, statusErr, object, c.Recorder)
			retryErr = errors.Join(retryErr, statusErr)
		}
		return result, retryErr
	}

	if controllerutil.RemoveFinalizer(object, config.FinalizerName) {
		if updateErr := c.Client.Update(ctx, object); updateErr != nil {
			return HandleError(ctx, updateErr, object, c.Recorder)
		}
	}

	logger.V(1).Info("Deleted", "resource", object)
	return reconcile.Result{}, nil
}

func (c *ControllerImpl[T]) Event(ctx context.Context, object common_types.Object, eventType, reason, message string) {
	if c.Recorder != nil {
		c.Recorder.Event(object, eventType, reason, message)
	}
}

func Fetch(ctx context.Context, c client.Client, namespacedName types.NamespacedName, object client.Object) error {
	logger := log.FromContext(ctx)
	logger.V(1).Info("Fetching object")

	if err := c.Get(ctx, namespacedName, object); err != nil {
		return err
	}
	return nil
}

func IsBeingDeleted(object metav1.Object) bool {
	return !object.GetDeletionTimestamp().IsZero()
}

func GetEnvironment(object metav1.Object) (string, bool) {
	labels := object.GetLabels()
	if labels == nil {
		return "", false
	}
	e, ok := labels[config.EnvironmentLabelKey]
	return e, ok
}

// FirstSetup adds the finalizer and initializes the conditions. The finalizer is
// only added to objects with an environment label, because deletion cleanup
// needs the environment. Without the finalizer, such objects can be deleted
// right away.
func FirstSetup(ctx context.Context, c client.Client, object common_types.Object) (bool, error) {
	_, hasEnvironment := GetEnvironment(object)
	if hasEnvironment && !controllerutil.ContainsFinalizer(object, config.FinalizerName) {
		controllerutil.AddFinalizer(object, config.FinalizerName)
		if err := c.Update(ctx, object); err != nil {
			return false, err
		}
		return true, nil
	}

	// According to the best-practice:
	// "Controllers should apply their conditions to a resource the first time they visit the resource, even if the status is Unknown"
	// see https://github.com/kubernetes/community/blob/master/contributors/devel/sig-architecture/api-conventions.md#spec-and-status
	if len(object.GetConditions()) == 0 {
		object.SetCondition(condition.SetToUnknown(condition.ReadyCondition))
	}

	return false, nil
}

func HandleError(ctx context.Context, err error, obj common_types.Object, recorder record.EventRecorder) (reconcile.Result, error) {
	if apierrors.IsConflict(err) {
		if recorder != nil {
			recorder.Event(obj, "Warning", "Conflict", err.Error())
		}
		return reconcile.Result{}, err
	}

	conditionsUpdated, result, retryErr := ctrlerrors.HandleError(ctx, obj, err, recorder)
	if conditionsUpdated {
		logger := log.FromContext(ctx).WithName("controller.error-handler")
		logger.V(1).Info("Object conditions updated after error handling", "error", err)
	}
	return result, retryErr
}

// EnsureNotReadyOnError sets the Ready condition to false on the object if the error is not nil.
//
// A blocked error sets the reason Blocked, matching the Processing condition set by HandleError,
// and always carries the current message. Any other error sets the reason Error; if Ready is
// already False with reason Error, its message is kept, so errors whose text changes on every
// attempt do not cause a status write each time. Either kind replaces a Ready=False with reason
// Error or Blocked. A Ready=False with any other reason was set by the handler and is kept.
// TODO(migration-mode-cleanup): temporary, remove after the migration has been completed.
// An error of a plan that Migration Mode blocked sets Ready=True with the reason MigrationBlocked:
// the backend still holds the last applied state, so the resource still works.
// Conflict errors are ignored, as in HandleError.
//
// The return value reports whether the condition changed; it is best-effort and callers
// persist the status regardless.
func EnsureNotReadyOnError(_ context.Context, _ client.Client, obj common_types.Object, err error) bool {
	if err == nil || apierrors.IsConflict(err) {
		return false
	}
	if errors.Is(err, ctrlerrors.ErrMigrationApprovalRequired) {
		return obj.SetCondition(condition.NewReadyCondition(condition.ReasonMigrationBlocked, err.Error()))
	}
	ready := meta.FindStatusCondition(obj.GetConditions(), condition.ConditionTypeReady)
	notReady := ready != nil && ready.Status == metav1.ConditionFalse
	if notReady && ready.Reason != condition.ReasonError && ready.Reason != condition.ReasonBlocked {
		return false
	}

	var be ctrlerrors.BlockedError
	if errors.As(err, &be) && be.IsBlocked() {
		// TODO(migration-mode-cleanup): temporary, remove after the migration has been completed.
		if mbe, ok := errors.AsType[migrationBlockedError](err); ok && mbe.IsMigrationBlocked() {
			return obj.SetCondition(condition.NewReadyCondition(condition.ReasonMigrationBlocked, err.Error()))
		}
		return obj.SetCondition(condition.NewNotReadyCondition(condition.ReasonBlocked, err.Error()))
	}
	if notReady && ready.Reason == condition.ReasonError {
		return false
	}
	return obj.SetCondition(condition.NewNotReadyCondition(condition.ReasonError, err.Error()))
}

// TODO(migration-mode-cleanup): temporary, remove after the migration has been completed.
// migrationBlockedError is implemented by changeset.MigrationBlockedError.
type migrationBlockedError interface {
	error
	IsMigrationBlocked() bool
}

// StampObservedGeneration sets ObservedGeneration on all conditions to match
// the object's current metadata.generation, per Kubernetes API conventions.
// This must be called immediately before Status().Update() to ensure consumers
// can detect stale conditions (where the spec changed but the controller has
// not yet reconciled).
func StampObservedGeneration(obj common_types.Object) {
	conditions := obj.GetConditions()
	gen := obj.GetGeneration()
	for i := range conditions {
		conditions[i].ObservedGeneration = gen
	}
}
