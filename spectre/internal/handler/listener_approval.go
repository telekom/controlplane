// SPDX-FileCopyrightText: 2025 Deutsche Telekom IT GmbH
//
// SPDX-License-Identifier: Apache-2.0

package handler

import (
	"context"
	stderrors "errors"
	"fmt"
	"strings"
	"time"

	"github.com/pkg/errors"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/log"

	applicationv1 "github.com/telekom/controlplane/application/api/v1"
	approvalapi "github.com/telekom/controlplane/approval/api/v1"
	"github.com/telekom/controlplane/approval/api/v1/builder"
	cclient "github.com/telekom/controlplane/common/pkg/client"
	"github.com/telekom/controlplane/common/pkg/condition"
	ctypes "github.com/telekom/controlplane/common/pkg/types"
	"github.com/telekom/controlplane/common/pkg/util/contextutil"
	spectrev1 "github.com/telekom/controlplane/spectre/api/v1"
)

// approvalOutcome is a fail-closed aggregate status for dual-gate approval.
// The zero value (outcomeUnknown) never permits provisioning.
type approvalOutcome int

const (
	outcomeUnknown       approvalOutcome = iota // zero value: never permits provisioning
	outcomeGranted                              // both gates grant the exact current intent
	outcomePending                              // no errors/denials, but at least one gate not yet granted
	outcomeRequestDenied                        // a required ApprovalRequest was rejected
	outcomeDenied                               // an Approval was rejected/suspended/denied by expiry
	outcomeError                                // gate read/identity/hash/build failure or unknown outcome
)

// String returns a human-readable label for the outcome.
func (o approvalOutcome) String() string {
	switch o {
	case outcomeUnknown:
		return "Unknown"
	case outcomeGranted:
		return "Granted"
	case outcomePending:
		return "Pending"
	case outcomeRequestDenied:
		return "RequestDenied"
	case outcomeDenied:
		return "Denied"
	case outcomeError:
		return "Error"
	default:
		return fmt.Sprintf("approvalOutcome(%d)", int(o))
	}
}

// gateResult carries the outcome of a single approval gate.
type gateResult struct {
	outcome         approvalOutcome
	approval        *ctypes.ObjectRef
	approvalRequest *ctypes.ObjectRef
	err             error
	// grantedRequest is the ApprovalRequest of a pending gate when it is already
	// granted (always the case for Auto) while its Approval is not issued yet.
	grantedRequest *approvalapi.ApprovalRequest
	// awaitingSecond marks a FourEyes gate that has its first approval. It is
	// pending for a semigranted request and denied for a semigranted re-grant,
	// whose access stays revoked until the second approval.
	awaitingSecond bool
}

// dualApprovalResult carries the aggregate outcome of both gates.
type dualApprovalResult struct {
	outcome  approvalOutcome
	provider *gateResult
	consumer *gateResult
	err      error // combined diagnostics
}

