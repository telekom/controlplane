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

For approvals, the field or transition direction alone does not tell whether a change is safe. Rejected approvals can be granted again through the normal approval flow, in either Control Plane. The important distinction is whether the planned replay would overwrite a decision made in this Control Plane outside the migration that is newer than the last legacy decision replayed.

## Decision

The migration controller classifies each change before the gate decides:

- **Expected**: the change only moves this Control Plane forward to the legacy state, along valid steps, with named deciders ([ADR-0011](./0011-legacy-approval-state-is-replayed-as-decisions.md)). It is written like an ignored difference.
- **Conflict**: the plan is valid under the approval rules, but would overwrite a newer decision made in this Control Plane outside the migration than the last legacy decision replayed. For example, `Rejected → Granted` is a conflict when the grant is a newer Control Plane decision, not simply because of the transition direction. The plan waits on the ApprovalMigration object until DevOps approves its hash.
- **Unmet prerequisite**: the controller cannot produce a valid plan under the approval rules. Examples include a missing distinct FourEyes decider or a strategy mismatch that the migration controller is not allowed to change ([ADR-0010](./0010-approvals-migrate-from-the-legacy-control-plane-through-migration-mode.md)). No hash approval is offered for an invalid plan; DevOps must resolve the prerequisite before the controller plans again.

```mermaid
flowchart LR
    C["Planned change"] --> K{"Controller<br/>classifies"}
    K -->|expected| W["Written"]
    K -->|conflict| G{"Gate"}
    G -->|"approved<br/>by hash"| W
    G -->|blocked| D["Shown to<br/>DevOps"]
    K -->|prerequisite<br/>unmet| R["DevOps resolves<br/>prerequisite"]
    R --> C
```

The shared pipeline gets one extension: the caller may mark differences as expected. Mode `strict` still blocks every change.

## Options considered

- **The controller classifies the changes** (chosen): it knows the approval steps and the legacy history, so only real conflicts reach DevOps.
- **The ignore list only**: every migrated approval would need a manual approval by hash in mode `on`. Ignoring the state field instead would also let a reverted rejection through unseen.

## Consequences

- The shared pipeline changes for all operators. The ignore list keeps working as before.
- A wrong classification writes a change without review. The classification needs thorough tests.
