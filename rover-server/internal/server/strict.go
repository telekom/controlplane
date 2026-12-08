// Copyright 2026 Deutsche Telekom IT GmbH
//
// SPDX-License-Identifier: Apache-2.0

package server

import (
	"github.com/getkin/kin-openapi/openapi3"
)

// configureUnknownFields applies the requestValidation.rejectUnknownFields setting to the
// spec used for request validation. The published spec already sets additionalProperties
// to false where OpenAPI 3.0 allows it, so allowing unknown fields reopens those schemas.
func configureUnknownFields(doc *openapi3.T, reject bool) {
	if reject {
		rejectUnknownFields(doc)
		return
	}
	reachable, _ := requestSchemas(doc)
	for s := range reachable {
		if has := s.AdditionalProperties.Has; has != nil && !*has {
			s.AdditionalProperties = openapi3.AdditionalProperties{}
		}
	}
}

// rejectUnknownFields makes every object schema reachable from a request body reject
// unknown properties. kin-openapi checks additionalProperties only against a schema's own
// properties and validates each allOf member against the whole object, so OpenAPI 3.0
// cannot close an allOf composition (or a oneOf/anyOf composition that also declares
// shared properties on the parent) in the spec itself. Instead, compositions get the
// property names of their members, while the members themselves stay open. Where such a
// member is also used on its own or inside another oneOf/anyOf, that use is wrapped in a
// closed single-member allOf.
func rejectUnknownFields(doc *openapi3.T) {
	reachable, composedMembers := requestSchemas(doc)

	var toClose []*openapi3.Schema
	wrap := func(ref *openapi3.SchemaRef, extraProps []string) *openapi3.SchemaRef {
		if ref == nil || ref.Value == nil || isClosed(ref.Value) {
			return ref
		}
		if !composedMembers[ref.Value] && len(extraProps) == 0 {
			return ref
		}
		wrapper := &openapi3.Schema{AllOf: openapi3.SchemaRefs{ref}}
		if len(extraProps) > 0 {
			wrapper.Properties = make(openapi3.Schemas, len(extraProps))
			for _, name := range extraProps {
				wrapper.Properties[name] = openapi3.NewSchemaRef("", &openapi3.Schema{})
			}
		}
		toClose = append(toClose, wrapper)
		return openapi3.NewSchemaRef(ref.Ref, wrapper)
	}
	for s := range reachable {
		for name, p := range s.Properties {
			s.Properties[name] = wrap(p, nil)
		}
		s.Items = wrap(s.Items, nil)
		s.AdditionalProperties.Schema = wrap(s.AdditionalProperties.Schema, nil)
		var parentProps []string
		for name := range s.Properties {
			parentProps = append(parentProps, name)
		}
		for i, m := range s.OneOf {
			s.OneOf[i] = wrap(m, parentProps)
		}
		for i, m := range s.AnyOf {
			s.AnyOf[i] = wrap(m, parentProps)
		}
		if !composedMembers[s] {
			toClose = append(toClose, s)
		}
	}

	for _, s := range toClose {
		names, ok := propertyNames(s)
		if !ok || len(names) == 0 {
			continue
		}
		if s.Properties == nil {
			s.Properties = openapi3.Schemas{}
		}
		for _, name := range names {
			if _, exists := s.Properties[name]; !exists {
				s.Properties[name] = openapi3.NewSchemaRef("", &openapi3.Schema{})
			}
		}
		s.AdditionalProperties = openapi3.AdditionalProperties{Has: openapi3.Ptr(false)}
	}
}

// requestSchemas returns all schemas reachable from a request body and those among them
// that must remain open because they are composed via allOf or via oneOf/anyOf beneath a
// parent schema that declares shared properties.
func requestSchemas(doc *openapi3.T) (reachable, composedMembers map[*openapi3.Schema]bool) {
	reachable = map[*openapi3.Schema]bool{}
	composedMembers = map[*openapi3.Schema]bool{}
	var walk func(ref *openapi3.SchemaRef)
	walk = func(ref *openapi3.SchemaRef) {
		if ref == nil || ref.Value == nil || reachable[ref.Value] {
			return
		}
		s := ref.Value
		reachable[s] = true
		for _, p := range s.Properties {
			walk(p)
		}
		walk(s.Items)
		walk(s.AdditionalProperties.Schema)
		walk(s.Not)
		for _, m := range s.AllOf {
			composedMembers[m.Value] = true
			walk(m)
		}
		for _, m := range append(s.OneOf, s.AnyOf...) {
			if len(s.Properties) > 0 && m != nil && m.Value != nil && !isClosed(m.Value) {
				composedMembers[m.Value] = true
			}
			walk(m)
		}
	}
	for _, path := range doc.Paths.Map() {
		for _, op := range path.Operations() {
			if op.RequestBody == nil || op.RequestBody.Value == nil {
				continue
			}
			for _, mediaType := range op.RequestBody.Value.Content {
				walk(mediaType.Schema)
			}
		}
	}
	return reachable, composedMembers
}

// propertyNames returns the properties declared by s and, recursively, its allOf members.
// ok is false if s or any member is open or composed with oneOf/anyOf.
func propertyNames(s *openapi3.Schema) (names []string, ok bool) {
	if isOpen(s) || len(s.OneOf) > 0 || len(s.AnyOf) > 0 {
		return nil, false
	}
	for name := range s.Properties {
		names = append(names, name)
	}
	for _, m := range s.AllOf {
		if m.Value.Type.Is(openapi3.TypeObject) && len(m.Value.Properties) == 0 && len(m.Value.AllOf) == 0 {
			return nil, false
		}
		memberNames, ok := propertyNames(m.Value)
		if !ok {
			return nil, false
		}
		names = append(names, memberNames...)
	}
	return names, true
}

func isOpen(s *openapi3.Schema) bool {
	has := s.AdditionalProperties.Has
	return (has != nil && *has) || s.AdditionalProperties.Schema != nil
}

func isClosed(s *openapi3.Schema) bool {
	has := s.AdditionalProperties.Has
	return has != nil && !*has
}