// ensureApprovals creates or reconciles both the provider and consumer
// ApprovalRequests that gate this Listener.
//
// Provider gate: requester=observer(A), decider=provider(P), action="listen-provider"
// Consumer gate: requester=observer(A), decider=consumer(C), action="listen-consumer"
//
// Both builders use WithApprovalKey(key), enabling multiple builders per owner
// CR via Phase 1's keyed scoped cleanup. providerFourEyes reports that the
// provider's ApiExposure requires FourEyes approval, which the provider gate
// then requires from an observer of another team.
//
// On partial failure, the populated result AND the error are returned so
// callers can process known denials before returning the combined error.
func (h *ListenerHandler) ensureApprovals(
	ctx context.Context,
	listener *spectrev1.Listener,
	observerApp *applicationv1.Application,
	consumerApp *applicationv1.Application,
	providerApp *applicationv1.Application,
	intent *authorizationIntent,
	providerFourEyes bool,
) (*dualApprovalResult, error) {
	// Build both gates independently — do NOT stop after the first error.
	providerGate := h.buildScopedGate(ctx, listener, observerApp, providerApp, intent,
		approvalapi.ApprovalKeyProvider, "listen-provider", providerFourEyes)
	consumerGate := h.buildScopedGate(ctx, listener, observerApp, consumerApp, intent,
		approvalapi.ApprovalKeyConsumer, "listen-consumer", false)

	// Write all four status references before evaluating outcome.
	listener.Status.ProviderApproval = providerGate.approval
	listener.Status.ConsumerApproval = consumerGate.approval
	listener.Status.ProviderApprovalRequest = providerGate.approvalRequest
	listener.Status.ConsumerApprovalRequest = consumerGate.approvalRequest

	// Compute aggregate outcome.
	result := &dualApprovalResult{
		provider: providerGate,
		consumer: consumerGate,
	}
	result.outcome = computeAggregateOutcome(providerGate.outcome, consumerGate.outcome)
	// A semigranted re-grant only waits for its second approval, while a
	// rejected request of the other gate is final: that rejection is the answer.
	if result.outcome == outcomeDenied && !isDenied(providerGate) && !isDenied(consumerGate) &&
		requestDeniedGates(result) != "" {
		result.outcome = outcomeRequestDenied
	}

	// Combine errors.
	var combinedErr error
	switch {
	case providerGate.err != nil && consumerGate.err != nil:
		combinedErr = fmt.Errorf("provider gate: %w; consumer gate: %w", providerGate.err, consumerGate.err)
	case providerGate.err != nil:
		combinedErr = fmt.Errorf("provider gate: %w", providerGate.err)
	case consumerGate.err != nil:
		combinedErr = fmt.Errorf("consumer gate: %w", consumerGate.err)
	}
	result.err = combinedErr

	// Set conditions based on aggregate outcome.
	h.setAggregateConditions(ctx, listener, result)

	if combinedErr != nil {
		return result, combinedErr
	}
	return result, nil
}

// buildScopedGate builds a single approval gate using the keyed builder.
// Identity hardening (section 2.6), including that this Listener controls the
// ApprovalRequest and the Approval, is enforced by the keyed builder.
func (h *ListenerHandler) buildScopedGate(
	ctx context.Context,
	listener *spectrev1.Listener,
	requesterApp *applicationv1.Application,
	deciderApp *applicationv1.Application,
	intent *authorizationIntent,
	key string,
	action string,
	fourEyes bool,
) *gateResult {
	c := cclient.ClientFromContextOrDie(ctx)
	result := &gateResult{}

	strategy := computeStrategy(requesterApp.Spec.Team, deciderApp.Spec.Team, fourEyes)

	requesterRef := ctypes.TypedObjectRefFromObject(requesterApp, c.Scheme())
	deciderRef := ctypes.TypedObjectRefFromObject(deciderApp, c.Scheme())

	requester := &approvalapi.Requester{
		TeamName:       requesterApp.Spec.Team,
		TeamEmail:      requesterApp.Spec.TeamEmail,
		ApplicationRef: requesterRef,
	}
	if err := requester.SetProperties(intent.gateApprovalProperties(action)); err != nil {
		result.outcome = outcomeError
		result.err = errors.Wrapf(err, "failed to set requester properties for %s gate", key)
		return result
	}

	decider := &approvalapi.Decider{
		TeamName:       deciderApp.Spec.Team,
		TeamEmail:      deciderApp.Spec.TeamEmail,
		ApplicationRef: deciderRef,
	}

	hashValue, err := intent.gateRequestHash(key, requesterApp.Spec.Team, deciderApp.Spec.Team)
	if err != nil {
		result.outcome = outcomeError
		result.err = errors.Wrapf(err, "failed to compute gate request hash for %s gate", key)
		return result
	}

	ab := builder.NewApprovalBuilder(c, listener)
	ab.WithApprovalKey(key)
	ab.WithAction(action)
	ab.WithHashValue(hashValue)
	ab.WithRequester(requester)
	ab.WithDecider(decider)
	ab.WithStrategy(strategy)

	buildResult, err := ab.Build(ctx)
	if err != nil {
		result.outcome = outcomeError
		result.err = errors.Wrapf(err, "failed to build %s gate", key)
		// Still populate refs if available.
		if ab.GetApproval() != nil && ab.GetApproval().Name != "" {
			result.approval = ctypes.ObjectRefFromObject(ab.GetApproval())
		}
		if ab.GetApprovalRequest() != nil && ab.GetApprovalRequest().Name != "" {
			result.approvalRequest = ctypes.ObjectRefFromObject(ab.GetApprovalRequest())
		}
		return result
	}

	// Populate refs.
	if ab.GetApproval() != nil && ab.GetApproval().Name != "" {
		result.approval = ctypes.ObjectRefFromObject(ab.GetApproval())
	}
	if ab.GetApprovalRequest() != nil && ab.GetApprovalRequest().Name != "" {
		result.approvalRequest = ctypes.ObjectRefFromObject(ab.GetApprovalRequest())
	}

	// Map builder result to outcome.
	ar := ab.GetApprovalRequest()
	switch {
	case buildResult == builder.ApprovalResultGranted:
		result.outcome = outcomeGranted
	case (buildResult == builder.ApprovalResultPending || buildResult == builder.ApprovalResultNone) &&
		ar.Spec.State == approvalapi.ApprovalStateSemigranted:
		result.outcome = outcomePending
		result.awaitingSecond = true
	case buildResult == builder.ApprovalResultPending:
		result.outcome = outcomePending
		if ar.Spec.State == approvalapi.ApprovalStateGranted {
			result.grantedRequest = ar
		}
	case buildResult == builder.ApprovalResultDenied:
		result.outcome = outcomeDenied
		result.awaitingSecond = isSemigrantedRegrant(ar, ab.GetApproval())
	case buildResult == builder.ApprovalResultRequestDenied:
		result.outcome = outcomeRequestDenied
	default:
		result.outcome = outcomeError
		result.err = fmt.Errorf("unknown approval-builder result %q for %s gate", buildResult, key)
	}

	return result
}

