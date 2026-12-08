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
enforced-by:
  - .agents/rules/18-field-index-keys-are-constants.md
  - .agents/rules/19-field-indexes-live-in-internal-index.md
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

1. **Field index for cached reads.** When the lookup has a value, use a
   field index. Register it with kubebuilder's field indexer in
   `{module}/internal/index`. Export its key there, so handlers and webhooks
   use the same constant. An index lookup reads only the matching resources.
2. **Labels otherwise.** Use a label selector to narrow an index lookup
   further, or when no index fits. In the cache, a label selector shrinks the
   result but still scans every cached resource of the kind.
3. **Uncached reads.** Field indexes exist only in the cache. A read that
   bypasses it, such as through the API reader, uses labels or fields the API
   server supports.
4. **Namespace.** Also restrict the list to a namespace, but only when the
   resources are guaranteed to live in it.

The scoped client adds the environment label to every list. That label counts
as a selector when the resources are scoped per environment. Narrow further
with an index or a label whenever the lookup needs fewer resources. Lists on
the raw client set their selector explicitly.

```mermaid
flowchart TD
    A[List resources] --> C{Read from<br/>the cache?}
    C -->|yes| B{Lookup has<br/>a value?}
    B -->|yes| I[Field index from<br/>internal/index]
    B -->|no| L[Label selector]
    C -->|no| U[Label or API-server<br/>field selector]
    I --> N{Resources surely<br/>in one namespace?}
    L --> N
    U --> N
    N -->|yes| NS[Add namespace]
    N -->|no| Done[List]
    NS --> Done
```

## Options considered

- **Selector on every list, indexes in `internal/index`** (chosen): lists
  return only what they need, indexed lookups avoid scanning the cache, and
  index keys are shared.
- **List everything and filter in code**: the cost grows with the cluster,
  and every reconciliation loads the full set.
- **Indexes defined ad hoc per controller**: keys are duplicated, handlers
  cannot reuse them, and registration is scattered.

## Consequences

Modules that register indexes elsewhere, or use plain string keys, depart
from this decision until they are moved. [Rule 18](https://github.com/telekom/controlplane/blob/main/.agents/rules/18-field-index-keys-are-constants.md)
and [rule 19](https://github.com/telekom/controlplane/blob/main/.agents/rules/19-field-indexes-live-in-internal-index.md)
check both during review. Whether a list carries a selector at all is not
checked by a rule: the scoped client adds the environment label without it
showing in the call, so it stays a review topic.
