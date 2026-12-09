---
title: "Migration blocks do not make runtime resources unready"
status: proposed
date: 2026-12-09
origin: authored
domains: [common, gateway, identity, pubsub, sftp]
governs:
  - "common/pkg/changeset/**"
  - "common/pkg/condition/**"
  - "common/pkg/controller/**"
  - "common/pkg/types/changes.go"
  - "gateway/internal/handler/**"
  - "identity/internal/handler/**"
  - "pubsub/internal/handler/**"
  - "sftp/internal/handler/**"
supersedes: [0006]
---

## Context

The Gateway, Identity and PubSub operators take over backend configuration from
the legacy operator. Migration Mode holds unexpected changes for review before
they reach Kong, Keycloak or Horizon.

The Logic layer waits for Runtime-Config resources to become ready. Reporting a
migration block as not ready stops the Logic layer too. Teaching each Logic
domain to ignore this block would spread temporary migration logic that must
later be removed again.

## Decision

In Gateway, Identity, PubSub and SFTP, a resource whose change Migration Mode
blocks reports `Ready=True` with reason `MigrationBlocked`, but only when its
backend configuration is confirmed to be serving. A blocked first-time create,
or any case that cannot be confirmed, stays `Ready=False`. Technical errors
stay `Ready=False` as well.

```mermaid
flowchart LR
    G{"Migration<br/>block?"} -->|no| W["Apply changes"]
    G -->|yes| E{"Serving backend<br/>confirmed?"}
    E -->|yes| R["Ready=True<br/>MigrationBlocked"]
    E -->|no or unknown| N["Ready=False"]
```

A serving Identity Client does not prove that its secret matches Keycloak. This
decision relies on no secret changing during the migration: the same Keycloak
stays in place, no operator writes to it, rover-server is frozen and no
Applications are added. The imported secrets come from the legacy Control Plane
and match Keycloak. An Application publishes the secret from its own unchanged
spec, so it keeps matching Keycloak. A planned client-secret change means this
assumption broke; it is investigated, not approved. A blocked client-secret
change does not count as serving, so the Client stays `Ready=False`.

Gateway, Identity and PubSub keep using the shared change pipeline in
`common/pkg/changeset`. It gates each plan as one bundle, approved by its hash,
and records every applied change, also with Migration Mode `off`. Secrets are
masked before anything is recorded. Each operator has its own mode and ignore
list.

## Options considered

- **Report migration blocks on a serving backend as ready** (chosen): the
  Logic layer needs no migration-specific changes or later rollback.
- **Report every migration block as ready**: a blocked first-time create
  would look usable although nothing serves it.
- **Report `Ready=False` and teach the Logic layer to ignore migration blocks**:
  needs changes, and a later rollback, in every Logic domain.
- **A separate pipeline per backend operator**: the copies would drift apart.
- **Share only the diff**: the gate, status and approval would still differ.
- **A separate service comparing backend snapshots**: it sees changes only
  after they are written.

## Consequences

- Readiness alone no longer says whether a blocked change was applied.
  Reviewers must check the reason and the pending migration status.
- A blocked Route does not record new consumers, so their ConsumeRoutes
  still wait.
- Each operator must test that no secret is recorded in clear.