// isSemigrantedRegrant reports whether approval is a Semigranted Approval bound
// to ar: a re-grant of a revoked FourEyes Approval passes through Semigranted
// while its request stays Granted.
func isSemigrantedRegrant(ar *approvalapi.ApprovalRequest, approval *approvalapi.Approval) bool {
	bound := approval.Spec.ApprovedRequest
	return approval.Spec.State == approvalapi.ApprovalStateSemigranted &&
		bound != nil && bound.Equals(ar) && bound.UID == ar.UID
}

// computeAggregateOutcome applies the dual-gate aggregate table (fail-closed).
//
// Priority (highest to lowest):
//  1. Either gate Denied -> outcomeDenied
//  2. Either gate RequestDenied -> outcomeRequestDenied
//  3. Any gate Error or Unknown -> outcomeError
//  4. Either gate Pending -> outcomePending
//  5. Both Granted -> outcomeGranted
func computeAggregateOutcome(provider, consumer approvalOutcome) approvalOutcome {
	// 1. Denial takes precedence over everything (enables cleanup).
	if provider == outcomeDenied || consumer == outcomeDenied {
		return outcomeDenied
	}

	// 2. Request denial.
	if provider == outcomeRequestDenied || consumer == outcomeRequestDenied {
		return outcomeRequestDenied
	}

	// 3. Error or unknown (fail-closed).
	if provider == outcomeError || consumer == outcomeError ||
		provider == outcomeUnknown || consumer == outcomeUnknown {
		return outcomeError
	}

	// 4. Pending.
	if provider == outcomePending || consumer == outcomePending {
		return outcomePending
	}

	// 5. Both granted.
	if provider == outcomeGranted && consumer == outcomeGranted {
		return outcomeGranted
	}

	// Unreachable if all outcomes are covered, but fail-closed.
	return outcomeError
}

