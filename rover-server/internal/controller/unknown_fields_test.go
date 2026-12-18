// Copyright 2026 Deutsche Telekom IT GmbH
//
// SPDX-License-Identifier: Apache-2.0

package controller

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"strconv"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	"gopkg.in/yaml.v3"

	"github.com/telekom/controlplane/rover-server/internal/config"
)

type unknownFieldCase struct {
	Name   string `yaml:"name"`
	Method string `yaml:"method"`
	Path   string `yaml:"path"`
	Status int    `yaml:"status"`
	// StatusWhenDisabled, if set, is the expected status with requestValidation.rejectUnknownFields disabled.
	StatusWhenDisabled int            `yaml:"statusWhenDisabled"`
	Body               map[string]any `yaml:"body"`
}

func loadUnknownFieldCasesOrDie(path string) []unknownFieldCase {
	raw, err := os.ReadFile(path)
	if err != nil {
		panic(err)
	}
	var cases []unknownFieldCase
	if err := yaml.Unmarshal(raw, &cases); err != nil {
		panic(err)
	}
	return cases
}

var _ = Describe("Unknown fields", func() {
	for _, tc := range loadUnknownFieldCasesOrDie("testdata/unknown_fields.yaml") {
		It(tc.Name, func() {
			jsonBody, err := json.Marshal(tc.Body)
			Expect(err).NotTo(HaveOccurred())

			req := httptest.NewRequest(tc.Method, tc.Path, bytes.NewReader(jsonBody))
			response, err := ExecuteRequest(req, groupToken)
			if tc.Status >= http.StatusBadRequest {
				ExpectStatusWithBody(response, err, tc.Status, "application/problem+json")
				return
			}
			ExpectStatus(response, err, tc.Status, "application/json")
		})

		if tc.StatusWhenDisabled == 0 {
			continue
		}
		It(tc.Name+" (disabled: status "+strconv.Itoa(tc.StatusWhenDisabled)+")", func() {
			cfg := config.DefaultConfig()
			cfg.RequestValidation.RejectUnknownFields = false
			jsonBody, err := json.Marshal(tc.Body)
			Expect(err).NotTo(HaveOccurred())

			req := httptest.NewRequest(tc.Method, tc.Path, bytes.NewReader(jsonBody))
			response, err := executeRequestOn(newTestApp(cfg), req, groupToken)
			ExpectStatus(response, err, tc.StatusWhenDisabled, "application/json")
		})
	}
})
