// Copyright 2026 Deutsche Telekom IT GmbH
//
// SPDX-License-Identifier: Apache-2.0

package controller

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"

	"github.com/telekom/controlplane/rover-server/internal/api"
)

type validationProblem struct {
	Type   string `json:"type"`
	Fields []struct {
		Field  string `json:"field"`
		Detail string `json:"detail"`
	} `json:"fields"`
}

func requestValidationProblem(method, path string, body any) (validationProblem, []byte) {
	var reader io.Reader
	if body != nil {
		jsonBody, err := json.Marshal(body)
		Expect(err).NotTo(HaveOccurred())
		reader = bytes.NewReader(jsonBody)
	}
	response, err := ExecuteRequest(httptest.NewRequest(method, path, reader), groupToken)
	ExpectStatus(response, err, http.StatusBadRequest, "application/problem+json")

	raw, err := io.ReadAll(response.Body)
	Expect(err).NotTo(HaveOccurred())
	var p validationProblem
	Expect(json.Unmarshal(raw, &p)).To(Succeed())
	Expect(p.Type).To(Equal("ValidationError"))
	return p, raw
}

func fieldDetails(p validationProblem) map[string]string {
	details := map[string]string{}
	for _, f := range p.Fields {
		details[f.Field] = f.Detail
	}
	return details
}

var _ = Describe("Request validation errors", func() {
	Context("invalid query parameters", func() {
		It("names the parameter when its value violates the schema", func() {
			p, _ := requestValidationProblem(http.MethodGet, "/rovers?limit=0", nil)
			Expect(fieldDetails(p)).To(HaveKeyWithValue("query.limit", ContainSubstring("at least 1")))
		})

		It("gives a reason without the value when the parameter cannot be parsed", func() {
			p, _ := requestValidationProblem(http.MethodGet, "/rovers?limit=abc", nil)
			details := fieldDetails(p)
			Expect(details).To(HaveKey("query.limit"))
			Expect(details["query.limit"]).NotTo(BeEmpty())
			Expect(details["query.limit"]).NotTo(ContainSubstring("abc"))
		})

		It("reports every invalid parameter", func() {
			p, _ := requestValidationProblem(http.MethodGet, "/rovers?limit=0&sort=unknown", nil)
			details := fieldDetails(p)
			Expect(details).To(HaveKey("query.limit"))
			Expect(details).To(HaveKey("query.sort"))
		})
	})

	It("matches the published Error schema", func() {
		_, raw := requestValidationProblem(http.MethodPut, "/rovers/eni--hyperion--rover-local-sub",
			map[string]any{"zone": "dataplane1", "zoen": "dataplane2"})
		swagger, err := api.GetSwagger()
		Expect(err).NotTo(HaveOccurred())
		var body any
		Expect(json.Unmarshal(raw, &body)).To(Succeed())
		Expect(swagger.Components.Schemas["Error"].Value.VisitJSON(body)).To(Succeed())
	})
})
