---
title: "Approvals migrate from the legacy Control Plane through Migration Mode"
status: proposed
date: 2026-12-08
origin: authored
domains: [approval, common]
governs:
  - "approval/cmd/main.go"
---

## Context

Customers move from the legacy Control Plane to this one. Their subscriptions are already approved, rejected, suspended or expired there. If the new Control Plane starts every subscription as pending, providers must decide them all again, and consumers lose access until they do. Until the cutover, providers keep deciding in the legacy Control Plane, so the state also changes during the migration.

The new approval rules must still hold: a decision names who decided, FourEyes needs two different people, and a granted request is final. The two Control Planes name approvals differently, so some legacy approvals have no clear match. DevOps must see every such case before anything changes. A proof of concept copied the state directly and showed neither.

## Decision

A migration controller in the approval domain copies the approval state one way, from the legacy Control Plane into this one. It reads legacy approvals through a read-only access to the legacy cluster. For each legacy approval it keeps an **ApprovalMigration** object. That object shows the match and any pending difference.

The controller writes the matching ApprovalRequest and Approval only through the shared change pipeline of [ADR-0006](./0006-backend-operators-share-one-change-pipeline.md). In Migration Mode, a change outside the ignore list waits on the ApprovalMigration until DevOps approves its hash. The writes pass the approval rules like any other decision: the controller adds the legacy decider as a decision and never changes the strategy.

```mermaid
flowchart LR
    L["Legacy Approval"] -->|read only| M["ApprovalMigration"]
    M --> G{"Change pipeline"}
    G -->|blocked| D["Diff shown,<br/>DevOps decides"]
    G -->|"allowed or<br/>approved"| W["ApprovalRequest<br/>Approval"]
```

A legacy approval without a match is shown as unmatched and is not written. The controller is switched off and removed after the cutover.

## Options considered

- **Migration controller in the approval domain, with its own ApprovalMigration object** (chosen): the approval rules and names live in this domain, and every legacy approval gets one place to show its state.
- **Continue the proof-of-concept operator**: it lives outside this repository, does not build, uses an outdated approval API, and writes approvals directly without Migration Mode. Its core would have to be rewritten anyway.
- **A separate migration module**: only the approval domain knows its rules (decisions, FourEyes, final grant) and its names. A new module would duplicate that knowledge for one migration.
- **Sync through the migration backend**: it exports and applies Rover resources once. Approvals keep changing in the legacy Control Plane until the cutover, and need ongoing sync and a review per object.
- **Migration status on ApprovalRequest and Approval**: a legacy approval without a match, or whose Approval does not exist yet, would have no object to show its difference. The approval controllers also own the status of those objects.

## Consequences

- The approval domain gets a new API kind and read access to the legacy cluster for as long as the migration runs.
- Matching legacy approvals uses only the owner names on the domain's own objects, so the domain imports no other domain ([ADR-0001](./0001-layers-see-only-the-api-module-of-the-layer-below.md)).
- Decisions taken in the new Control Plane before the cutover are not copied back. Where they differ from the legacy state, the difference waits for DevOps.
