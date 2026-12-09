---
id: 18-field-index-keys-are-constants
description: Field index keys must be referenced through exported constants, never as string literals.
severity: HIGH
complexity: 0
scope: line
applies_to:
  - "**/*.go"
exclude:
  - "**/*_test.go"
  - "**/zz_generated.*.go"
  - "**/*.pb.go"
  - "**/*_generated.go"
context_lines: 12
---

# Field index keys are constants

A field index is registered under a key and queried under the same key. The
two sites live in different files, often in different packages. When both
spell the key as a string literal, nothing ties them together: a typo or a
rename on one side compiles fine and only fails at runtime, when the cached
`List` reports that the index does not exist.

The list selectors ADR therefore requires every index key to be an exported
constant in `{module}/internal/index`, used both by `IndexField` and by
`client.MatchingFields`.

The detector parses each `MatchingFields{...}` literal and each
`IndexField(...)` call across line breaks, and reports every key written as a
string literal: every key of the map, and the third argument of the call.
`metadata.name` and `metadata.namespace` are excluded: they are fields the API
server itself supports, and the ADR allows them for uncached reads through the
API reader.

Not covered: whether the constant is declared in `internal/index`, because the
declaration is not visible at the call site, and keys built in a variable
before being passed in.

## Detect

```tool
command: python3 .agents/tools/field_index_keys.py
violation_when: output_lines
output_format: jsonl
```

## Examples

### Violation

```go source=api/internal/controller/index.go:32@491f78f8
	err := mgr.GetFieldIndexer().IndexField(ctx, &apiapi.Api{}, "status.active", filterStatusActiveOnApi)
```

```go source=api/internal/controller/index.go:49@491f78f8
		IndexField(ctx, &apiapi.ApiExposure{}, "status.active", filterStatusActiveOnApiExposure)
```

```go source=api/internal/handler/util/getters.go:170@491f78f8
	if err := scopedClient.List(ctx, apiCategoryList, client.MatchingFields{"spec.labelValue": normalizedLabelValue}); err != nil {
```

```go source=gateway/internal/handler/route/handler.go:135@491f78f8
			if err := kubeClient.List(ctx, routeListeners, client.MatchingFields{
				"spec.route": types.ObjectRefFromObject(route).String(),
			}); err != nil {
```

The multi-line shape: the literal key sits on its own line.

### Allowed

```go source=pubsub/internal/index/index.go:33@491f78f8
	err := mgr.GetFieldIndexer().IndexField(ctx, &pubsubv1.Publisher{}, PublisherEventStoreIndex, indexPublisherByEventStore)
```

```go source=pubsub/internal/controller/publisher_controller.go:88@491f78f8
		client.MatchingFields{index.PublisherEventStoreIndex: eventStore.Name},
```

The same registration and query as the violations, with the key taken from
the exported constant in `pubsub/internal/index`.
