---
title: "A separate operator replays legacy approval decisions"
status: proposed
date: 2026-12-08
origin: authored
domains: [approval]
governs:
  - "approval/api/v1/**"
---

## Context

Customers move from the legacy Control Plane to this one. Their subscriptions are already approved, rejected, suspended or expired there. If the new Control Plane starts every subscription as pending, providers must decide them all again, and consumers lose access until they do. Until the cutover, providers keep deciding in the legacy Control Plane, so the state also changes during the migration.

The new approval rules must still hold: a decision names who decided, FourEyes needs two different people, and a granted request is final. The two Control Planes name approvals differently, so some legacy approvals have no clear match. DevOps must see every such case before that approval changes. A proof of concept copied the state directly and showed neither.

Approval is a Logic-layer domain, unlike Gateway, Identity and PubSub, which check and write configuration on a backend. Approval replay therefore does not use their Migration Mode or shared backend change pipeline. 

Instead, it relies on checking the desired approval state on the previous controlplane. 
The implementation details, on how to retrieve the accurate approval state from the old controlplane, based on this controlplane, is not discussed here. 

## Decision

A separate, temporary operator reads legacy approvals from the legacy cluster and replays their actions one way into this Control Plane.
Keeping migration logic separate makes the operator easier to remove after cutover.

The operator writes decisions to matching ApprovalRequests and Approvals through the normal approval rules. It never changes the strategy or their owner references; the current dCP operators retain ownership. Unmatched approvals and conflicts are reported for DevOps to resolve.

```mermaid
flowchart LR
    L["Legacy Approval"] -->|read only| M["Replay operator"]
    M -->|matched| W["ApprovalRequest<br/>Approval"]
    M -->|unmatched or conflict| D["DevOps resolves"]
```

A legacy approval without a match is shown as unmatched and is not written. The operator is switched off and removed after the cutover.

## Options considered

- **A separate replay operator** (chosen): the temporary migration stays separate from the approval domain and replays actions through its rules.
- **Migration controller in the approval domain with Migration Mode**: approval has no backend to compare like Gateway, Identity and PubSub, and migration logic would be part of the current operator.
- **Continue the proof-of-concept operator**: it lives outside this repository, does not build, uses an outdated approval API, and writes the final state directly. Its core would have to be rewritten anyway.
- **Sync through the migration backend**: it exports and applies Rover resources once. Approvals keep changing in the legacy Control Plane until the cutover and need ongoing sync.

## Consequences

- The separate operator needs read access to the legacy cluster and permission to replay decisions in dCP for as long as the migration runs.
- Decisions taken in dCP before the cutover are not copied back. Conflicts wait for DevOps.
