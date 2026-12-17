// Copyright 2026 Deutsche Telekom IT GmbH
//
// SPDX-License-Identifier: Apache-2.0

// Package legacy converts legacy approval data without writing either cluster.
package legacy

import (
	"fmt"
	"net/mail"
	"strings"
	"time"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"

	approvalv1 "github.com/telekom/controlplane/approval/api/v1"
)

// State converts a legacy approval state without defaulting unknown values.
func State(value string) (approvalv1.ApprovalState, error) {
	switch value {
	case "PENDING":
		return approvalv1.ApprovalStatePending, nil
	case "SEMIGRANTED":
		return approvalv1.ApprovalStateSemigranted, nil
	case "GRANTED":
		return approvalv1.ApprovalStateGranted, nil
	case "REJECTED":
		return approvalv1.ApprovalStateRejected, nil
	case "SUSPENDED":
		return approvalv1.ApprovalStateSuspended, nil
	case "EXPIRED":
		return approvalv1.ApprovalStateExpired, nil
	default:
		return "", fmt.Errorf("unknown legacy approval state %q", value)
	}
}

// Strategy converts a legacy approval strategy without defaulting unknown values.
func Strategy(value string) (approvalv1.ApprovalStrategy, error) {
	switch value {
	case "AUTO":
		return approvalv1.ApprovalStrategyAuto, nil
	case "SIMPLE":
		return approvalv1.ApprovalStrategySimple, nil
	case "FOUREYES":
		return approvalv1.ApprovalStrategyFourEyes, nil
	default:
		return "", fmt.Errorf("unknown legacy approval strategy %q", value)
	}
}

// LogEntry contains the fields needed to replay a human decision from an ApprovalLog.
type LogEntry struct {
	State     string
	Decider   string
	Comment   string
	Timestamp string
}

// LogEntries reads the separate legacy ApprovalLog's entries in their recorded order.
// The caller must verify that the log belongs to the intended legacy Approval.
func LogEntries(log *unstructured.Unstructured) ([]LogEntry, error) {
	if log == nil {
		return nil, fmt.Errorf("legacy approval log is missing")
	}
	entries, found, err := unstructured.NestedSlice(log.Object, "spec", "entries")
	if err != nil {
		return nil, fmt.Errorf("reading legacy approval log entries: %w", err)
	}
	if !found {
		return nil, fmt.Errorf("legacy approval log entries are missing")
	}
	result := make([]LogEntry, 0, len(entries))
	for i, entry := range entries {
		fields, ok := entry.(map[string]any)
		if !ok {
			return nil, fmt.Errorf("legacy approval log entry %d is not an object", i)
		}
		values := make([]string, 4)
		for j, key := range []string{"state", "decider", "comment", "timestamp"} {
			if fields[key] == nil {
				continue
			}
			value, _, fieldErr := unstructured.NestedString(fields, key)
			if fieldErr != nil {
				return nil, fmt.Errorf("reading legacy approval log entry %d field %q: %w", i, key, fieldErr)
			}
			values[j] = value
		}
		result = append(result, LogEntry{
			State: values[0], Decider: values[1], Comment: values[2], Timestamp: values[3],
		})
	}
	return result, nil
}

// HumanDecision converts a complete human log entry. Expiration is applied by the
// approval operator, and initial pending and automatic decisions are not human decisions.
func HumanDecision(entry LogEntry) (approvalv1.Decision, error) {
	state, err := State(entry.State)
	if err != nil {
		return approvalv1.Decision{}, err
	}
	if state == approvalv1.ApprovalStatePending || state == approvalv1.ApprovalStateExpired {
		return approvalv1.Decision{}, fmt.Errorf("legacy state %q is not a human decision", entry.State)
	}
	email := strings.TrimSpace(entry.Decider)
	address, err := mail.ParseAddress(email)
	if err != nil || address.Address != email || address.Name != "" {
		return approvalv1.Decision{}, fmt.Errorf("legacy decision has no valid decider email")
	}
	timestamp, err := time.Parse(time.RFC3339, entry.Timestamp)
	if err != nil {
		return approvalv1.Decision{}, fmt.Errorf("invalid legacy decision timestamp: %w", err)
	}
	if timestamp.IsZero() {
		return approvalv1.Decision{}, fmt.Errorf("legacy decision timestamp is zero")
	}
	return approvalv1.Decision{
		Name:           email,
		Email:          email,
		Comment:        entry.Comment,
		Timestamp:      &metav1.Time{Time: timestamp},
		ResultingState: state,
	}, nil
}
