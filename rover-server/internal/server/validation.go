// Copyright 2026 Deutsche Telekom IT GmbH
//
// SPDX-License-Identifier: Apache-2.0

package server

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"net/http"
	"strconv"

	"github.com/getkin/kin-openapi/openapi3"
	"github.com/getkin/kin-openapi/openapi3filter"
	"github.com/getkin/kin-openapi/routers/gorillamux"
	"github.com/gofiber/fiber/v2"
	requestValidator "github.com/oapi-codegen/fiber-middleware"
	"github.com/telekom/controlplane/common-server/pkg/problems"
)

// newRequestValidator validates requests against the OpenAPI spec and reports every
// violation as a field of a ValidationError problem. The fiber-middleware's own handler
// is not used because it turns all errors into a plain message that includes schema and
// value dumps.
func newRequestValidator(doc *openapi3.T) fiber.Handler {
	router, err := gorillamux.NewRouter(doc)
	if err != nil {
		panic(fmt.Errorf("creating openapi router: %w", err))
	}
	options := &requestValidator.Options{
		Options: openapi3filter.Options{
			MultiError: true,
			AuthenticationFunc: func(context.Context, *openapi3filter.AuthenticationInput) error {
				return nil
			},
		},
		MultiErrorHandler: validationProblem,
	}

	return func(c *fiber.Ctx) error {
		err := requestValidator.ValidateRequestFromContext(c, router, options)
		if err == nil {
			return c.Next()
		}
		var p problems.Problem
		if errors.As(err, &p) {
			return p
		}
		return fiber.NewError(http.StatusBadRequest, err.Error())
	}
}

func validationProblem(me openapi3.MultiError) error {
	fields := map[string]string{}
	collectFieldErrors(me, fields)
	return problems.ValidationErrors(fields)
}

// collectFieldErrors flattens kin-openapi's error tree into field -> detail. Nested
// schema errors already carry their full JSON pointer, also inside oneOf and allOf.
func collectFieldErrors(err error, fields map[string]string) {
	var schemaErr *openapi3.SchemaError
	var multiErr openapi3.MultiError
	switch e := err.(type) {
	case openapi3.MultiError:
		for _, inner := range e {
			collectFieldErrors(inner, fields)
		}
	case *openapi3filter.RequestError:
		switch {
		case e.Parameter != nil:
			// Use only the Reason: a ParseError's message contains the submitted value.
			var inner string
			if se, ok := errors.AsType[*openapi3.SchemaError](e.Err); ok {
				inner = se.Reason
			} else if pe, ok := errors.AsType[*openapi3filter.ParseError](e.Err); ok {
				inner = pe.Reason
			}
			detail := cmp.Or(e.Reason, inner, "invalid value")
			if e.Reason != "" && inner != "" {
				detail = e.Reason + ": " + inner
			}
			addFieldError(fields, e.Parameter.In+"."+e.Parameter.Name, detail)
		case errors.As(e.Err, &multiErr), errors.As(e.Err, &schemaErr):
			collectFieldErrors(e.Err, fields)
		default:
			addFieldError(fields, "", e.Error())
		}
	case *openapi3.SchemaError:
		if errors.As(e.Origin, &multiErr) {
			collectFieldErrors(multiErr, fields)
			return
		}
		path := e.JSONPointer()
		// kin-openapi reports unknown properties on the parent object; the name is only in the reason.
		var property string
		if _, scanErr := fmt.Sscanf(e.Reason, "property %q is unsupported", &property); scanErr == nil {
			path = append(path, property)
		}
		addFieldError(fields, fieldName(path), e.Reason)
	default:
		addFieldError(fields, "", err.Error())
	}
}

func addFieldError(fields map[string]string, field, detail string) {
	if existing, ok := fields[field]; ok {
		detail = existing + "; " + detail
	}
	fields[field] = detail
}

// fieldName renders a JSON pointer as exposures[0].security, the format of the field
// names rover-server reports elsewhere.
func fieldName(path []string) string {
	name := ""
	for _, segment := range path {
		if _, err := strconv.Atoi(segment); err == nil {
			name += "[" + segment + "]"
			continue
		}
		if name != "" {
			name += "."
		}
		name += segment
	}
	return name
}