// setAggregateConditions updates the Listener conditions based on the aggregate
// dual-gate result. ClearApprovalPendingReady is called only after BOTH gates
// allow provisioning.
func (h *ListenerHandler) setAggregateConditions(ctx context.Context, listener *spectrev1.Listener, result *dualApprovalResult) {
	logger := log.FromContext(ctx)

	switch result.outcome {
	case outcomeGranted:
		builder.ClearApprovalPendingReady(listener)
		// The builder clears only its own ApprovalPending reason, and the
		// controller never overwrites a Ready that is already False, so a
		// grace-period stop or a wait for an issued Approval would outlive the
		// answer when provisioning fails.
		if ready := meta.FindStatusCondition(listener.Status.Conditions, condition.ConditionTypeReady); ready != nil &&
			(ready.Reason == reasonAuthorizationUnavailable || ready.Reason == condition.ReasonProcessing) {
			listener.SetCondition(condition.NewNotReadyCondition(condition.ReasonProcessing, "Approval granted, provisioning in progress"))
			listener.SetCondition(condition.NewProcessingCondition(condition.ReasonProcessing, "Approval granted, provisioning in progress"))
		}

	case outcomeDenied:
		if !isDenied(result.provider) && !isDenied(result.consumer) {
			// Only semigranted re-grants deny: capture is stopped all the same.
			setWaitConditions(ctx, listener, waitMessage(result))
			return
		}
		gate := "provider"
		if isDenied(result.consumer) {
			gate = "consumer"
		}
		logger.Info("Approval denied", "gate", gate)
		listener.SetCondition(condition.NewNotReadyCondition(condition.ReasonAccessDenied,
			fmt.Sprintf("Approval has been denied (%s gate)", gate)))
		listener.SetCondition(condition.NewDoneProcessingCondition(
			fmt.Sprintf("Approval has been denied (%s gate)", gate)))

	case outcomeRequestDenied:
		gate := requestDeniedGates(result)
		logger.Info("ApprovalRequest denied", "gate", gate)
		listener.SetCondition(condition.NewNotReadyCondition(condition.ReasonAccessDenied,
			fmt.Sprintf("ApprovalRequest has been denied (%s gate)", gate)))
		listener.SetCondition(condition.NewDoneProcessingCondition(
			fmt.Sprintf("ApprovalRequest has been denied (%s gate)", gate)))

	case outcomePending:
		message := waitMessage(result)
		if message == "" {
			h.awaitIssuedApprovals(ctx, listener, result)
			return
		}
		setWaitConditions(ctx, listener, message)

	case outcomeError, outcomeUnknown:
		logger.Info("Approval evaluation error or unknown", "outcome", result.outcome.String())
		// Conditions are not set for errors — the caller returns the error
		// and the controller framework handles requeue.
	}
}

// waitMessage names the gates that wait for a decision, or "" when none does.
// Only a gate whose ApprovalRequest still waits for a decider waits for its
// first approval; a granted request is turned into its Approval by the approval
// controller.
func waitMessage(result *dualApprovalResult) string {
	first := gateNames(result, func(g *gateResult) bool {
		return g.outcome == outcomePending && g.grantedRequest == nil && !g.awaitingSecond
	})
	second := gateNames(result, func(g *gateResult) bool { return g.awaitingSecond })
	var waits []string
	if first != "" {
		waits = append(waits, fmt.Sprintf("Waiting for approval decision (%s gate)", first))
	}
	if second != "" {
		waits = append(waits, fmt.Sprintf("Waiting for a second approval (%s gate)", second))
	}
	return strings.Join(waits, "; ")
}

// setWaitConditions blocks listener on the wait for a decision named by message.
func setWaitConditions(ctx context.Context, listener *spectrev1.Listener, message string) {
	log.FromContext(ctx).Info("Approval pending", "message", message)
	listener.SetCondition(condition.NewNotReadyCondition(condition.ReasonApprovalPending, message))
	listener.SetCondition(condition.NewBlockedCondition(message))
}

