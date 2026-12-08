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

In Migration Mode, a Realm whose Keycloak changes wait for approval is blocked and not ready. Its Clients depend on it. If they stop at the unready Realm, their Keycloak changes are not compared until the Realm is approved.

The migration needs these dependents compared while their parent is still blocked or not ready, without changing the runtime.

## Decision

In Migration Mode (`on` or `strict`), a dependent whose parent is blocked or not ready is still planned. Its changes are shown in `status.migration`, but nothing is written, even if the hash is approved.

```mermaid
flowchart LR
    P["Realm<br/>not ready"] --> C["Client"]
    C --> PL["Plan and show<br/>status.migration"]
    PL -->|"parent ready,<br/>same hash approved"| W["Write to Keycloak"]
```

- An Identity Client of an unready Realm plans its changes, then stays blocked on the Realm. The Realm must still give a valid admin URL and credentials, so Keycloak can be read.
- With Migration Mode `off`, a dependent stops at its unready parent, as before.

Details are in [Identity: Migration Mode](../architecture/identity.mdx#migration-mode).

## Options considered

- **Plan dependents of a blocked parent, never write them** (chosen): their diffs can be compared during the migration, and the runtime stays unchanged.
- **Stop at the unready parent, as the Gateway operator does**: the diffs of a dependent appear only after its parent is approved and ready.

## Consequences

- An approval of a dependent takes effect only once its parent is ready and the plan still has the same hash.
- The Gateway operator does not follow this: a Route or Consumer still stops at an unready Gateway.
