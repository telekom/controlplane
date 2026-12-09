---
id: 19-field-indexes-live-in-internal-index
description: Field indexes must be registered with the FieldIndexer only inside the module's internal/index package.
severity: LOW
complexity: 0
scope: line
applies_to:
  - "**/*.go"
exclude:
  - "**/internal/index/**"
  - "common/pkg/controller/index/**"
  - "**/*_test.go"
  - "**/zz_generated.*.go"
  - "**/*.pb.go"
  - "**/*_generated.go"
  - "**/mocks/**"
  - "**/fake/**"
context_lines: 12
---

# Field indexes live in internal/index

A cached `List` with `client.MatchingFields` only works if the index it names
was registered before the manager started its cache. When registrations are
spread over controller setup functions, `cmd/main.go` and webhook packages,
nobody can see which indexes a module has, and a query against an index that
another file forgot to register fails only at runtime.

The list selectors ADR therefore puts every `IndexField` call of a module in
`{module}/internal/index`, next to the exported constants for its keys. Any
`IndexField` call outside that package breaks the rule, and so does a call to
the shared `SetOwnerIndex` helpers, which register an index too. The file
path alone decides it, so no model is asked.

`common/pkg/controller/index` is excluded: it is the shared library that
provides reusable index helpers, such as the owner index, and modules call it
from their own `internal/index` package.

## Detect

```regex
\b(?:IndexField|SetOwnerIndex|SetOwnerIndexForOwner)\(
```

## Examples

### Violation

```go source=gateway/internal/controller/index.go:35@491f78f8
	err := mgr.GetFieldIndexer().IndexField(ctx, &gatewayv1.ConsumeRoute{}, IndexFieldSpecRoute, filterRouteOnConsumeRoute)
```

```go source=admin/internal/controller/zone_controller.go:76@491f78f8
	if err := mgr.GetFieldIndexer().IndexField(context.Background(), &adminv1.Zone{}, IndexFieldCAConfigMapName, indexCAConfigMapNames); err != nil {
```

```go source=spectre/cmd/main.go:186@491f78f8
	err := indexer.IndexField(ctx, &eventv1.EventConfig{}, util.EventConfigZoneIndex,
```

```go source=rover/internal/controller/index.go:45@491f78f8
	err := index.SetOwnerIndex(ctx, mgr.GetFieldIndexer(), &apiapi.Api{})
```

### Allowed

```go source=pubsub/internal/index/index.go:33@491f78f8
	err := mgr.GetFieldIndexer().IndexField(ctx, &pubsubv1.Publisher{}, PublisherEventStoreIndex, indexPublisherByEventStore)
```

The same call shape as the gateway violation, registered in the module's
`internal/index` package.
