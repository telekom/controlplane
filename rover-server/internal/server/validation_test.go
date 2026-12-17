// Copyright 2026 Deutsche Telekom IT GmbH
//
// SPDX-License-Identifier: Apache-2.0

package server

import (
	"github.com/getkin/kin-openapi/openapi3"
	"github.com/getkin/kin-openapi/openapi3filter"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
)

var _ = Describe("Parameter validation errors", func() {
	limit := &openapi3.Parameter{In: "query", Name: "limit"}

	DescribeTable("combine the request and inner reasons",
		func(reason string, inner error, expected string) {
			fields := map[string]string{}
			collectFieldErrors(&openapi3filter.RequestError{Parameter: limit, Reason: reason, Err: inner}, fields)
			Expect(fields).To(Equal(map[string]string{"query.limit": expected}))
		},
		Entry("both reasons", "invalid limit", &openapi3.SchemaError{Reason: "number must be at least 1"},
			"invalid limit: number must be at least 1"),
		Entry("parse reason only", "", &openapi3filter.ParseError{Reason: "an invalid integer"}, "an invalid integer"),
		Entry("request reason only", "value is required", nil, "value is required"),
		Entry("no reason", "", &openapi3filter.ParseError{}, "invalid value"),
	)
})
