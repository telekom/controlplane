---
title: "The approval replay operator identifies conflicts"
status: proposed
date: 2026-12-08
origin: authored
domains: [approval]
governs:
  - "approval/api/v1/**"
---

## Context

[ADR-0010](./0010-approvals-migrate-from-the-legacy-control-plane-through-migration-mode.md) replays legacy approval actions using a separate operator, without the backend Migration Mode pipeline.

For approvals, the field or transition direction alone does not tell whether a change is safe. Rejected approvals can be granted again through the normal approval flow, in either Control Plane. The important distinction is whether the planned replay would overwrite a decision made in this Control Plane outside the migration that is newer than the last legacy decision replayed.

## Decision

The replay operator classifies each change before replay:

- **Expected**: the change only moves this Control Plane forward to the legacy state, along valid steps, with named deciders ([ADR-0011](./0011-legacy-approval-state-is-replayed-as-decisions.md)). It is replayed.
- **Conflict**: the plan is valid under the approval rules, but would overwrite a decision made in this Control Plane outside the migration that is newer than the last legacy decision replayed. The operator reports the conflict with a Kubernetes Event, for example, on the affected ApprovalRequest or Approval and waits for DevOps to resolve it before retrying.
- **Unmet prerequisite**: the operator cannot produce a valid plan under the approval rules. Examples include a missing distinct FourEyes decider or a strategy mismatch that the operator is not allowed to change ([ADR-0010](./0010-approvals-migrate-from-the-legacy-control-plane-through-migration-mode.md)). DevOps must resolve the prerequisite before the operator plans again.

```mermaid
flowchart LR
    C["Planned replay"] --> K{"Operator<br/>classifies"}
    K -->|expected| W["Replayed"]
    K -->|conflict| D["DevOps resolves<br/>conflict"]
    D --> C
    K -->|prerequisite<br/>unmet| R["DevOps resolves<br/>prerequisite"]
    R --> C
```

## Options considered

- **The replay operator classifies the changes** (chosen): it knows the approval steps and the legacy history, so only conflicts and unmet prerequisites need DevOps.
- **The backend Migration Mode ignore list**: approval is a Logic-layer domain rather than backend configuration, and a field alone does not distinguish an expected replay from a conflict.

## Consequences

- A wrong classification can replay a change over a newer decision. The classification needs thorough tests.
