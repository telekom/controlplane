---
title: "Resources are listed only through selectors"
status: proposed
date: 2026-12-03
origin: authored
domains: [all]
governs:
  - "*/internal/controller/**"
  - "*/internal/handler/**"
  - "*/internal/webhook/**"
  - "*/internal/index/**"
  - "*/cmd/main.go"
  - "common/pkg/**"
---

## Context

Controllers, handlers and webhooks often look up resources by listing them.
Some list every resource of a kind and filter in code. The cost of that grows
with the size of the cluster, and the full set is loaded on every
reconciliation.

Where field indexes exist, they are defined ad hoc. Their keys live in
controller, handler or webhook packages, sometimes as plain strings or
duplicated. Handlers cannot reuse them, and it is hard to see which indexes a
module registers.

This decision covers list calls in controllers, handlers and webhooks. The
stores of the REST servers are out of scope.

## Decision

A list call always carries a selector. A plain list, with no selector or with
only a namespace, is not allowed.

1. **Labels first.** Use a label selector when the value is a label, or can
   reasonably be one.
2. **Field index next.** Otherwise use a field index. Register it with
   kubebuilder's field indexer in `{module}/internal/index`. Export its key
   there, so handlers and webhooks use the same constant.
3. **Namespace.** Also restrict the list to a namespace, but only when the
   resources are guaranteed to live in it.

The scoped client adds the environment label to every list. That label counts
as a selector when the resources are scoped per environment. Narrow further
with a label or an index whenever the lookup needs fewer resources. Lists on
the raw client set their selector explicitly.

```mermaid
flowchart TD
    A[List resources] --> B{Value is or can<br/>be a label?}
    B -->|yes| L[Label selector]
    B -->|no| I[Field index from<br/>internal/index]
    L --> N{Resources surely<br/>in one namespace?}
    I --> N
    N -->|yes| NS[Add namespace]
    N -->|no| Done[List]
    NS --> Done
```

## Options considered

- **Selector on every list, indexes in `internal/index`** (chosen): lists
  stay cheap as the cluster grows, and index keys are shared.
- **List everything and filter in code**: the cost grows with the cluster,
  and every reconciliation loads the full set.
- **Indexes defined ad hoc per controller**: keys are duplicated, handlers
  cannot reuse them, and registration is scattered.

## Consequences

Modules that register indexes elsewhere, or use plain string keys, depart
from this decision until they are moved.