// awaitIssuedApprovals sets the conditions of a Listener whose pending gates all
// have a granted ApprovalRequest. It is processing while the approval controller
// issues the Approvals, and is retried before authorizationUnknownGracePeriod
// ends. Once a request has been granted for longer than that without an
// Approval, the Listener is blocked.
func (h *ListenerHandler) awaitIssuedApprovals(ctx context.Context, listener *spectrev1.Listener, result *dualApprovalResult) {
	logger := log.FromContext(ctx)
	now := h.now()
	remaining := authorizationUnknownGracePeriod
	var overdue []string
	for _, g := range []struct {
		name string
		gate *gateResult
	}{{"provider", result.provider}, {"consumer", result.consumer}} {
		if g.gate == nil || g.gate.grantedRequest == nil {
			continue
		}
		ar := g.gate.grantedRequest
		left := grantedSince(ar, now).Add(authorizationUnknownGracePeriod).Sub(now)
		if left > 0 {
			remaining = min(remaining, left)
			continue
		}
		// The message names the bound, not the elapsed time, so the persisted
		// status does not change on every reconcile.
		message := fmt.Sprintf("ApprovalRequest %s for the %s gate was granted more than %s ago, but no Approval was issued; check the approval controller",
			ar.Name, g.name, authorizationUnknownGracePeriod)
		// Only the approval controller's own answers are used: a decider's
		// earlier Ready=False (e.g. pending) is kept and re-stamped with the
		// current generation, so it would describe a state the request has left.
		if ready := meta.FindStatusCondition(ar.Status.Conditions, condition.ConditionTypeReady); ready != nil &&
			ready.Status == metav1.ConditionFalse && ready.ObservedGeneration == ar.Generation && ready.Message != "" {
			switch ready.Reason {
			case condition.ReasonError:
				message += ": " + truncate(ready.Message, maxAppendedErrorLength)
			case builder.ReasonApprovalRevoked:
				// An automatic grant does not lift a revocation, nor recreate an
				// Approval deleted after it was issued.
				message = fmt.Sprintf("ApprovalRequest %s for the %s gate was granted, but the approval controller does not issue its Approval: %s",
					ar.Name, g.name, truncate(ready.Message, maxAppendedErrorLength))
			}
		}
		overdue = append(overdue, message)
	}

	if len(overdue) > 0 {
		message := strings.Join(overdue, "; ")
		logger.Info("Granted ApprovalRequest without an issued Approval", "message", message)
		listener.SetCondition(condition.NewNotReadyCondition(condition.ReasonBlocked, message))
		listener.SetCondition(condition.NewBlockedCondition(message))
		return
	}

	gate := gateNames(result, func(g *gateResult) bool { return g.grantedRequest != nil })
	logger.Info("ApprovalRequest granted, waiting for the Approval", "gate", gate)
	message := fmt.Sprintf("ApprovalRequest granted, waiting for the approval controller to issue the Approval (%s gate)", gate)
	listener.SetCondition(condition.NewNotReadyCondition(condition.ReasonProcessing, message))
	listener.SetCondition(condition.NewProcessingCondition(condition.ReasonProcessing, message))
	contextutil.SetRequeueAfter(ctx, min(remaining, 30*time.Second))
}

// maxAppendedErrorLength bounds the approval controller error appended to the
// granted-gate message, which can contain a whole object dump.
const maxAppendedErrorLength = 256

// truncate cuts s to at most n runes, marking a cut with an ellipsis.
func truncate(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n-1]) + "…"
}

// grantedSince returns when ar was granted: the time of its latest granting
// decision, else its creation time, else now when neither is known.
func grantedSince(ar *approvalapi.ApprovalRequest, now time.Time) time.Time {
	for i := len(ar.Spec.Decisions) - 1; i >= 0; i-- {
		if d := ar.Spec.Decisions[i]; d.ResultingState == approvalapi.ApprovalStateGranted {
			if d.Timestamp != nil {
				return d.Timestamp.Time
			}
			break
		}
	}
	if !ar.CreationTimestamp.IsZero() {
		return ar.CreationTimestamp.Time
	}
	return now
}

// isDenied reports whether g is denied other than by a semigranted re-grant,
// which waits for its second approval.
func isDenied(g *gateResult) bool {
	return g != nil && g.outcome == outcomeDenied && !g.awaitingSecond
}

