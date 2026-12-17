// Copyright 2026 Deutsche Telekom IT GmbH
//
// SPDX-License-Identifier: Apache-2.0

package legacy_test

import (
	"testing"
	"time"

	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"

	approvalv1 "github.com/telekom/controlplane/approval/api/v1"
	"github.com/telekom/controlplane/approval/internal/migration/legacy"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
)

func TestLegacyConversion(t *testing.T) {
	RegisterFailHandler(Fail)
	RunSpecs(t, "Legacy Approval Conversion Suite")
}

var _ = Describe("Legacy approval conversion", func() {
	It("maps legacy states and strategies without converting suspended to rejected", func() {
		for legacyState, expected := range map[string]approvalv1.ApprovalState{
			"PENDING": approvalv1.ApprovalStatePending, "SEMIGRANTED": approvalv1.ApprovalStateSemigranted,
			"GRANTED": approvalv1.ApprovalStateGranted, "REJECTED": approvalv1.ApprovalStateRejected,
			"SUSPENDED": approvalv1.ApprovalStateSuspended, "EXPIRED": approvalv1.ApprovalStateExpired,
		} {
			Expect(legacy.State(legacyState)).To(Equal(expected))
		}
		for legacyStrategy, expected := range map[string]approvalv1.ApprovalStrategy{
			"AUTO": approvalv1.ApprovalStrategyAuto, "SIMPLE": approvalv1.ApprovalStrategySimple,
			"FOUREYES": approvalv1.ApprovalStrategyFourEyes,
		} {
			Expect(legacy.Strategy(legacyStrategy)).To(Equal(expected))
		}
	})

	It("rejects unknown states and strategies instead of granting or resetting access", func() {
		_, err := legacy.State("UNKNOWN")
		Expect(err).To(MatchError(ContainSubstring("unknown legacy approval state")))
		_, err = legacy.Strategy("")
		Expect(err).To(MatchError(ContainSubstring("unknown legacy approval strategy")))
	})

	It("preserves the recorded identity, comment, state and time", func() {
		decision, err := legacy.HumanDecision(legacy.LogEntry{
			State: "GRANTED", Decider: "approver@example.org", Comment: "approved",
			Timestamp: "2026-12-01T10:15:00Z",
		})
		Expect(err).NotTo(HaveOccurred())
		Expect(decision.Name).To(Equal("approver@example.org"))
		Expect(decision.Email).To(Equal("approver@example.org"))
		Expect(decision.Comment).To(Equal("approved"))
		Expect(decision.ResultingState).To(Equal(approvalv1.ApprovalStateGranted))
		Expect(decision.Timestamp.Time).To(Equal(time.Date(2026, 12, 1, 10, 15, 0, 0, time.UTC)))
	})

	It("reads entries in their recorded order from the separate ApprovalLog", func() {
		log := &unstructured.Unstructured{Object: map[string]any{"spec": map[string]any{
			"entries": []any{
				map[string]any{"state": "SEMIGRANTED", "decider": "first@example.org", "timestamp": "2026-12-01T10:15:00Z"},
				map[string]any{"state": "GRANTED", "decider": "second@example.org", "comment": "approved", "timestamp": "2026-12-01T10:16:00Z"},
			},
		}}}
		entries, err := legacy.LogEntries(log)
		Expect(err).NotTo(HaveOccurred())
		Expect(entries).To(HaveLen(2))
		first, err := legacy.HumanDecision(entries[0])
		Expect(err).NotTo(HaveOccurred())
		second, err := legacy.HumanDecision(entries[1])
		Expect(err).NotTo(HaveOccurred())
		Expect(first.Email).To(Equal("first@example.org"))
		Expect(first.ResultingState).To(Equal(approvalv1.ApprovalStateSemigranted))
		Expect(second.Email).To(Equal("second@example.org"))
		Expect(second.Comment).To(Equal("approved"))
	})

	It("rejects absent or malformed log entries rather than treating them as empty history", func() {
		_, err := legacy.LogEntries(nil)
		Expect(err).To(HaveOccurred())
		_, err = legacy.LogEntries(&unstructured.Unstructured{Object: map[string]any{"spec": map[string]any{}}})
		Expect(err).To(HaveOccurred())
		_, err = legacy.LogEntries(&unstructured.Unstructured{Object: map[string]any{"spec": map[string]any{
			"entries": []any{map[string]any{"decider": int64(2)}},
		}}})
		Expect(err).To(HaveOccurred())
	})

	It("rejects incomplete or non-human decisions instead of inventing evidence", func() {
		valid := legacy.LogEntry{State: "GRANTED", Decider: "approver@example.org", Timestamp: "2026-12-01T10:15:00Z"}
		for _, invalid := range []legacy.LogEntry{
			{State: valid.State, Timestamp: valid.Timestamp},
			{State: valid.State, Decider: "System", Timestamp: valid.Timestamp},
			{State: valid.State, Decider: valid.Decider},
			{State: valid.State, Decider: valid.Decider, Timestamp: "0001-01-01T00:00:00Z"},
			{State: "EXPIRED", Decider: valid.Decider, Timestamp: valid.Timestamp},
			{State: "PENDING", Decider: valid.Decider, Timestamp: valid.Timestamp},
		} {
			_, err := legacy.HumanDecision(invalid)
			Expect(err).To(HaveOccurred())
		}
	})
})
