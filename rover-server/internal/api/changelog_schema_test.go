// Copyright 2026 Deutsche Telekom IT GmbH
//
// SPDX-License-Identifier: Apache-2.0

package api_test

import (
	"testing"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"

	"github.com/telekom/controlplane/rover-server/internal/api"
)

func TestChangelogSchema(t *testing.T) {
	RegisterFailHandler(Fail)
	RunSpecs(t, "ApiChangelogItem schema")
}

var _ = Describe("ApiChangelogItem schema", func() {
	validate := func(item map[string]any) error {
		swagger, err := api.GetSwagger()
		Expect(err).NotTo(HaveOccurred())
		return swagger.Components.Schemas["ApiChangelogItem"].Value.VisitJSON(item)
	}
	item := func(date, version, description string) map[string]any {
		return map[string]any{"date": date, "version": version, "description": description}
	}

	It("accepts well-formed items", func() {
		Expect(validate(item("2022-06-20", "2.0.2", "Enhancements"))).To(Succeed())
	})

	DescribeTable("rejects malformed items",
		func(i map[string]any) {
			Expect(validate(i)).To(HaveOccurred())
		},
		Entry("german date format", item("20.06.2022", "1.0.0", "x")),
		Entry("empty date", item("", "1.0.0", "x")),
		Entry("leading v in version", item("2022-06-20", "v1.0.0", "x")),
		Entry("two-part version", item("2022-06-20", "1.0", "x")),
		Entry("pre-release version", item("2022-06-20", "1.0.0-rc.1", "x")),
		Entry("empty version", item("2022-06-20", "", "x")),
		Entry("empty description", item("2022-06-20", "1.0.0", "")),
		Entry("blank description", item("2022-06-20", "1.0.0", "  ")),
	)
})
