---
title: "Invalid IdP subscriptions preserve existing access"
status: accepted
date: 2026-12-08
origin: authored
domains: [admin, api, gateway, identity, rover]
---

## Context

Each zone has its own allowlist for which IdPs its gateway trusts. The allowlist
of the subscriber zone applies (ADR 0024).

What should happen at subscription apply time and at runtime if IdP with name
*partner-b* is not allowed on the subscriber zone?

## Decision

- Chosen option (apply time): "Option B. Make sure not to have invalid rover
  operations break a previously working runtime".
- Chosen option (runtime): "D". ADR 0025 extends and replaces this decision:
  removing an IdP from an allowlist and deleting an IdP remain rejected by
  default while in use, and an override allows forcing the change and
  immediately revoking external access.

## Options considered

### Apply Time

- **Option A**: Reject the apply. Return an error naming *partner-b* and the
  subscription field.
- **Option B**: Accept the apply, mark the subscription invalid/blocked, and
  name *partner-b* in its status. Do not create or change ConsumeRoutes.
  Existing ConsumeRoutes stay.

### Runtime

For an existing subscription whose subscriber zone removes *partner-b* from the
allowlist, what should happen?

- **A**: Subscription goes into invalid/blocked state, but Route stays active
  and continues working
- **B**: Subscription should go into invalid/blocked state and deletes the
  ConsumeRoute
- **C**: Subscription does not report status change and just continues working
- **D**: Removing an IdP from a zone allowlist is blocked as long as a
  subscription in that subscriber zone references it. Deleting an IdP is blocked
  as long as a zone allowlist or a subscription references it.

## Consequences

- Option B follows the existing control plane mechanism. Each subscription is
  its own `ApiSubscription` resource. A blocked `ApiSubscription` only gets a
  `Blocked` status condition. Its existing ConsumeRoutes are not deleted, and
  other subscriptions of the same Rover are not affected.
- New entries of a blocked subscription are not provisioned. Entries that worked
  before keep working.
- Without an override (ADR 0025), D prevents a fast removal of a compromised
  IdP. In an emergency, platform operators can also block the issuer directly
  on the gateway. The Kong plugin `jwt-keycloak` has an emergency block list
  (`JWT_KEYCLOAK_BLOCKED_ISSUERS`).
