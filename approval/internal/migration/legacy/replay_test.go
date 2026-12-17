// Copyright 2026 Deutsche Telekom IT GmbH
//
// SPDX-License-Identifier: Apache-2.0

package legacy_test

import (
	"context"
	"time"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	approvalv1 "github.com/telekom/controlplane/approval/api/v1"
	"github.com/telekom/controlplane/approval/internal/migration/legacy"
	approvalwebhook "github.com/telekom/controlplane/approval/internal/webhook/v1"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
)

var _ = Describe("Legacy decision replay planning", func() {
	entry := func(state, decider, timestamp string) legacy.LogEntry {
		return legacy.LogEntry{State: state, Decider: decider, Comment: "recorded", Timestamp: timestamp}
	}
	parseTime := func(value string) time.Time {
		t, err := time.Parse(time.RFC3339, value)
		Expect(err).NotTo(HaveOccurred())
		return t
	}
	const (
		t0 = "2026-01-01T10:00:00Z"
		t1 = "2026-01-01T10:01:00Z"
		t2 = "2026-01-01T10:02:00Z"
		t3 = "2026-01-01T10:03:00Z"
		t4 = "2026-01-01T10:04:00Z"
		t5 = "2026-01-01T10:05:00Z"
	)
	input := func(strategy, state string, entries ...legacy.LogEntry) legacy.ReplayInput {
		return legacy.ReplayInput{
			Strategy: strategy, State: state, Entries: entries,
			Timestamp: parseTime(entries[len(entries)-1].Timestamp),
		}
	}

	It("plans request decisions before approval decisions and passes the relevant webhooks", func() {
		source := input("FOUREYES", "SUSPENDED",
			entry("PENDING", "", t0),
			entry("SEMIGRANTED", "one@example.org", t1),
			entry("GRANTED", "two@example.org", t2),
			entry("SUSPENDED", "two@example.org", t3),
		)
		plan, err := legacy.PlanReplay(&source)
		Expect(err).NotTo(HaveOccurred())
		Expect(plan.InitialState).To(Equal(approvalv1.ApprovalStatePending))
		Expect(plan.Steps).To(HaveLen(3))
		Expect(plan.Steps[0].Phase).To(Equal(legacy.ReplayApprovalRequest))
		Expect(plan.Steps[1].Phase).To(Equal(legacy.ReplayApprovalRequest))
		Expect(plan.Steps[2].Phase).To(Equal(legacy.ReplayApproval))
		Expect(plan.Steps[2].Action).To(Equal(approvalv1.ApprovalActionSuspend))
		Expect(plan.Steps[0].Decision.Email).To(Equal("one@example.org"))
		Expect(plan.Steps[0].Decision.Comment).To(Equal("recorded"))
		Expect(plan.Steps[0].Decision.Timestamp.Time).To(Equal(parseTime(t1)))

		request := &approvalv1.ApprovalRequest{Spec: approvalv1.ApprovalRequestSpec{
			Strategy: plan.Strategy, State: plan.InitialState,
		}}
		requestValidator := &approvalwebhook.ApprovalRequestCustomValidator{}
		for _, step := range plan.Steps[:2] {
			next := request.DeepCopy()
			next.Spec.State = step.To
			next.Spec.Decisions = append(next.Spec.Decisions, *step.Decision)
			_, err = requestValidator.ValidateUpdate(context.Background(), request, next)
			Expect(err).NotTo(HaveOccurred())
			request = next
		}
		approval := &approvalv1.Approval{Spec: approvalv1.ApprovalSpec{
			Strategy: plan.Strategy, State: request.Spec.State, Decisions: request.Spec.Decisions,
		}}
		next := approval.DeepCopy()
		next.Spec.State = plan.Steps[2].To
		next.Spec.Decisions = append(next.Spec.Decisions, *plan.Steps[2].Decision)
		_, err = (&approvalwebhook.ApprovalCustomValidator{}).ValidateUpdate(context.Background(), approval, next)
		Expect(err).NotTo(HaveOccurred())
	})

	It("plans expiry after the last pre-expiry state without inventing a human decision", func() {
		deadline := metav1.NewTime(parseTime(t2))
		source := input("SIMPLE", "EXPIRED",
			entry("PENDING", "", t0),
			entry("GRANTED", "one@example.org", t1),
			entry("SUSPENDED", "one@example.org", t2),
			entry("EXPIRED", "system@example.org", t3),
		)
		source.ExpirationTime = &deadline
		source.ExpirationDecider = "system@example.org"
		plan, err := legacy.PlanReplay(&source)
		Expect(err).NotTo(HaveOccurred())
		Expect(plan.Steps).To(HaveLen(3))
		Expect(plan.Steps[2].Phase).To(Equal(legacy.ReplayOperatorExpiry))
		Expect(plan.Steps[2].From).To(Equal(approvalv1.ApprovalStateSuspended))
		Expect(plan.Steps[2].To).To(Equal(approvalv1.ApprovalStateExpired))
		Expect(plan.Steps[2].Decision).To(BeNil())
		Expect(plan.Steps[2].SourceEntry.Decider).To(Equal("system@example.org"))
		Expect(plan.ExpirationTime.Equal(&deadline)).To(BeTrue())
		source.ExpirationTime.Time = parseTime(t3)
		Expect(plan.ExpirationTime.Time).To(Equal(parseTime(t2)))
	})

	It("starts automatic approvals as system-granted and applies subsequent human transitions to the approval", func() {
		source := input("AUTO", "REJECTED",
			entry("GRANTED", "", t0),
			entry("REJECTED", "one@example.org", t1),
		)
		plan, err := legacy.PlanReplay(&source)
		Expect(err).NotTo(HaveOccurred())
		Expect(plan.InitialState).To(Equal(approvalv1.ApprovalStateGranted))
		Expect(plan.Steps).To(HaveLen(1))
		Expect(plan.Steps[0].Phase).To(Equal(legacy.ReplayApproval))
		Expect(plan.Steps[0].Action).To(Equal(approvalv1.ApprovalActionDeny))
	})

	It("plans FourEyes reapproval on the Approval after the first request was granted", func() {
		source := input("FOUREYES", "GRANTED",
			entry("PENDING", "", t0),
			entry("SEMIGRANTED", "one@example.org", t1),
			entry("GRANTED", "two@example.org", t2),
			entry("REJECTED", "one@example.org", t3),
			entry("SEMIGRANTED", "one@example.org", t4),
			entry("GRANTED", "two@example.org", t5),
		)
		plan, err := legacy.PlanReplay(&source)
		Expect(err).NotTo(HaveOccurred())
		Expect(plan.Steps).To(HaveLen(5))
		Expect(plan.Steps[3].Phase).To(Equal(legacy.ReplayApproval))
		Expect(plan.Steps[4].Phase).To(Equal(legacy.ReplayApproval))
		Expect(plan.Steps[4].Action).To(Equal(approvalv1.ApprovalActionAllow))
	})

	It("uses the resume transition instead of treating suspension as rejection", func() {
		source := input("SIMPLE", "GRANTED",
			entry("PENDING", "", t0), entry("GRANTED", "one@example.org", t1),
			entry("SUSPENDED", "one@example.org", t2), entry("GRANTED", "one@example.org", t3))
		plan, err := legacy.PlanReplay(&source)
		Expect(err).NotTo(HaveOccurred())
		Expect(plan.Steps[2].Action).To(Equal(approvalv1.ApprovalActionResume))
		Expect(plan.Steps[2].Phase).To(Equal(legacy.ReplayApproval))
	})

	It("rejects incomplete or stale histories and returns no partial plan", func() {
		valid := input("SIMPLE", "GRANTED",
			entry("PENDING", "", t0), entry("GRANTED", "one@example.org", t1))
		missingHistory := valid
		missingHistory.Entries = nil
		stale := valid
		stale.Timestamp = parseTime(t2)
		wrongFinal := valid
		wrongFinal.State = "REJECTED"
		missingInitial := valid
		missingInitial.Entries = valid.Entries[1:]
		repeatedTime := input("SIMPLE", "GRANTED",
			entry("PENDING", "", t0), entry("GRANTED", "one@example.org", t0))
		for _, invalid := range []legacy.ReplayInput{missingHistory, stale, wrongFinal, missingInitial, repeatedTime} {
			plan, err := legacy.PlanReplay(&invalid)
			Expect(err).To(HaveOccurred())
			Expect(plan.Steps).To(BeEmpty())
		}
	})

	It("rejects missing identities, duplicate FourEyes deciders, and impossible transitions", func() {
		for _, invalid := range []legacy.ReplayInput{
			input("FOUREYES", "GRANTED", entry("PENDING", "", t0),
				entry("SEMIGRANTED", "one@example.org", t1), entry("GRANTED", "ONE@example.org", t2)),
			input("FOUREYES", "GRANTED", entry("PENDING", "", t0),
				entry("SEMIGRANTED", "", t1), entry("GRANTED", "two@example.org", t2)),
			input("FOUREYES", "GRANTED", entry("PENDING", "", t0), entry("GRANTED", "one@example.org", t1)),
			input("SIMPLE", "SUSPENDED", entry("PENDING", "", t0), entry("SUSPENDED", "one@example.org", t1)),
			input("AUTO", "GRANTED", entry("GRANTED", "one@example.org", t0)),
			input("SIMPLE", "GRANTED", entry("PENDING", "", t0),
				entry("GRANTED", "one@example.org", t1), entry("GRANTED", "one@example.org", t2)),
		} {
			plan, err := legacy.PlanReplay(&invalid)
			Expect(err).To(HaveOccurred())
			Expect(plan.Steps).To(BeEmpty())
		}
	})

	It("rejects expiry without a valid deadline or with later unrepresented history", func() {
		source := input("SIMPLE", "EXPIRED", entry("PENDING", "", t0),
			entry("GRANTED", "one@example.org", t1), entry("EXPIRED", "system@example.org", t2))
		_, err := legacy.PlanReplay(&source)
		Expect(err).To(HaveOccurred())
		deadline := metav1.NewTime(parseTime(t1))
		source.ExpirationTime = &deadline
		_, err = legacy.PlanReplay(&source)
		Expect(err).To(HaveOccurred())
		source.ExpirationDecider = "unexpected@example.org"
		_, err = legacy.PlanReplay(&source)
		Expect(err).To(HaveOccurred())
		future := metav1.NewTime(parseTime(t3))
		source.ExpirationTime = &future
		source.ExpirationDecider = "system@example.org"
		_, err = legacy.PlanReplay(&source)
		Expect(err).To(HaveOccurred())
		source.State = "GRANTED"
		source.Entries = append(source.Entries, entry("GRANTED", "one@example.org", t3))
		source.Timestamp = parseTime(t3)
		_, err = legacy.PlanReplay(&source)
		Expect(err).To(HaveOccurred())
	})
})
