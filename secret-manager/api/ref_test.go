// Copyright 2025 Deutsche Telekom IT GmbH
//
// SPDX-License-Identifier: Apache-2.0

package api_test

import (
	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	"github.com/telekom/controlplane/secret-manager/api"
)

var _ = Describe("Secret references", func() {
	const path = "zones/zone-a/event/admin/clientSecret"

	It("builds a checksum-less environment reference", func() {
		Expect(api.SharedSecretRef(path)).To(Equal("$<shared:::" + path + ":>"))
	})

	DescribeTable("IsEnvironmentSecretRef",
		func(ref string, expected bool) {
			Expect(api.IsEnvironmentSecretRef(ref, "env-a", path)).To(Equal(expected))
		},
		Entry("matches a reference with a checksum", "$<env-a:::"+path+":abc123>", true),
		Entry("matches a reference without a checksum", api.EnvironmentSecretRef("env-a", path), true),
		Entry("rejects another environment", api.EnvironmentSecretRef("env-b", path), false),
		Entry("rejects another path", api.EnvironmentSecretRef("env-a", "zones/zone-b/clientSecret"), false),
		Entry("rejects a team secret", "$<env-a:team::"+path+":abc123>", false),
		Entry("rejects an inline value", "env-a:::"+path+":", false),
	)
})
