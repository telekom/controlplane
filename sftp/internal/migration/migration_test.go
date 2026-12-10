// Copyright 2026 Deutsche Telekom IT GmbH
//
// SPDX-License-Identifier: Apache-2.0

package migration

import (
	"context"
	"encoding/json"
	"errors"
	"testing"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	"github.com/telekom/controlplane/common/pkg/changeset"
	"github.com/telekom/controlplane/common/pkg/errors/ctrlerrors"
	sftpv1 "github.com/telekom/controlplane/sftp/api/v1"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
)

func TestMigration(t *testing.T) {
	RegisterFailHandler(Fail)
	RunSpecs(t, "SFTP Migration Suite")
}

var _ = Describe("SFTP operation approval", func() {
	var (
		ctx   context.Context
		obj   *sftpv1.Instance
		calls int
	)
	BeforeEach(func() {
		ctx = context.Background()
		obj = &sftpv1.Instance{ObjectMeta: metav1.ObjectMeta{Name: "instance", Namespace: "test", Generation: 1}}
		calls = 0
	})

	It("records and applies without approval when disabled", func() {
		gate, err := changeset.New(changeset.Options{Operator: "sftp", Mode: changeset.ModeOff}, changeset.Config{})
		Expect(err).NotTo(HaveOccurred())
		err = Run(ctx, gate, obj, "sftp-user", CreateOrUpdateUser, "request", func(context.Context) error {
			calls++
			return nil
		})
		Expect(err).NotTo(HaveOccurred())
		Expect(calls).To(Equal(1))
		Expect(obj.Status.LastAppliedChanges).NotTo(BeNil())
		Expect(obj.Status.Migration).To(BeNil())
	})

	DescribeTable("blocks until the current intent is approved", func(mode changeset.Mode, operation Operation, recorded string) {
		gate, err := changeset.New(changeset.Options{Operator: "sftp", Mode: mode}, changeset.Config{})
		Expect(err).NotTo(HaveOccurred())
		run := func(request string) error {
			return Run(ctx, gate, obj, "sftp-user", operation, request, func(context.Context) error {
				calls++
				return nil
			})
		}

		err = run("sensitive-request")
		var blocked ctrlerrors.BlockedError
		Expect(errors.As(err, &blocked)).To(BeTrue())
		var migrationBlocked changeset.MigrationBlockedError
		Expect(errors.As(err, &migrationBlocked)).To(BeTrue())
		Expect(calls).To(BeZero())
		Expect(obj.Status.Migration).NotTo(BeNil())
		Expect(obj.Status.Migration.Changes).To(HaveLen(1))
		Expect(obj.Status.Migration.Changes[0].Operation).To(Equal(recorded))
		originalHash := obj.Status.Migration.Hash
		status, err := json.Marshal(obj.Status)
		Expect(err).NotTo(HaveOccurred())
		Expect(string(status)).NotTo(ContainSubstring("sensitive-request"))

		obj.Annotations = map[string]string{changeset.ApprovalAnnotation: originalHash}
		Expect(run("changed-request")).To(HaveOccurred())
		Expect(obj.Status.Migration.Hash).NotTo(Equal(originalHash))
		Expect(calls).To(BeZero())

		Expect(run("sensitive-request")).To(Succeed())
		Expect(calls).To(Equal(1))
		Expect(obj.Status.Migration).To(BeNil())
		Expect(obj.Status.LastAppliedChanges).NotTo(BeNil())
	},
		Entry("on write", changeset.ModeOn, CreateOrUpdateUser, "update"),
		Entry("strict write", changeset.ModeStrict, UpdatePublicKeys, "update"),
		Entry("on delete", changeset.ModeOn, DeleteUser, "delete"),
		Entry("strict cleanup", changeset.ModeStrict, ClearPublicKeys, "update"),
	)

	It("does not record failed operations as applied", func() {
		gate, err := changeset.New(changeset.Options{Operator: "sftp", Mode: changeset.ModeOff}, changeset.Config{})
		Expect(err).NotTo(HaveOccurred())
		err = Run(ctx, gate, obj, "sftp-user", DeleteUser, "request", func(context.Context) error {
			return errors.New("backend failed")
		})
		Expect(err).To(MatchError("backend failed"))
		Expect(obj.Status.LastAppliedChanges).To(BeNil())
	})

	It("does not classify a blocked backend error as an approval block", func() {
		gate, err := changeset.New(changeset.Options{Operator: "sftp", Mode: changeset.ModeOff}, changeset.Config{})
		Expect(err).NotTo(HaveOccurred())
		err = Run(ctx, gate, obj, "sftp-user", DeleteUser, "request", func(context.Context) error {
			return ctrlerrors.BlockedErrorf("backend blocked")
		})
		Expect(err).To(MatchError("backend blocked"))
		var migrationBlocked changeset.MigrationBlockedError
		Expect(errors.As(err, &migrationBlocked)).To(BeFalse())
	})
})