// requestDeniedGates names the gate(s) whose current ApprovalRequest was rejected.
func requestDeniedGates(result *dualApprovalResult) string {
	return gateNames(result, func(g *gateResult) bool { return g.outcome == outcomeRequestDenied })
}

// scopedIdentityGates names the gate(s) whose build failed on a definitive scoped
// identity mismatch (builder.ErrScopedIdentity), or returns "" when none did.
func scopedIdentityGates(result *dualApprovalResult) string {
	return gateNames(result, func(g *gateResult) bool { return errors.Is(g.err, builder.ErrScopedIdentity) })
}

// gateNames names the gate(s) of result that match, or returns "" when none does.
func gateNames(result *dualApprovalResult, match func(*gateResult) bool) string {
	provider := result.provider != nil && match(result.provider)
	consumer := result.consumer != nil && match(result.consumer)
	switch {
	case provider && consumer:
		return "provider and consumer"
	case consumer:
		return "consumer"
	case provider:
		return "provider"
	default:
		return ""
	}
}

// computeStrategy returns Auto if both teams are the same and neither is empty,
// otherwise FourEyes when fourEyes is set, else Simple. Empty or unresolved team
// identity must never produce Auto. The decider's own strategy only escalates:
// copying an exposure's Auto would grant foreign requesters automatically.
func computeStrategy(requesterTeam, deciderTeam string, fourEyes bool) approvalapi.ApprovalStrategy {
	switch {
	case requesterTeam != "" && requesterTeam == deciderTeam:
		return approvalapi.ApprovalStrategyAuto
	case fourEyes:
		return approvalapi.ApprovalStrategyFourEyes
	default:
		return approvalapi.ApprovalStrategySimple
	}
}

// withdrawPendingApprovalRequests deletes the ApprovalRequests this Listener
// controls that still wait for a decision (Pending or Semigranted) and clears
// the status refs to them. A request that is already being deleted is not
// deleted again. Granted and rejected requests and all Approvals are kept, so
// the Listener resumes on these decisions once it requests approval again.
// Every request is attempted; delete errors are joined and returned.
func (h *ListenerHandler) withdrawPendingApprovalRequests(ctx context.Context, listener *spectrev1.Listener) error {
	c := cclient.ClientFromContextOrDie(ctx)
	requests := &approvalapi.ApprovalRequestList{}
	if err := c.List(ctx, requests, cclient.OwnedBy(listener)...); err != nil {
		return errors.Wrap(err, "failed to list owned ApprovalRequests")
	}
	var errs error
	for i := range requests.Items {
		ar := &requests.Items[i]
		state := ar.Spec.State
		if !metav1.IsControlledBy(ar, listener) ||
			(state != approvalapi.ApprovalStatePending && state != approvalapi.ApprovalStateSemigranted) {
			continue
		}
		name, namespace := ar.Name, ar.Namespace
		// A finalizer keeps a deleted request Terminating; deleting it again on
		// every pass could only fail on a stale resourceVersion.
		if ar.DeletionTimestamp == nil {
			// Snapshot identity before Delete: the scoped client re-reads into ar.
			uid, rv := ar.UID, ar.ResourceVersion
			precond := client.Preconditions(metav1.Preconditions{UID: &uid, ResourceVersion: &rv})
			switch err := c.Delete(ctx, ar, precond); {
			case err == nil:
				log.FromContext(ctx).Info("Withdrew pending ApprovalRequest", "approvalRequest", name, "state", state)
			case !apierrors.IsNotFound(err):
				errs = stderrors.Join(errs, errors.Wrapf(err, "failed to withdraw ApprovalRequest %s/%s", namespace, name))
				continue
			}
		}
		for _, ref := range []**ctypes.ObjectRef{&listener.Status.ProviderApprovalRequest, &listener.Status.ConsumerApprovalRequest} {
			if *ref != nil && (*ref).Name == name && (*ref).Namespace == namespace {
				*ref = nil
			}
		}
	}
	return errs
}
