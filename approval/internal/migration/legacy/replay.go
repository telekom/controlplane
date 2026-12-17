// Copyright 2026 Deutsche Telekom IT GmbH
//
// SPDX-License-Identifier: Apache-2.0

package legacy

import (
	"fmt"
	"strings"
	"time"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	approvalv1 "github.com/telekom/controlplane/approval/api/v1"
	"github.com/telekom/controlplane/approval/internal/fsm"
	approvalhandler "github.com/telekom/controlplane/approval/internal/handler/approval"
	requesthandler "github.com/telekom/controlplane/approval/internal/handler/approvalrequest"
)

type ReplayPhase string

const (
	ReplayApprovalRequest ReplayPhase = "ApprovalRequest"
	ReplayApproval        ReplayPhase = "Approval"
	ReplayOperatorExpiry  ReplayPhase = "OperatorExpiry"
)

// ReplayInput contains a complete, ordered history from a verified legacy log.
// The caller must establish log ownership, event provenance, history
// completeness and source freshness; matching timestamps alone cannot.
type ReplayInput struct {
	Strategy          string
	State             string
	Timestamp         time.Time
	Entries           []LogEntry
	ExpirationTime    *metav1.Time
	ExpirationDecider string // Expected legacy system identity, from a trusted source.
}

// ReplayStep describes a transition, not a write authorization. Expiry is
// performed by the approval operator and has no human decision.
type ReplayStep struct {
	Phase       ReplayPhase
	From        approvalv1.ApprovalState
	To          approvalv1.ApprovalState
	Action      approvalv1.ApprovalAction
	Decision    *approvalv1.Decision
	SourceEntry LogEntry
}

// ReplayPlan starts from a newly created request. Auto requests start Granted;
// all other strategies start Pending. The initial log entry is evidence, not
// a fabricated human decision. ExpirationTime must be restored separately.
type ReplayPlan struct {
	Strategy       approvalv1.ApprovalStrategy
	InitialState   approvalv1.ApprovalState
	InitialEntry   LogEntry
	Steps          []ReplayStep
	FinalState     approvalv1.ApprovalState
	ExpirationTime *metav1.Time
}

// PlanReplay validates a complete history against the canonical request and
// approval FSMs. It has no side effects and cannot authorize replay.
func PlanReplay(input *ReplayInput) (ReplayPlan, error) {
	var empty ReplayPlan
	if input == nil {
		return empty, fmt.Errorf("legacy replay input is missing")
	}
	strategy, err := Strategy(input.Strategy)
	if err != nil {
		return empty, err
	}
	finalState, err := State(input.State)
	if err != nil {
		return empty, err
	}
	if input.Timestamp.IsZero() || len(input.Entries) == 0 {
		return empty, fmt.Errorf("legacy approval timestamp and complete history are required")
	}
	if timeErr := validateReplayTimes(input); timeErr != nil {
		return empty, timeErr
	}
	initial := approvalv1.ApprovalStatePending
	if strategy == approvalv1.ApprovalStrategyAuto {
		initial = approvalv1.ApprovalStateGranted
	}
	if initialErr := validateReplayInitial(input.Entries[0], initial); initialErr != nil {
		return empty, initialErr
	}
	plan := ReplayPlan{
		Strategy: strategy, InitialState: initial, InitialEntry: input.Entries[0], FinalState: finalState,
	}
	if input.ExpirationTime != nil {
		if input.ExpirationTime.IsZero() {
			return empty, fmt.Errorf("legacy expiration deadline is zero")
		}
		plan.ExpirationTime = input.ExpirationTime.DeepCopy()
	}
	steps, state, err := replaySteps(strategy, initial, input.Entries[1:], plan.ExpirationTime, input.ExpirationDecider)
	if err != nil {
		return empty, err
	}
	if finalErr := validateReplayFinal(state, finalState, plan.ExpirationTime); finalErr != nil {
		return empty, finalErr
	}
	plan.Steps = steps
	return plan, nil
}

func validateReplayInitial(entry LogEntry, initial approvalv1.ApprovalState) error {
	state, err := State(entry.State)
	if err != nil {
		return err
	}
	if state != initial || strings.TrimSpace(entry.Decider) != "" {
		return fmt.Errorf("legacy history does not start with the expected system state %s", initial)
	}
	return nil
}

