---
title: "Dependents of a blocked parent are planned but not written"
status: proposed
date: 2026-12-07
origin: authored
domains: [identity]
governs:
  - "identity/internal/handler/client/handler.go"
  - "identity/internal/handler/realm/get.go"
evidence:
  - identity/internal/handler/client/handler.go
---

## Context

In Migration Mode, a Realm with pending Keycloak changes can remain `Ready=True` with reason `MigrationBlocked`: Keycloak still serves its last-applied state. This is different from a Realm that is genuinely not ready.

If a Client stops whenever its Realm is blocked, reviewers cannot see the Client's changes until the Realm's changes are approved. This decision is distinct from [ADR-0006](./0006-backend-operators-share-one-change-pipeline.md), which defines the shared pipeline, and proposed [ADR-0009](./0009-migration-blocks-do-not-make-runtime-resources-unready.md), which addresses readiness reporting. Neither decides when a dependent may be planned.

## Decision

In Migration Mode (`on` or `strict`), an Identity Client is planned when its Realm has pending migration changes and valid status, or is not ready but still has usable Keycloak management connection data. The Client's changes appear in `status.migration`, but nothing is written, even if its hash is approved. Once the Realm is ready with no pending migration changes, the Client is written only if its approved plan hash still matches.

```mermaid
flowchart LR
    R["Realm unready;<br/>management usable"] --> P["Plan Client;<br/>do not write"]
    M["Realm migration-blocked;<br/>status valid"] --> P
    P -->|"Realm ready;<br/>hash approved"| W["Write to Keycloak"]
    I["Ready Realm;<br/>no confirmed issuer"] --> B["Client blocked<br/>before planning"]
```

- A ready Realm must have a confirmed issuer before its Client can be planned. If a blocked first-time Realm create has no confirmed issuer, Client validation stops before planning; no Client plan is shown.
- A Client stays not ready while its Realm is genuinely not ready. If its Realm is ready but has pending migration changes, the Client stays `Ready=True` with reason `MigrationBlocked`.
- With Migration Mode `off`, a dependent stops at its unready parent, as before.

## Options considered

- **Plan the Client before the Realm is unblocked, never write it** (chosen): reviewers can compare Client changes during migration without changing Keycloak.
- **Stop at the blocked parent, as the Gateway operator does**: this keeps dependent plans out of the review until the parent is approved and ready.

## Consequences

- Client approval cannot bypass its Realm's migration block; after the Realm is ready, the hash must still match.
- A ready Realm without a confirmed issuer blocks Client planning, including a blocked first-time create.
- Gateway keeps the alternative behavior: a Route or Consumer stops at an unready Gateway.
