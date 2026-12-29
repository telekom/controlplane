// Copyright 2026 Deutsche Telekom IT GmbH
//
// SPDX-License-Identifier: Apache-2.0

package regexp_test

import (
	"testing"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"

	cregexp "github.com/telekom/controlplane/common/pkg/util/regexp"
)

func TestRegexp(t *testing.T) {
	RegisterFailHandler(Fail)
	RunSpecs(t, "Regexp Suite")
}

var _ = Describe("ResourceID", func() {
	DescribeTable("splits an ID into group, team and name",
		func(id, group, team, name string) {
			Expect(cregexp.ResourceID.FindStringSubmatch(id)).To(Equal([]string{id, group, team, name}))
		},
		Entry("with single hyphens", "e-ni--hy-perion--my-app", "e-ni", "hy-perion", "my-app"),
		Entry("with -- in the name", "eni--hyperion--my--app", "eni", "hyperion", "my--app"),
	)

	DescribeTable("rejects a malformed ID",
		func(id string) {
			Expect(cregexp.ResourceID.MatchString(id)).To(BeFalse())
		},
		Entry("without a name", "eni--hyperion"),
		Entry("with an empty team", "eni----my-app"),
		Entry("with upper case characters", "eni--hyperion--My-App"),
	)
})
