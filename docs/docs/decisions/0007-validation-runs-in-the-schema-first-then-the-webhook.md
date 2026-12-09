---
title: "Validation runs in the schema first, then the webhook"
status: accepted
date: 2026-12-03
origin: authored
domains: [all]
governs:
  - "*/api/**/*_types.go"
  - "*/internal/webhook/**"
  - "*/internal/handler/**"
  - "*-server/**"
---

## Context

Resources are validated in several places today: the resource schema,
admission webhooks, the REST servers such as rover-server and
organization-server, and the controllers. The same rule is often written
more than once, and the copies drift apart.

When a controller finds a broken resource, the resource is already stored.
The user only learns about the error later, from the status, instead of when
they submit it.

Two kinds of invalid resources need different treatment. A resource can be
invalid in itself, such as a missing field or a wrong format. Or it can be
well-formed but invalid in its current business context, for example when a
resource it refers to does not exist yet. Only the second kind can heal on
its own.

## Decision

Each check lives in the first place that can express it:

1. **Schema.** Checks on a resource's own fields live in the schema. Use
   kubebuilder markers first. Fall back to a simple CEL rule (`XValidation`)
   only when no marker fits. A CEL rule is simple when it relates a few
   fields of the same object, never nests loops, and only loops over fields
   with an upper size limit. The
   [validation guide](../developer-journey/validating-resources.md) shows
   examples and anti-patterns.
2. **Webhook.** Checks that are too complex for CEL, exceed its cost budget,
   or depend on other resources go into the admission webhook.
3. **Servers.** rover-server, organization-server and other servers do not
   validate resources themselves. They rely on the schema and the webhook,
   unless a check cannot be done there at all.
4. **Controllers.** A handler may only check business-context conditions on
   well-formed resources, because those can heal when the state they depend
   on changes. A reviewer must approve each such check as a self-healing
   candidate in the pull request.

A check that depends on another resource goes into the webhook when its
outcome cannot change later, such as an environment's realm name that must be
unique. It goes into the handler when the state it depends on can still
change. Examples are a referenced resource that does not exist or is not
ready yet, or a resource that waits to take over a base path from an active
resource until that one is deleted.

```mermaid
flowchart TD
    A[Check on a resource] --> B{Own fields only,<br/>marker or simple CEL?}
    B -->|yes| S[Schema]
    B -->|no| C{Well-formed, but<br/>invalid in context,<br/>may heal later?}
    C -->|yes, approved| H[Controller handler]
    C -->|no| W[Admission webhook]
    R[rover-server<br/>organization-server] -.relies on.-> S
    R -.relies on.-> W
```

## Options considered

- **Schema first, then webhook, handler only for self-healing** (chosen):
  invalid resources are rejected on submit, and every rule lives in one
  place.
- **Each server validates on its own**: rules are duplicated per server and
  drift from the schema and the webhook.
- **Controllers validate everything**: invalid resources are stored, and
  users see errors late and only in the status.

## Consequences

Servers lose their own validation code and must pass webhook errors through
to the caller. Existing server checks that the schema or the webhook could do,
and handler checks on a resource's own fields, depart from this decision.
Approved self-healing checks in handlers do not.
