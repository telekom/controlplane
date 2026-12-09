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
domain to ignore this particular block would spread temporary migration logic
across more domains, which would also need to be changed back later.
The Runtime-Config layer comprises Gateway, Identity, PubSub and SFTP.

## Decision

Gateway, Identity and PubSub continue to use the shared change pipeline in
`common/pkg/changeset`. Each operator supplies how to read, compare and write
its own backend entities; their backend writes pass through the pipeline.

In Gateway, Identity, PubSub and SFTP, a Runtime-Config resource whose change
is blocked by Migration Mode reports `Ready=True` with reason
`MigrationBlocked`. The blocked backend changes remain held for review and
approval; ready does not mean they were applied.
Technical errors keep their existing behavior and report `Ready=False`.
The Logic layer continues to use readiness as before, without
migration-specific handling. This removes a readiness wait, but other
dependencies can still prevent progress.

```mermaid
flowchart LR
    P["Plan backend changes"] --> G{"Migration<br/>block?"}
    G -->|yes| B["Hold backend writes"]
    B --> R["Ready=True<br/>MigrationBlocked"]
    R --> L["Readiness wait<br/>removed"]
    G -->|no| W["Apply allowed<br/>changes"]
```

The shared pipeline still plans, compares, hashes and gates changes as one
bundle. Each operator has its own mode and ignore list. A person approves a
blocked bundle by its hash; a changed plan needs a new approval.

The pipeline also runs with Migration Mode `off` and records the last applied
changes. Secrets are masked before they are recorded, logged or emitted in
events.

## Options considered

- **Report migration blocks as ready in the Runtime-Config layer** (chosen):
  the Logic layer needs no migration-specific changes or later rollback.
- **Report `Ready=False` and teach the Logic layer to ignore migration blocks**:
  this requires changes in more domains and a later rollback in each of them.
- **A separate pipeline per backend operator**: copies would drift in
  behavior, configuration and status format.
- **Share only the diff**: the gate, status and approval flow would still
  differ between operators.
- **A separate service comparing backend snapshots**: it would find
  differences only after they were written and could not block them.

## Consequences

- Readiness alone no longer says whether a migration-gated backend change was
  applied. Reviewers must check the reason and pending migration status.
- A blocked Route's planned consumer status is not applied. A ConsumeRoute can
  still wait for its consumer to appear in the Route's status.
- Removing the temporary readiness behavior later affects the Runtime-Config
  layer, not the Logic layer.
- Each operator must test that no secret is recorded in clear.