func replaySteps(strategy approvalv1.ApprovalStrategy, initial approvalv1.ApprovalState, entries []LogEntry, deadline *metav1.Time, expirationDecider string) ([]ReplayStep, approvalv1.ApprovalState, error) {
	var steps []ReplayStep
	state := initial
	phase := ReplayApprovalRequest
	if strategy == approvalv1.ApprovalStrategyAuto {
		phase = ReplayApproval
	}
	for i, entry := range entries {
		step, stepErr := replayStep(strategy, phase, state, entry, i == len(entries)-1, deadline, expirationDecider)
		if stepErr != nil {
			return nil, "", fmt.Errorf("legacy history entry %d: %w", i+1, stepErr)
		}
		if step.To == approvalv1.ApprovalStateGranted && state == approvalv1.ApprovalStateSemigranted &&
			strategy == approvalv1.ApprovalStrategyFourEyes {
			if len(steps) == 0 || steps[len(steps)-1].Decision == nil ||
				strings.EqualFold(steps[len(steps)-1].Decision.Email, step.Decision.Email) {
				return nil, "", fmt.Errorf("legacy history entry %d: FourEyes requires two distinct deciders", i+1)
			}
		}
		steps = append(steps, step)
		state = step.To
		if phase == ReplayApprovalRequest && state == approvalv1.ApprovalStateGranted {
			phase = ReplayApproval
		}
	}
	return steps, state, nil
}

func validateReplayFinal(state, finalState approvalv1.ApprovalState, deadline *metav1.Time) error {
	if state != finalState {
		return fmt.Errorf("legacy history ends in %s, not %s", state, finalState)
	}
	if deadline != nil && finalState != approvalv1.ApprovalStateGranted &&
		finalState != approvalv1.ApprovalStateSuspended && finalState != approvalv1.ApprovalStateExpired {
		return fmt.Errorf("legacy state %s cannot retain an expiration deadline", finalState)
	}
	return nil
}

func validateReplayTimes(input *ReplayInput) error {
	var previous time.Time
	for i, entry := range input.Entries {
		timestamp, err := time.Parse(time.RFC3339, entry.Timestamp)
		if err != nil || timestamp.IsZero() {
			return fmt.Errorf("legacy history entry %d has an invalid timestamp", i)
		}
		if !previous.IsZero() && !timestamp.After(previous) {
			return fmt.Errorf("legacy history entry %d is not newer than the previous entry", i)
		}
		previous = timestamp
	}
	if !previous.Equal(input.Timestamp) {
		return fmt.Errorf("legacy history is not current with the approval timestamp")
	}
	return nil
}

func replayStep(strategy approvalv1.ApprovalStrategy, phase ReplayPhase, from approvalv1.ApprovalState, entry LogEntry, last bool, deadline *metav1.Time, expirationDecider string) (ReplayStep, error) {
	to, err := State(entry.State)
	if err != nil {
		return ReplayStep{}, err
	}
	if to == approvalv1.ApprovalStateExpired {
		if !last || phase != ReplayApproval || deadline == nil {
			return ReplayStep{}, fmt.Errorf("expiry requires a final approval state and a legacy deadline")
		}
		if strings.TrimSpace(expirationDecider) == "" ||
			!strings.EqualFold(strings.TrimSpace(entry.Decider), strings.TrimSpace(expirationDecider)) {
			return ReplayStep{}, fmt.Errorf("legacy expiry has no verified system decider")
		}
		expiredAt, parseErr := time.Parse(time.RFC3339, entry.Timestamp)
		if parseErr != nil || expiredAt.Before(deadline.Time) {
			return ReplayStep{}, fmt.Errorf("legacy expiration predates its deadline")
		}
		action, transitionErr := transitionFor(approvalhandler.ApprovalStrategyFSM[strategy], from, to)
		if transitionErr != nil {
			return ReplayStep{}, transitionErr
		}
		return ReplayStep{Phase: ReplayOperatorExpiry, From: from, To: to, Action: action, SourceEntry: entry}, nil
	}
	decision, err := HumanDecision(entry)
	if err != nil {
		return ReplayStep{}, err
	}
	machine := requesthandler.ApprovalStrategyFSM[strategy]
	if phase == ReplayApproval {
		machine = approvalhandler.ApprovalStrategyFSM[strategy]
	}
	action, err := transitionFor(machine, from, to)
	if err != nil {
		return ReplayStep{}, err
	}
	return ReplayStep{Phase: phase, From: from, To: to, Action: action, Decision: &decision, SourceEntry: entry}, nil
}

func transitionFor(machine *fsm.FSM, from, to approvalv1.ApprovalState) (approvalv1.ApprovalAction, error) {
	if machine == nil {
		return "", fmt.Errorf("approval strategy has no state machine")
	}
	for _, transition := range machine.AvailableTransitions(from) {
		if transition.To == to {
			return transition.Action, nil
		}
	}
	return "", fmt.Errorf("invalid transition from %s to %s", from, to)
}
