---
title: "The approval migration controller classifies expected and conflicting changes"
status: proposed
date: 2026-12-08
origin: authored
domains: [approval, common]
governs:
  - "common/pkg/changeset/gate.go"
  - "common/pkg/changeset/run.go"
---

## Context

[ADR-0010](./0010-approvals-migrate-from-the-legacy-control-plane-through-migration-mode.md) sends every approval change through the shared change pipeline of [ADR-0006](./0006-backend-operators-share-one-change-pipeline.md). In Migration Mode `on`, a difference waits for DevOps unless the ignore list covers it. The ignore list only names fields, such as the state.

For approvals, the field alone does not tell whether a change is safe. Moving a pending approval to the granted legacy state is the purpose of the migration. Moving a rejected approval back to granted undoes a decision. Both change the same field.

## Decision

The migration controller classifies each change before the gate decides:

- **Expected**: the change only moves this Control Plane forward to the legacy state, along valid steps, with named deciders ([ADR-0011](./0011-legacy-approval-state-is-replayed-as-decisions.md)). It is written like an ignored difference.
- **Conflict**: the change undoes a state here, the strategies differ, or a decider is missing. It waits on the ApprovalMigration object until DevOps approves its hash.

```mermaid
flowchart LR
    C["Planned change"] --> K{"Controller<br/>classifies"}
    K -->|expected| W["Written"]
    K -->|conflict| G{"Gate"}
    G -->|"approved<br/>by hash"| W
    G -->|blocked| D["Shown to<br/>DevOps"]
```

The shared pipeline gets one extension: the caller may mark differences as expected. Mode `strict` still blocks every change.

## Options considered

- **The controller classifies the changes** (chosen): it knows the approval steps and the legacy history, so only real conflicts reach DevOps.
- **The ignore list only**: every migrated approval would need a manual approval by hash in mode `on`. Ignoring the state field instead would also let a reverted rejection through unseen.

## Consequences

- The shared pipeline changes for all operators. The ignore list keeps working as before.
- A wrong classification writes a change without review. The classification needs thorough tests.
