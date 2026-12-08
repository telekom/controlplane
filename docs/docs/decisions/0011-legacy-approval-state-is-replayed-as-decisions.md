---
title: "Legacy approval state is replayed as decisions"
status: proposed
date: 2026-12-08
origin: authored
domains: [approval]
governs:
  - "approval/internal/webhook/v1/**"
  - "approval/cmd/main.go"
---

## Context

[ADR-0010](./0010-approvals-migrate-from-the-legacy-control-plane-through-migration-mode.md) copies approval state from the legacy Control Plane. A legacy approval arrives in its final state: granted, rejected, suspended or expired.

This Control Plane only reaches a state through valid steps. Each step names who decided. FourEyes needs two different people, first semi-granting and then granting. A granted request is final. Only the approval operator itself may mark an approval as expired. The proof of concept wrote the final state at once. These rules reject that, and it also turned suspended into rejected, so a suspension could no longer be resumed.

## Decision

The migration controller reaches the legacy state step by step, as a provider would. It takes the deciders from the legacy approval and its decision history. Each step becomes a normal decision with name, email, comment and time.

```mermaid
flowchart LR
    P["Pending"] -->|"1st legacy<br/>decider"| S["Semigranted"]
    S -->|"2nd legacy<br/>decider"| G["Granted"]
    P -->|"Simple:<br/>legacy decider"| G
    G --> U["Suspended"]
    G --> E["Expired"]
```

- Suspended stays suspended, so it can be resumed later.
- Expired is set by the approval operator, which runs the controller.
- The legacy expiry date is kept. A migrated grant does not get a fresh one.
- If a step cannot be built, for example when a second FourEyes decider is missing, the change waits for DevOps.

## Options considered

- **Replay the state as decisions through the normal rules** (chosen): the approval rules stay the only gate, and every migrated approval shows who decided.
- **Write the final state directly, with a migration bypass in the approval rules**: a bypass weakens the rules for every write while the migration runs. Migrated approvals would carry no decisions, so they would look different from normal ones in the audit trail and the user interface.

## Consequences

- The approval rules need no change for the migration.
- On a new grant, the approval operator sets a fresh expiry date. The controller has to correct it afterwards, through the change pipeline.
- Legacy approvals with an incomplete decision history cannot be migrated without a person.
